package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"app/support/outbox"
	"app/support/settings"
)

// Billing emails (PHP's Notices): each sent once per account, kind and key, through the
// `billing_notices` ledger. The ledger row goes in first and the owners' emails are
// queued in the same transaction only when it was inserted, on the alerts queue, so a
// notice is never queued twice nor recorded without its emails. An account with no one
// to email gets no notice.

// BillingMail is one billing email's plain values, which the queued job turns into a
// message when it runs; it carries nothing that can go stale.
type BillingMail struct {
	// Kind is "usage_threshold", "retention_reduced" or, for a portal address
	// (PortalAddressMail), "address_lapsed", "address_unreachable" or "address_released".
	Kind         string `json:"kind"`
	AccountUUID  string `json:"account_uuid"`
	AccountName  string `json:"account_name"`
	Allowance    string `json:"allowance,omitempty"`
	Month        string `json:"month,omitempty"`
	Percent      int64  `json:"percent,omitempty"`
	Count        int64  `json:"count,omitempty"`
	Limit        int64  `json:"limit,omitempty"`
	Organization string `json:"organization,omitempty"`
	FromDays     int    `json:"from_days,omitempty"`
	ToDays       int    `json:"to_days,omitempty"`
	DeletionFrom string `json:"deletion_from,omitempty"`
	Reminder     bool   `json:"reminder,omitempty"`
	// A portal address's host, the CNAME value it must point to (unreachable only) and
	// the days the message names.
	Host   string `json:"host,omitempty"`
	Record string `json:"record,omitempty"`
	Days   int    `json:"days,omitempty"`
	// The trial emails (TrialMail): the plan, its last UTC day ("8 December 2026"), the
	// saved card, whether payments are on, and what the account is on after it ended.
	Plan     string `json:"plan,omitempty"`
	LastDay  string `json:"last_day,omitempty"`
	Card     string `json:"card,omitempty"`
	Payments bool   `json:"payments,omitempty"`
	Charged  bool   `json:"charged,omitempty"`
	NextPlan string `json:"next_plan,omitempty"`
	Removed  bool   `json:"removed,omitempty"`
	// A payment's receipt (PaymentMail): the invoice, its currency and the amount.
	InvoiceUUID   string `json:"invoice_uuid,omitempty"`
	InvoiceNumber string `json:"invoice_number,omitempty"`
	Currency      string `json:"currency,omitempty"`
	Amount        int64  `json:"amount,omitempty"`
	// A reminder's due day ("8 December 2026"; PaymentMail::reminder).
	DueAt string `json:"due_at,omitempty"`
	// A credit note's number and UUID (InvoiceDocumentMail), whose PDF is attached when
	// the email is sent; what is still to pay on the invoice.
	CreditNoteUUID   string `json:"credit_note_uuid,omitempty"`
	CreditNoteNumber string `json:"credit_note_number,omitempty"`
	AmountDue        int64  `json:"amount_due,omitempty"`
	// Why a payment failed (nil: no reason was given), and how it was made: "card" or
	// "checkout" (PaymentMail::failed).
	Reason *string `json:"reason,omitempty"`
	Method string  `json:"method,omitempty"`
}

// SendNotice is Notices::send for the other domains that mail an account's owners: the
// email goes once for this kind and key. It reports whether the notice was new.
func SendNotice(ctx context.Context, account int64, kind, key string, message BillingMail) (bool, error) {
	return sendNotice(ctx, account, kind, key, message)
}

// sendNotice is Notices::send: the account's owners get the email once for this kind
// and key. It reports whether the notice was new.
func sendNotice(ctx context.Context, account int64, kind, key string, message BillingMail) (bool, error) {
	return deliverNotice(ctx, account, kind, key, message, false)
}

// sendNoticeWithContact is Notices::sendWithContact: the same, to the account's billing
// contact as well, once per address.
func sendNoticeWithContact(ctx context.Context, account int64, kind, key string, message BillingMail) (bool, error) {
	return deliverNotice(ctx, account, kind, key, message, true)
}

