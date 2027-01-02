package assistant

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/figures"
	"app/support/php"
	"app/support/rules"
)

// Panels as the assistant writes and reads them (spec 045 US5, ADR-069): every kind of
// panel with every setting its editor has. A setting a panel does not have is refused with
// the ones it has, and what differs is worked out from the documents, so that the assistant
// cannot say it changed something that stayed as it was.

type panelProblems = []dashboards.Problem

func panelProblem(field, message string) panelProblems {
	return panelProblems{{Field: field, Message: message}}
}

/* ------------------------------------------------------------- the schema */

func enumerated(names ...string) php.List {
	list := php.List{}
	for _, name := range names {
		list = append(list, name)
	}

	return list
}

func described(description string, pairs ...any) *php.Object {
	return object(append([]any{"description", description}, pairs...)...)
}

const colourText = "good, info, warning, critical or neutral, or #rrggbb. Use the names for what is good or bad."

// panelSchema is one panel of draft_dashboard.
func panelSchema() *php.Object {
	id := func(description string) *php.Object {
		return described(description, "type", "string", "format", "uuid")
	}
	text := func(description string) *php.Object { return described(description, "type", "string") }
	yes := func(description string) *php.Object { return described(description, "type", "boolean") }
	list := func(description string, items *php.Object) *php.Object {
		return described(description, "type", "array", "items", items)
	}
	nested := func(pairs ...any) *php.Object { return object("type", "object", "properties", object(pairs...)) }
	reading := nested("device_uuid", object("type", "string", "format", "uuid"), "parameter_uuid", id("A reading of that device, from get_device_health."))
	reading.Set("required", php.List{"device_uuid", "parameter_uuid"})
	settings := nested(
		"min", described("gauge: where the scale starts.", "type", "number"), "max", described("gauge: where the scale ends.", "type", "number"),
		"range_labels", yes("gauge: write the limit beside each colour range."),
		"columns", described("controls: cards in a row.", "enum", enumerated("auto", "1", "2", "3", "4"), "type", "string"),
		"bucket", described("consumption: the step of its bars.", "enum", enumerated(dashboards.Buckets()...), "type", "string"),
		"period", described("consumption, state_history with layout board: the dashboard's own period or a calendar one. 12mo is for consumption.", "enum", enumerated("dashboard", "today", "7d", "month", "12mo"), "type", "string"),
		"stacked", yes("consumption: put the counters on top of each other, so that each bar is what they used together, with the total of the period above. Usual for more than four devices. Not for counters that do not add up, such as energy in and out, or a main meter with the meters behind it."),
		"alert_limits", yes("timeseries: draw the limits of the automations that watch these readings."),
		"align", described("status.", "enum", enumerated("left", "center", "right"), "type", "string"),
		"value_size", described("status.", "enum", enumerated("auto", "sm", "md", "lg", "xl"), "type", "string"),
		"unit_style", described("status: how the unit is written; name puts it in the reading's name.", "enum", enumerated("small", "full", "raised", "name", "hidden"), "type", "string"),
		"detail", described("status: the line under a value, about the period.", "enum", enumerated("range", "change", "average", "none"), "type", "string"),
		"color_mode", described("status: what the colour range colours.", "enum", enumerated("value", "background", "none"), "type", "string"),
		"value_layout", described("status.", "enum", enumerated("stacked", "side"), "type", "string"),
		"trend", yes("status: the small chart under each value."),
		"layout", described("status: cells, tiles that share the space, or rows, for readings that belong side by side: say each reading's row in reading_settings, and the rows' names in rows. state_history: timeline; board, a row for each machine, door or pump with whether it is running, for how long and its share of the time, with how many are running above; or wall, whether each is running now and for how long, as large tiles for a TV.", "enum", enumerated(append(dashboards.StatLayouts(), dashboards.StateLayouts()...)...), "type", "string"),
		"order", described("state_history with layout board: attention puts the ones that are not running first, the longest first; fixed keeps the order of the readings.", "enum", enumerated(dashboards.BoardOrders()...), "type", "string"),
		"text_size", described("state_history with layout board or wall.", "enum", enumerated(dashboards.BoardTextSizes()...), "type", "string"),
		"rows", list("status with layout rows: what is said of each row, the first row first.", nested(
			"label", text("The row's name, at its start."), "bar", yes("A bar under each value, against the row's largest. For readings of one unit."))),
		"preset", described("status: a ready-made card of one device, filled with the readings its profile marks. energy_meter shows what an electricity meter used today, the current and voltage of each phase and apparent power. Give any reading of the device and the card takes the marked ones. none goes back to the plain panel.", "enum", enumerated(append(dashboards.StatPresets(), "none")...), "type", "string"),
		"compare_limit", described("status with a preset that compares groups, such as the phases of energy_meter: from how many percent off the average one is named, usually 10. 0 never says so.", "type", "number"),
		"show_trails", yes("location."), "show_labels", yes("location."),
		"trail_window", described("location: how far back trails go.", "enum", enumerated("1h", "6h", "24h", "7d"), "type", "string"),
	)
	settings.Set("description", "Settings of the panel. Give the ones to set; the others stay.")
	ranges := nested("from", described("Where the range starts, in the reading's unit. Leave out for the lowest one.", "type", "number"),
		"label", text("What it means, such as Too dry, in the person's language."), "color", text(colourText))
	ranges.Set("required", php.List{"label", "color"})
	states := nested("state", text("on or off, or the state's value."), "color", text(colourText))
	states.Set("required", php.List{"state", "color"})
	named := nested("state", text("on or off, or the state's value."), "name", text("What to call it, such as Idle, in the person's language."))
	named.Set("required", php.List{"state", "name"})
	look := nested(
		"device_uuid", id("Only this device's readings."), "parameter_uuid", id("Only this reading."),
		"label", text("Its name on the panel."), "decimals", described("0 to 10.", "type", "integer"), "shorten", yes("status: write 12,480 Wh as 12.5 kWh."),
		"row", described("status with layout rows: the row it stands in, 1 to 8, with up to 8 readings in each.", "type", "integer"),
		"color", text("status, gauge, consumption, timeseries: the colour of its line, bar or trend. "+colourText),
		"ranges", list("status, gauge, timeseries, table: colour ranges of a number, each up to where the next starts. They replace the ones there are; an empty list removes them.", ranges),
		"state_colors", list("state_history: the colour of each state. An empty list goes back to the profile's.", states),
		"running_states", list("state_history with layout board or wall: which states count as running, open or on, as the person means it. Usually on, or the states the profile calls good. For an on/off reading that is off while the machine runs, give off.", text("on or off, or the state's value.")),
		"state_names", list("state_history, status: what the states are called, where the device profile does not name them. An empty list removes them.", named),
		"follow_thresholds", yes("status, gauge, timeseries, table, state_history: take the ranges from the reading's thresholds, as a new panel does where it has them. false keeps what it shows as its own; giving ranges or state_colors does that too."),
	)
	place := nested("x", described("Column, 0 to 11.", "type", "integer"), "y", described("Row; 0 is the top.", "type", "integer"),
		"width", described("1 to 12 columns.", "type", "integer"), "height", described("Rows of 24 pixels.", "type", "integer"))
	place.Set("description", "Where it stands on 12 columns. A new one is 6 wide and 12 high, in the first gap; a board or wall is as wide as the dashboard. Give only what changes; panels in the way move down.")

	return nested(
		"panel_id", text("The panel to change. Leave out to add one."),
		"panel_ids", list("Several panels to change in the same way, instead of panel_id.", object("type", "string")),
		"title", text("What it shows, in the person's language, without figures."),
		"description", text("A line under the title. Empty removes it."),
		"type", described("Of readings: status (the latest values, large), gauge (up to 4 numbers on a scale), timeseries (numbers of one unit over time, and the one for a comparison this conversation showed), consumption (what up to 30 counters used in each step, and together when stacked), table (the latest values in rows), controls (writable values the person can set), state_history (on/off or named states over time; its layout board is the one for which of several machines are running), color_history. Without readings: text, device_health (whether devices are online, needs devices), location (a map, needs devices), alerts (what one automation raised, needs automation_uuid). Leave out for the one that fits the readings best.",
			"enum", enumerated(dashboards.PanelTypes()...), "type", "string"),
		"readings", described("What it shows. For a panel that is there: all it shows from now on.", "type", "array", "minItems", 1, "maxItems", maxPanelReadings, "items", reading),
		"devices", list("device_health, location: the devices.", object("type", "string", "format", "uuid")),
		"text", text("text: plain text, at most 4000 characters."),
		"automation_uuid", id("alerts: from find_items or on_page."),
		"geofence_uuid", text("location: an area to draw, from find_items. Empty removes it."),
		"links", described("Other dashboards the panel leads to: their names stand in its footer, to open with one click. Every kind of panel can have them. All of them, up to 10, with uuids from list_dashboards, \"mentions\" or on_page; an empty list removes them.",
			"type", "array", "maxItems", dashboards.MaxLinks, "items", object("type", "string", "format", "uuid")),
		"settings", settings,
		"reading_settings", list("How readings look. Each entry goes for every reading of the panel it fits, or for the device or reading it names.", look),
		"place", place,
	)
}

