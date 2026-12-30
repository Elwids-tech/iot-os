package dashboards

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The panel types, consumption bars and periods a document may name
// (DashboardDefinition's constants).
const (
	panelTypes         = "status,timeseries,controls,state_history,color_history,location,alerts,gauge,table,text,device_health,consumption"
	consumptionBuckets = "auto,15m,1h,1d,1w,1mo"
	consumptionPeriods = "dashboard,today,7d,month,12mo"
	// PHP's `$` also matches before a final line break.
	hexColour = "regex:^#[0-9a-fA-F]{6}\\n?$"
)

// documentRules are DashboardDefinition::validateDocument's rules, as it writes them; a
// saved dashboard's version is required when it is saved over.
func documentRules(updating bool) [][2]string {
	revision := "sometimes|integer|min:1"
	if updating {
		revision = "required|integer|min:1"
	}

	return [][2]string{
		{"name", "required|string|max:120"},
		{"revision", revision},
		{"widgets", "present|array|max:100"},
		{"widgets.*", "array:id,schema_version,type,title,description,config"},
		{"widgets.*.id", "required|string|max:100|distinct:strict"},
		{"widgets.*.schema_version", "required|integer|in:2"},
		{"widgets.*.type", "required|in:" + panelTypes},
		{"widgets.*.title", "required|string|max:120"},
		{"widgets.*.description", "nullable|string|max:1000"},
		{"widgets.*.config", "required|array:sources,columns,workflow_uuid,min,max,text,devices,location_device_uuids,geofence_uuid,show_trails,show_labels,trail_window,bucket,period,stacked,alert_limits,range_labels,align,value_size,unit_style,detail,color_mode,value_layout,trend,layout,rows,preset,compare_limit,order,text_size," + linksKey},
		{"widgets.*.config." + linksKey, "sometimes|array|max:" + strconv.Itoa(MaxLinks)},
		{"widgets.*.config." + linksKey + ".*", "required|uuid"},
		{"widgets.*.config.sources", "present|array|max:100"},
		{"widgets.*.config.workflow_uuid", "sometimes|uuid"},
		{"widgets.*.config.location_device_uuids", "sometimes|array|max:100"},
		{"widgets.*.config.location_device_uuids.*", "required|uuid"},
		{"widgets.*.config.geofence_uuid", "sometimes|uuid"},
		{"widgets.*.config.show_trails", "sometimes|boolean"},
		{"widgets.*.config.show_labels", "sometimes|boolean"},
		{"widgets.*.config.alert_limits", "sometimes|boolean"},
		{"widgets.*.config.range_labels", "sometimes|boolean"},
		{"widgets.*.config.align", "sometimes|in:left,center,right"},
		{"widgets.*.config.value_size", "sometimes|in:auto,sm,md,lg,xl"},
		{"widgets.*.config.unit_style", "sometimes|in:small,full,raised,name,hidden"},
		{"widgets.*.config.detail", "sometimes|in:range,change,average,none"},
		{"widgets.*.config.color_mode", "sometimes|in:value,background,none"},
		{"widgets.*.config.value_layout", "sometimes|in:stacked,side"},
		{"widgets.*.config.trend", "sometimes|boolean"},
		{"widgets.*.config.layout", "sometimes|in:" + statLayouts + ",timeline," + boardLayouts},
		{"widgets.*.config.rows", "sometimes|array|max:" + strconv.Itoa(maxRows)},
		{"widgets.*.config.rows.*", "array:label,bar"},
		{"widgets.*.config.rows.*.label", "sometimes|nullable|string|max:60"},
		{"widgets.*.config.rows.*.bar", "sometimes|boolean"},
		{"widgets.*.config.preset", "sometimes|nullable|in:" + strings.Join(StatPresets(), ",")},
		{"widgets.*.config.order", "sometimes|in:" + boardOrders},
		{"widgets.*.config.text_size", "sometimes|in:" + boardTextSizes},
		{"widgets.*.config.compare_limit", "sometimes|numeric|between:0,100"},
		{"widgets.*.config.trail_window", "sometimes|in:1h,6h,24h,7d"},
		{"widgets.*.config.columns", "sometimes|in:auto,1,2,3,4"},
		{"widgets.*.config.bucket", "sometimes|in:" + consumptionBuckets},
		{"widgets.*.config.period", "sometimes|in:" + consumptionPeriods},
		{"widgets.*.config.stacked", "sometimes|boolean"},
		{"widgets.*.config.min", "required_if:widgets.*.type,gauge|numeric"},
		{"widgets.*.config.max", "required_if:widgets.*.type,gauge|numeric"},
		{"widgets.*.config.text", "required_if:widgets.*.type,text|string|max:4000"},
		{"widgets.*.config.devices", "required_if:widgets.*.type,device_health|array|min:1|max:50"},
		{"widgets.*.config.devices.*", "array:device_uuid,device_name"},
		{"widgets.*.config.devices.*.device_uuid", "required|uuid"},
		{"widgets.*.config.devices.*.device_name", "sometimes|string|max:255"},
		{"widgets.*.config.sources.*", "array:device_uuid,parameter_uuid,device_name,label,unit,data_type,format,display_widget,precision,color,base,thresholds,state_colors,shorten,follow_thresholds,range_colors,row,running_values,state_labels"},
		{"widgets.*.config.sources.*.device_uuid", "required|uuid"},
		{"widgets.*.config.sources.*.parameter_uuid", "required|uuid"},
		{"widgets.*.config.sources.*.device_name", "sometimes|string|max:255"},
		{"widgets.*.config.sources.*.label", "nullable|string|max:120"},
		{"widgets.*.config.sources.*.unit", "nullable|string|max:100"},
		{"widgets.*.config.sources.*.data_type", "required|string"},
		{"widgets.*.config.sources.*.format", "nullable|string|max:100"},
		{"widgets.*.config.sources.*.display_widget", "nullable|string|max:100"},
		{"widgets.*.config.sources.*.precision", "nullable|integer|between:0,10"},
		{"widgets.*.config.sources.*.shorten", "sometimes|boolean"},
		{"widgets.*.config.sources.*.row", "sometimes|integer|between:1," + strconv.Itoa(maxRows)},
		{"widgets.*.config.sources.*.follow_thresholds", "sometimes|boolean"},
		{"widgets.*.config.sources.*.range_colors", "sometimes|array|max:50"},
		{"widgets.*.config.sources.*.range_colors.*", "array:key,color"},
		{"widgets.*.config.sources.*.range_colors.*.key", "required|string|max:191"},
		{"widgets.*.config.sources.*.range_colors.*.color", "required|" + hexColour},
		{"widgets.*.config.sources.*.color", "required|" + hexColour},
		{"widgets.*.config.sources.*.base", "required|array:label,color"},
		{"widgets.*.config.sources.*.base.label", "required|string|max:80"},
		{"widgets.*.config.sources.*.base.color", "required|" + hexColour},
		{"widgets.*.config.sources.*.thresholds", "present|array|max:100"},
		{"widgets.*.config.sources.*.thresholds.*", "array:value,label,color"},
		{"widgets.*.config.sources.*.thresholds.*.value", "required|numeric"},
		{"widgets.*.config.sources.*.thresholds.*.label", "required|string|max:80"},
		{"widgets.*.config.sources.*.thresholds.*.color", "required|" + hexColour},
		{"widgets.*.config.sources.*.state_colors", "sometimes|array|max:50"},
		{"widgets.*.config.sources.*.state_colors.*", "array:value,color"},
		{"widgets.*.config.sources.*.state_colors.*.value", "required|state_value"},
		{"widgets.*.config.sources.*.state_colors.*.color", "required|" + hexColour},
		{"widgets.*.config.sources.*.running_values", "sometimes|array|max:50"},
		{"widgets.*.config.sources.*.running_values.*", "required|state_value"},
		{"widgets.*.config.sources.*.state_labels", "sometimes|array|max:50"},
		{"widgets.*.config.sources.*.state_labels.*", "array:value,label"},
		{"widgets.*.config.sources.*.state_labels.*.value", "required|state_value"},
		{"widgets.*.config.sources.*.state_labels.*.label", "nullable|string|max:40"},
		{"layouts", "present|array:lg,md,sm,xs,xxs"},
		{"layouts.*", "array|max:100"},
		{"layouts.*.*", "array:i,x,y,w,h"},
		{"layouts.*.*.i", "required|string"},
		{"layouts.*.*.x", "required|integer|between:0,12"},
		{"layouts.*.*.y", "required|integer|between:0,200000"},
		{"layouts.*.*.w", "required|integer|between:1,12"},
		{"layouts.*.*.h", "required|integer|between:1,200"},
		{"tags", "sometimes|array|max:10"},
		{"tags.*", "required|string|max:32"},
		{"folder", "sometimes|nullable|string|max:60"},
		{"defaults", "required|array:range,timezone,refresh"},
		{"defaults.timezone", "required|in:browser,utc"},
		{"defaults.refresh", "required|integer|in:0,5,10,30,60"},
		{"defaults.range", "required|array:mode,preset,from,to"},
		{"defaults.range.mode", "required|in:relative,absolute"},
		{"defaults.range.preset", "required_if:defaults.range.mode,relative|in:15m,1h,6h,24h,7d,30d"},
		{"defaults.range.from", "required_if:defaults.range.mode,absolute|date"},
		{"defaults.range.to", "required_if:defaults.range.mode,absolute|date|after:defaults.range.from|before_or_equal:now"},
	}
}

