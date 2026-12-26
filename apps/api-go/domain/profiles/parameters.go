package profiles

import (
	"context"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// parameterClass is the PHP model a missing parameter's 404 names.
const parameterClass = `App\Domain\DeviceProfiles\Models\ProfileParameter`

func init() {
	access.Bind(access.Binding{Parameter: "parameter", After: "parameters", Under: "device-profiles", Table: "profile_parameters", Class: parameterClass})
}

// parameterFields are UpsertProfileParameterRequest's fields a parameter takes, in the
// order of its rules.
var parameterFields = []string{"key", "label", "description", "kind", "data_type", "format", "unit", "parameter_group_uuid", "reports_state",
	"accepts_command", "validation_logic", "display_config", "reporting_config", "counter_config", "ingress_conversion", "sort_order"}

// jsonFields are the parameter's columns the model casts as arrays.
var jsonFields = map[string]bool{"validation_logic": true, "display_config": true, "reporting_config": true, "counter_config": true, "ingress_conversion": true}

// validParameter is UpsertProfileParameterRequest: its rules, every field required when
// a parameter is made, then ProfileConfigurationValidator over everything sent.
func validParameter(r *web.Request, making bool) (*php.Object, *web.Response) {
	fields := allInput(r)
	required := "sometimes"
	if making {
		required = "required"
	}
	invalid := rules.Validate(fields, [][2]string{
		{"key", required + `|string|max:255|regex:/^[a-zA-Z][a-zA-Z0-9._-]*$/`},
		{"label", required + "|string|max:255"},
		{"description", "nullable|string"},
		{"kind", required + "|in:state,measurement,counter,event,derived"},
		{"data_type", required + "|in:boolean,integer,number,enum,string,timestamp,bytes"},
		{"format", "nullable|string|max:255"},
		{"unit", "nullable|string|max:255"},
		{"parameter_group_uuid", "nullable|uuid"},
		{"reports_state", "sometimes|boolean"},
		{"accepts_command", "sometimes|boolean"},
		{"validation_logic", "nullable|array"},
		{"display_config", "nullable|array"},
		{"reporting_config", "nullable|array"},
		{"counter_config", "nullable|array"},
		{"ingress_conversion", "nullable|array:source_unit,multiplier,offset"},
		{"sort_order", "nullable|integer"},
		revisionRule,
	})
	configuration := configurationErrors(fields)
	for _, field := range configuration.Fields() {
		for _, message := range configuration.Messages(field) {
			invalid.Add(field, message)
		}
	}
	if invalid.Any() {
		return nil, invalid.Response()
	}

	return fields, nil
}

// configurationErrors is ProfileConfigurationValidator::errors: the settings it knows,
// then what they say together. Keys it does not know are left alone.
func configurationErrors(fields *php.Object) *api.Invalid {
	invalid := rules.Validate(fields, [][2]string{
		{"display_config.precision", "sometimes|integer|between:0,15"},
		{"display_config.step", "sometimes|numeric|gt:0"},
		{"display_config.min", "sometimes|numeric"},
		{"display_config.max", "sometimes|numeric"},
		{"display_config.widget", "sometimes|string|max:255"},
		{"display_config.options", "sometimes|array"},
		{"display_config.states", "sometimes|array|max:64"},
		{"display_config.states.*", "array:value,label,tone"},
		{"display_config.states.*.value", "present"},
		{"display_config.states.*.label", "required|string|max:64"},
		{"display_config.states.*.tone", "sometimes|nullable|in:good,info,warning,critical,muted"},
		{"display_config.aggregation", "sometimes|in:avg,min,max,last,sum,increase"},
		{"display_config.visualization", "sometimes|in:stat,gauge,meter,timeseries,consumption,state,state_timeline,table,map,color,control"},
		{"display_config.role", "sometimes|nullable|in:total"},
		{"display_config.group", "sometimes|nullable|string|max:40"},
		{"reporting_config.stale_after_seconds", "sometimes|integer|min:1"},
		{"counter_config.monotonic", "sometimes|boolean"},
		{"counter_config.reset_behavior", "sometimes|string|in:new_segment,diagnose"},
		{"counter_config.rollover_at", "sometimes|nullable|numeric|gt:0"},
	})
	dataType := fields.Values["data_type"]
	display := fields.Values["display_config"]
	least, most := at(display, "min"), at(display, "max")
	if low, isNumber := rules.Numeric(least); isNumber {
		if high, isNumber := rules.Numeric(most); isNumber && high <= low {
			invalid.Add("display_config.max", "The display range must end above where it starts.")
		}
	}
	kind := fields.Values["kind"]
	if at(display, "aggregation") == "increase" && kind != nil && kind != "counter" {
		invalid.Add("display_config.aggregation", "Consumption applies to counter parameters.")
	}
	if group, _ := at(display, "group").(string); group != "" && at(display, "role") == "total" {
		invalid.Add("display_config.group", "A reading is one of a group or the total of the whole device, not both.")
	}
	states := at(display, "states")
	if stateList, isArray := php.ObjectOf(states); isArray && dataType != nil {
		var allowed []php.Value
		known := true
		switch dataType {
		case "boolean":
			allowed = []php.Value{true, false}
		case "enum":
			allowed = listOf(at(at(at(fields.Values["validation_logic"], "rule"), "in"), "1"))
		case "integer":
			allowed = integerStates(display, stateList)
		default:
			known = false
		}
		if !known {
			invalid.Add("display_config.states", "State labels apply to boolean, enum and whole-number parameters.")
		} else {
			seen := map[string]bool{}
			for _, index := range stateList.Keys {
				value := stateValue(stateList.Values[index])
				if !containsStrictly(allowed, value) {
					invalid.Add("display_config.states."+index+".value", "Label only values this parameter allows.")
				}
				seen[string(php.Encode(value))] = true
			}
			if len(seen) != len(stateList.Keys) {
				invalid.Add("display_config.states", "Each value can have one label.")
			}
		}
	}
	if dataType != "enum" {
		return invalid
	}
	if !enumOptions(at(at(fields.Values["validation_logic"], "rule"), "in")) {
		invalid.Add("validation_logic", "Enum parameters need one or more unique string values under Allowed values.")
	}

	return invalid
}

// stateValue is a state's value, or null for a state that is no array.
func stateValue(state php.Value) php.Value {
	if _, isArray := php.ObjectOf(state); !isArray {
		return nil
	}

	return at(state, "value")
}

// integerStates is ProfileConfigurationValidator::integerStates: the choices a
// whole-number parameter lists, or else every whole number among the labelled values.
func integerStates(display php.Value, states *php.Object) []php.Value {
	whole := func(values []php.Value) []php.Value {
		kept := []php.Value{}
		for _, v := range values {
			if _, isInt := v.(php.Int); isInt {
				kept = append(kept, v)
			}
		}

		return kept
	}
	if options := listOf(at(display, "options")); len(options) > 0 {
		return whole(options)
	}
	values := []php.Value{}
	for _, key := range states.Keys {
		values = append(values, stateValue(states.Values[key]))
	}

	return whole(values)
}

// containsStrictly is `in_array($value, $allowed, true)`.
func containsStrictly(allowed []php.Value, value php.Value) bool {
	for _, candidate := range allowed {
		if identical(candidate, value) {
			return true
		}
	}

	return false
}

// identical is PHP's `===`: the same type and value; arrays with the same pairs in the
// same order.
func identical(a, b php.Value) bool {
	_, aArray := php.ObjectOf(a)
	_, bArray := php.ObjectOf(b)
	if aArray || bArray {
		return aArray && bArray && string(php.Encode(a)) == string(php.Encode(b))
	}
	switch a := a.(type) {
	case nil:
		return b == nil
	case bool:
		other, same := b.(bool)
		return same && a == other
	case php.Int:
		other, same := b.(php.Int)
		return same && a == other
	case php.Float:
		other, same := b.(php.Float)
		return same && a == other
	case string:
		other, same := b.(string)
		return same && a == other
	}

	return false
}

// enumOptions is whether an enum's membership rule lists one or more unique strings:
// `{"in": [{"var": "value"}, [...]]}`.
func enumOptions(membership php.Value) bool {
	parts, isArray := php.ObjectOf(membership)
	if !isArray || len(parts.Keys) != 2 {
		return false
	}
	variable := php.NewObject()
	variable.Set("var", "value")
	options, isList := at(membership, "1").(php.List)
	if !identical(at(membership, "0"), variable) || !isList || len(options) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, option := range options {
		text, isText := option.(string)
		if !isText || seen[text] {
			return false
		}
		seen[text] = true
	}

	return true
}

// parameterRow is a profile_parameters row.
type parameterRow struct {
	ID                int64
	UUID              string
	ProfileID         int64
	GroupID           *int64
	Key               string
	Label             string
	Description       *string
	Kind              string
	DataType          string
	Format            *string
	Unit              *string
	ReportsState      bool
	AcceptsCommand    bool
	ValidationLogic   *string
	DisplayConfig     *string
	ReportingConfig   *string
	CounterConfig     *string
	IngressConversion *string
	SortOrder         int64
}

const parameterColumns = `id, uuid::text as uuid, device_profile_id as profile_id, parameter_group_id as group_id, key, label, description, kind, data_type,
	format, unit, reports_state, accepts_command, validation_logic::text as validation_logic, display_config::text as display_config,
	reporting_config::text as reporting_config, counter_config::text as counter_config, ingress_conversion::text as ingress_conversion, sort_order`

// attributes are the row as the model's toArray gives it, by column.
func (p *parameterRow) attributes() *php.Object {
	row := php.NewObject()
	row.Set("key", p.Key)
	row.Set("label", p.Label)
	row.Set("description", textOrNull(p.Description))
	row.Set("kind", p.Kind)
	row.Set("data_type", p.DataType)
	row.Set("format", textOrNull(p.Format))
	row.Set("unit", textOrNull(p.Unit))
	row.Set("reports_state", p.ReportsState)
	row.Set("accepts_command", p.AcceptsCommand)
	row.Set("validation_logic", decoded(p.ValidationLogic))
	row.Set("display_config", decoded(p.DisplayConfig))
	row.Set("reporting_config", decoded(p.ReportingConfig))
	row.Set("counter_config", decoded(p.CounterConfig))
	row.Set("ingress_conversion", decoded(p.IngressConversion))
	row.Set("sort_order", php.Int(p.SortOrder))

	return row
}

// boundParameter is the parameter the path names; it must be the path's profile's.
func boundParameter(ctx context.Context) (*parameterRow, *web.Response) {
	in := access.In(ctx)
	found, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters where id = ?`, in.BoundAt("parameter").ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 || found[0].ProfileID != in.BoundAt("profile").ID {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return &found[0], nil
}

// published are a profile's published parameters as PublishedParameters reads its
// artifacts: by UUID, the newest revision winning, and every key one has used.
type published struct {
	byUUID map[string]*php.Object
	keys   map[string]string
}

func publishedOf(ctx context.Context, profile int64) (*published, error) {
	definitions, err := db.Select[string](ctx, `select definition::text from public.device_profile_artifacts where device_profile_id = ? order by revision`, profile)
	if err != nil {
		return nil, err
	}
	seen := &published{byUUID: map[string]*php.Object{}, keys: map[string]string{}}
	for _, text := range definitions {
		definition, _ := php.Decode([]byte(text))
		for _, parameter := range listOf(at(definition, "parameters")) {
			uuid, _ := at(parameter, "uuid").(string)
			key, _ := at(parameter, "key").(string)
			identity := php.NewObject()
			identity.Set("key", at(parameter, "key"))
			identity.Set("kind", at(parameter, "kind"))
			identity.Set("data_type", at(parameter, "data_type"))
			identity.Set("unit", at(parameter, "unit"))
			seen.byUUID[uuid] = identity
			seen.keys[key] = uuid
		}
	}

	return seen, nil
}

// canonicalUnit is UnitCatalogue::canonical: the catalogue's symbol for a spelling it
// knows, the trimmed text for one it does not, null for none.
func canonicalUnit(unit php.Value) php.Value {
	text := ""
	switch unit := unit.(type) {
	case string:
		text = unit
	case php.Int, php.Float:
		text = rules.String(unit)
	}
	trimmed := strings.Trim(text, " \t\n\r\x00\x0B")
	if trimmed == "" {
		return nil
	}
	if entry := units().resolve(&trimmed); entry != nil {
		return entry.symbol
	}

	return trimmed
}

// guard is PublishedParameters::guard: the unit made canonical, and a published
// parameter keeping its key, kind, data type and unit; no parameter taking a key a
// published one had. `current` is nil for a parameter being made.
func guard(ctx context.Context, profile int64, current *parameterRow, given *php.Object) error {
	if unit, sent := given.Get("unit"); sent {
		given.Set("unit", canonicalUnit(unit))
	}
	seen, err := publishedOf(ctx, profile)
	if err != nil {
		return err
	}
	var identity *php.Object
	if current != nil {
		identity = seen.byUUID[current.UUID]
	}
	invalid := &api.Invalid{}
	if identity != nil {
		was := current.attributes()
		value := func(field string) php.Value {
			if v, sent := given.Get(field); sent {
				return v
			}

			return was.Values[field]
		}
		if !identical(value("key"), identity.Values["key"]) {
			invalid.Add("key", "Published parameters keep their key because devices, dashboards and history use it. Add a new parameter instead.")
		}
		if !identical(value("kind"), identity.Values["kind"]) {
			invalid.Add("kind", "Published parameters keep their kind. Add a new parameter instead.")
		}
		if !identical(value("data_type"), identity.Values["data_type"]) {
			invalid.Add("data_type", "Published parameters keep their data type. Add a new parameter instead.")
		}
		if !identical(canonicalUnit(value("unit")), canonicalUnit(identity.Values["unit"])) {
			invalid.Add("unit", "Published parameters keep their unit. Use an incoming conversion to change what the device sends, or add a new parameter.")
		}
	} else if key, sent := given.Get("key"); sent {
		owner, has := seen.keys[rules.String(key)]
		if has && (current == nil || owner != current.UUID) {
			invalid.Add("key", "This key belonged to a published parameter. Choose a different key so existing dashboards and history are not reassigned.")
		}
	}
	if invalid.Any() {
		return input.Refuse(invalid.Response())
	}

	return nil
}

// ingress is ProfileParameter's saving hook, IngressConversion::validate over the
// parameter as it is about to be saved: its conversion, normalised, or a refusal.
func ingress(parameter *php.Object) (php.Value, error) {
	normal, problem := ingressCheck(parameter)
	if problem != "" {
		return nil, input.Refuse(api.Refused("ingress_conversion", problem))
	}

	return normal, nil
}

// ingressCheck is IngressConversion::validate: the conversion normalised, or why it
// is refused.
func ingressCheck(parameter *php.Object) (php.Value, string) {
	conversion := parameter.Values["ingress_conversion"]
	if conversion == nil {
		return nil, ""
	}
	fail := func(message string) (php.Value, string) {
		return nil, message
	}
	kind, dataType := parameter.Values["kind"], parameter.Values["data_type"]
	reports, hasReports := parameter.Get("reports_state")
	commands := parameter.Values["accepts_command"]
	if (kind != "measurement" && kind != "counter") || (dataType != "number" && dataType != "integer") ||
		(hasReports && reports != nil && !truthy(reports)) || truthy(commands) {
		return fail("Incoming conversion requires a read-only numeric measurement or counter.")
	}
	settings, isArray := php.ObjectOf(conversion)
	if !isArray {
		return fail("Use source_unit, multiplier, and offset for an incoming conversion.")
	}
	for _, key := range settings.Keys {
		if key != "source_unit" && key != "multiplier" && key != "offset" {
			return fail("Use source_unit, multiplier, and offset for an incoming conversion.")
		}
	}
	for _, key := range []string{"multiplier", "offset"} {
		switch number := settings.Values[key].(type) {
		case php.Int:
		case php.Float:
			if math.IsInf(float64(number), 0) || math.IsNaN(float64(number)) {
				return fail("Multiplier and offset must be finite numbers.")
			}
		default:
			return fail("Multiplier and offset must be finite numbers.")
		}
	}
	multiplier, _ := rules.Numeric(settings.Values["multiplier"])
	if multiplier == 0 {
		return fail("The multiplier must not be zero.")
	}
	if truthy(at(parameter.Values["counter_config"], "monotonic")) && multiplier < 0 {
		return fail("A monotonic counter requires a positive multiplier.")
	}
	unit := settings.Values["source_unit"]
	if unit != nil {
		text, isText := unit.(string)
		if !isText || utf8.RuneCountInString(text) > 255 {
			return fail("The incoming unit must be text of at most 255 characters.")
		}
	}
	normal := php.NewObject()
	normal.Set("source_unit", unit)
	normal.Set("multiplier", settings.Values["multiplier"])
	normal.Set("offset", settings.Values["offset"])

	return normal, ""
}

// truthy is PHP's boolean reading of a value.
func truthy(v php.Value) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case php.Int:
		return v != 0
	case php.Float:
		return v != 0
	case string:
		return v != "" && v != "0"
	}
	if object, isArray := php.ObjectOf(v); isArray {
		return len(object.Keys) > 0
	}

	return true
}

// roundTrip is a value an `array` cast holds: what json_encode then json_decode give.
func roundTrip(v php.Value) php.Value {
	if v == nil {
		return nil
	}
	back, _ := php.Decode(php.Encode(v))

	return back
}

// column is a validated value as its column takes it.
func column(field string, v php.Value) any {
	switch {
	case v == nil:
		return nil
	case jsonFields[field]:
		return string(php.Encode(v))
	case field == "reports_state" || field == "accepts_command":
		return truthy(v)
	case field == "sort_order":
		return rules.Whole(v)
	}

	return rules.String(v)
}

// groupOf is the id of the profile's group a UUID names, or a refusal.
func groupOf(ctx context.Context, profile int64, uuid php.Value) (*int64, error) {
	if uuid == nil {
		return nil, nil
	}
	found, err := db.Select[int64](ctx, `select id from public.profile_parameter_groups where device_profile_id = ? and uuid::text = ?`, profile, rules.String(uuid))
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, input.Refuse(api.Refused("parameter_group_uuid", "The parameter group must belong to this profile."))
	}

	return &found[0], nil
}

// ParameterStore answers POST .../device-profiles/{profile}/parameters: a new
// parameter of the draft, 201.
func ParameterStore(r *web.Request) *web.Response {
	ctx := r.Context()
	fields, refused := validParameter(r, true)
	if refused != nil {
		return refused
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	given := validated(fields, parameterFields...)
	groupUUID := given.Values["parameter_group_uuid"]
	given.Delete("parameter_group_uuid")
	expected := rules.Whole(fields.Values["draft_revision"])
	var view *php.Object
	_, err := mutate(ctx, &expected, "parameter.created", func(ctx context.Context, locked *profileRow) (string, error) {
		group, err := groupOf(ctx, locked.ID, groupUUID)
		if err != nil {
			return "", err
		}
		if err := guard(ctx, locked.ID, nil, given); err != nil {
			return "", err
		}
		conversion, err := ingress(given)
		if err != nil {
			return "", err
		}
		given.Set("ingress_conversion", conversion)
		columns, marks, args := []string{"device_profile_id", "parameter_group_id"}, []string{"?", "?"}, []any{locked.ID, group}
		for _, key := range given.Keys {
			columns, marks, args = append(columns, key), append(marks, "?"), append(args, column(key, given.Values[key]))
			if jsonFields[key] {
				marks[len(marks)-1] = "?::jsonb"
			}
		}
		at := now(ctx)
		columns, marks, args = append(columns, "uuid", "created_at", "updated_at"), append(marks, "gen_random_uuid()", "?", "?"), append(args, at, at)
		uuid, err := db.SelectOne[string](ctx, `insert into public.profile_parameters (`+strings.Join(columns, ", ")+`) values (`+
			strings.Join(marks, ", ")+`) returning uuid::text`, args...)
		if err != nil {
			return "", err
		}
		// The resource of the model as made: what was not given reads null.
		view = php.NewObject()
		view.Set("uuid", uuid)
		var groupView php.Value
		if group != nil {
			groupView = groupUUID
		}
		view.Set("parameter_group_uuid", groupView)
		for _, field := range []string{"key", "label", "description", "kind", "data_type", "format", "unit"} {
			view.Set(field, given.Values[field])
			if field == "unit" {
				view.Set("unit_quantity", units().quantity(textPointer(given.Values["unit"])))
				view.Set("published", false)
			}
		}
		for _, field := range []string{"reports_state", "accepts_command"} {
			if v, sent := given.Get(field); sent && v != nil {
				view.Set(field, truthy(v))
			} else {
				view.Set(field, nil)
			}
		}
		for _, field := range []string{"validation_logic", "display_config", "reporting_config", "counter_config", "ingress_conversion"} {
			view.Set(field, roundTrip(given.Values[field]))
		}
		view.Set("sort_order", given.Values["sort_order"])

		return rules.String(given.Values["key"]), nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// textPointer is a value as nullable text.
func textPointer(v php.Value) *string {
	text, isText := v.(string)
	if !isText {
		return nil
	}

	return &text
}

// ParameterUpdate answers PATCH .../parameters/{parameter}: the parameter changed, as
// the studio shows it.
func ParameterUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	fields, refused := validParameter(r, false)
	if refused != nil {
		return refused
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	parameter, refused := boundParameter(ctx)
	if refused != nil {
		return refused
	}
	given := validated(fields, parameterFields...)
	groupUUID, groupSent := given.Get("parameter_group_uuid")
	given.Delete("parameter_group_uuid")
	expected := rules.Whole(fields.Values["draft_revision"])
	_, err := mutate(ctx, &expected, "parameter.updated", func(ctx context.Context, locked *profileRow) (string, error) {
		group := parameter.GroupID
		if groupSent {
			chosen, err := groupOf(ctx, locked.ID, groupUUID)
			if err != nil {
				return "", err
			}
			group = chosen
		}
		if err := guard(ctx, locked.ID, parameter, given); err != nil {
			return "", err
		}
		filled := parameter.attributes()
		for _, key := range given.Keys {
			filled.Set(key, roundTrip(given.Values[key]))
			if !jsonFields[key] {
				filled.Set(key, given.Values[key])
			}
		}
		conversion, err := ingress(filled)
		if err != nil {
			return "", err
		}
		given.Set("ingress_conversion", conversion)
		if dirty(parameter, given, group) {
			sets, args := []string{"parameter_group_id = ?"}, []any{group}
			for _, key := range given.Keys {
				mark := "?"
				if jsonFields[key] {
					mark = "?::jsonb"
				}
				sets, args = append(sets, key+" = "+mark), append(args, column(key, given.Values[key]))
			}
			sets, args = append(sets, "updated_at = ?"), append(args, now(ctx), parameter.ID)
			if _, err := db.Exec(ctx, `update public.profile_parameters set `+strings.Join(sets, ", ")+` where id = ?`, args...); err != nil {
				return "", err
			}
		}
		if key, sent := given.Get("key"); sent {
			return rules.String(key), nil
		}

		return parameter.Key, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	view, err := parameterView(ctx, parameter.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(view))
}

// dirty is whether Eloquent would write the parameter: a value given that differs from
// the row's, arrays compared as PHP's `===` compares them, so in the order the database
// keeps their keys (jsonb's own order; the conversion's json column keeps the order it
// was written in).
func dirty(parameter *parameterRow, given *php.Object, group *int64) bool {
	if (group == nil) != (parameter.GroupID == nil) || (group != nil && *group != *parameter.GroupID) {
		return true
	}
	was := parameter.attributes()
	for _, key := range given.Keys {
		v := given.Values[key]
		switch {
		case key == "ingress_conversion":
			// A json column, not jsonb: it keeps the order the saving hook writes.
			if !identical(roundTrip(v), was.Values[key]) {
				return true
			}
		case jsonFields[key]:
			if !identical(roundTrip(v), was.Values[key]) {
				return true
			}
		case key == "reports_state" || key == "accepts_command":
			if truthy(v) != was.Values[key] {
				return true
			}
		case key == "sort_order":
			if v == nil || rules.Whole(v) != parameter.SortOrder {
				return true
			}
		default:
			before := was.Values[key]
			if (v == nil) != (before == nil) || (v != nil && rules.String(v) != rules.String(before)) {
				return true
			}
		}
	}

	return false
}

// parameterView is one parameter as ProfileParameterResource gives it without its
// calculation.
func parameterView(ctx context.Context, id int64) (*php.Object, error) {
	found, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters where id = ?`, id)
	if err != nil {
		return nil, err
	}
	p := &found[0]
	groupUUID := php.Value(nil)
	if p.GroupID != nil {
		uuid, err := db.SelectOne[string](ctx, `select uuid::text from public.profile_parameter_groups where id = ?`, *p.GroupID)
		if err != nil {
			return nil, err
		}
		groupUUID = uuid
	}
	seen, err := publishedOf(ctx, p.ProfileID)
	if err != nil {
		return nil, err
	}
	row := php.NewObject()
	row.Set("uuid", p.UUID)
	row.Set("parameter_group_uuid", groupUUID)
	row.Set("key", p.Key)
	row.Set("label", p.Label)
	row.Set("description", textOrNull(p.Description))
	row.Set("kind", p.Kind)
	row.Set("data_type", p.DataType)
	row.Set("format", textOrNull(p.Format))
	row.Set("unit", textOrNull(p.Unit))
	row.Set("unit_quantity", units().quantity(p.Unit))
	row.Set("published", seen.byUUID[p.UUID] != nil)
	row.Set("reports_state", p.ReportsState)
	row.Set("accepts_command", p.AcceptsCommand)
	row.Set("validation_logic", decoded(p.ValidationLogic))
	row.Set("display_config", decoded(p.DisplayConfig))
	row.Set("reporting_config", decoded(p.ReportingConfig))
	row.Set("counter_config", decoded(p.CounterConfig))
	row.Set("ingress_conversion", decoded(p.IngressConversion))
	row.Set("sort_order", php.Int(p.SortOrder))

	return row, nil
}

