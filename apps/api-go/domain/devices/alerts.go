package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
)

// An organization's automation and connectivity alerts, as the PHP application's
// AlertController, AlertQuery and AlertTrigger answer: the inbox (one row per alert or
// per source), one alert with what its automation watches, acknowledging, assigning,
// comments, and the alert's notifications with a retry of a failed one.

// alertKinds is Alert::KINDS.
var alertKinds = []string{"workflow", "device_offline", "gateway_offline", "connection_lost", "override_unreleased"}

// alertKindWords is what the portal calls each kind, for the list's search.
var alertKindWords = []string{"automation", "device offline", "gateway offline", "connection lost", "override not released"}

// listedAlertDevices is AlertQuery::LISTED_DEVICES.
const listedAlertDevices = 100

// alertBoundDevice is AlertQuery::device(): the bound device of an execution snapshot.
const alertBoundDevice = `coalesce(dep.definition->'binding'->>'device_uuid', dep.definition->'bindings'->0->>'device_uuid')`

// listsNone is whether an alert names no devices of its own: its automation's bound device counts.
const listsNone = `not exists (select 1 from public.automation_alert_devices l join public.devices ld on ld.id = l.device_id where l.automation_alert_id = a.id)`

// alertRecord is an alert with what its view reads from the rows it belongs to.
type alertRecord struct {
	ID                       int64
	UUID                     string
	OrganizationID           int64
	Episode                  int64
	ActivatedAt              *time.Time
	ClearedAt                *time.Time
	AcknowledgedAt           *time.Time
	AcknowledgedBy           *int64
	AssignedAt               *time.Time
	ActivationTransitionID   *string
	ClearTransitionID        *string
	Kind                     *string
	Severity                 *string
	Cause                    *string
	OfflineSince             *time.Time
	LastSeenAt               *time.Time
	LastObservedAt           *time.Time
	SuppressedAt             *time.Time
	ThresholdSeconds         *int64
	ThresholdAutomatic       *bool
	ReportingIntervalSeconds *int64
	PollIntervalSeconds      *int64
	GraceSeconds             *int64
	StoppedReason            *string
	Held                     *bool
	HeldCount                *int64
	DeploymentID             *int64
	WorkflowUUID             *string
	WorkflowName             *string
	DeploymentUUID           *string
	Definition               *string
	ExecutionStoppedReason   *string
	AcknowledgerName         *string
	AssigneeID               *int64
	AssigneeName             *string
	SubjectDeviceUUID        *string
	SubjectDeviceName        *string
	SiteUUID                 *string
	SiteName                 *string
	SiteTimezone             *string
	PlaceUUID                *string
	PlaceName                *string
	PlacePath                *string
	GatewayUUID              *string
	GatewayName              *string
	GatewayOrganization      *int64
	AdapterUUID              *string
	AdapterName              *string
}

const alertRecordQuery = `select a.id, a.uuid::text as uuid, a.organization_id, a.episode, a.activated_at, a.cleared_at, a.acknowledged_at, a.acknowledged_by,
	a.assigned_at, a.activation_transition_id, a.clear_transition_id, a.kind, a.severity, a.cause, a.offline_since, a.last_seen_at, a.last_observed_at,
	a.suppressed_at, a.threshold_seconds, a.threshold_automatic, a.reporting_interval_seconds, a.poll_interval_seconds, a.grace_seconds, a.stopped_reason,
	a.held, a.held_count, a.automation_deployment_id as deployment_id,
	w.uuid::text as workflow_uuid, w.name as workflow_name, dep.uuid::text as deployment_uuid, dep.definition::text as definition,
	dep.stopped_reason as execution_stopped_reason, ack.name as acknowledger_name, asg.id as assignee_id, asg.name as assignee_name,
	sd.uuid::text as subject_device_uuid, sd.name as subject_device_name,
	site.uuid::text as site_uuid, site.name as site_name, site.timezone as site_timezone,
	place.uuid::text as place_uuid, place.name as place_name, place.path as place_path,
	g.uuid::text as gateway_uuid, g.name as gateway_name, g.organization_id as gateway_organization,
	ad.uuid::text as adapter_uuid, ad.name as adapter_name
	from public.automation_alerts a
	left join public.automation_workflows w on w.id = a.automation_workflow_id
	left join public.automation_deployments dep on dep.id = a.automation_deployment_id
	left join public.users ack on ack.id = a.acknowledged_by
	left join public.users asg on asg.id = a.assigned_to
	left join public.devices sd on sd.id = a.subject_device_id
	left join public.entities site on site.id = sd.site_id and site.archived_at is null
		and site.entity_type_id in (select id from public.entity_types where key = 'site')
	left join public.entities place on place.id = sd.entity_id
	left join public.sparkplug_gateways g on g.id = a.subject_gateway_id
	left join public.device_adapters ad on ad.id = a.subject_adapter_id`

func (a alertRecord) workflow() bool { return a.Kind == nil || *a.Kind == "workflow" }

func (a alertRecord) definition() php.Value {
	if a.Definition == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*a.Definition))

	return value
}

// boundDevice is AlertQuery::boundDevice: the bound device of a workflow alert's execution.
func (a alertRecord) boundDevice() *string {
	definition := a.definition()
	binding, _ := keyOf(definition, "binding")
	device, _ := keyOf(binding, "device_uuid")
	if device == nil {
		bindings, _ := keyOf(definition, "bindings")
		first, _ := keyOf(bindings, "0")
		device, _ = keyOf(first, "device_uuid")
	}
	if device == nil {
		return nil
	}
	text := rules.String(device)

	return &text
}

type alertNamed struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type alertAssignee struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type alertSubject struct {
	Type string  `json:"type"`
	UUID *string `json:"uuid"`
	Name string  `json:"name"`
}

type alertSite struct {
	UUID     string  `json:"uuid"`
	Name     string  `json:"name"`
	Timezone *string `json:"timezone"`
}

