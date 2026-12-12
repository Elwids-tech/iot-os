// Package profiles is the device profile studio's API (spec 041, Part 12l-3): an
// organization's device types, their parameters, alarms and transport bindings, and the
// artifacts each publication compiles.
package profiles

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The PHP models a missing row's 404 names.
const (
	profileClass  = `App\Domain\DeviceProfiles\Models\DeviceProfile`
	artifactClass = `App\Domain\DeviceProfiles\Models\DeviceProfileArtifact`
)

// The studio's permissions (DeviceProfilePermission).
const (
	permissionViewAny  = "DeviceProfile.view-any"
	permissionView     = "DeviceProfile.view"
	permissionBindings = "TransportBinding.manage"
)

func init() {
	// A deleted profile is not found: the model is soft-deleting.
	access.Bind(access.Binding{Parameter: "profile", After: "device-profiles", Table: "device_profiles", Class: profileClass,
		Organization: "organization_id", Scope: "deleted_at is null"})
}

// profileRow is a device_profiles row.
type profileRow struct {
	ID             int64
	UUID           string
	OrganizationID *int64
	Code           string
	Name           string
	Description    *string
	Category       *string
	Status         string
	Revision       int64
	DraftRevision  int64
	DefinitionHash *string
	Extensions     *string
	PublishedAt    *time.Time
	UpdatedAt      *time.Time
}

const profileColumns = `id, uuid::text as uuid, organization_id, code, name, description, category, status, revision, draft_revision,
	definition_hash, extensions::text as extensions, published_at, updated_at`

// profileView is DeviceProfileResource without the relations a request loads: they
// are set after it, in the resource's order.
func profileView(p *profileRow) *php.Object {
	view := php.NewObject()
	view.Set("uuid", p.UUID)
	view.Set("code", p.Code)
	view.Set("name", p.Name)
	view.Set("description", textOrNull(p.Description))
	view.Set("category", textOrNull(p.Category))
	view.Set("status", p.Status)
	view.Set("revision", php.Int(p.Revision))
	view.Set("draft_revision", php.Int(p.DraftRevision))
	view.Set("definition_hash", textOrNull(p.DefinitionHash))
	view.Set("published_at", iso8601(p.PublishedAt))
	view.Set("extensions", decoded(p.Extensions))

	return view
}

// allowed is DeviceProfileAuthorization::authorize and ensureOrganizationProfile: the
// permission first, then the path's profile in the request's organization.
func allowed(r *web.Request, permission string) *web.Response {
	in := access.In(r.Context())
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return refused
	}
	if bound := in.BoundAt("profile"); bound != nil && bound.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}

	return nil
}