func deliverNotice(ctx context.Context, account int64, kind, key string, message BillingMail, contact bool) (bool, error) {
	owners, err := db.Select[struct {
		UserID int64
		Email  string
	}](ctx, `select owner.user_id, users.email from public.billing_account_owners owner
		join public.users on users.id = owner.user_id where owner.billing_account_id = ? order by owner.user_id`, account)
	if err != nil {
		return false, err
	}
	address := ""
	if contact {
		found, err := db.SelectOne[*string](ctx, `select contact_email from public.billing_accounts where id = ?`, account)
		if err != nil {
			return false, err
		}
		address = phpText(found)
		for _, owner := range owners {
			if strings.ToLower(owner.Email) == strings.ToLower(address) {
				address = ""
			}
		}
	}
	if len(owners) == 0 && address == "" {
		return false, nil
	}
	sent := false
	err = db.Transaction(ctx, func(ctx context.Context) error {
		result, err := db.Exec(ctx, `insert into public.billing_notices (billing_account_id, kind, key, sent_at) values (?, ?, ?, ?)
			on conflict do nothing`, account, kind, key, stampNow(ctx))
		if err != nil {
			return err
		}
		if inserted, err := result.RowsAffected(); err != nil || inserted == 0 {
			return err
		}
		for _, owner := range owners {
			if err := outbox.Dispatch(ctx, DeliverBillingEmail{User: owner.UserID, Account: account, Mail: message}); err != nil {
				return err
			}
		}
		if address != "" {
			if err := outbox.Dispatch(ctx, DeliverBillingEmail{Account: account, Mail: message, Address: address}); err != nil {
				return err
			}
		}
		sent = true

		return nil
	})

	return sent, err
}

