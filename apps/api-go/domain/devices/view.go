package devices

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/support/api"
)

// row is a device as the list reads it from `devices`.
type row struct {
	ID                           int64
	UUID                         string
	OrganizationID               int64
	Code                         string
	Name                         string
	SerialNumber                 *string
	Description                  *string
	Lifecycle                    string
	Presence                     string
	DeploymentStatus             string
	DraftRevision                int
	DeploymentGeneration         int
	DesiredConfigurationUUID     *string
	AppliedConfigurationUUID     *string
	LastAppliedConfigurationUUID *string
	Diagnostic                   *string
	LastSeenAt                   *time.Time
	RuntimeSeenAt                *time.Time
	StateRevision                int64
	SiteID                       *int64
	EntityID                     *int64
	DeviceDiscoveryCandidateID   *int64
	Tags                         *string
	CustomAttributes             *string
}

const columns = `d.id, d.uuid::text as uuid, d.organization_id, d.code, d.name, d.serial_number, d.description, d.lifecycle,
	d.presence, d.deployment_status, d.draft_revision, d.deployment_generation,
	d.desired_configuration_uuid::text as desired_configuration_uuid,
	d.applied_configuration_uuid::text as applied_configuration_uuid,
	d.last_applied_configuration_uuid::text as last_applied_configuration_uuid,
	d.diagnostic, d.last_seen_at, d.runtime_seen_at, d.state_revision, d.site_id, d.entity_id,
	d.device_discovery_candidate_id, d.tags::text as tags, d.custom_attributes::text as custom_attributes`

// Device is a device as a list shows it (the PHP application's DeviceView::device).
type Device struct {
	UUID                         string          `json:"uuid"`
	Code                         string          `json:"code"`
	Name                         string          `json:"name"`
	SerialNumber                 *string         `json:"serial_number"`
	Description                  *string         `json:"description"`
	Lifecycle                    string          `json:"lifecycle"`
	DeploymentStatus             string          `json:"deployment_status"`
	DraftRevision                int             `json:"draft_revision"`
	DeploymentGeneration         int             `json:"deployment_generation"`
	DesiredConfigurationUUID     *string         `json:"desired_configuration_uuid"`
	AppliedConfigurationUUID     *string         `json:"applied_configuration_uuid"`
	Diagnostic                   *string         `json:"diagnostic"`
	LastSeenAt                   *string         `json:"last_seen_at"`
	Presence                     string          `json:"presence"`
	OfflineAlert                 *Alert          `json:"offline_alert"`
	StateRevision                int64           `json:"state_revision"`
	LastAppliedConfigurationUUID *string         `json:"last_applied_configuration_uuid"`
	Operation                    *Operation      `json:"operation"`
	Candidate                    *Candidate      `json:"candidate"`
	Pipe                         *Pipe           `json:"pipe"`
	Link                         *Link           `json:"link"`
	Profile                      *Profile        `json:"profile"`
	Site                         *Site           `json:"site"`
	Entity                       *Entity         `json:"entity"`
	Tags                         json.RawMessage `json:"tags"`
	Attributes                   json.RawMessage `json:"attributes"`
}

// Alert is the open offline alert concerning a device or a gateway (spec 018, D14).
type Alert struct {
	UUID    string   `json:"uuid"`
	Kind    string   `json:"kind"`
	Cause   *string  `json:"cause"`
	Since   *string  `json:"since"`
	Subject *Subject `json:"subject"`
}

// Subject is what an alert is about. A gateway of another organization goes by its
// name alone.
type Subject struct {
	Type string  `json:"type"`
	UUID *string `json:"uuid"`
	Name string  `json:"name"`
}

type Operation struct {
	UUID              string  `json:"uuid"`
	TargetState       string  `json:"target_state"`
	Kind              string  `json:"kind"`
	Generation        int     `json:"generation"`
	ConfigurationUUID *string `json:"configuration_uuid"`
	Status            string  `json:"status"`
	Diagnostic        *string `json:"diagnostic"`
	CreatedAt         string  `json:"created_at"`
	CompletedAt       *string `json:"completed_at"`
}