// documentFields are the fields the validator hands back: the ones it has rules for.
var documentFields = []string{"name", "revision", "widgets", "layouts", "tags", "folder", "defaults"}

// panelSettings are the settings each panel type takes; the others take sources, cards
// per row and a workflow.
var panelSettings = map[string][]string{
	"status":        {"sources", "columns", "workflow_uuid", "align", "value_size", "unit_style", "detail", "color_mode", "value_layout", "trend", "layout", "rows", "preset", "compare_limit"},
	"location":      {"sources", "workflow_uuid", "location_device_uuids", "geofence_uuid", "show_trails", "show_labels", "trail_window"},
	"gauge":         {"sources", "min", "max", "range_labels"},
	"table":         {"sources"},
	"text":          {"sources", "text"},
	"device_health": {"sources", "devices"},
	"consumption":   {"sources", "bucket", "period", "stacked"},
	"timeseries":    {"sources", "columns", "workflow_uuid", "alert_limits"},
	"state_history": {"sources", "columns", "workflow_uuid", "layout", "order", "text_size", "period"},
}

// statDefaults are what a Stat panel does without a setting. Like alert limits, the
// default is the absent key, so a saved dashboard never gains it.
var statDefaults = map[string]string{
	"align":        "left",
	"value_size":   "auto",
	"unit_style":   "small",
	"detail":       "range",
	"color_mode":   "value",
	"value_layout": "stacked",
	"layout":       "cells",
}

