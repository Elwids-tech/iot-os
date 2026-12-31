package reports

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Who gets a report by email (FR-041). A member gets a link, so they must be able to open the
// report. Somebody without an account gets the PDF, and only where an administrator allowed that
// for the organization.

// maxRecipients is how many people a report is sent to.
const maxRecipients = 50

// StopLimit slows guessing at the links that stop emails.
var StopLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "ip", func(r *web.Request) string { return "report-emails:" + r.IP() })}}

// Recipient is one of them, a member or an address.
type Recipient struct {
	User  *Person `json:"user"`
	Email *string `json:"email"`
	// Stopped is whether they stopped these emails themselves.
	Stopped bool `json:"stopped"`
	// Reached is false for a member who may not open the report, and for an address while the
	// organization does not allow those.
	Reached bool `json:"reached"`
}

type recipientRow struct {
	ID        int64
	UserID    *int64
	Name      *string
	Email     *string
	StopToken string
	StoppedAt *time.Time
}

func recipientsOf(ctx context.Context, report int64) ([]recipientRow, error) {
	return db.Select[recipientRow](ctx, `select t.id, t.user_id, u.name, t.email, t.stop_token::text as stop_token, t.stopped_at
		  from public.report_recipients t left join public.users u on u.id = t.user_id
		 where t.report_id = ? and t.removed_at is null order by t.email is not null, lower(coalesce(u.name, t.email)), t.id`, report)
}

// outsideAllowed is whether people without an account may be sent a PDF.
func outsideAllowed(ctx context.Context, organization int64) (bool, error) {
	return db.SelectOne[bool](ctx, `select report_email_outside from public.organizations where id = ?`, organization)
}

// mayOpen is whether a member of the organization may open the report now.
func (r *reportRow) mayOpen(ctx context.Context, user int64) (bool, error) {
	in, err := personIn(ctx, user, r.OrganizationID)
	if err != nil || in == nil {
		return false, err
	}
	can, err := abilitiesOf(ctx, in, r)

	return can.view, err
}