// Candidate is the discovered source a device is configured from. A hosted device
// sees its source's metrics and birth revision, never the gateway or adapter behind
// it (spec 031, ADR-039).
type Candidate struct {
	UUID               string          `json:"uuid"`
	SourceDeviceID     string          `json:"source_device_id"`
	Status             string          `json:"status"`
	Presence           string          `json:"presence"`
	SessionID          *string         `json:"session_id"`
	BirthRevision      int             `json:"birth_revision"`
	Metrics            json.RawMessage `json:"metrics"`
	LastSeenAt         *string         `json:"last_seen_at"`
	AssignedDeviceUUID *string         `json:"assigned_device_uuid"`
	SetupDeviceUUID    *string         `json:"setup_device_uuid"`
	InUseIn            *InUseIn        `json:"in_use_in"`
	Gateway            *Gateway        `json:"gateway"`
	Adapter            *AdapterSource  `json:"adapter"`
}

type InUseIn struct {
	OrganizationName string `json:"organization_name"`
}

type Gateway struct {
	UUID           string  `json:"uuid"`
	Name           string  `json:"name"`
	EdgeNodeID     string  `json:"edge_node_id"`
	Presence       string  `json:"presence"`
	LastSeenAt     *string `json:"last_seen_at"`
	ConnectionUUID string  `json:"connection_uuid"`
	GroupID        string  `json:"group_id"`
	Adapter        *Named  `json:"adapter"`
	SourcesCount   int     `json:"sources_count"`
	OfflineAlert   *Alert  `json:"offline_alert"`
}

type Named struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// AdapterSource is the adapter behind a source its managed gateway reported.
type AdapterSource struct {
	UUID          string  `json:"uuid"`
	Name          string  `json:"name"`
	CandidateUUID *string `json:"candidate_uuid"`
	Serial        *string `json:"serial"`
	SourceName    *string `json:"source_name"`
}

// Pipe is what a device's organization may see of what brings its messages in
// (spec 031): an adapter, or a gateway.
type Pipe struct {
	Kind                  string `json:"kind"`
	Name                  string `json:"name"`
	OwnerOrganizationName string `json:"owner_organization_name"`
	Online                bool   `json:"online"`
	Hosted                bool   `json:"hosted"`
}

type Link struct {
	Direction        string  `json:"direction"`
	OrganizationName *string `json:"organization_name"`
	CutoverAt        string  `json:"cutover_at"`
	History          History `json:"history"`
}

type History struct {
	Included      bool    `json:"included"`
	StoppedAt     *string `json:"stopped_at"`
	StoppedReason *string `json:"stopped_reason"`
}

type Profile struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Revision int    `json:"revision"`
}

type Site struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
}

type Entity struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// What the runtime reports for an adapter-fed device while its adapter restarts
// (spec 018, D3), and what people read while the adapter is paused.
const (
	adapterRestarting = "Adapter restarting; waiting for it to reconnect."
	adapterPaused     = "Adapter paused; offline alerts resume when it is resumed."
)

// Rows the view is put together from.

type alertRow struct {
	Owner          int64 // the device or gateway the alert was read for
	UUID           string
	Kind           string
	Cause          *string
	OfflineSince   *time.Time
	ActivatedAt    *time.Time
	OrganizationID int64
	DeviceUUID     *string
	DeviceName     *string
	GatewayUUID    *string
	GatewayName    *string
	GatewayOwner   *int64
	AdapterUUID    *string
	AdapterName    *string
}

func (a alertRow) view() *Alert {
	since := a.OfflineSince
	if since == nil {
		since = a.ActivatedAt
	}
	alert := &Alert{UUID: a.UUID, Kind: a.Kind, Cause: a.Cause, Since: api.StampOrNull(since)}
	switch {
	case a.DeviceUUID != nil:
		alert.Subject = &Subject{Type: "device", UUID: a.DeviceUUID, Name: *a.DeviceName}
	case a.GatewayName != nil:
		alert.Subject = &Subject{Type: "gateway", Name: *a.GatewayName}
		if a.GatewayOwner != nil && *a.GatewayOwner == a.OrganizationID {
			alert.Subject.UUID = a.GatewayUUID
		}
	case a.AdapterUUID != nil:
		alert.Subject = &Subject{Type: "adapter", UUID: a.AdapterUUID, Name: *a.AdapterName}
	}

	return alert
}

