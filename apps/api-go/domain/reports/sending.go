package reports

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/outbox"
	"app/support/smtp"
)

// Sending an issued edition (FR-041, research R8). A row for each person and version is written
// before its email is queued, so a person gets a version once, however often somebody presses Send.
// An email that may have gone out is not repeated: it is shown as uncertain.

const (
	deliveryQueued    = "queued"
	deliverySent      = "sent"
	deliveryFailed    = "failed"
	deliveryUncertain = "uncertain"
	// deliveryTries is how often an email that was refused is tried.
	deliveryTries = 3
)

// Why an email did not go out.
const (
	cannotOpen     = "cannot_open"
	emailsOff      = "emails_off"
	notConfirmed   = "not_confirmed"
	membersOnly    = "members_only"
	theyStopped    = "stopped"
	takenOff       = "removed"
	newerIssued    = "replaced"
	refusedByMails = "refused"
)

// Delivery is what became of one person's email.
type Delivery struct {
	User   *Person `json:"user"`
	Email  *string `json:"email"`
	Status string  `json:"status"`
	Error  *string `json:"error"`
	SentAt *string `json:"sent_at"`
	SentBy *Person `json:"sent_by"`
}

const (
	onlyIssued = "Issue the edition first. Only an issued edition is sent."
	newerSent  = "A newer version of this edition was issued. Send that one."
	nobodyGets = "Nobody gets this report by email yet. Add people first."
)

// ShowDeliveries answers GET …/editions/{edition}/deliveries: to whom it was sent, and the result.
func ShowDeliveries(r *web.Request) *web.Response {
	_, report, found, refused := issuedToSend(r)
	if refused != nil {
		return refused
	}

	return answerDeliveries(r.Context(), report, found, http.StatusOK)
}

// issuedToSend is the path's issued edition, for somebody who may change the report.
func issuedToSend(r *web.Request) (*access.Context, *reportRow, *editionRow, *web.Response) {
	in, report, can, refused := opened(r)
	if refused != nil {
		return nil, nil, nil, refused
	}
	found, err := editionOf(r, report, can)
	switch {
	case err != nil:
		return nil, nil, nil, web.Fail(err)
	case found == nil:
		return nil, nil, nil, api.Message(http.StatusNotFound, "")
	case !can.Edit:
		return nil, nil, nil, api.Message(http.StatusForbidden, "")
	case found.State != issued:
		return nil, nil, nil, api.Message(http.StatusConflict, onlyIssued)
	}

	return in, report, found, nil
}

func answerDeliveries(ctx context.Context, report *reportRow, found *editionRow, status int) *web.Response {
	rows, err := db.Select[struct {
		UserID *int64
		Name   *string
		Email  *string
		Status string
		Error  *string
		SentAt *time.Time
		SentBy *int64
		Sender *string
	}](ctx, `select d.user_id, u.name, d.email, d.status, d.error, d.sent_at, d.sent_by, s.name as sender
		  from public.report_deliveries d left join public.users u on u.id = d.user_id left join public.users s on s.id = d.sent_by
		 where d.edition_id = ? order by d.email is not null, lower(coalesce(u.name, d.email)), d.id`, found.ID)
	if err != nil {
		return web.Fail(err)
	}
	listed := make([]Delivery, len(rows))
	for i, row := range rows {
		listed[i] = Delivery{User: person(row.UserID, row.Name), Email: row.Email, Status: row.Status, Error: row.Error, SentBy: person(row.SentBy, row.Sender)}
		if row.SentAt != nil {
			listed[i].SentAt = new(api.Time(*row.SentAt))
		}
	}
	waiting, err := db.SelectOne[int](ctx, `select count(*) from public.report_recipients t join public.organizations o on o.id = ?
		where t.report_id = ? and `+toSend, report.OrganizationID, report.ID, found.ID)
	if err != nil {
		return web.Fail(err)
	}

	// Unsent is how many Send would reach.
	return web.JSON(map[string]any{"data": map[string]any{"deliveries": listed, "unsent": waiting}}).WithStatus(status)
}

// toSend are the recipients t, in an organization o, who have not had an edition and may get it.
const toSend = `t.stopped_at is null and (t.email is null or o.report_email_outside)
	and not exists (select 1 from public.report_deliveries d where d.edition_id = ? and (d.user_id = t.user_id or d.email = t.email) and d.status <> 'failed')`

