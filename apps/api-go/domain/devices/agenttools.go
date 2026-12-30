package devices

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The device and alert reads of the agent tools (spec 004 D8, app/Domain/Agents/Mcp/Tools):
// what each answers as `data`, its page and the records it touched. The tools' runner,
// envelope and activity log are in domain/agents.

// AgentResult is what a tool's run returns: its data, its page and its targets.
type AgentResult struct {
	Data    *php.Object
	Page    *php.Object
	Targets []string
}

// AgentRefusal is why a tool's run stopped: invalid input, something the person may
// not see, or an HTTP refusal (Status, with its Message) from what the tool asked.
type AgentRefusal struct {
	Invalid  *api.Invalid
	NotFound bool
	Denied   bool
	Status   int
	// Code says more than the Status: too_many or too_slow.
	Code    string
	Message string
	// Details name what is wrong, by field, of a refusal with a Status.
	Details *php.Object
}

func pairs(values ...php.Value) *php.Object {
	object := php.NewObject()
	for i := 0; i+1 < len(values); i += 2 {
		object.Set(values[i].(string), values[i+1])
	}

	return object
}

// phpOf is a value as its JSON reads back, keys in their order.
func phpOf(value any) php.Value {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	decoded, _ := php.Decode(encoded)

	return decoded
}

// portal is PortalUrls::organization.
func portal(portalURL string, in *access.Context, path string) string {
	address := strings.TrimRight(portalURL, "/") + "/organizations/" + in.OrganizationUUID
	if path != "" {
		address += "/" + strings.TrimLeft(path, "/")
	}

	return address
}

// paging is a tool's `cursor` and `limit`: a page number of text and at most 50 a page.
func paging(arguments *php.Object) (page, limit int) {
	page, limit = 1, 20
	if cursor, ok := arguments.Values["cursor"]; ok && cursor != nil {
		page, _ = strconv.Atoi(rules.String(cursor))
	}
	if asked, ok := arguments.Values["limit"]; ok && asked != nil {
		limit = int(rules.Whole(asked))
	}

	return page, limit
}

// pageOf is the page a tool answers: the next cursor while there are more.
func pageOf(page, limit, total int) *php.Object {
	var next php.Value
	if page < max((total+limit-1)/limit, 1) {
		next = strconv.Itoa(page + 1)
	}

	return pairs("next", next, "total", php.Int(total))
}

var deviceLifecycles = []string{"registered", "active", "deactivated", "archived"}

// AgentFindDevices is FindDevices::run.
func AgentFindDevices(ctx context.Context, in *access.Context, portalURL string, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{
		{"search", "nullable|string|max:255"}, {"site_uuid", "nullable|uuid"}, {"entity_uuid", "nullable|uuid"},
		{"tag", "nullable|string|max:32"}, {"profile_uuid", "nullable|uuid"},
		{"lifecycle", "nullable|in:" + strings.Join(deviceLifecycles, ",")},
		{"presence", "nullable|in:online,offline,unknown,unseen,quiet"},
		{"cursor", "nullable|string|max:20|regex:/^[1-9][0-9]*$/"}, {"limit", "nullable|integer|min:1|max:50"},
	}); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	text := func(name string) string {
		if value, ok := arguments.Values[name]; ok && value != nil {
			return rules.String(value)
		}

		return ""
	}
	asked := filters{search: text("search"), site: text("site_uuid"), entity: text("entity_uuid"), tag: text("tag"),
		profile: text("profile_uuid"), lifecycle: text("lifecycle"), presence: text("presence")}
	page, limit := paging(arguments)
	where, args, err := conditions(ctx, in.OrganizationID, asked)
	if err != nil {
		return nil, nil, err
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.devices d where `+where, args...)
	if err != nil {
		return nil, nil, err
	}
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where `+where+` order by d.name, d.id limit ? offset ?`,
		append(args, limit, (page-1)*limit)...)
	if err != nil {
		return nil, nil, err
	}
	views, err := views(ctx, in, found)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	targets := []string{}
	for i, view := range views {
		var site php.Value
		if view.Site != nil {
			site = pairs("uuid", view.Site.UUID, "name", view.Site.Name)
		}
		var profile php.Value
		if view.Profile != nil {
			profile = phpOf(view.Profile)
		}
		var at php.Value
		if view.Entity != nil && in.Can(deviceEntityView) {
			at = pairs("uuid", view.Entity.UUID, "name", view.Entity.Name, "path", view.Entity.Path)
		}
		listed = append(listed, pairs("uuid", view.UUID, "code", view.Code, "name", view.Name, "lifecycle", view.Lifecycle,
			"presence", view.Presence, "last_seen_at", iso8601(found[i].LastSeenAt), "deployment_status", view.DeploymentStatus,
			"profile", profile, "site", site, "place", at, "tags", phpOf(view.Tags), "portal_url", portal(portalURL, in, "devices/"+view.UUID)))
		targets = append(targets, view.UUID)
	}

	return &AgentResult{Data: pairs("devices", listed), Page: pageOf(page, limit, total), Targets: targets}, nil, nil
}

var alertConditionsAllowed = []string{"active", "cleared"}

