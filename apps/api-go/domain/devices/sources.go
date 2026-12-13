package devices

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/support/api"
)

// The gateways and discovered sources DeviceView writes: for a device's source, and for
// the discovery directory (DeviceView::gateway and DeviceView::candidate).

// physicalRow is the physical source behind a source an adapter's gateway reported.
type physicalRow struct {
	DeviceAdapterID   int64
	SparkplugDeviceID string
	UUID              string
	SourceDeviceID    string
}

// setupRow is a device whose guided setup targets a gateway's source.
type setupRow struct {
	SparkplugGatewayID int64
	SourceDeviceID     string
	UUID               string
}

// gatewaySet is what the views of some gateways are written from, read a table at a time.
type gatewaySet struct {
	gateways   map[int64]gatewayRow
	publishers map[int64]adapterRow
	alerts     map[int64]alertRow
	physicals  []physicalRow
}

const adapterColumns = `adapter.id, adapter.uuid::text as uuid, adapter.name, adapter.status, adapter.organization_id,
	adapter.sparkplug_gateway_id`

const gatewayColumns = `gateway.id, gateway.uuid::text as uuid, gateway.organization_id, gateway.name, gateway.edge_node_id,
	gateway.presence, gateway.last_seen_at, gateway.runtime_seen_at, connection.uuid::text as connection_uuid, connection.group_id,
	(select count(*) from public.device_discovery_candidates source where source.sparkplug_gateway_id = gateway.id) as sources`

const gatewayTables = ` from public.sparkplug_gateways gateway
	join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id`

// loadGateways reads the gateways with the adapter each publishes for, its open Gateway
// offline alert and the physical sources behind its adapter.
func loadGateways(ctx context.Context, ids []int64) (*gatewaySet, error) {
	gateways, err := first[gatewayRow](ctx, `select `+gatewayColumns+gatewayTables+` where gateway.id in (?)`, ids, func(g gatewayRow) int64 { return g.ID })
	if err != nil {
		return nil, err
	}

	return withGateways(ctx, gateways)
}