// SendEdition answers POST …/editions/{edition}/deliveries: it sends the edition to whoever gets the
// report and has not had this version.
func SendEdition(r *web.Request) *web.Response {
	in, report, found, refused := issuedToSend(r)
	if refused != nil {
		return refused
	}
	if found.Replaced {
		return api.Message(http.StatusConflict, newerSent)
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := lockedReport(ctx, report.ID); err != nil {
			return err
		}
		if count, err := db.SelectOne[int](ctx, `select count(*) from public.report_recipients where report_id = ? and removed_at is null`, report.ID); err != nil || count == 0 {
			if err == nil {
				err = input.Refuse(api.Message(http.StatusConflict, nobodyGets))
			}

			return err
		}
		_, err := deliver(ctx, in, report, found, nil)

		return err
	})
	if err != nil {
		return failed(err)
	}

	return answerDeliveries(r.Context(), report, found, http.StatusAccepted)
}

// deliver queues the edition for everybody who has not had it, in the transaction that holds the
// report, and is how many that are.
func deliver(ctx context.Context, in *access.Context, report *reportRow, one *editionRow, origin *string) (int, error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	queued, err := db.Select[int64](ctx, `insert into public.report_deliveries (edition_id, user_id, email, sent_by, created_at)
		select ?, t.user_id, t.email, ?, ? from public.report_recipients t join public.organizations o on o.id = ? where t.report_id = ? and `+toSend+`
		on conflict do nothing returning id`, one.ID, in.User.ID, now, report.OrganizationID, report.ID, one.ID)
	if err != nil {
		return 0, err
	}
	again, err := db.Select[int64](ctx, `update public.report_deliveries d set status = 'queued', attempts = 0, error = null, started_at = null, sent_by = ?
		  from public.report_recipients t join public.organizations o on o.id = ?
		 where d.edition_id = ? and d.status = 'failed' and t.report_id = ? and (d.user_id = t.user_id or d.email = t.email) and `+toSend+` returning d.id`,
		in.User.ID, report.OrganizationID, one.ID, report.ID, one.ID)
	if err != nil {
		return 0, err
	}
	queued = append(queued, again...)
	for _, id := range queued {
		if err := outbox.Dispatch(ctx, Deliver{Delivery: id}); err != nil {
			return 0, err
		}
	}
	if len(queued) == 0 {
		return 0, nil
	}
	details := detailsOf(one.period(), one.Version, origin)
	details["people"] = len(queued)

	return len(queued), audit.Record(ctx, entry("report.sent", in, report.ID, report.UUID, report.Title, details))
}

// Deliver is the job of one email, on the queue of the reports.
type Deliver struct {
	Delivery int64 `json:"delivery"`
}

func (Deliver) JobOptions() queue.Options {
	return queue.Options{Queue: "reports", Tries: deliveryTries + 1, Backoff: []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}, Timeout: 60 * time.Second}
}

type deliveryRow struct {
	ID        int64
	EditionID int64
	ReportID  int64
	UserID    *int64
	Email     *string
	Attempts  int
	StartedAt *time.Time
	// Token stops the emails to an address.
	Token   *string
	Stopped bool
	Removed bool
	Outside bool
}

// Handle notes that it begins before it sends. A note without an end is of a worker that stopped
// in between, and the email may have gone out.
func (j Deliver) Handle(ctx context.Context) error {
	var row *deliveryRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[deliveryRow](ctx, `select d.id, d.edition_id, e.report_id, d.user_id, d.email, d.attempts, d.started_at, t.stop_token::text as token,
				t.stopped_at is not null as stopped, t.id is null as removed, o.report_email_outside as outside
			  from public.report_deliveries d join public.report_editions e on e.id = d.edition_id join public.organizations o on o.id = e.organization_id and o.deleted_at is null
			  left join public.report_recipients t on t.report_id = e.report_id and (t.user_id = d.user_id or t.email = d.email)
			 where d.id = ? and d.status = 'queued' for update of d`, j.Delivery)
		if err != nil || len(found) == 0 {
			return err
		}
		if found[0].StartedAt != nil {
			return j.ends(ctx, deliveryUncertain, nil)
		}
		row = &found[0]
		_, err = db.Exec(ctx, `update public.report_deliveries set started_at = ?, attempts = attempts + 1 where id = ?`, date.Now(ctx).UTC().Truncate(time.Second), j.Delivery)

		return err
	})
	if err != nil || row == nil {
		return err
	}
	report, err := db.SelectOne[reportRow](ctx, selectReports+` where r.id = ?`, row.ReportID)
	if err != nil {
		return j.rests(ctx, err)
	}
	found, err := edition(ctx, row.ReportID, `e.id = ?`, row.EditionID)
	if err != nil || found == nil {
		return j.rests(ctx, err)
	}
	message, reason, err := row.message(ctx, &report, found)
	if err != nil {
		return j.rests(ctx, err)
	}
	if reason != "" {
		return j.ends(ctx, deliveryFailed, &reason)
	}
	if err := mail.Send(ctx, *message); err != nil {
		if maybeSent(err) {
			return j.ends(context.WithoutCancel(ctx), deliveryUncertain, nil)
		}
		if row.Attempts+1 >= deliveryTries {
			return j.ends(ctx, deliveryFailed, new(refusedByMails))
		}

		return j.rests(ctx, err)
	}

	return j.ends(context.WithoutCancel(ctx), deliverySent, nil)
}

