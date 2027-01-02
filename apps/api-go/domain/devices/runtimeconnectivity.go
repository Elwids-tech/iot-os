package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/audit"
	"app/support/php"
	"app/support/rules"
)

// device.connectivity.v1 (the PHP application's ConnectivityProjector and
// EventRecorder::connectivity; spec 018): one alert per episode of a device, gateway
// or adapter source, keyed by `<subject key>#<episode>`, with the event log and the
// audit trail. Nobody is notified from here.

// episodeKinds is the alert kind of each subject, with the column that names it.
var episodeKinds = map[string]struct{ kind, column, title string }{
	"device":  {"device_offline", "subject_device_id", "Device offline"},
	"gateway": {"gateway_offline", "subject_gateway_id", "Gateway offline"},
	"source":  {"connection_lost", "subject_adapter_id", "Connection lost"},
}

// episodeCauses is how a cause reads in the event log.
var episodeCauses = map[string]string{
	"death_certificate": "death certificate", "missed_check_in": "missed check-in", "gateway_offline": "gateway offline", "source_disconnected": "connection lost",
}

// movedReason is the stop reason set on a moved device's open alerts at cutover (spec
// 031): the runtime's late transitions for such an alert change nothing.
const movedReason = "device_moved"

type episodeAlert struct {
	ID            int64
	UUID          string
	Episode       int64
	Kind          string
	Severity      string
	Cause         *string
	StoppedReason *string
	Activation    *string
	Clear         *string
	ClearedAt     *time.Time
	LastSeenAt    *time.Time
	SuppressedAt  *time.Time
}

const episodeAlertColumns = `id, uuid::text as uuid, episode, kind, severity, cause, stopped_reason, activation_transition_id as activation,
	clear_transition_id as clear, cleared_at, last_seen_at, suppressed_at`

// truthy is PHP's `(bool)` of a request value.
func phpTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case float64:
		return value != 0
	case string:
		return value != "" && value != "0"
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	}

	return true
}

// episodeSubject is the device, gateway or adapter an episode is about.
type episodeSubject struct {
	ID   int64
	Name string
}

// textsOf is an array of text a payload names, blank ones left out.
func textsOf(value any) ([]string, error) {
	var items []any
	switch value := value.(type) {
	case []any:
		items = value
	case map[string]any:
		for _, item := range value {
			items = append(items, item)
		}
	default:
		return nil, errMalformed
	}
	texts := []string{}
	for _, item := range items {
		text, err := bound(item)
		if err != nil {
			return nil, err
		}
		if text != nil {
			texts = append(texts, text.(string))
		}
	}

	return texts, nil
}

// hostedGateway is Pipes::hostedGateway: the gateway of another organization of the
// billing account that an offline episode of the organization's hosted devices names. It
// is found in its own organization, and only when every affected device is the hosted
// organization's and reports through it, so an event can't reach a gateway that serves
// none of them.
func hostedGateway(ctx context.Context, organization int64, owner, connection, edge string, affected []string) ([]episodeSubject, error) {
	if len(affected) == 0 {
		return nil, nil
	}
	owners, err := db.Select[int64](ctx, `select id from public.organizations where uuid = ? and deleted_at is null limit 1`, owner)
	if err != nil || len(owners) == 0 || owners[0] == organization {
		return nil, err
	}
	same, err := SameBillingAccount(ctx, owners[0], organization)
	if err != nil || !same {
		return nil, err
	}
	listed, err := json.Marshal(affected)
	if err != nil {
		return nil, err
	}

	return db.Select[episodeSubject](ctx, `with named as (select distinct value::uuid as uuid from jsonb_array_elements_text(?::jsonb))
		select g.id, g.name from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id
		where g.organization_id = ? and g.edge_node_id = ? and c.organization_id = ? and c.uuid = ? and not exists (
			select 1 from named where not exists (select 1 from public.devices d
				join public.device_discovery_candidates k on k.id = d.device_discovery_candidate_id
				where d.uuid = named.uuid and d.organization_id = ? and k.sparkplug_gateway_id = g.id)) limit 1`,
		string(listed), owners[0], edge, owners[0], connection, organization)
}