// alertPlace is where the alert's device stands in the hierarchy (spec 009).
type alertPlace struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// alertView is AlertQuery::view, its keys in the PHP application's order; place and
// may_acknowledge came after.
type alertView struct {
	UUID                     string         `json:"uuid"`
	Episode                  int64          `json:"episode"`
	ActivatedAt              *string        `json:"activated_at"`
	ClearedAt                *string        `json:"cleared_at"`
	AcknowledgedAt           *string        `json:"acknowledged_at"`
	AcknowledgedBy           *int64         `json:"acknowledged_by"`
	AssignedAt               *string        `json:"assigned_at"`
	ActivationTransitionID   *string        `json:"activation_transition_id"`
	ClearTransitionID        *string        `json:"clear_transition_id"`
	Kind                     string         `json:"kind"`
	Severity                 string         `json:"severity"`
	WorkflowUUID             *string        `json:"workflow_uuid"`
	WorkflowName             *string        `json:"workflow_name"`
	OperationUUID            *string        `json:"operation_uuid"`
	DeviceUUID               *string        `json:"device_uuid"`
	DeviceName               *string        `json:"device_name"`
	Devices                  []alertNamed   `json:"devices"`
	DevicesTotal             int            `json:"devices_total"`
	AcknowledgedByName       *string        `json:"acknowledged_by_name"`
	Assignee                 *alertAssignee `json:"assignee"`
	Condition                string         `json:"condition"`
	ExecutionStoppedReason   *string        `json:"execution_stopped_reason"`
	Subject                  *alertSubject  `json:"subject"`
	Site                     *alertSite     `json:"site"`
	Cause                    *string        `json:"cause"`
	OfflineSince             *string        `json:"offline_since"`
	LastSeenAt               *string        `json:"last_seen_at"`
	LastObservedAt           *string        `json:"last_observed_at"`
	ThresholdSeconds         *int64         `json:"threshold_seconds"`
	ThresholdAutomatic       *bool          `json:"threshold_automatic"`
	ReportingIntervalSeconds *int64         `json:"reporting_interval_seconds"`
	PollIntervalSeconds      *int64         `json:"poll_interval_seconds"`
	GraceSeconds             *int64         `json:"grace_seconds"`
	StoppedReason            *string        `json:"stopped_reason"`
	Muted                    bool           `json:"muted"`
	Held                     bool           `json:"held"`
	HeldCount                int64          `json:"held_count"`
	Place                    *alertPlace    `json:"place"`
	MayAcknowledge           bool           `json:"may_acknowledge"`
}

// alertDetail is one alert as the portal's detail shows it: the view and its trigger.
type alertDetail struct {
	alertView
	Trigger json.RawMessage `json:"trigger"`
}

// loadAlerts reads alerts by id, in the order given.
func loadAlerts(ctx context.Context, ids []int64) ([]alertRecord, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := db.Select[alertRecord](ctx, alertRecordQuery+` where a.id in (?)`, many(ids))
	if err != nil {
		return nil, err
	}
	byID := map[int64]alertRecord{}
	for _, one := range found {
		byID[one.ID] = one
	}
	ordered := make([]alertRecord, 0, len(ids))
	for _, id := range ids {
		if one, known := byID[id]; known {
			ordered = append(ordered, one)
		}
	}

	return ordered, nil
}

// mayAcknowledge is which of the alerts the person may acknowledge: every one with
// permission to manage devices, and otherwise those that told them, while they may view
// devices (spec 053, FR-040). A delivery names each person an alert told, whatever became
// of it, since the bell's copy is written with it.
func mayAcknowledge(ctx context.Context, in *access.Context, alerts []int64) (map[int64]bool, error) {
	may := make(map[int64]bool, len(alerts))
	if in.Can(authorization.DeviceManage) {
		for _, id := range alerts {
			may[id] = true
		}

		return may, nil
	}
	if len(alerts) == 0 || !in.Can(authorization.DeviceView) {
		return may, nil
	}
	told, err := db.Select[int64](ctx, `select distinct automation_alert_id from public.automation_alert_deliveries
		where recipient_id = ? and automation_alert_id in (?)`, in.User.ID, many(alerts))
	if err != nil {
		return nil, err
	}
	for _, id := range told {
		may[id] = true
	}

	return may, nil
}

// alertViewsFor is alertViews as the person asking sees them.
func alertViewsFor(ctx context.Context, in *access.Context, alerts []alertRecord) ([]alertView, error) {
	views, err := alertViews(ctx, in.OrganizationID, alerts)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(alerts))
	for _, alert := range alerts {
		ids = append(ids, alert.ID)
	}
	may, err := mayAcknowledge(ctx, in, ids)
	if err != nil {
		return nil, err
	}
	for i, alert := range alerts {
		views[i].MayAcknowledge = may[alert.ID]
	}

	return views, nil
}

