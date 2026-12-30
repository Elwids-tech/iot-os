package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/figures"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Dashboards drafted in the conversation (spec 045 US5, ADR-069). The model says what each
// panel shows and how it looks; the platform builds the document with the rules of Add panel
// and checks it as a save in the portal is. Nothing is saved by drafting: the person sees the
// draft as the dashboard it would be, asks for more, and saves or discards it. Changes to a
// dashboard they are editing go to their editor.
//
// A draft is the pending proposal of its dashboard's subject, with the whole document. The
// next change is made on it and takes its place. The draft of a dashboard there is none of
// yet goes by its subject's id until it is saved.

const (
	listDashboardsTool = "list_dashboards"
	getDashboardTool   = "get_dashboard"
	draftDashboardTool = "draft_dashboard"
	decideDraftTool    = "decide_draft"
	// changeSection is a draft to save, panelsSection changes for the open editor.
	changeSection = "dashboard_change"
	panelsSection = "dashboard_panels"
	// maxPanelsAtOnce is how many panels one call may add or change.
	maxPanelsAtOnce = 20
	// maxPanelReadings is how many readings a panel is given at once: a full board of
	// machines, or a consumption panel of every meter.
	maxPanelReadings = 30
)

// dashboardPeriods are the time ranges a dashboard may open with, all of which end now.
var dashboardPeriods = []string{"15m", "1h", "6h", "24h", "7d", "30d"}

const (
	listDashboardsText = "List dashboards the person may open, newest change first. Use it to find one they name, or the ones of a place in the hierarchy. Answers with names, revisions, how many devices each shows, may_edit and the places that show it."
	getDashboardText   = "Read one dashboard, or a draft of this conversation, by its uuid: its name, revision, period, and each panel with its id, what it shows, its settings, colour ranges and place. When a draft waits, it is the draft you read. Read it before you change it."
	draftDashboardText = `Draft a new dashboard, or a change to one or to a draft, with everything its editor can set. Nothing is saved: below your answer the person sees the dashboard as it will look, and saves or discards it. A further change goes onto the draft that waits.
New: give name and panels, and the period this conversation showed. Change: give dashboard_uuid (of the dashboard or the draft) and only what changes: panels to add, panels with a panel_id to change, remove_panels, a name or a period. What you do not mention stays. For a saved dashboard give the revision you read; a draft that waits needs none. A copy of a dashboard: give copy_of and name.
It answers with what changed, compared with what was there. When it says that nothing changes, nothing did.`
	decideDraftText = "Save or discard a draft of this conversation, only when the person's latest message tells you to, such as \"save it\" or \"discard that\". It must be a draft they have seen, from an earlier answer. A draft that others can open is saved with the button below it only."
)

func dashboardToolsOf(a *workspaceReply) []tool {
	text := func(description string) *php.Object { return described(description, "type", "string") }
	refreshes := php.List{php.Int(0), php.Int(5), php.Int(10), php.Int(30), php.Int(60)}

	return []tool{
		{Name: listDashboardsTool, Description: listDashboardsText, Required: php.List{},
			Properties: object("search", text("Part of the name, or of the name or path of a place that shows it."), "limit", object("type", "integer", "minimum", 1, "maximum", 50)),
			Handle: a.onDashboards(listDashboardsTool, func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
				return dashboards.ToolList(ctx, in, settings.From(ctx).Portal, arguments)
			})},
		{Name: getDashboardTool, Description: getDashboardText, Required: php.List{"dashboard_uuid"},
			Properties: object("dashboard_uuid", object("type", "string", "format", "uuid")), Handle: a.onDashboards(getDashboardTool, a.getDashboard)},
		{Name: findItemsTool, Description: findItemsText, Required: php.List{"kind"},
			Properties: object("kind", object("enum", enumerated(itemKinds...), "type", "string"), "search", text("Part of the name. Leave out to list them.")),
			Handle:     a.onDashboards(findItemsTool, findItems), Read: findItems},
		{Name: draftDashboardTool, Description: draftDashboardText, Required: php.List{},
			Properties: object(
				"dashboard_uuid", described("The dashboard or draft to change. Leave out for a new one.", "type", "string", "format", "uuid"),
				"revision", described("The revision you read of a saved dashboard.", "type", "integer"),
				"copy_of", described("For a new one that starts as a copy of this dashboard.", "type", "string", "format", "uuid"),
				"name", text("The dashboard's name. Required for a new one."),
				"period", described("The time range it opens with, which ends now. For a new one the length of the period the person named or this conversation showed; leave out when there was none.",
					"enum", enumerated(dashboardPeriods...), "type", "string"),
				"refresh_seconds", described("How often it reloads; 0 is never.", "enum", refreshes, "type", "integer"),
				"timezone", described("The times it shows: of the person's browser, or UTC.", "enum", enumerated("browser", "utc"), "type", "string"),
				"folder", text("The folder it is listed in. Empty takes it out."), "tags", described("All its tags.", "type", "array", "maxItems", 10, "items", object("type", "string")),
				"panels", object("type", "array", "maxItems", maxPanelsAtOnce, "items", panelSchema()),
				"remove_panels", described("The ids of panels to remove.", "type", "array", "items", object("type", "string")),
				"left_out", described("Each part of what the person asked for, or of what this conversation showed and they want kept, that no panel shows, in their language: a percentage difference, a running time from a limit, a ranking. Required for a new one: an empty list when nothing is left out. For a change give it only when it differs, as the whole list.",
					"type", "array", "maxItems", 10, "items", object("type", "string"))),
			Handle: a.onDashboards(draftDashboardTool, a.draftDashboard)},
		{Name: decideDraftTool, Description: decideDraftText, Required: php.List{"dashboard_uuid", "decision"},
			Properties: object("dashboard_uuid", described("The draft, or the dashboard it changes.", "type", "string", "format", "uuid"),
				"decision", object("enum", enumerated("save", "discard"), "type", "string")),
			Handle: a.onDashboards(decideDraftTool, a.decideDraft)},
		unmetTool(a),
		tourTool(a),
	}
}

