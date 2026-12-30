package reports

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"app/domain/authorization"
	"app/domain/branding"
	"app/support/settings"
)

// What the owner of a schedule is told by email: that a draft is there, once more when it waits,
// and that the schedule stopped. A mail has no figure: it can be forwarded, and the report cannot
// be taken back from it.

// The kinds of Tell.
const (
	tellReady    = "ready"
	tellReminder = "reminder"
	tellPaused   = "paused"
)

// Tell is the job that sends one of them, on the queue of the other emails.
type Tell struct {
	Report int64  `json:"report"`
	What   string `json:"what"`
}

func (Tell) JobOptions() queue.Options {
	return queue.Options{Queue: "alerts", Tries: 3, Backoff: []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}, Timeout: 30 * time.Second}
}

// Handle holds the schedule while it sends, so that two jobs do not tell the same twice. The report
// stays free: an email can take long, and somebody may be writing.
func (j Tell) Handle(ctx context.Context) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[int64](ctx, `select id from public.report_schedules where report_id = ? for update`, j.Report)
		if err != nil || len(locked) == 0 {
			// Whoever stopped the schedule or deleted the report wants no more of its emails.
			return err
		}
		rows, err := schedulesOf(ctx, j.Report)
		if err != nil {
			return err
		}
		held, err := loadedReport(ctx, j.Report)
		if err != nil {
			return err
		}
		if j.What == tellPaused {
			return held.tellPaused(ctx, rows[j.Report])
		}

		return held.tellDrafts(ctx, rows[j.Report], j.What == tellReminder)
	})
}

// tellDrafts names the scheduled drafts that are ready, in one message: the new ones once all of
// them are calculated, or in a reminder every one that waits.
func (h *heldReport) tellDrafts(ctx context.Context, row *scheduleRow, again bool) error {
	where := `e.told_at is null`
	if again {
		where = `e.told_at is not null`
	}
	waiting, err := db.Select[struct {
		ID         int64
		UUID       string
		StartsOn   time.Time
		EndsOn     time.Time
		Status     *string
		Calculated bool
		// HeldMessage is why it was not sent by itself.
		HeldMessage *string
		// Undecided is whether it may still be sent by itself, which SendItself decides and then tells.
		Undecided bool
	}](ctx, `select e.id, e.uuid::text as uuid, e.starts_on, e.ends_on, c.status, coalesce(c.status in ('ready', 'failed'), true) as calculated, e.held_message, ?::boolean and e.held_reason is null as undecided
		  from public.report_editions e left join public.report_calculations c on c.id = e.calculation_id
		 where e.report_id = ? and e.state = 'draft' and e.prepared_by_schedule and `+where+` order by e.starts_on`, row.Automatic && row.PausedReason == nil && !again, h.ID)
	if err != nil || len(waiting) == 0 {
		return err
	}
	var periods, why []string
	var ids []int64
	unread := false
	for _, one := range waiting {
		if one.Undecided || !one.Calculated && !again {
			// The last that is calculated tells of all.
			return nil
		}
		ids = append(ids, one.ID)
		unread = unread || one.Status != nil && *one.Status == calculationFailed
		periods = append(periods, span{one.StartsOn, one.EndsOn}.label(h.definition.Period.Unit))
		if one.HeldMessage != nil {
			why = append(why, periods[len(periods)-1]+": "+*one.HeldMessage)
		}
	}
	told := func() error {
		if again {
			return nil
		}
		_, err := db.Exec(ctx, `update public.report_editions set told_at = ? where id = any(?)`, date.Now(ctx).UTC().Truncate(time.Second), ids)

		return err
	}
	in, err := h.owner(ctx, row)
	if err != nil {
		return err
	}
	if in == nil {
		return told()
	}
	portal, from, err := h.sender(ctx)
	if err != nil {
		return err
	}
	link := address(portal, in, h.UUID, "")
	if len(waiting) == 1 {
		link = address(portal, in, h.UUID, waiting[0].UUID)
	}
	one, it := len(periods) == 1, "them"
	subject := h.Title + ": " + periods[0] + " is ready to review"
	var text strings.Builder
	switch {
	case one && again:
		it, subject = "it", h.Title+": "+periods[0]+" still waits for you"
		text.WriteString("The draft of “" + h.Title + "” for " + periods[0] + " is not issued yet.\n")
	case one:
		it = "it"
		text.WriteString("The draft of “" + h.Title + "” for " + periods[0] + " is ready.\n")
	default:
		subject = h.Title + ": " + counted(len(periods), "draft") + " ready to review"
		if again {
			subject = h.Title + ": " + counted(len(periods), "draft") + " still wait for you"
		}
		text.WriteString("These drafts of “" + h.Title + "” are ready and not issued yet:\n\n- " + strings.Join(periods, "\n- ") + "\n")
	}
	if len(why) > 0 {
		text.WriteString("\nIt was not sent by itself, and nobody but you was told.\n\n- " + strings.Join(why, "\n- ") + "\n")
	}
	if unread {
		text.WriteString("\nNot all figures could be read. Open the draft and read the figures again.\n")
	}
	text.WriteString("\nRead " + it + ", write what happened and what is needed, and issue " + it + ". People it is shared with to view see an edition once it is issued.\n\nOpen the report: " + link +
		"\n\nYou receive this because the report is prepared on your schedule. Change or stop it under Schedule… in the report's menu, or switch these emails off in Settings → My notifications.\n")

	if err := h.send(ctx, []int64{in.User.ID}, mail.Message{From: from, Subject: subject, Text: text.String()}); err != nil {
		return err
	}

	return told()
}