// boundProfile reads the profile the path names.
func boundProfile(ctx context.Context, lock bool) (*profileRow, error) {
	locking := ""
	if lock {
		locking = " for update"
	}

	found, err := db.Select[profileRow](ctx, `select `+profileColumns+` from public.device_profiles where id = ?`+locking,
		access.In(ctx).BoundAt("profile").ID)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// queryFields are the named query values as Laravel's validator reads them.
func queryFields(r *web.Request, names ...string) *php.Object {
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// searchWords splits a search as `preg_split('/[\s\-_.]+/u', mb_strtolower(...))`.
var searchWords = regexp.MustCompile(`[\s\-_.]+`)

// likeEscaped is `addcslashes($word, '%_\\')`.
func likeEscaped(word string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(word)
}

// Index answers GET /v1/organizations/{organization}/device-profiles: the
// organization's profiles by name, 25 a page, each word of `search` in the name, code,
// category or description; archived ones only when asked for. With Device.view each
// names how many devices use any of its revisions.
func Index(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, permissionViewAny); refused != nil {
		return refused
	}
	fields := queryFields(r, "search", "status", "category", "page", "per_page")
	if invalid := rules.Validate(fields, [][2]string{
		{"search", "nullable|string|max:255"}, {"status", "nullable|in:draft,published,archived"},
		{"category", "nullable|string|max:255"}, {"page", "sometimes|integer|min:1"},
		{"per_page", "sometimes|integer|min:1|max:100"},
	}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(ctx)
	where, args := []string{"organization_id = ?", "deleted_at is null"}, []any{in.OrganizationID}
	if search := filled(fields, "search"); search != "" {
		for _, word := range searchWords.Split(strings.ToLower(search), -1) {
			if word == "" {
				continue
			}
			like := "%" + likeEscaped(word) + "%"
			where = append(where, `(lower(name) like ? or lower(code) like ? or lower(category) like ? or lower(description) like ?)`)
			args = append(args, like, like, like, like)
		}
	}
	if status := filled(fields, "status"); status != "" {
		where, args = append(where, "status = ?"), append(args, status)
	} else {
		where = append(where, "status != 'archived'")
	}
	if category := filled(fields, "category"); category != "" {
		where, args = append(where, "category = ?"), append(args, category)
	}
	condition := strings.Join(where, " and ")
	perPage := 25
	if value, sent := fields.Get("per_page"); sent && value != nil {
		perPage = int(rules.Whole(value))
	}
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.device_profiles where `+condition, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		profileRow
		ParametersCount int64
	}](ctx, `select `+profileColumns+`, (select count(*) from public.profile_parameters pp where pp.device_profile_id = device_profiles.id) as parameters_count
		from public.device_profiles where `+condition+` order by name limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	counts := map[int64]int64{}
	countDevices := in.Can(authorization.DeviceView)
	if countDevices && len(rows) > 0 {
		ids := make([]any, len(rows))
		marks := make([]string, len(rows))
		for i := range rows {
			ids[i], marks[i] = rows[i].ID, "?"
		}
		used, err := db.Select[struct {
			ProfileID    int64
			DevicesCount int64
		}](ctx, `select a.device_profile_id as profile_id, count(*) as devices_count
			from public.devices d
			join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid)
			join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
			where d.organization_id = ? and d.lifecycle != 'archived' and a.device_profile_id in (`+strings.Join(marks, ", ")+`)
			group by a.device_profile_id`, append([]any{in.OrganizationID}, ids...)...)
		if err != nil {
			return web.Fail(err)
		}
		for _, row := range used {
			counts[row.ProfileID] = row.DevicesCount
		}
	}
	items := make([]value, len(rows))
	for i := range rows {
		view := profileView(&rows[i].profileRow)
		view.Set("parameters_count", php.Int(rows[i].ParametersCount))
		if countDevices {
			view.Set("devices_count", php.Int(counts[rows[i].ID]))
		}
		view.Set("updated_at", iso8601(rows[i].UpdatedAt))
		items[i] = value{view}
	}

	return web.JSON(api.PaginateBare(r, items, total, page, perPage))
}

// filled is a validated text the request filled: "" when it is missing, null or blank.
func filled(fields *php.Object, name string) string {
	text, isText := fields.Values[name].(string)
	if !isText || strings.TrimSpace(text) == "" {
		return ""
	}

	return text
}

// Show answers GET /v1/organizations/{organization}/device-profiles/{profile}: the
// profile as the studio edits it, read under the profile's lock so it describes one
// draft revision.
func Show(r *web.Request) *web.Response {
	if refused := allowed(r, permissionView); refused != nil {
		return refused
	}
	var view *php.Object
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		profile, err := boundProfile(ctx, true)
		if err != nil {
			return err
		}
		view, err = authoringState(ctx, profile)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(view))
}

// authoringState is DeviceProfileResource of DeviceProfileController::authoringState:
// the profile with its groups, parameters, alarms and active artifact.
func authoringState(ctx context.Context, p *profileRow) (*php.Object, error) {
	view := profileView(p)
	view.Set("updated_at", iso8601(p.UpdatedAt))

	groups, err := db.Select[struct {
		ID          int64
		UUID        string
		Code        string
		Label       string
		Description *string
		SortOrder   int64
	}](ctx, `select id, uuid::text as uuid, code, label, description, sort_order from public.profile_parameter_groups
		where device_profile_id = ? order by sort_order, code`, p.ID)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for _, group := range groups {
		row := php.NewObject()
		row.Set("uuid", group.UUID)
		row.Set("code", group.Code)
		row.Set("label", group.Label)
		row.Set("description", textOrNull(group.Description))
		row.Set("sort_order", php.Int(group.SortOrder))
		listed = append(listed, row)
	}
	view.Set("parameter_groups", listed)

	parameters, err := parameterViews(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	view.Set("parameters", parameters)

	alarms, err := alarmViews(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	view.Set("alarm_templates", alarms)

	active, err := db.Select[artifactRow](ctx, `select `+artifactColumns+` from public.device_profile_artifacts
		where device_profile_id = ? and status = 'active' limit 1`, p.ID)
	if err != nil {
		return nil, err
	}
	if len(active) == 0 {
		view.Set("active_artifact", nil)
	} else {
		view.Set("active_artifact", artifactView(&active[0], p.UUID))
	}

	return view, nil
}

// parameterViews are ProfileParameterResource of the profile's parameters, by sort
// order and key, each with its calculation.
func parameterViews(ctx context.Context, profile int64) (php.List, error) {
	parameters, err := db.Select[struct {
		ID                int64
		UUID              string
		GroupUUID         *string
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
	}](ctx, `select p.id, p.uuid::text as uuid, g.uuid::text as group_uuid, p.key, p.label, p.description, p.kind, p.data_type, p.format, p.unit,
			p.reports_state, p.accepts_command, p.validation_logic::text as validation_logic, p.display_config::text as display_config,
			p.reporting_config::text as reporting_config, p.counter_config::text as counter_config, p.ingress_conversion::text as ingress_conversion, p.sort_order
		from public.profile_parameters p left join public.profile_parameter_groups g on g.id = p.parameter_group_id
		where p.device_profile_id = ? order by p.sort_order, p.key`, profile)
	if err != nil {
		return nil, err
	}
	published, err := publishedUUIDs(ctx, profile)
	if err != nil {
		return nil, err
	}
	calculations, err := calculationViews(ctx, profile)
	if err != nil {
		return nil, err
	}
	catalogue := units()
	listed := php.List{}
	for _, p := range parameters {
		row := php.NewObject()
		row.Set("uuid", p.UUID)
		row.Set("parameter_group_uuid", textOrNull(p.GroupUUID))
		row.Set("key", p.Key)
		row.Set("label", p.Label)
		row.Set("description", textOrNull(p.Description))
		row.Set("kind", p.Kind)
		row.Set("data_type", p.DataType)
		row.Set("format", textOrNull(p.Format))
		row.Set("unit", textOrNull(p.Unit))
		row.Set("unit_quantity", catalogue.quantity(p.Unit))
		row.Set("published", published[p.UUID])
		row.Set("reports_state", p.ReportsState)
		row.Set("accepts_command", p.AcceptsCommand)
		row.Set("validation_logic", decoded(p.ValidationLogic))
		row.Set("display_config", decoded(p.DisplayConfig))
		row.Set("reporting_config", decoded(p.ReportingConfig))
		row.Set("counter_config", decoded(p.CounterConfig))
		row.Set("ingress_conversion", decoded(p.IngressConversion))
		row.Set("sort_order", php.Int(p.SortOrder))
		if calculation, has := calculations[p.ID]; has {
			row.Set("calculation", calculation)
		} else {
			row.Set("calculation", nil)
		}
		listed = append(listed, row)
	}

	return listed, nil
}

// publishedUUIDs are PublishedParameters::isPublished's answers: the parameters any of
// the profile's artifacts holds.
func publishedUUIDs(ctx context.Context, profile int64) (map[string]bool, error) {
	definitions, err := db.Select[string](ctx, `select definition::text from public.device_profile_artifacts where device_profile_id = ? order by revision`, profile)
	if err != nil {
		return nil, err
	}
	published := map[string]bool{}
	for _, text := range definitions {
		definition, _ := php.Decode([]byte(text))
		for _, parameter := range listOf(at(definition, "parameters")) {
			if uuid, isText := at(parameter, "uuid").(string); isText {
				published[uuid] = true
			}
		}
	}

	return published, nil
}

// calculationViews are the calculations of the profile's parameters, keyed by their
// target, each with its inputs in the order they were added.
func calculationViews(ctx context.Context, profile int64) (map[int64]*php.Object, error) {
	calculations, err := db.Select[struct {
		ID            int64
		UUID          string
		Target        int64
		Engine        string
		Expression    string
		Trigger       string
		FailurePolicy string
	}](ctx, `select id, uuid::text as uuid, target_profile_parameter_id as target, engine, expression::text as expression, trigger, failure_policy
		from public.profile_calculations where device_profile_id = ? order by id`, profile)
	if err != nil {
		return nil, err
	}
	inputs, err := db.Select[struct {
		Calculation   int64
		ParameterUUID string
		Alias         string
	}](ctx, `select i.profile_calculation_id as calculation, p.uuid::text as parameter_uuid, i.alias
		from public.profile_calculation_inputs i join public.profile_parameters p on p.id = i.profile_parameter_id
		join public.profile_calculations c on c.id = i.profile_calculation_id
		where c.device_profile_id = ? order by i.profile_calculation_id, i.ctid`, profile)
	if err != nil {
		return nil, err
	}
	byCalculation := map[int64]php.List{}
	for _, input := range inputs {
		row := php.NewObject()
		row.Set("parameter_uuid", input.ParameterUUID)
		row.Set("alias", input.Alias)
		byCalculation[input.Calculation] = append(byCalculation[input.Calculation], row)
	}
	views := map[int64]*php.Object{}
	for _, c := range calculations {
		if _, has := views[c.Target]; has {
			continue
		}
		row := php.NewObject()
		row.Set("uuid", c.UUID)
		row.Set("engine", c.Engine)
		expression, _ := php.Decode([]byte(c.Expression))
		row.Set("expression", expression)
		row.Set("trigger", c.Trigger)
		row.Set("failure_policy", c.FailurePolicy)
		listed := byCalculation[c.ID]
		if listed == nil {
			listed = php.List{}
		}
		row.Set("inputs", listed)
		views[c.Target] = row
	}

	return views, nil
}

// alarmViews are ProfileAlarmTemplateResource of the profile's alarm templates. PHP's
// eager loads have no order: they come as Postgres reads them, the templates through
// their (profile, code) index and what they name in the order it was stored.
func alarmViews(ctx context.Context, profile int64) (php.List, error) {
	alarms, err := db.Select[struct {
		ID               int64
		UUID             string
		Code             string
		Name             string
		Type             string
		Severity         string
		ConditionConfig  string
		EnabledByDefault bool
	}](ctx, `select id, uuid::text as uuid, code, name, type, severity, condition_config::text as condition_config, enabled_by_default
		from public.profile_alarm_templates where device_profile_id = ? order by code`, profile)
	if err != nil {
		return nil, err
	}
	references, err := db.Select[struct {
		Alarm         int64
		ParameterUUID string
		Role          string
	}](ctx, `select r.profile_alarm_template_id as alarm, p.uuid::text as parameter_uuid, r.role
		from public.profile_alarm_template_parameters r join public.profile_parameters p on p.id = r.profile_parameter_id
		join public.profile_alarm_templates t on t.id = r.profile_alarm_template_id
		where t.device_profile_id = ? order by r.profile_alarm_template_id, r.ctid`, profile)
	if err != nil {
		return nil, err
	}
	byAlarm := map[int64]php.List{}
	for _, reference := range references {
		row := php.NewObject()
		row.Set("parameter_uuid", reference.ParameterUUID)
		row.Set("role", reference.Role)
		byAlarm[reference.Alarm] = append(byAlarm[reference.Alarm], row)
	}
	listed := php.List{}
	for _, alarm := range alarms {
		row := php.NewObject()
		row.Set("uuid", alarm.UUID)
		row.Set("code", alarm.Code)
		row.Set("name", alarm.Name)
		row.Set("type", alarm.Type)
		row.Set("severity", alarm.Severity)
		condition, _ := php.Decode([]byte(alarm.ConditionConfig))
		row.Set("condition_config", condition)
		row.Set("enabled_by_default", alarm.EnabledByDefault)
		named := byAlarm[alarm.ID]
		if named == nil {
			named = php.List{}
		}
		row.Set("parameter_references", named)
		listed = append(listed, row)
	}

	return listed, nil
}

// artifactRow is a device_profile_artifacts row.
type artifactRow struct {
	UUID           string
	Revision       int64
	DefinitionHash string
	Definition     string
	Status         string
	CompiledAt     *time.Time
}

const artifactColumns = `uuid::text as uuid, revision, definition_hash, definition::text as definition, status, compiled_at`

// artifactView is DeviceProfileArtifactResource.
func artifactView(a *artifactRow, profile string) *php.Object {
	view := php.NewObject()
	view.Set("uuid", a.UUID)
	view.Set("profile_uuid", profile)
	view.Set("revision", php.Int(a.Revision))
	view.Set("definition_hash", a.DefinitionHash)
	definition, _ := php.Decode([]byte(a.Definition))
	view.Set("definition", definition)
	view.Set("status", a.Status)
	view.Set("compiled_at", iso8601(a.CompiledAt))

	return view
}

// artifactsPerPage is DeviceProfileArtifactController::index's page size.
const artifactsPerPage = 25

// Artifacts answers GET .../device-profiles/{profile}/artifacts: the profile's
// published revisions, newest first, 25 a page, without their definitions.
func Artifacts(r *web.Request) *web.Response {
	if refused := allowed(r, permissionView); refused != nil {
		return refused
	}
	if invalid := rules.Validate(queryFields(r, "page"), [][2]string{{"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	profile := access.In(ctx).BoundAt("profile").ID
	page := api.PageNumber(r)
	total, err := db.SelectOne[int64](ctx, `select count(*) from public.device_profile_artifacts where device_profile_id = ?`, profile)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		UUID           string
		Revision       int64
		DefinitionHash string
		Status         string
		CompiledAt     *time.Time
	}](ctx, `select uuid::text as uuid, revision, definition_hash, status, compiled_at from public.device_profile_artifacts
		where device_profile_id = ? order by revision desc limit ? offset ?`, profile, artifactsPerPage, (page-1)*artifactsPerPage)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for _, row := range rows {
		item := php.NewObject()
		item.Set("uuid", row.UUID)
		item.Set("revision", php.Int(row.Revision))
		item.Set("definition_hash", row.DefinitionHash)
		item.Set("status", row.Status)
		// The model's serialization: a date cast is ISO 8601 with microseconds.
		item.Set("compiled_at", serialized(row.CompiledAt))
		listed = append(listed, item)
	}
	meta := php.NewObject()
	meta.Set("current_page", php.Int(int64(page)))
	meta.Set("last_page", php.Int(max((total+artifactsPerPage-1)/artifactsPerPage, 1)))
	meta.Set("total", php.Int(total))
	meta.Set("per_page", php.Int(artifactsPerPage))
	if len(rows) == 0 {
		meta.Set("from", nil)
		meta.Set("to", nil)
	} else {
		from := int64((page-1)*artifactsPerPage + 1)
		meta.Set("from", php.Int(from))
		meta.Set("to", php.Int(from+int64(len(rows))-1))
	}
	answer := php.NewObject()
	answer.Set("data", listed)
	answer.Set("meta", meta)

	return web.JSON(value{answer})
}

// ActiveArtifact answers GET .../device-profiles/{profile}/artifacts/active: the
// revision devices are configured from.
func ActiveArtifact(r *web.Request) *web.Response {
	return oneArtifact(r, `status = 'active'`)
}

// Artifact answers GET .../device-profiles/{profile}/artifacts/{revision}.
func Artifact(r *web.Request) *web.Response {
	// The route takes digits only (`whereNumber`); `int $revision` reads them as a
	// whole number, and one past PHP_INT_MAX names no revision.
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil {
		revision = -1
	}

	return oneArtifact(r, `revision = ?`, revision)
}

// oneArtifact answers the profile's artifact the condition finds, or the 404 of
// `firstOrFail`.
func oneArtifact(r *web.Request, condition string, args ...any) *web.Response {
	if refused := allowed(r, permissionView); refused != nil {
		return refused
	}
	ctx := r.Context()
	bound := access.In(ctx).BoundAt("profile")
	found, err := db.Select[artifactRow](ctx, `select `+artifactColumns+` from public.device_profile_artifacts
		where device_profile_id = ? and `+condition+` limit 1`, append([]any{bound.ID}, args...)...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+artifactClass+"].")
	}
	profile, err := db.SelectOne[string](ctx, `select uuid::text from public.device_profiles where id = ?`, bound.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(artifactView(&found[0], profile)))
}

// TransportBindings answers GET .../device-profiles/{profile}/transport-bindings: the
// profile's bindings by name, each with its parameter mappings.
func TransportBindings(r *web.Request) *web.Response {
	if refused := allowed(r, permissionBindings); refused != nil {
		return refused
	}
	ctx := r.Context()
	profile := access.In(ctx).BoundAt("profile").ID
	bindings, err := db.Select[struct {
		ID            int64
		UUID          string
		AdapterKey    string
		Name          string
		Status        string
		AdapterConfig *string
		CompileStatus string
	}](ctx, `select id, uuid::text as uuid, adapter_key, name, status, adapter_config::text as adapter_config, compile_status
		from public.transport_bindings where device_profile_id = ? order by name`, profile)
	if err != nil {
		return web.Fail(err)
	}
	mappings, err := db.Select[struct {
		Binding          int64
		UUID             string
		ParameterUUID    string
		Direction        string
		TransportLocator string
		CodecConfig      *string
		TransformConfig  *string
	}](ctx, `select m.transport_binding_id as binding, m.uuid::text as uuid, p.uuid::text as parameter_uuid, m.direction,
			m.transport_locator::text as transport_locator, m.codec_config::text as codec_config, m.transform_config::text as transform_config
		from public.binding_parameter_mappings m join public.profile_parameters p on p.id = m.profile_parameter_id
		join public.transport_bindings b on b.id = m.transport_binding_id
		where b.device_profile_id = ? order by m.transport_binding_id, m.ctid`, profile)
	if err != nil {
		return web.Fail(err)
	}
	byBinding := map[int64]php.List{}
	for _, m := range mappings {
		row := php.NewObject()
		row.Set("uuid", m.UUID)
		row.Set("parameter_uuid", m.ParameterUUID)
		row.Set("direction", m.Direction)
		locator := m.TransportLocator
		row.Set("transport_locator", decoded(&locator))
		row.Set("codec_config", decoded(m.CodecConfig))
		row.Set("transform_config", decoded(m.TransformConfig))
		byBinding[m.Binding] = append(byBinding[m.Binding], row)
	}
	listed := php.List{}
	for _, b := range bindings {
		row := php.NewObject()
		row.Set("uuid", b.UUID)
		row.Set("adapter_key", b.AdapterKey)
		row.Set("name", b.Name)
		row.Set("status", b.Status)
		row.Set("adapter_config", decoded(b.AdapterConfig))
		row.Set("compile_status", b.CompileStatus)
		named := byBinding[b.ID]
		if named == nil {
			named = php.List{}
		}
		row.Set("parameter_mappings", named)
		listed = append(listed, row)
	}

	return web.JSON(dataOf(listed))
}

// Units answers GET /v1/units: the unit catalogue, which a browser may keep an hour.
func Units(r *web.Request) *web.Response {
	catalogue := units()
	all := php.NewObject()
	all.Set("quantities", catalogue.quantities)
	all.Set("units", catalogue.units)
	res := web.JSON(dataOf(all))
	res.Header.Set("Cache-Control", "max-age=3600, private")

	return res
}

// value writes a PHP value into an answer as json_encode does.
type value struct{ php.Value }

func (v value) MarshalJSON() ([]byte, error) { return php.Encode(v.Value), nil }

// dataOf is `['data' => $value]`.
func dataOf(v php.Value) value {
	answer := php.NewObject()
	answer.Set("data", v)

	return value{answer}
}

// decoded reads a json column as the `array` cast gives it: null where there is none.
func decoded(column *string) php.Value {
	if column == nil {
		return nil
	}
	found, _ := php.Decode([]byte(*column))

	return found
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// iso8601 is Carbon's toIso8601String in the application's time zone, UTC.
func iso8601(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

// serialized is a date cast as a model serializes it: UTC with microseconds.
func serialized(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// at is `$value[$key] ?? null` of an array.
func at(v php.Value, key string) php.Value {
	object, isObject := php.ObjectOf(v)
	if !isObject {
		return nil
	}

	return object.Values[key]
}

// listOf is the values of an array, in order; nothing for anything else.
func listOf(v php.Value) []php.Value {
	object, isObject := php.ObjectOf(v)
	if !isObject {
		return nil
	}
	values := make([]php.Value, 0, len(object.Keys))
	for _, key := range object.Keys {
		values = append(values, object.Values[key])
	}

	return values
}