// onDashboards is a tool that needs no stored reading, so the switch for them is not asked.
func (a *workspaceReply) onDashboards(name string, run reads) func(context.Context, php.Value) (string, error) {
	return func(ctx context.Context, given php.Value) (string, error) {
		arguments, isObject := php.ObjectOf(given)
		if !isObject {
			arguments = php.NewObject()
		}
		result, refused, err := a.asPerson(ctx, name, run, arguments)
		if err != nil {
			return "", errReading
		}
		if refused != "" {
			return refused, nil
		}
		encoded := enveloped(result, "")
		if len(encoded) > maxReadCharacters {
			return codedRefusal("too_large", "The dashboard is too large to read here. The person can change it in the portal."), nil
		}

		return encoded, nil
	}
}

// seenBy is who else can open a dashboard, in numbers: names stay in the portal.
func seenBy(audience dashboards.Audience) *php.Object {
	return object("everyone_in_the_organization", audience.Everyone, "people", php.Int(len(audience.People)), "roles", php.Int(len(audience.Roles)))
}

// panelsOf are a document's panels, each its own copy.
func panelsOf(widgets php.Value) ([]*php.Object, error) {
	stored, err := dashboards.Panels(widgets)
	if err != nil {
		return nil, err
	}
	var panels []*php.Object
	for _, one := range values(stored) {
		if panel, isObject := php.ObjectOf(one); isObject {
			panels = append(panels, panel)
		}
	}

	return panels, nil
}

/* --------------------------------------------------- what a change starts from */

// basis is what a change is made on: a saved dashboard, a draft, or a draft of a change to a
// saved one.
type basis struct {
	// board is the saved dashboard, or nil for a draft of a new one.
	board *dashboards.Board
	// about is the subject the draft belongs to, or nil when none waits.
	about *conversation
	// draft is the document that waits, or nil.
	draft   *php.Object
	leftOut php.List
}

// uuid is what the dashboard goes by in the tools: its own id, or its draft's.
func (b *basis) uuid() string {
	if b.board != nil {
		return b.board.UUID
	}

	return b.about.SubjectID
}

// document is what the person has now: the draft, or else the dashboard as it is saved.
func (b *basis) document() *php.Object {
	if b.draft != nil {
		copied, _ := php.ObjectOf(b.draft)

		return copied
	}

	return savedDocument(b.board)
}

func savedDocument(board *dashboards.Board) *php.Object {
	document := object("name", board.Name, "widgets", board.Widgets, "layouts", board.Layouts, "tags", board.Tags, "folder", board.Folder)
	if board.Defaults != nil {
		document.Set("defaults", board.Defaults)
	}

	return document
}

type keptDraft struct {
	ID            string
	RunID         *string
	Status        string
	DraftRevision *int64
	Changes       *string
}

