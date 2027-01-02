package assistant

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/agents"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/figures"
	"app/support/php"
	"app/support/rules"
)

// The charts and comparisons below a reply (spec 045 US4). A chart is a dashboard panel
// that is on no dashboard, checked as one. What is kept names devices, readings and a
// period, never a reading (FR-026): the portal reads again, as the person who looks.

const (
	compareTool    = "compare"
	totalUsageTool = "total_usage"
	showPanelTool  = "show_panel"
	// maxViews is how many charts and tables one reply may show.
	maxViews = 6
	// maxShown is how many readings a chart in an answer shows; a consumption panel shows
	// as many as on a dashboard.
	maxShown       = 8
	panelView      = "panel"
	comparisonView = "comparison"
	groupsView     = "groups"
)

const (
	compareExtra    = " Call it for one reading too, for its figures over a period. difference_in_words says which is higher and by how much: use it as it stands. The person sees its chart and its table below your answer, so do not repeat every figure."
	totalUsageExtra = " Call it also for which of many devices used the most. The person sees a chart with the total and each device's use below your answer, so name the total and the largest few, not the whole list."
	groupsExtra     = " With a title, the person sees the groups below your answer, so name the total and the few that matter, not the whole list. Leave the title out for a look on the way to the answer, such as the first steps of a why."
	drawText        = "How the person first sees them. bars unless they asked for something else. doughnut only for parts of one whole, such as each line's share of the energy. They can change it."
	titleText       = "What the chart and the table show, in a few words of the person's language, without figures."
	showPanelText   = "Show the person a chart below your answer: of up to 8 readings, or of what up to 30 counters used. It reads the stored values itself, so call get_measurements, compare or total_usage when you need the figures. compare and total_usage show their own chart: do not add the same one."
)

// shownPanels are the panels a reply may show: the ones that only show readings.
var shownPanels = []string{"timeseries", "consumption", "state_history", "status", "table"}

// viewToolsOf are the tools that show something. They read stored values, so the switch
// for readings holds for them too.
func viewToolsOf(a *workspaceReply) []tool {
	// titled is an agent tool that shows what it answers with, under a title.
	titled := func(name, as, extra string, required php.List, run reads) tool {
		description, schema := agents.ToolSchema(as)
		properties := object("title", object("description", titleText, "type", "string"))
		inside, _ := schema.Values["properties"].(*php.Object)
		for _, key := range inside.Keys {
			properties.Set(key, inside.Values[key])
		}

		return tool{Name: name, Description: description + extra, Properties: properties, Required: required, Handle: a.reading(name, run)}
	}
	period := object("type", "object", "description", "Either from and to (ISO 8601), or preset for a period that ends now and moves on with time.",
		"properties", object("from", object("type", "string", "format", "date-time"), "to", object("type", "string", "format", "date-time"),
			"preset", object("type", "string", "enum", php.List{"1h", "6h", "24h", "7d", "30d"})))
	source := object("type", "object", "properties", object("device_uuid", object("type", "string", "format", "uuid"),
		"parameter_uuid", object("description", "A reading of that device, from get_device_health.", "type", "string", "format", "uuid")),
		"required", php.List{"device_uuid", "parameter_uuid"})
	kinds := php.List{}
	for _, kind := range shownPanels {
		kinds = append(kinds, kind)
	}

	groups := titled(groupFiguresTool, groupFiguresTool, groupsExtra, php.List{"by", "figure"}, a.groupFigures)
	groups.Properties.Set("draw", object("description", drawText, "type", "string", "enum", php.List{"bars", "doughnut", "table"}))

	return []tool{
		titled(compareTool, "compare_measurements", compareExtra, php.List{"title", "series"}, a.compare),
		titled(totalUsageTool, totalUsageTool, totalUsageExtra, php.List{"title", "sources", "from", "to"}, a.totalUsage),
		groups,
		{Name: showPanelTool, Description: showPanelText, Required: php.List{"type", "sources", "title", "period"},
			Properties: object("type", object("type", "string", "enum", kinds,
				"description", "timeseries: numbers of one unit over time. consumption: how much up to 30 counters used in each bucket, and in the whole period. state_history: on/off or named states over time. status: the latest values. table: values in rows."),
				"sources", object("type", "array", "minItems", 1, "maxItems", dashboards.MaxCounters, "items", source), "title", object("description", titleText, "type", "string"), "period", period,
				"stacked", object("type", "boolean", "description", "consumption: put the counters on top of each other, for what they used together: the chart gives their total and what each used. Usual for more than four devices. Not for counters that do not add up, such as energy in and out, or a main meter with the meters behind it.")),
			Handle: a.reading(showPanelTool, a.showPanel)},
	}
}