// connectivityEpisode applies one transition of an episode. It answers an unknown
// reference when the organization has no such device, gateway or adapter: deleted
// since, or another organization's.
func connectivityEpisode(ctx context.Context, p payload, event string, now time.Time) (map[string]any, error) {
	given, err := p.need("transition")
	if err != nil {
		return nil, err
	}
	transition, _ := given.(string)
	moment, timed := p["at"].(string)
	if (transition != "opened" && transition != "cleared" && transition != "stopped") || !timed {
		return nil, errMalformed
	}
	organizationUUID, err := p.boundNeed("organization_uuid")
	if err != nil {
		return nil, err
	}
	organizations, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `select id, uuid::text as uuid from public.organizations where uuid = ? and deleted_at is null limit 1 for update`, organizationUUID)
	if err != nil {
		return nil, err
	}
	if len(organizations) == 0 {
		return unknownReference(), nil
	}
	organization := organizations[0]

	// Every identity is resolved inside the event's organization (constitution III).
	named, err := p.need("subject")
	if err != nil {
		return nil, err
	}
	subject, isArray := named.(map[string]any)
	if !isArray {
		return nil, errMalformed
	}
	uuids, err := textsOf(p.or("affected_device_uuids", []any{}))
	if err != nil {
		return nil, err
	}
	kind, err := payload(subject).need("kind")
	if err != nil {
		return nil, err
	}
	part := func(key string) (string, error) {
		value, err := payload(subject).boundNeed(key)
		if err != nil {
			return "", err
		}
		text, _ := value.(string)

		return text, nil
	}
	var subjects []episodeSubject
	var key string
	hosted := subject["pipe_organization_uuid"] != nil
	switch {
	case hosted:
		// A hosted organization's gateway episode (spec 031, research R14) names the
		// gateway's own organization. Its alert is the hosted organization's.
		owner, isText := subject["pipe_organization_uuid"].(string)
		if !isText {
			return nil, errMalformed
		}
		connection, err := part("connection_uuid")
		if err != nil {
			return nil, err
		}
		edge, err := part("edge_node_id")
		if err != nil {
			return nil, err
		}
		key = "gateway:" + connection + "/" + edge + "@" + organization.UUID
		if kind == "gateway" {
			if subjects, err = hostedGateway(ctx, organization.ID, owner, connection, edge, uuids); err != nil {
				return nil, err
			}
		}
	case kind == "device":
		device, err := part("device_uuid")
		if err != nil {
			return nil, err
		}
		key = "device:" + device
		subjects, err = db.Select[episodeSubject](ctx, `select id, name from public.devices where organization_id = ? and uuid = ? limit 1`, organization.ID, device)
		if err != nil {
			return nil, err
		}
	case kind == "gateway":
		edge, err := part("edge_node_id")
		if err != nil {
			return nil, err
		}
		connection, err := part("connection_uuid")
		if err != nil {
			return nil, err
		}
		key = "gateway:" + connection + "/" + edge
		subjects, err = db.Select[episodeSubject](ctx, `select id, name from public.sparkplug_gateways where organization_id = ? and edge_node_id = ?
			and sparkplug_connection_id in (select id from public.sparkplug_connections where organization_id = ? and uuid = ?) limit 1`,
			organization.ID, edge, organization.ID, connection)
		if err != nil {
			return nil, err
		}
	case kind == "source":
		adapter, err := part("adapter_uuid")
		if err != nil {
			return nil, err
		}
		key = "source:" + adapter
		subjects, err = db.Select[episodeSubject](ctx, `select id, name from public.device_adapters where organization_id = ? and uuid = ? limit 1`, organization.ID, adapter)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errMalformed
	}
	if len(subjects) == 0 {
		return unknownReference(), nil
	}
	numbered, err := p.need("episode")
	if err != nil {
		return nil, err
	}
	episode := phpInteger(numbered)
	key += "#" + strconv.FormatInt(episode, 10)

	alerts, err := db.Select[episodeAlert](ctx, `select `+episodeAlertColumns+` from public.automation_alerts where episode_key = ? limit 1 for update`, key)
	if err != nil {
		return nil, err
	}
	at, err := reportedTime(moment)
	if err != nil {
		return nil, err
	}
	closing := transition != "opened"
	if len(alerts) > 0 {
		alert := alerts[0]
		if (closing && alert.Clear != nil) || (!closing && alert.Activation != nil) {
			return done(), nil
		}
		// The PHP application ended it when its device moved.
		if alert.StoppedReason != nil && *alert.StoppedReason == movedReason {
			return done(), nil
		}
	}

	// What the transition says of the episode; a value it leaves out is none.
	cause, err := bound(p["cause"])
	if err != nil {
		return nil, err
	}
	instant := func(key string) (*time.Time, error) {
		if p[key] == nil {
			return nil, nil
		}
		at, err := reportedTime(p[key])

		return &at, err
	}
	since, err := instant("offline_since")
	if err != nil {
		return nil, err
	}
	heard, err := instant("last_heard_at")
	if err != nil {
		return nil, err
	}
	observed, err := instant("last_observed_at")
	if err != nil {
		return nil, err
	}
	seconds := func(key string) *int64 {
		if p[key] == nil {
			return nil
		}
		number := phpInteger(p[key])

		return &number
	}
	var automatic *bool
	if p["offline_after_automatic"] != nil {
		is := phpTruthy(p["offline_after_automatic"])
		automatic = &is
	}

	var id int64
	if len(alerts) == 0 {
		// A clear or stop that arrives first is recorded as history: it never invents an activation.
		activated := at
		if closing && since != nil {
			activated = *since
		}
		spec := episodeKinds[kind.(string)]
		judged := uuids
		if spec.kind == "device_offline" {
			judged = []string{rules.String(subject["device_uuid"])}
		}
		severity, err := episodeSeverity(ctx, organization.ID, judged)
		if err != nil {
			return nil, err
		}
		id, err = db.SelectOne[int64](ctx, `insert into public.automation_alerts (uuid, organization_id, kind, severity, episode, episode_key, `+spec.column+`, activated_at,
			cause, offline_since, last_seen_at, last_observed_at, threshold_seconds, threshold_automatic, reporting_interval_seconds, poll_interval_seconds, grace_seconds, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			organization.ID, spec.kind, severity, episode, key, subjects[0].ID, activated, cause, since, heard, observed, seconds("offline_after_seconds"), automatic,
			seconds("reporting_interval_seconds"), seconds("poll_interval_seconds"), seconds("grace_seconds"), now, now)
		if err != nil {
			return nil, err
		}
		if _, err := p.need("affected_device_uuids"); err != nil {
			return nil, err
		}
		listed, err := json.Marshal(uuids)
		if err != nil {
			return nil, err
		}
		if _, err := db.Exec(ctx, `insert into public.automation_alert_devices (automation_alert_id, device_id)
			select ?, id from public.devices where organization_id = ? and uuid in (select value::uuid from jsonb_array_elements_text(?::jsonb))`,
			id, organization.ID, string(listed)); err != nil {
			return nil, err
		}
		if err := suppressMuted(ctx, id, now); err != nil {
			return nil, err
		}
	} else {
		id = alerts[0].ID
		if !closing {
			// The opening arrived after its clear: it brings the episode's true activation time.
			if _, err := db.Exec(ctx, `update public.automation_alerts set activated_at = ?, cause = coalesce(?, cause), offline_since = coalesce(?, offline_since),
				last_seen_at = coalesce(?, last_seen_at), last_observed_at = coalesce(?, last_observed_at), threshold_seconds = coalesce(?, threshold_seconds),
				threshold_automatic = coalesce(?, threshold_automatic), reporting_interval_seconds = coalesce(?, reporting_interval_seconds),
				poll_interval_seconds = coalesce(?, poll_interval_seconds), grace_seconds = coalesce(?, grace_seconds), updated_at = ? where id = ?`,
				at, cause, since, heard, observed, seconds("offline_after_seconds"), automatic, seconds("reporting_interval_seconds"), seconds("poll_interval_seconds"),
				seconds("grace_seconds"), now, id); err != nil {
				return nil, err
			}
		}
	}
	if closing {
		var reason any
		if transition == "stopped" {
			if reason, err = p.boundNeed("stop_reason"); err != nil {
				return nil, err
			}
		}
		if _, err := db.Exec(ctx, `update public.automation_alerts set clear_transition_id = ?, cleared_at = ?, stopped_reason = ?, updated_at = ? where id = ?`,
			event, at, reason, now, id); err != nil {
			return nil, err
		}
	} else {
		if _, err := db.Exec(ctx, `update public.automation_alerts set activation_transition_id = ?, updated_at = ? where id = ?`, event, now, id); err != nil {
			return nil, err
		}
		// History only: the episode already ended, so nothing is recorded as active.
		if len(alerts) > 0 && alerts[0].ClearedAt != nil {
			return done(), nil
		}
	}

	current, err := db.Select[episodeAlert](ctx, `select `+episodeAlertColumns+` from public.automation_alerts where id = ?`, id)
	if err != nil || len(current) == 0 {
		return nil, err
	}
	alert := current[0]
	// The event log hears of a muted alert when its mute ends, if it is still open then.
	if alert.SuppressedAt != nil {
		return done(), auditEpisode(ctx, alert, organization.ID, transition)
	}
	if err := recordEpisode(ctx, alert, organization.ID, organization.UUID, transition, subjects[0].Name, at, now); err != nil {
		return nil, err
	}

	return done(), auditEpisode(ctx, alert, organization.ID, transition)
}

func auditEpisode(ctx context.Context, alert episodeAlert, organization int64, transition string) error {
	return audit.Record(ctx, audit.Entry{Action: "alert." + transition, Organization: &organization, SubjectUUID: alert.UUID, Details: map[string]any{
		"episode": alert.Episode, "kind": alert.Kind, "cause": alert.Cause, "stopped_reason": alert.StoppedReason,
	}})
}

// episodeSeverity is the highest severity set for the devices an episode is about, and
// warning when it names none.
func episodeSeverity(ctx context.Context, organization int64, devices []string) (string, error) {
	listed, err := json.Marshal(devices)
	if err != nil {
		return "", err
	}
	found, err := db.Select[struct{ Overrides, ProfileSettings *string }](ctx, `select distinct d.connectivity_overrides::text as overrides, profile.connectivity_settings::text as profile_settings
		from public.devices d `+profileOfDevice+` where d.organization_id = ? and d.uuid in (select value::uuid from jsonb_array_elements_text(?::jsonb))`, organization, string(listed))
	if err != nil {
		return "", err
	}
	order := []string{"info", "warning", "critical"}
	highest := -1
	for _, device := range found {
		set := connectivityOf(offlineSettingsOf(device.ProfileSettings), offlineSettingsOf(device.Overrides), false, nil).Severity
		highest = max(highest, slices.Index(order, set))
	}
	if highest < 0 {
		return "warning", nil
	}

	return order[highest], nil
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:])
}

// recordEpisode writes a transition to the event log (EventRecorder::connectivity and
// ::record): opened is firing, cleared and stopped resolve it. Envelopes of one
// incident are serialized, also before a row exists, and a firing one that arrives
// after its recovery never reopens the incident.
func recordEpisode(ctx context.Context, alert episodeAlert, organization int64, organizationUUID, transition, subject string, at, now time.Time) error {
	var summary string
	switch transition {
	case "opened":
		cause := "unknown cause"
		if alert.Cause != nil {
			if known, isKnown := episodeCauses[*alert.Cause]; isKnown {
				cause = known
			}
		}
		summary = "Offline: " + cause
		if alert.LastSeenAt != nil {
			summary += "; last seen " + alert.LastSeenAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		summary += "."
	case "cleared":
		summary = "Back online; episode " + strconv.FormatInt(alert.Episode, 10) + "."
	default:
		reason := ""
		if alert.StoppedReason != nil {
			reason = strings.ReplaceAll(*alert.StoppedReason, "_", " ")
		}
		summary = "Monitoring stopped (" + reason + "); episode " + strconv.FormatInt(alert.Episode, 10) + "."
	}
	title := "Offline"
	for _, spec := range episodeKinds {
		if spec.kind == alert.Kind {
			title = spec.title
		}
	}
	title += ": " + subject
	if characters := []rune(title); len(characters) > 255 {
		title = string(characters[:255])
	}
	status := "resolved"
	if transition == "opened" {
		status = "firing"
	}

	return recordNotification(ctx, notice{source: "connectivity", event: alert.UUID + ":" + transition, incident: alert.UUID, organization: organization,
		severity: alert.Severity, status: status, title: title, summary: summary, link: "/organizations/" + organizationUUID + "/alerts/" + alert.UUID,
		occurred: at.UTC().Format("2006-01-02 15:04:05")}, now)
}

// notice is one envelope of the event log (EventRecorder::record): its source, its
// key and its incident's, as the recorder names them before hashing. An organization of
// 0 is none (a service's own alert); labels, when given, are stored as JSON.
type notice struct {
	source, event, incident                string
	organization                           int64
	severity, status, title, summary, link string
	service, environment                   *string
	labels                                 php.Value
	occurred                               string
}

// recorded is what recording an envelope did: the event's row, whether it is new, and
// whether it is active (a firing envelope after its recovery is not).
type recorded struct {
	ID      int64
	Created bool
	Active  bool
}

// recordNotification is EventRecorder::record without its email, which neither the
// runtime's connectivity nor its workflow transitions ask for. Envelopes of one
// incident are serialized, also before a row exists, and a firing one that arrives
// after its recovery never reopens the incident.
func recordNotification(ctx context.Context, n notice, now time.Time) error {
	_, err := recordEvent(ctx, n, now)

	return err
}

// recordEvent records an envelope and says what it did, for the email monitoring
// alerts ask for.
func recordEvent(ctx context.Context, n notice, now time.Time) (recorded, error) {
	eventKey := sha256Hex(n.source + ":" + n.event)
	incidentKey := sha256Hex(n.source + ":" + n.incident)
	lock, err := strconv.ParseInt(incidentKey[:15], 16, 64)
	if err != nil {
		return recorded{}, err
	}
	if _, err := db.Exec(ctx, `select pg_advisory_xact_lock(?)`, lock); err != nil {
		return recorded{}, err
	}
	// The log keeps its times without a zone, in UTC.
	clock := now.UTC().Format("2006-01-02 15:04:05")
	seen, err := db.Select[recorded](ctx, `update public.notification_events set last_seen_at = ?::timestamp, occurrences = occurrences + 1, updated_at = ?::timestamp
		where event_key = ? returning id, false as created, active`, clock, clock, eventKey)
	if err != nil || len(seen) > 0 {
		if len(seen) > 0 {
			return seen[0], err
		}

		return recorded{}, err
	}
	var organization, labels any
	if n.organization != 0 {
		organization = n.organization
	}
	if n.labels != nil {
		labels = php.EncodeStored(n.labels, false)
	}
	// A delayed firing envelope must never reopen a recovered incident.
	made, err := db.Select[recorded](ctx, `insert into public.notification_events (uuid, source, event_key, incident_key, organization_id, severity, status, active, title, summary,
			service, environment, link, labels, occurred_at, last_seen_at, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?,
			?::boolean and not exists (select 1 from public.notification_events where incident_key = ? and status = 'resolved'),
			?, ?, ?, ?, ?, ?::json, ?::timestamp, ?::timestamp, ?::timestamp, ?::timestamp)
		returning id, true as created, active`,
		n.source, eventKey, incidentKey, organization, n.severity, n.status, n.status == "firing", incidentKey, n.title, n.summary,
		n.service, n.environment, nullable(n.link), labels, n.occurred, clock, clock, clock)
	if err != nil {
		return recorded{}, err
	}
	if n.status == "resolved" {
		_, err = db.Exec(ctx, `update public.notification_events set active = false, updated_at = ?::timestamp where incident_key = ? and status = 'firing'`, clock, incidentKey)
	}

	return made[0], err
}

// CloseUnreportedIncidents resolves the active service incidents that are not among
// reported and were last heard of more than two minutes ago, each with an event saying
// its recovery was found afterwards. It returns how many it closed.
func CloseUnreportedIncidents(ctx context.Context, reported []string, now time.Time) (int, error) {
	closed := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		clock := now.UTC().Format("2006-01-02 15:04:05")
		open, err := db.Select[struct {
			ID          int64
			UUID        string
			IncidentKey string
			Severity    string
			Title       string
			Service     *string
			Environment *string
		}](ctx, `select id, uuid::text as uuid, incident_key, severity, title, service, environment from public.notification_events
			where source = 'service' and active and last_seen_at < ?::timestamp - interval '2 minutes' order by id for update`, clock)
		if err != nil {
			return err
		}
		for _, event := range open {
			if slices.Contains(reported, event.IncidentKey) {
				continue
			}
			if _, err := db.Exec(ctx, `update public.notification_events set active = false, updated_at = ?::timestamp where id = ?`, clock, event.ID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `insert into public.notification_events (uuid, source, event_key, incident_key, severity, status, active, title, summary, service, environment,
					occurred_at, last_seen_at, created_at, updated_at)
				values (gen_random_uuid(), 'service', ?, ?, ?, 'resolved', false, ?, ?, ?, ?, ?::timestamp, ?::timestamp, ?::timestamp, ?::timestamp)
				on conflict (event_key) do nothing`,
				sha256Hex("service:reconciled:"+event.UUID), event.IncidentKey, event.Severity, event.Title,
				"Monitoring no longer reports this incident. Recovery time was reconstructed during restart reconciliation.",
				event.Service, event.Environment, clock, clock, clock, clock); err != nil {
				return err
			}
			closed++
		}

		return nil
	})

	return closed, err
}

// nullable is an empty text as null.
func nullable(text string) any {
	if text == "" {
		return nil
	}

	return text
}