// tellPaused tells the owner that their drafts pile up, or, when the owner is gone, whoever manages
// the organization's reports.
func (h *heldReport) tellPaused(ctx context.Context, row *scheduleRow) error {
	if row.PausedReason == nil {
		return nil
	}
	uuid, err := db.SelectOne[string](ctx, `select uuid::text from public.organizations where id = ?`, h.OrganizationID)
	if err != nil {
		return err
	}
	portal, from, err := h.sender(ctx)
	if err != nil {
		return err
	}
	link := strings.TrimRight(portal, "/") + "/organizations/" + uuid + "/reports/" + h.UUID
	if *row.PausedReason == pausedByDrafts {
		if row.OwnerID == nil {
			return nil
		}

		return h.send(ctx, []int64{*row.OwnerID}, mail.Message{From: from, Subject: h.Title + " is no longer prepared: " + counted(maxDrafts, "draft") + " wait",
			Text: "“" + h.Title + "” has " + counted(maxDrafts, "draft") + " that nobody issued, so no more are prepared. None was deleted.\n\n" +
				"Issue or delete some, then start the schedule again under Schedule… in the report's menu.\n\nOpen the report: " + link +
				"\n\nYou receive this because the report is prepared on your schedule.\n"})
	}
	managers, err := authorization.Holders(ctx, h.OrganizationID, authorization.ReportManage)
	if err != nil {
		return err
	}
	who := "the person it was prepared for"
	if row.OwnerName != nil {
		who = *row.OwnerName
	}

	return h.send(ctx, managers, mail.Message{From: from, Subject: h.Title + " is no longer prepared",
		Text: "“" + h.Title + "” was prepared on a schedule for " + who + ", who left the organization, or may no longer see devices or change this report. Nothing is prepared in their name.\n\n" +
			"To go on, save its schedule: it is then prepared for you. Schedule… is in the report's menu.\n\nOpen the report: " + link +
			"\n\nYou receive this because you manage the reports of this organization.\n"})
}

// sender is the portal that a link opens and the name an email comes from, by the brand of the
// organization's account.
func (h *heldReport) sender(ctx context.Context) (portal string, from mail.Address, err error) {
	portal = settings.From(ctx).Portal
	accounts, err := db.Select[int64](ctx, `select billing_account_id from public.organizations where id = ? and billing_account_id is not null`, h.OrganizationID)
	if err != nil || len(accounts) == 0 {
		return portal, from, err
	}
	main, err := branding.MainURL(ctx, &accounts[0])
	if err != nil {
		return portal, from, err
	}
	if main != nil {
		portal = *main
	}
	brands, err := branding.InEffect(ctx, accounts)
	if brand, has := brands[accounts[0]]; has {
		from = mail.Address{Email: settings.From(ctx).MailFrom, Name: brand.ProductName}
	}

	return portal, from, err
}

// send is one email for each person, to a confirmed address, unless they switched email off.
func (h *heldReport) send(ctx context.Context, people []int64, message mail.Message) error {
	addresses, err := db.Select[string](ctx, `select u.email from public.users u left join public.notification_preferences p on p.user_id = u.id
		where u.id = any(?) and u.email_verified_at is not null and coalesce(p.email_enabled and p.report_email, true) order by u.id`, people)
	if err != nil {
		return err
	}
	for _, address := range addresses {
		message.To = []mail.Address{{Email: address}}
		if err := mail.Send(ctx, message); err != nil {
			return err
		}
	}

	return nil
}