// compare answers finished figures, and shows their chart and table.
func (a *workspaceReply) compare(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"title", "required|string|max:120"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	result, refusal, err := devices.AgentComparison(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	title := strings.TrimSpace(rules.String(arguments.Values["title"]))
	read := comparisonRead(result.Data)
	read.word(result.Data)
	assumed := false
	if result.Data.Values["limit"] != nil {
		if assumed, err = a.assumed(ctx, result.Data.Values["limit"]); err != nil {
			return nil, nil, err
		}
		result.Data.Set("limit_chosen_by", chosenBy[assumed])
	}
	shown := php.List{}
	for _, chart := range read.charts(title) {
		if err := a.showChart(ctx, in, chart, &shown); err != nil {
			return nil, nil, err
		}
	}
	definition, period := read.definition(assumed)
	if err := a.show(ctx, comparisonView, title, definition, period, &shown); err != nil {
		return nil, nil, err
	}
	result.Data.Set("shown_below_your_answer", shown)

	return result, nil, nil
}

// totalUsage answers what many counters used, together and each, and shows it as one
// stacked chart, which has the same figures.
func (a *workspaceReply) totalUsage(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"title", "required|string|max:120"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	result, refusal, err := devices.AgentTotalUsage(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	shown := php.List{}
	if err := a.showChart(ctx, in, comparedChart{kind: "consumption", title: strings.TrimSpace(rules.String(arguments.Values["title"])),
		readings: sourceReadings(values(arguments.Values["sources"])), settings: object("stacked", true), period: totalledOver(result.Data)}, &shown); err != nil {
		return nil, nil, err
	}
	result.Data.Set("shown_below_your_answer", shown)

	return result, nil, nil
}

// totalledOver is the period of a total.
func totalledOver(data *php.Object) *php.Object {
	from, _ := rules.ParseTime(rules.String(data.Values["from"]))
	to, _ := rules.ParseTime(rules.String(data.Values["to"]))

	return span(from, to)
}

// show keeps a view, and adds it to what is shown when the reply has room for it.
func (a *workspaceReply) show(ctx context.Context, kind, title string, definition, period *php.Object, shown *php.List) error {
	kept, err := a.keepView(ctx, kind, title, definition, period)
	if kept {
		*shown = append(*shown, object("kind", kind, "title", title))
	}

	return err
}

func (a *workspaceReply) showChart(ctx context.Context, in *access.Context, chart comparedChart, shown *php.List) error {
	panel, problems, err := dashboards.Build(ctx, in.OrganizationID, chart.kind, chart.title, chart.readings, chart.settings)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		// The figures are still there: a reading only an earlier profile had has no panel.
		slog.InfoContext(ctx, "Figures have no chart.", "run_id", a.run.ID, "problem", problems[0].Message)

		return nil
	}

	return a.show(ctx, panelView, chart.title, panel, chart.period, shown)
}

// showPanel shows one chart.
func (a *workspaceReply) showPanel(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	invalid := rules.Validate(arguments, [][2]string{
		{"type", "required|in:" + strings.Join(shownPanels, ",")}, {"title", "required|string|max:120"},
		{"sources", "required|array|min:1|max:" + strconv.Itoa(dashboards.MaxCounters)}, {"sources.*", "array:device_uuid,parameter_uuid"},
		{"sources.*.device_uuid", "required|uuid"}, {"sources.*.parameter_uuid", "required|uuid"},
		{"period", "required|array:from,to,preset"}, {"period.preset", "nullable|in:1h,6h,24h,7d,30d"},
		{"period.from", "required_without:period.preset|nullable|date"}, {"period.to", "required_without:period.preset|nullable|date"},
		{"stacked", "nullable|boolean"},
	})
	kind := rules.String(arguments.Values["type"])
	if !invalid.Any() && kind != "consumption" {
		if len(values(arguments.Values["sources"])) > maxShown {
			invalid.Add("sources", "Show up to "+strconv.Itoa(maxShown)+" readings in one chart. Only consumption shows more.")
		}
		if rules.Truthy(arguments.Values["stacked"]) {
			invalid.Add("stacked", "Only consumption is stacked.")
		}
	}
	if invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	given, _ := php.ObjectOf(arguments.Values["period"])
	period := object("preset", given.Values["preset"])
	if given.Values["preset"] == nil {
		from, _ := rules.ParseTime(rules.String(given.Values["from"]))
		to, _ := rules.ParseTime(rules.String(given.Values["to"]))
		if now := date.Now(ctx); to.After(now) {
			to = now
		}
		if !to.After(from) {
			invalid.Add("period.to", "The period must start before now and end after it starts.")

			return nil, &devices.AgentRefusal{Invalid: invalid}, nil
		}
		period = span(from, to)
	}
	readings := sourceReadings(values(arguments.Values["sources"]))
	var targets []string
	for _, reading := range readings {
		targets = append(targets, reading.Device)
	}
	title := strings.TrimSpace(rules.String(arguments.Values["title"]))
	settings := php.NewObject()
	if kind == "consumption" {
		stacked := arguments.Values["stacked"]
		if stacked == nil {
			stacked = dashboards.Stacks(readings)
		}
		settings.Set("stacked", stacked)
	}
	panel, problems, err := dashboards.Build(ctx, in.OrganizationID, kind, title, readings, settings)
	if err != nil {
		return nil, nil, err
	}
	if len(problems) > 0 {
		for _, problem := range problems {
			invalid.Add(problem.Field, problem.Message)
		}

		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	kept, err := a.keepView(ctx, panelView, title, panel, period)
	if err != nil {
		return nil, nil, err
	}
	if !kept {
		invalid.Add("type", "This reply already shows "+strconv.Itoa(maxViews)+" charts and tables, the most it may.")

		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}

	return &devices.AgentResult{Data: object("shown_below_your_answer", php.List{object("kind", panelView, "title", title)}), Targets: targets}, nil, nil
}

// assumed is whether a limit is the assistant's own choice (FR-024): nobody wrote it.
func (a *workspaceReply) assumed(ctx context.Context, limit php.Value) (bool, error) {
	written, err := db.Select[string](ctx, `select prompt from public.assistant_runs where conversation_id = ?::uuid and prompt is not null`, a.conversation.ID)
	if err != nil {
		return false, err
	}
	value, _ := rules.Numeric(limit)
	for _, prompt := range written {
		for _, number := range figures.Numbers(prompt) {
			if slices.ContainsFunc(number.Readings, func(each figures.Read) bool { return each.Value == value }) {
				return false, nil
			}
		}
	}

	return true, nil
}

/* ---------------------------------------------------------- what is shown */

// comparedOne is one side of a comparison.
type comparedOne struct {
	device, deviceName, parameter, parameterName string
	from, to                                     time.Time
	zone                                         *time.Location
}

// dates are the days its period covers.
func (o comparedOne) dates() string {
	from, until := o.from.In(o.zone).Format("2 Jan 2006"), o.to.Add(-time.Second).In(o.zone).Format("2 Jan 2006")
	if until == from {
		return from
	}

	return from + " to " + until
}

type comparedAll struct {
	kind, bucket string
	limit        php.Value
	series       []comparedOne
}

// comparisonRead is what the figures were read from.
func comparisonRead(data *php.Object) comparedAll {
	all := comparedAll{kind: rules.String(data.Values["kind"]), limit: data.Values["limit"]}
	if data.Values["bucket"] != nil {
		all.bucket = rules.String(data.Values["bucket"])
	}
	for _, series := range values(data.Values["series"]) {
		one := comparedOne{device: rules.String(lookup(series, "device", "uuid")), deviceName: rules.String(lookup(series, "device", "name")),
			parameter: rules.String(lookup(series, "parameter", "uuid")), parameterName: rules.String(lookup(series, "parameter", "name")), zone: time.UTC}
		one.from, _ = rules.ParseTime(rules.String(lookup(series, "from")))
		one.to, _ = rules.ParseTime(rules.String(lookup(series, "to")))
		if zone, err := time.LoadLocation(rules.String(lookup(series, "timezone"))); err == nil {
			one.zone = zone
		}
		all.series = append(all.series, one)
	}

	return all
}

// names are what a sentence calls each side: a device, one of a device's readings or a period.
func (c comparedAll) names() []string {
	same := func(about func(comparedOne) string) bool {
		return !slices.ContainsFunc(c.series, func(one comparedOne) bool { return about(one) != about(c.series[0]) })
	}
	named := make([]string, len(c.series))
	for i, one := range c.series {
		switch {
		case !c.onePeriod():
			named[i] = one.dates()
		case same(func(one comparedOne) string { return one.device }):
			named[i] = one.parameterName
		case same(func(one comparedOne) string { return one.parameterName }):
			named[i] = one.deviceName
		default:
			named[i] = one.deviceName + ", " + one.parameterName
		}
	}

	return named
}

// word says each difference between two sides in a sentence, both ways round: a percentage
// of the one is not a percentage of the other, and a model mixes them up (research R13).
// The signed figures go, so that the sentence is what it uses.
func (c comparedAll) word(data *php.Object) {
	if len(c.series) != 2 {
		return
	}
	names := c.names()
	if names[0] == names[1] {
		// Two devices may have one name.
		names[0], names[1] = names[0]+" (the first)", names[1]+" (the second)"
	}
	for _, each := range values(data.Values["figures"]) {
		figure, isObject := each.(*php.Object)
		if !isObject {
			continue
		}
		sides := values(figure.Values["values"])
		first, isFirst := rules.Numeric(sides[0])
		second, isSecond := rules.Numeric(sides[1])
		if isFirst && isSecond {
			figure.Set("difference_in_words", differs(names, first, second, apart(figure, second-first)))
			for _, signed := range []string{"difference", "difference_text", "difference_percent"} {
				figure.Delete(signed)
			}
		}
	}
}

// apart is how far two sides are apart, with the unit and without the sign.
func apart(figure *php.Object, difference float64) string {
	if text := rules.String(figure.Values["difference_text"]); text != "" {
		return strings.TrimPrefix(text, "-")
	}
	text := decimals(math.Abs(difference), 2)
	if unit := rules.String(figure.Values["unit"]); unit != "" {
		text += " " + unit
	}

	return text
}

func differs(names []string, first, second float64, by string) string {
	if first == second {
		return names[0] + " and " + names[1] + " are the same."
	}
	low, high, least, most := names[0], names[1], first, second
	if first > second {
		low, high, least, most = high, low, most, least
	}
	text := high + " is " + by + " higher than " + low
	if least <= 0 {
		return text + "."
	}

	return text + ", " + decimals((most-least)/least*100, 1) + " % above it. " + low + " is " + decimals((most-least)/most*100, 1) + " % below " + high + "."
}

// decimals writes a number with at most so many decimals, and more for a small one.
func decimals(value float64, at int) string {
	if value != 0 && math.Abs(value) < 0.1 {
		return strconv.FormatFloat(value, 'g', 2, 64)
	}
	scale := math.Pow10(at)

	return strconv.FormatFloat(math.Round(value*scale)/scale, 'f', -1, 64)
}

// onePeriod is whether readings are compared, rather than one reading's periods.
func (c comparedAll) onePeriod() bool {
	return !slices.ContainsFunc(c.series, func(one comparedOne) bool {
		return !one.from.Equal(c.series[0].from) || !one.to.Equal(c.series[0].to)
	})
}

type comparedChart struct {
	kind, title string
	readings    []dashboards.Reading
	settings    *php.Object
	period      *php.Object
}

// charts are the panels that draw the comparison: one for readings over one period and
// for a period with the one just before it, else one for each period.
func (c comparedAll) charts(title string) []comparedChart {
	kind, settings := "timeseries", php.NewObject()
	switch c.kind {
	case "counter":
		kind = "consumption"
		if c.bucket != "" && c.bucket != "1y" {
			settings.Set("bucket", c.bucket)
		}
	case "state":
		kind = "state_history"
	}
	if c.onePeriod() {
		chart := comparedChart{kind: kind, title: title, settings: settings, period: span(c.series[0].from, c.series[0].to)}
		for _, one := range c.series {
			chart.readings = append(chart.readings, dashboards.Reading{Device: one.device, Parameter: one.parameter})
		}

		return []comparedChart{chart}
	}
	inOrder := slices.Clone(c.series)
	slices.SortStableFunc(inOrder, func(a, b comparedOne) int { return a.from.Compare(b.from) })
	reading := []dashboards.Reading{{Device: inOrder[0].device, Parameter: inOrder[0].parameter}}
	if len(inOrder) == 2 && kind == "timeseries" && inOrder[0].to.Equal(inOrder[1].from) && inOrder[0].to.Sub(inOrder[0].from) == inOrder[1].to.Sub(inOrder[1].from) {
		period := span(inOrder[1].from, inOrder[1].to)
		// The panel draws the period just before as fainter lines.
		period.Set("previous", true)

		return []comparedChart{{kind: kind, title: title, readings: reading, settings: settings, period: period}}
	}
	var charts []comparedChart
	for _, one := range inOrder {
		dates := one.dates()
		charts = append(charts, comparedChart{kind: kind, title: runes(title, 118-len(dates)) + ", " + dates, readings: reading, settings: settings, period: span(one.from, one.to)})
	}

	return charts
}

// definition is what the table reads. Readings over one period take the view's; the
// periods of one reading are each their own, and the view's is all of them.
func (c comparedAll) definition(assumed bool) (definition, period *php.Object) {
	one, from, to := c.onePeriod(), c.series[0].from, c.series[0].to
	listed := php.List{}
	for _, each := range c.series {
		series := object("device_uuid", each.device, "device_name", each.deviceName, "parameter_uuid", each.parameter, "label", each.parameterName)
		if !one {
			series.Set("from", stamped(each.from))
			series.Set("to", stamped(each.to))
		}
		listed = append(listed, series)
		if each.from.Before(from) {
			from = each.from
		}
		if each.to.After(to) {
			to = each.to
		}
	}
	definition = object("series", listed, "limit", c.limit, "limit_assumed", assumed, "bucket", nil)
	if c.bucket != "" {
		definition.Set("bucket", c.bucket)
	}

	return definition, span(from, to)
}

func stamped(at time.Time) string { return at.UTC().Format(time.RFC3339) }

func span(from, to time.Time) *php.Object {
	return object("from", stamped(from), "to", stamped(to))
}

// keepView keeps a view below the reply and tells the portal. The same one is kept once;
// false says that the reply shows as many as it may.
func (a *workspaceReply) keepView(ctx context.Context, kind, title string, definition, period *php.Object) (bool, error) {
	kept, err := db.Select[struct{ Same bool }](ctx, `select kind = ? and definition - 'id' = ?::jsonb - 'id' and period = ?::jsonb as same
		from public.assistant_views where run_id = ?::uuid`, kind, php.EncodeStored(definition, false), php.EncodeStored(period, false), a.run.ID)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(kept, func(view struct{ Same bool }) bool { return view.Same }) {
		return true, nil
	}
	if len(kept) >= maxViews {
		return false, nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return false, err
	}
	if _, err := db.Exec(ctx, `insert into public.assistant_views (id, conversation_id, run_id, position, kind, title, definition, period, created_at)
		values (?::uuid, ?::uuid, ?::uuid, ?, ?, ?, ?::jsonb, ?::jsonb, ?)`, id.String(), a.conversation.ID, a.run.ID, len(kept)+1, kind, title,
		php.EncodeStored(definition, false), php.EncodeStored(period, false), date.Now(ctx).UTC().Truncate(time.Second)); err != nil {
		return false, err
	}

	return true, emit(ctx, a.conversation.ID, &a.run.ID, "view", object("id", id.String()))
}

// viewsOf are the views of a conversation, in order. One that names a device the person
// may not open now keeps its place and title, without what it showed.
func viewsOf(ctx context.Context, in *access.Context, conversation string) (php.List, error) {
	found, err := db.Select[struct {
		ID         string
		RunID      string
		Kind       string
		Title      string
		Definition *string
		Period     *string
		Devices    []string
		Places     []string
		ByPlace    bool
		CreatedAt  *time.Time
	}](ctx, `select v.id::text as id, v.run_id::text as run_id, v.kind, v.title, v.definition::text as definition, v.period::text as period, v.created_at,
		array(select jsonb_path_query(v.definition, '$.**.device_uuid') #>> '{}') as devices,
		array(select jsonb_path_query(v.definition, '$.**.entity_uuid') #>> '{}') as places, v.kind = 'groups' and v.definition->>'by' = 'places' as by_place
		from public.assistant_views v join public.assistant_runs r on r.id = v.run_id
		where v.conversation_id = ?::uuid order by r.created_at, r.id, v.position`, conversation)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	if len(found) == 0 {
		return listed, nil
	}
	var named, at []string
	for _, view := range found {
		named, at = append(named, view.Devices...), append(at, view.Places...)
	}
	open, places := []string{}, []string{}
	if in.Can(authorization.DeviceView) {
		if open, err = db.Select[string](ctx, `select uuid::text from public.devices where organization_id = ? and uuid = any(?::uuid[])`, in.OrganizationID, named); err != nil {
			return nil, err
		}
	}
	hierarchy := in.Can("Entity.view")
	if hierarchy && len(at) > 0 {
		if places, err = db.Select[string](ctx, `select uuid::text from public.entities where organization_id = ? and archived_at is null and uuid = any(?::uuid[])`, in.OrganizationID, at); err != nil {
			return nil, err
		}
	}
	gone := func(named, open []string) bool {
		return slices.ContainsFunc(named, func(one string) bool { return !slices.Contains(open, one) })
	}
	for _, view := range found {
		if gone(view.Devices, open) || gone(view.Places, places) || view.ByPlace && !hierarchy || view.Kind == groupsView && !in.Can(authorization.DeviceView) {
			view.Definition = nil
		}
		listed = append(listed, object("id", view.ID, "run_id", view.RunID, "kind", view.Kind, "title", view.Title,
			"definition", decoded(view.Definition), "period", decoded(view.Period), "created_at", api.TimeOrNull(view.CreatedAt)))
	}

	return listed, nil
}

// usedComparison adds what a comparison read to what the reply says it used.
func usedComparison(one *php.Object, data *php.Object) {
	read := comparisonRead(data)
	_, period := read.definition(false)
	name := php.Value(read.series[0].parameterName)
	if slices.ContainsFunc(read.series, func(each comparedOne) bool { return each.parameterName != read.series[0].parameterName }) {
		name = nil
	}
	one.Set("reading", object("uuid", read.series[0].parameter, "name", name, "unit", data.Values["unit"]))
	one.Set("from", period.Values["from"])
	one.Set("to", period.Values["to"])
	one.Set("kind", data.Values["kind"])
	one.Set("bucket", data.Values["bucket"])
}

// usedTotal adds what a total was made of to what the reply says it used.
func usedTotal(one, data *php.Object) {
	listed := append(slices.Clone(values(data.Values["largest_first"])), values(data.Values["without_readings"])...)
	name := lookup(listed[0], "parameter", "name")
	if slices.ContainsFunc(listed, func(each php.Value) bool { return lookup(each, "parameter", "name") != name }) {
		name = nil
	}
	one.Set("reading", object("uuid", lookup(listed[0], "parameter", "uuid"), "name", name, "unit", data.Values["unit"]))
	period := totalledOver(data)
	one.Set("from", period.Values["from"])
	one.Set("to", period.Values["to"])
	one.Set("kind", "counter")
}

// usedGroups adds the period that the figures of groups are about. Which figure it was is in the
// answer itself.
func usedGroups(one, data *php.Object) {
	for _, name := range []string{"from", "to"} {
		if at := data.Values[name]; at != nil {
			one.Set(name, at)
		}
	}
}

// groupFigures answers finished figures for groups of devices. One with a title is shown below
// the reply.
func (a *workspaceReply) groupFigures(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"title", "nullable|string|max:120"}, {"draw", "nullable|in:bars,doughnut,table"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	result, refusal, err := devices.AgentGroupFigures(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	limit, assumed := arguments.Values["limit"], false
	if limit != nil {
		if assumed, err = a.assumed(ctx, limit); err != nil {
			return nil, nil, err
		}
		result.Data.Set("limit", limit)
		result.Data.Set("limit_chosen_by", chosenBy[assumed])
	}
	title := strings.TrimSpace(rules.String(arguments.Values["title"]))
	if title == "" {
		return result, nil, nil
	}
	definition, period := groupsAsked(ctx, arguments, assumed)
	shown := php.List{}
	if err := a.show(ctx, groupsView, title, definition, period, &shown); err != nil {
		return nil, nil, err
	}
	result.Data.Set("shown_below_your_answer", shown)

	return result, nil, nil
}

// groupsAsked is what a view of groups asks for each time somebody looks. A figure of now has the
// moment it was asked for as its period.
func groupsAsked(ctx context.Context, arguments *php.Object, assumed bool) (definition, period *php.Object) {
	uuids := func(name string) php.List {
		listed := php.List{}
		for _, one := range values(arguments.Values[name]) {
			listed = append(listed, strings.ToLower(rules.String(one)))
		}

		return listed
	}
	within := php.List{}
	for _, one := range values(arguments.Values["within"]) {
		for _, key := range []string{"entity_uuid", "device_uuid"} {
			if uuid := strings.ToLower(rules.String(lookup(one, key))); uuid != "" {
				within = append(within, object(key, uuid))
			}
		}
	}
	time := func(name string) php.Value {
		at, isTime := rules.ParseTime(rules.String(arguments.Values[name]))
		if !isTime {
			return nil
		}

		return stamped(at)
	}
	definition = object("within", within, "by", arguments.Values["by"], "level", arguments.Values["level"], "figure", arguments.Values["figure"],
		"readings", uuids("readings"), "limit", arguments.Values["limit"], "limit_assumed", assumed, "count_together", uuids("count_together"),
		"compared", nil, "timed", arguments.Values["from"] != nil, "draw", cmp.Or(rules.String(arguments.Values["draw"]), "bars"))
	if arguments.Values["compared_from"] != nil {
		definition.Set("compared", object("from", time("compared_from"), "to", time("compared_to")))
	}
	now := stamped(date.Now(ctx))
	period = object("from", now, "to", now)
	if arguments.Values["from"] != nil {
		period = object("from", time("from"), "to", time("to"))
	}

	return definition, period
}

// chosenBy says who a limit comes from, by whether the model assumed it.
var chosenBy = map[bool]string{true: "you: say so", false: "the person"}

// comparing says what a comparison compares while it runs.
func comparing(arguments php.Value) string {
	var found []string
	for _, series := range values(lookup(arguments, "series")) {
		if device := strings.ToLower(rules.String(lookup(series, "device_uuid"))); !slices.Contains(found, device) {
			found = append(found, device)
		}
	}
	if len(found) < 2 {
		return "Comparing periods"
	}

	return "Comparing " + strconv.Itoa(len(found)) + " devices"
}
