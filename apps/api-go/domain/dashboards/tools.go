package dashboards

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/entities"
	"app/support/php"
	"app/support/rules"
)

// Dashboards as a tool lists, opens and saves them for a person: the agent tools
// (domain/agents) and the portal's assistant (domain/assistant) do it the same way.

func object(pairs ...php.Value) *php.Object {
	out := php.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		out.Set(pairs[i].(string), pairs[i+1])
	}

	return out
}

// Address is a dashboard's page in the portal.
func Address(portal string, in *access.Context, uuid string) string {
	return strings.TrimRight(portal, "/") + "/organizations/" + in.OrganizationUUID + "/dashboards/" + uuid
}

// ToolList answers `list_dashboards`.
func ToolList(ctx context.Context, in *access.Context, portal string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DashboardView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"search", "nullable|string|max:120"}, {"limit", "nullable|integer|min:1|max:50"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	limit, search := 20, ""
	if value := get(arguments, "limit"); value != nil && rules.String(value) != "" {
		limit = int(rules.Whole(value))
	}
	if value := get(arguments, "search"); value != nil {
		search = rules.String(value)
	}
	boards, err := Visible(ctx, in, search, limit)
	if err != nil {
		return nil, nil, err
	}
	var places []shownAt
	if in.Can(entities.PermissionView) {
		if places, err = placedOn(ctx, in); err != nil {
			return nil, nil, err
		}
	}
	listed := php.List{}
	var targets []string
	for _, board := range boards {
		shown, err := DevicesOf(board.Widgets)
		if err != nil {
			return nil, nil, err
		}
		one := object("uuid", board.UUID, "name", board.Name, "folder", board.Folder, "tags", board.Tags,
			"revision", php.Int(board.Revision), "devices", php.Int(len(shown)), "may_edit", board.CanEdit, "portal_url", Address(portal, in, board.UUID))
		on := php.List{}
		for _, place := range places {
			if place.Dashboard == board.UUID {
				on = append(on, place.Path)
			}
		}
		if len(on) > 0 {
			one.Set("places", on)
		}
		listed = append(listed, one)
		targets = append(targets, board.UUID)
	}

	return &devices.AgentResult{Data: object("dashboards", listed), Targets: targets}, nil, nil
}

// ToolFind is the dashboard a tool names, once the person may open it.
func ToolFind(ctx context.Context, in *access.Context, uuid string) (*Board, *devices.AgentRefusal, error) {
	board, err := Find(ctx, in, uuid)
	if err != nil {
		return nil, nil, err
	}
	if board == nil || !board.CanView {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}

	return board, nil, nil
}

// ToolEdit is the dashboard a save names, once the person may change it and it is still at
// the revision they read, or nil for a new one, once they may create dashboards.
func ToolEdit(ctx context.Context, in *access.Context, uuid string, revision int64) (*Board, *devices.AgentRefusal, error) {
	if uuid == "" {
		if !in.Can(authorization.DashboardCreate) {
			return nil, &devices.AgentRefusal{Denied: true}, nil
		}

		return nil, nil, nil
	}
	board, refusal, err := ToolFind(ctx, in, uuid)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if !board.CanEdit {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if revision != board.Revision {
		return nil, &devices.AgentRefusal{Status: http.StatusConflict,
			Message: "The dashboard is at revision " + strconv.FormatInt(board.Revision, 10) + " now. Read it again with get_dashboard and make the change on that."}, nil
	}

	return board, nil, nil
}

// Moved is what a tool answers when the dashboard changed between its read and its save.
var Moved = &devices.AgentRefusal{Status: http.StatusConflict,
	Message: "The dashboard changed while this was being saved. Read it again with get_dashboard and make the change on that."}

// Defaults are the view a new dashboard opens with in the portal (DEFAULT_VIEW).
func Defaults() *php.Object {
	return object("range", object("mode", "relative", "preset", "6h"), "timezone", "browser", "refresh", php.Int(5))
}

// Checked is a document as a save would keep it: checked as a portal save is, with the
// dashboard's own defaults, or the portal's for a new one, when it has none.
func Checked(ctx context.Context, in *access.Context, board *Board, document *php.Object) (*php.Object, []Problem, error) {
	if _, found := document.Get("widgets"); !found {
		document.Set("widgets", php.List{})
	}
	if _, found := document.Get("defaults"); !found {
		document.Set("defaults", Defaults())
		if board != nil && board.Defaults != nil {
			document.Set("defaults", board.Defaults)
		}
	}
	if board != nil {
		document.Set("revision", php.Int(board.Revision))
	}
	checked, problems, err := Check(ctx, in.OrganizationID, document, board != nil)
	if checked != nil {
		checked.Delete("revision")
	}

	return checked, problems, err
}

// SaveChecked saves a checked document as the person's: over the dashboard, or as a new
// one, private to them. ErrChanged when the dashboard moved on.
func SaveChecked(ctx context.Context, in *access.Context, board *Board, checked *php.Object, origin string) (*Board, error) {
	uuid := ""
	if board != nil {
		if err := UpdateFor(ctx, in, board.ID, checked, board.Revision, origin); err != nil {
			return nil, err
		}
		uuid = board.UUID
	} else {
		var err error
		if uuid, err = CreateFor(ctx, in, checked, origin); err != nil {
			return nil, err
		}
	}

	return Find(ctx, in, uuid)
}

/* ------------------------------------------------------------ who sees it */

// Audience is who can open a dashboard besides the person, and besides those who manage
// every dashboard.
type Audience struct {
	Everyone      bool
	People, Roles []string
}

// Alone is whether nobody else can.
func (a Audience) Alone() bool { return !a.Everyone && len(a.People) == 0 && len(a.Roles) == 0 }

// Object is the audience as the API shows it.
func (a Audience) Object() *php.Object {
	list := func(names []string) php.List {
		out := php.List{}
		for _, name := range names {
			out = append(out, name)
		}

		return out
	}

	return object("everyone", a.Everyone, "people", list(a.People), "roles", list(a.Roles))
}

// AudienceOf is who else can open a dashboard: everyone in the organization, or its owner
// and those it is shared with.
func AudienceOf(ctx context.Context, in *access.Context, board *Board) (Audience, error) {
	if board.Access != "restricted" {
		return Audience{Everyone: true}, nil
	}
	view, err := accessView(ctx, board.ID)
	if err != nil {
		return Audience{}, err
	}
	var found Audience
	named := func(one php.Value) string {
		if name, isText := one.(string); isText {
			return name
		}

		return "Someone"
	}
	person := func(by *php.Object) {
		if id := get(by, "id"); id != nil && rules.Whole(id) != in.User.ID {
			if name := named(get(by, "name")); !slices.Contains(found.People, name) {
				found.People = append(found.People, name)
			}
		}
	}
	if owner, isObject := php.ObjectOf(get(view, "owner")); isObject {
		person(owner)
	}
	shares, _ := php.ObjectOf(get(view, "shares"))
	for _, key := range shares.Keys {
		share, _ := php.ObjectOf(shares.Values[key])
		if get(share, "type") == "role" {
			found.Roles = append(found.Roles, named(get(share, "name")))
		} else {
			person(share)
		}
	}

	return found, nil
}