// alertViews is AlertQuery::views, one for each alert and in their order. It leaves out what
// depends on who asks: a report on a schedule has nobody asking.
func alertViews(ctx context.Context, organization int64, alerts []alertRecord) ([]alertView, error) {
	views := make([]alertView, 0, len(alerts))
	if len(alerts) == 0 {
		return views, nil
	}
	ids := make([]int64, 0, len(alerts))
	bound := []string{}
	gateways := []int64{}
	several := []int64{}
	for _, alert := range alerts {
		ids = append(ids, alert.ID)
		if alert.workflow() {
			if device := alert.boundDevice(); device != nil {
				bound = append(bound, *device)
			}
		}
		if alert.Kind != nil && *alert.Kind == "gateway_offline" {
			gateways = append(gateways, alert.ID)
		}
		if !alert.workflow() && alert.SubjectDeviceUUID == nil {
			several = append(several, alert.ID)
		}
	}
	type boundTo struct {
		UUID, Name                      string
		PlaceUUID, PlaceName, PlacePath *string
	}
	boundDevices := map[string]boundTo{}
	if len(bound) > 0 {
		found, err := db.Select[boundTo](ctx, `select d.uuid::text as uuid, d.name, place.uuid::text as place_uuid, place.name as place_name, place.path as place_path
			from public.devices d left join public.entities place on place.id = d.entity_id
			where d.organization_id = ? and d.uuid in (?)`, organization, many(bound))
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			boundDevices[one.UUID] = one
		}
	}
	listed, err := db.Select[struct {
		AlertID int64
		UUID    string
		Name    string
		Total   int
	}](ctx, `select alert_id, uuid, name, total from (
		select l.automation_alert_id as alert_id, d.uuid::text as uuid, d.name,
			row_number() over (partition by l.automation_alert_id order by d.name, d.id) as position,
			count(*) over (partition by l.automation_alert_id) as total
		from public.automation_alert_devices l join public.devices d on d.id = l.device_id
		where d.organization_id = ? and l.automation_alert_id in (?)) listed
		where position <= ? order by alert_id, position`, organization, many(ids), listedAlertDevices)
	if err != nil {
		return nil, err
	}
	devices := map[int64][]alertNamed{}
	totals := map[int64]int{}
	for _, row := range listed {
		devices[row.AlertID] = append(devices[row.AlertID], alertNamed{row.UUID, row.Name})
		totals[row.AlertID] = row.Total
	}
	// The site of each gateway alert, when every device it lists is at that one site.
	gatewaySites := map[int64]*alertSite{}
	if len(gateways) > 0 {
		sites, err := db.Select[struct {
			AlertID  int64
			UUID     *string
			Name     *string
			Timezone *string
		}](ctx, `select l.automation_alert_id as alert_id, max(cast(sites.uuid as varchar)) as uuid, max(sites.name) as name, max(sites.timezone) as timezone
			from public.automation_alert_devices l join public.devices d on d.id = l.device_id
			left join public.entities sites on sites.id = d.site_id and sites.archived_at is null
			where d.organization_id = ? and l.automation_alert_id in (?)
			group by l.automation_alert_id having count(distinct coalesce(d.site_id, 0)) = 1`, organization, many(gateways))
		if err != nil {
			return nil, err
		}
		for _, site := range sites {
			if site.UUID != nil {
				gatewaySites[site.AlertID] = &alertSite{UUID: *site.UUID, Name: rules.String(derefText(site.Name)), Timezone: site.Timezone}
			}
		}
	}
	// The place of a gateway or connection alert, when every device it lists is at that one place.
	sharedPlaces := map[int64]*alertPlace{}
	if len(several) > 0 {
		places, err := db.Select[struct {
			AlertID    int64
			UUID, Name string
			Path       string
		}](ctx, `select shared.alert_id, place.uuid::text as uuid, place.name, place.path from (
			select l.automation_alert_id as alert_id, max(d.entity_id) as entity_id
			from public.automation_alert_devices l join public.devices d on d.id = l.device_id
			where d.organization_id = ? and l.automation_alert_id in (?)
			group by l.automation_alert_id having count(distinct coalesce(d.entity_id, 0)) = 1) shared
			join public.entities place on place.id = shared.entity_id`, organization, many(several))
		if err != nil {
			return nil, err
		}
		for _, place := range places {
			sharedPlaces[place.AlertID] = &alertPlace{place.UUID, place.Name, place.Path}
		}
	}

	for _, a := range alerts {
		view := alertView{
			UUID: a.UUID, Episode: a.Episode, ActivatedAt: api.StampOrNull(a.ActivatedAt), ClearedAt: api.StampOrNull(a.ClearedAt),
			AcknowledgedAt: api.StampOrNull(a.AcknowledgedAt), AcknowledgedBy: a.AcknowledgedBy, AssignedAt: api.StampOrNull(a.AssignedAt),
			ActivationTransitionID: a.ActivationTransitionID, ClearTransitionID: a.ClearTransitionID,
			Kind: "workflow", Severity: "warning",
			WorkflowUUID: a.WorkflowUUID, WorkflowName: a.WorkflowName, OperationUUID: a.DeploymentUUID,
			Devices: devices[a.ID], DevicesTotal: totals[a.ID],
			AcknowledgedByName: a.AcknowledgerName, Condition: "active", ExecutionStoppedReason: a.ExecutionStoppedReason,
			Cause: a.Cause, OfflineSince: api.StampOrNull(a.OfflineSince), LastSeenAt: api.StampOrNull(a.LastSeenAt),
			LastObservedAt: api.StampOrNull(a.LastObservedAt), ThresholdSeconds: a.ThresholdSeconds, ThresholdAutomatic: a.ThresholdAutomatic,
			ReportingIntervalSeconds: a.ReportingIntervalSeconds, PollIntervalSeconds: a.PollIntervalSeconds, GraceSeconds: a.GraceSeconds,
			StoppedReason: a.StoppedReason, Muted: a.SuppressedAt != nil,
		}
		if a.Kind != nil {
			view.Kind = *a.Kind
		}
		if a.Severity != nil {
			view.Severity = *a.Severity
		}
		if view.Devices == nil {
			view.Devices = []alertNamed{}
		}
		if a.AssigneeID != nil {
			view.Assignee = &alertAssignee{*a.AssigneeID, derefText(a.AssigneeName)}
		}
		if a.ClearedAt != nil {
			view.Condition = "cleared"
		}
		if a.Held != nil {
			view.Held = *a.Held
		}
		if a.HeldCount != nil {
			view.HeldCount = *a.HeldCount
		}
		if a.workflow() {
			view.DeviceUUID = a.boundDevice()
			if view.DeviceUUID != nil {
				if device, known := boundDevices[*view.DeviceUUID]; known {
					view.DeviceName = &device.Name
					view.Place = alertPlaceOf(device.PlaceUUID, device.PlaceName, device.PlacePath)
				}
			}
		} else {
			view.DeviceUUID, view.DeviceName = a.SubjectDeviceUUID, a.SubjectDeviceName
			view.Subject = a.subject()
			if view.Place = alertPlaceOf(a.PlaceUUID, a.PlaceName, a.PlacePath); view.Place == nil {
				view.Place = sharedPlaces[a.ID]
			}
			if a.SiteUUID != nil {
				view.Site = &alertSite{UUID: *a.SiteUUID, Name: derefText(a.SiteName), Timezone: a.SiteTimezone}
			} else {
				view.Site = gatewaySites[a.ID]
			}
		}
		views = append(views, view)
	}

	return views, nil
}

func alertPlaceOf(uuid, name, path *string) *alertPlace {
	if uuid == nil {
		return nil
	}

	return &alertPlace{*uuid, derefText(name), derefText(path)}
}

// subject is Alert::subjectSummary: a gateway of another organization keeps its name only.
func (a alertRecord) subject() *alertSubject {
	switch {
	case a.SubjectDeviceUUID != nil:
		return &alertSubject{"device", a.SubjectDeviceUUID, derefText(a.SubjectDeviceName)}
	case a.GatewayName != nil:
		subject := &alertSubject{Type: "gateway", Name: *a.GatewayName}
		if a.GatewayOrganization != nil && *a.GatewayOrganization == a.OrganizationID {
			subject.UUID = a.GatewayUUID
		}

		return subject
	case a.AdapterUUID != nil:
		return &alertSubject{"adapter", a.AdapterUUID, derefText(a.AdapterName)}
	}

	return nil
}