// recipients are the report's as the API shows them.
func (r *reportRow) recipients(ctx context.Context) (map[string]any, error) {
	outside, err := outsideAllowed(ctx, r.OrganizationID)
	if err != nil {
		return nil, err
	}
	rows, err := recipientsOf(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	listed := make([]Recipient, len(rows))
	for i, row := range rows {
		listed[i] = Recipient{User: person(row.UserID, row.Name), Email: row.Email, Stopped: row.StoppedAt != nil, Reached: outside}
		if row.UserID != nil {
			if listed[i].Reached, err = r.mayOpen(ctx, *row.UserID); err != nil {
				return nil, err
			}
		}
	}

	return map[string]any{"recipients": listed, "outside": outside}, nil
}

// sharedBy is the path's report, for somebody who decides who gets it.
func sharedBy(r *web.Request) (*access.Context, *reportRow, *web.Response) {
	in, report, can, refused := opened(r)
	if refused == nil && !can.Share {
		refused = api.Message(http.StatusForbidden, "")
	}

	return in, report, refused
}

// ShowRecipients answers GET …/reports/{report}/recipients, also for somebody who may issue the
// report and so sends it to them.
func ShowRecipients(r *web.Request) *web.Response {
	_, report, can, refused := opened(r)
	if refused == nil && !can.Edit {
		refused = api.Message(http.StatusForbidden, "")
	}
	if refused != nil {
		return refused
	}

	return answerRecipients(r.Context(), report)
}

func answerRecipients(ctx context.Context, report *reportRow) *web.Response {
	shown, err := report.recipients(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}

// SaveRecipients answers PUT …/reports/{report}/recipients: the list replaced in one step. Whoever
// stopped the emails stays stopped when they are named again, also after they were taken off.
func SaveRecipients(r *web.Request) *web.Response {
	in, report, refused := sharedBy(r)
	if refused != nil {
		return refused
	}
	users, emails, refused := recipientsAsked(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := lockedReport(ctx, report.ID); err != nil {
			return err
		}
		if refused, err := acceptable(ctx, report, users, emails); err != nil || refused != nil {
			if refused != nil {
				err = input.Refuse(refused)
			}

			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		gone, err := changes(ctx, `delete from public.report_recipients where report_id = ? and stopped_at is null
			and not coalesce(user_id = any(?), false) and not coalesce(email = any(?), false)`, report.ID, users, emails)
		if err != nil {
			return err
		}
		added, err := changes(ctx, `insert into public.report_recipients (report_id, user_id, email, added_by, created_at)
			select ?, one.user_id, one.email, ?, ? from (select unnest(?::bigint[]) as user_id, null::varchar as email union all select null, unnest(?::varchar[])) one
			on conflict do nothing`, report.ID, in.User.ID, now, users, emails)
		if err != nil {
			return err
		}
		// Whoever stopped the emails is hidden instead, and is still stopped when they are named again.
		moved, err := changes(ctx, `update public.report_recipients t set removed_at = case when one.listed then null else ?::timestamptz end
			from (select id, coalesce(user_id = any(?), false) or coalesce(email = any(?), false) as listed from public.report_recipients where report_id = ?) one
			where one.id = t.id and one.listed = (t.removed_at is not null)`, now, users, emails, report.ID)
		if err != nil || !gone && !added && !moved {
			return err
		}

		// Addresses of people stay out of the activity log: it says how many, and the report who.
		return audit.Record(ctx, entry("report.recipients.updated", in, report.ID, report.UUID, report.Title, map[string]any{"members": len(users), "outside": len(emails)}))
	})
	if err != nil {
		return failed(err)
	}

	return answerRecipients(r.Context(), report)
}

// recipientsAsked are the members and the addresses a request names, each once.
func recipientsAsked(r *web.Request) (users []int64, emails []string, refused *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"recipients", "present|array|max:50"}, {"recipients.*", "array"},
		{"recipients.*.user_id", "nullable|integer"}, {"recipients.*.email", "nullable|string|email|max:255"}}); invalid.Any() {
		return nil, nil, invalid.Response()
	}
	users, emails = []int64{}, []string{}
	sent, _ := php.ObjectOf(fields.Values["recipients"])
	if sent == nil {
		return users, emails, nil
	}
	for _, key := range sent.Keys {
		one, _ := php.ObjectOf(sent.Values[key])
		if one == nil || (one.Values["user_id"] == nil) == (one.Values["email"] == nil) {
			invalid := &api.Invalid{}
			invalid.Add("recipients."+key, "Name a member or an email address.")

			return nil, nil, invalid.Response()
		}
		if id := one.Values["user_id"]; id != nil {
			if user := rules.Whole(id); !slices.Contains(users, user) {
				users = append(users, user)
			}
		} else if address := strings.ToLower(strings.TrimSpace(rules.String(one.Values["email"]))); !slices.Contains(emails, address) {
			emails = append(emails, address)
		}
	}

	return users, emails, nil
}

// acceptable refuses people who are not members, an address of a member, who gets a link instead,
// and new addresses while the organization does not allow them.
func acceptable(ctx context.Context, report *reportRow, users []int64, emails []string) (*web.Response, error) {
	invalid := &api.Invalid{}
	members, err := db.SelectOne[int](ctx, `select count(*) from public.organization_user where organization_id = ? and user_id = any(?)`, report.OrganizationID, users)
	if err != nil {
		return nil, err
	}
	if members < len(users) {
		invalid.Add("recipients", "Name only members of this organization, or an email address.")
	}
	if len(emails) > 0 {
		known, err := db.Select[string](ctx, `select u.name from public.users u join public.organization_user m on m.user_id = u.id and m.organization_id = ? where lower(u.email) = any(?) order by u.name`,
			report.OrganizationID, emails)
		if err != nil {
			return nil, err
		}
		if len(known) > 0 {
			invalid.Add("recipients", known[0]+" is a member. Choose them from the members, so that they get a link.")
		}
		outside, err := outsideAllowed(ctx, report.OrganizationID)
		if err != nil {
			return nil, err
		}
		if !outside {
			kept, err := db.SelectOne[int](ctx, `select count(*) from public.report_recipients where report_id = ? and removed_at is null and email = any(?)`, report.ID, emails)
			if err != nil {
				return nil, err
			}
			if kept < len(emails) {
				invalid.Add("recipients", "Reports of this organization are sent to members only. Somebody who may change the organization can allow other addresses in Settings.")
			}
		}
	}
	if invalid.Any() {
		return invalid.Response(), nil
	}

	return nil, nil
}

