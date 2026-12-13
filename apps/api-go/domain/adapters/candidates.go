package adapters

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/php"
)

// sourceNames is AdapterService::sourceNames: each equipment of an OPC UA map by the
// name a person reads, its display name or the last segment of its path, with as many
// parent segments as tell two equal names apart. Other sources name none.
func sourceNames(a *adapterRow) map[string]string {
	names := map[string]string{}
	if a.sourceType() != "opcua" {
		return names
	}
	type path struct {
		display string
		parents []string
	}
	var ids []string
	paths := map[string]path{}
	for _, equipment := range list(get(get(a.source(), "point_map"), "equipment")) {
		id := phpString(get(equipment, "source_id"))
		var segments []string
		for _, segment := range strings.Split(id, "/") {
			if segment != "" {
				segments = append(segments, segment)
			}
		}
		display := phpString(get(equipment, "display_name"))
		if display == "" {
			display = id
			if len(segments) > 0 && segments[len(segments)-1] != "0" {
				display = segments[len(segments)-1]
			}
		}
		var parents []string
		if len(segments) > 0 {
			parents = segments[:len(segments)-1]
		}
		if _, seen := paths[id]; !seen {
			ids = append(ids, id)
		}
		paths[id] = path{display, parents}
	}
	depth := map[string]int{}
	for {
		counts := map[string]int{}
		for _, id := range ids {
			p := paths[id]
			names[id] = strings.Join(append(append([]string{}, p.parents[len(p.parents)-depth[id]:]...), p.display), " / ")
			counts[names[id]]++
		}
		changed := false
		for _, id := range ids {
			if counts[names[id]] > 1 && depth[id] < len(paths[id].parents) {
				depth[id]++
				changed = true
			}
		}
		if !changed {
			return names
		}
	}
}

// candidateRow is a source an adapter discovered, with the device it is active on.
type candidateRow struct {
	ID                int64
	UUID              string
	SourceDeviceID    string
	SparkplugDeviceID string
	Preview           *string
	Status            string
	LastSeenAt        *time.Time
	InstallationUUID  *string
	DeviceID          *int64
	DeviceOrg         *int64
}

const candidateColumns = `c.id, c.uuid::text as uuid, c.source_device_id, c.sparkplug_device_id, c.preview::text as preview, c.status, c.last_seen_at,
	i.uuid::text as installation_uuid, d.id as device_id, d.organization_id as device_org`

const candidateJoins = ` from public.device_adapter_candidates c
	left join lateral (select uuid, device_id from public.device_installations
		where device_adapter_candidate_id = c.id and ended_at is null order by id limit 1) i on true
	left join public.devices d on d.id = i.device_id`

// Candidates answers GET .../device-adapters/{adapter}/candidates: the sources the data
// source has seen, newest first, each with the device it is active on. A source in use
// in another organization names that organization and nothing of its device (spec 031).
func Candidates(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceView); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	limit := 100
	if adapter.sourceType() == "opcua" {
		limit = 1000
	}
	rows, err := db.Select[candidateRow](r.Context(), `select `+candidateColumns+candidateJoins+`
		where c.device_adapter_id = ? order by c.last_seen_at desc, c.id desc limit ?`, adapter.ID, limit)
	if err != nil {
		return failed(err)
	}
	var mine []int64
	elsewhere := map[int64]string{}
	for _, row := range rows {
		switch {
		case row.DeviceID == nil:
		case *row.DeviceOrg == adapter.OrganizationID:
			mine = append(mine, *row.DeviceID)
		default:
			name, err := db.SelectOne[*string](r.Context(), `select name from public.organizations where id = ?`, *row.DeviceOrg)
			if err != nil {
				return failed(err)
			}
			elsewhere[*row.DeviceID] = ""
			if name != nil {
				elsewhere[*row.DeviceID] = *name
			}
		}
	}
	shown, err := devices.Shown(r.Context(), access.In(r.Context()), mine)
	if err != nil {
		return failed(err)
	}
	names := sourceNames(adapter)
	out := make([]candidateView, 0, len(rows))
	for _, row := range rows {
		name, named := names[row.SourceDeviceID]
		if !named {
			name = row.SourceDeviceID
		}
		view := candidateView{UUID: row.UUID, SourceDeviceID: row.SourceDeviceID, Preview: raw(decoded(row.Preview)), Status: row.Status, Name: name}
		if stamp := stampOrNull(row.LastSeenAt); stamp != nil {
			text := stamp.(string)
			view.LastSeenAt = &text
		}
		if row.DeviceID != nil {
			if organization, isElsewhere := elsewhere[*row.DeviceID]; isElsewhere {
				view.InUseIn = &devices.InUseIn{OrganizationName: organization}
				out = append(out, view)

				continue
			}
			device := shown[*row.DeviceID]
			view.Device = &device
		}
		view.InstallationUUID = row.InstallationUUID
		out = append(out, view)
	}

	return web.JSON(struct {
		Data []candidateView `json:"data"`
	}{out})
}

