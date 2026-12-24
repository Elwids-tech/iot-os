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
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Dashboards saved from the conversation (spec 045 US5, ADR-064). The model names devices,
// readings, a kind of panel and a title; the platform builds the document with the rules of
// Add panel and checks it as a save in the portal is. A dashboard only the person can open
// is saved at once, one others can open when the person confirms, and panels for a
// dashboard they are editing go to their editor.

const (
	listDashboardsTool = "list_dashboards"
	getDashboardTool   = "get_dashboard"
	saveDashboardTool  = "save_dashboard"
	// changeSection is a proposal to save, panelsSection one to add panels to the open editor.
	changeSection = "dashboard_change"
	panelsSection = "dashboard_panels"
	// maxPanelsAtOnce is how many panels one call may add or change.
	maxPanelsAtOnce = 12
)

// dashboardPeriods are the time ranges a dashboard may open with, all of which end now.
var dashboardPeriods = []string{"15m", "1h", "6h", "24h", "7d", "30d"}

const (
	listDashboardsText = "List dashboards the person may open, newest change first. Use it to find one they name. Answers with names, revisions, how many devices each shows and may_edit."
	getDashboardText   = "Read one dashboard: its name, revision, panels with their ids, types, titles and readings, whether the person may change it, and how many others can open it. Read it before you change it."
	saveDashboardText  = `Save a new dashboard for the person, or change one. A new one opens only for them until they share it. You name what each panel shows; the platform builds the panels, places them and checks everything.
New: give name and panels, and the period this conversation showed. Change: give dashboard_uuid and the revision you read, then only what changes: panels to add, panels with a panel_id to change (give what differs), remove_panels, or a new name. What you do not mention stays. A copy of a dashboard the person may open but not change: give copy_of and name.
It answers saved, needs_confirmation (others can open it: the person confirms below your answer, and nothing is saved before that) or given_to_editor (the person has it open with unsaved changes: they add the panels to their draft).`
)