// panelRules check the shape of the panels; what a panel takes is checked where it is built.
func panelRules() [][2]string {
	in := func(names ...string) string { return "nullable|in:" + strings.Join(names, ",") }

	return [][2]string{
		{"panels", "nullable|array|max:" + strconv.Itoa(maxPanelsAtOnce)},
		{"panels.*", "array:panel_id,panel_ids,title,description,type,readings,devices,text,automation_uuid,geofence_uuid,links,settings,reading_settings,place"},
		{"panels.*.links", "nullable|array|max:" + strconv.Itoa(dashboards.MaxLinks)}, {"panels.*.links.*", "required|uuid"},
		{"panels.*.panel_id", "nullable|string|max:100"}, {"panels.*.panel_ids", "nullable|array|max:100"}, {"panels.*.panel_ids.*", "required|string|max:100"},
		{"panels.*.title", "nullable|string|max:120"}, {"panels.*.description", "nullable|string|max:1000"}, {"panels.*.type", in(dashboards.PanelTypes()...)},
		{"panels.*.readings", "nullable|array|min:1|max:" + strconv.Itoa(maxPanelReadings)}, {"panels.*.readings.*", "array:device_uuid,parameter_uuid"},
		{"panels.*.readings.*.device_uuid", "required|uuid"}, {"panels.*.readings.*.parameter_uuid", "required|uuid"},
		{"panels.*.devices", "nullable|array|min:1|max:50"}, {"panels.*.devices.*", "required|uuid"},
		{"panels.*.text", "nullable|string|max:4000"}, {"panels.*.automation_uuid", "nullable|uuid"}, {"panels.*.geofence_uuid", "nullable|uuid"},
		{"panels.*.settings", "nullable|array"},
		{"panels.*.settings.min", "nullable|numeric"}, {"panels.*.settings.max", "nullable|numeric"}, {"panels.*.settings.columns", in("auto", "1", "2", "3", "4")},
		{"panels.*.settings.bucket", in(dashboards.Buckets()...)}, {"panels.*.settings.period", in("dashboard", "today", "7d", "month", "12mo")}, {"panels.*.settings.stacked", "nullable|boolean"},
		{"panels.*.settings.align", in("left", "center", "right")}, {"panels.*.settings.value_size", in("auto", "sm", "md", "lg", "xl")},
		{"panels.*.settings.unit_style", in("small", "full", "raised", "name", "hidden")}, {"panels.*.settings.detail", in("range", "change", "average", "none")},
		{"panels.*.settings.color_mode", in("value", "background", "none")}, {"panels.*.settings.value_layout", in("stacked", "side")},
		{"panels.*.settings.trail_window", in("1h", "6h", "24h", "7d")},
		{"panels.*.settings.range_labels", "nullable|boolean"}, {"panels.*.settings.alert_limits", "nullable|boolean"}, {"panels.*.settings.trend", "nullable|boolean"},
		{"panels.*.settings.layout", in(append(dashboards.StatLayouts(), dashboards.StateLayouts()...)...)},
		{"panels.*.settings.order", in(dashboards.BoardOrders()...)}, {"panels.*.settings.text_size", in(dashboards.BoardTextSizes()...)}, {"panels.*.settings.preset", in(append(dashboards.StatPresets(), "none")...)},
		{"panels.*.settings.compare_limit", "nullable|numeric|between:0,100"},
		{"panels.*.settings.show_trails", "nullable|boolean"}, {"panels.*.settings.show_labels", "nullable|boolean"},
		{"panels.*.reading_settings", "nullable|array|max:" + strconv.Itoa(maxPanelReadings)},
		{"panels.*.reading_settings.*", "array:device_uuid,parameter_uuid,label,decimals,shorten,row,color,ranges,state_colors,running_states,state_names,follow_thresholds"},
		{"panels.*.reading_settings.*.device_uuid", "nullable|uuid"}, {"panels.*.reading_settings.*.parameter_uuid", "nullable|uuid"},
		{"panels.*.reading_settings.*.label", "nullable|string|max:120"}, {"panels.*.reading_settings.*.decimals", "nullable|integer|between:0,10"},
		{"panels.*.reading_settings.*.shorten", "nullable|boolean"}, {"panels.*.reading_settings.*.row", "nullable|integer|between:1,8"}, {"panels.*.reading_settings.*.color", "nullable|string|max:20"},
		{"panels.*.reading_settings.*.ranges", "nullable|array|max:20"}, {"panels.*.reading_settings.*.ranges.*", "array:from,label,color"},
		{"panels.*.reading_settings.*.ranges.*.from", "nullable|numeric"}, {"panels.*.reading_settings.*.ranges.*.label", "required|string|max:80"},
		{"panels.*.reading_settings.*.ranges.*.color", "required|string|max:20"},
		{"panels.*.reading_settings.*.follow_thresholds", "nullable|boolean"}, {"panels.*.reading_settings.*.state_colors", "nullable|array|max:50"}, {"panels.*.reading_settings.*.state_colors.*", "array:state,color"},
		{"panels.*.reading_settings.*.state_colors.*.state", "present"}, {"panels.*.reading_settings.*.state_colors.*.color", "required|string|max:20"},
		{"panels.*.reading_settings.*.running_states", "nullable|array|max:50"}, {"panels.*.reading_settings.*.running_states.*", "present"},
		{"panels.*.reading_settings.*.state_names", "nullable|array|max:50"}, {"panels.*.reading_settings.*.state_names.*", "array:state,name"},
		{"panels.*.reading_settings.*.state_names.*.state", "present"}, {"panels.*.reading_settings.*.state_names.*.name", "required|string|max:40"},
		{"panels.*.place", "nullable|array:x,y,width,height"}, {"panels.*.place.x", "nullable|integer|between:0,11"}, {"panels.*.place.y", "nullable|integer|between:0,2000"},
		{"panels.*.place.width", "nullable|integer|between:1,12"}, {"panels.*.place.height", "nullable|integer|between:2,100"},
	}
}

