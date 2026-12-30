package assistant

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/agents"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Looking up what the organization stored (spec 045 US3). The assistant reads devices,
// states, alerts and readings with the functions the agent tools use, as the person and
// with their permissions at each call, so both give one answer.

const (
	findDevicesTool  = "find_devices"
	listSitesTool    = "list_sites"
	listPlacesTool   = "list_places"
	findReadingsTool = "find_readings"
	groupFiguresTool = "group_figures"
	// maxReadCharacters is how much one tool may answer with.
	maxReadCharacters = 60000
	// maxUsed is how many calls a reply keeps to say what it used.
	maxUsed = 30
)

type reads func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error)

// readingTools are the reads of the agent tools the assistant has, in a fixed order: the
// provider keeps a request that starts with the same bytes.
var readingTools = []struct {
	name string
	run  reads
}{
	{"get_overview", func(ctx context.Context, in *access.Context, _ *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		zone, err := organizationZone(ctx, in)
		if err != nil {
			return nil, nil, err
		}

		return devices.AgentOverview(ctx, in, settings.From(ctx).Portal, zone)
	}},
	{findDevicesTool, func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return devices.AgentFindDevices(ctx, in, settings.From(ctx).Portal, arguments)
	}},
	{"get_device_health", func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return devices.AgentDeviceHealth(ctx, in, settings.From(ctx).Portal, arguments)
	}},
	{"get_measurements", func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return devices.AgentMeasurements(ctx, in, arguments)
	}},
	{"get_ingestion_diagnostics", func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return devices.AgentIngestionDiagnostics(ctx, in, settings.From(ctx).Portal, arguments, adapters.Diagnostics)
	}},
	{"list_alerts", func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return devices.AgentListAlerts(ctx, in, settings.From(ctx).Portal, arguments)
	}},
	{listSitesTool, func(ctx context.Context, in *access.Context, _ *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		zone, err := organizationZone(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if zone == nil {
			return devices.AgentListSites(ctx, in, settings.From(ctx).Portal, "", false)
		}

		return devices.AgentListSites(ctx, in, settings.From(ctx).Portal, *zone, true)
	}},
	{listPlacesTool, devices.AgentListPlaces},
	{findReadingsTool, devices.AgentFindReadings},
}

// namesTools answer names and never a reading, a state or an alert, so they work while those may
// not go to the provider.
var namesTools = []string{findDevicesTool, listSitesTool, listPlacesTool, findReadingsTool}

func organizationZone(ctx context.Context, in *access.Context) (*string, error) {
	return db.SelectOne[*string](ctx, `select timezone from public.organizations where id = ?`, in.OrganizationID)
}

// readingToolsOf are the tools as the provider is given them, whatever the switch says: it
// is asked at each call.
func readingToolsOf(a *workspaceReply) []tool {
	tools := make([]tool, 0, len(readingTools))
	for _, each := range readingTools {
		description, schema := agents.ToolSchema(each.name)
		properties, _ := schema.Values["properties"].(*php.Object)
		required, _ := schema.Values["required"].(php.List)
		if required == nil {
			required = php.List{}
		}
		tools = append(tools, tool{Name: each.name, Description: description, Properties: properties, Required: required,
			Handle: a.reading(each.name, each.run)})
	}

	return tools
}

// answersOnly says with a result what it is no answer to. A model that has just found
// figures tends to answer with them, whatever was asked (research R13).
var answersOnly = map[string]string{
	"get_device_health": "How the device is now. These latest values say nothing about a period: for an average, use, running time, a comparison or anything else over time, go on to compare or get_measurements before you answer. A device that is offline or whose latest value is old still has its history.",
	"get_measurements":  "When something happened and how it went. Its points are steps, not totals: for an average, a lowest or highest, time above a limit, time in a state or use over a period, call compare with this one reading, and give what that answers.",
}

var errReading = errors.New("the request failed; try again or name the page that shows it")

// reading is a read as a tool's handler.
func (a *workspaceReply) reading(name string, run reads) func(context.Context, php.Value) (string, error) {
	return func(ctx context.Context, arguments php.Value) (string, error) {
		answer, err := a.read(ctx, name, run, arguments)
		if err != nil {
			// The model is told that it failed, and nothing of why.
			return "", errReading
		}

		return answer, nil
	}
}

