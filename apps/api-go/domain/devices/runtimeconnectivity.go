package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/audit"
	"app/support/php"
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
}

const episodeAlertColumns = `id, uuid::text as uuid, episode, kind, severity, cause, stopped_reason, activation_transition_id as activation,
	clear_transition_id as clear, cleared_at, last_seen_at`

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
	switch p.or("affected_device_uuids", []any{}).(type) {
	case []any, map[string]any:
	default:
		return nil, errMalformed
	}
	// A hosted organization's gateway episode is resolved through its billing account's
	// pipes (spec 031, ADR-039): pipes are not ported.
	if subject["pipe_organization_uuid"] != nil {
		return nil, &laterPart{"a hosted gateway's episode"}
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
	type found struct {
		ID   int64
		Name string
	}
	var subjects []found
	var key string
	switch kind {
	case "device":
		device, err := part("device_uuid")
		if err != nil {
			return nil, err
		}
		key = "device:" + device
		subjects, err = db.Select[found](ctx, `select id, name from public.devices where organization_id = ? and uuid = ? limit 1`, organization.ID, device)
		if err != nil {
			return nil, err
		}
	case "gateway":
		edge, err := part("edge_node_id")
		if err != nil {
			return nil, err
		}
		connection, err := part("connection_uuid")
		if err != nil {
			return nil, err
		}
		key = "gateway:" + connection + "/" + edge
		subjects, err = db.Select[found](ctx, `select id, name from public.sparkplug_gateways where organization_id = ? and edge_node_id = ?
			and sparkplug_connection_id in (select id from public.sparkplug_connections where organization_id = ? and uuid = ?) limit 1`,
			organization.ID, edge, organization.ID, connection)
		if err != nil {
			return nil, err
		}
	case "source":
		adapter, err := part("adapter_uuid")
		if err != nil {
			return nil, err
		}
		key = "source:" + adapter
		subjects, err = db.Select[found](ctx, `select id, name from public.device_adapters where organization_id = ? and uuid = ? limit 1`, organization.ID, adapter)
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
		id, err = db.SelectOne[int64](ctx, `insert into public.automation_alerts (uuid, organization_id, kind, severity, episode, episode_key, `+spec.column+`, activated_at,
			cause, offline_since, last_seen_at, last_observed_at, threshold_seconds, threshold_automatic, reporting_interval_seconds, poll_interval_seconds, grace_seconds, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, 'warning', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			organization.ID, spec.kind, episode, key, subjects[0].ID, activated, cause, since, heard, observed, seconds("offline_after_seconds"), automatic,
			seconds("reporting_interval_seconds"), seconds("poll_interval_seconds"), seconds("grace_seconds"), now, now)
		if err != nil {
			return nil, err
		}
		affected, err := p.need("affected_device_uuids")
		if err != nil {
			return nil, err
		}
		uuids := []string{}
		collect := func(value any) error {
			text, err := bound(value)
			if err != nil {
				return err
			}
			if text != nil {
				uuids = append(uuids, text.(string))
			}

			return nil
		}
		switch affected := affected.(type) {
		case []any:
			for _, value := range affected {
				if err := collect(value); err != nil {
					return nil, err
				}
			}
		case map[string]any:
			for _, value := range affected {
				if err := collect(value); err != nil {
					return nil, err
				}
			}
		default:
			return nil, errMalformed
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
	if err := recordEpisode(ctx, alert, organization.ID, organization.UUID, transition, subjects[0].Name, at, now); err != nil {
		return nil, err
	}

	return done(), audit.Record(ctx, audit.Entry{Action: "alert." + transition, Organization: &organization.ID, SubjectUUID: alert.UUID, Details: map[string]any{
		"episode": alert.Episode, "kind": alert.Kind, "cause": alert.Cause, "stopped_reason": alert.StoppedReason,
	}})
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

// nullable is an empty text as null.
func nullable(text string) any {
	if text == "" {
		return nil
	}

	return text
}