const alertColumns = `alert.uuid::text as uuid, alert.kind, alert.cause, alert.offline_since, alert.activated_at, alert.organization_id,
	subject_device.uuid::text as device_uuid, subject_device.name as device_name,
	subject_gateway.uuid::text as gateway_uuid, subject_gateway.name as gateway_name, subject_gateway.organization_id as gateway_owner,
	subject_adapter.uuid::text as adapter_uuid, subject_adapter.name as adapter_name
	from public.automation_alerts alert
	left join public.devices subject_device on subject_device.id = alert.subject_device_id
	left join public.sparkplug_gateways subject_gateway on subject_gateway.id = alert.subject_gateway_id
	left join public.device_adapters subject_adapter on subject_adapter.id = alert.subject_adapter_id`

type sourceRow struct {
	ID                 int64
	UUID               string
	OrganizationID     int64
	SparkplugGatewayID int64
	SourceDeviceID     string
	Status             string
	Presence           string
	SessionID          *string
	BirthRevision      int
	Metrics            string
	LastSeenAt         *time.Time
}

type gatewayRow struct {
	ID             int64
	UUID           string
	OrganizationID int64
	Name           string
	EdgeNodeID     string
	Presence       string
	LastSeenAt     *time.Time
	RuntimeSeenAt  *time.Time
	ConnectionUUID string
	GroupID        string
	Sources        int
}

// online is a gateway's presence as people see it: online only with recent runtime
// contact.
func (g *gatewayRow) online(now time.Time) bool {
	return g.Presence == "online" && g.RuntimeSeenAt != nil && !g.RuntimeSeenAt.Before(now.Add(-fresh))
}

type adapterRow struct {
	Owner              int64 // the device (through its installation) or the gateway it was read for
	ID                 int64
	UUID               string
	Name               string
	Status             string
	OrganizationID     int64
	SparkplugGatewayID *int64
}

type held struct {
	UUID               string
	OrganizationID     int64
	ReservedSourceUUID string
}