// CheckThresholds is UsageThresholds::check (call it once the count commits): an owner hears when a limited allowance
// passes 80% and again when it is used up, once per threshold, allowance and month.
// Unlimited allowances, and nothing used, send nothing.
func CheckThresholds(ctx context.Context, account int64, kind, month string, count int64, limit *int64) error {
	if limit == nil || count == 0 {
		return nil
	}
	named, err := db.SelectOne[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.billing_accounts where id = ?`, account)
	if err != nil {
		return err
	}
	for _, percent := range []int64{80, 100} {
		if count*100 < percent**limit {
			continue
		}
		if _, err := sendNotice(ctx, account, "usage_threshold", fmt.Sprintf("%s:%s:%d", kind, month[:7], percent), BillingMail{
			Kind: "usage_threshold", AccountUUID: named.UUID, AccountName: named.Name,
			Allowance: kind, Month: month, Percent: percent, Count: count, Limit: *limit,
		}); err != nil {
			return err
		}
	}

	return nil
}

// DeliverBillingEmail is the PHP job of that name: one billing email to one owner of the
// account, or to its billing contact. Ownership and a verified address are checked again
// when it runs, so someone no longer an owner gets nothing, nor a contact since changed.
type DeliverBillingEmail struct {
	User    int64       `json:"user_id"`
	Account int64       `json:"billing_account_id"`
	Mail    BillingMail `json:"mail"`
	// Address is the billing contact's, when the email is for them and not an owner.
	Address string `json:"address,omitempty"`
}

func (DeliverBillingEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "alerts",
		Tries:   5,
		Backoff: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute},
		Timeout: 30 * time.Second,
	}
}

func (j DeliverBillingEmail) Handle(ctx context.Context) error {
	query, args := `select users.email from public.users
		join public.billing_account_owners owner on owner.user_id = users.id and owner.billing_account_id = ?
		join public.billing_accounts account on account.id = owner.billing_account_id and account.deleted_at is null
		where users.id = ? and users.email_verified_at is not null`, []any{j.Account, j.User}
	if j.Address != "" {
		query, args = `select contact_email from public.billing_accounts where id = ? and contact_email = ? and deleted_at is null`, []any{j.Account, j.Address}
	}
	found, err := db.Select[string](ctx, query, args...)
	if err != nil || len(found) == 0 {
		return err
	}
	subject, text := j.Mail.render(settings.From(ctx).Portal)
	attachments, err := j.Mail.attachments(ctx)
	if err != nil {
		return err
	}

	return mail.Send(ctx, mail.Message{To: []mail.Address{{Email: found[0]}}, Subject: subject, Text: text, Attachments: attachments})
}

// render is the mailable's subject and its plain-text view.
func (m BillingMail) render(portal string) (string, string) {
	link := "Open the billing account: " + strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID
	owner := "You receive this because you own this billing account."
	switch m.Kind {
	case "address_lapsed", "address_unreachable", "address_released":
		return m.portalAddress(link, owner)
	case "retention_reduced":
		return m.retentionReduced(link, owner)
	case "trial_ended", "trial_reminder":
		return m.trial(strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID)
	case "payment_reminder":
		return m.paymentReminder(strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID + "&invoice=" + m.InvoiceUUID)
	case "invoice", "credit_note":
		return m.document(strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID)
	case "payment_failed":
		return m.paymentFailed(strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID + "&invoice=" + m.InvoiceUUID)
	case "receipt":
		return m.receipt(strings.TrimRight(portal, "/") + "/billing?account=" + m.AccountUUID + "&invoice=" + m.InvoiceUUID)
	default:
		return m.usageThreshold(link, owner)
	}
}

// portalAddress is PortalAddressMail: a custom domain whose request lapsed or whose
// record went missing, or an address given up without its allowance.
func (m BillingMail) portalAddress(link, owner string) (string, string) {
	var subject, lead, next string
	switch m.Kind {
	case "address_lapsed":
		subject = fmt.Sprintf("The request for %s lapsed", m.Host)
		lead = fmt.Sprintf("The DNS record for %s was not found within %d days, so the request to use it for the portal of %s lapsed.", m.Host, m.Days, m.AccountName)
		next = "To use the domain, add it again on the billing account. You then get a new record to add where you manage DNS."
	case "address_unreachable":
		subject = fmt.Sprintf("The DNS record for %s is missing", m.Host)
		lead = fmt.Sprintf("The DNS record that points %s to the portal of %s can no longer be found.", m.Host, m.AccountName)
		pointing := ""
		if m.Record != "" {
			pointing = ", pointing to " + m.Record
		}
		next = fmt.Sprintf("The portal still opens there for now, and links in emails use your other address. Put the CNAME record for %s back%s to recover. Nothing else is needed: it is checked again every few minutes.", m.Host, pointing)
	default:
		subject = fmt.Sprintf("%s no longer opens the portal", m.Host)
		lead = fmt.Sprintf("%s was an address of the portal of %s. The plan of the billing account has not included it for %d days, so the address was given up.", m.Host, m.AccountName, m.Days)
		next = fmt.Sprintf("It is held for %d more days, so nobody else can take it. Once it is part of your plan again you can claim it again on the billing account.", m.Days)
	}

	return subject, strings.Join([]string{lead, next, link, owner}, "\n\n") + "\n"
}

func (m BillingMail) retentionReduced(link, owner string) (string, string) {
	deletion, _ := time.Parse(time.RFC3339, m.DeletionFrom)
	date := deletion.UTC().Format("2 January 2006")
	subject := fmt.Sprintf("Telemetry retention of %s shortened to %d days", m.Organization, m.ToDays)
	lead := fmt.Sprintf("A change to the billing account %s shortened telemetry retention of %s from %d to %d days.", m.AccountName, m.Organization, m.FromDays, m.ToDays)
	if m.Reminder {
		subject = fmt.Sprintf("Telemetry history of %s will be shortened in 7 days", m.Organization)
		lead = fmt.Sprintf("On %s, telemetry history of %s older than %d days will start to be deleted.", date, m.Organization, m.ToDays)
	}
	grace := fmt.Sprintf("History is kept for %d days until %s. From then on, measurements older than %d days are deleted, and deleted history cannot be restored.", m.FromDays, date, m.ToDays)
	undo := "If this is not what you want, ask the platform operator to change it back before that date: nothing is deleted then."

	return subject, strings.Join([]string{lead, grace, undo, link, owner}, "\n\n") + "\n"
}

func (m BillingMail) usageThreshold(link, owner string) (string, string) {
	kind, _ := allowanceKindNamed(m.Allowance)
	usedUp := m.Percent >= 100
	devices := m.Allowance == "devices"
	label := kind.Label
	month := ""
	if at, err := time.Parse(time.DateOnly, m.Month); err == nil {
		month = at.Format("January 2006")
	}

	var subject string
	switch {
	case usedUp && devices:
		subject = fmt.Sprintf("%s reached: %s", upperFirst(label), m.AccountName)
	case usedUp:
		subject = fmt.Sprintf("%s used up: %s", upperFirst(label), m.AccountName)
	case devices:
		subject = fmt.Sprintf("%s %d%% reached: %s", upperFirst(label), m.Percent, m.AccountName)
	default:
		subject = fmt.Sprintf("%s %d%% used: %s", upperFirst(label), m.Percent, m.AccountName)
	}

	var lead string
	switch {
	case devices && usedUp:
		lead = fmt.Sprintf("The billing account %s has reached its device limit.", m.AccountName)
	case devices:
		lead = fmt.Sprintf("The billing account %s has %d%% of its device limit active.", m.AccountName, m.Percent)
	case m.Allowance == "sms" && usedUp && m.Count < m.Limit:
		lead = fmt.Sprintf("The billing account %s has too little of its %s left for %s to send the next SMS.", m.AccountName, label, month)
	case usedUp:
		lead = fmt.Sprintf("The billing account %s has used up its %s for %s.", m.AccountName, label, month)
	default:
		lead = fmt.Sprintf("The billing account %s has used %d%% of its %s for %s.", m.AccountName, m.Percent, label, month)
	}

	var consequence string
	switch m.Allowance {
	case "alerts":
		consequence = "Alerts past the allowance are still recorded and sent on every channel, and are counted as overage."
	case "data_points":
		consequence = "Readings past the allowance are still stored and shown in history, and are counted as overage."
	case "sms":
		switch {
		case usedUp && m.Count < m.Limit:
			consequence = "SMS that do not fit in what is left are cancelled until next month. Email and the other channels are unaffected."
		case usedUp:
			consequence = "Further SMS are cancelled until next month. Email and the other channels are unaffected."
		default:
			consequence = "Once it is used up, SMS are cancelled until next month. Email and the other channels are unaffected."
		}
	case "devices":
		consequence = "At the limit, activating another device is refused until one is deactivated. Registering devices and editing their configuration are not affected."
	}

	footer := owner
	if kind.Monthly {
		footer = owner + " Allowances reset on the first day of each month (UTC)."
	}

	var text strings.Builder
	text.WriteString(lead + "\n\n")
	text.WriteString("Used: " + numberFormat(m.Count) + " of " + numberFormat(m.Limit) + "\n")
	text.WriteString("Left: " + numberFormat(max(0, m.Limit-m.Count)) + "\n")
	if consequence != "" {
		text.WriteString("\n" + consequence + "\n")
	}
	text.WriteString("\n" + link + "\n\n" + footer + "\n")

	return subject, text.String()
}

func upperFirst(text string) string {
	if text == "" {
		return text
	}

	return strings.ToUpper(text[:1]) + text[1:]
}

// trial is TrialMail with the billing.trial view: the lead, what happens next, the
// action and the footer.
func (m BillingMail) trial(link string) (string, string) {
	ended := m.Kind == "trial_ended"
	from := ""
	if day, err := time.Parse("2 January 2006", m.LastDay); err == nil {
		from = day.AddDate(0, 0, 1).Format("2 January 2006")
	}
	subject := fmt.Sprintf("Your trial of %s ends on %s: %s", m.Plan, m.LastDay, m.AccountName)
	lead := fmt.Sprintf("The trial of %s on the billing account %s runs until %s (UTC).", m.Plan, m.AccountName, m.LastDay)
	if ended {
		subject = fmt.Sprintf("Your trial of %s has ended: %s", m.Plan, m.AccountName)
		lead = fmt.Sprintf("The trial of %s on the billing account %s ended on %s.", m.Plan, m.AccountName, m.LastDay)
	}
	var next string
	switch {
	case ended && m.Removed:
		next = "The account is no longer on a plan."
	case ended && m.NextPlan != "" && m.NextPlan != m.Plan:
		next = fmt.Sprintf("The account moved to %s.", m.NextPlan)
		if m.Charged {
			next = fmt.Sprintf("The account moved to %s and is charged from %s.", m.NextPlan, from)
		}
	case ended && m.Charged:
		next = fmt.Sprintf("The account stays on %s and is charged from %s.", m.Plan, from)
	case ended && m.Payments:
		next = fmt.Sprintf("The account stays on %s and is not charged. Add a card to keep the plan: it is charged from the day after.", m.Plan)
	case ended:
		next = fmt.Sprintf("The account stays on %s and is not charged until it becomes a paid plan.", m.Plan)
	case m.Card != "":
		next = fmt.Sprintf("After that, the account stays on %s and is charged to %s from %s.", m.Plan, m.Card, from)
	case m.Payments:
		next = fmt.Sprintf("Add a card to keep %s after the trial. Without one, the account stays on the plan, uncharged, and is flagged for review.", m.Plan)
	default:
		next = fmt.Sprintf("After that, the account stays on %s.", m.Plan)
	}
	action := "Open the billing account"
	if !m.Charged && m.Card == "" && m.Payments {
		action = "Add a card"
	}

	return subject, strings.Join([]string{lead, next, action + ": " + link, "You receive this as an owner of this billing account."}, "\n\n") + "\n"
}

// lastDay is TrialMail::lastDay: the UTC day before the instant a trial ends.
func lastDay(endsAt time.Time) string {
	return endsAt.UTC().Add(-time.Microsecond).Format("2 January 2006")
}

// cardText is TrialMail::card: "Visa ending 4242", or empty without a saved card.
func cardText(ctx context.Context, account int64) (string, error) {
	cards, err := db.Select[struct {
		PmType, PmLastFour *string
	}](ctx, `select pm_type, pm_last_four from public.billing_accounts where id = ?`, account)
	if err != nil || len(cards) == 0 || cards[0].PmType == nil {
		return "", err
	}
	card := upperFirst(*cards[0].PmType)
	if cards[0].PmLastFour != nil {
		card += " ending " + *cards[0].PmLastFour
	}

	return card, nil
}

// receipt is PaymentMail::receipt: a payment the invoice received.
func (m BillingMail) receipt(link string) (string, string) {
	money := m.Currency + " " + moneyFormat(m.Amount)
	subject := fmt.Sprintf("Payment received for invoice %s: %s", m.InvoiceNumber, m.AccountName)
	lead := fmt.Sprintf("We received %s for invoice %s for the billing account %s. Thank you.", money, m.InvoiceNumber, m.AccountName)

	return subject, strings.Join([]string{lead, "See the invoice: " + link, "You receive this as an owner of this billing account."}, "\n\n") + "\n"
}

// paymentFailed is PaymentMail::failed: a charge to the saved card, or a payment on
// Stripe's page, that did not go through, with the card issuer's reason.
func (m BillingMail) paymentFailed(link string) (string, string) {
	money := m.Currency + " " + moneyFormat(m.Amount)
	subject := fmt.Sprintf("Payment failed for invoice %s: %s", m.InvoiceNumber, m.AccountName)
	lead := fmt.Sprintf("Charging %s to the saved card for invoice %s, for the billing account %s, failed.", money, m.InvoiceNumber, m.AccountName)
	action := "Pay the invoice or update the card"
	if m.Method == checkoutPayment {
		lead = fmt.Sprintf("Paying %s for invoice %s, for the billing account %s, on Stripe's page did not go through.", money, m.InvoiceNumber, m.AccountName)
		action = "Pay the invoice"
	}
	parts := []string{lead}
	// PHP means to say that the card issuer gave no reason, but its mail's own null reason
	// hides those words from the view.
	if m.Reason != nil && *m.Reason != "" {
		parts = append(parts, "Reason: "+*m.Reason)
	}

	return subject, strings.Join(append(parts, action+": "+link, "You receive this as an owner of this billing account."), "\n\n") + "\n"
}

// paymentReminder is PaymentMail::reminder: an issued invoice still to pay, on its due
// date and 7 days after.
func (m BillingMail) paymentReminder(link string) (string, string) {
	money := m.Currency + " " + moneyFormat(m.Amount)
	subject := fmt.Sprintf("Invoice %s is due: %s", m.InvoiceNumber, m.AccountName)
	due := ""
	if m.DueAt != "" {
		due = ", due " + m.DueAt
	}
	lead := fmt.Sprintf("Invoice %s for the billing account %s has %s to pay%s.", m.InvoiceNumber, m.AccountName, money, due)

	return subject, strings.Join([]string{lead, "Pay the invoice or update the card: " + link, "You receive this as an owner of this billing account."}, "\n\n") + "\n"
}