// read runs one tool as the person, with what they may do now.
func (a *workspaceReply) read(ctx context.Context, name string, run reads, given php.Value) (string, error) {
	on, err := readingsOn(ctx, a.conversation.OrganizationID)
	if err != nil {
		return "", a.reported(ctx, name, err)
	}
	arguments, isObject := php.ObjectOf(given)
	if !isObject {
		arguments = php.NewObject()
	}
	// Which devices are offline is a state too.
	if !on && (!slices.Contains(namesTools, name) || lookup(arguments, "presence") != nil) {
		return a.readingsOff(ctx, name, arguments)
	}
	result, refused, err := a.asPerson(ctx, name, run, arguments)
	if err != nil || refused != "" {
		return refused, err
	}
	if !on && name == findDevicesTool {
		for _, device := range values(result.Data.Values["devices"]) {
			// The object itself: php.ObjectOf gives a copy.
			if shown, isObject := device.(*php.Object); isObject {
				shown.Delete("presence")
				shown.Delete("last_seen_at")
			}
		}
	}
	encoded := enveloped(result, answersOnly[name])
	if len(encoded) > maxReadCharacters {
		return codedRefusal("too_large", "The result is too large. Narrow the request: a smaller limit, fewer readings or a shorter period."), nil
	}
	// A chart reads as the person who looks at it: nothing of it is given to the model.
	if on && name != showPanelTool && (name == findDevicesTool || !slices.Contains(namesTools, name)) {
		if err := a.used(ctx, name, arguments, result); err != nil {
			return "", a.reported(ctx, name, err)
		}
	}

	return encoded, nil
}

// asPerson runs a tool as the person, with what they may do now: its result, or the refusal
// as the model is told of it.
func (a *workspaceReply) asPerson(ctx context.Context, name string, run reads, arguments *php.Object) (*devices.AgentResult, string, error) {
	in, refused, err := workerAccess(ctx, a.conversation)
	if err != nil {
		return nil, "", a.reported(ctx, name, err)
	}
	if refused != nil {
		return nil, codedRefusal("permission", "The person may no longer use this organization."), nil
	}
	result, refusal, err := run(access.With(ctx, in), in, arguments)
	if err != nil {
		return nil, "", a.reported(ctx, name, err)
	}
	if refusal != nil {
		return nil, refusedRead(refusal), nil
	}

	return result, "", nil
}

// enveloped is a tool's result as the model reads it.
func enveloped(result *devices.AgentResult, about string) string {
	envelope := object("data", result.Data)
	if result.Page != nil {
		envelope.Set("page", result.Page)
	}
	if about != "" {
		envelope.Set("what_this_answers", about)
	}
	if ages := agesIn(result.Data); len(ages.Keys) > 0 {
		envelope.Set("ages", ages)
	}
	envelope.Set("note", valuesAreData)

	return php.EncodeFlags(envelope, true, true)
}

// agesIn is how old each latest value is, in words: a model that is given only seconds
// works the age out, wrongly.
func agesIn(data *php.Object) *php.Object {
	ages := php.NewObject()
	if data == nil {
		return ages
	}
	for _, each := range values(data.Values["readings"]) {
		reading, isObject := php.ObjectOf(each)
		if !isObject {
			continue
		}
		seconds, isNumber := rules.Numeric(reading.Values["age_seconds"])
		if name := rules.String(reading.Values["label"]); isNumber && name != "" {
			ages.Set(name, ageInWords(seconds))
		}
	}

	return ages
}

func ageInWords(seconds float64) string {
	for _, unit := range []struct {
		name  string
		lasts float64
	}{{"day", 86400}, {"hour", 3600}, {"minute", 60}} {
		if seconds < unit.lasts {
			continue
		}
		count := int(seconds / unit.lasts)
		if count == 1 {
			return "1 " + unit.name + " old"
		}

		return strconv.Itoa(count) + " " + unit.name + "s old"
	}

	return "less than a minute old"
}

// reported logs why a read failed, which the model is not told.
func (a *workspaceReply) reported(ctx context.Context, name string, err error) error {
	slog.WarnContext(ctx, "The assistant could not read.", "run_id", a.run.ID, "tool", name, "error", err.Error())

	return err
}

// namesOnly says with a refusal what the names of a device's readings are for.
const namesOnly = "The names and units of this device's readings, without their values. Use them for draft_dashboard, which works as always: the person sees the values in the draft. Colour ranges can only come from what is usual for such a reading, so say that."

func (a *workspaceReply) readingsOff(ctx context.Context, name string, arguments *php.Object) (string, error) {
	in := access.In(ctx)
	changes, err := agents.CanManage(ctx, in.User, in.OrganizationID)
	if err != nil {
		return "", err
	}

	refusal := object("error", "Looking up stored readings, states and alerts is turned off for this organization, because they would go to the AI provider. Someone who may update the organization turns it on under Settings, AI apps.",
		"code", "readings_off", "this_person_may_turn_it_on", changes)
	// What a device measures is no reading, and a dashboard is drafted from it.
	if name == "get_device_health" {
		names, err := a.readingNames(ctx, rules.String(arguments.Values["device_uuid"]))
		if err != nil {
			return "", a.reported(ctx, name, err)
		}
		if len(names) > 0 {
			refusal.Set("readings", names)
			refusal.Set("what_these_are", namesOnly)
		}
	}

	return php.EncodeFlags(refusal, true, true), nil
}

// readingNames are what the device measures, for a person who may see it.
func (a *workspaceReply) readingNames(ctx context.Context, device string) (php.List, error) {
	in, refused, err := workerAccess(ctx, a.conversation)
	if err != nil || refused != nil || !in.Can(authorization.DeviceView) || !api.IsUUID(device) {
		return nil, err
	}

	return dashboards.ReadingsOf(ctx, a.conversation.OrganizationID, device)
}