// withGateways reads what the views of gateways already read need besides.
func withGateways(ctx context.Context, gateways map[int64]gatewayRow) (*gatewaySet, error) {
	ids := make([]int64, 0, len(gateways))
	for id := range gateways {
		ids = append(ids, id)
	}
	// The device adapter each gateway publishes for.
	publishers, err := first[adapterRow](ctx, `select adapter.sparkplug_gateway_id as owner, `+adapterColumns+`
		from public.device_adapters adapter where adapter.sparkplug_gateway_id in (?) order by adapter.id`, ids,
		func(a adapterRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}
	// The open Gateway offline alert of each gateway, its own organization's.
	alerts, err := first[alertRow](ctx, `select alert.subject_gateway_id as owner, `+alertColumns+`
		where alert.subject_gateway_id in (?) and alert.kind = 'gateway_offline' and alert.cleared_at is null
		  and subject_gateway.organization_id = alert.organization_id
		order by alert.id desc`, ids, func(a alertRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}
	var adapterIDs []int64
	for _, adapter := range publishers {
		adapterIDs = append(adapterIDs, adapter.ID)
	}
	physicals, err := db.Select[physicalRow](ctx, `select device_adapter_id, sparkplug_device_id, uuid::text as uuid, source_device_id
		from public.device_adapter_candidates where device_adapter_id in (?) order by id`, many(adapterIDs))
	if err != nil {
		return nil, err
	}

	return &gatewaySet{gateways: gateways, publishers: publishers, alerts: alerts, physicals: physicals}, nil
}

// publisher is the device adapter a gateway publishes for, which people see in its
// place. Only gateways of an adapters connection have one.
func (s *gatewaySet) publisher(gateway gatewayRow) (adapterRow, bool) {
	if !strings.HasPrefix(gateway.GroupID, "adapters-") {
		return adapterRow{}, false
	}
	adapter, found := s.publishers[gateway.ID]

	return adapter, found
}

// view is DeviceView::gateway.
func (s *gatewaySet) view(gateway gatewayRow, now time.Time) *Gateway {
	shown := &Gateway{UUID: gateway.UUID, Name: gateway.Name, EdgeNodeID: gateway.EdgeNodeID, Presence: gateway.Presence,
		LastSeenAt: api.StampOrNull(gateway.LastSeenAt), ConnectionUUID: gateway.ConnectionUUID, GroupID: gateway.GroupID,
		SourcesCount: gateway.Sources}
	if gateway.Presence == "online" && !gateway.online(now) {
		shown.Presence = "unknown"
	}
	if open, alerted := s.alerts[gateway.ID]; alerted {
		shown.OfflineAlert = open.view()
	}
	if adapter, publishes := s.publisher(gateway); publishes {
		shown.Adapter = &Named{UUID: adapter.UUID, Name: adapter.Name}
	}

	return shown
}

// loadClaims reads the device that holds each source, and the devices whose guided
// setup targets a source of the gateways.
func loadClaims(ctx context.Context, sourceUUIDs []string, gatewayIDs []int64) (map[string]held, []setupRow, error) {
	holders, err := firstBy[held, string](ctx, `select uuid::text as uuid, organization_id, reserved_source_uuid::text as reserved_source_uuid
		from public.devices where reserved_source_uuid in (?) order by id`, sourceUUIDs, func(h held) string { return h.ReservedSourceUUID })
	if err != nil {
		return nil, nil, err
	}
	settingUp, err := db.Select[setupRow](ctx, `select onboarding.sparkplug_gateway_id, onboarding.source_device_id, device.uuid::text as uuid
		from public.device_onboardings onboarding
		join public.devices device on device.id = onboarding.device_id
		where device.lifecycle != 'archived' and onboarding.source_device_id is not null and onboarding.sparkplug_gateway_id in (?)
		order by onboarding.id`, many(gatewayIDs))
	if err != nil {
		return nil, nil, err
	}

	return holders, settingUp, nil
}

// candidate is DeviceView::candidate. Its pipe owner sees, for a source in use in
// another organization, that organization's name only; a hosted device sees its
// source's metrics and birth revision, never the gateway or adapter behind it.
func (s *gatewaySet) candidate(source sourceRow, hosted bool, holders map[string]held, settingUp []setupRow, name func(int64) string, now time.Time) *Candidate {
	candidate := &Candidate{UUID: source.UUID, SourceDeviceID: source.SourceDeviceID, Status: source.Status, Presence: source.Presence,
		SessionID: source.SessionID, BirthRevision: source.BirthRevision, Metrics: json.RawMessage(source.Metrics),
		LastSeenAt: api.StampOrNull(source.LastSeenAt)}
	holder, assigned := holders[source.UUID]
	if hosted {
		candidate.SessionID = nil
		if assigned {
			candidate.AssignedDeviceUUID = &holder.UUID
		}

		return candidate
	}
	elsewhere := assigned && holder.OrganizationID != source.OrganizationID
	switch {
	case elsewhere:
		candidate.InUseIn = &InUseIn{OrganizationName: name(holder.OrganizationID)}
	case assigned:
		candidate.AssignedDeviceUUID = &holder.UUID
	default:
		for _, onboarding := range settingUp {
			if onboarding.SparkplugGatewayID == source.SparkplugGatewayID && onboarding.SourceDeviceID == source.SourceDeviceID {
				candidate.SetupDeviceUUID = text(onboarding.UUID)

				break
			}
		}
	}
	gateway, found := s.gateways[source.SparkplugGatewayID]
	if !found {
		return candidate
	}
	candidate.Gateway = s.view(gateway, now)
	if adapter, publishes := s.publisher(gateway); publishes {
		behind := &AdapterSource{UUID: adapter.UUID, Name: adapter.Name}
		if source.SourceDeviceID != "" {
			for _, unit := range s.physicals {
				if unit.DeviceAdapterID == adapter.ID && unit.SparkplugDeviceID == source.SourceDeviceID {
					behind.CandidateUUID, behind.Serial = text(unit.UUID), text(unit.SourceDeviceID)
					// SourceName stays empty: the PHP list reads the adapter without its
					// source, so it names no equipment here (the device's own page does).

					break
				}
			}
		}
		candidate.Adapter = behind
	}

	return candidate
}