// views writes the devices of one page, reading what they refer to a table at a time.
func views(ctx context.Context, in *access.Context, rows []row) ([]Device, error) {
	data := make([]Device, 0, len(rows))
	if len(rows) == 0 {
		return data, nil
	}
	now := date.Now(ctx)

	var ids, sourceIDs, placeIDs []int64
	var configurationUUIDs []string
	for _, device := range rows {
		ids = append(ids, device.ID)
		if device.DeviceDiscoveryCandidateID != nil {
			sourceIDs = append(sourceIDs, *device.DeviceDiscoveryCandidateID)
		}
		for _, place := range []*int64{device.SiteID, device.EntityID} {
			if place != nil {
				placeIDs = append(placeIDs, *place)
			}
		}
		for _, configuration := range []*string{device.AppliedConfigurationUUID, device.LastAppliedConfigurationUUID} {
			if configuration != nil {
				configurationUUIDs = append(configurationUUIDs, *configuration)
			}
		}
	}

	// The open offline alert of each device: its own or its gateway's, newest first.
	alerts, err := first[alertRow](ctx, `select listed.device_id as owner, `+alertColumns+`
		join public.automation_alert_devices listed on listed.automation_alert_id = alert.id
		where listed.device_id in (?) and alert.kind in ('device_offline', 'gateway_offline', 'connection_lost') and alert.cleared_at is null
		order by alert.id desc`, ids, func(a alertRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}

	operations, err := first[struct {
		DeviceID          int64
		UUID              string
		TargetState       string
		Kind              string
		Generation        int
		ConfigurationUUID *string
		Status            string
		Diagnostic        *string
		CreatedAt         time.Time
		CompletedAt       *time.Time
	}](ctx, `select device_id, uuid::text as uuid, target_state, kind, generation, configuration_uuid::text as configuration_uuid,
		status, diagnostic, created_at, completed_at
		from public.device_operations where device_id in (?) order by generation desc, id desc`, ids,
		func(o struct {
			DeviceID          int64
			UUID              string
			TargetState       string
			Kind              string
			Generation        int
			ConfigurationUUID *string
			Status            string
			Diagnostic        *string
			CreatedAt         time.Time
			CompletedAt       *time.Time
		}) int64 {
			return o.DeviceID
		})
	if err != nil {
		return nil, err
	}

	sources, err := first[sourceRow](ctx, `select id, uuid::text as uuid, organization_id, sparkplug_gateway_id, source_device_id, status,
		presence, session_id, birth_revision, metrics::text as metrics, last_seen_at
		from public.device_discovery_candidates where id in (?)`, sourceIDs, func(s sourceRow) int64 { return s.ID })
	if err != nil {
		return nil, err
	}
	var gatewayIDs []int64
	var sourceUUIDs []string
	for _, source := range sources {
		gatewayIDs = append(gatewayIDs, source.SparkplugGatewayID)
		sourceUUIDs = append(sourceUUIDs, source.UUID)
	}

	// The adapter installation feeding each device, with its adapter.
	const adapterColumns = `adapter.id, adapter.uuid::text as uuid, adapter.name, adapter.status, adapter.organization_id,
		adapter.sparkplug_gateway_id`
	installed, err := first[adapterRow](ctx, `select installation.device_id as owner, `+adapterColumns+`
		from public.device_installations installation
		join public.device_adapter_candidates physical on physical.id = installation.device_adapter_candidate_id
		join public.device_adapters adapter on adapter.id = physical.device_adapter_id
		where installation.device_id in (?) and installation.ended_at is null order by installation.id`, ids,
		func(a adapterRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}
	for _, adapter := range installed {
		if adapter.SparkplugGatewayID != nil {
			gatewayIDs = append(gatewayIDs, *adapter.SparkplugGatewayID)
		}
	}

	gateways, err := first[gatewayRow](ctx, `select gateway.id, gateway.uuid::text as uuid, gateway.organization_id, gateway.name, gateway.edge_node_id,
		gateway.presence, gateway.last_seen_at, gateway.runtime_seen_at, connection.uuid::text as connection_uuid, connection.group_id,
		(select count(*) from public.device_discovery_candidates source where source.sparkplug_gateway_id = gateway.id) as sources
		from public.sparkplug_gateways gateway
		join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id in (?)`, gatewayIDs, func(g gatewayRow) int64 { return g.ID })
	if err != nil {
		return nil, err
	}
	// The device adapter each gateway publishes for.
	publishers, err := first[adapterRow](ctx, `select adapter.sparkplug_gateway_id as owner, `+adapterColumns+`
		from public.device_adapters adapter where adapter.sparkplug_gateway_id in (?) order by adapter.id`, gatewayIDs,
		func(a adapterRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}
	// The open Gateway offline alert of each gateway, its own organization's.
	gatewayAlerts, err := first[alertRow](ctx, `select alert.subject_gateway_id as owner, `+alertColumns+`
		where alert.subject_gateway_id in (?) and alert.kind = 'gateway_offline' and alert.cleared_at is null
		  and subject_gateway.organization_id = alert.organization_id
		order by alert.id desc`, gatewayIDs, func(a alertRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}

	// The device that holds each source, and the one whose guided setup targets it.
	holders, err := firstBy[held, string](ctx, `select uuid::text as uuid, organization_id, reserved_source_uuid::text as reserved_source_uuid
		from public.devices where reserved_source_uuid in (?) order by id`, sourceUUIDs, func(h held) string { return h.ReservedSourceUUID })
	if err != nil {
		return nil, err
	}
	type setup struct {
		SparkplugGatewayID int64
		SourceDeviceID     string
		UUID               string
	}
	settingUp, err := db.Select[setup](ctx, `select onboarding.sparkplug_gateway_id, onboarding.source_device_id, device.uuid::text as uuid
		from public.device_onboardings onboarding
		join public.devices device on device.id = onboarding.device_id
		where device.lifecycle != 'archived' and onboarding.source_device_id is not null and onboarding.sparkplug_gateway_id in (?)
		order by onboarding.id`, many(gatewayIDs))
	if err != nil {
		return nil, err
	}

	type configured struct {
		UUID        string
		Revision    int
		ProfileUUID *string
		ProfileName *string
	}
	configurations, err := firstBy[configured, string](ctx, `select configuration.uuid::text as uuid, artifact.revision,
		profile.uuid::text as profile_uuid, profile.name as profile_name
		from public.device_configurations configuration
		join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
		left join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
		where configuration.uuid in (?)`, configurationUUIDs, func(c configured) string { return c.UUID })
	if err != nil {
		return nil, err
	}

	type place struct {
		ID       int64
		UUID     string
		Name     string
		Path     string
		Timezone *string
		Site     bool
	}
	places, err := first[place](ctx, `select entity.id, entity.uuid::text as uuid, entity.name, entity.path, entity.timezone,
		(entity.archived_at is null and entity.entity_type_id in (select id from public.entity_types where key = 'site')) as site
		from public.entities entity where entity.id in (?)`, placeIDs, func(p place) int64 { return p.ID })
	if err != nil {
		return nil, err
	}

	type link struct {
		PredecessorDeviceID  int64
		SuccessorDeviceID    int64
		SourceOrganizationID int64
		TargetOrganizationID int64
		CutoverAt            time.Time
		HistoryIncluded      bool
		HistoryStoppedAt     *time.Time
		HistoryStoppedReason *string
	}
	links, err := db.Select[link](ctx, `select predecessor_device_id, successor_device_id, source_organization_id, target_organization_id,
		cutover_at, history_included, history_stopped_at, history_stopped_reason
		from public.device_links where predecessor_device_id in (?) or successor_device_id in (?) order by id`, many(ids), many(ids))
	if err != nil {
		return nil, err
	}

	// The names of other organizations a row mentions, deleted ones included.
	others := []int64{}
	for _, gateway := range gateways {
		others = append(others, gateway.OrganizationID)
	}
	for _, adapter := range installed {
		others = append(others, adapter.OrganizationID)
	}
	for _, adapter := range publishers {
		others = append(others, adapter.OrganizationID)
	}
	for _, holder := range holders {
		others = append(others, holder.OrganizationID)
	}
	for _, moved := range links {
		others = append(others, moved.SourceOrganizationID, moved.TargetOrganizationID)
	}
	type named struct {
		ID   int64
		Name string
	}
	names, err := first[named](ctx, `select id, name from public.organizations where id in (?)`, others, func(n named) int64 { return n.ID })
	if err != nil {
		return nil, err
	}
	owner := func(organization int64) string {
		if organization == in.OrganizationID {
			return in.OrganizationName
		}

		return names[organization].Name
	}

	// The physical source behind each source an adapter's gateway reported.
	type physical struct {
		DeviceAdapterID   int64
		SparkplugDeviceID string
		UUID              string
		SourceDeviceID    string
	}
	var adapterIDs []int64
	for _, adapter := range publishers {
		adapterIDs = append(adapterIDs, adapter.ID)
	}
	physicals, err := db.Select[physical](ctx, `select device_adapter_id, sparkplug_device_id, uuid::text as uuid, source_device_id
		from public.device_adapter_candidates where device_adapter_id in (?) order by id`, many(adapterIDs))
	if err != nil {
		return nil, err
	}

	adapterPipe := func(adapter adapterRow, device row) *Pipe {
		online := false
		if adapter.SparkplugGatewayID != nil {
			if gateway, found := gateways[*adapter.SparkplugGatewayID]; found {
				online = adapter.Status == "running" && gateway.online(now)
			}
		}

		return &Pipe{Kind: "adapter", Name: adapter.Name, OwnerOrganizationName: owner(adapter.OrganizationID), Online: online,
			Hosted: adapter.OrganizationID != device.OrganizationID}
	}
	publisher := func(gateway gatewayRow) (adapterRow, bool) {
		if !strings.HasPrefix(gateway.GroupID, "adapters-") {
			return adapterRow{}, false
		}
		adapter, found := publishers[gateway.ID]

		return adapter, found
	}

	for _, device := range rows {
		view := Device{
			UUID: device.UUID, Code: device.Code, Name: device.Name, SerialNumber: device.SerialNumber, Description: device.Description,
			Lifecycle: device.Lifecycle, DeploymentStatus: device.DeploymentStatus, DraftRevision: device.DraftRevision,
			DeploymentGeneration: device.DeploymentGeneration, DesiredConfigurationUUID: device.DesiredConfigurationUUID,
			AppliedConfigurationUUID: device.AppliedConfigurationUUID, LastSeenAt: api.StampOrNull(device.LastSeenAt),
			StateRevision: device.StateRevision, LastAppliedConfigurationUUID: device.LastAppliedConfigurationUUID,
			Tags: list(device.Tags), Attributes: object(device.CustomAttributes),
		}

		var source *sourceRow
		var gateway *gatewayRow
		if device.DeviceDiscoveryCandidateID != nil {
			if found, ok := sources[*device.DeviceDiscoveryCandidateID]; ok {
				source = &found
				if behind, ok := gateways[found.SparkplugGatewayID]; ok {
					gateway = &behind
				}
			}
		}
		installation, fed := installed[device.ID]

		// Presence and its explanation as people see them. An open offline alert shows the
		// device offline with its cause, even behind a live gateway; a lost vendor
		// connection shows it unknown.
		view.Presence, view.Diagnostic = device.Presence, device.Diagnostic
		if device.Presence == "online" && (device.RuntimeSeenAt == nil || device.RuntimeSeenAt.Before(now.Add(-fresh))) {
			view.Presence = "unknown"
		}
		if fed && device.Diagnostic != nil && *device.Diagnostic == adapterRestarting && installation.Status == "paused" {
			view.Presence, view.Diagnostic = "unknown", text(adapterPaused)
		}
		if open, alerted := alerts[device.ID]; alerted {
			alert := open.view()
			view.OfflineAlert = alert
			subject := ""
			if alert.Subject != nil {
				subject = alert.Subject.Name
			}
			switch {
			case alert.Kind == "connection_lost" && alert.Subject != nil:
				view.Presence, view.Diagnostic = "unknown", text("Connection lost to "+subject+"; waiting for it to reconnect.")
			case alert.Kind == "connection_lost":
				view.Presence, view.Diagnostic = "unknown", text("Connection lost; waiting for it to reconnect.")
			case alert.Kind == "gateway_offline":
				view.Presence, view.Diagnostic = "offline", text("Offline because gateway "+subject+" is offline.")
			case alert.Cause != nil && *alert.Cause == "gateway_offline" && gateway != nil:
				view.Presence, view.Diagnostic = "offline", text("Offline because gateway "+gateway.Name+" is offline.")
			case alert.Cause != nil && *alert.Cause == "gateway_offline":
				view.Presence, view.Diagnostic = "offline", text("Offline because its gateway is offline.")
			case alert.Cause != nil && *alert.Cause == "death_certificate":
				view.Presence, view.Diagnostic = "offline", text("Offline: death certificate.")
			default:
				view.Presence, view.Diagnostic = "offline", text("Offline: missed check-in.")
			}
		}

		if operation, found := operations[device.ID]; found {
			view.Operation = &Operation{UUID: operation.UUID, TargetState: operation.TargetState, Kind: operation.Kind,
				Generation: operation.Generation, ConfigurationUUID: operation.ConfigurationUUID, Status: operation.Status,
				Diagnostic: operation.Diagnostic, CreatedAt: api.Stamp(operation.CreatedAt), CompletedAt: api.StampOrNull(operation.CompletedAt)}
		}

		// What it reports through (spec 031): its adapter, else its gateway. A gateway that
		// publishes for an adapter is that adapter's pipe; an onboarding gateway is none.
		switch {
		case fed:
			view.Pipe = adapterPipe(installation, device)
		case gateway == nil:
		case strings.HasPrefix(gateway.GroupID, "adapters-"):
			if adapter, found := publishers[gateway.ID]; found {
				view.Pipe = adapterPipe(adapter, device)
			}
		case strings.HasPrefix(gateway.GroupID, "onboarding-"):
		default:
			view.Pipe = &Pipe{Kind: "gateway", Name: gateway.Name, OwnerOrganizationName: owner(gateway.OrganizationID),
				Online: gateway.online(now), Hosted: gateway.OrganizationID != device.OrganizationID}
		}
		hosted := view.Pipe != nil && view.Pipe.Hosted

		if source != nil {
			candidate := &Candidate{UUID: source.UUID, SourceDeviceID: source.SourceDeviceID, Status: source.Status, Presence: source.Presence,
				SessionID: source.SessionID, BirthRevision: source.BirthRevision, Metrics: json.RawMessage(source.Metrics),
				LastSeenAt: api.StampOrNull(source.LastSeenAt)}
			holder, assigned := holders[source.UUID]
			switch {
			case hosted:
				candidate.SessionID = nil
				if assigned {
					candidate.AssignedDeviceUUID = &holder.UUID
				}
			default:
				elsewhere := assigned && holder.OrganizationID != source.OrganizationID
				switch {
				case elsewhere:
					candidate.InUseIn = &InUseIn{OrganizationName: names[holder.OrganizationID].Name}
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
				if gateway != nil {
					shown := &Gateway{UUID: gateway.UUID, Name: gateway.Name, EdgeNodeID: gateway.EdgeNodeID, Presence: gateway.Presence,
						LastSeenAt: api.StampOrNull(gateway.LastSeenAt), ConnectionUUID: gateway.ConnectionUUID, GroupID: gateway.GroupID,
						SourcesCount: gateway.Sources}
					if gateway.Presence == "online" && !gateway.online(now) {
						shown.Presence = "unknown"
					}
					if open, alerted := gatewayAlerts[gateway.ID]; alerted {
						shown.OfflineAlert = open.view()
					}
					if adapter, publishes := publisher(*gateway); publishes {
						shown.Adapter = &Named{UUID: adapter.UUID, Name: adapter.Name}
						behind := &AdapterSource{UUID: adapter.UUID, Name: adapter.Name}
						if source.SourceDeviceID != "" {
							for _, unit := range physicals {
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
					candidate.Gateway = shown
				}
			}
			view.Candidate = candidate
		}

		// Where it moved to, or moved from (spec 031). A device that moved on is shown as moved to.
		for _, to := range []bool{true, false} {
			for _, moved := range links {
				if view.Link != nil || (to && moved.PredecessorDeviceID != device.ID) || (!to && moved.SuccessorDeviceID != device.ID) {
					continue
				}
				direction, other := "moved_from", moved.SourceOrganizationID
				if to {
					direction, other = "moved_to", moved.TargetOrganizationID
				}
				view.Link = &Link{Direction: direction, CutoverAt: api.Stamp(moved.CutoverAt), History: History{
					Included: moved.HistoryIncluded, StoppedAt: api.StampOrNull(moved.HistoryStoppedAt), StoppedReason: moved.HistoryStoppedReason}}
				if name, known := names[other]; known {
					view.Link.OrganizationName = &name.Name
				}
			}
		}

		// The profile of its applied configuration, else of the last one the runtime confirmed.
		for _, pointer := range []*string{device.AppliedConfigurationUUID, device.LastAppliedConfigurationUUID} {
			if pointer == nil {
				continue
			}
			if configuration, found := configurations[*pointer]; found {
				if configuration.ProfileUUID != nil {
					view.Profile = &Profile{UUID: *configuration.ProfileUUID, Name: *configuration.ProfileName, Revision: configuration.Revision}
				}

				break
			}
		}

		if device.SiteID != nil {
			if site, found := places[*device.SiteID]; found && site.Site {
				view.Site = &Site{UUID: site.UUID, Name: site.Name}
				if site.Timezone != nil {
					view.Site.Timezone = *site.Timezone
				}
			}
		}
		if device.EntityID != nil {
			if entity, found := places[*device.EntityID]; found {
				view.Entity = &Entity{UUID: entity.UUID, Name: entity.Name, Path: entity.Path}
			}
		}

		data = append(data, view)
	}

	return data, nil
}

func text(value string) *string { return &value }

// many is a list for `in (?)` that may be empty: an id no row has stands in.
func many[T int64 | string](values []T) db.Expr {
	if len(values) == 0 {
		var none T
		switch any(none).(type) {
		case string:
			return db.In([]string{"00000000-0000-0000-0000-000000000000"})
		default:
			return db.In([]int64{-1})
		}
	}

	return db.In(values)
}

// first runs a query over a list of ids and keeps the first row for each owner.
func first[T any](ctx context.Context, query string, ids []int64, owner func(T) int64) (map[int64]T, error) {
	return firstBy(ctx, query, ids, owner)
}

func firstBy[T any, K int64 | string](ctx context.Context, query string, keys []K, owner func(T) K) (map[K]T, error) {
	kept := map[K]T{}
	if len(keys) == 0 {
		return kept, nil
	}
	found, err := db.Select[T](ctx, query, db.In(keys))
	if err != nil {
		return nil, err
	}
	for _, one := range found {
		if _, seen := kept[owner(one)]; !seen {
			kept[owner(one)] = one
		}
	}

	return kept, nil
}

// list is a stored JSON list, or the empty one.
func list(stored *string) json.RawMessage {
	if stored == nil || strings.TrimSpace(*stored) == "null" {
		return json.RawMessage(`[]`)
	}

	return json.RawMessage(*stored)
}

// object is a stored JSON object; nothing stored, or PHP's empty array, is the empty one.
func object(stored *string) json.RawMessage {
	if stored == nil {
		return json.RawMessage(`{}`)
	}
	if trimmed := strings.TrimSpace(*stored); trimmed == "null" || trimmed == "[]" {
		return json.RawMessage(`{}`)
	}

	return json.RawMessage(*stored)
}