/* ------------------------------------------------------- a panel as asked */

// contentOf are the kinds of panel each part of what a panel shows is for.
var contentOf = []struct {
	field string
	kinds []string
}{
	{"readings", dashboards.ParameterPanels},
	{"reading_settings", dashboards.ParameterPanels},
	{"devices", []string{"device_health", "location"}},
	{"text", []string{"text"}},
	{"automation_uuid", []string{"alerts"}},
	{"geofence_uuid", []string{"location"}},
}

// composed is a panel as asked for: a new one, or was with what differs. What is not
// mentioned stays, and so do the names, colours and ranges of the readings it keeps.
func (a *workspaceReply) composed(ctx context.Context, in *access.Context, asked, was *php.Object) (*php.Object, panelProblems, error) {
	given := func(name string) bool { return asked.Values[name] != nil }
	title := strings.TrimSpace(textIn(asked, "title"))
	if title == "" && was == nil {
		return nil, panelProblem("title", "Give the panel a title."), nil
	}
	if why := claims(title); why != "" {
		return nil, panelProblem("title", why), nil
	}
	for _, field := range []string{"description", "text"} {
		if why, err := a.unsaid(ctx, textIn(asked, field)); err != nil || why != "" {
			return nil, panelProblem(field, why), err
		}
	}
	panel := object("id", nil, "schema_version", php.Int(2), "type", nil, "title", title, "description", "", "config", nil)
	is, kind := "", textIn(asked, "type")
	if was != nil {
		is = rules.String(was.Values["type"])
		panel.Set("id", was.Values["id"])
		panel.Set("description", rules.String(was.Values["description"]))
		if title == "" {
			panel.Set("title", was.Values["title"])
		}
	}
	if given("description") {
		panel.Set("description", strings.TrimSpace(textIn(asked, "description")))
	}
	if kind == "" {
		switch {
		case is != "":
			kind = is
		case given("text"):
			kind = "text"
		case given("automation_uuid"):
			kind = "alerts"
		case given("devices"):
			return nil, panelProblem("type", "Say how to show the devices: device_health for whether they are online, or location for a map."), nil
		}
	}
	for _, part := range contentOf {
		if given(part.field) && kind != "" && !slices.Contains(part.kinds, kind) {
			return nil, panelProblem(part.field, "A "+kind+" panel has no "+part.field+". It is for "+strings.Join(part.kinds, ", ")+"."), nil
		}
	}
	config, problems, err := a.contents(ctx, in, asked, was, is, kind, panel)
	if err != nil || len(problems) > 0 {
		return nil, problems, err
	}
	kind = rules.String(panel.Values["type"])
	if problems := settle(config, kind, asked.Values["settings"]); len(problems) > 0 {
		return nil, problems, nil
	}
	if preset := dashboards.PresetOf(config.Values["preset"]); preset != nil {
		if problems, err := prefilled(ctx, in, preset, config); err != nil || len(problems) > 0 {
			return nil, problems, err
		}
	}
	if given("reading_settings") {
		if problems, err := dressed(ctx, in, config, kind, values(asked.Values["reading_settings"])); err != nil || len(problems) > 0 {
			return nil, problems, err
		}
	}
	// Links stay whatever the panel becomes.
	var links []string
	if was != nil {
		links = dashboards.LinksOf(was)
	}
	if given("links") {
		links = nil
		for _, one := range values(asked.Values["links"]) {
			links = append(links, rules.String(one))
		}
		if why, err := dashboards.LinkRefused(ctx, in, links); err != nil || why != "" {
			return nil, panelProblem("links", why), err
		}
	}
	dashboards.SetLinks(config, links)
	panel.Set("config", config)

	return panel, nil, nil
}