// layoutsOf are the layouts a kind of panel has.
func layoutsOf(kind string) []string {
	if kind == "state_history" {
		return StateLayouts()
	}

	return StatLayouts()
}

// gridColumns are the columns of each saved layout.
var gridColumns = map[string]int64{"lg": 12, "md": 10, "sm": 6, "xs": 1, "xxs": 1}

// refused is a document check that failed: the field and why, answered alone as
// DashboardDefinition::fail answers it.
type refused struct{ field, message string }

func (r refused) response() *web.Response {
	invalid := &api.Invalid{}
	invalid.Add(r.field, r.message)

	return invalid.Response()
}

// boardDevice is a device a document names, with the profile it runs or last ran.
type boardDevice struct {
	ID                  int64
	UUID                string
	Name                string
	Applied             *string
	LastApplied         *string
	ConfigurationID     *int64
	ConfigurationUUID   *string
	ConfigurationDevice *int64
	Profile             *string
	Mappings            *string
}

// Buckets are the steps a consumption panel's bars may have.
func Buckets() []string { return strings.Split(consumptionBuckets, ",") }

// checkDocument is DashboardDefinition::validateDocument: the document checked against
// the organization's devices, their applied profiles, workflows and geofences, and
// handed back as it is saved, each source's details taken from the profile. A refusal
// is the answer to give instead.
func checkDocument(ctx context.Context, organization int64, document *php.Object, updating bool) (*php.Object, *web.Response, error) {
	if invalid := rules.Validate(document, documentRules(updating)); invalid.Any() {
		return nil, invalid.Response(), nil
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
		return nil, problem.response(), nil
	}

	return data, nil, nil
}

