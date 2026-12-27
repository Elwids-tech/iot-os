package tickets

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The people's routes (the PHP TicketController, TicketMessageController and
// TicketParticipantController): the reporter and the members they tagged. A ticket
// another member cannot see answers 404, never 403.

// perPage is TicketController::PER_PAGE.
const perPage = 25

// SupportTickets is `throttle:support-tickets`: ten new tickets an hour for each person.
var SupportTickets = api.Throttle{Name: "support-tickets", Rules: []api.Rule{{Max: 10, Every: time.Hour, By: "user", Key: personKey("support-tickets-user:")}}}

// SupportMessages is `throttle:support-messages`: sixty replies an hour for each person.
var SupportMessages = api.Throttle{Name: "support-messages", Rules: []api.Rule{{Max: 60, Every: time.Hour, By: "user", Key: personKey("support-messages-user:")}}}

func personKey(prefix string) func(r *web.Request) string {
	return func(r *web.Request) string {
		if user := authentication.Current(r); user != nil {
			return prefix + strconv.FormatInt(user.ID, 10)
		}

		return prefix + r.IP()
	}
}

// answer turns an action's outcome into a response: a refusal as it is, anything else
// as a server error.
func answer(r *web.Request, err error) *web.Response {
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	r.Report(err)

	return api.ServerError()
}

// bound is the path's ticket, for someone who may see it as a person on it: in this
// organization, a current member, its reporter or a participant.
func bound(r *web.Request) (*access.Context, *ticket, *web.Response) {
	in := access.In(r.Context())
	t, err := find(r.Context(), in.Ticket.ID, false)
	if err != nil || t == nil {
		if err == nil {
			return nil, nil, api.Message(http.StatusNotFound, "Ticket not found.")
		}

		return nil, nil, answer(r, err)
	}
	visible := t.OrganizationID != nil && *t.OrganizationID == in.OrganizationID
	if visible {
		if visible, err = canSeeAsPerson(r.Context(), in.User.ID, t); err != nil {
			return nil, nil, answer(r, err)
		}
	}
	if !visible {
		return nil, nil, api.Message(http.StatusNotFound, "Ticket not found.")
	}

	return in, t, nil
}

func showTicket(r *web.Request, t *ticket, status int) *web.Response {
	resource, err := resourceOf(r.Context(), t, access.In(r.Context()).User)
	if err != nil {
		return answer(r, err)
	}

	return web.JSON(map[string]any{"data": resource}).WithStatus(status)
}

// summary is TicketSummaryResource: a ticket in a person's Support list, with times of
// public activity only.
type summary struct {
	UUID           string  `json:"uuid"`
	Number         int64   `json:"number"`
	Title          string  `json:"title"`
	Type           string  `json:"type"`
	Status         string  `json:"status"`
	Role           string  `json:"role"`
	Reporter       person  `json:"reporter"`
	Unread         bool    `json:"unread"`
	LastActivityAt string  `json:"last_activity_at"`
	CreatedAt      string  `json:"created_at"`
	ClosedAt       *string `json:"closed_at"`
}

var listRules = [][2]string{
	{"status", "sometimes|in:open,closed,all"},
	{"type", "sometimes|in:" + strings.Join(types, ",")},
	{"search", "sometimes|nullable|string|max:120"},
	{"page", "sometimes|integer|min:1"},
}

