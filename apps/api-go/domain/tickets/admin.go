package tickets

import (
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The team's queue in the admin app (the PHP AdminTicketController, spec 015 US2 and
// US6): super administrators only; everyone else, platform administrators included,
// gets 403. Path models are bound first, so a missing ticket is 404 for anyone.

// adminPerPage is AdminTicketController::PER_PAGE.
const adminPerPage = 50

// team is AdminTicketController::team.
func team(r *web.Request) (*authentication.User, *web.Response) {
	user := authentication.Current(r)
	if user == nil || !user.IsSuperAdmin {
		return nil, api.Message(http.StatusForbidden, "Only super administrators can work on tickets.")
	}

	return user, nil
}

// teamBound binds the path's ticket, and its attachment or person, as the PHP route
// binds them, then checks the team.
func teamBound(r *web.Request) (*authentication.User, *ticket, *web.Response) {
	ctx := r.Context()
	named := r.PathValue("ticket")
	found, err := db.Select[int64](ctx, `select id from public.support_tickets where uuid::text = ? limit 1`, named)
	if err != nil {
		return nil, nil, answer(r, err)
	}
	if len(found) == 0 {
		return nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Ticket+"] "+named))
	}
	if attachment := r.PathValue("attachment"); attachment != "" {
		known, err := db.Select[int](ctx, `select 1 from public.support_ticket_attachments where uuid::text = ? limit 1`, attachment)
		if err != nil {
			return nil, nil, answer(r, err)
		}
		if len(known) == 0 {
			return nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.TicketAttachment+"] "+attachment))
		}
	}
	if person := r.PathValue("user"); person != "" {
		known, err := db.Select[int](ctx, `select 1 from public.users where id::text = ? limit 1`, person)
		if err != nil {
			return nil, nil, answer(r, err)
		}
		if len(known) == 0 {
			return nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+person))
		}
	}
	user, refused := team(r)
	if refused != nil {
		return nil, nil, refused
	}
	t, err := find(ctx, found[0], false)
	if err != nil || t == nil {
		if err == nil {
			return nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Ticket+"] "+named))
		}

		return nil, nil, answer(r, err)
	}

	return user, t, nil
}

// adminResource is AdminTicketResource: everything, internal notes and working fields
// included.
type adminResource struct {
	UUID           string               `json:"uuid"`
	Number         int64                `json:"number"`
	Title          string               `json:"title"`
	Type           string               `json:"type"`
	Status         string               `json:"status"`
	Priority       string               `json:"priority"`
	Organization   *organizationSummary `json:"organization"`
	Assignee       *person              `json:"assignee"`
	AwaitingTeam   bool                 `json:"awaiting_team"`
	Revision       int64                `json:"revision"`
	Sequence       int64                `json:"sequence"`
	Context        contextSummary       `json:"context"`
	LastActivityAt string               `json:"last_activity_at"`
	CreatedAt      string               `json:"created_at"`
	ClosedAt       *string              `json:"closed_at"`
	People         []ticketPerson       `json:"people"`
	Timeline       []timelineItem       `json:"timeline"`
}

func showAdmin(r *web.Request, t *ticket, status int) *web.Response {
	ctx := r.Context()
	organization, err := organizationOf(ctx, t.OrganizationID)
	if err != nil {
		return answer(r, err)
	}
	assignee, err := personOf(ctx, t.AssigneeID)
	if err != nil {
		return answer(r, err)
	}
	on, err := people(ctx, t)
	if err != nil {
		return answer(r, err)
	}
	items, err := timeline(ctx, t, true)
	if err != nil {
		return answer(r, err)
	}

	return web.JSON(map[string]any{"data": adminResource{
		UUID: t.UUID, Number: t.ID, Title: t.Title, Type: t.Type, Status: t.Status, Priority: t.Priority,
		Organization: organization, Assignee: assignee, AwaitingTeam: t.AwaitingTeam && isOpen(t.Status),
		Revision: t.Revision, Sequence: t.Sequence, Context: contextOf(t.Context),
		LastActivityAt: api.Time(t.LastActivityAt), CreatedAt: api.Time(t.CreatedAt), ClosedAt: api.TimeOrNull(t.ClosedAt),
		People: on, Timeline: items,
	}}).WithStatus(status)
}