// checked runs the checks that follow the rules, one at a time, changing the document as
// DashboardDefinition does.
func checked(ctx context.Context, organization int64, data *php.Object) (*refused, error) {
	nameValue, _ := data.Get("name")
	data.Set("name", phpTrim(rules.String(nameValue)))
	defaults, _ := php.ObjectOf(get(data, "defaults"))
	if span, _ := php.ObjectOf(get(defaults, "range")); span != nil && get(span, "mode") == "absolute" {
		from, _ := rules.ParseTime(rules.String(get(span, "from")))
		to, _ := rules.ParseTime(rules.String(get(span, "to")))
		if to.Unix()-from.Unix() > 400*86400 {
			return &refused{"defaults.range", "Choose a range of 400 days or less."}, nil
		}
	}
	if get(data, "name") == "" {
		return &refused{"name", "Enter a dashboard name."}, nil
	}
	if tagsValue, found := data.Get("tags"); found {
		listed, _ := php.ObjectOf(tagsValue)
		kept := php.NewObject()
		for _, key := range listed.Keys {
			tag := phpTrim(rules.String(listed.Values[key]))
			if tag == "" {
				return &refused{"tags." + key, "Enter a tag of 1 to 32 characters."}, nil
			}
			if _, seen := kept.Get(strings.ToLower(tag)); !seen {
				kept.Set(strings.ToLower(tag), tag)
			}
		}
		tags := php.List{}
		for _, key := range kept.Keys {
			tags = append(tags, kept.Values[key])
		}
		data.Set("tags", tags)
	}
	if folderValue, found := data.Get("folder"); found {
		if folder := phpTrim(rules.String(folderValue)); folder == "" {
			data.Set("folder", nil)
		} else {
			data.Set("folder", folder)
		}
	}

	widgets, _ := php.ObjectOf(get(data, "widgets"))
	devices, err := devicesOf(ctx, organization, widgets)
	if err != nil {
		return nil, err
	}
	for _, wi := range widgets.Keys {
		widget, _ := php.ObjectOf(widgets.Values[wi])
		problem, err := checkPanel(ctx, organization, "widgets."+wi, widget, devices)
		if err != nil || problem != nil {
			return problem, err
		}
		widgets.Set(wi, widget)
	}
	if err := checkLinks(ctx, organization, widgets); err != nil {
		return nil, err
	}
	data.Set("widgets", php.Array(widgets))

	return checkLayouts(data, widgets), nil
}

// devicesOf reads the organization's devices the panels name, with the configuration each
// runs, or last ran.
func devicesOf(ctx context.Context, organization int64, widgets *php.Object) (map[string]boardDevice, error) {
	var named []string
	for _, wi := range widgets.Keys {
		widget, _ := php.ObjectOf(widgets.Values[wi])
		config, _ := php.ObjectOf(get(widget, "config"))
		for _, list := range []string{"sources", "devices"} {
			rows, _ := php.ObjectOf(get(config, list))
			if rows == nil {
				continue
			}
			for _, key := range rows.Keys {
				row, _ := php.ObjectOf(rows.Values[key])
				if uuid, isText := get(row, "device_uuid").(string); isText {
					named = append(named, uuid)
				}
			}
		}
	}

	return devicesNumbered(ctx, organization, named)
}

// devicesNumbered are the organization's devices among uuids, by UUID.
func devicesNumbered(ctx context.Context, organization int64, uuids []string) (map[string]boardDevice, error) {
	found := map[string]boardDevice{}
	if len(uuids) == 0 {
		return found, nil
	}
	rows, err := db.Select[boardDevice](ctx, `
		select d.id, d.uuid::text as uuid, d.name, d.applied_configuration_uuid::text as applied, d.last_applied_configuration_uuid::text as last_applied,
		       c.id as configuration_id, c.uuid::text as configuration_uuid, c.device_id as configuration_device,
		       c.definition->>'profile_canonical_json' as profile, (c.definition->'mappings')::text as mappings
		  from public.devices d
		  left join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		 where d.organization_id = ? and d.uuid = any(?::uuid[])`, organization, uuids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		found[row.UUID] = row
	}

	return found, nil
}

// parameter is one of the parameters of the profile the device runs, or last ran, or nil.
func (d boardDevice) parameter(uuid string) *php.Object {
	if d.ConfigurationUUID == nil || d.ConfigurationDevice == nil || *d.ConfigurationDevice != d.ID {
		return nil
	}
	profile := "{}"
	if d.Profile != nil {
		profile = *d.Profile
	}

	return firstWhere(parametersIn(profile), "uuid", uuid)
}

// commands is whether a parameter can be controlled, as the device's Control tab has it:
// it reports state, accepts commands and has a command mapping, whatever its kind; a
// derived value never is.
func (d boardDevice) commands(parameter *php.Object) bool {
	var mappings php.Value
	if d.Mappings != nil {
		mappings, _ = php.Decode([]byte(*d.Mappings))
	}
	mapping := firstWhere(mappings, "parameter_uuid", rules.String(get(parameter, "uuid")))

	return d.Applied != nil && *d.Applied == *d.ConfigurationUUID && get(parameter, "kind") != "derived" && rules.Truthy(get(parameter, "accepts_command")) &&
		rules.Truthy(get(parameter, "reports_state")) && rules.Truthy(get(mapping, "command_metric"))
}