// prefilled gives a ready-made card the readings its device's profile marks, keeping how the
// ones it has look.
func prefilled(ctx context.Context, in *access.Context, preset *dashboards.Preset, config *php.Object) (panelProblems, error) {
	old := values(config.Values["sources"])
	device := readingOf(old[0]).Device
	for _, source := range old {
		if readingOf(source).Device != device {
			return panelProblem("readings", dashboards.OneDevice), nil
		}
	}
	readings, err := dashboards.PresetReadings(ctx, in.OrganizationID, preset, device)
	if err != nil {
		return nil, err
	}
	if len(readings) == 0 {
		return panelProblem("settings.preset", preset.Unmarked), nil
	}
	built, problems, err := dashboards.Build(ctx, in.OrganizationID, "status", "Card", readings, nil)
	if err != nil || len(problems) > 0 {
		return problems, err
	}
	sources := php.List{}
	for _, source := range values(lookup(built, "config", "sources")) {
		if kept := slices.IndexFunc(old, func(one php.Value) bool { return readingOf(one) == readingOf(source) }); kept >= 0 {
			source = old[kept]
		}
		sources = append(sources, source)
	}
	config.Set("sources", sources)

	return nil, nil
}

func textIn(asked *php.Object, name string) string {
	value, _ := asked.Values[name].(string)

	return value
}

// contents is what the panel shows, as its config; it sets the panel's type, and the id of
// a new one.
func (a *workspaceReply) contents(ctx context.Context, in *access.Context, asked, was *php.Object, is, kind string, panel *php.Object) (*php.Object, panelProblems, error) {
	config := object("sources", php.List{})
	if was != nil && is == kind {
		if kept, isObject := php.ObjectOf(was.Values["config"]); isObject {
			config = kept
		}
	}
	if kind == "" || slices.Contains(dashboards.ParameterPanels, kind) {
		return ofReadings(ctx, in, asked, was, is, kind, panel, config)
	}
	panel.Set("type", kind)
	if was == nil {
		panel.Set("id", uuid.NewString())
	}
	switch kind {
	case "text":
		if text := strings.TrimSpace(textIn(asked, "text")); text != "" {
			config.Set("text", text)
		}
		if config.Values["text"] == nil {
			return nil, panelProblem("text", "Give the text the panel shows."), nil
		}
	case "alerts":
		if !in.Can(authorization.WorkflowView) {
			return nil, panelProblem("automation_uuid", "The person may not see automations."), nil
		}
		if automation := textIn(asked, "automation_uuid"); automation != "" {
			config.Set("workflow_uuid", strings.ToLower(automation))
		}
		if config.Values["workflow_uuid"] == nil {
			return nil, panelProblem("automation_uuid", "Name the automation, from find_items."), nil
		}
	case "device_health", "location":
		name := map[string]string{"device_health": "devices", "location": "location_device_uuids"}[kind]
		if named := values(asked.Values["devices"]); len(named) > 0 {
			listed := php.List{}
			for _, device := range named {
				one := php.Value(strings.ToLower(rules.String(device)))
				if !slices.Contains(listed, one) {
					listed = append(listed, one)
				}
			}
			if kind == "device_health" {
				for i, one := range listed {
					listed[i] = object("device_uuid", one)
				}
			}
			config.Set(name, listed)
		}
		if empty(config.Values[name]) && config.Values["workflow_uuid"] == nil {
			return nil, panelProblem("devices", "Name the devices, from find_devices."), nil
		}
		if fence, isText := asked.Values["geofence_uuid"].(string); isText {
			config.Delete("geofence_uuid")
			if fence != "" {
				config.Set("geofence_uuid", strings.ToLower(fence))
			}
		}
	}

	return config, nil, nil
}

