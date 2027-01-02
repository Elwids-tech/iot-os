// Package devices reads an organization's devices as the portal lists them
// (the PHP application's DeviceController::index, DeviceDirectory and DeviceView).
package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
)

// What the list filters on, as DeviceDirectory names them.
var (
	lifecycles = []string{"registered", "active", "deactivated", "archived", "current"}
	statuses   = []string{"online", "offline", "unseen", "unknown", "unconfigured", "updating", "failed", "deactivated", "archived", "offline_alert"}
	// sorts: `?sort=last_seen` ascending, `?sort=-last_seen` descending.
	sorts = map[string]string{"name": "name", "code": "code", "last_seen": "last_seen_at", "created": "created_at"}
)

// fresh is how recently the runtime must have heard of something for "online" to
// stand; older than this it is unknown.
const fresh = 20 * time.Second

// filters is the validated query of a list request.
type filters struct {
	search, lifecycle, profile, site, entity, gateway, tag, sort string
	// placed is "1" for devices with a place in the hierarchy, "0" for those without.
	placed string
	// presence is the agent tools' filter (DeviceDirectory::PRESENCE); lists use status.
	presence      string
	statuses      []string
	page, perPage int
}

// Index answers GET /v1/organizations/{organization}/devices.
func Index(r *web.Request) *web.Response {
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	in := access.In(r.Context())

	asked, invalid := read(api.Query(r))
	if invalid.Any() {
		return invalid.Response()
	}

	where, args, err := conditions(r.Context(), in.OrganizationID, asked)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	total, err := db.SelectOne[int](r.Context(), `select count(*) from public.devices d where `+where, args...)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	column, direction := sorts[strings.TrimPrefix(asked.sort, "-")], "asc"
	if strings.HasPrefix(asked.sort, "-") {
		direction = "desc"
	}
	order := `d.` + column + ` ` + direction + `, d.id asc`
	if column == "last_seen_at" {
		// Never-seen devices sort last either way; id breaks ties so pages never overlap.
		order = `case when d.last_seen_at is null then 1 else 0 end, ` + order
	}

	found, err := db.Select[row](r.Context(), `select `+columns+` from public.devices d where `+where+
		` order by `+order+` limit ? offset ?`, append(args, asked.perPage, (asked.page-1)*asked.perPage)...)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	data, err := views(r.Context(), in, found)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return web.JSON(struct {
		Data []Device `json:"data"`
		Meta meta     `json:"meta"`
	}{data, meta{CurrentPage: asked.page, LastPage: max((total+asked.perPage-1)/asked.perPage, 1), Total: total, Sort: asked.sort}})
}

type meta struct {
	CurrentPage int    `json:"current_page"`
	LastPage    int    `json:"last_page"`
	Total       int    `json:"total"`
	Sort        string `json:"sort"`
}