// AgentListAlerts is ListAlerts::run.
func AgentListAlerts(ctx context.Context, in *access.Context, portalURL string, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{
		{"condition", "nullable|in:" + strings.Join(alertConditionsAllowed, ",")}, {"kind", "nullable|in:" + strings.Join(alertKinds, ",")},
		{"device_uuid", "nullable|uuid"}, {"site_uuid", "nullable|uuid"}, {"entity_uuid", "nullable|uuid"}, {"workflow_uuid", "nullable|uuid"},
		{"raised_from", "nullable|date"}, {"raised_to", "nullable|date"},
		{"cursor", "nullable|string|max:20|regex:/^[1-9][0-9]*$/"}, {"limit", "nullable|integer|min:1|max:50"},
	}); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	text := func(name string) string {
		if value, ok := arguments.Values[name]; ok && value != nil {
			return rules.String(value)
		}

		return ""
	}
	filter := alertFilter{condition: "active", device: text("device_uuid"), site: text("site_uuid"), entity: text("entity_uuid"), workflow: text("workflow_uuid")}
	if condition := text("condition"); condition != "" {
		filter.condition = condition
	}
	if kind := text("kind"); kind != "" {
		filter.kinds = []string{kind}
	}
	for field, at := range map[string]*time.Time{"raised_from": &filter.from, "raised_to": &filter.to} {
		if asked := text(field); asked != "" {
			read, valid := rules.ParseTime(asked)
			if !valid {
				return nil, refusedField(field, "Send a time as ISO 8601."), nil
			}
			*at = read
			// Those raised in a period, whether they are over or not.
			if text("condition") == "" {
				filter.condition = ""
			}
		}
	}
	page, limit := paging(arguments)
	where, args, err := alertConditions(ctx, in.OrganizationID, filter)
	if err != nil {
		return nil, nil, err
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.automation_alerts a where `+where, args...)
	if err != nil {
		return nil, nil, err
	}
	ids, err := db.Select[int64](ctx, `select a.id from public.automation_alerts a where `+where+` order by a.id desc limit ? offset ?`,
		append(args, limit, (page-1)*limit)...)
	if err != nil {
		return nil, nil, err
	}
	found, err := loadAlerts(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	views, err := alertViews(ctx, in.OrganizationID, found)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	targets := []string{}
	for _, alert := range views {
		workflow := alert.Kind == "workflow"
		var flow, threshold, devices php.Value
		if alert.WorkflowUUID != nil {
			flow = pairs("uuid", *alert.WorkflowUUID, "name", optional(alert.WorkflowName))
		}
		if !workflow {
			threshold = pairs("offline_after_seconds", phpOf(alert.ThresholdSeconds), "automatic", phpOf(alert.ThresholdAutomatic))
			devices = pairs("listed", phpOf(alert.Devices), "total", php.Int(alert.DevicesTotal))
		}
		var subject php.Value
		if alert.Subject != nil {
			subject = phpOf(alert.Subject)
		}
		listed = append(listed, pairs("uuid", alert.UUID, "kind", alert.Kind, "severity", alert.Severity, "episode", php.Int(alert.Episode),
			"condition", alert.Condition, "activated_at", optional(alert.ActivatedAt), "cleared_at", optional(alert.ClearedAt),
			"acknowledged_at", optional(alert.AcknowledgedAt), "device", pairs("uuid", optional(alert.DeviceUUID), "name", optional(alert.DeviceName)),
			"workflow", flow, "subject", subject, "cause", optional(alert.Cause), "offline_since", optional(alert.OfflineSince),
			"last_seen_at", optional(alert.LastSeenAt), "threshold", threshold, "stopped_reason", optional(alert.StoppedReason),
			"devices", devices, "portal_url", portal(portalURL, in, "alerts/"+alert.UUID)))
		if alert.DeviceUUID != nil && *alert.DeviceUUID != "" {
			targets = append(targets, *alert.DeviceUUID)
		}
	}

	return &AgentResult{Data: pairs("alerts", listed), Page: pageOf(page, limit, total), Targets: targets}, nil, nil
}

// AgentListSites is ListSites::run.
func AgentListSites(ctx context.Context, in *access.Context, portalURL, organizationTimezone string, timezoneSet bool) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	sites, err := db.Select[struct {
		UUID         string
		Name         string
		Timezone     *string
		DevicesCount int64
	}](ctx, `select e.uuid::text as uuid, e.name, e.timezone, (select count(*) from public.devices where site_id = e.id) as devices_count
		from public.entities e where e.organization_id = ? and e.archived_at is null
		  and e.entity_type_id in (select id from public.entity_types where key = 'site')
		order by e.name limit 200`, in.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	for _, site := range sites {
		listed = append(listed, pairs("uuid", site.UUID, "name", site.Name, "timezone", optional(site.Timezone),
			"devices_count", php.Int(site.DevicesCount), "portal_url", portal(portalURL, in, "sites")))
	}
	var zone php.Value
	if timezoneSet {
		zone = organizationTimezone
	}

	return &AgentResult{Data: pairs("organization_timezone", zone, "sites", listed)}, nil, nil
}