func ofReadings(ctx context.Context, in *access.Context, asked, was *php.Object, is, kind string, panel, config *php.Object) (*php.Object, panelProblems, error) {
	old := php.List{}
	if was != nil {
		old = values(lookup(was, "config", "sources"))
	}
	var readings []dashboards.Reading
	for _, one := range values(asked.Values["readings"]) {
		readings = append(readings, readingOf(one))
	}
	if len(readings) == 0 {
		if is == kind && len(old) > 0 {
			panel.Set("type", kind)

			return config, nil, nil
		}
		for _, source := range old {
			readings = append(readings, readingOf(source))
		}
	}
	if len(readings) == 0 {
		return nil, panelProblem("readings", "Name the readings the panel shows."), nil
	}
	built, problems, err := dashboards.Compose(ctx, in.OrganizationID, dashboards.Ask{Kind: kind, Title: rules.String(panel.Values["title"]), Readings: readings})
	if err != nil || len(problems) > 0 {
		return nil, problems, err
	}
	fresh, _ := php.ObjectOf(built.Values["config"])
	applying, err := followedBy(ctx, in.OrganizationID, values(fresh.Values["sources"]))
	if err != nil {
		return nil, nil, err
	}
	sources := php.List{}
	for _, source := range values(fresh.Values["sources"]) {
		kept := slices.IndexFunc(old, func(one php.Value) bool { return readingOf(one) == readingOf(source) })
		if kept >= 0 {
			source = old[kept]
		} else if added, isObject := php.ObjectOf(source); isObject && applying[readingOf(added)].fits(rules.String(built.Values["type"])) {
			// A new reading follows its thresholds wherever it has them (FR-013).
			follow(added)
			source = added
		}
		sources = append(sources, source)
	}
	if is != rules.String(built.Values["type"]) {
		config = fresh
	} else if is == "consumption" && fresh.Values["stacked"] != nil && !dashboards.Stacks(sourceReadings(old)) {
		// It compared a few and now shows many, as a new panel would.
		config.Set("stacked", true)
	}
	config.Set("sources", sources)
	panel.Set("type", built.Values["type"])
	if was == nil {
		panel.Set("id", built.Values["id"])
	}

	return config, nil, nil
}

func sourceReadings(sources php.List) []dashboards.Reading {
	readings := make([]dashboards.Reading, len(sources))
	for i, source := range sources {
		readings[i] = readingOf(source)
	}

	return readings
}

func readingOf(one php.Value) dashboards.Reading {
	return dashboards.Reading{Device: strings.ToLower(rules.String(lookup(one, "device_uuid"))), Parameter: strings.ToLower(rules.String(lookup(one, "parameter_uuid")))}
}

// settle sets the panel's own settings.
func settle(config *php.Object, kind string, asked php.Value) panelProblems {
	settings, isObject := php.ObjectOf(asked)
	if !isObject {
		return nil
	}
	takes := dashboards.SettingsOf(kind)
	for _, name := range settings.Keys {
		value := settings.Values[name]
		if value == nil {
			continue
		}
		if !slices.Contains(takes, name) {
			has := "It has no settings of its own."
			if len(takes) > 0 {
				has = "It has: " + strings.Join(takes, ", ") + "."
			}

			return panelProblem("settings."+name, "A "+kind+" panel has no "+name+". "+has)
		}
		if name == "preset" && value == php.Value("none") {
			config.Delete(name)

			continue
		}
		config.Set(name, value)
		if name == "layout" && settings.Values["preset"] == nil {
			// A layout of their own is instead of the ready-made one.
			config.Delete("preset")
		}
	}
	if kind == "consumption" && settings.Values["bucket"] == nil && settings.Values["period"] != nil && settings.Values["period"] != "dashboard" {
		// Calendar periods choose their own bars.
		config.Set("bucket", "auto")
	}

	return nil
}

/* --------------------------------------------------- how readings look */

var lookOf = []struct {
	field, why string
	fits       func(kind string, c dashboards.Candidate) bool
}{
	{"label", "", func(string, dashboards.Candidate) bool { return true }},
	{"decimals", "Decimals are for numbers, on any panel but controls.", func(kind string, c dashboards.Candidate) bool { return c.Numeric() && kind != "controls" }},
	{"shorten", "Only a status panel shortens numbers.", func(kind string, c dashboards.Candidate) bool { return c.Numeric() && kind == "status" }},
	{"row", "Only a status panel has rows.", func(kind string, _ dashboards.Candidate) bool { return kind == "status" }},
	{"color", "A colour of its own is for readings on status, gauge, consumption and timeseries panels. For what is good or bad use ranges or state_colors.",
		func(kind string, _ dashboards.Candidate) bool {
			return slices.Contains([]string{"status", "gauge", "consumption", "timeseries"}, kind)
		}},
	{"ranges", "Colour ranges are for numbers, on status, gauge, timeseries and table panels.", func(kind string, c dashboards.Candidate) bool {
		return c.Numeric() && slices.Contains([]string{"status", "gauge", "timeseries", "table"}, kind)
	}},
	{"state_colors", "Only a state_history panel has colours for states.", func(kind string, _ dashboards.Candidate) bool { return kind == "state_history" }},
	{"running_states", "Only a state_history panel with layout board or wall has states that count as running.", func(kind string, _ dashboards.Candidate) bool { return kind == "state_history" }},
	{"state_names", "Only the states of on/off and named readings have names, on state_history and status panels.", func(kind string, c dashboards.Candidate) bool {
		return c.Stateful() && (kind == "state_history" || kind == "status")
	}},
	{"follow_thresholds", "Thresholds are followed on status, gauge, timeseries, table and state_history panels.", func(kind string, _ dashboards.Candidate) bool {
		return slices.Contains([]string{"status", "gauge", "timeseries", "table", "state_history"}, kind)
	}},
}