// queryFields are a query's values as the validator reads them.
func queryFields(r *web.Request, names ...string) *php.Object {
	query, fields := api.Query(r), php.NewObject()
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// Index is the tickets you filed or were tagged on in this organization, open first.
func Index(r *web.Request) *web.Response {
	ctx, in := r.Context(), access.In(r.Context())
	fields := queryFields(r, "status", "type", "search", "page")
	if invalid := rules.Validate(fields, listRules); invalid.Any() {
		return invalid.Response()
	}
	where, args := `t.organization_id = ? and (t.reporter_id = ? or exists (select 1 from public.support_ticket_participants p where p.ticket_id = t.id and p.user_id = ?))`,
		[]any{in.OrganizationID, in.User.ID, in.User.ID}
	open := "'" + strings.Join(openStatuses, "','") + "'"
	switch status, _ := fields.Values["status"].(string); status {
	case "open":
		where += ` and t.status in (` + open + `)`
	case "closed":
		where += ` and t.status not in (` + open + `)`
	}
	if kind, sent := fields.Values["type"].(string); sent {
		where, args = where+` and t.type = ?`, append(args, kind)
	}
	if search, sent := fields.Values["search"].(string); sent {
		clause, more := searchOf(search)
		where, args = where+clause, append(args, more...)
	}
	total, err := db.Select[int](ctx, `select count(*) from public.support_tickets t where `+where, args...)
	if err != nil {
		return answer(r, err)
	}
	page := api.PageNumber(r)
	rows, err := db.Select[struct {
		ticket
		Unread       bool
		ReporterName string
	}](ctx, `select t.id, t.uuid::text as uuid, t.organization_id, t.reporter_id, t.client_id::text as client_id, t.type, t.title, t.status, t.priority,
			t.assignee_id, t.context::text as context, t.revision, t.awaiting_team, t.last_activity_at, t.last_public_activity_at, t.last_public_actor_id,
			t.sequence, t.public_sequence, t.closed_at, t.created_at, t.updated_at,
			t.public_sequence > coalesce(rd.public_sequence, 0) as unread, u.name as reporter_name
		from public.support_tickets t left join public.support_ticket_reads rd on rd.ticket_id = t.id and rd.user_id = ?
			left join public.users u on u.id = t.reporter_id
		where `+where+`
		order by case when t.status in (`+open+`) then 0 else 1 end, t.last_public_activity_at desc, t.id desc limit ? offset ?`,
		append(append([]any{in.User.ID}, args...), perPage, (page-1)*perPage)...)
	if err != nil {
		return answer(r, err)
	}
	items := make([]summary, len(rows))
	for i, row := range rows {
		role := "participant"
		if row.ReporterID == in.User.ID {
			role = "reporter"
		}
		items[i] = summary{UUID: row.UUID, Number: row.ID, Title: row.Title, Type: row.Type, Status: row.Status, Role: role,
			Reporter: person{ID: row.ReporterID, Name: row.ReporterName}, Unread: row.Unread,
			LastActivityAt: api.Time(row.LastPublicActivityAt), CreatedAt: api.Time(row.CreatedAt), ClosedAt: api.TimeOrNull(row.ClosedAt)}
	}

	return web.JSON(api.PaginateBare(r, items, total[0], page, perPage))
}

// likeEscaped is the search text with `\`, `%` and `_` taken literally.
func likeEscaped(text string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
}

// searchOf is TicketController::search: the title, or a ticket's number with or
// without "#".
func searchOf(search string) (string, []any) {
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	if search == "" {
		return "", nil
	}
	clause, args := ` and (lower(t.title) like ?`, []any{"%" + likeEscaped(strings.ToLower(search)) + "%"}
	number := strings.TrimLeft(search, "#")
	digits := number != ""
	for _, c := range number {
		digits = digits && c >= '0' && c <= '9'
	}
	if digits && len(number) <= 18 {
		parsed, _ := strconv.ParseInt(number, 10, 64)
		clause, args = clause+` or t.id = ?`, append(args, parsed)
	}

	return clause + `)`, args
}

var storeRules = append([][2]string{
	{"client_id", "required|uuid"},
	{"type", "required|in:" + strings.Join(types, ",")},
	{"title", "required|string|min:3|max:150"},
	{"body", "nullable|string|max:10000"},
	{"context", "sometimes|array:path,user_agent,screen,time_zone"},
	{"context.path", "nullable|string|max:500|starts_with:/"},
	{"context.user_agent", "nullable|string|max:500"},
	{"context.screen", "nullable|string|max:20"},
	{"context.time_zone", "nullable|string|max:64"},
}, fileRules...)

// Store files a bug report, feature request or improvement.
func Store(r *web.Request) *web.Response {
	ctx, in := r.Context(), access.In(r.Context())
	member, err := isMember(ctx, in.User.ID, &in.OrganizationID)
	if err != nil {
		return answer(r, err)
	}
	if !member {
		return api.Message(http.StatusForbidden, "Only members of this organization can file tickets here.")
	}
	fields, files := fieldsOf(r)
	if invalid := rules.Validate(fields, storeRules); invalid.Any() {
		return invalid.Response()
	}
	title, refused := titleOf(fields.Values["title"].(string))
	if refused != nil {
		return refused
	}
	values := filing{ClientID: fields.Values["client_id"].(string), Type: fields.Values["type"].(string), Title: title}
	if body, isText := fields.Values["body"].(string); isText {
		values.Body = &body
	}
	if context, sent := fields.Get("context"); sent {
		values.Context = encodedContext(context)
	}
	made, err := file(ctx, in.User, in.OrganizationID, values, files)
	if err != nil {
		return answer(r, err)
	}

	return showTicket(r, made, http.StatusCreated)
}

// titleOf is TicketController::title: runs of space become one, and three characters
// must be left.
func titleOf(title string) (string, *web.Response) {
	var collapsed strings.Builder
	space := false
	for _, c := range title {
		if unicode.IsSpace(c) {
			space = true

			continue
		}
		if space && collapsed.Len() > 0 {
			collapsed.WriteByte(' ')
		}
		space = false
		collapsed.WriteRune(c)
	}
	title = strings.Trim(collapsed.String(), " \t\n\r\x00\x0B")
	if utf8.RuneCountInString(title) < 3 {
		return "", api.Refused("title", "Give the ticket a title of at least 3 characters.")
	}

	return title, nil
}

// Summary is how many of your tickets in this organization have news for you.
func Summary(r *web.Request) *web.Response {
	in := access.In(r.Context())
	unread, err := db.Select[int](r.Context(), `select count(*) from public.support_tickets t
		left join public.support_ticket_reads rd on rd.ticket_id = t.id and rd.user_id = ?
		where t.organization_id = ? and (t.reporter_id = ? or exists (select 1 from public.support_ticket_participants p where p.ticket_id = t.id and p.user_id = ?))
			and t.public_sequence > coalesce(rd.public_sequence, 0)`, in.User.ID, in.OrganizationID, in.User.ID, in.User.ID)
	if err != nil {
		return answer(r, err)
	}

	return web.JSON(map[string]any{"data": map[string]int{"unread": unread[0]}})
}

// Show is one ticket.
func Show(r *web.Request) *web.Response {
	_, t, refused := bound(r)
	if refused != nil {
		return refused
	}

	return showTicket(r, t, http.StatusOK)
}

var updateRules = [][2]string{
	{"title", "sometimes|string|min:3|max:150"},
	{"status", "sometimes|in:" + statusResolved},
}

const alreadyClosed = "This ticket is already closed."

// Update is the reporter renaming their ticket or closing it as resolved.
func Update(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	if t.ReporterID != in.User.ID {
		return api.Message(http.StatusForbidden, "Only the reporter can change this ticket.")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, updateRules); invalid.Any() {
		return invalid.Response()
	}
	var title, status *string
	if asked, isText := fields.Values["status"].(string); isText {
		if !isOpen(t.Status) {
			return api.Refused("status", alreadyClosed)
		}
		status = &asked
	}
	if asked, isText := fields.Values["title"].(string); isText {
		renamed, refused := titleOf(asked)
		if refused != nil {
			return refused
		}
		title = &renamed
	}
	changed, err := rename(r.Context(), in.User, t, title, status)
	if err != nil {
		return answer(r, err)
	}

	return showTicket(r, changed, http.StatusOK)
}

// Read marks the ticket read, up to the `sequence` the page showed when given.
func Read(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"sequence", "sometimes|integer|min:0"}}); invalid.Any() {
		return invalid.Response()
	}
	var shown *int64
	if value, sent := fields.Get("sequence"); sent && value != nil {
		whole := rules.Whole(value)
		shown = &whole
	}
	if err := markRead(r.Context(), in.User.ID, t, shown); err != nil {
		return answer(r, err)
	}

	return web.NoContent()
}

