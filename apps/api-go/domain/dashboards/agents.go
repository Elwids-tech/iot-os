package dashboards

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/entities"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// What the agent tools need from dashboards (spec 004 US5, ADR-060): the check a portal
// save makes, the save itself with the version's origin, and dashboards found as the
// person sees them. Nothing here answers a request; domain/agents does.

// AgentOrigin is the origin a version saved by an agent records. A dashboard an agent
// creates starts restricted, with no shares: private to its person until they share it
// (ADR-064).
const AgentOrigin = "agent"

// AssistantOrigin is the origin of a version the portal's assistant saved for the person it
// talks to (spec 045 FR-032). What it creates starts private too.
const AssistantOrigin = "assistant"

// Problem is one reason a document fails the check: the field and the message a portal
// save would answer with.
type Problem struct{ Field, Message string }

// Check is the check a portal save makes (checkDocument), with its refusal as problems.
// The document comes back as it would be saved, each source's details filled in from
// its device's profile.
func Check(ctx context.Context, organization int64, document *php.Object, updating bool) (*php.Object, []Problem, error) {
	if invalid := rules.Validate(document, documentRules(updating)); invalid.Any() {
		var problems []Problem
		for _, field := range invalid.Fields() {
			for _, message := range invalid.Messages(field) {
				problems = append(problems, Problem{Field: field, Message: message})
			}
		}

		return nil, problems, nil
	}
	data := php.NewObject()
	for _, key := range documentFields {
		if value, found := document.Get(key); found {
			data.Set(key, value)
		}
	}
	problem, err := checked(ctx, organization, data)
	if err != nil {
		return nil, nil, err
	}
	if problem != nil {
		return nil, []Problem{{Field: problem.field, Message: problem.message}}, nil
	}

	return data, nil, nil
}

// Board is one dashboard of the organization as an agent's tool sees it: its document
// and what the person may do with it.
type Board struct {
	ID       int64
	UUID     string
	Name     string
	Revision int64
	Archived bool
	Access   string
	Folder   php.Value
	Tags     php.Value
	Widgets  php.Value
	Layouts  php.Value
	Defaults php.Value
	CanView  bool
	CanEdit  bool
}

// Find is the organization's dashboard with this UUID, or nil when there is none.
func Find(ctx context.Context, in *access.Context, uuid string) (*Board, error) {
	if !api.IsUUID(uuid) {
		return nil, nil
	}
	found, err := db.Select[row](ctx, selectRows+` where d.uuid = ?::uuid and d.organization_id = ?`, uuid, in.OrganizationID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	can, err := abilitiesOf(ctx, in, found[0])
	if err != nil {
		return nil, err
	}

	return boardOf(found[0], can), nil
}

func boardOf(dashboard row, can abilities) *Board {
	board := &Board{ID: dashboard.ID, UUID: dashboard.UUID, Name: dashboard.Name, Revision: dashboard.Revision, Archived: dashboard.ArchivedAt != nil, Access: dashboard.Access,
		Folder: name(dashboard.Folder), Tags: decoded(dashboard.Tags), Widgets: decoded(dashboard.Widgets), Layouts: decoded(dashboard.Layouts),
		Defaults: decoded(dashboard.Defaults), CanView: can.view, CanEdit: can.edit && dashboard.ArchivedAt == nil}
	if board.Tags == nil {
		board.Tags = php.List{}
	}
	if board.Widgets == nil {
		board.Widgets = php.List{}
	}

	return board
}

// Visible are the organization's dashboards the person may open, not archived, newest
// first, at most limit of them, those whose name, or the path or name of a place that shows
// them or of one above it, contains search when one is given.
func Visible(ctx context.Context, in *access.Context, search string, limit int) ([]*Board, error) {
	if !in.Can(authorization.DashboardView) {
		return nil, nil
	}
	query, args := selectRows+` where d.organization_id = ? and d.archived_at is null`, []any{in.OrganizationID}
	if search = strings.TrimSpace(search); search != "" {
		pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search) + "%"
		query += ` and (d.name ilike ?`
		args = append(args, pattern)
		if in.Can(entities.PermissionView) {
			query += ` or exists (select 1 from public.entity_dashboards a join public.entities e on e.id = a.entity_id
				join public.entities up on up.organization_id = e.organization_id and (up.id = e.id or starts_with(e.path, up.path || '/'))
				where a.dashboard_id = d.id and e.archived_at is null and up.archived_at is null and (up.name ilike ? or up.path ilike ?))`
			args = append(args, pattern, pattern)
		}
		query += `)`
	}
	rows, err := db.Select[row](ctx, query+` order by d.updated_at desc, d.id desc`, args...)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, each := range rows {
		ids = append(ids, each.ID)
	}
	levels, err := shares.Levels(ctx, in, ids...)
	if err != nil {
		return nil, err
	}
	var boards []*Board
	for _, each := range rows {
		can := abilitiesWith(in, each, levels[each.ID])
		if !can.view {
			continue
		}
		boards = append(boards, boardOf(each, can))
		if len(boards) == limit {
			break
		}
	}

	return boards, nil
}