// dressed sets how the panel's readings look.
func dressed(ctx context.Context, in *access.Context, config *php.Object, kind string, asked php.List) (panelProblems, error) {
	sources := slices.Clone(values(config.Values["sources"]))
	var readings []dashboards.Reading
	for _, source := range sources {
		readings = append(readings, readingOf(source))
	}
	candidates, problems, err := dashboards.Candidates(ctx, in.OrganizationID, readings)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return panelProblem("readings", "The panel shows a reading its device no longer has. Give the readings it should show."), nil
	}
	applying, err := followedBy(ctx, in.OrganizationID, sources)
	if err != nil {
		return nil, err
	}
	for i, one := range asked {
		look, _ := php.ObjectOf(one)
		field := "reading_settings." + strconv.Itoa(i)
		only := readingOf(one)
		var meant []int
		for at, reading := range readings {
			if (only.Device == "" || only.Device == reading.Device) && (only.Parameter == "" || only.Parameter == reading.Parameter) {
				meant = append(meant, at)
			}
		}
		if len(meant) == 0 {
			return panelProblem(field, "The panel does not show that reading."), nil
		}
		if rules.Truthy(look.Values["follow_thresholds"]) && (look.Values["ranges"] != nil || look.Values["state_colors"] != nil) {
			return panelProblem(field+".follow_thresholds", "Give ranges or follow the reading's thresholds, not both."), nil
		}
		for _, setting := range lookOf {
			value := look.Values[setting.field]
			if value == nil {
				continue
			}
			set := false
			for _, at := range meant {
				if !setting.fits(kind, candidates[at]) {
					continue
				}
				source, _ := php.ObjectOf(sources[at])
				if why := dress(source, setting.field, value, candidates[at], kind, applying); why != "" {
					return panelProblem(field+"."+setting.field, why), nil
				}
				sources[at], set = source, true
			}
			if !set {
				return panelProblem(field+"."+setting.field, setting.why), nil
			}
		}
	}
	config.Set("sources", sources)

	return nil, nil
}

const colourProblem = "Give the colour as good, info, warning, critical, neutral or #rrggbb."

// dress sets one setting of a reading, or says why it cannot be.
func dress(source *php.Object, field string, value php.Value, candidate dashboards.Candidate, kind string, applying followed) string {
	switch field {
	case "follow_thresholds":
		if !rules.Truthy(value) {
			applying.unfollow(source)

			return ""
		}
		if !applying[readingOf(source)].fits(kind) {
			return "That reading has no thresholds to follow. Give ranges instead, or set them on the Thresholds page of its device profile."
		}
		follow(source)
		source.Delete("range_colors")
		source.Delete("state_colors")
	case "label":
		source.Set("label", strings.TrimSpace(rules.String(value)))
	case "decimals":
		source.Set("precision", php.Int(rules.Whole(value)))
	case "shorten":
		source.Set("shorten", value)
	case "row":
		source.Set("row", php.Int(rules.Whole(value)))
	case "color":
		colour, known := dashboards.Colour(rules.String(value))
		if !known {
			return colourProblem
		}
		source.Set("color", colour)
	case "ranges":
		lowest, thresholds := object("label", dashboards.NeutralLabel, "color", dashboards.NeutralColour), php.List{}
		based := false
		for _, one := range values(value) {
			colour, known := dashboards.Colour(rules.String(lookup(one, "color")))
			if !known {
				return colourProblem
			}
			label, from := strings.TrimSpace(rules.String(lookup(one, "label"))), lookup(one, "from")
			if from == nil {
				if based {
					return "Only the lowest range has no from. Give the others where they start."
				}
				lowest, based = object("label", label, "color", colour), true

				continue
			}
			thresholds = append(thresholds, object("value", from, "label", label, "color", colour))
		}
		source.Set("base", lowest)
		source.Set("thresholds", thresholds)
		// Ranges of its own are what the panel shows from now on.
		source.Delete("follow_thresholds")
		source.Delete("range_colors")
	case "state_colors":
		coloured := php.List{}
		for _, one := range values(value) {
			colour, known := dashboards.Colour(rules.String(lookup(one, "color")))
			if !known {
				return colourProblem
			}
			state, why := stateNamed(candidate, lookup(one, "state"))
			if why != "" {
				return why
			}
			coloured = append(coloured, object("value", state, "color", colour))
		}
		if len(coloured) > 0 {
			applying.unfollow(source)
		}
		source.Delete("state_colors")
		if len(coloured) > 0 {
			source.Set("state_colors", coloured)
		}
	case "running_states":
		running := php.List{}
		for _, one := range values(value) {
			state, why := stateNamed(candidate, one)
			if why != "" {
				return why
			}
			running = append(running, state)
		}
		source.Set("running_values", running)
	case "state_names":
		named := php.List{}
		for _, one := range values(value) {
			state, why := stateNamed(candidate, lookup(one, "state"))
			if why != "" {
				return why
			}
			if name := candidate.StateName(state); name != "" {
				return "The device profile calls that state " + name + ", and its names are used everywhere. A person changes it in the profile."
			}
			named = append(named, object("value", state, "label", strings.TrimSpace(rules.String(lookup(one, "name")))))
		}
		source.Set("state_labels", named)
	}

	return ""
}

// stateNamed is a state of a reading as the document has it, or why it has no such state.
func stateNamed(candidate dashboards.Candidate, given php.Value) (php.Value, string) {
	if candidate.Boolean() {
		on, known := map[string]bool{"on": true, "true": true, "1": true, "off": false, "false": false, "": false, "0": false}[strings.ToLower(rules.String(given))]
		if !known {
			return nil, "The states of this reading are on and off."
		}

		return on, ""
	}
	state, states := rules.String(given), candidate.States()
	if len(states) > 0 && !slices.Contains(states, state) {
		return nil, "The states of this reading are " + strings.Join(states, ", ") + "."
	}

	return state, ""
}