// read validates the query as the PHP controller's rules do, in their order.
func read(query api.Input) (filters, *api.Invalid) {
	asked := filters{sort: "name", page: 1, perPage: 25}
	invalid := &api.Invalid{}

	text := func(field, label string, most int) string {
		value, present := query[field]
		if !present || value == nil {
			return ""
		}
		typed, isText := value.(string)
		switch {
		case !isText:
			invalid.Add(field, "The "+label+" field must be a string.")
		case utf8.RuneCountInString(typed) > most:
			invalid.Add(field, fmt.Sprintf("The %s field must not be greater than %d characters.", label, most))
		}

		return typed
	}
	among := func(field, label string, allowed []string) string {
		value, present := query[field]
		if !present || value == nil {
			return ""
		}
		typed, isText := value.(string)
		if !isText || !slices.Contains(allowed, typed) {
			invalid.Add(field, "The selected "+label+" is invalid.")
		}

		return typed
	}
	uuid := func(field, label string) string {
		value, present := query[field]
		if !present || value == nil {
			return ""
		}
		typed, isText := value.(string)
		if !isText || !api.IsUUID(typed) {
			invalid.Add(field, "The "+label+" field must be a valid UUID.")
		}

		return typed
	}
	whole := func(field, label string, least, most, otherwise int) int {
		value, present := query[field]
		if !present {
			return otherwise
		}
		typed, isText := value.(string)
		number, err := strconv.Atoi(typed)
		switch {
		case !isText || err != nil || !api.IsInteger(typed):
			invalid.Add(field, "The "+label+" field must be an integer.")
			// Nothing at all is also less than the least; a list or a word is measured by
			// its length, which is never too short here.
			if value == nil {
				invalid.Add(field, fmt.Sprintf("The %s field must be at least %d.", label, least))
			}

			return otherwise
		case number < least:
			invalid.Add(field, fmt.Sprintf("The %s field must be at least %d.", label, least))
		case most > 0 && number > most:
			invalid.Add(field, fmt.Sprintf("The %s field must not be greater than %d.", label, most))
		}

		return number
	}

	asked.search = text("search", "search", 255)
	asked.lifecycle = among("lifecycle", "lifecycle", lifecycles)
	if value, present := query["status"]; present && value != nil {
		listed, isList := value.([]any)
		if !isList {
			invalid.Add("status", "The status field must be an array.")
		}
		for i, status := range listed {
			typed, isText := status.(string)
			if !isText || !slices.Contains(statuses, typed) {
				invalid.Add(fmt.Sprintf("status.%d", i), fmt.Sprintf("The selected status.%d is invalid.", i))
			}
			asked.statuses = append(asked.statuses, typed)
		}
	}
	asked.profile = uuid("profile_uuid", "profile uuid")
	asked.site = uuid("site_uuid", "site uuid")
	asked.entity = uuid("entity_uuid", "entity uuid")
	asked.placed = among("placed", "placed", []string{"0", "1"})
	asked.gateway = uuid("gateway_uuid", "gateway uuid")
	asked.tag = text("tag", "tag", 32)
	allowed := make([]string, 0, 2*len(sorts))
	for name := range sorts {
		allowed = append(allowed, name, "-"+name)
	}
	if sort := among("sort", "sort", allowed); sort != "" {
		asked.sort = sort
	}
	asked.page = whole("page", "page", 1, 0, 1)
	asked.perPage = whole("per_page", "per page", 1, 100, 25)

	return asked, invalid
}

// The open offline alerts (spec 018) that list a device: `extra` narrows the kinds.
func openAlert(extra string) string {
	return `exists (select 1 from public.automation_alerts alert
		  join public.automation_alert_devices listed on listed.automation_alert_id = alert.id
		 where listed.device_id = d.id and alert.kind in ('device_offline', 'gateway_offline', 'connection_lost')
		   and alert.cleared_at is null` + extra + `)`
}

// conditions is DeviceDirectory::query: the WHERE of the list and its arguments.
func conditions(ctx context.Context, organization int64, asked filters) (string, []any, error) {
	where, args := []string{`d.organization_id = ?`}, []any{organization}
	and := func(condition string, more ...any) {
		where = append(where, condition)
		args = append(args, more...)
	}

	if asked.site != "" {
		and(`exists (select 1 from public.entities site where site.id = d.site_id and site.uuid = ? and site.archived_at is null
			and site.entity_type_id in (select id from public.entity_types where key = 'site'))`, asked.site)
	}
	if asked.entity != "" {
		// Devices in an entity's coverage: its branch and its current members' (spec 009, FR-016).
		entity, err := db.Select[int64](ctx,
			`select id from public.entities where organization_id = ? and uuid = ? order by id limit 1`, organization, asked.entity)
		switch {
		case err != nil:
			return "", nil, err
		case len(entity) == 0:
			and(`1 = 0`)
		default:
			const coverage = `(select descendant_id from public.entity_closure where ancestor_id = ?
				union select branch.descendant_id from public.entity_closure branch
				  join public.entity_memberships membership on membership.member_id = branch.ancestor_id
				 where membership.group_id = ? and membership.ended_at is null)`
			and(`d.id in (select id from public.devices where organization_id = ? and entity_id in `+coverage+`
				union select device_id from public.parameter_placements where ended_at is null and entity_id in `+coverage+`)`,
				organization, entity[0], entity[0], entity[0], entity[0])
		}
	}
	switch asked.placed {
	case "1":
		and(`d.entity_id is not null`)
	case "0":
		and(`d.entity_id is null`)
	}
	if asked.gateway != "" {
		// Devices reach a gateway through the source they were configured from.
		and(`exists (select 1 from public.device_discovery_candidates source
			  join public.sparkplug_gateways gateway on gateway.id = source.sparkplug_gateway_id
			 where source.id = d.device_discovery_candidate_id and gateway.organization_id = ? and gateway.uuid = ?)`, organization, asked.gateway)
	}
	if asked.tag != "" {
		tag, _ := json.Marshal(strings.TrimSpace(asked.tag))
		and(`(d.tags)::jsonb @> ?::jsonb`, string(tag))
	}
	if asked.search != "" {
		like := "%" + strings.ToLower(asked.search) + "%"
		and(`(lower(d.name) like ? or lower(d.code) like ?)`, like, like)
	}
	switch asked.lifecycle {
	case "":
	case "current":
		and(`d.lifecycle != 'archived'`)
	default:
		and(`d.lifecycle = ?`, asked.lifecycle)
	}
	if asked.profile != "" {
		// A device's profile is its applied configuration's, or the last applied one while inactive.
		const of = `exists (select 1 from public.device_configurations configuration
			  join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
			  join public.device_profiles profile on profile.id = artifact.device_profile_id
			 where configuration.uuid = d.%s and profile.uuid = ? and profile.deleted_at is null)`
		and(`(`+fmt.Sprintf(of, "applied_configuration_uuid")+` or (d.applied_configuration_uuid is null and `+
			fmt.Sprintf(of, "last_applied_configuration_uuid")+`))`, asked.profile, asked.profile)
	}
	if asked.presence != "" {
		condition, more := presence(asked.presence, date.Now(ctx))
		and(condition, more...)
	}
	if len(asked.statuses) > 0 {
		any := make([]string, len(asked.statuses))
		for i, name := range asked.statuses {
			condition, more := status(name, date.Now(ctx).Add(-fresh))
			any[i] = "(" + condition + ")"
			args = append(args, more...)
		}
		where = append(where, "("+strings.Join(any, " or ")+")")
	}

	return strings.Join(where, " and "), args, nil
}