// checkPanel checks one panel and fills in what the document takes from the
// organization: device names, and each source's details from its profile.
func checkPanel(ctx context.Context, organization int64, path string, widget *php.Object, devices map[string]boardDevice) (*refused, error) {
	widget.Set("title", phpTrim(rules.String(get(widget, "title"))))
	if description := get(widget, "description"); description == nil {
		widget.Set("description", "")
	}
	if get(widget, "title") == "" {
		return &refused{path + ".title", "Enter a panel title."}, nil
	}
	kind := rules.String(get(widget, "type"))
	config, _ := php.ObjectOf(get(widget, "config"))
	defer func() { widget.Set("config", config) }()
	settings, listed := panelSettings[kind]
	if !listed {
		settings = []string{"sources", "columns", "workflow_uuid"}
	}
	for _, key := range config.Keys {
		if key != linksKey && !contains(settings, key) {
			return &refused{path + ".config", "This panel type does not accept these settings."}, nil
		}
	}
	if layout := get(config, "layout"); layout != nil && !isOneOf(layout, layoutsOf(kind)...) {
		return &refused{path + ".config.layout", "This panel type does not have this layout."}, nil
	}
	// Alert limits are drawn unless a time series panel turns them off: "on" is the
	// absent key, so a saved dashboard never gains it.
	if limits, found := config.Get("alert_limits"); found {
		if filterBoolean(limits) {
			config.Delete("alert_limits")
		} else {
			config.Set("alert_limits", false)
		}
	}
	// A gauge writes each range's limit beside its mark unless the panel turns that off; like
	// alert limits, "on" is the absent key.
	if labels, found := config.Get("range_labels"); found {
		if filterBoolean(labels) {
			config.Delete("range_labels")
		} else {
			config.Set("range_labels", false)
		}
	}
	for key, usual := range statDefaults {
		if chosen, found := config.Get(key); found && rules.String(chosen) == usual {
			config.Delete(key)
		}
	}
	if trend, found := config.Get("trend"); found {
		if filterBoolean(trend) {
			config.Delete("trend")
		} else {
			config.Set("trend", false)
		}
	}
	// Bars stand side by side unless the panel adds them up; "side by side" is the absent key.
	if stacked, found := config.Get("stacked"); found {
		if filterBoolean(stacked) {
			config.Set("stacked", true)
		} else {
			config.Delete("stacked")
		}
	}
	sources, _ := php.ObjectOf(get(config, "sources"))
	switch kind {
	case "text":
		if len(sources.Keys) > 0 {
			return &refused{path + ".config", "Text panels accept no parameter sources."}, nil
		}
		if phpTrim(rules.String(get(config, "text"))) == "" {
			return &refused{path + ".config.text", "Enter the panel text."}, nil
		}

		return nil, nil
	case "device_health":
		if len(sources.Keys) > 0 {
			return &refused{path + ".config", "Device health panels accept devices and no parameter sources."}, nil
		}
		entries, _ := php.ObjectOf(get(config, "devices"))
		seen := map[int64]bool{}
		for _, di := range entries.Keys {
			entry, _ := php.ObjectOf(entries.Values[di])
			device, known := devices[rules.String(get(entry, "device_uuid"))]
			if !known || seen[device.ID] {
				return &refused{path + ".config.devices." + di, "Choose each device once from this organization."}, nil
			}
			seen[device.ID] = true
			entry.Set("device_name", device.Name)
			entries.Set(di, entry)
		}
		config.Set("devices", php.Array(entries))

		return nil, nil
	case "gauge":
		least, _ := rules.Numeric(get(config, "min"))
		most, _ := rules.Numeric(get(config, "max"))
		config.Set("min", php.Float(least))
		config.Set("max", php.Float(most))
		if math.IsInf(least, 0) || math.IsInf(most, 0) || least >= most {
			return &refused{path + ".config.max", "Enter a maximum greater than the minimum."}, nil
		}
		if len(sources.Keys) > 4 {
			return &refused{path + ".config.sources", "A gauge shows up to 4 parameters."}, nil
		}
	case "location":
		if _, columns := config.Get("columns"); len(sources.Keys) > 0 || columns {
			return &refused{path + ".config", "GPS map panels accept devices and no parameter sources."}, nil
		}
		var located []string
		if listed, _ := php.ObjectOf(get(config, "location_device_uuids")); listed != nil {
			for _, key := range listed.Keys {
				located = append(located, rules.String(listed.Values[key]))
			}
		}
		if distinct(located) != len(located) {
			return &refused{path + ".config.location_device_uuids", "Choose each GPS device once per panel."}, nil
		}
		legacy, _ := get(config, "workflow_uuid").(string)
		if len(located) == 0 && !rules.Truthy(legacy) {
			return &refused{path + ".config.location_device_uuids", "Choose at least one GPS device."}, nil
		}
		if len(located) > 0 {
			count, err := db.SelectOne[struct{ Count int }](ctx, `select count(*) as count from public.devices where organization_id = ? and uuid = any(?::uuid[])`, organization, located)
			if err != nil {
				return nil, err
			}
			if count.Count != len(located) {
				return &refused{path + ".config.location_device_uuids", "Every GPS device must belong to this organization."}, nil
			}
		}
		if fence, _ := get(config, "geofence_uuid").(string); rules.Truthy(fence) {
			if found, err := exists(ctx, `select exists(select 1 from public.geofences where organization_id = ? and uuid = ?::uuid) as found`, organization, fence); err != nil || !found {
				return refusedUnless(err, path+".config.geofence_uuid", "Choose a geofence in this organization.")
			}
		}
		if rules.Truthy(legacy) {
			if found, err := workflowExists(ctx, organization, legacy); err != nil || !found {
				return refusedUnless(err, path+".config.workflow_uuid", "Choose a workflow in this organization.")
			}
		}

		return nil, nil
	case "alerts":
		if _, columns := config.Get("columns"); len(sources.Keys) > 0 || columns {
			return &refused{path + ".config", "Workflow panels accept one workflow and no parameter sources."}, nil
		}
		workflow, _ := get(config, "workflow_uuid").(string)
		found := false
		if rules.Truthy(workflow) {
			var err error
			if found, err = workflowExists(ctx, organization, workflow); err != nil {
				return nil, err
			}
		}
		if !found {
			return &refused{path + ".config.workflow_uuid", "Choose a workflow in this organization."}, nil
		}

		return nil, nil
	}
	if get(config, "workflow_uuid") != nil || len(sources.Keys) < 1 {
		return &refused{path + ".config", "Parameter panels require sources and cannot select a workflow."}, nil
	}
	if columns, found := config.Get("columns"); found {
		if kind != "controls" {
			return &refused{path + ".config.columns", "Cards per row is only available for controls panels."}, nil
		}
		if columns != "auto" {
			config.Set("columns", php.Int(rules.Whole(columns)))
		}
	}

	seen := map[string]bool{}
	var units []string
	for _, si := range sources.Keys {
		source, _ := php.ObjectOf(sources.Values[si])
		problem := checkSource(path+".config.sources."+si, kind, source, devices, seen)
		if problem != nil {
			return problem, nil
		}
		units = append(units, rules.String(get(source, "unit")))
		sources.Set(si, source)
	}
	if kind == "status" {
		if problem := checkArrangement(path, config, sources); problem != nil {
			return problem, nil
		}
	}
	if kind == "state_history" {
		if problem := checkBoard(path, config, sources, devices); problem != nil {
			return problem, nil
		}
	}
	config.Set("sources", php.Array(sources))
	if kind == "consumption" {
		if len(sources.Keys) > MaxCounters {
			return &refused{path + ".config.sources", "A consumption panel shows up to " + strconv.Itoa(MaxCounters) + " counters."}, nil
		}
		period, bucket := "dashboard", "auto"
		if value, found := config.Get("period"); found && value != nil {
			period = rules.String(value)
		}
		if value, found := config.Get("bucket"); found && value != nil {
			bucket = rules.String(value)
		}
		if period != "dashboard" && bucket != "auto" {
			return &refused{path + ".config.bucket", "Calendar periods choose their own bars. Use Auto."}, nil
		}
	}
	if (kind == "timeseries" || kind == "consumption") && distinct(units) > 1 {
		return &refused{path + ".config.sources", "Use parameters with the same unit, or create a separate chart."}, nil
	}

	return nil, nil
}