// candidateView is a source as the candidate list shows it.
type candidateView struct {
	UUID             string           `json:"uuid"`
	SourceDeviceID   string           `json:"source_device_id"`
	Preview          json.RawMessage  `json:"preview"`
	Status           string           `json:"status"`
	LastSeenAt       *string          `json:"last_seen_at"`
	Name             string           `json:"name"`
	InstallationUUID *string          `json:"installation_uuid"`
	Device           *devices.Device  `json:"device"`
	InUseIn          *devices.InUseIn `json:"in_use_in"`
}

// LastReport answers GET .../device-adapters/{adapter}/candidates/{candidate}/last-report:
// what activating the source would keep, if whoever activates it chooses to. The
// readings of the adapter's profile it last reported, inside the organization's
// retention, each with the time the source observed it.
func LastReport(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	candidate := access.In(r.Context()).BoundAt("candidate")
	found, err := db.Select[struct {
		AdapterID         int64
		SparkplugDeviceID string
		Preview           *string
		LastSeenAt        *time.Time
	}](r.Context(), `select device_adapter_id as adapter_id, sparkplug_device_id, preview::text as preview, last_seen_at
		from public.device_adapter_candidates where id = ?`, candidate.ID)
	if err != nil {
		return failed(err)
	}
	if len(found) == 0 || found[0].AdapterID != adapter.ID {
		return failed(&answer{status: http.StatusNotFound, message: ""})
	}
	var birth php.Value
	if adapter.GatewayID != nil {
		metrics, err := db.Select[*string](r.Context(), `select metrics::text from public.device_discovery_candidates
			where sparkplug_gateway_id = ? and source_device_id = ? order by id limit 1`, *adapter.GatewayID, found[0].SparkplugDeviceID)
		if err != nil {
			return failed(err)
		}
		if len(metrics) > 0 {
			birth = decoded(metrics[0])
		}
	}
	reported, err := devices.LastReport(r.Context(), birth, found[0].Preview, found[0].LastSeenAt, adapter.OrganizationID)
	if err != nil {
		return failed(err)
	}
	byName := map[string]devices.Reported{}
	for _, metric := range reported {
		byName[metric.Name] = metric
	}
	definition, err := db.SelectOne[*string](r.Context(), `select definition::text from public.device_profile_artifacts where id = ?`, adapter.ArtifactID)
	if err != nil {
		return failed(err)
	}
	readings := php.List{}
	var newest php.Value
	for _, parameter := range list(get(decoded(definition), "parameters")) {
		key := phpString(get(parameter, "key"))
		metric, known := byName[key]
		if !truthy(get(parameter, "reports_state")) || phpString(get(parameter, "kind")) == "derived" || !known || metric.Value == nil {
			continue
		}
		reading := php.NewObject()
		reading.Set("key", get(parameter, "key"))
		label := get(parameter, "label")
		if label == nil {
			label = get(parameter, "key")
		}
		reading.Set("label", label)
		reading.Set("unit", get(parameter, "unit"))
		reading.Set("value", metric.Value)
		observed := metric.At.UTC().Format("2006-01-02T15:04:05-07:00")
		reading.Set("observed_at", observed)
		if newest == nil || observed > newest.(string) {
			newest = observed
		}
		readings = append(readings, reading)
	}
	view := php.NewObject()
	view.Set("observed_at", newest)
	view.Set("readings", readings)

	return data(view)
}