// maybeSent is whether an email can have gone out although sending it ended with an error: the
// server had all of it and did not answer.
func maybeSent(err error) bool { return errors.Is(err, smtp.ErrUnconfirmed) }

// ends keeps the result.
func (j Deliver) ends(ctx context.Context, status string, reason *string) error {
	var sent *time.Time
	if status == deliverySent {
		sent = new(date.Now(ctx).UTC().Truncate(time.Second))
	}
	_, err := db.Exec(ctx, `update public.report_deliveries set status = ?, error = ?, sent_at = ?, started_at = null where id = ? and status = 'queued'`, status, reason, sent, j.Delivery)

	return err
}

// rests leaves an email that did not go out for the next try.
func (j Deliver) rests(ctx context.Context, cause error) error {
	_, err := db.Exec(context.WithoutCancel(ctx), `update public.report_deliveries set started_at = null where id = ? and status = 'queued'`, j.Delivery)

	return errors.Join(cause, err)
}

// Failed closes an email whose job gave up.
func (j Deliver) Failed(ctx context.Context, _ error) error {
	_, err := db.Exec(ctx, `update public.report_deliveries set status = case when started_at is null then 'failed' else 'uncertain' end,
		error = case when started_at is null then ? end, started_at = null where id = ? and status = 'queued'`, refusedByMails, j.Delivery)

	return err
}

// message is the email, or why there is none. A member's has a link and nothing of what the report
// says; somebody without an account gets the PDF and a link that stops these emails.
func (d *deliveryRow) message(ctx context.Context, report *reportRow, one *editionRow) (*mail.Message, string, error) {
	switch {
	case d.Removed:
		return nil, takenOff, nil
	case d.Stopped:
		return nil, theyStopped, nil
	case one.Replaced:
		// It waited for another try, and a correction was issued meanwhile.
		return nil, newerIssued, nil
	}
	held := &heldReport{reportRow: *report}
	portal, from, err := held.sender(ctx)
	if err != nil {
		return nil, "", err
	}
	content, err := one.issuedContent(ctx)
	if err != nil {
		return nil, "", err
	}
	organization, err := db.SelectOne[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.organizations where id = ?`, report.OrganizationID)
	if err != nil {
		return nil, "", err
	}
	what := content.Title + ", " + content.Period.Label
	message := &mail.Message{From: from, Subject: what}
	var text strings.Builder
	text.WriteString("The report “" + content.Title + "” of " + organization.Name + " for " + content.Period.Label + " is ready.")
	if one.Version > 1 {
		message.Subject += ", corrected"
		text.Reset()
		text.WriteString("The report “" + content.Title + "” of " + organization.Name + " for " + content.Period.Label + " was corrected. This version replaces the one before it.")
	}
	base := strings.TrimRight(portal, "/")
	if d.UserID != nil {
		can, err := report.mayOpen(ctx, *d.UserID)
		if err != nil {
			return nil, "", err
		}
		if !can {
			return nil, cannotOpen, nil
		}
		who, err := db.SelectOne[struct {
			Email     string
			Confirmed bool
			Wants     bool
		}](ctx, `select u.email, u.email_verified_at is not null as confirmed, coalesce(p.email_enabled and p.report_email, true) as wants
			from public.users u left join public.notification_preferences p on p.user_id = u.id where u.id = ?`, *d.UserID)
		switch {
		case err != nil:
			return nil, "", err
		case !who.Confirmed:
			return nil, notConfirmed, nil
		case !who.Wants:
			return nil, emailsOff, nil
		}
		message.To = []mail.Address{{Email: who.Email}}
		text.WriteString("\n\nRead it: " + base + "/organizations/" + organization.UUID + "/reports/" + report.UUID + "/" + one.UUID +
			"\n\nYou receive this because you are on the report's list. Stop it under Stop emails in the report's menu, or switch all report emails off in Settings → My notifications.\n")
		message.Text = text.String()

		return message, "", nil
	}
	if !d.Outside {
		return nil, membersOnly, nil
	}
	file, name, err := one.issuedFile(ctx)
	if err != nil {
		return nil, "", err
	}
	stop := base + "/report-emails/" + *d.Token
	message.To = []mail.Address{{Email: *d.Email}}
	message.Attachments = []mail.Attachment{mail.AttachData(file, name)}
	message.Headers = map[string]string{"List-Unsubscribe": "<" + stop + ">"}
	text.WriteString(" It is attached as a PDF.\n\nYou receive this because somebody at " + organization.Name + " added your address to this report. Stop these emails: " + stop + "\n")
	message.Text = text.String()

	return message, "", nil
}