// checkSource checks one parameter source of a panel and fills in its details from the
// applied profile.
func checkSource(path, kind string, source *php.Object, devices map[string]boardDevice, seen map[string]bool) *refused {
	deviceUUID, parameterUUID := rules.String(get(source, "device_uuid")), rules.String(get(source, "parameter_uuid"))
	if seen[deviceUUID+":"+parameterUUID] {
		return &refused{path, "This parameter is already in the panel."}
	}
	seen[deviceUUID+":"+parameterUUID] = true
	device := devices[deviceUUID]
	parameter := device.parameter(parameterUUID)
	if parameter == nil {
		return &refused{path, "Choose a parameter from an applied device profile in this organization."}
	}
	source.Set("unit", get(parameter, "unit"))
	dataType := get(parameter, "data_type")
	if kind == "controls" {
		if !device.commands(parameter) || !isOneOf(dataType, "boolean", "integer", "number", "enum", "string") {
			return &refused{path, "Choose a writable state parameter with an applied command mapping."}
		}
		source.Set("thresholds", php.List{})
	}
	source.Set("data_type", dataType)
	source.Set("format", get(parameter, "format"))
	display, _ := php.ObjectOf(get(parameter, "display"))
	source.Set("display_widget", get(display, "widget"))
	source.Set("device_name", device.Name)
	if label := phpTrim(rules.String(get(source, "label"))); rules.Truthy(label) {
		source.Set("label", label)
	} else {
		source.Set("label", get(parameter, "label"))
	}
	numeric := isOneOf(dataType, "number", "integer")
	if kind == "gauge" && !numeric {
		return &refused{path, "Gauges require a numeric parameter."}
	}
	if kind == "consumption" {
		if !numeric || get(parameter, "kind") != "counter" {
			return &refused{path, "Consumption requires a counter parameter."}
		}
		source.Set("thresholds", php.List{})
	}
	if kind == "state_history" && !isOneOf(dataType, "boolean", "enum") {
		return &refused{path, "State history requires a boolean or enum parameter."}
	}
	if kind == "color_history" && !(dataType == "string" && (get(source, "format") == "hex_color" || get(source, "display_widget") == "color")) {
		return &refused{path, "Colour history requires a string parameter configured as a colour control."}
	}
	if kind == "state_history" || kind == "color_history" {
		source.Set("thresholds", php.List{})
	}
	if kind != "state_history" {
		// Kept by the editor when a panel changes type; only State history uses them.
		source.Delete("state_colors")
	} else if problem := checkStateValues(path+".state_colors", "value", listOf(get(source, "state_colors")), dataType == "boolean", "Colour On (true) or Off (false).", "Colour each state once."); problem != nil {
		return problem
	}
	// What the states are called is for State history and Stat panels; which values count as
	// running, for a board (checkBoard).
	if kind != "state_history" {
		source.Delete("running_values")
	}
	if kind != "state_history" && kind != "status" {
		source.Delete("state_labels")
	} else if problem := checkLabels(path, source); problem != nil {
		return problem
	}
	// Kept by the editor when a panel changes type; only a Stat has rows.
	if kind != "status" {
		source.Delete("row")
	}
	// Only a Stat shortens large numbers, and "in full" is the absent key.
	if shorten, found := source.Get("shorten"); found {
		if kind == "status" && numeric && filterBoolean(shorten) {
			source.Set("shorten", true)
		} else {
			source.Delete("shorten")
		}
	}
	// Following the reading's thresholds is for panels that draw them; the ranges are
	// then never stored, only the colours this panel gives their levels (spec 048).
	if follow, found := source.Get("follow_thresholds"); found && filterBoolean(follow) && isOneOf(kind, "status", "timeseries", "gauge", "table", "state_history") {
		source.Set("follow_thresholds", true)
		source.Set("thresholds", php.List{})
	} else {
		source.Delete("follow_thresholds")
		source.Delete("range_colors")
	}
	thresholds, _ := php.ObjectOf(get(source, "thresholds"))
	if !numeric && (len(thresholds.Keys) > 0 || kind == "timeseries") {
		return &refused{path, "Charts and numeric thresholds require a numeric parameter."}
	}
	type boundary struct {
		value float64
		rule  *php.Object
	}
	var ordered []boundary
	for _, ri := range thresholds.Keys {
		rule, _ := php.ObjectOf(thresholds.Values[ri])
		value, _ := rules.Numeric(get(rule, "value"))
		for _, earlier := range ordered {
			if earlier.value == value {
				return &refused{path + ".thresholds." + ri + ".value", "Enter a finite, unique threshold boundary."}
			}
		}
		if math.IsInf(value, 0) || math.IsNaN(value) {
			return &refused{path + ".thresholds." + ri + ".value", "Enter a finite, unique threshold boundary."}
		}
		rule.Set("value", php.Float(value))
		ordered = append(ordered, boundary{value, rule})
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].value < ordered[j].value })
	sorted := php.List{}
	for _, one := range ordered {
		sorted = append(sorted, one.rule)
	}
	source.Set("thresholds", sorted)

	return nil
}