// presence is DeviceDirectory::presence, the presence DeviceView reports: "online"
// older than 20 seconds of runtime silence is unknown, an open offline alert overrides
// it, and "quiet" is online with nothing seen for an hour.
func presence(name string, now time.Time) (string, []any) {
	offline := openAlert(` and alert.kind in ('device_offline', 'gateway_offline')`)
	lost := openAlert(` and alert.kind = 'connection_lost'`)
	online := `d.presence = 'online' and d.runtime_seen_at >= ? and not ` + openAlert("")
	switch name {
	case "online":
		return online, []any{now.Add(-fresh)}
	case "quiet":
		return online + ` and (d.last_seen_at is null or d.last_seen_at < ?)`, []any{now.Add(-fresh), now.Add(-time.Hour)}
	case "unknown":
		return `not (` + offline + `) and (d.presence = 'unknown' or ` + lost +
			` or (d.presence = 'online' and (d.runtime_seen_at is null or d.runtime_seen_at < ?)))`, []any{now.Add(-fresh)}
	case "offline":
		return `(d.presence = 'offline' or ` + offline + `)`, nil
	default:
		return `d.presence = ?`, []any{name}
	}
}

// status is the list's one status, with the portal's precedence: archived, a failed
// or pending configuration, deactivated, never configured, then the connection.
func status(name string, since time.Time) (string, []any) {
	const unarchived = `d.lifecycle != 'archived'`
	const settled = unarchived + ` and d.deployment_status not in ('failed', 'pending')`
	const active = settled + ` and d.lifecycle = 'active'`
	// An open offline alert overrides the reported presence, as the row shows it (spec 018, D14).
	offline := openAlert(` and alert.kind in ('device_offline', 'gateway_offline')`)
	lost := openAlert(` and alert.kind = 'connection_lost'`)

	switch name {
	case "archived":
		return `d.lifecycle = 'archived'`, nil
	case "failed":
		return unarchived + ` and d.deployment_status = 'failed'`, nil
	case "updating":
		return unarchived + ` and d.deployment_status = 'pending'`, nil
	case "deactivated":
		return settled + ` and d.lifecycle = 'deactivated'`, nil
	case "unconfigured":
		return settled + ` and d.lifecycle = 'registered'`, nil
	case "offline_alert":
		return active + ` and ` + openAlert(""), nil
	case "online":
		return active + ` and d.presence = 'online' and d.runtime_seen_at >= ? and not ` + openAlert(""), []any{since}
	case "unknown":
		return active + ` and not (` + offline + `) and (d.presence = 'unknown' or ` + lost +
			` or (d.presence = 'online' and (d.runtime_seen_at is null or d.runtime_seen_at < ?)))`, []any{since}
	case "offline":
		return active + ` and (d.presence = 'offline' or ` + offline + `)`, nil
	default:
		return active + ` and d.presence = ?`, []any{name}
	}
}