// ShowOwnEmails answers GET …/reports/{report}/unsubscribe: whether the member gets the report by
// email, and whether they stopped it.
func ShowOwnEmails(r *web.Request) *web.Response {
	in, report, _, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := db.Select[bool](r.Context(), `select stopped_at is not null from public.report_recipients where report_id = ? and user_id = ? and removed_at is null`, report.ID, in.User.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"listed": len(found) > 0, "stopped": len(found) > 0 && found[0]}})
}

// StopEmails answers POST …/reports/{report}/unsubscribe, and ResumeEmails its DELETE: a member
// stops getting the report by email, or gets it again.
func StopEmails(r *web.Request) *web.Response { return ownEmails(r, true) }

func ResumeEmails(r *web.Request) *web.Response { return ownEmails(r, false) }

func ownEmails(r *web.Request, stop bool) *web.Response {
	in, report, _, refused := opened(r)
	if refused != nil {
		return refused
	}
	var at *time.Time
	if stop {
		at = new(date.Now(r.Context()).UTC().Truncate(time.Second))
	}
	if _, err := db.Exec(r.Context(), `update public.report_recipients set stopped_at = ? where report_id = ? and user_id = ? and removed_at is null and (stopped_at is null) = ?`,
		at, report.ID, in.User.ID, stop); err != nil {
		return web.Fail(err)
	}

	return ShowOwnEmails(r)
}

// ShowStop answers GET /v1/report-emails/{token}: what the link in an email to somebody without an
// account would stop. It names the report and shows nothing of it. Opening the link stops nothing,
// because mail programs open links by themselves.
func ShowStop(r *web.Request) *web.Response {
	return stopped(r, `select r.title, o.name as organization, t.stopped_at is not null as stopped
		from public.report_recipients t join public.reports r on r.id = t.report_id join public.organizations o on o.id = r.organization_id and o.deleted_at is null
		where t.stop_token::text = ? and t.email is not null`, r.PathValue("token"))
}

// Stop answers POST /v1/report-emails/{token}: no more emails of this report to this address.
func Stop(r *web.Request) *web.Response {
	return stopped(r, `with one as (update public.report_recipients set stopped_at = coalesce(stopped_at, ?) where stop_token::text = ? and email is not null returning report_id)
		select r.title, o.name as organization, true as stopped from one join public.reports r on r.id = one.report_id join public.organizations o on o.id = r.organization_id`,
		date.Now(r.Context()).UTC().Truncate(time.Second), r.PathValue("token"))
}

func stopped(r *web.Request, statement string, args ...any) *web.Response {
	found, err := db.Select[struct {
		Title        string `json:"title"`
		Organization string `json:"organization"`
		Stopped      bool   `json:"stopped"`
	}](r.Context(), statement, args...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "")
	}

	return web.JSON(map[string]any{"data": found[0]}).WithHeader("Cache-Control", "no-store, private")
}

// ShowEmailSetting answers GET …/settings/report-email.
func ShowEmailSetting(r *web.Request) *web.Response {
	outside, err := outsideAllowed(r.Context(), access.In(r.Context()).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"outside": outside}})
}

// UpdateEmailSetting answers PUT …/settings/report-email: whether people without an account may be
// sent a report's PDF. Switched off, addresses stay on the reports and nothing goes to them.
func UpdateEmailSetting(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), "Organization.update"); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"outside", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	outside := rules.Truthy(fields.Values["outside"])
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		changed, err := changes(ctx, `update public.organizations set report_email_outside = ?, report_email_outside_changed_at = ?, updated_at = ? where id = ? and report_email_outside <> ?`,
			outside, now, now, in.OrganizationID, outside)
		if err != nil || !changed {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "organization.report_email.updated", Organization: &in.OrganizationID, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: php.Organization, ID: in.OrganizationID, UUID: in.OrganizationUUID, Name: in.OrganizationName},
			Details: map[string]any{"outside": outside}, Changed: map[string]any{"outside": outside}, Old: map[string]any{"outside": !outside}})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"outside": outside}})
}