// checkLayouts checks that each saved layout places every panel once, inside its grid.
func checkLayouts(data, widgets *php.Object) *refused {
	var ids []string
	for _, wi := range widgets.Keys {
		widget, _ := php.ObjectOf(widgets.Values[wi])
		if id, found := widget.Get("id"); found {
			ids = append(ids, rules.String(id))
		}
	}
	sort.Strings(ids)
	layouts, _ := php.ObjectOf(get(data, "layouts"))
	for _, breakpoint := range layouts.Keys {
		layout, _ := php.ObjectOf(layouts.Values[breakpoint])
		var placed []string
		for _, key := range layout.Keys {
			item, _ := php.ObjectOf(layout.Values[key])
			if id, found := item.Get("i"); found {
				placed = append(placed, rules.String(id))
			}
		}
		sort.Strings(placed)
		if strings.Join(placed, "\x00") != strings.Join(ids, "\x00") || len(placed) != len(ids) {
			return &refused{"layouts." + breakpoint, "Each panel must appear exactly once in each saved layout."}
		}
		for _, key := range layout.Keys {
			item, _ := php.ObjectOf(layout.Values[key])
			if gridColumns[breakpoint] < rules.Whole(get(item, "x"))+rules.Whole(get(item, "w")) {
				return &refused{"layouts." + breakpoint, "Panels must fit inside the grid."}
			}
		}
	}

	return nil
}