// awaiting is how many open tickets wait for the team.
func awaiting(r *web.Request) (int, error) {
	counted, err := db.Select[int](r.Context(), `select count(*) from public.support_tickets where awaiting_team and status in (`+openList()+`)`)
	if err != nil {
		return 0, err
	}

	return counted[0], nil
}

func openList() string { return "'" + strings.Join(openStatuses, "','") + "'" }

// adminSummary is AdminTicketSummaryResource: a ticket in the team's queue.
type adminSummary struct {
	UUID           string               `json:"uuid"`
	Number         int64                `json:"number"`
	Title          string               `json:"title"`
	Type           string               `json:"type"`
	Status         string               `json:"status"`
	Priority       string               `json:"priority"`
	Organization   *organizationSummary `json:"organization"`
	Reporter       candidate            `json:"reporter"`
	Assignee       *person              `json:"assignee"`
	AwaitingTeam   bool                 `json:"awaiting_team"`
	Unread         bool                 `json:"unread"`
	LastActivityAt string               `json:"last_activity_at"`
	CreatedAt      string               `json:"created_at"`
	ClosedAt       *string              `json:"closed_at"`
}

var adminListRules = [][2]string{
	{"state", "sometimes|in:open,closed,all"},
	{"status", "sometimes|array"},
	{"status.*", "in:" + strings.Join(statuses, ",")},
	{"type", "sometimes|in:" + strings.Join(types, ",")},
	{"priority", "sometimes|in:" + strings.Join(priorities, ",")},
	{"organization", "sometimes|uuid"},
	{"assignee", "sometimes|string|regex:/^(me|none|[0-9]{1,18})$/"},
	{"awaiting", "sometimes|boolean"},
	{"search", "sometimes|nullable|string|max:120"},
	{"page", "sometimes|integer|min:1"},
}

// AdminIndex is the team's queue: open tickets by default, those awaiting the team
// first, then by last activity.
func AdminIndex(r *web.Request) *web.Response {
	user, refused := team(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := queryFields(r, "state", "status", "type", "priority", "organization", "assignee", "awaiting", "search", "page")
	if invalid := rules.Validate(fields, adminListRules); invalid.Any() {
		return invalid.Response()
	}
	open := openList()
	where, args := `true`, []any{}
	if listed, isArray := php.ObjectOf(fields.Values["status"]); isArray {
		marks := make([]string, 0, len(listed.Keys))
		for _, key := range listed.Keys {
			marks = append(marks, "?")
			args = append(args, listed.Values[key])
		}
		if len(marks) == 0 {
			where += ` and false`
		} else {
			where += ` and t.status in (` + strings.Join(marks, ",") + `)`
		}
	} else {
		switch state, _ := fields.Values["state"].(string); state {
		case "", "open":
			where += ` and t.status in (` + open + `)`
		case "closed":
			where += ` and t.status not in (` + open + `)`
		}
	}
	for _, field := range []string{"type", "priority"} {
		if value, sent := fields.Values[field].(string); sent {
			where, args = where+` and t.`+field+` = ?`, append(args, value)
		}
	}
	if organization, sent := fields.Values["organization"].(string); sent {
		where, args = where+` and t.organization_id in (select id from public.organizations where uuid::text = ?)`, append(args, organization)
	}
	switch assignee, _ := fields.Values["assignee"].(string); assignee {
	case "":
	case "me":
		where, args = where+` and t.assignee_id = ?`, append(args, user.ID)
	case "none":
		where += ` and t.assignee_id is null`
	default:
		id, _ := strconv.ParseInt(assignee, 10, 64)
		where, args = where+` and t.assignee_id = ?`, append(args, id)
	}
	if value, sent := fields.Get("awaiting"); sent && rules.Truthy(value) {
		where += ` and t.awaiting_team and t.status in (` + open + `)`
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
		Unread           bool
		ReporterName     string
		ReporterEmail    string
		AssigneeName     *string
		OrganizationUUID *string
		OrganizationName *string
	}](ctx, `select t.id, t.uuid::text as uuid, t.organization_id, t.reporter_id, t.client_id::text as client_id, t.type, t.title, t.status, t.priority,
			t.assignee_id, t.context::text as context, t.revision, t.awaiting_team, t.last_activity_at, t.last_public_activity_at, t.last_public_actor_id,
			t.sequence, t.public_sequence, t.closed_at, t.created_at, t.updated_at,
			t.sequence > coalesce(rd.sequence, 0) as unread, u.name as reporter_name, u.email as reporter_email, a.name as assignee_name,
			o.uuid::text as organization_uuid, o.name as organization_name
		from public.support_tickets t left join public.support_ticket_reads rd on rd.ticket_id = t.id and rd.user_id = ?
			left join public.users u on u.id = t.reporter_id
			left join public.users a on a.id = t.assignee_id
			left join public.organizations o on o.id = t.organization_id and o.deleted_at is null
		where `+where+`
		order by case when t.awaiting_team and t.status in (`+open+`) then 0 else 1 end, t.last_activity_at desc, t.id desc limit ? offset ?`,
		append(append([]any{user.ID}, args...), adminPerPage, (page-1)*adminPerPage)...)
	if err != nil {
		return answer(r, err)
	}
	items := make([]adminSummary, len(rows))
	for i, row := range rows {
		item := adminSummary{UUID: row.UUID, Number: row.ID, Title: row.Title, Type: row.Type, Status: row.Status, Priority: row.Priority,
			Reporter:     candidate{ID: row.ReporterID, Name: row.ReporterName, Email: row.ReporterEmail},
			AwaitingTeam: row.AwaitingTeam && isOpen(row.Status), Unread: row.Unread,
			LastActivityAt: api.Time(row.LastActivityAt), CreatedAt: api.Time(row.CreatedAt), ClosedAt: api.TimeOrNull(row.ClosedAt)}
		if row.OrganizationUUID != nil {
			item.Organization = &organizationSummary{UUID: *row.OrganizationUUID, Name: *row.OrganizationName}
		}
		if row.AssigneeID != nil && row.AssigneeName != nil {
			item.Assignee = &person{ID: *row.AssigneeID, Name: *row.AssigneeName}
		}
		items[i] = item
	}
	waiting, err := awaiting(r)
	if err != nil {
		return answer(r, err)
	}
	listed := api.PaginateBare(r, items, total[0], page, adminPerPage)

	// The resource's `additional` meta is merged into the paginator's.
	return web.JSON(struct {
		Data  []adminSummary `json:"data"`
		Links api.PageLinks  `json:"links"`
		Meta  struct {
			api.PaginationMeta
			Awaiting int `json:"awaiting"`
		} `json:"meta"`
	}{Data: listed.Data, Links: listed.Links, Meta: struct {
		api.PaginationMeta
		Awaiting int `json:"awaiting"`
	}{listed.Meta, waiting}})
}