// stateGiven is a state as the assistant writes it.
func stateGiven(state php.Value) php.Value {
	if on, isBool := state.(bool); isBool {
		return map[bool]string{true: "on", false: "off"}[on]
	}

	return state
}

/* -------------------------------------------------------- words on a panel */

// unsaid is why a text of the assistant may not stand on a dashboard: it gives a figure the
// person did not write, which goes on saying so when the readings have changed.
func (a *workspaceReply) unsaid(ctx context.Context, text string) (string, error) {
	for _, figure := range figures.In(text, figures.CommonUnits, false) {
		written := false
		for _, reading := range figure.Readings {
			assumed, err := a.assumed(ctx, php.Float(reading.Value))
			if err != nil {
				return "", err
			}
			written = written || !assumed
		}
		if !written {
			return "Leave " + figure.Text + " out: this text stays as it is when the readings change. Only a figure the person gave can stand here.", nil
		}
	}

	return "", nil
}

// ownRanges is whether a panel has a limit the person did not write.
func (a *workspaceReply) ownRanges(ctx context.Context, panel *php.Object) (bool, error) {
	for _, source := range values(lookup(panel, "config", "sources")) {
		for _, threshold := range values(lookup(source, "thresholds")) {
			if assumed, err := a.assumed(ctx, lookup(threshold, "value")); err != nil || assumed {
				return assumed, err
			}
		}
	}

	return false, nil
}

/* ------------------------------------------------------- a panel as it is */

// shownPanel is a panel as the assistant reads it, in the words it writes one with.
func shownPanel(panel *php.Object, layouts php.Value, applying followed) *php.Object {
	kind := rules.String(panel.Values["type"])
	shown := object("id", panel.Values["id"], "type", kind, "title", panel.Values["title"])
	if description := rules.String(panel.Values["description"]); description != "" {
		shown.Set("description", description)
	}
	config, _ := php.ObjectOf(panel.Values["config"])
	if config == nil {
		config = php.NewObject()
	}
	if sources := values(config.Values["sources"]); len(sources) > 0 {
		readings := php.List{}
		for _, source := range sources {
			one := object("device_uuid", lookup(source, "device_uuid"), "device", lookup(source, "device_name"),
				"parameter_uuid", lookup(source, "parameter_uuid"), "reading", lookup(source, "label"), "unit", lookup(source, "unit"))
			if follows(source) {
				one.Set("follows_thresholds", true)
				source = applying.drawn(source)
			}
			if decimals := lookup(source, "precision"); decimals != nil {
				one.Set("decimals", decimals)
			}
			if rules.Truthy(lookup(source, "shorten")) {
				one.Set("shorten", true)
			}
			if row := lookup(source, "row"); row != nil {
				one.Set("row", row)
			}
			if slices.Contains([]string{"status", "gauge", "consumption", "timeseries"}, kind) {
				one.Set("color", lookup(source, "color"))
			}
			if ranges := rangesOf(source); len(ranges) > 0 {
				one.Set("ranges", ranges)
			}
			if colours := values(lookup(source, "state_colors")); len(colours) > 0 {
				states := php.List{}
				for _, each := range colours {
					states = append(states, object("state", stateGiven(lookup(each, "value")), "color", dashboards.ColourName(rules.String(lookup(each, "color")))))
				}
				one.Set("state_colors", states)
			}
			if running := values(lookup(source, "running_values")); len(running) > 0 {
				states := php.List{}
				for _, each := range running {
					states = append(states, stateGiven(each))
				}
				one.Set("running_states", states)
			}
			if labels := values(lookup(source, "state_labels")); len(labels) > 0 {
				names := php.List{}
				for _, each := range labels {
					names = append(names, object("state", stateGiven(lookup(each, "value")), "name", lookup(each, "label")))
				}
				one.Set("state_names", names)
			}
			readings = append(readings, one)
		}
		shown.Set("readings", readings)
	}
	for _, part := range [][2]string{{"devices", "devices"}, {"devices", "location_device_uuids"}, {"text", "text"}, {"automation_uuid", "workflow_uuid"}, {"geofence_uuid", "geofence_uuid"}} {
		if value := config.Values[part[1]]; value != nil && !empty(value) {
			shown.Set(part[0], value)
		}
	}
	if links := dashboards.LinksOf(panel); len(links) > 0 {
		shown.Set("links", enumerated(links...))
	}
	settings := php.NewObject()
	for _, name := range dashboards.SettingsOf(kind) {
		if value := dashboards.SettingOf(kind, config, name); value != nil {
			settings.Set(name, value)
		}
	}
	if len(settings.Keys) > 0 {
		shown.Set("settings", settings)
	}
	if at, placed := dashboards.RectOf(layouts, rules.String(panel.Values["id"])); placed {
		shown.Set("place", object("x", at.X, "y", at.Y, "width", at.Width, "height", at.Height))
	}

	return shown
}

// rangesOf are a reading's colour ranges, the lowest first, or none.
func rangesOf(source php.Value) php.List {
	thresholds := values(lookup(source, "thresholds"))
	base := lookup(source, "base")
	if len(thresholds) == 0 && (base == nil || strings.EqualFold(rules.String(lookup(base, "color")), dashboards.NeutralColour)) {
		return nil
	}
	ranges := php.List{object("label", lookup(base, "label"), "color", dashboards.ColourName(rules.String(lookup(base, "color"))))}
	for _, one := range thresholds {
		ranges = append(ranges, object("from", lookup(one, "value"), "label", lookup(one, "label"), "color", dashboards.ColourName(rules.String(lookup(one, "color")))))
	}

	return ranges
}