func dashboardToolsOf(a *workspaceReply) []tool {
	kinds := php.List{}
	for _, kind := range dashboards.ParameterPanels {
		kinds = append(kinds, kind)
	}
	buckets := php.List{}
	for _, bucket := range dashboards.Buckets() {
		buckets = append(buckets, bucket)
	}
	periods := php.List{}
	for _, period := range dashboardPeriods {
		periods = append(periods, period)
	}
	text := func(description string) *php.Object { return object("description", description, "type", "string") }
	reading := object("type", "object", "properties", object("device_uuid", object("type", "string", "format", "uuid"),
		"parameter_uuid", object("description", "A reading of that device, from get_device_health.", "type", "string", "format", "uuid")),
		"required", php.List{"device_uuid", "parameter_uuid"})
	panel := object("type", "object", "properties", object(
		"panel_id", text("The panel to change, from get_dashboard. Leave out to add one."),
		"title", text("What it shows, in the person's language, without figures."),
		"type", object("description", "status: the latest values. gauge: up to 4 numbers on a scale. timeseries: numbers of one unit over time, and the one for a comparison this conversation showed. consumption: what up to 4 counters used in each bucket. table: the latest values in rows. controls: writable values the person can set. state_history: on/off or named states over time. color_history: colours over time. Leave out for the one that fits best.",
			"enum", kinds, "type", "string"),
		"readings", object("type", "array", "minItems", 1, "maxItems", 20, "items", reading),
		"bucket", object("description", "consumption only: the step of its bars. Leave out for automatic.", "enum", buckets, "type", "string")))

	return []tool{
		{Name: listDashboardsTool, Description: listDashboardsText, Required: php.List{},
			Properties: object("search", text("Part of the name."), "limit", object("type", "integer", "minimum", 1, "maximum", 50)),
			Handle: a.onDashboards(listDashboardsTool, func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
				return dashboards.ToolList(ctx, in, settings.From(ctx).Portal, arguments)
			})},
		{Name: getDashboardTool, Description: getDashboardText, Required: php.List{"dashboard_uuid"},
			Properties: object("dashboard_uuid", object("type", "string", "format", "uuid")), Handle: a.onDashboards(getDashboardTool, getDashboard)},
		{Name: saveDashboardTool, Description: saveDashboardText, Required: php.List{"left_out"},
			Properties: object(
				"dashboard_uuid", object("description", "The dashboard to change. Leave out for a new one.", "type", "string", "format", "uuid"),
				"revision", object("description", "The revision you read. Required with dashboard_uuid.", "type", "integer"),
				"copy_of", object("description", "For a new one that starts as a copy of this dashboard.", "type", "string", "format", "uuid"),
				"name", text("The dashboard's name. Required for a new one."),
				"period", object("description", "New dashboards only: the time range it opens with, which ends now. The length of the period the person named or this conversation showed. Leave out when there was none.",
					"enum", periods, "type", "string"),
				"panels", object("type", "array", "maxItems", maxPanelsAtOnce, "items", panel),
				"remove_panels", object("description", "The ids of panels to remove.", "type", "array", "items", object("type", "string")),
				"left_out", object("description", "Each part of what the person asked for, or of what this conversation showed and they want kept, that no panel shows, in their language: a percentage difference, a running time from a limit, a ranking. An empty list when nothing is left out.",
					"type", "array", "maxItems", 10, "items", object("type", "string"))),
			Handle: a.onDashboards(saveDashboardTool, a.saveDashboard)},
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

// getDashboard is a dashboard as the assistant needs it: what each panel shows, not how it
// is drawn.
func getDashboard(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"dashboard_uuid", "required|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	board, refusal, err := dashboards.ToolFind(ctx, in, rules.String(arguments.Values["dashboard_uuid"]))
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	audience, err := dashboards.AudienceOf(ctx, in, board)
	if err != nil {
		return nil, nil, err
	}
	panels, err := panelsOf(board)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	for _, panel := range panels {
		shown := object("id", panel.Values["id"], "type", panel.Values["type"], "title", panel.Values["title"])
		if sources := values(lookup(panel, "config", "sources")); len(sources) > 0 {
			readings := php.List{}
			for _, source := range sources {
				readings = append(readings, object("device_uuid", lookup(source, "device_uuid"), "device", lookup(source, "device_name"),
					"parameter_uuid", lookup(source, "parameter_uuid"), "reading", lookup(source, "label"), "unit", lookup(source, "unit")))
			}
			shown.Set("readings", readings)
		}
		listed = append(listed, shown)
	}

	return &devices.AgentResult{Data: object("uuid", board.UUID, "name", board.Name, "revision", php.Int(board.Revision), "archived", board.Archived,
		"may_edit", board.CanEdit, "others_who_can_open_it", seenBy(audience), "panels", listed), Targets: []string{board.UUID}}, nil, nil
}

// panelsOf are a dashboard's panels, each its own copy.
func panelsOf(board *dashboards.Board) ([]*php.Object, error) {
	stored, err := dashboards.Panels(board.Widgets)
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

/* ---------------------------------------------------------- save_dashboard */

// change is a dashboard as the assistant would save it.
type change struct {
	// board is the dashboard it changes, or nil for a new one.
	board *dashboards.Board
	// document is as a save keeps it.
	document *php.Object
	// panels says what happens to which panel; added are the new ones in full.
	panels, added php.List
	leftOut       php.List
	renamed       bool
}

func invalidArgument(field, message string) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return &devices.AgentRefusal{Invalid: invalid}
}

// claims is why a title may not stand: it gives a figure, which the panel may not show when
// it is opened (FR-033).
func claims(title string) string {
	if found := figuresIn(title, commonUnits, false); len(found) > 0 {
		return "Leave " + found[0].text + " out of the title: a panel shows the values as they are when it is opened."
	}

	return ""
}

func (a *workspaceReply) saveDashboard(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	invalid := rules.Validate(arguments, [][2]string{
		{"dashboard_uuid", "nullable|uuid"}, {"revision", "required_with:dashboard_uuid|nullable|integer|min:1"}, {"copy_of", "nullable|uuid"},
		{"name", "required_without:dashboard_uuid|nullable|string|max:120"},
		{"period", "nullable|in:" + strings.Join(dashboardPeriods, ",")},
		{"panels", "nullable|array|max:" + strconv.Itoa(maxPanelsAtOnce)}, {"panels.*", "array:panel_id,title,type,readings,bucket"},
		{"panels.*.panel_id", "nullable|string|max:100"}, {"panels.*.title", "nullable|string|max:120"},
		{"panels.*.type", "nullable|in:" + strings.Join(dashboards.ParameterPanels, ",")},
		{"panels.*.readings", "nullable|array|min:1|max:20"}, {"panels.*.readings.*", "array:device_uuid,parameter_uuid"},
		{"panels.*.readings.*.device_uuid", "required|uuid"}, {"panels.*.readings.*.parameter_uuid", "required|uuid"},
		{"panels.*.bucket", "nullable|in:" + strings.Join(dashboards.Buckets(), ",")},
		{"remove_panels", "nullable|array|max:100"}, {"remove_panels.*", "required|string|max:100"},
		{"left_out", "present|array|max:10"}, {"left_out.*", "required|string|max:300"},
	})
	if invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	wanted, refusal, err := a.changed(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if wanted.board != nil && a.isEditing(wanted.board.UUID) {
		if len(wanted.added) != len(wanted.panels) || wanted.renamed {
			return nil, &devices.AgentRefusal{Status: http.StatusConflict, Message: "The person has this dashboard open with changes that are not saved, so you can only add panels to it. " +
				"To change, remove or rename something, they first save or discard their changes."}, nil
		}

		return a.propose(ctx, wanted, panelsSection, dashboards.Audience{})
	}
	if wanted.board != nil {
		audience, err := dashboards.AudienceOf(ctx, in, wanted.board)
		if err != nil {
			return nil, nil, err
		}
		if !audience.Alone() {
			return a.propose(ctx, wanted, changeSection, audience)
		}
	}

	return a.saveNow(ctx, in, wanted)
}

// isEditing is whether the message came from this dashboard's editor, with edits not saved.
func (a *workspaceReply) isEditing(uuid string) bool {
	page := decoded(a.run.PageContext)

	return lookup(page, "editing") == php.Value(true) && lookup(page, "item", "kind") == php.Value("dashboard") && lookup(page, "item", "uuid") == php.Value(uuid)
}

// changed builds the dashboard the arguments ask for, and checks it as a save is.
func (a *workspaceReply) changed(ctx context.Context, in *access.Context, arguments *php.Object) (*change, *devices.AgentRefusal, error) {
	text := func(name string) string {
		value, _ := arguments.Values[name].(string)

		return strings.TrimSpace(value)
	}
	uuid, revision := strings.ToLower(text("dashboard_uuid")), int64(0)
	if uuid != "" {
		revision = rules.Whole(arguments.Values["revision"])
	}
	board, refusal, err := dashboards.ToolEdit(ctx, in, uuid, revision)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	from := board
	if source := strings.ToLower(text("copy_of")); source != "" {
		if board != nil {
			return nil, invalidArgument("copy_of", "Give copy_of for a new dashboard, or dashboard_uuid to change one."), nil
		}
		if from, refusal, err = dashboards.ToolFind(ctx, in, source); err != nil || refusal != nil {
			return nil, refusal, err
		}
	}
	wanted := &change{board: board, panels: php.List{}, added: php.List{}, leftOut: php.List{}}
	for _, one := range values(arguments.Values["left_out"]) {
		wanted.leftOut = append(wanted.leftOut, strings.TrimSpace(rules.String(one)))
	}
	document := php.NewObject()
	name := text("name")
	if why := claims(name); why != "" {
		return nil, invalidArgument("name", why), nil
	}
	if board != nil {
		wanted.renamed = name != "" && name != board.Name
		if name == "" {
			name = board.Name
		}
	}
	document.Set("name", name)
	var panels []*php.Object
	layouts := php.Value(nil)
	if from != nil {
		if panels, err = panelsOf(from); err != nil {
			return nil, nil, err
		}
		layouts = from.Layouts
		if from.Defaults != nil {
			document.Set("defaults", from.Defaults)
		}
	}
	if period := text("period"); period != "" {
		if board != nil {
			return nil, invalidArgument("period", "Only a new dashboard is given a period. The person sets this one's with its time range, and saves it."), nil
		}
		defaults, _ := php.ObjectOf(document.Values["defaults"])
		if defaults == nil {
			defaults = dashboards.Defaults()
		}
		defaults.Set("range", object("mode", "relative", "preset", period))
		document.Set("defaults", defaults)
	}
	at := func(id string) int {
		return slices.IndexFunc(panels, func(panel *php.Object) bool { return rules.String(panel.Values["id"]) == id })
	}
	var removed []string
	for i, one := range values(arguments.Values["remove_panels"]) {
		id := rules.String(one)
		found := at(id)
		if found < 0 {
			return nil, invalidArgument("remove_panels."+strconv.Itoa(i), "The dashboard has no panel with this id."), nil
		}
		wanted.panels = append(wanted.panels, object("change", "removed", "id", id, "type", panels[found].Values["type"], "title", panels[found].Values["title"]))
		panels, removed = slices.Delete(panels, found, found+1), append(removed, id)
	}
	var added []string
	for i, one := range values(arguments.Values["panels"]) {
		asked, _ := php.ObjectOf(one)
		field := "panels." + strconv.Itoa(i) + "."
		id, _ := asked.Values["panel_id"].(string)
		found := -1
		var was *php.Object
		if id != "" {
			if found = at(id); found < 0 {
				return nil, invalidArgument(field+"panel_id", "The dashboard has no panel with this id."), nil
			}
			was = panels[found]
		}
		panel, problems, err := composed(ctx, in, asked, was)
		if err != nil {
			return nil, nil, err
		}
		if len(problems) > 0 {
			return nil, invalidArgument(field+problems[0].Field, problems[0].Message), nil
		}
		happened := "changed"
		if was == nil {
			happened = "added"
			panels, added, wanted.added = append(panels, panel), append(added, rules.String(panel.Values["id"])), append(wanted.added, panel)
		} else {
			panels[found] = panel
		}
		wanted.panels = append(wanted.panels, object("change", happened, "id", panel.Values["id"], "type", panel.Values["type"], "title", panel.Values["title"]))
	}
	if len(wanted.panels) == 0 && !wanted.renamed && (board != nil || from == nil) {
		return nil, invalidArgument("panels", "Give the panels to add or change, the ones to remove, or a new name."), nil
	}
	widgets := php.List{}
	for _, panel := range panels {
		widgets = append(widgets, panel)
	}
	document.Set("widgets", widgets)
	document.Set("layouts", dashboards.Place(without(layouts, removed), added, false))
	checked, problems, err := dashboards.Checked(ctx, in, board, document)
	if err != nil {
		return nil, nil, err
	}
	if len(problems) > 0 {
		return nil, invalidArgument(namedProblem(problems[0], panels)), nil
	}
	wanted.document = checked

	return wanted, nil, nil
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

// composed is a panel as asked for: a new one, or was with what differs. The bands, colours
// and names someone gave the readings it keeps stay, and so do its settings when it stays
// the kind it is.
func composed(ctx context.Context, in *access.Context, asked, was *php.Object) (*php.Object, []dashboards.Problem, error) {
	title, _ := asked.Values["title"].(string)
	title = strings.TrimSpace(title)
	kind, _ := asked.Values["type"].(string)
	if title == "" && was == nil {
		return nil, []dashboards.Problem{{Field: "title", Message: "Give the panel a title."}}, nil
	}
	if why := claims(title); why != "" {
		return nil, []dashboards.Problem{{Field: "title", Message: why}}, nil
	}
	var readings []dashboards.Reading
	for _, one := range values(asked.Values["readings"]) {
		readings = append(readings, dashboards.Reading{Device: strings.ToLower(rules.String(lookup(one, "device_uuid"))), Parameter: strings.ToLower(rules.String(lookup(one, "parameter_uuid")))})
	}
	ask := dashboards.Ask{Kind: kind, Title: title, Readings: readings, Settings: php.NewObject()}
	if bucket := asked.Values["bucket"]; bucket != nil {
		ask.Settings.Set("bucket", bucket)
	}
	if was == nil {
		if len(readings) == 0 {
			return nil, []dashboards.Problem{{Field: "readings", Message: "Name the readings the panel shows."}}, nil
		}
		panel, problems, err := dashboards.Compose(ctx, in.OrganizationID, ask)

		return panel, problems, err
	}
	is := rules.String(was.Values["type"])
	if title == "" {
		ask.Title = rules.String(was.Values["title"])
	}
	if kind == "" && len(readings) == 0 && len(ask.Settings.Keys) == 0 {
		was.Set("title", ask.Title)

		return was, nil, nil
	}
	if !slices.Contains(dashboards.ParameterPanels, is) {
		return nil, []dashboards.Problem{{Field: "panel_id", Message: "Only the title of this panel can be changed here. The person changes the rest in the dashboard's editor."}}, nil
	}
	if kind == "" {
		ask.Kind = is
	}
	old := values(lookup(was, "config", "sources"))
	if len(readings) == 0 {
		for _, source := range old {
			ask.Readings = append(ask.Readings, dashboards.Reading{Device: rules.String(lookup(source, "device_uuid")), Parameter: rules.String(lookup(source, "parameter_uuid"))})
		}
	}
	panel, problems, err := dashboards.Compose(ctx, in.OrganizationID, ask)
	if err != nil || len(problems) > 0 {
		return nil, problems, err
	}
	config, _ := php.ObjectOf(panel.Values["config"])
	sources := php.List{}
	for _, source := range values(config.Values["sources"]) {
		kept := slices.IndexFunc(old, func(one php.Value) bool {
			return lookup(one, "device_uuid") == lookup(source, "device_uuid") && lookup(one, "parameter_uuid") == lookup(source, "parameter_uuid")
		})
		if kept >= 0 {
			source = old[kept]
		}
		sources = append(sources, source)
	}
	if is == ask.Kind {
		settings, _ := php.ObjectOf(was.Values["config"])
		for _, key := range ask.Settings.Keys {
			settings.Set(key, ask.Settings.Values[key])
		}
		config = settings
	}
	config.Set("sources", sources)
	panel.Set("config", config)
	panel.Set("id", was.Values["id"])
	panel.Set("description", was.Values["description"])

	return panel, nil, nil
}

/* --------------------------------------------------------- where it goes */

// summary is what the proposal keeps of a change, for the card in the portal.
func (w *change) summary() *php.Object {
	named := object("uuid", nil, "name", w.document.Values["name"])
	if w.board != nil {
		named.Set("uuid", w.board.UUID)
	}

	return object("dashboard", named, "renamed", w.renamed, "panels", w.panels, "left_out", w.leftOut)
}

// saveNow saves what only the person sees, and keeps what was done for the conversation.
func (a *workspaceReply) saveNow(ctx context.Context, in *access.Context, wanted *change) (*devices.AgentResult, *devices.AgentRefusal, error) {
	var saved *dashboards.Board
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		var err error
		if saved, err = dashboards.SaveChecked(ctx, in, wanted.board, wanted.document, dashboards.AssistantOrigin); err != nil {
			return err
		}
		about, err := a.aboutDashboard(ctx, saved)
		if err != nil {
			return err
		}
		if _, err := about.supersede(ctx, changeSection, panelsSection); err != nil {
			return err
		}
		if _, err := about.keepDashboardProposal(ctx, &a.run.ID, keptProposal{section: changeSection, status: "applied", revision: saved.Revision,
			changes: wanted.summary(), result: savedDashboard(saved, wanted.board == nil)}); err != nil {
			return err
		}

		return dashboardEvent(ctx, a.conversation.ID, &a.run.ID, saved, wanted.board == nil)
	})
	if refusal, err := notSaved(err); refusal != nil || err != nil {
		return nil, refusal, err
	}
	answer := object("saved", true, "created", wanted.board == nil, "dashboard", object("uuid", saved.UUID, "name", saved.Name, "revision", php.Int(saved.Revision)),
		"changes", wanted.panels, "left_out", wanted.leftOut, "opens_for", "only this person, and those who manage every dashboard, until they share it",
		"shown_below_your_answer", "The dashboard, with what was left out and a way to undo the change.")

	return &devices.AgentResult{Data: answer, Targets: []string{saved.UUID}}, nil, nil
}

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

// propose keeps a change for the person to decide.
func (a *workspaceReply) propose(ctx context.Context, wanted *change, section string, audience dashboards.Audience) (*devices.AgentResult, *devices.AgentRefusal, error) {
	replaced := false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		about, err := a.aboutDashboard(ctx, wanted.board)
		if err != nil {
			return err
		}
		// Panels for the editor add up: each is its own. A change to save is made on the saved
		// dashboard, so a later one takes its place.
		if section == changeSection {
			if replaced, err = about.supersede(ctx, section); err != nil {
				return err
			}
		}
		changes := wanted.summary()
		if section == changeSection {
			changes.Set("audience", audience.Object())
			changes.Set("document", wanted.document)
		} else {
			changes.Set("widgets", wanted.added)
		}
		id, err := about.keepDashboardProposal(ctx, &a.run.ID, keptProposal{section: section, status: "pending", revision: wanted.board.Revision, changes: changes})
		if err != nil {
			return err
		}

		return emit(ctx, a.conversation.ID, &a.run.ID, "proposal", object("proposal_id", id))
	})
	if refusal, err := notSaved(err); refusal != nil || err != nil {
		return nil, refusal, err
	}
	answer := object("saved", false, "dashboard", object("uuid", wanted.board.UUID, "name", wanted.board.Name, "revision", php.Int(wanted.board.Revision)),
		"changes", wanted.panels, "left_out", wanted.leftOut)
	if section == changeSection {
		answer.Set("needs_confirmation", true)
		answer.Set("others_who_can_open_it", seenBy(audience))
		answer.Set("replaced_a_change_still_waiting", replaced)
		answer.Set("shown_below_your_answer", "The change with a button to save it.")
	} else {
		answer.Set("given_to_editor", true)
		answer.Set("shown_below_your_answer", "The panels with a button that adds them to the person's draft.")
	}

	return &devices.AgentResult{Data: answer, Targets: []string{wanted.board.UUID}}, nil, nil
}