// AdminSummary is how many open tickets wait for the team, for the sidebar badge.
func AdminSummary(r *web.Request) *web.Response {
	if _, refused := team(r); refused != nil {
		return refused
	}
	waiting, err := awaiting(r)
	if err != nil {
		return answer(r, err)
	}

	return web.JSON(map[string]any{"data": map[string]int{"awaiting": waiting}})
}

// AdminShow is one ticket as the team sees it.
func AdminShow(r *web.Request) *web.Response {
	_, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}

	return showAdmin(r, t, http.StatusOK)
}

var adminUpdateRules = [][2]string{
	{"revision", "required|integer|min:1"},
	{"status", "sometimes|in:" + strings.Join(statuses, ",")},
	{"priority", "sometimes|in:" + strings.Join(priorities, ",")},
	{"type", "sometimes|in:" + strings.Join(types, ",")},
	{"title", "sometimes|string|min:3|max:150"},
	{"assignee_id", "sometimes|nullable|integer"},
}

// AdminUpdate changes status, priority, type, title or assignee under the revision.
func AdminUpdate(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, adminUpdateRules)
	var changes teamChanges
	if value, sent := fields.Get("assignee_id"); sent {
		changes.assigneeSent = true
		if value != nil && !invalid.Has("assignee_id") {
			id := rules.Whole(value)
			known, err := db.Select[int](r.Context(), `select 1 from public.users where id = ? and is_super_admin limit 1`, id)
			if err != nil {
				return answer(r, err)
			}
			if len(known) == 0 {
				invalid.Add("assignee_id", "The selected assignee id is invalid.")
			}
			changes.assignee = &id
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}
	text := func(name string) *string {
		if value, isText := fields.Values[name].(string); isText {
			return &value
		}

		return nil
	}
	changes.status, changes.priority, changes.kind = text("status"), text("priority"), text("type")
	if asked := text("title"); asked != nil {
		title, refused := titleOf(*asked)
		if refused != nil {
			return refused
		}
		changes.title = &title
	}
	revision, _ := fields.Get("revision")
	changed, err := update(r.Context(), user, t, changes, rules.Whole(revision))
	if err != nil {
		return answer(r, err)
	}

	return showAdmin(r, changed, http.StatusOK)
}

