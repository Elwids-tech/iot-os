package devices

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// nodeTypesKey keeps the runtime's last node catalog, as `automation.dag.node-types`.
const nodeTypesKey = "automation.dag.node-types"

// cachedNodeTypes is the kept catalog and when it was kept.
type cachedNodeTypes struct {
	Data     string `json:"data"`
	CachedAt string `json:"cached_at"`
}

// AutomationNodeTypes answers GET /v1/organizations/{organization}/workflows/dag/node-types
// (DagController::registry): the node types the runtime supports. The catalog changes
// only with runtime releases, so while the runtime is starting the last copy answers,
// marked stale.
func AutomationNodeTypes(r *web.Request) *web.Response {
	if _, refused := workflowAllowed(r, authorization.WorkflowView); refused != nil {
		return refused
	}

	return respond(AutomationRegistry(r.Context()))
}

// respond is a request's answer from what a shared lookup returned.
func respond(answer *php.Object, refused *web.Response, err error) *web.Response {
	switch {
	case err != nil:
		return web.Fail(err)
	case refused != nil:
		return refused
	}

	return runtime.JSON(answer)
}

// AutomationRegistry is DagController::registry once the person may view automations:
// the runtime's node types, or while it is starting the last copy, marked stale.
func AutomationRegistry(ctx context.Context) (*php.Object, *web.Response, error) {
	types, refusedByRuntime, err := runtime.Get(ctx, "/internal/dag/node-types", nil)
	if err != nil {
		return nil, nil, err
	}
	if refusedByRuntime != nil {
		kept, found, err := cache.Get[cachedNodeTypes](ctx, nodeTypesKey)
		if err != nil {
			return nil, nil, err
		}
		if refusedByRuntime.Status != http.StatusServiceUnavailable || !found {
			return nil, refusedByRuntime, nil
		}
		catalog, _ := php.Decode([]byte(kept.Data))
		answer := data(catalog)
		answer.Set("meta", pairs("stale", true, "cached_at", kept.CachedAt))

		return answer, nil, nil
	}
	now := date.Now(ctx)
	// Cache::forever: kept until a later catalog replaces it.
	if err := cache.Put(ctx, nodeTypesKey, cachedNodeTypes{Data: string(php.Encode(types)), CachedAt: iso8601(&now).(string)}, 100*365*24*time.Hour); err != nil {
		return nil, nil, err
	}

	return data(types), nil, nil
}

// resourcesPerPage is DagController::resources' page size.
const resourcesPerPage = 25