func derefText(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

// alertDetailOf is AlertController::detail.
func alertDetailOf(ctx context.Context, in *access.Context, id int64) (alertDetail, error) {
	found, err := loadAlerts(ctx, []int64{id})
	if err != nil {
		return alertDetail{}, err
	}
	views, err := alertViewsFor(ctx, in, found)
	if err != nil {
		return alertDetail{}, err
	}
	trigger, err := alertTrigger(ctx, in.OrganizationID, found[0])
	if err != nil {
		return alertDetail{}, err
	}

	return alertDetail{views[0], json.RawMessage(php.Encode(trigger))}, nil
}

/* ------------------------------------------------------------- the filters */

// alertFilter is what AlertQuery::filtered narrows by.
type alertFilter struct {
	kinds                                         []string
	muted, acknowledged                           *bool
	condition, device, entity, workflow, assignee string
	search                                        string
	// site is the agent tools' filter: alerts of the devices at one site.
	site string
	// forMe is the person whose own alerts are wanted: assigned to them, or told to them.
	forMe *access.Context
	// devices are the alerts of any of them, and from and to when they were raised: a report's
	// period, whose end is not in it (spec 046).
	devices  []string
	from, to time.Time
}

// ofAnyDevice is an alert of one of some devices: about it, listing it, or, where it lists none,
// of an automation bound to it. It takes the devices three times.
const ofAnyDevice = `(a.subject_device_id in (select id from public.devices where organization_id = a.organization_id and uuid = any(?::uuid[]))
	or exists (select 1 from public.automation_alert_devices l join public.devices ld on ld.id = l.device_id
		where l.automation_alert_id = a.id and ld.organization_id = a.organization_id and ld.uuid = any(?::uuid[]))
	or ` + listsNone + ` and exists (select 1 from public.automation_deployments dep
		where dep.id = a.automation_deployment_id and ` + alertBoundDevice + ` = any(?::text[])))`

// alertConditions is AlertQuery::filtered as SQL over `automation_alerts a`.
func alertConditions(ctx context.Context, organization int64, f alertFilter) (string, []any, error) {
	where := []string{`a.organization_id = ?`}
	args := []any{organization}
	and := func(condition string, more ...any) {
		where = append(where, condition)
		args = append(args, more...)
	}
	if len(f.kinds) > 0 {
		and(`a.kind in (?)`, many(f.kinds))
	}
	if f.muted != nil {
		if *f.muted {
			and(`a.suppressed_at is not null`)
		} else {
			and(`a.suppressed_at is null`)
		}
	}
	switch f.condition {
	case "active":
		and(`a.cleared_at is null`)
	case "cleared":
		and(`a.cleared_at is not null`)
	}
	if f.acknowledged != nil {
		if *f.acknowledged {
			and(`a.acknowledged_at is not null`)
		} else {
			and(`a.acknowledged_at is null`)
		}
	}
	if f.device != "" {
		// By the devices an alert lists; a workflow alert that lists none by its bound device.
		and(`((`+listsNone+` and exists (select 1 from public.automation_deployments dep where dep.id = a.automation_deployment_id and `+alertBoundDevice+` = ?))
			or exists (select 1 from public.automation_alert_devices l join public.devices ld on ld.id = l.device_id
				where l.automation_alert_id = a.id and ld.uuid = ? and ld.organization_id = a.organization_id))`, f.device, f.device)
	}
	if f.devices != nil {
		and(ofAnyDevice, f.devices, f.devices, f.devices)
	}
	if !f.from.IsZero() {
		and(`a.activated_at >= ?`, f.from)
	}
	if !f.to.IsZero() {
		and(`a.activated_at < ?`, f.to)
	}
	if f.site != "" {
		// Agent tools only: alerts of the devices at one site.
		const atSite = `(select d.id from public.devices d where d.organization_id = ? and exists (select 1 from public.entities site
			where site.id = d.site_id and site.uuid = ? and site.archived_at is null
			  and site.entity_type_id in (select id from public.entity_types where key = 'site')))`
		and(`((`+listsNone+` and exists (select 1 from public.automation_deployments dep where dep.id = a.automation_deployment_id
				and `+alertBoundDevice+` in (select cast(uuid as varchar) from public.devices where id in `+atSite+`)))
			or exists (select 1 from public.automation_alert_devices l join public.devices ld on ld.id = l.device_id
				where l.automation_alert_id = a.id and ld.id in `+atSite+`))`, organization, f.site, organization, f.site)
	}
	if f.entity != "" {
		// Alerts of the devices in an entity's coverage (spec 009, FR-016).
		entity, err := db.Select[struct{ ID, OrganizationID int64 }](ctx,
			`select id, organization_id from public.entities where organization_id = ? and uuid = ? order by id limit 1`, organization, f.entity)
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
			const covered = `(select id from public.devices where organization_id = ? and entity_id in ` + coverage + `
				union select device_id from public.parameter_placements where ended_at is null and entity_id in ` + coverage + `)`
			e := entity[0]
			and(`((`+listsNone+` and exists (select 1 from public.automation_deployments dep where dep.id = a.automation_deployment_id
					and `+alertBoundDevice+` in (select cast(uuid as varchar) from public.devices where id in `+covered+`)))
				or exists (select 1 from public.automation_alert_devices l join public.devices ld on ld.id = l.device_id
					where l.automation_alert_id = a.id and ld.id in `+covered+`))`,
				e.OrganizationID, e.ID, e.ID, e.ID, e.ID, e.OrganizationID, e.ID, e.ID, e.ID, e.ID)
		}
	}
	if f.workflow != "" {
		and(`exists (select 1 from public.automation_workflows fw where fw.id = a.automation_workflow_id and fw.uuid = ?)`, f.workflow)
	}
	if f.assignee != "" {
		and(`a.assigned_to = ?`, f.assignee)
	}
	if f.forMe != nil {
		// The bell says who was told, whatever the channel. Its rows come first: looked for per
		// alert, every alert of the organization would be compared with every one of them.
		and(`exists (select 1 from public.organization_user where user_id = ? and organization_id = a.organization_id)
			and (a.assigned_to = ? or a.uuid::text in (select n.data->>'alert_uuid' `+bellRows+`))`,
			append([]any{f.forMe.User.ID, f.forMe.User.ID}, bellArgs(f.forMe)...)...)
	}
	if search := strings.ToLower(strings.TrimSpace(f.search)); search != "" {
		// What a row of the list says: its automation or kind, its device, gateway or connection, and its place.
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search) + "%"
		// The devices are found first: joined in, the planner expects a handful, and compares
		// every one of thousands with every alert.
		named, err := db.Select[struct {
			ID   int64
			UUID string
		}](ctx, `select d.id, d.uuid::text as uuid from public.devices d left join public.entities place on place.id = d.entity_id
			where d.organization_id = ? and (lower(d.name) like ? or lower(place.name) like ? or lower(place.path) like ?)`, organization, like, like, like)
		if err != nil {
			return "", nil, err
		}
		ids, uuids := make([]string, 0, len(named)), make([]string, 0, len(named))
		for _, device := range named {
			ids, uuids = append(ids, strconv.FormatInt(device.ID, 10)), append(uuids, device.UUID)
		}
		devices, bound := "{"+strings.Join(ids, ",")+"}", "{"+strings.Join(uuids, ",")+"}"
		found := `(a.automation_workflow_id in (select id from public.automation_workflows where organization_id = ? and lower(name) like ?)
			or a.subject_gateway_id in (select id from public.sparkplug_gateways where lower(name) like ?)
			or a.subject_adapter_id in (select id from public.device_adapters where organization_id = ? and lower(name) like ?)
			or a.subject_device_id = any(cast(? as bigint[]))
			or a.id in (select automation_alert_id from public.automation_alert_devices where device_id = any(cast(? as bigint[])))
			or a.automation_deployment_id in (select dep.id from public.automation_deployments dep
				where dep.id in (select automation_deployment_id from public.automation_alerts where organization_id = ?)
				and ` + alertBoundDevice + ` = any(cast(? as text[])))`
		more := []any{organization, like, like, organization, like, devices, devices, organization, bound}
		kinds := []string{}
		for i, kind := range alertKinds {
			if strings.Contains(alertKindWords[i], search) {
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) > 0 {
			found += ` or a.kind in (?)`
			more = append(more, many(kinds))
		}
		and(found+`)`, more...)
	}

	return strings.Join(where, " and "), args, nil
}