var adminMessageRules = append([][2]string{
	{"client_id", "required|uuid"},
	{"body", "nullable|string|max:10000"},
	{"internal", "sometimes|boolean"},
	{"status", "sometimes|nullable|in:" + strings.Join(statuses, ",")},
	{"revision", "required_with:status|nullable|integer|min:1"},
}, fileRules...)

// AdminMessage is a reply or an internal note, maybe setting the status in the same
// action.
func AdminMessage(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	fields, files := fieldsOf(r)
	if invalid := rules.Validate(fields, adminMessageRules); invalid.Any() {
		return invalid.Response()
	}
	values := replying{ClientID: fields.Values["client_id"].(string)}
	if body, isText := fields.Values["body"].(string); isText {
		values.Body = &body
	}
	as := teamReply{team: true}
	if value, sent := fields.Get("internal"); sent {
		as.internal = rules.Truthy(value)
	}
	if status, isText := fields.Values["status"].(string); isText {
		as.status = &status
	}
	if value, sent := fields.Get("revision"); sent && value != nil {
		revision := rules.Whole(value)
		as.revision = &revision
	}
	if err := replyAs(r.Context(), user, t, values, files, as); err != nil {
		return answer(r, err)
	}
	fresh, err := find(r.Context(), t.ID, false)
	if err != nil {
		return answer(r, err)
	}

	return showAdmin(r, fresh, http.StatusCreated)
}

// AdminRead marks the ticket read for the team member, everything up to the sequence
// given.
func AdminRead(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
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
	if err := markReadAsTeam(r.Context(), user.ID, t, shown); err != nil {
		return answer(r, err)
	}

	return web.NoContent()
}

// AdminAttachment is any file of the ticket, internal notes' included.
func AdminAttachment(r *web.Request) *web.Response {
	_, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	found, err := db.Select[struct {
		TicketID int64
		Path     string
		Name     string
		Mime     string
	}](r.Context(), `select ticket_id, path, name, mime from public.support_ticket_attachments where uuid::text = ?`, r.PathValue("attachment"))
	if err != nil {
		return answer(r, err)
	}
	if len(found) == 0 || found[0].TicketID != t.ID {
		return api.Message(http.StatusNotFound, "")
	}
	res, err := serve(r.Context(), found[0].Path, found[0].Name, found[0].Mime)
	if err != nil {
		return answer(r, err)
	}

	return res
}

// AdminPeople are members of the ticket's organization not on it yet.
func AdminPeople(r *web.Request) *web.Response {
	_, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	found, refused := candidates(r, t)
	if refused != nil {
		return refused
	}

	return web.JSON(map[string]any{"data": found})
}

// pathPerson is the path's `{user}`, which teamBound found.
func pathPerson(r *web.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("user"), 10, 64)

	return id
}

// AdminAddParticipant tags a member of the ticket's organization.
func AdminAddParticipant(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	changed, err := tag(r.Context(), user, t, pathPerson(r))
	if err != nil {
		return answer(r, err)
	}

	return showAdmin(r, changed, http.StatusOK)
}

// AdminRemoveParticipant removes someone tagged.
func AdminRemoveParticipant(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	if err := untag(r.Context(), user, t, pathPerson(r)); err != nil {
		return answer(r, err)
	}
	fresh, err := find(r.Context(), t.ID, false)
	if err != nil {
		return answer(r, err)
	}

	return showAdmin(r, fresh, http.StatusOK)
}

// AdminAssignees are the super administrators, who can be assigned tickets.
func AdminAssignees(r *web.Request) *web.Response {
	if _, refused := team(r); refused != nil {
		return refused
	}
	found, err := db.Select[candidate](r.Context(), `select id, name, email from public.users where is_super_admin order by name, id`)
	if err != nil {
		return answer(r, err)
	}
	if found == nil {
		found = []candidate{}
	}

	return web.JSON(map[string]any{"data": found})
}

// AdminDestroy deletes a ticket for good, for spam or one filed by mistake.
func AdminDestroy(r *web.Request) *web.Response {
	user, t, refused := teamBound(r)
	if refused != nil {
		return refused
	}
	if err := remove(r.Context(), user, t); err != nil {
		return answer(r, err)
	}

	return web.NoContent()
}