// Attachment is a file of a message the person may see.
func Attachment(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	if in.Attachment.TicketID != t.ID {
		return api.Message(http.StatusNotFound, "")
	}
	found, err := db.Select[struct {
		Path     string
		Name     string
		Mime     string
		Internal bool
	}](r.Context(), `select a.path, a.name, a.mime, m.internal from public.support_ticket_attachments a
		join public.support_ticket_messages m on m.id = a.message_id where a.id = ?`, in.Attachment.ID)
	if err != nil {
		return answer(r, err)
	}
	if len(found) == 0 || found[0].Internal {
		return api.Message(http.StatusNotFound, "")
	}
	res, err := serve(r.Context(), found[0].Path, found[0].Name, found[0].Mime)
	if err != nil {
		return answer(r, err)
	}

	return res
}

// People are members of the ticket's organization the reporter can tag.
func People(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	if t.ReporterID != in.User.ID {
		return api.Message(http.StatusForbidden, "Only the reporter can tag people.")
	}
	found, refused := candidates(r, t)
	if refused != nil {
		return refused
	}

	return web.JSON(map[string]any{"data": found})
}

type candidate struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// candidates is TicketController::candidates: members of the ticket's organization who
// are not on it yet, twenty at most.
func candidates(r *web.Request, t *ticket) ([]candidate, *web.Response) {
	fields := queryFields(r, "search")
	if invalid := rules.Validate(fields, [][2]string{{"search", "sometimes|nullable|string|max:120"}}); invalid.Any() {
		return nil, invalid.Response()
	}
	if t.OrganizationID == nil {
		return []candidate{}, nil
	}
	search, _ := fields.Values["search"].(string)
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	where, args := ``, []any{*t.OrganizationID, t.ReporterID, t.ID}
	if search != "" {
		like := "%" + likeEscaped(strings.ToLower(search)) + "%"
		where, args = ` and (lower(u.name) like ? or lower(u.email) like ?)`, append(args, like, like)
	}
	found, err := db.Select[candidate](r.Context(), `select u.id, u.name, u.email from public.users u
		join public.organization_user m on m.user_id = u.id
		where m.organization_id = ? and u.id != ? and u.id not in (select user_id from public.support_ticket_participants where ticket_id = ?)`+where+`
		order by u.name, u.id limit 20`, args...)
	if err != nil {
		return nil, answer(r, err)
	}
	if found == nil {
		found = []candidate{}
	}

	return found, nil
}