func workflowExists(ctx context.Context, organization int64, workflow string) (bool, error) {
	return exists(ctx, `select exists(select 1 from public.automation_workflows where organization_id = ? and uuid = ?::uuid) as found`, organization, workflow)
}

func exists(ctx context.Context, query string, args ...any) (bool, error) {
	found, err := db.SelectOne[struct{ Found bool }](ctx, query, args...)

	return found.Found, err
}

// refusedUnless is the refusal, or the error that came first.
func refusedUnless(err error, field, message string) (*refused, error) {
	if err != nil {
		return nil, err
	}

	return &refused{field, message}, nil
}

// get is a key's value of an array, or null.
func get(object *php.Object, key string) php.Value {
	if object == nil {
		return nil
	}
	value, _ := object.Get(key)

	return value
}

// parametersIn are the parameters a profile's canonical JSON lists.
func parametersIn(profile string) php.Value {
	decoded, _ := php.Decode([]byte(profile))
	object, _ := php.ObjectOf(decoded)

	return get(object, "parameters")
}

// firstWhere is `collect($list)->firstWhere($key, $value)` for text.
func firstWhere(list php.Value, key, value string) *php.Object {
	rows, _ := php.ObjectOf(list)
	if rows == nil {
		return nil
	}
	for _, at := range rows.Keys {
		if row, isArray := php.ObjectOf(rows.Values[at]); isArray {
			if found, isText := get(row, key).(string); isText && found == value {
				return row
			}
		}
	}

	return nil
}

// isOneOf is `in_array($value, [...], true)` for text.
func isOneOf(value php.Value, among ...string) bool {
	text, isText := value.(string)

	return isText && contains(among, text)
}

func contains(values []string, value string) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}

	return false
}

// distinct is `count(array_unique($values))`.
func distinct(values []string) int {
	seen := map[string]bool{}
	for _, value := range values {
		seen[value] = true
	}

	return len(seen)
}

// filterBoolean is `filter_var($value, FILTER_VALIDATE_BOOLEAN)`.
func filterBoolean(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return value
	case php.Int:
		return value == 1
	case php.Float:
		return value == 1
	case string:
		switch strings.ToLower(phpTrim(value)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// phpTrim is PHP's trim(): spaces, tabs, line breaks, NUL and vertical tabs.
func phpTrim(text string) string {
	return strings.Trim(text, " \t\n\r\x00\x0B")
}