// drafts are the subject's drafts of a section, the latest first.
func (c *conversation) latestDraft(ctx context.Context, section string) (*keptDraft, error) {
	found, err := db.Select[keptDraft](ctx, `select id::text as id, run_id::text as run_id, status, draft_revision, changes::text as changes from public.assistant_proposals
		where subject_id = ?::uuid and section = ? order by created_at desc, id desc limit 1`, c.SubjectID, section)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func (k *keptDraft) document() (document *php.Object, leftOut php.List) {
	changes := decoded(k.Changes)
	document, _ = php.ObjectOf(lookup(changes, "document"))

	return document, values(lookup(changes, "left_out"))
}

// basisOf is the dashboard or draft a tool names, once the person may open it.
func (a *workspaceReply) basisOf(ctx context.Context, in *access.Context, named string) (*basis, *devices.AgentRefusal, error) {
	views, err := throughEach(ctx, a.conversation.ID)
	if err != nil {
		return nil, nil, err
	}
	named = strings.ToLower(strings.TrimSpace(named))
	for i := range views {
		view := &views[i]
		if view.Scope != "dashboard" || view.SubjectID != named {
			continue
		}
		if view.DashboardUUID != nil {
			// It was saved since.
			named = *view.DashboardUUID

			break
		}
		// One that was discarded can be taken up again.
		if kept, err := view.latestDraft(ctx, changeSection); err != nil || kept != nil && !view.HadTarget {
			if err != nil {
				return nil, nil, err
			}
			found := &basis{about: view}
			if found.draft, found.leftOut = kept.document(); found.draft != nil {
				return found, nil, nil
			}
		}

		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	board, refusal, err := dashboards.ToolFind(ctx, in, named)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	found := &basis{board: board}
	section := changeSection
	if a.isEditing(board.UUID) {
		section = panelsSection
	}
	for i := range views {
		view := &views[i]
		if view.Scope != "dashboard" || view.DashboardID == nil || *view.DashboardID != board.ID {
			continue
		}
		kept, err := view.latestDraft(ctx, section)
		if err != nil {
			return nil, nil, err
		}
		if kept != nil && kept.Status == "pending" && kept.DraftRevision != nil && *kept.DraftRevision == board.Revision {
			if found.draft, found.leftOut = kept.document(); found.draft != nil {
				found.about = view
			}
		}
	}

	return found, nil, nil
}

// getDashboard is a dashboard, or the draft of it that waits, as the assistant writes one.
func (a *workspaceReply) getDashboard(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"dashboard_uuid", "required|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	found, refusal, err := a.basisOf(ctx, in, rules.String(arguments.Values["dashboard_uuid"]))
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	document := found.document()
	panels, err := panelsOf(document.Values["widgets"])
	if err != nil {
		return nil, nil, err
	}
	applying, err := followedBy(ctx, in.OrganizationID, sourcesOf(panels))
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	for _, panel := range panels {
		listed = append(listed, shownPanel(panel, document.Values["layouts"], applying))
	}
	shown := object("uuid", found.uuid(), "name", document.Values["name"], "saved", found.board != nil, "draft_waits", found.draft != nil,
		"opens_with", document.Values["defaults"], "folder", document.Values["folder"], "tags", document.Values["tags"], "panels", listed)
	if linked, err := linkedIn(ctx, in, document.Values["widgets"]); err != nil {
		return nil, nil, err
	} else if len(linked) > 0 {
		shown.Set("linked_dashboards", linked)
	}
	if found.draft != nil {
		shown.Set("left_out", found.leftOut)
	}
	if found.board == nil {
		shown.Set("may_edit", true)

		return &devices.AgentResult{Data: shown}, nil, nil
	}
	audience, err := dashboards.AudienceOf(ctx, in, found.board)
	if err != nil {
		return nil, nil, err
	}
	shown.Set("revision", php.Int(found.board.Revision))
	shown.Set("archived", found.board.Archived)
	shown.Set("may_edit", found.board.CanEdit)
	shown.Set("others_who_can_open_it", seenBy(audience))

	return &devices.AgentResult{Data: shown, Targets: []string{found.board.UUID}}, nil, nil
}

// linkedIn are the dashboards the panels lead to by name, those the person can open.
func linkedIn(ctx context.Context, in *access.Context, widgets php.Value) (php.List, error) {
	found, err := dashboards.Openable(ctx, in, dashboards.AllLinksOf(widgets))
	named := php.List{}
	for _, one := range found {
		named = append(named, object("uuid", one.UUID, "name", one.Name))
	}

	return named, err
}

/* --------------------------------------------------------- draft_dashboard */

// change is a dashboard as the assistant drafts it.
type change struct {
	basis
	// document is as a save keeps it.
	document *php.Object
	// before is what the draft is compared with for the person: the saved dashboard, or nil.
	before *php.Object
	// panels says what the whole draft does to which panel, step what this call did, both with
	// what differs; other names what differs besides the panels.
	panels, step     php.List
	other, stepOther php.List
	skipped          php.List
	touched          []string
	leftOut          php.List
	// fresh is a dashboard this call began.
	fresh bool
}

func invalidArgument(field, message string) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return &devices.AgentRefusal{Invalid: invalid}
}

// claims is why a title may not stand: it gives a figure, which the panel may not show when
// it is opened (FR-033).
func claims(title string) string {
	if found := figures.In(title, figures.CommonUnits, false); len(found) > 0 {
		return "Leave " + found[0].Text + " out of the title: a panel shows the values as they are when it is opened."
	}

	return ""
}

func (a *workspaceReply) draftDashboard(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	invalid := rules.Validate(arguments, append([][2]string{
		{"dashboard_uuid", "nullable|uuid"}, {"revision", "nullable|integer|min:1"}, {"copy_of", "nullable|uuid"},
		{"name", "required_without:dashboard_uuid|nullable|string|max:120"},
		{"period", "nullable|in:" + strings.Join(dashboardPeriods, ",")}, {"refresh_seconds", "nullable|integer|in:0,5,10,30,60"}, {"timezone", "nullable|in:browser,utc"},
		{"folder", "nullable|string|max:60"}, {"tags", "nullable|array|max:10"}, {"tags.*", "required|string|max:32"},
		{"remove_panels", "nullable|array|max:100"}, {"remove_panels.*", "required|string|max:100"},
		{"left_out", "nullable|array|max:10"}, {"left_out.*", "required|string|max:300"},
	}, panelRules()...))
	if invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	wanted, refusal, err := a.changed(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if wanted.board != nil && a.isEditing(wanted.board.UUID) {
		if len(wanted.other) > 0 {
			return nil, &devices.AgentRefusal{Status: http.StatusConflict, Message: "The person has this dashboard open with changes that are not saved, so you can only add, change and remove panels in it. " +
				"To rename or arrange it, or to change its period, they first save or discard their changes, or do it in the editor."}, nil
		}

		return a.propose(ctx, in, wanted, panelsSection, dashboards.Audience{})
	}
	var audience dashboards.Audience
	if wanted.board != nil {
		if audience, err = dashboards.AudienceOf(ctx, in, wanted.board); err != nil {
			return nil, nil, err
		}
	}

	return a.propose(ctx, in, wanted, changeSection, audience)
}

// isEditing is whether the message came from this dashboard's editor, with edits not saved.
func (a *workspaceReply) isEditing(uuid string) bool {
	page := decoded(a.run.PageContext)

	return lookup(page, "editing") == php.Value(true) && lookup(page, "item", "kind") == php.Value("dashboard") && lookup(page, "item", "uuid") == php.Value(uuid)
}

// startOf is what the arguments change: the dashboard or draft they name, a copy, or an empty
// document for a new one.
func (a *workspaceReply) startOf(ctx context.Context, in *access.Context, arguments *php.Object) (*change, *php.Object, *devices.AgentRefusal, error) {
	named, source := textIn(arguments, "dashboard_uuid"), textIn(arguments, "copy_of")
	if named == "" {
		if _, refusal, err := dashboards.ToolEdit(ctx, in, "", 0); err != nil || refusal != nil {
			return nil, nil, refusal, err
		}
		if arguments.Values["left_out"] == nil {
			return nil, nil, invalidArgument("left_out", "Give left_out: what of their request no panel shows, or an empty list."), nil
		}
		document := object("widgets", php.List{}, "layouts", php.NewObject(), "defaults", dashboards.Defaults())
		if source != "" {
			from, refusal, err := a.basisOf(ctx, in, source)
			if err != nil || refusal != nil {
				return nil, nil, refusal, err
			}
			document = from.document()
		}

		return &change{}, document, nil, nil
	}
	if source != "" {
		return nil, nil, invalidArgument("copy_of", "Give copy_of for a new dashboard, or dashboard_uuid to change one."), nil
	}
	found, refusal, err := a.basisOf(ctx, in, named)
	if err != nil || refusal != nil {
		return nil, nil, refusal, err
	}
	wanted := &change{basis: *found, leftOut: found.leftOut}
	if found.board == nil {
		if _, refusal, err := dashboards.ToolEdit(ctx, in, "", 0); err != nil || refusal != nil {
			return nil, nil, refusal, err
		}

		return wanted, found.document(), nil, nil
	}
	revision := found.board.Revision
	if found.draft == nil {
		if arguments.Values["revision"] == nil {
			return nil, nil, invalidArgument("revision", "Read the dashboard with get_dashboard first and give its revision."), nil
		}
		revision = rules.Whole(arguments.Values["revision"])
	}
	if _, refusal, err := dashboards.ToolEdit(ctx, in, found.board.UUID, revision); err != nil || refusal != nil {
		return nil, nil, refusal, err
	}
	wanted.before = savedDocument(found.board)

	return wanted, found.document(), nil, nil
}

// changed builds the dashboard the arguments ask for, and checks it as a save is.
func (a *workspaceReply) changed(ctx context.Context, in *access.Context, arguments *php.Object) (*change, *devices.AgentRefusal, error) {
	wanted, start, refusal, err := a.startOf(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if given := arguments.Values["left_out"]; given != nil {
		wanted.leftOut = php.List{}
		for _, one := range values(given) {
			wanted.leftOut = append(wanted.leftOut, strings.TrimSpace(rules.String(one)))
		}
	}
	if wanted.leftOut == nil {
		wanted.leftOut = php.List{}
	}
	document, _ := php.ObjectOf(start)
	if name := strings.TrimSpace(textIn(arguments, "name")); name != "" {
		if why := claims(name); why != "" {
			return nil, invalidArgument("name", why), nil
		}
		document.Set("name", name)
	}
	defaults, _ := php.ObjectOf(document.Values["defaults"])
	if defaults == nil {
		defaults = dashboards.Defaults()
	}
	if period := textIn(arguments, "period"); period != "" {
		defaults.Set("range", object("mode", "relative", "preset", period))
	}
	if refresh := arguments.Values["refresh_seconds"]; refresh != nil {
		defaults.Set("refresh", php.Int(rules.Whole(refresh)))
	}
	if zone := textIn(arguments, "timezone"); zone != "" {
		defaults.Set("timezone", zone)
	}
	document.Set("defaults", defaults)
	if folder, isText := arguments.Values["folder"].(string); isText {
		document.Set("folder", folder)
	}
	if tags := arguments.Values["tags"]; tags != nil {
		document.Set("tags", tags)
	}
	panels, err := panelsOf(document.Values["widgets"])
	if err != nil {
		return nil, nil, err
	}
	was := slices.Clone(panels)
	if refusal, err := a.edit(ctx, in, wanted, document, panels, arguments); err != nil || refusal != nil {
		return nil, refusal, err
	}
	if panels, err = panelsOf(document.Values["widgets"]); err != nil {
		return nil, nil, err
	}
	checked, problems, err := dashboards.Checked(ctx, in, wanted.board, document)
	if err != nil {
		return nil, nil, err
	}
	if len(problems) > 0 {
		return nil, invalidArgument(namedProblem(problems[0], panels)), nil
	}
	wanted.document = checked
	if panels, err = panelsOf(checked.Values["widgets"]); err != nil {
		return nil, nil, err
	}
	fresh := wanted.board == nil && wanted.draft == nil
	wanted.fresh = fresh
	if wanted.board != nil && slices.Contains(dashboards.AllLinksOf(checked.Values["widgets"]), wanted.board.UUID) &&
		!slices.Contains(dashboards.AllLinksOf(start.Values["widgets"]), wanted.board.UUID) {
		return nil, invalidArgument("panels", "A dashboard cannot link to itself. Name another one."), nil
	}
	wanted.step, wanted.stepOther = panelChanges(was, panels), documentDiffers(start, checked)
	if fresh {
		was = nil
		if len(panels) == 0 {
			return nil, invalidArgument("panels", "Give the panels the dashboard shows."), nil
		}
	} else if len(wanted.step) == 0 && len(wanted.stepOther) == 0 {
		return nil, &devices.AgentRefusal{Status: http.StatusConflict, Message: "Nothing changes: the dashboard is already as you asked. Do not say that you changed it. " +
			"Read it with get_dashboard, and give what is to be different."}, nil
	}
	var saved []*php.Object
	wanted.other = php.List{}
	if wanted.before != nil {
		if saved, err = panelsOf(wanted.before.Values["widgets"]); err != nil {
			return nil, nil, err
		}
		wanted.other = documentDiffers(wanted.before, checked)
	}
	wanted.panels = panelChanges(saved, panels)

	return wanted, nil, nil
}

// edit makes the changes to the panels in the document, and gives them their places.
func (a *workspaceReply) edit(ctx context.Context, in *access.Context, wanted *change, document *php.Object, panels []*php.Object, arguments *php.Object) (*devices.AgentRefusal, error) {
	at := func(id string) int {
		return slices.IndexFunc(panels, func(panel *php.Object) bool { return rules.String(panel.Values["id"]) == id })
	}
	var removed []string
	var added []*php.Object
	for i, one := range values(arguments.Values["remove_panels"]) {
		id := rules.String(one)
		found := at(id)
		if found < 0 {
			return invalidArgument("remove_panels."+strconv.Itoa(i), "The dashboard has no panel with this id."), nil
		}
		panels, removed = slices.Delete(panels, found, found+1), append(removed, id)
	}
	type placing struct {
		id, field string
		asked     *php.Object
		several   bool
	}
	var places []placing
	for i, one := range values(arguments.Values["panels"]) {
		asked, _ := php.ObjectOf(one)
		field := "panels." + strconv.Itoa(i) + "."
		var ids []string
		for _, id := range values(asked.Values["panel_ids"]) {
			ids = append(ids, rules.String(id))
		}
		if id := textIn(asked, "panel_id"); id != "" {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		ids = slices.Compact(ids)
		place, _ := php.ObjectOf(asked.Values["place"])
		if len(ids) == 0 {
			panel, problems, err := a.composed(ctx, in, asked, nil)
			if err != nil {
				return nil, err
			}
			if len(problems) > 0 {
				return invalidArgument(field+problems[0].Field, problems[0].Message), nil
			}
			id := rules.String(panel.Values["id"])
			panels, added, wanted.touched = append(panels, panel), append(added, panel), append(wanted.touched, id)
			if place != nil {
				places = append(places, placing{id, field, place, false})
			}

			continue
		}
		if len(ids) > 1 {
			for _, name := range []string{"title", "readings", "devices", "text", "automation_uuid"} {
				if asked.Values[name] != nil {
					return invalidArgument(field+name, "Give this for one panel at a time."), nil
				}
			}
		}
		var why panelProblems
		var fitted int
		for _, id := range ids {
			found := at(id)
			if found < 0 {
				return invalidArgument(field+"panel_id", "The dashboard has no panel with the id "+id+"."), nil
			}
			panel, problems, err := a.composed(ctx, in, asked, panels[found])
			if err != nil {
				return nil, err
			}
			if len(problems) > 0 {
				why = problems
				if len(ids) > 1 {
					wanted.skipped = append(wanted.skipped, object("id", id, "title", panels[found].Values["title"], "why", problems[0].Message))
				}

				continue
			}
			fitted++
			panels[found], wanted.touched = panel, append(wanted.touched, id)
			if place != nil {
				places = append(places, placing{id, field, place, len(ids) > 1})
			}
		}
		if fitted == 0 {
			return invalidArgument(field+why[0].Field, why[0].Message), nil
		}
	}
	widgets := php.List{}
	for _, panel := range panels {
		widgets = append(widgets, panel)
	}
	document.Set("widgets", widgets)
	layouts := dashboards.Place(without(document.Values["layouts"], removed), added, false)
	var moves []dashboards.Placement
	for _, one := range places {
		to, _ := dashboards.RectOf(layouts, one.id)
		set := func(name string, into *int64) bool {
			value := one.asked.Values[name]
			if value != nil {
				*into = rules.Whole(value)
			}

			return value != nil
		}
		set("width", &to.Width)
		set("height", &to.Height)
		if across, down := set("x", &to.X), set("y", &to.Y); one.several && (across || down) {
			return invalidArgument(one.field+"place", "Several panels cannot stand in one place. Give only a width and height for them."), nil
		} else if to.X+to.Width > dashboards.GridColumns {
			if across {
				return invalidArgument(one.field+"place", "It must fit 12 columns: x and width together are at most 12."), nil
			}
			to.X = dashboards.GridColumns - to.Width
		}
		moves = append(moves, dashboards.Placement{ID: one.id, To: to})
	}
	document.Set("layouts", dashboards.Arrange(layouts, moves))

	return nil, nil
}

// panelChanges are the panels added, changed and removed between two dashboards, a changed
// one with what differs.
func panelChanges(was, is []*php.Object) php.List {
	found := php.List{}
	in := func(panels []*php.Object, panel *php.Object) int {
		return slices.IndexFunc(panels, func(one *php.Object) bool { return one.Values["id"] == panel.Values["id"] })
	}
	one := func(change string, panel *php.Object) *php.Object {
		return object("change", change, "id", panel.Values["id"], "type", panel.Values["type"], "title", panel.Values["title"])
	}
	for _, panel := range is {
		at := in(was, panel)
		if at < 0 {
			found = append(found, one("added", panel))
		} else if what := panelDiffers(was[at], panel); len(what) > 0 {
			changed := one("changed", panel)
			changed.Set("what", what)
			found = append(found, changed)
		}
	}
	for _, panel := range was {
		if in(is, panel) < 0 {
			found = append(found, one("removed", panel))
		}
	}

	return found
}

// documentDiffers is what else is not as it was: the name, what it opens with, where it is
// listed, and where the panels that are in both stand.
func documentDiffers(was, is *php.Object) php.List {
	found := php.List{}
	add := func(name string, a, b php.Value) {
		if !alike(a, b) {
			found = append(found, name)
		}
	}
	add("name", was.Values["name"], is.Values["name"])
	for name, key := range map[string]string{"period": "range", "refresh": "refresh", "timezone": "timezone"} {
		add(name, lookup(was.Values["defaults"], key), lookup(is.Values["defaults"], key))
	}
	add("folder", was.Values["folder"], is.Values["folder"])
	add("tags", was.Values["tags"], is.Values["tags"])
	for _, panel := range values(is.Values["widgets"]) {
		id := rules.String(lookup(panel, "id"))
		before, there := dashboards.RectOf(was.Values["layouts"], id)
		if now, _ := dashboards.RectOf(is.Values["layouts"], id); there && now != before {
			found = append(found, "places")

			break
		}
	}
	slices.SortFunc(found, func(a, b php.Value) int { return strings.Compare(rules.String(a), rules.String(b)) })

	return found
}

// namedProblem is a problem of the whole document in words the model can use: the panel by
// its title and id, not by its place in a list it was never given.
func namedProblem(problem dashboards.Problem, panels []*php.Object) (field, message string) {
	parts := strings.Split(problem.Field, ".")
	if len(parts) > 1 && parts[0] == "widgets" {
		if at, err := strconv.Atoi(parts[1]); err == nil && at < len(panels) {
			return "panels", "Panel \"" + rules.String(panels[at].Values["title"]) + "\" (" + rules.String(panels[at].Values["id"]) + "): " + problem.Message
		}
	}

	return parts[0], problem.Message
}

// without is the saved layouts without the panels removed.
func without(layouts php.Value, removed []string) php.Value {
	saved, _ := php.ObjectOf(layouts)
	if saved == nil {
		return nil
	}
	left := php.NewObject()
	for _, breakpoint := range saved.Keys {
		items := php.List{}
		for _, item := range values(saved.Values[breakpoint]) {
			if !slices.Contains(removed, rules.String(lookup(item, "i"))) {
				items = append(items, item)
			}
		}
		left.Set(breakpoint, items)
	}

	return left
}

/* --------------------------------------------------------- where it goes */

// notSaved is the refusal for a save that came too late, or the error.
func notSaved(err error) (*devices.AgentRefusal, error) {
	switch {
	case errors.Is(err, dashboards.ErrChanged):
		return dashboards.Moved, nil
	case errors.Is(err, errCancelled):
		return &devices.AgentRefusal{Status: http.StatusConflict, Message: noLongerActive}, nil
	}

	return nil, err
}

func savedDashboard(saved *dashboards.Board, created bool) *php.Object {
	return object("dashboard_uuid", saved.UUID, "name", saved.Name, "revision", php.Int(saved.Revision), "created", created)
}

func dashboardEvent(ctx context.Context, conversation string, run *string, saved *dashboards.Board, created bool) error {
	return emit(ctx, conversation, run, "dashboard", object("uuid", saved.UUID, "revision", php.Int(saved.Revision), "created", created))
}

// changes is what the proposal keeps of a draft, for the card and the preview in the portal.
func (w *change) changes(section string, audience dashboards.Audience) (*php.Object, error) {
	named := object("uuid", nil, "name", w.document.Values["name"])
	if w.board != nil {
		named.Set("uuid", w.board.UUID)
	}
	kept := object("dashboard", named, "renamed", slices.Contains(w.other, php.Value("name")), "panels", w.panels, "other", w.other, "left_out", w.leftOut, "document", w.document)
	if section == changeSection {
		if w.board != nil {
			kept.Set("audience", audience.Object())
		}

		return kept, nil
	}
	// The editor takes the panels that differ, with what they were: what the person changed in
	// them meanwhile stays.
	saved, err := panelsOf(w.before.Values["widgets"])
	if err != nil {
		return nil, err
	}
	panels, err := panelsOf(w.document.Values["widgets"])
	if err != nil {
		return nil, err
	}
	widgets, before, removed := php.List{}, php.List{}, php.List{}
	for _, one := range w.panels {
		id, is := lookup(one, "id"), func(panel *php.Object) bool { return panel.Values["id"] == lookup(one, "id") }
		if at := slices.IndexFunc(panels, is); at >= 0 {
			widgets = append(widgets, panels[at])
		} else {
			removed = append(removed, id)
		}
		if at := slices.IndexFunc(saved, is); at >= 0 {
			before = append(before, saved[at])
		}
	}
	kept.Set("widgets", widgets)
	kept.Set("before", before)
	kept.Set("removed", removed)

	return kept, nil
}

// propose keeps the draft for the person to decide, in place of the one that waited.
func (a *workspaceReply) propose(ctx context.Context, in *access.Context, wanted *change, section string, audience dashboards.Audience) (*devices.AgentResult, *devices.AgentRefusal, error) {
	changes, err := wanted.changes(section, audience)
	if err != nil {
		return nil, nil, err
	}
	// Changed back, there is nothing left to save.
	same := wanted.board != nil && len(wanted.panels) == 0 && len(wanted.other) == 0
	about := wanted.about
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		var err error
		if about, err = a.aboutDashboard(ctx, wanted.board, wanted.about); err != nil {
			return err
		}
		if _, err = about.supersede(ctx, section); err != nil {
			return err
		}
		id, status := "", "pending"
		if same {
			status = "superseded"
		}
		revision := int64(0)
		if wanted.board != nil {
			revision = wanted.board.Revision
		}
		if id, err = about.keepDashboardProposal(ctx, &a.run.ID, keptProposal{section: section, status: status, revision: revision, changes: changes}); err != nil {
			return err
		}

		return emit(ctx, a.conversation.ID, &a.run.ID, "proposal", object("proposal_id", id))
	})
	if refusal, err := notSaved(err); refusal != nil || err != nil {
		return nil, refusal, err
	}
	wanted.about = about

	return a.answerDraft(ctx, in, wanted, section, audience, same)
}

// answerDraft is what the model is told of a draft: what differs from before this call, and
// the panels it touched as they are now, with their ids.
func (a *workspaceReply) answerDraft(ctx context.Context, in *access.Context, wanted *change, section string, audience dashboards.Audience, same bool) (*devices.AgentResult, *devices.AgentRefusal, error) {
	dashboard := object("uuid", wanted.uuid(), "name", wanted.document.Values["name"])
	answer := object("saved", false, "dashboard", dashboard, "changes", wanted.step, "left_out", wanted.leftOut)
	if len(wanted.stepOther) > 0 {
		answer.Set("also_changed", wanted.stepOther)
	}
	panels, err := panelsOf(wanted.document.Values["widgets"])
	if err != nil {
		return nil, nil, err
	}
	applying, err := followedBy(ctx, a.conversation.OrganizationID, sourcesOf(panels))
	if err != nil {
		return nil, nil, err
	}
	now, own, outside := php.List{}, php.List{}, php.List{}
	for _, panel := range panels {
		id := rules.String(panel.Values["id"])
		if !slices.Contains(wanted.touched, id) {
			continue
		}
		now = append(now, shownPanel(panel, wanted.document.Values["layouts"], applying))
		if chosen, err := a.ownRanges(ctx, panel); err != nil {
			return nil, nil, err
		} else if chosen {
			own = append(own, panel.Values["title"])
		}
		if offScale(panel, applying) {
			outside = append(outside, panel.Values["title"])
		}
	}
	answer.Set("panels", now)
	if len(own) > 0 {
		answer.Set("ranges_the_person_did_not_give", own)
	}
	if len(outside) > 0 {
		answer.Set("ranges_outside_the_scale", outside)
	}
	if len(wanted.skipped) > 0 {
		answer.Set("not_changed", wanted.skipped)
	}
	linked, err := linkedIn(ctx, in, wanted.document.Values["widgets"])
	if err != nil {
		return nil, nil, err
	}
	if len(linked) > 0 {
		answer.Set("linked_dashboards", linked)
	} else if wanted.fresh {
		if others, err := dashboards.HasOthers(ctx, in, ""); err != nil {
			return nil, nil, err
		} else if others {
			answer.Set("ask_about_links", true)
		}
	}
	var targets []string
	if wanted.board != nil {
		targets = []string{wanted.board.UUID}
		dashboard.Set("revision", php.Int(wanted.board.Revision))
	}
	switch {
	case same:
		answer.Set("draft_waits", false)
		answer.Set("shown_below_your_answer", "Nothing: the draft came to what is saved already, so there is nothing to save.")
	case section == panelsSection:
		answer.Set("given_to_editor", true)
		answer.Set("shown_below_your_answer", "The changes with a button that puts them in the person's own draft of the dashboard, which they save.")
	default:
		answer.Set("draft_waits", true)
		answer.Set("shown_below_your_answer", "A preview of the dashboard as it will look, with Save and Discard.")
		if wanted.board == nil {
			answer.Set("once_saved_opens_for", "only this person, and those who manage every dashboard, until they share it")
		} else {
			answer.Set("others_who_can_open_it", seenBy(audience))
		}
	}

	return &devices.AgentResult{Data: answer, Targets: targets}, nil, nil
}

// sourcesOf are the sources of all these panels.
func sourcesOf(panels []*php.Object) php.List {
	found := php.List{}
	for _, panel := range panels {
		found = append(found, values(lookup(panel, "config", "sources"))...)
	}

	return found
}

// offScale is whether a gauge has a colour range that starts outside its scale.
func offScale(panel *php.Object, applying followed) bool {
	if panel.Values["type"] != "gauge" {
		return false
	}
	least, _ := rules.Numeric(lookup(panel, "config", "min"))
	most, _ := rules.Numeric(lookup(panel, "config", "max"))
	for _, source := range values(lookup(panel, "config", "sources")) {
		for _, threshold := range values(lookup(applying.drawn(source), "thresholds")) {
			if from, _ := rules.Numeric(lookup(threshold, "value")); from < least || from >= most {
				return true
			}
		}
	}

	return false
}

/* ------------------------------------------------- what the conversation keeps */

// aboutDashboard is the conversation through the subject for a dashboard, made when it has
// none. A dashboard that is not saved yet has the subject of its draft, or gets a new one.
// The general assistant works on dashboards, so its subject stays the latest.
func (a *workspaceReply) aboutDashboard(ctx context.Context, board *dashboards.Board, draft *conversation) (*conversation, error) {
	about := &conversation{ID: a.conversation.ID, OrganizationID: a.conversation.OrganizationID, UserID: a.conversation.UserID, Scope: "dashboard"}
	views, err := throughEach(ctx, a.conversation.ID)
	if err != nil {
		return nil, err
	}
	known := -1
	switch {
	case board != nil:
		about.DashboardID = &board.ID
		known = slices.IndexFunc(views, func(view conversation) bool {
			return view.Scope == "dashboard" && view.DashboardID != nil && *view.DashboardID == board.ID
		})
	case draft != nil:
		known = slices.IndexFunc(views, func(view conversation) bool { return view.SubjectID == draft.SubjectID })
	}
	if known >= 0 {
		about = &views[known]
		err = about.used(ctx)
	} else {
		err = begin(ctx, about, false)
	}
	if err != nil {
		return nil, err
	}

	return about, a.conversation.used(ctx)
}

// supersede takes back the subject's proposals still waiting, and says whether any was.
func (c *conversation) supersede(ctx context.Context, sections ...string) (bool, error) {
	done, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where subject_id = ?::uuid and status = 'pending' and section = any(?)`,
		date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID, sections)
	if err != nil {
		return false, err
	}
	rows, err := done.RowsAffected()

	return rows > 0, err
}

type keptProposal struct {
	section, status string
	revision        int64
	changes, result *php.Object
}

func (c *conversation) keepDashboardProposal(ctx context.Context, run *string, kept keptProposal) (string, error) {
	return c.keepProposal(ctx, run, rules.String(lookup(kept.changes, "dashboard", "name")), kept)
}

// keepProposal keeps a draft under the name of what it drafts.
func (c *conversation) keepProposal(ctx context.Context, run *string, name string, kept keptProposal) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	var result any
	if kept.result != nil {
		result = php.EncodeStored(kept.result, false)
	}
	sum := sha256.Sum256([]byte(php.EncodeCanonical(php.List{c.ID, id.String(), kept.section, php.Int(kept.revision), kept.changes})))
	at := date.Now(ctx).UTC().Truncate(time.Second)
	_, err = db.Exec(ctx, `insert into public.assistant_proposals (id, conversation_id, run_id, section, summary, status, draft_revision, before, changes, evidence, diagnostics,
			result, content_hash, subject_id, created_at, updated_at) values (?::uuid, ?::uuid, ?::uuid, ?, ?, ?, ?, '{}', ?::json, '[]', '[]', ?::json, ?, ?::uuid, ?, ?)`,
		id.String(), c.ID, run, kept.section, name, kept.status, kept.revision,
		php.EncodeStored(kept.changes, false), result, hex.EncodeToString(sum[:]), c.SubjectID, at, at)

	return id.String(), err
}

/* ------------------------------------------------------------ the decision */

// errMoved ends a decision on a change that no longer fits: the proposal is superseded.
var errMoved = errors.New("what the draft changes moved on")

// movedOn is what the person is told when their draft no longer fits.
const movedOn = "This dashboard changed after the draft was made, so the draft was not saved. Ask for the change again."

// applyDashboard does what the person approved: it saves the draft, or hands the panels to
// their editor. The caller holds the conversation's lock.
func applyDashboard(ctx context.Context, in *access.Context, c *conversation, proposal *proposalRow, run *string) (*php.Object, error) {
	changes, _ := php.ObjectOf(decoded(proposal.Changes))
	document, _ := php.ObjectOf(changes.Values["document"])
	if c.removed() {
		return nil, refuse(api.Message(http.StatusNotFound, "This dashboard was deleted."))
	}
	var board *dashboards.Board
	if c.DashboardUUID == nil {
		if !in.Can(authorization.DashboardCreate) {
			return nil, refuse(api.Message(http.StatusForbidden, "You may no longer create dashboards."))
		}
	} else {
		var err error
		if board, err = dashboards.Find(ctx, in, *c.DashboardUUID); err != nil {
			return nil, err
		}
		if board == nil || !board.CanEdit {
			return nil, refuse(api.Message(http.StatusForbidden, "You may no longer change this dashboard."))
		}
		if proposal.Section == panelsSection {
			return object("dashboard_uuid", board.UUID, "panels", changes.Values["widgets"], "before", changes.Values["before"], "removed", changes.Values["removed"]), nil
		}
		audience, err := dashboards.AudienceOf(ctx, in, board)
		if err != nil {
			return nil, err
		}
		if proposal.DraftRevision == nil || *proposal.DraftRevision != board.Revision || php.EncodeCanonical(audience.Object()) != php.EncodeCanonical(changes.Values["audience"]) {
			return nil, errMoved
		}
	}
	checked, problems, err := dashboards.Checked(ctx, in, board, document)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, problems[0].Message))
	}
	saved, err := dashboards.SaveChecked(ctx, in, board, checked, dashboards.AssistantOrigin)
	if errors.Is(err, dashboards.ErrChanged) {
		return nil, errMoved
	}
	if err != nil {
		return nil, err
	}
	if board == nil {
		// The draft's subject is about the dashboard from now on.
		if _, err := db.Exec(ctx, `update public.assistant_subjects set dashboard_id = ?, had_target = true, updated_at = ? where id = ?::uuid`,
			saved.ID, date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID); err != nil {
			return nil, err
		}
	}

	return savedDashboard(saved, board == nil), dashboardEvent(ctx, c.ID, run, saved, board == nil)
}

// setStatus ends a proposal.
func setStatus(ctx context.Context, proposal, status string, result *php.Object) error {
	var kept any
	if result != nil {
		kept = php.EncodeStored(result, false)
	}
	_, err := db.Exec(ctx, `update public.assistant_proposals set status = ?, result = coalesce(?::json, result), updated_at = ? where id = ?::uuid`,
		status, kept, date.Now(ctx).UTC().Truncate(time.Second), proposal)

	return err
}

// settlement is what differs between the drafts that are saved or discarded in the chat.
type settlement struct {
	section string
	// none, gone and moved are what is said when no draft waits, when this one does not wait any
	// more, and when what it changes was changed since.
	none, gone, moved string
	// check may keep the draft from being saved here, and apply saves it.
	check func(ctx context.Context) (*devices.AgentRefusal, error)
	apply func(ctx context.Context, in *access.Context, c *conversation, proposal *proposalRow, run *string) (*php.Object, error)
	saved func(done *php.Object) *php.Object
}

func conflict(message string) *devices.AgentRefusal {
	return &devices.AgentRefusal{Status: http.StatusConflict, Message: message}
}

// settle saves or discards a draft because the person said so in the chat. They have seen it:
// it is from an earlier answer.
func (a *workspaceReply) settle(ctx context.Context, in *access.Context, draft *conversation, save bool, how settlement) (*devices.AgentResult, *devices.AgentRefusal, error) {
	var (
		answer  *php.Object
		refusal *devices.AgentRefusal
	)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		if draft == nil {
			refusal = conflict(how.none)

			return nil
		}
		about, err := draft.again(ctx)
		if err != nil || about == nil {
			return cmpErr(err)
		}
		kept, err := about.latestDraft(ctx, how.section)
		if err != nil {
			return err
		}
		if kept == nil || kept.Status != "pending" {
			refusal = conflict(how.gone)

			return nil
		}
		if kept.RunID != nil && *kept.RunID == a.run.ID {
			refusal = conflict("The person has not seen this draft yet. Tell them what it shows, and that they can look at it, ask for changes, and save or discard it.")

			return nil
		}
		if !save {
			answer = object("saved", false, "discarded", true)
			if err := setStatus(ctx, kept.ID, "dismissed", nil); err != nil {
				return err
			}

			return emit(ctx, a.conversation.ID, &a.run.ID, "proposal", object("proposal_id", kept.ID))
		}
		if how.check != nil {
			if refusal, err = how.check(ctx); err != nil || refusal != nil {
				return err
			}
		}
		proposal, err := proposalByID(ctx, kept.ID, true)
		if err != nil || proposal == nil {
			return cmpErr(err)
		}
		done, err := how.apply(ctx, in, about, proposal, &a.run.ID)
		if errors.Is(err, errMoved) {
			refusal = conflict(how.moved)

			return setStatus(ctx, kept.ID, "superseded", nil)
		}
		if err != nil {
			return err
		}
		if err := setStatus(ctx, kept.ID, "applied", done); err != nil {
			return err
		}
		answer = how.saved(done)

		return emit(ctx, a.conversation.ID, &a.run.ID, "proposal", object("proposal_id", kept.ID))
	})
	if refused := answerIn(err); refused != nil {
		said, _ := php.Decode(refused.Body)

		return nil, conflict(rules.String(lookup(said, "message"))), nil
	}
	if late, err := notSaved(err); late != nil || err != nil {
		return nil, late, err
	}
	if refusal != nil {
		return nil, refusal, nil
	}

	return &devices.AgentResult{Data: answer}, nil, nil
}

// decideDraft saves or discards a dashboard's draft. One that others see too takes the button,
// which says who they are.
func (a *workspaceReply) decideDraft(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"dashboard_uuid", "required|uuid"}, {"decision", "required|in:save,discard"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	found, refusal, err := a.basisOf(ctx, in, rules.String(arguments.Values["dashboard_uuid"]))
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if found.board != nil && a.isEditing(found.board.UUID) {
		return nil, conflict("The person has this dashboard open with changes that are not saved. They put the panels in with the button below the draft, and save in the editor."), nil
	}

	return a.settle(ctx, in, found.about, rules.String(arguments.Values["decision"]) == "save", settlement{
		section: changeSection,
		none:    "No draft of this dashboard waits. What is saved stays as it is.",
		gone:    "This draft does not wait any more. Read it with get_dashboard; draft it again if the person still wants it.",
		moved:   movedOn,
		check: func(ctx context.Context) (*devices.AgentRefusal, error) {
			if found.board == nil {
				return nil, nil
			}
			audience, err := dashboards.AudienceOf(ctx, in, found.board)
			if err != nil || audience.Alone() {
				return nil, err
			}

			return conflict("Others can open this dashboard, so the person saves it with the button below the draft, which says who they are. Tell them so."), nil
		},
		apply: applyDashboard,
		saved: func(done *php.Object) *php.Object {
			return object("saved", true, "dashboard", object("uuid", done.Values["dashboard_uuid"], "name", done.Values["name"], "revision", done.Values["revision"]))
		},
	})
}