// Panels are a stored document's panels as a reader sees them (normalize).
func Panels(widgets php.Value) (php.Value, error) {
	if widgets == nil {
		return php.List{}, nil
	}

	return normalize(widgets)
}

// ErrChanged is a save refused because the dashboard moved past the version it was
// read at, or was archived since.
var ErrChanged = errors.New("the dashboard changed since the proposal was prepared")

// CreateFor saves a checked document as a new dashboard of the person's, its first
// version recording the origin. It answers the new dashboard's UUID.
func CreateFor(ctx context.Context, in *access.Context, document *php.Object, origin string) (string, error) {
	made, err := create(ctx, in, document, &origin)
	if err != nil {
		return "", err
	}
	saved, _, err := load(ctx, made)

	return saved.UUID, err
}

// UpdateFor saves a checked document over a dashboard still at revision, the version
// recording the origin; ErrChanged when it is not, or is archived.
func UpdateFor(ctx context.Context, in *access.Context, id int64, document *php.Object, revision int64, origin string) error {
	err := update(ctx, in, id, document, revision, "dashboard.updated", nil, &origin)
	if input.AnswerOf(err) != nil {
		return ErrChanged
	}

	return err
}

// DeviceParameters are, for each of the organization's devices named, its name and the
// parameters of the profile it runs or last ran: their UUIDs by key.
type DeviceParameters struct {
	UUID  string
	Name  string
	ByKey map[string]string
	Has   map[string]bool
}

// ParametersOf reads DeviceParameters for the organization's devices among uuids.
func ParametersOf(ctx context.Context, organization int64, uuids []string) (map[string]DeviceParameters, error) {
	found := map[string]DeviceParameters{}
	if len(uuids) == 0 {
		return found, nil
	}
	devices, err := devicesNumbered(ctx, organization, uuids)
	if err != nil {
		return nil, err
	}
	for _, device := range devices {
		parameters := DeviceParameters{UUID: device.UUID, Name: device.Name, ByKey: map[string]string{}, Has: map[string]bool{}}
		if device.Profile != nil {
			listed, _ := php.ObjectOf(parametersIn(*device.Profile))
			if listed != nil {
				for _, at := range listed.Keys {
					parameter, _ := php.ObjectOf(listed.Values[at])
					uuid, isText := get(parameter, "uuid").(string)
					if !isText {
						continue
					}
					parameters.Has[uuid] = true
					if key, isKey := get(parameter, "key").(string); isKey {
						parameters.ByKey[key] = uuid
					}
				}
			}
		}
		found[device.UUID] = parameters
	}

	return found, nil
}

// CopyOnto is the board's panels and layouts rewritten from the device it shows onto
// another (Rewrite, as a device move copies a dashboard): each parameter of the source
// device maps to the other device's parameter with the same UUID, or else the same
// key; automations and geofences stay. Text panels are kept.
func CopyOnto(board *Board, from, onto DeviceParameters) (Rewritten, error) {
	keyOf := map[string]string{}
	for key, uuid := range from.ByKey {
		keyOf[uuid] = key
	}
	parameters := map[string]string{}
	for uuid := range from.Has {
		switch {
		case onto.Has[uuid]:
			parameters[uuid] = uuid
		case onto.ByKey[keyOf[uuid]] != "" && keyOf[uuid] != "":
			parameters[uuid] = onto.ByKey[keyOf[uuid]]
		}
	}
	references := map[string]string{}
	if all, ok := php.ObjectOf(board.Widgets); ok {
		for _, at := range all.Keys {
			widget, _ := php.ObjectOf(all.Values[at])
			config, _ := php.ObjectOf(get(widget, "config"))
			for _, field := range []string{"workflow_uuid", "geofence_uuid"} {
				if uuid, isText := get(config, field).(string); isText {
					references[uuid] = uuid
				}
			}
			for _, uuid := range LinksOf(widget) {
				references[uuid] = uuid
			}
		}
	}

	return Rewrite(board.Widgets, board.Layouts, map[string]string{from.UUID: onto.UUID}, parameters, references, false)
}