var replyRules = append([][2]string{
	{"client_id", "required|uuid"},
	{"body", "nullable|string|max:10000"},
}, fileRules...)

// Reply is a reply with text, attachments or both; it answers the updated ticket.
func Reply(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	fields, files := fieldsOf(r)
	if invalid := rules.Validate(fields, replyRules); invalid.Any() {
		return invalid.Response()
	}
	values := replying{ClientID: fields.Values["client_id"].(string)}
	if body, isText := fields.Values["body"].(string); isText {
		values.Body = &body
	}
	if err := reply(r.Context(), in.User, t, values, files); err != nil {
		return answer(r, err)
	}
	fresh, err := find(r.Context(), t.ID, false)
	if err != nil {
		return answer(r, err)
	}

	return showTicket(r, fresh, http.StatusCreated)
}

// Tag adds a member of the organization to the ticket.
func Tag(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	if t.ReporterID != in.User.ID {
		return api.Message(http.StatusForbidden, "Only the reporter can tag people.")
	}
	changed, err := tag(r.Context(), in.User, t, *in.Person)
	if err != nil {
		return answer(r, err)
	}

	return showTicket(r, changed, http.StatusOK)
}

// Untag removes a participant, or is someone leaving the ticket themself.
func Untag(r *web.Request) *web.Response {
	in, t, refused := bound(r)
	if refused != nil {
		return refused
	}
	if t.ReporterID != in.User.ID && in.User.ID != *in.Person {
		return api.Message(http.StatusForbidden, "Only the reporter can remove people.")
	}
	if err := untag(r.Context(), in.User, t, *in.Person); err != nil {
		return answer(r, err)
	}

	return web.NoContent()
}