// alertQueryFields is the query as PHP reads it, lists for names ending in `[]`.
func alertQueryFields(r *web.Request) *php.Object {
	fields := php.NewObject()
	for name, value := range api.Query(r) {
		if listed, isList := value.([]any); isList {
			list := php.List{}
			for _, item := range listed {
				list = append(list, item)
			}
			fields.Set(name, list)

			continue
		}
		fields.Set(name, value)
	}

	return fields
}

func fieldText(fields *php.Object, name string) string {
	value, _ := fields.Get(name)
	if value == nil {
		return ""
	}

	return rules.String(value)
}

/* ------------------------------------------------------------------ routes */

// alertHere is the request's organization, or 404 when the path's alert is another's.
func alertHere(r *web.Request) (*access.Context, *web.Response) {
	in := access.In(r.Context())
	if in.Alert != nil && in.Alert.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return in, nil
}

// alertAllowed is DeviceAuthorization::authorize with the path's alert: 404 for an
// alert of another organization, then 403 without the permission.
func alertAllowed(r *web.Request, permission string) (*access.Context, *web.Response) {
	in, refused := alertHere(r)
	if refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return in, nil
}

type alertPageMeta struct {
	CurrentPage int `json:"current_page"`
	LastPage    int `json:"last_page"`
	Total       int `json:"total"`
}

func alertMeta(page, perPage, total int) alertPageMeta {
	return alertPageMeta{page, max((total+perPage-1)/perPage, 1), total}
}

// Alerts answers GET /v1/organizations/{organization}/alerts.
func Alerts(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	fields := alertQueryFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"condition", "sometimes|in:active,cleared"}, {"acknowledged", "sometimes|boolean"}, {"device", "sometimes|uuid"},
		{"entity_uuid", "sometimes|uuid"}, {"workflow", "sometimes|uuid"}, {"assignee", "sometimes|integer|min:1"},
		{"kind", "sometimes|array"}, {"kind.*", "string|in:" + strings.Join(alertKinds, ",")}, {"muted", "sometimes|boolean"},
		{"group", "sometimes|in:source"}, {"search", "sometimes|string|max:255"}, {"sort", "sometimes|in:activated,-activated,-severity"}, {"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"},
		{"raised_from", "sometimes|date"}, {"raised_to", "sometimes|date"}, {"for", "sometimes|in:me"},
	}); invalid.Any() {
		return invalid.Response()
	}
	_, grouped := fields.Get("group")
	bySeverity := fieldText(fields, "sort") == "-severity"
	if grouped && bySeverity {
		// A source has alerts of any severity, and is listed by its newest.
		invalid := &api.Invalid{}
		invalid.Add("sort", "Sources are sorted by when their newest alert was raised.")

		return invalid.Response()
	}
	filter := alertFilter{condition: fieldText(fields, "condition"), device: fieldText(fields, "device"), entity: fieldText(fields, "entity_uuid"),
		workflow: fieldText(fields, "workflow"), assignee: fieldText(fields, "assignee"), search: fieldText(fields, "search")}
	if kinds, sent := fields.Get("kind"); sent {
		if listed, isArray := php.ObjectOf(kinds); isArray {
			for _, key := range listed.Keys {
				filter.kinds = append(filter.kinds, rules.String(listed.Values[key]))
			}
		}
	}
	if acknowledged, sent := fields.Get("acknowledged"); sent {
		value := rules.Truthy(acknowledged)
		filter.acknowledged = &value
	}
	// Those raised in a period, whose end is not in it.
	for field, at := range map[string]*time.Time{"raised_from": &filter.from, "raised_to": &filter.to} {
		if asked := fieldText(fields, field); asked != "" {
			*at, _ = rules.ParseTime(asked)
		}
	}
	if fieldText(fields, "for") == "me" {
		filter.forMe = in
	}
	// Alerts muted when they opened (spec 018) stay out of the inbox unless asked for.
	muted := fieldText(fields, "muted") == "1"
	filter.muted = &muted
	perPage, page := 25, 1
	if asked, sent := fields.Get("per_page"); sent {
		perPage = int(rules.Whole(asked))
	}
	if asked, sent := fields.Get("page"); sent {
		page = int(rules.Whole(asked))
	}
	// Alerts are numbered as they are raised, so their ids are in order of activation; newest first.
	order := "desc"
	if fieldText(fields, "sort") == "activated" {
		order = "asc"
	}
	first := ""
	if bySeverity {
		first = `case a.severity when 'critical' then 0 when 'warning' then 1 else 2 end, `
	}
	ctx := r.Context()
	where, args, err := alertConditions(ctx, in.OrganizationID, filter)
	if err != nil {
		return web.Fail(err)
	}
	if grouped {
		return alertSources(r, in, where, args, order, page, perPage)
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.automation_alerts a where `+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	ids, err := db.Select[int64](ctx, `select a.id from public.automation_alerts a where `+where+` order by `+first+`a.id `+order+` limit ? offset ?`,
		append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	found, err := loadAlerts(ctx, ids)
	if err != nil {
		return web.Fail(err)
	}
	views, err := alertViewsFor(ctx, in, found)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(struct {
		Data []alertView   `json:"data"`
		Meta alertPageMeta `json:"meta"`
	}{views, alertMeta(page, perPage, total)})
}

type alertSource struct {
	Kind             string    `json:"kind"`
	WorkflowUUID     *string   `json:"workflow_uuid"`
	DeviceUUID       *string   `json:"device_uuid"`
	Occurrences      int64     `json:"occurrences"`
	Unacknowledged   int64     `json:"unacknowledged"`
	Active           int64     `json:"active"`
	FirstActivatedAt *string   `json:"first_activated_at"`
	LastActivatedAt  *string   `json:"last_activated_at"`
	Latest           alertView `json:"latest"`
}

// alertSources is AlertController::sources: one row per source, the latest matching
// alert with counts over the matching alerts.
func alertSources(r *web.Request, in *access.Context, where string, args []any, order string, page, perPage int) *web.Response {
	ctx := r.Context()
	grouped := `from public.automation_alerts a left join public.automation_deployments dep on dep.id = a.automation_deployment_id where ` + where +
		` group by a.kind, a.automation_workflow_id, a.subject_device_id, a.subject_gateway_id, a.subject_adapter_id, ` + alertBoundDevice
	total, err := db.SelectOne[int](ctx, `select count(*) from (select 1 `+grouped+`) groups`, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		LatestID         int64
		Occurrences      int64
		Unacknowledged   int64
		Active           int64
		FirstActivatedAt *time.Time
		LastActivatedAt  *time.Time
	}](ctx, `select max(a.id) as latest_id, count(*) as occurrences,
		sum(case when a.acknowledged_at is null then 1 else 0 end) as unacknowledged,
		sum(case when a.cleared_at is null then 1 else 0 end) as active,
		min(a.activated_at) as first_activated_at, max(a.activated_at) as last_activated_at `+grouped+
		` order by latest_id `+order+` limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.LatestID)
	}
	found, err := loadAlerts(ctx, ids)
	if err != nil {
		return web.Fail(err)
	}
	views, err := alertViewsFor(ctx, in, found)
	if err != nil {
		return web.Fail(err)
	}
	byID := map[int64]alertView{}
	for i, alert := range found {
		byID[alert.ID] = views[i]
	}
	sources := make([]alertSource, 0, len(rows))
	for _, row := range rows {
		latest := byID[row.LatestID]
		sources = append(sources, alertSource{latest.Kind, latest.WorkflowUUID, latest.DeviceUUID, row.Occurrences, row.Unacknowledged, row.Active,
			api.StampOrNull(row.FirstActivatedAt), api.StampOrNull(row.LastActivatedAt), latest})
	}

	return web.JSON(struct {
		Data []alertSource `json:"data"`
		Meta alertPageMeta `json:"meta"`
	}{sources, alertMeta(page, perPage, total)})
}