// refusedRead is a refusal as the model is told of it, with a code its prompt explains.
func refusedRead(refusal *devices.AgentRefusal) string {
	switch {
	case refusal.Code != "":
		said := object("error", refusal.Message, "code", refusal.Code)
		if refusal.Details != nil {
			said.Set("details", refusal.Details)
		}

		return php.EncodeFlags(said, true, true)
	case refusal.Invalid != nil:
		details := php.NewObject()
		for _, field := range refusal.Invalid.Fields() {
			messages := php.List{}
			for _, message := range refusal.Invalid.Messages(field) {
				messages = append(messages, message)
			}
			details.Set(field, messages)
		}

		return php.EncodeFlags(object("error", "The input is invalid.", "code", "invalid_input", "details", details), true, true)
	case refusal.NotFound || refusal.Status == http.StatusNotFound:
		return codedRefusal("not_found", "Not found, or the person may not see it.")
	case refusal.Denied || refusal.Status == http.StatusForbidden || refusal.Status == http.StatusUnauthorized:
		return codedRefusal("permission", "The person does not have permission for this.")
	case refusal.Status == http.StatusUnprocessableEntity:
		return codedRefusal("invalid_input", refusal.Message)
	case refusal.Status == http.StatusConflict:
		return codedRefusal("conflict", refusal.Message)
	case refusal.Status == http.StatusGatewayTimeout:
		return codedRefusal("too_slow", "It took too long. Ask for a shorter period.")
	}

	return codedRefusal("unavailable", "The stored data cannot be read at the moment.")
}

/* --------------------------------------------------------- what was used */

// used keeps what a call read for the person to see (FR-015): which devices and readings,
// over which period and in how much detail. Never a value.
func (a *workspaceReply) used(ctx context.Context, name string, arguments *php.Object, result *devices.AgentResult) error {
	one := object("tool", name)
	uuids := slices.Clone(result.Targets)
	if name == "get_overview" {
		uuids = nil
	}
	slices.Sort(uuids)
	uuids = slices.Compact(uuids)
	if len(uuids) > 0 {
		one.Set("devices_total", php.Int(len(uuids)))
		uuids = uuids[:min(len(uuids), 20)]
		devices, err := namedDevices(ctx, a.conversation.OrganizationID, uuids)
		if err != nil {
			return err
		}
		one.Set("devices", devices)
	}
	switch name {
	case "get_measurements":
		if err := a.usedReading(ctx, one, arguments, result); err != nil {
			return err
		}
	case compareTool:
		usedComparison(one, result.Data)
	case totalUsageTool:
		usedTotal(one, result.Data)
	case groupFiguresTool:
		usedGroups(one, result.Data)
	}
	_, err := db.Exec(ctx, `update public.assistant_runs set used = coalesce(used, '[]') || jsonb_build_array(?::jsonb)
		where id = ?::uuid and jsonb_array_length(coalesce(used, '[]')) < ?`, php.EncodeStored(one, false), a.run.ID, maxUsed)

	return err
}

func namedDevices(ctx context.Context, organization int64, uuids []string) (php.List, error) {
	found, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.devices
		where organization_id = ? and uuid = any(?::uuid[]) order by name, id`, organization, uuids)
	listed := php.List{}
	for _, device := range found {
		listed = append(listed, object("uuid", device.UUID, "name", device.Name))
	}

	return listed, err
}

// usedReading adds the reading, its period and how close together its values were.
func (a *workspaceReply) usedReading(ctx context.Context, one, arguments *php.Object, result *devices.AgentResult) error {
	uuid := strings.ToLower(rules.String(arguments.Values["parameter_uuid"]))
	profile, err := db.Select[*string](ctx, `select c.definition->>'profile_canonical_json' from public.devices d
		join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
		where d.organization_id = ? and d.uuid::text = lower(?) limit 1`, a.conversation.OrganizationID, rules.String(arguments.Values["device_uuid"]))
	if err != nil {
		return err
	}
	reading := object("uuid", uuid, "name", nil, "unit", nil)
	if len(profile) > 0 {
		for _, parameter := range values(lookup(decoded(profile[0]), "parameters")) {
			if rules.String(lookup(parameter, "uuid")) == uuid {
				reading.Set("name", lookup(parameter, "label"))
				reading.Set("unit", lookup(parameter, "unit"))
			}
		}
	}
	one.Set("reading", reading)
	read := result.Data.Values["result"]
	for _, name := range []string{"from", "to"} {
		// What the platform still keeps, when that is less than what was asked for.
		at := lookup(read, name)
		if at == nil {
			at = arguments.Values[name]
		}
		one.Set(name, at)
	}
	one.Set("kind", result.Data.Values["kind"])
	points := 0
	for _, series := range values(lookup(read, "data")) {
		points += len(values(lookup(series, "points")))
	}
	one.Set("points", php.Int(points))
	one.Set("bucket", arguments.Values["bucket"])

	return nil
}