// AutomationResources answers GET /v1/organizations/{organization}/workflows/dag/resources
// (DagController::resources): the configured devices an automation may bind, 25 a
// page, each with its applied configuration's mapped parameters. Asked for devices
// to control, only active, applied devices with a command point that reports its
// state, and only those points, each with the automatic value of an override point.
func AutomationResources(r *web.Request) *web.Response {
	if _, refused := workflowAllowed(r, authorization.WorkflowView); refused != nil {
		return refused
	}
	query := api.Query(r)
	fields := php.NewObject()
	for _, name := range []string{"search", "page", "controllable", "device_uuid"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return respond(AutomationResourceList(r.Context(), fields))
}

// AutomationResourceList is DagController::resources once the person may view
// automations, of the input as Laravel holds it: a query's text, or a tool's JSON.
func AutomationResourceList(ctx context.Context, fields *php.Object) (*php.Object, *web.Response, error) {
	in := access.In(ctx)
	if invalid := rules.Validate(fields, [][2]string{
		{"search", "sometimes|nullable|string|max:255"}, {"page", "sometimes|integer|min:1"},
		{"controllable", "sometimes|boolean"}, {"device_uuid", "sometimes|uuid"},
	}); invalid.Any() {
		return nil, invalid.Response(), nil
	}
	controllable := booleanInput(fields.Values["controllable"])
	if controllable {
		if refused := access.Authorize(ctx, authorization.DeviceCommand); refused != nil {
			return nil, refused, nil
		}
	}
	// `$r->integer('page', 1)`.
	page := int64(1)
	if value, sent := fields.Get("page"); sent && value != nil {
		page = rules.Whole(value)
	}

	where, args := []string{"d.organization_id = ?", "d.applied_configuration_uuid is not null"}, []any{in.OrganizationID}
	// `$r->filled()`: text that is not blank.
	if search, isText := fields.Values["search"].(string); isText && strings.TrimSpace(search) != "" {
		where, args = append(where, "d.name like ?"), append(args, "%"+search+"%")
	}
	if device, isText := fields.Values["device_uuid"].(string); isText && strings.TrimSpace(device) != "" {
		where, args = append(where, "d.uuid = cast(? as uuid)"), append(args, device)
	}
	if controllable {
		// Filtered before the page: the applied mapping, not just the profile, must command.
		where = append(where, `d.lifecycle = 'active' and d.deployment_status in ('applied', 'failed')`,
			`exists (select 1 from public.device_configurations c where c.device_id = d.id and c.uuid = d.applied_configuration_uuid
			   and exists (select 1 from jsonb_array_elements((c.definition->>'profile_canonical_json')::jsonb->'parameters') p,
			     jsonb_array_elements(c.definition->'mappings') m
			     where p->>'uuid' = m->>'parameter_uuid' and p->>'accepts_command' = 'true' and p->>'reports_state' = 'true' and coalesce(m->>'command_metric', '') <> ''))`)
	}
	condition := strings.Join(where, " and ")
	total, err := db.SelectOne[int64](ctx, `select count(*) from public.devices d where `+condition, args...)
	if err != nil {
		return nil, nil, err
	}
	devices, err := db.Select[struct {
		ID                       int64
		UUID                     string
		Name                     string
		AppliedConfigurationUUID string
		AppliedGeneration        *int64
		Definition               *string
	}](ctx, `select d.id, d.uuid::text as uuid, d.name, d.applied_configuration_uuid::text as applied_configuration_uuid, d.applied_generation,
		(select c.definition::text from public.device_configurations c where c.device_id = d.id and c.uuid = d.applied_configuration_uuid order by c.id limit 1) as definition
		from public.devices d where `+condition+` order by d.id limit ? offset ?`,
		append(args, resourcesPerPage, (page-1)*resourcesPerPage)...)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]int64, len(devices))
	for i, d := range devices {
		ids[i] = d.ID
	}
	polled, err := pollsOf(ctx, ids)
	if err != nil {
		return nil, nil, err
	}

	items := php.List{}
	for _, d := range devices {
		parameters := php.List{}
		if d.Definition != nil {
			definition, _ := php.Decode([]byte(*d.Definition))
			// `json_decode($c->definition['profile_canonical_json'], true)`: a configuration
			// without its profile is a server error, as in PHP.
			text, isText := at(definition, "profile_canonical_json").(string)
			if !isText {
				return nil, nil, fmt.Errorf("device %s: its applied configuration holds no profile", d.UUID)
			}
			profile, _ := php.Decode([]byte(text))
			mappings, _ := at(definition, "mappings").(php.List)
			overrides := map[string]overridePoint{}
			if controllable {
				if overrides, err = overridePoints(ctx, d.ID); err != nil {
					return nil, nil, err
				}
			}
			listed, _ := at(profile, "parameters").(php.List)
			for _, entry := range listed {
				parameter, isArray := php.ObjectOf(entry)
				if !isArray {
					continue
				}
				mapping := mappingOf(mappings, parameter.Values["uuid"])
				if mapping == nil || controllable && !(rules.Truthy(parameter.Values["accepts_command"]) && rules.Truthy(parameter.Values["reports_state"]) && rules.Truthy(at(mapping, "command_metric"))) {
					continue
				}
				key, _ := parameter.Values["key"].(string)
				if point, has := overrides[key]; has && controllable {
					withOverride := php.NewObject()
					for _, name := range parameter.Keys {
						withOverride.Set(name, parameter.Values[name])
					}
					withOverride.Set("override", pairs("automatic", point.Automatic))
					parameter = withOverride
				}
				parameters = append(parameters, parameter)
			}
		}
		var generation, poll php.Value
		if d.AppliedGeneration != nil {
			generation = php.Int(*d.AppliedGeneration)
		}
		if interval := polled[d.ID]; interval != nil {
			poll = php.Int(*interval)
		}
		items = append(items, pairs("device_uuid", d.UUID, "name", d.Name, "configuration_uuid", d.AppliedConfigurationUUID,
			"generation", generation, "poll_interval_seconds", poll, "parameters", parameters))
	}
	duration, err := db.SelectOne[*string](ctx, `select override_default_duration from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	var offered php.Value
	if duration != nil {
		offered = *duration
	}
	answer := data(items)
	answer.Set("meta", pairs("current_page", php.Int(page), "last_page", php.Int(max((total+resourcesPerPage-1)/resourcesPerPage, 1)),
		"total", php.Int(total), "override_default_duration", offered))

	return answer, nil, nil
}

// booleanInput is `$request->boolean()`: true for true, 1, and the texts "1", "true",
// "on" and "yes".
func booleanInput(value php.Value) bool {
	switch v := value.(type) {
	case bool:
		return v
	case php.Int:
		return v == 1
	case php.Float:
		return v == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// mappingOf is the first mapping of a parameter (`firstWhere('parameter_uuid', ...)`).
func mappingOf(mappings php.List, uuid php.Value) php.Value {
	for _, mapping := range mappings {
		if at(mapping, "parameter_uuid") == uuid {
			return mapping
		}
	}

	return nil
}

// pollsOf is the poll interval of the adapter behind each of the devices, through
// its open installation; nil where it does not poll.
func pollsOf(ctx context.Context, devices []int64) (map[int64]*int64, error) {
	polls := map[int64]*int64{}
	if len(devices) == 0 {
		return polls, nil
	}
	rows, err := db.Select[struct {
		DeviceID   int64
		Source     *string
		Definition *string
	}](ctx, `select i.device_id, a.source::text as source,
		       (select r.definition::text from public.device_adapter_revisions r where r.uuid = a.applied_revision_uuid limit 1) as definition
		  from public.device_installations i
		  join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		  join public.device_adapters a on a.id = c.device_adapter_id
		 where i.ended_at is null and i.device_id in (?) order by i.id`, db.In(devices))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		polls[row.DeviceID] = pollInterval(decoded(row.Definition), decoded(row.Source))
	}

	return polls, nil
}