// ShowAlert answers GET .../alerts/{alert}.
func ShowAlert(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	detail, err := alertDetailOf(r.Context(), in, in.Alert.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail})
}

// acknowledgeLocked is AlertController::acknowledgeLocked: the caller holds the alert's
// row lock. An alert already acknowledged is left as it is.
func acknowledgeLocked(ctx context.Context, id, user int64, details map[string]any) error {
	alert, err := db.Select[struct {
		UUID           string
		OrganizationID int64
		Kind           string
		AcknowledgedAt *time.Time
	}](ctx, `select uuid::text as uuid, organization_id, kind, acknowledged_at from public.automation_alerts where id = ?`, id)
	if err != nil || len(alert) == 0 || alert[0].AcknowledgedAt != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.automation_alerts set acknowledged_by = ?, acknowledged_at = ?, updated_at = ? where id = ?`, user, now, now, id); err != nil {
		return err
	}
	if alert[0].Kind == "workflow" {
		if err := journalAlertByID(ctx, id, "acknowledged", now); err != nil {
			return err
		}
	}
	organization := alert[0].OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "alert.acknowledged", Organization: &organization, Actor: &user, SubjectUUID: alert[0].UUID, Details: details})
}

// journalAlertByID is EventJournal::alert for an alert read again by id.
func journalAlertByID(ctx context.Context, id int64, change string, now time.Time) error {
	keys, err := db.Select[struct {
		Organization string
		Workflow     *string
		Deployment   *string
	}](ctx, `select o.uuid::text as organization, w.uuid::text as workflow, dep.uuid::text as deployment from public.automation_alerts a
		join public.organizations o on o.id = a.organization_id
		left join public.automation_workflows w on w.id = a.automation_workflow_id
		left join public.automation_deployments dep on dep.id = a.automation_deployment_id where a.id = ?`, id)
	if err != nil || len(keys) == 0 || keys[0].Workflow == nil || keys[0].Deployment == nil {
		return err
	}
	target, err := targetOf(ctx, keys[0].Organization, *keys[0].Workflow, *keys[0].Deployment, false)
	if err != nil {
		return err
	}
	alert, err := db.SelectOne[workflowAlert](ctx, `select `+workflowAlertColumns+` from public.automation_alerts where id = ?`, id)
	if err != nil {
		return err
	}

	return journalAlert(ctx, target, alert, change, now)
}

// AcknowledgeAlert answers POST .../alerts/{alert}/acknowledge, for a person who may
// manage devices or whom the alert told.
func AcknowledgeAlert(r *web.Request) *web.Response {
	in, refused := alertHere(r)
	if refused != nil {
		return refused
	}
	may, err := mayAcknowledge(r.Context(), in, []int64{in.Alert.ID})
	if err != nil {
		return web.Fail(err)
	}
	if !may[in.Alert.ID] {
		return api.Message(http.StatusForbidden, "")
	}
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.automation_alerts where id = ? for update`, in.Alert.ID); err != nil {
			return err
		}

		return acknowledgeLocked(ctx, in.Alert.ID, in.User.ID, nil)
	})
	if err != nil {
		return web.Fail(err)
	}
	detail, err := alertDetailOf(r.Context(), in, in.Alert.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail})
}