/* ------------------------------------------------- what the conversation keeps */

// aboutDashboard is the conversation through the subject for a dashboard, made when it has
// none. The general assistant works on dashboards, so its subject stays the latest.
func (a *workspaceReply) aboutDashboard(ctx context.Context, board *dashboards.Board) (*conversation, error) {
	views, err := throughEach(ctx, a.conversation.ID)
	if err != nil {
		return nil, err
	}
	about := &conversation{ID: a.conversation.ID, OrganizationID: a.conversation.OrganizationID, UserID: a.conversation.UserID, Scope: "dashboard", DashboardID: &board.ID}
	known := slices.IndexFunc(views, func(view conversation) bool {
		return view.Scope == "dashboard" && view.DashboardID != nil && *view.DashboardID == board.ID
	})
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
		id.String(), c.ID, run, kept.section, rules.String(lookup(kept.changes, "dashboard", "name")), kept.status, kept.revision,
		php.EncodeStored(kept.changes, false), result, hex.EncodeToString(sum[:]), c.SubjectID, at, at)

	return id.String(), err
}

/* ------------------------------------------------------------ the decision */

// errMoved ends a decision on a change that no longer fits: the proposal is superseded.
var errMoved = errors.New("the dashboard moved on")

// applyDashboard does what the person approved: it saves the change, or hands the panels to
// their editor. The caller holds the conversation's lock.
func applyDashboard(ctx context.Context, in *access.Context, c *conversation, proposal *proposalRow) (*php.Object, error) {
	if c.DashboardUUID == nil {
		return nil, refuse(api.Message(http.StatusNotFound, "This dashboard was deleted."))
	}
	board, err := dashboards.Find(ctx, in, *c.DashboardUUID)
	if err != nil {
		return nil, err
	}
	if board == nil || !board.CanEdit {
		return nil, refuse(api.Message(http.StatusForbidden, "You may no longer change this dashboard."))
	}
	changes, _ := php.ObjectOf(decoded(proposal.Changes))
	if proposal.Section == panelsSection {
		return object("dashboard_uuid", board.UUID, "panels", changes.Values["widgets"]), nil
	}
	audience, err := dashboards.AudienceOf(ctx, in, board)
	if err != nil {
		return nil, err
	}
	if proposal.DraftRevision == nil || *proposal.DraftRevision != board.Revision || php.EncodeCanonical(audience.Object()) != php.EncodeCanonical(changes.Values["audience"]) {
		return nil, errMoved
	}
	document, _ := php.ObjectOf(changes.Values["document"])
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

	return savedDashboard(saved, false), dashboardEvent(ctx, c.ID, nil, saved, false)
}
