// Package tickets is support tickets (spec 015): members file bug reports, feature
// requests and improvements in their organization, tag colleagues and reply with
// screenshots and PDFs; the platform's team, its super administrators, works them in
// the admin app. Everyone on a ticket is emailed about what happens on it. It is the
// PHP application's App\Domain\Support.
package tickets

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/db"

	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
)

// Statuses, in the PHP enum's order. A ticket is open until it is resolved or declined.
const (
	statusNew        = "new"
	statusInReview   = "in_review"
	statusNeedsInfo  = "needs_info"
	statusPlanned    = "planned"
	statusInProgress = "in_progress"
	statusResolved   = "resolved"
	statusDeclined   = "declined"
)

var statuses = []string{statusNew, statusInReview, statusNeedsInfo, statusPlanned, statusInProgress, statusResolved, statusDeclined}

// openStatuses are TicketStatus::openValues().
var openStatuses = []string{statusNew, statusInReview, statusNeedsInfo, statusPlanned, statusInProgress}

func isOpen(status string) bool { return slices.Contains(openStatuses, status) }

// statusLabel is TicketStatus::label().
func statusLabel(status string) (string, bool) {
	label, known := map[string]string{
		statusNew: "New", statusInReview: "In review", statusNeedsInfo: "Needs information", statusPlanned: "Planned",
		statusInProgress: "In progress", statusResolved: "Resolved", statusDeclined: "Declined",
	}[status]

	return label, known
}

// types are TicketType's values, with their labels.
var types = []string{"bug", "feature_request", "improvement"}

func typeLabel(kind string) string {
	return map[string]string{"bug": "Bug", "feature_request": "Feature request", "improvement": "Improvement"}[kind]
}

// priorities are TicketPriority's values.
var priorities = []string{"low", "normal", "high", "urgent"}

// Event kinds; priority and assignee are the team's working state, which people never see.
const (
	eventCreated            = "created"
	eventStatus             = "status"
	eventPriority           = "priority"
	eventType               = "type"
	eventTitle              = "title"
	eventAssignee           = "assignee"
	eventParticipantAdded   = "participant_added"
	eventParticipantRemoved = "participant_removed"
	eventParticipantLeft    = "participant_left"
)

func internalEvent(kind string) bool { return kind == eventPriority || kind == eventAssignee }

// maxParticipants is Tickets::MAX_PARTICIPANTS.
const maxParticipants = 10