// AcknowledgeAlerts answers POST .../alerts/acknowledge: the listed alerts, or every
// unacknowledged alert of one workflow and device. A person who may not manage devices
// may list alerts, when each of them told them.
func AcknowledgeAlerts(r *web.Request) *web.Response {
	in := access.In(r.Context())
	fields := commandFields(r)
	if _, listed := fields.Get("alert_uuids"); !listed || !in.Can(authorization.DeviceView) {
		if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
			return refused
		}
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"alert_uuids", "required_without:workflow_uuid|prohibits:workflow_uuid,device_uuid,condition,assignee|array|min:1|max:500"},
		{"alert_uuids.*", "uuid|distinct"},
		{"workflow_uuid", "required_without:alert_uuids|uuid"},
		{"device_uuid", "required_with:workflow_uuid|uuid"},
		{"condition", "sometimes|in:active,cleared"},
		{"assignee", "sometimes|integer|min:1"},
	}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	var ids []int64
	if listed, sent := fields.Get("alert_uuids"); sent {
		uuids, _ := php.ObjectOf(listed)
		asked := []string{}
		for _, key := range uuids.Keys {
			asked = append(asked, rules.String(uuids.Values[key]))
		}
		found, err := db.Select[int64](ctx, `select id from public.automation_alerts where organization_id = ? and uuid in (?)`, in.OrganizationID, many(asked))
		if err != nil {
			return web.Fail(err)
		}
		// All or nothing: an alert of another organization is indistinguishable from a missing one.
		if len(found) != len(asked) {
			return api.Message(http.StatusNotFound, "")
		}
		may, err := mayAcknowledge(ctx, in, found)
		if err != nil {
			return web.Fail(err)
		}
		if len(may) != len(found) {
			return api.Message(http.StatusForbidden, "")
		}
		ids = found
	} else {
		unacknowledged := false
		where, args, err := alertConditions(ctx, in.OrganizationID, alertFilter{workflow: fieldText(fields, "workflow_uuid"), device: fieldText(fields, "device_uuid"),
			acknowledged: &unacknowledged, condition: fieldText(fields, "condition"), assignee: fieldText(fields, "assignee")})
		if err != nil {
			return web.Fail(err)
		}
		if ids, err = db.Select[int64](ctx, `select a.id from public.automation_alerts a where `+where+` order by a.id`, args...); err != nil {
			return web.Fail(err)
		}
	}
	acknowledged := 0
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		err := db.Transaction(ctx, func(ctx context.Context) error {
			locked, err := db.Select[int64](ctx, `select id from public.automation_alerts where id in (?) and acknowledged_at is null order by id for update`, many(chunk))
			if err != nil {
				return err
			}
			for _, id := range locked {
				if err := acknowledgeLocked(ctx, id, in.User.ID, map[string]any{"bulk": true}); err != nil {
					return err
				}
			}
			acknowledged += len(locked)

			return nil
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"data": map[string]int{"acknowledged": acknowledged}})
}