// ParameterDestroy answers DELETE .../parameters/{parameter}: a parameter nothing refers
// to deleted, with its calculation, 204.
func ParameterDestroy(r *web.Request) *web.Response {
	ctx := r.Context()
	fields, refused := validParameter(r, false)
	if refused != nil {
		return refused
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	parameter, refused := boundParameter(ctx)
	if refused != nil {
		return refused
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	_, err := mutate(ctx, &expected, "parameter.deleted", func(ctx context.Context, locked *profileRow) (string, error) {
		references, err := db.Select[struct {
			Kind  string
			UUID  string
			Label string
		}](ctx, `select * from (select 'calculation' as kind, c.uuid::text as uuid, t.label from public.profile_calculation_inputs i
				join public.profile_calculations c on c.id = i.profile_calculation_id join public.profile_parameters t on t.id = c.target_profile_parameter_id
				where i.profile_parameter_id = ? order by i.ctid) calculations
			union all select * from (select 'transport_binding', b.uuid::text, b.adapter_key from public.binding_parameter_mappings m
				join public.transport_bindings b on b.id = m.transport_binding_id where m.profile_parameter_id = ? order by m.ctid) bindings`,
			parameter.ID, parameter.ID)
		if err != nil {
			return "", err
		}
		if len(references) > 0 {
			listed := php.List{}
			for _, reference := range references {
				row := php.NewObject()
				row.Set("kind", reference.Kind)
				row.Set("uuid", reference.UUID)
				row.Set("label", reference.Label)
				listed = append(listed, row)
			}
			answer := php.NewObject()
			answer.Set("message", "Remove these references before deleting this parameter.")
			answer.Set("code", "parameter.referenced")
			answer.Set("references", listed)
			res := web.JSON(value{answer})
			res.Status = http.StatusUnprocessableEntity

			return "", input.Refuse(res)
		}
		if _, err := db.Exec(ctx, `delete from public.profile_parameters where id = ?`, parameter.ID); err != nil {
			return "", err
		}

		return parameter.Key, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}

// ParameterOrder answers PUT .../device-profiles/{profile}/parameter-order: every
// parameter of the draft, in the order given, 204.
func ParameterOrder(r *web.Request) *web.Response {
	fields := allInput(r)
	if invalid := rules.Validate(fields, [][2]string{{"parameter_uuids", "required|array"}, {"parameter_uuids.*", "required|uuid|distinct"}, revisionRule}); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	asked := listOf(fields.Values["parameter_uuids"])
	_, err := mutate(r.Context(), &expected, "parameters.reordered", func(ctx context.Context, locked *profileRow) (string, error) {
		parameters, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters where device_profile_id = ?`, locked.ID)
		if err != nil {
			return "", err
		}
		byUUID := map[string]*parameterRow{}
		for i := range parameters {
			byUUID[parameters[i].UUID] = &parameters[i]
		}
		every := len(asked) == len(parameters)
		for _, uuid := range asked {
			if _, has := byUUID[rules.String(uuid)]; !has {
				every = false
			}
		}
		if !every {
			return "", input.Refuse(api.Refused("parameter_uuids", "The order must contain every parameter exactly once."))
		}
		for index, uuid := range asked {
			parameter := byUUID[rules.String(uuid)]
			// The saving hook writes the conversion again, normalised: a parameter whose
			// stored conversion it changes is written whether its place changed or not.
			attributes := parameter.attributes()
			conversion, err := ingress(attributes)
			if err != nil {
				return "", err
			}
			if parameter.SortOrder == int64(index) && identical(roundTrip(conversion), attributes.Values["ingress_conversion"]) {
				continue
			}
			if _, err := db.Exec(ctx, `update public.profile_parameters set sort_order = ?, updated_at = ? where id = ?`, index, now(ctx), parameter.ID); err != nil {
				return "", err
			}
		}

		return "", nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}