// ticket is a row of support_tickets.
type ticket struct {
	ID                   int64
	UUID                 string
	OrganizationID       *int64
	ReporterID           int64
	ClientID             string
	Type                 string
	Title                string
	Status               string
	Priority             string
	AssigneeID           *int64
	Context              *string
	Revision             int64
	AwaitingTeam         bool
	LastActivityAt       time.Time
	LastPublicActivityAt time.Time
	LastPublicActorID    *int64
	Sequence             int64
	PublicSequence       int64
	ClosedAt             *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

const ticketColumns = `id, uuid::text as uuid, organization_id, reporter_id, client_id::text as client_id, type, title, status, priority, assignee_id,
	context::text as context, revision, awaiting_team, last_activity_at, last_public_activity_at, last_public_actor_id, sequence, public_sequence,
	closed_at, created_at, updated_at`

// find reads a ticket, locked for the rest of the transaction when lock is set.
func find(ctx context.Context, id int64, lock bool) (*ticket, error) {
	query := `select ` + ticketColumns + ` from public.support_tickets where id = ?`
	if lock {
		query += ` for update`
	}
	found, err := db.Select[ticket](ctx, query, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// current reads a request's ticket again, as find does. The team may have deleted it since
// the request found it: it is then refused as not found.
func current(ctx context.Context, t *ticket, lock bool) (*ticket, error) {
	found, err := find(ctx, t.ID, lock)
	if err == nil && found == nil {
		return nil, notFound()
	}

	return found, err
}

func notFound() error { return input.Refuse(api.Message(http.StatusNotFound, "Ticket not found.")) }

// isMember is TicketAccess::isMember.
func isMember(ctx context.Context, user int64, organization *int64) (bool, error) {
	if organization == nil {
		return false, nil
	}
	found, err := db.Select[int](ctx, `select 1 from public.organization_user where organization_id = ? and user_id = ? limit 1`, *organization, user)

	return len(found) > 0, err
}

// isPerson is TicketAccess::isPerson: the reporter or a participant.
func isPerson(ctx context.Context, user int64, t *ticket) (bool, error) {
	if t.ReporterID == user {
		return true, nil
	}
	found, err := db.Select[int](ctx, `select 1 from public.support_ticket_participants where ticket_id = ? and user_id = ? limit 1`, t.ID, user)

	return len(found) > 0, err
}

// canSeeAsPerson is TicketAccess::canSeeAsPerson: a current member of the ticket's
// organization who is on the ticket.
func canSeeAsPerson(ctx context.Context, user int64, t *ticket) (bool, error) {
	member, err := isMember(ctx, user, t.OrganizationID)
	if err != nil || !member {
		return false, err
	}

	return isPerson(ctx, user, t)
}

// person is someone a timeline or a change names.
type person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// personOf is Tickets::person: {id, name}, or nil for nobody or someone gone.
func personOf(ctx context.Context, id *int64) (*person, error) {
	if id == nil {
		return nil, nil
	}
	found, err := db.Select[person](ctx, `select id, name from public.users where id = ?`, *id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// attachmentItem is an attachment as a timeline lists it.
type attachmentItem struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	Size int64  `json:"size"`
}

// timelineItem is a message or a change on a ticket's timeline.
type timelineItem struct {
	Type        string           `json:"type"`
	Key         string           `json:"key"`
	CreatedAt   string           `json:"created_at"`
	Actor       *person          `json:"actor"`
	FromTeam    bool             `json:"from_team"`
	Internal    bool             `json:"internal"`
	Body        *string          `json:"body"`
	Attachments []attachmentItem `json:"attachments"`
	Event       *string          `json:"event"`
	From        json.RawMessage  `json:"from"`
	To          json.RawMessage  `json:"to"`
	Cause       *string          `json:"cause"`
	at          time.Time
	kind        int
	id          int64
}

// timeline is TicketView::timeline: messages and changes in the order they happened, a
// reply before the change it caused; internal notes and team-only changes for the team
// only.
func timeline(ctx context.Context, t *ticket, team bool) ([]timelineItem, error) {
	internal := ""
	if !team {
		internal = ` and m.internal = false`
	}
	messages, err := db.Select[struct {
		ID         int64
		UUID       string
		CreatedAt  time.Time
		AuthorID   *int64
		AuthorName *string
		FromTeam   bool
		Internal   bool
		Body       string
	}](ctx, `select m.id, m.uuid::text as uuid, m.created_at, u.id as author_id, u.name as author_name, m.from_team, m.internal, m.body
		from public.support_ticket_messages m left join public.users u on u.id = m.author_id where m.ticket_id = ?`+internal+` order by m.id`, t.ID)
	if err != nil {
		return nil, err
	}
	attachments, err := db.Select[struct {
		MessageID int64
		attachmentItem
	}](ctx, `select message_id, uuid::text as uuid, name, mime, size from public.support_ticket_attachments where ticket_id = ? order by id`, t.ID)
	if err != nil {
		return nil, err
	}
	items := []timelineItem{}
	for _, message := range messages {
		item := timelineItem{Type: "message", Key: "m-" + message.UUID, CreatedAt: api.Time(message.CreatedAt), FromTeam: message.FromTeam,
			Internal: message.Internal, Attachments: []attachmentItem{}, From: null, To: null, at: message.CreatedAt, kind: 0, id: message.ID}
		body := message.Body
		item.Body = &body
		if message.AuthorID != nil {
			item.Actor = &person{ID: *message.AuthorID, Name: *message.AuthorName}
		}
		for _, attachment := range attachments {
			if attachment.MessageID == message.ID {
				item.Attachments = append(item.Attachments, attachment.attachmentItem)
			}
		}
		items = append(items, item)
	}
	internal = ""
	if !team {
		internal = ` and e.internal = false`
	}
	events, err := db.Select[struct {
		ID        int64
		CreatedAt time.Time
		ActorID   *int64
		ActorName *string
		Internal  bool
		Kind      string
		From      *string
		To        *string
		Cause     *string
	}](ctx, `select e.id, e.created_at, u.id as actor_id, u.name as actor_name, e.internal, e.kind, e."from"::text as "from", e."to"::text as "to", e.cause
		from public.support_ticket_events e left join public.users u on u.id = e.actor_id where e.ticket_id = ?`+internal+` order by e.id`, t.ID)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		kind := event.Kind
		item := timelineItem{Type: "event", Key: "e-" + itoa(event.ID), CreatedAt: api.Time(event.CreatedAt), Internal: event.Internal,
			Attachments: []attachmentItem{}, Event: &kind, From: rawOrNull(event.From), To: rawOrNull(event.To), Cause: event.Cause,
			at: event.CreatedAt, kind: 1, id: event.ID}
		if event.ActorID != nil {
			item.Actor = &person{ID: *event.ActorID, Name: *event.ActorName}
		}
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b timelineItem) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		if a.kind != b.kind {
			return a.kind - b.kind
		}

		return int(a.id - b.id)
	})

	return items, nil
}

var null = json.RawMessage("null")

func rawOrNull(text *string) json.RawMessage {
	if text == nil {
		return null
	}

	return json.RawMessage(*text)
}

// ticketPerson is someone on a ticket.
type ticketPerson struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// people is TicketView::people: the reporter, then participants in the order they were
// tagged.
func people(ctx context.Context, t *ticket) ([]ticketPerson, error) {
	reporter, err := db.Select[ticketPerson](ctx, `select id, name, email, 'reporter' as role from public.users where id = ?`, t.ReporterID)
	if err != nil {
		return nil, err
	}
	participants, err := db.Select[ticketPerson](ctx, `select u.id, u.name, u.email, 'participant' as role from public.support_ticket_participants p
		join public.users u on u.id = p.user_id where p.ticket_id = ? order by p.id`, t.ID)
	if err != nil {
		return nil, err
	}

	return append(reporter, participants...), nil
}

// participantIDs are the participants in the order they were tagged.
func participantIDs(ctx context.Context, t *ticket) ([]int64, error) {
	return db.Select[int64](ctx, `select user_id from public.support_ticket_participants where ticket_id = ? order by id`, t.ID)
}

type organizationSummary struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func organizationOf(ctx context.Context, id *int64) (*organizationSummary, error) {
	if id == nil {
		return nil, nil
	}
	found, err := db.Select[organizationSummary](ctx, `select uuid::text as uuid, name from public.organizations where id = ? and deleted_at is null`, *id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

type contextSummary struct {
	Path      *string `json:"path"`
	UserAgent *string `json:"user_agent"`
	Screen    *string `json:"screen"`
	TimeZone  *string `json:"time_zone"`
}

// contextOf is TicketResource::contextSummary: each of the four as text, or null.
func contextOf(stored *string) contextSummary {
	var summary contextSummary
	if stored == nil {
		return summary
	}
	var context map[string]any
	if json.Unmarshal([]byte(*stored), &context) != nil {
		return summary
	}
	text := func(key string) *string {
		value, set := context[key]
		if !set || value == nil {
			return nil
		}
		var written string
		switch value := value.(type) {
		case string:
			written = value
		case bool:
			if value {
				written = "1"
			}
		default:
			encoded, _ := json.Marshal(value)
			written = string(encoded)
		}

		return &written
	}

	return contextSummary{Path: text("path"), UserAgent: text("user_agent"), Screen: text("screen"), TimeZone: text("time_zone")}
}

type abilities struct {
	Reply        bool `json:"reply"`
	Close        bool `json:"close"`
	EditTitle    bool `json:"edit_title"`
	ManagePeople bool `json:"manage_people"`
	Leave        bool `json:"leave"`
}

// ticketResource is TicketResource: a ticket as its reporter and participants see it.
type ticketResource struct {
	UUID           string               `json:"uuid"`
	Number         int64                `json:"number"`
	Title          string               `json:"title"`
	Type           string               `json:"type"`
	Status         string               `json:"status"`
	Organization   *organizationSummary `json:"organization"`
	Revision       int64                `json:"revision"`
	Sequence       int64                `json:"sequence"`
	Context        contextSummary       `json:"context"`
	LastActivityAt string               `json:"last_activity_at"`
	CreatedAt      string               `json:"created_at"`
	ClosedAt       *string              `json:"closed_at"`
	People         []ticketPerson       `json:"people"`
	Timeline       []timelineItem       `json:"timeline"`
	Abilities      abilities            `json:"abilities"`
}

func resourceOf(ctx context.Context, t *ticket, viewer *authentication.User) (*ticketResource, error) {
	organization, err := organizationOf(ctx, t.OrganizationID)
	if err != nil {
		return nil, err
	}
	on, err := people(ctx, t)
	if err != nil {
		return nil, err
	}
	items, err := timeline(ctx, t, false)
	if err != nil {
		return nil, err
	}
	reporter := t.ReporterID == viewer.ID

	return &ticketResource{
		UUID: t.UUID, Number: t.ID, Title: t.Title, Type: t.Type, Status: t.Status, Organization: organization,
		Revision: t.Revision, Sequence: t.PublicSequence, Context: contextOf(t.Context),
		LastActivityAt: api.Time(t.LastPublicActivityAt), CreatedAt: api.Time(t.CreatedAt), ClosedAt: api.TimeOrNull(t.ClosedAt),
		People: on, Timeline: items,
		Abilities: abilities{
			Reply: t.Status != statusDeclined, Close: reporter && isOpen(t.Status), EditTitle: reporter,
			ManagePeople: reporter && t.OrganizationID != nil, Leave: !reporter,
		},
	}, nil
}