// AssignAlert answers PUT .../alerts/{alert}/assignee: a member of the organization, or nobody.
func AssignAlert(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	invalid := rules.Validate(fields, [][2]string{{"user_id", "present|nullable|integer"}})
	ctx := r.Context()
	chosen, sent := fields.Get("user_id")
	if sent && chosen != nil && rules.Integer(chosen) {
		member, err := db.Select[int](ctx, `select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, rules.Whole(chosen), in.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		if len(member) == 0 {
			invalid.Add("user_id", "Choose a member of this organization.")
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.SelectOne[struct {
			AssignedTo *int64
			AssignedAt *time.Time
		}](ctx, `select assigned_to, assigned_at from public.automation_alerts where id = ?`, in.Alert.ID)
		if err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		var to *int64
		var at *time.Time
		if chosen != nil {
			user := rules.Whole(chosen)
			to, at = &user, &now
		}
		// Eloquent saves only what changed, and touches updated_at when anything did.
		if !sameID(current.AssignedTo, to) || !sameTime(current.AssignedAt, at) {
			if _, err := db.Exec(ctx, `update public.automation_alerts set assigned_to = ?, assigned_at = ?, updated_at = ? where id = ?`, to, at, now, in.Alert.ID); err != nil {
				return err
			}
		}
		organization, uuid := in.OrganizationID, ""
		if uuid, err = db.SelectOne[string](ctx, `select uuid::text from public.automation_alerts where id = ?`, in.Alert.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "alert.assigned", Organization: &organization, Actor: &in.User.ID, SubjectUUID: uuid,
			Details: map[string]any{"assigned_to": chosen}})
	})
	if err != nil {
		return web.Fail(err)
	}
	detail, err := alertDetailOf(ctx, in, in.Alert.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": detail})
}

func sameID(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func sameTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}

// pgText is a timestamp as PostgreSQL writes one in UTC, which is what the PHP
// application passes on when it reads a row without a model.
func pgText(t *time.Time) *string {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	text := utc.Format("2006-01-02 15:04:05")
	if micro := utc.Nanosecond() / 1000; micro > 0 {
		text += strings.TrimRight("."+strconv.Itoa(1000000 + micro)[1:], "0")
	}
	text += "+00"

	return &text
}

type alertComment struct {
	UUID       string  `json:"uuid"`
	CreatedBy  int64   `json:"created_by"`
	Body       string  `json:"body"`
	CreatedAt  *string `json:"created_at"`
	AuthorName string  `json:"author_name"`
}

// AlertComments answers GET .../alerts/{alert}/comments: fifty a page, oldest first.
func AlertComments(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	fields := alertQueryFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	page := 1
	if asked, sent := fields.Get("page"); sent {
		page = int(rules.Whole(asked))
	}
	ctx := r.Context()
	total, err := db.SelectOne[int](ctx, `select count(*) from public.automation_alert_comments c join public.users u on u.id = c.created_by where c.automation_alert_id = ?`, in.Alert.ID)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		UUID       string
		CreatedBy  int64
		Body       string
		CreatedAt  *time.Time
		AuthorName string
	}](ctx, `select c.uuid::text as uuid, c.created_by, c.body, c.created_at, u.name as author_name from public.automation_alert_comments c
		join public.users u on u.id = c.created_by where c.automation_alert_id = ? order by c.id limit 50 offset ?`, in.Alert.ID, (page-1)*50)
	if err != nil {
		return web.Fail(err)
	}
	comments := make([]alertComment, 0, len(rows))
	for _, row := range rows {
		comments = append(comments, alertComment{row.UUID, row.CreatedBy, row.Body, pgText(row.CreatedAt), row.AuthorName})
	}

	return web.JSON(struct {
		Data []alertComment `json:"data"`
		Meta alertPageMeta  `json:"meta"`
	}{comments, alertMeta(page, 50, total)})
}

// CommentOnAlert answers POST .../alerts/{alert}/comments. The comment's uuid comes from
// the browser, so sending the same comment again changes nothing.
func CommentOnAlert(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"uuid", "required|uuid"}, {"body", "required|string|max:5000"}}); invalid.Any() {
		return invalid.Response()
	}
	uuid, body := fieldText(fields, "uuid"), fieldText(fields, "body")
	conflict := false
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		alert, err := db.SelectOne[string](ctx, `select uuid::text from public.automation_alerts where id = ? for update`, in.Alert.ID)
		if err != nil {
			return err
		}
		existing, err := db.Select[struct {
			AlertID   int64
			CreatedBy int64
			Body      string
		}](ctx, `select automation_alert_id as alert_id, created_by, body from public.automation_alert_comments where uuid = ? limit 1`, uuid)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			same := existing[0]
			conflict = same.AlertID != in.Alert.ID || same.CreatedBy != in.User.ID || same.Body != body

			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `insert into public.automation_alert_comments (uuid, body, automation_alert_id, created_by, created_at) values (?, ?, ?, ?, ?)`,
			uuid, body, in.Alert.ID, in.User.ID, now); err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "alert.commented", Organization: &organization, Actor: &in.User.ID, SubjectUUID: alert,
			Details: map[string]any{"comment_uuid": uuid}})
	})
	if err != nil {
		return web.Fail(err)
	}
	if conflict {
		return api.Message(http.StatusConflict, "Comment identity was already used.")
	}

	response := web.JSON(map[string]any{"data": struct {
		UUID string `json:"uuid"`
		Body string `json:"body"`
	}{uuid, body}})
	response.Status = http.StatusCreated

	return response
}

type alertDeliveryAttempt struct {
	Attempt        int64   `json:"attempt"`
	Status         string  `json:"status"`
	CreatedAt      *string `json:"created_at"`
	DeviceLabel    *string `json:"device_label"`
	ResponseStatus *int64  `json:"response_status"`
}

type alertDeliveryView struct {
	UUID            string                 `json:"uuid"`
	RecipientID     int64                  `json:"recipient_id"`
	Type            string                 `json:"type"`
	Channel         string                 `json:"channel"`
	Status          string                 `json:"status"`
	Attempts        int64                  `json:"attempts"`
	Diagnostic      *string                `json:"diagnostic"`
	SentAt          *string                `json:"sent_at"`
	RetryGeneration int64                  `json:"retry_generation"`
	DevicesTotal    *int64                 `json:"devices_total"`
	DevicesReached  *int64                 `json:"devices_reached"`
	RecipientName   string                 `json:"recipient_name"`
	History         []alertDeliveryAttempt `json:"history"`
}

// AlertDeliveries answers GET .../alerts/{alert}/deliveries: each notification the
// alert sent, with every attempt.
func AlertDeliveries(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	rows, err := db.Select[struct {
		ID              int64
		UUID            string
		RecipientID     int64
		Type            string
		Channel         string
		Status          string
		Attempts        int64
		Diagnostic      *string
		SentAt          *time.Time
		RetryGeneration int64
		DevicesTotal    *int64
		DevicesReached  *int64
		RecipientName   string
	}](ctx, `select d.id, d.uuid::text as uuid, d.recipient_id, d.type, d.channel, d.status, d.attempts, d.diagnostic, d.sent_at, d.retry_generation,
		d.devices_total, d.devices_reached, u.name as recipient_name
		from public.automation_alert_deliveries d join public.users u on u.id = d.recipient_id where d.automation_alert_id = ? order by d.id`, in.Alert.ID)
	if err != nil {
		return web.Fail(err)
	}
	deliveries := make([]alertDeliveryView, 0, len(rows))
	for _, row := range rows {
		attempts, err := db.Select[struct {
			Attempt        int64
			Status         string
			CreatedAt      *time.Time
			DeviceLabel    *string
			ResponseStatus *int64
		}](ctx, `select attempt, status, created_at, device_label, response_status from public.automation_alert_delivery_attempts
			where automation_alert_delivery_id = ? order by id`, row.ID)
		if err != nil {
			return web.Fail(err)
		}
		history := make([]alertDeliveryAttempt, 0, len(attempts))
		for _, one := range attempts {
			history = append(history, alertDeliveryAttempt{one.Attempt, one.Status, pgText(one.CreatedAt), one.DeviceLabel, one.ResponseStatus})
		}
		deliveries = append(deliveries, alertDeliveryView{row.UUID, row.RecipientID, row.Type, row.Channel, row.Status, row.Attempts, row.Diagnostic,
			pgText(row.SentAt), row.RetryGeneration, row.DevicesTotal, row.DevicesReached, row.RecipientName, history})
	}

	return web.JSON(map[string]any{"data": deliveries})
}

// RetryAlertDelivery answers POST .../alerts/{alert}/deliveries/{delivery}/retry: a
// failed notification sent again, if nobody retried it since the page was read.
func RetryAlertDelivery(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"retry_generation", "required|integer|min:0"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("retry_generation")
	var answer *web.Response
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		found, err := db.Select[struct {
			ID              int64
			UUID            string
			Status          string
			Channel         string
			RetryGeneration int64
		}](ctx, `select id, uuid::text as uuid, status, channel, retry_generation from public.automation_alert_deliveries
			where automation_alert_id = ? and uuid = ? limit 1 for update`, in.Alert.ID, r.PathValue("delivery"))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			answer = api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Automation\\Models\\AlertDelivery].")

			return nil
		}
		delivery := found[0]
		if delivery.Status != "failed" || delivery.RetryGeneration != rules.Whole(given) {
			answer = api.Message(http.StatusConflict, "Delivery changed. Reload its status before retrying.")

			return nil
		}
		generation := delivery.RetryGeneration + 1
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.automation_alert_deliveries set status = 'pending', diagnostic = null, cycle_attempts = 0, retry_generation = ?, updated_at = ? where id = ?`,
			generation, now, delivery.ID); err != nil {
			return err
		}
		var job any = DeliverAlertEmail{Delivery: delivery.UUID, Generation: generation}
		if delivery.Channel == pushChannel {
			job = DeliverAlertPush{Delivery: delivery.UUID, Generation: generation}
		}
		if err := outbox.Dispatch(ctx, job); err != nil {
			return err
		}
		alert, err := db.SelectOne[string](ctx, `select uuid::text from public.automation_alerts where id = ?`, in.Alert.ID)
		if err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "alert.delivery_retried", Organization: &organization, Actor: &in.User.ID, SubjectUUID: alert,
			Details: map[string]any{"delivery_uuid": delivery.UUID, "retry_generation": generation}})
	})
	if err != nil {
		return web.Fail(err)
	}
	if answer != nil {
		return answer
	}

	response := web.JSON(map[string]any{"data": map[string]string{"status": "pending"}})
	response.Status = http.StatusAccepted

	return response
}

// AlertsOf are those of the alerts that belong to the organization and to one of the devices.
func AlertsOf(ctx context.Context, organization int64, alerts, devices []string) ([]string, error) {
	return db.Select[string](ctx, `select a.uuid::text as uuid from public.automation_alerts a
		where a.organization_id = ? and a.uuid = any(?::uuid[]) and `+ofAnyDevice, organization, alerts, devices, devices, devices)
}