/* ------------------------------------------------------------ what differs */

// alike is whether two values of a document say the same: 0 and 0.0 do, and so do nothing
// and an empty text or list.
func alike(a, b php.Value) bool {
	nothing := func(value php.Value) bool { return value == nil || value == php.Value("") || empty(value) }
	if nothing(a) || nothing(b) {
		return nothing(a) && nothing(b)
	}

	return php.EncodeCanonical(flat(a)) == php.EncodeCanonical(flat(b))
}

func flat(value php.Value) php.Value {
	switch value := value.(type) {
	case php.Int:
		return php.Float(value)
	case string:
		if strings.HasPrefix(value, "#") {
			return strings.ToLower(value)
		}
	case php.List:
		out := php.List{}
		for _, one := range value {
			out = append(out, flat(one))
		}

		return out
	case *php.Object:
		out := php.NewObject()
		for _, key := range value.Keys {
			out.Set(key, flat(value.Values[key]))
		}

		return out
	}

	return value
}

// panelDiffers are the parts of a panel that are not as they were, by the names the portal has
// words for.
func panelDiffers(was, is *php.Object) php.List {
	found := php.List{}
	add := func(name string, same bool) {
		if !same && !slices.Contains(found, php.Value(name)) {
			found = append(found, name)
		}
	}
	for _, name := range []string{"title", "description", "type"} {
		add(name, alike(was.Values[name], is.Values[name]))
	}
	before, after := values(lookup(was, "config", "sources")), values(lookup(is, "config", "sources"))
	add("readings", slices.EqualFunc(before, after, func(a, b php.Value) bool { return readingOf(a) == readingOf(b) }))
	for _, source := range after {
		at := slices.IndexFunc(before, func(one php.Value) bool { return readingOf(one) == readingOf(source) })
		if at < 0 {
			continue
		}
		old := before[at]
		add("ranges", alike(rangesOf(old), rangesOf(source)))
		add("ranges", alike(lookup(old, "follow_thresholds"), lookup(source, "follow_thresholds")))
		for name, key := range map[string]string{"label": "label", "decimals": "precision", "color": "color", "state_colors": "state_colors", "shorten": "shorten", "layout": "row", "running_states": "running_values", "state_names": "state_labels"} {
			add(name, alike(lookup(old, key), lookup(source, key)))
		}
	}
	for name, key := range map[string]string{"text": "text", "automation": "workflow_uuid", "geofence": "geofence_uuid"} {
		add(name, alike(lookup(was, "config", key), lookup(is, "config", key)))
	}
	shows := func(panel *php.Object) php.List {
		list := php.List{}
		for _, one := range values(lookup(panel, "config", "devices")) {
			list = append(list, lookup(one, "device_uuid"))
		}

		return append(list, values(lookup(panel, "config", "location_device_uuids"))...)
	}
	add("devices", alike(shows(was), shows(is)))
	add("links", slices.Equal(dashboards.LinksOf(was), dashboards.LinksOf(is)))
	if alike(was.Values["type"], is.Values["type"]) {
		before, _ := php.ObjectOf(was.Values["config"])
		after, _ := php.ObjectOf(is.Values["config"])
		sort := rules.String(is.Values["type"])
		for _, name := range dashboards.SettingsOf(sort) {
			same := alike(dashboards.SettingOf(sort, before, name), dashboards.SettingOf(sort, after, name))
			if name == "min" || name == "max" {
				name = "scale"
			}
			add(name, same)
		}
	}
	slices.SortStableFunc(found, func(a, b php.Value) int { return strings.Compare(rules.String(a), rules.String(b)) })

	return found
}

/* -------------------------------------------------- things to put on a panel */

const (
	findItemsTool = "find_items"
	findItemsText = "Find an automation, a place in the hierarchy, a device profile, a data source, a gateway or an area on the map (geofence) by name, for its uuid: an automation for an alerts panel or switch_work, a place or a profile for find_devices, a geofence for a map. Items the person tagged come with their uuid in \"mentions\" already."
)

// itemSources are what find_items reads, each with the permission its own list asks for.
var itemSources = map[string]struct{ permission, from string }{
	"automation":  {authorization.WorkflowView, `public.automation_workflows where archived_at is null and`},
	"place":       {authorization.DeviceView, `public.entities where archived_at is null and`},
	"profile":     {"DeviceProfile.view", `public.device_profiles where deleted_at is null and`},
	"data_source": {authorization.DeviceView, `public.device_adapters where`},
	"gateway":     {authorization.DeviceView, `public.sparkplug_gateways where`},
	"geofence":    {authorization.DeviceView, `public.geofences where`},
}

var itemKinds = []string{"automation", "place", "profile", "data_source", "gateway", "geofence"}

func findItems(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"kind", "required|in:" + strings.Join(itemKinds, ",")}, {"search", "nullable|string|max:120"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	source := itemSources[rules.String(arguments.Values["kind"])]
	if !in.Can(source.permission) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	search := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(textIn(arguments, "search")))
	found, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from `+source.from+` organization_id = ? and name ilike ? order by lower(name), id limit 31`,
		in.OrganizationID, "%"+search+"%")
	if err != nil {
		return nil, nil, err
	}
	items := php.List{}
	for _, one := range found[:min(len(found), 30)] {
		items = append(items, object("uuid", one.UUID, "name", one.Name))
	}

	return &devices.AgentResult{Data: object("items", items, "more", len(found) > 30)}, nil, nil
}
