package devices

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/conformance"
	"app/support/php"
	"app/support/rules"
)

// What the runtime reports back (the PHP application's RuntimeController::event and
// ::events, ADR-031). The runtime retries a 5xx and some 4xx for ever and dead-letters
// the other 4xx, so a report that can never be processed answers 422 and one about a
// record that is gone is acknowledged as ignored: neither may block the reports
// behind it.

// eventTypes is every type the PHP application takes.
var eventTypes = []string{
	"connection.presence.v1", "discovery.presence.v1", "discovery.birth.v1", "gateway.presence.v1", "device.presence.v1", "device.applied.v1",
	"device.failed.v1", "device.deactivated.v1", "command.status.v1", "runtime.heartbeat.v1", "retention.cleanup.v1", "workflow.deployment.v1",
	"workflow.suspended.v1", "workflow.transition.v1", "workflow.membership.v1", "automation.intent.v1", "device.connectivity.v1", "usage.data_points.v1",
}

// BatchLimit is the most events one batch may carry; the runtime sends at most 100.
const BatchLimit = 500

// eventError is the answer to one report that cannot be applied.
type eventError struct {
	status  int
	message string
}

func (e *eventError) Error() string { return e.message }

// errMalformed is a payload that can never be processed: the runtime dead-letters it
// with its context.
var errMalformed = &eventError{http.StatusUnprocessableEntity, "The runtime event payload is malformed."}

// laterPart is a part of a ported type that a later phase ports: the whole request is
// refused as not available and nothing of it is kept.
type laterPart struct{ part string }

func (l *laterPart) Error() string { return l.part + " is not ported to this build" }

// payload is a report's payload as PHP holds it: an array by key.
type payload map[string]any

// need is `$p[$key]`: a key that is not there makes the payload malformed.
func (p payload) need(key string) (any, error) {
	value, present := p[key]
	if !present {
		return nil, errMalformed
	}

	return value, nil
}

// or is `$p[$key] ?? $fallback`.
func (p payload) or(key string, fallback any) any {
	if value := p[key]; value != nil {
		return value
	}

	return fallback
}

// bound is a value as PHP gives it to a query: text and numbers as text, and nothing
// else can be written.
func bound(value any) (any, error) {
	switch value := value.(type) {
	case nil:
		return nil, nil
	case string:
		return value, nil
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), nil
	case bool:
		if value {
			return "1", nil
		}

		return "", nil
	}

	return nil, errMalformed
}

// boundNeed is a bound `$p[$key]`.
func (p payload) boundNeed(key string) (any, error) {
	value, err := p.need(key)
	if err != nil {
		return nil, err
	}

	return bound(value)
}

// boundOr is a bound `$p[$key] ?? $fallback`.
func (p payload) boundOr(key string, fallback any) (any, error) { return bound(p.or(key, fallback)) }

// cleaned is a request value after the PHP application's middleware: text trimmed and
// blank text null, at any depth.
func cleaned(value any) any {
	switch value := value.(type) {
	case string:
		if value = strings.Trim(value, " \t\n\r\x00\x0B"); value == "" {
			return nil
		}

		return value
	case []any:
		for i, item := range value {
			value[i] = cleaned(item)
		}
	case map[string]any:
		for key, item := range value {
			value[key] = cleaned(item)
		}
	}

	return value
}

// report is one validated event.
type report struct {
	uuid    string
	kind    string
	payload payload
}

// reportOf checks an event against the PHP application's rules: a UUID, a known type
// and a payload that is an array with something in it.
func reportOf(value any) (report, *api.Invalid) {
	fields, _ := value.(map[string]any)
	invalid := &api.Invalid{}
	var checked report

	uuid, isText := fields["uuid"].(string)
	switch {
	case !authentication.Filled(fields["uuid"]):
		invalid.Add("uuid", "The uuid field is required.")
	case !isText || !api.IsUUID(uuid):
		invalid.Add("uuid", "The uuid field must be a valid UUID.")
	default:
		checked.uuid = uuid
	}

	kind, isText := fields["type"].(string)
	switch {
	case !authentication.Filled(fields["type"]):
		invalid.Add("type", "The type field is required.")
	case !isText || !slices.Contains(eventTypes, kind):
		invalid.Add("type", "The selected type is invalid.")
	default:
		checked.kind = kind
	}

	switch given := cleaned(fields["payload"]).(type) {
	case map[string]any:
		checked.payload = given
	case []any:
		checked.payload = payload{}
		for i, item := range given {
			checked.payload[strconv.Itoa(i)] = item
		}
	default:
		if authentication.Filled(given) {
			invalid.Add("payload", "The payload field must be an array.")
		}
	}
	if !authentication.Filled(fields["payload"]) || (checked.payload != nil && len(checked.payload) == 0) {
		invalid.Add("payload", "The payload field is required.")
	}

	return checked, invalid
}

// refusedLater answers for a type or a part of one that a later phase ports.
func refusedLater(part string) *web.Response {
	return conformance.Refuse("POST /api/internal/devices/events: "+part, conformance.NotPorted)
}

// ReceiveEvent answers POST /internal/devices/events: one report.
func ReceiveEvent(r *web.Request) *web.Response {
	checked, invalid := reportOf(map[string]any(authentication.Fields(r)))
	if invalid.Any() {
		return invalid.Response()
	}
	answer, err := receive(r.Context(), checked)
	if err != nil {
		return failed(err)
	}

	return web.JSON(answer)
}

// failed is the answer to a request a report stopped.
func failed(err error) *web.Response {
	var later *laterPart
	var refused *eventError
	var invalid *invalidReport
	switch {
	case errors.As(err, &invalid):
		// The validator's refusal is the whole request's, in a batch too.
		return invalid.invalid.Response()
	case errors.As(err, &later):
		return refusedLater(later.part)
	case errors.As(err, &refused):
		return api.Message(refused.status, refused.message)
	}

	return web.Fail(err)
}

// ReceiveEvents answers POST /internal/devices/events/batch: reports in stream order.
// They apply in one transaction, each in its own savepoint: a report that can never be
// processed gets its own answer and the others still apply, while anything the runtime
// would retry rolls the whole batch back for it to send again.
func ReceiveEvents(r *web.Request) *web.Response {
	fields := authentication.Fields(r)
	events, isList := fields["events"].([]any)
	invalid := &api.Invalid{}
	switch given := fields["events"]; {
	case !authentication.Filled(given):
		invalid.Add("events", "The events field is required.")
	default:
		if !isList {
			invalid.Add("events", "The events field must be a list.")
		}
		if text, isText := given.(string); isText && utf8.RuneCountInString(text) > BatchLimit {
			invalid.Add("events", "The events field must not be greater than "+strconv.Itoa(BatchLimit)+" characters.")
		} else if authentication.Size(given) > BatchLimit && !isText {
			invalid.Add("events", "The events field must not have more than "+strconv.Itoa(BatchLimit)+" items.")
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	type judged struct {
		report  report
		refusal string
	}
	checked := make([]judged, len(events))
	for i, event := range events {
		one, invalid := reportOf(event)
		if invalid.Any() {
			checked[i].refusal = invalid.First()

			continue
		}
		checked[i].report = one
	}

	results := make([]map[string]any, 0, len(events))
	err := db.Transaction(r, func(ctx context.Context) error {
		for _, one := range checked {
			if one.refusal != "" {
				results = append(results, map[string]any{"status": http.StatusUnprocessableEntity, "message": one.refusal})

				continue
			}
			answer, err := receive(ctx, one.report)
			var refused *eventError
			switch {
			case err == nil:
				answer["status"] = http.StatusOK
				results = append(results, answer)
			case errors.As(err, &refused) && !retried(refused.status):
				results = append(results, map[string]any{"status": refused.status, "message": refused.message})
			default:
				return err
			}
		}

		return nil
	})
	if err != nil {
		return failed(err)
	}

	return web.JSON(map[string]any{"results": results})
}

// retried are the answers the runtime sends a report again for: they belong to the
// whole batch, not to one report in it.
func retried(status int) bool {
	return status < 400 || status >= 500 || slices.Contains([]int{401, 403, 404, 408, 425, 429}, status)
}

// receive applies one report in a transaction of its own (a savepoint inside a batch),
// and reads a failure that is a property of the payload as malformed: SQLSTATE classes
// 22 (data) and 23 (integrity). Connection and serialization failures stay retryable.
func receive(ctx context.Context, one report) (map[string]any, error) {
	var answer map[string]any
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		answer, err = apply(ctx, one)

		return err
	})
	if errors.Is(err, errGone) {
		return unknownReference(), nil
	}
	var database *pgconn.PgError
	if errors.As(err, &database) && (strings.HasPrefix(database.Code, "22") || strings.HasPrefix(database.Code, "23")) {
		return nil, errMalformed
	}

	return answer, err
}

func done() map[string]any  { return map[string]any{"ok": true} }
func stale() map[string]any { return map[string]any{"ok": true, "stale": true} }

// unknownReference is a report about a connection, device or command that was deleted
// after the runtime emitted it. It stays in the inbox and is acknowledged: a 404 would
// make the runtime retry it for ever.
func unknownReference() map[string]any {
	return map[string]any{"ok": true, "ignored": "unknown_reference"}
}

// apply records the report in the inbox and applies it, once.
func apply(ctx context.Context, one report) (map[string]any, error) {
	now := date.Now(ctx).UTC()
	inserted, err := db.Exec(ctx, `insert into public.device_inbox (uuid, type, received_at) values (?, ?, ?) on conflict do nothing`, one.uuid, one.kind, now)
	if err != nil {
		return nil, err
	}
	if fresh, err := inserted.RowsAffected(); err != nil {
		return nil, err
	} else if fresh == 0 {
		return map[string]any{"ok": true, "duplicate": true}, nil
	}

	p := one.payload
	switch one.kind {
	case "runtime.heartbeat.v1":
		if _, err := db.Exec(ctx, `update public.devices set runtime_seen_at = ?, updated_at = ? where applied_configuration_uuid is not null`, now, now); err != nil {
			return nil, err
		}
		_, err := db.Exec(ctx, `update public.sparkplug_gateways set runtime_seen_at = ?, updated_at = ?`, now, now)

		return done(), err
	case "connection.presence.v1":
		return connectionPresence(ctx, p, now)
	case "discovery.presence.v1":
		return sourcePresence(ctx, p, now)
	case "retention.cleanup.v1":
		return retentionCleanup(ctx, p)
	case "usage.data_points.v1":
		// Stored-reading counts per organization and hour (spec 029 US3); no device involved.
		return usageCounts(ctx, p, now)
	case "device.connectivity.v1":
		// Gateway and source episodes name no device, so they come before the device lookup.
		return connectivityEpisode(ctx, p, one.uuid, now)
	case "discovery.birth.v1", "gateway.presence.v1":
		return gatewayReport(ctx, one.kind, p, now)
	case "automation.intent.v1":
		return automationIntent(ctx, p, now)
	case "workflow.deployment.v1", "workflow.suspended.v1", "workflow.transition.v1", "workflow.membership.v1":
		return workflowReport(ctx, one.kind, p, now)
	}

	return deviceReport(ctx, one.kind, p, now)
}

// connectionOf finds a connection by the UUID a payload names.
type reportedConnection struct {
	ID             int64
	OrganizationID int64
	GroupID        string
}

func connectionOf(ctx context.Context, uuid any) (*reportedConnection, error) {
	found, err := db.Select[reportedConnection](ctx, `select id, organization_id, group_id from public.sparkplug_connections where uuid = ? limit 1`, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// connectionPresence: the runtime's connection to a broker came or went, and with it
// every gateway and source behind it.
func connectionPresence(ctx context.Context, p payload, now time.Time) (map[string]any, error) {
	uuid, err := p.boundNeed("connection_uuid")
	if err != nil {
		return nil, err
	}
	connection, err := connectionOf(ctx, uuid)
	if err != nil {
		return nil, err
	}
	if connection == nil {
		return unknownReference(), nil
	}
	presence, err := p.boundNeed("presence")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.sparkplug_gateways set presence = ?, runtime_seen_at = ?, updated_at = ? where sparkplug_connection_id = ?`,
		presence, now, now, connection.ID); err != nil {
		return nil, err
	}
	_, err = db.Exec(ctx, `update public.device_discovery_candidates set presence = ?, updated_at = ?
		where sparkplug_gateway_id in (select id from public.sparkplug_gateways where sparkplug_connection_id = ?)`, presence, now, connection.ID)

	return done(), err
}

type reportedGateway struct {
	ID        int64
	SessionID *string
}

// sourcePresence: a source behind a gateway came or went, within the gateway's
// current session.
func sourcePresence(ctx context.Context, p payload, now time.Time) (map[string]any, error) {
	uuid, err := p.boundNeed("connection_uuid")
	if err != nil {
		return nil, err
	}
	connection, err := connectionOf(ctx, uuid)
	if err != nil {
		return nil, err
	}
	if connection == nil {
		return unknownReference(), nil
	}
	edge, err := p.boundNeed("edge_node_id")
	if err != nil {
		return nil, err
	}
	gateways, err := db.Select[reportedGateway](ctx, `select id, session_id from public.sparkplug_gateways
		where sparkplug_connection_id = ? and edge_node_id = ? limit 1`, connection.ID, edge)
	if err != nil || len(gateways) == 0 {
		return done(), err
	}
	session, err := p.need("session_id")
	if err != nil {
		return nil, err
	}
	if !same(gateways[0].SessionID, session) {
		return done(), nil
	}
	received, err := p.boundNeed("received_at")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.sparkplug_gateways set presence = 'online', last_seen_at = ?::timestamptz, runtime_seen_at = ?, updated_at = ? where id = ?`,
		received, now, now, gateways[0].ID); err != nil {
		return nil, err
	}
	source, err := p.boundNeed("device_id")
	if err != nil {
		return nil, err
	}
	presence, err := p.boundNeed("presence")
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(ctx, `update public.device_discovery_candidates set presence = ?, last_seen_at = ?::timestamptz, updated_at = ?
		where sparkplug_gateway_id = ? and source_device_id = ? and session_id = ?`, presence, received, now, gateways[0].ID, source, session)

	return done(), err
}

// same is PHP's `===` between a stored text and a payload's value.
func same(stored *string, value any) bool {
	text, isText := value.(string)
	if stored == nil {
		return value == nil
	}

	return isText && text == *stored
}

// retentionCleanup: the runtime finished a cleanup of an organization's readings.
func retentionCleanup(ctx context.Context, p payload) (map[string]any, error) {
	uuid, err := p.boundOr("organization_uuid", "")
	if err != nil {
		return nil, err
	}
	organization, err := db.Select[int64](ctx, `select id from public.organizations where uuid = ? and deleted_at is null limit 1`, uuid)
	if err != nil {
		return nil, err
	}
	if len(organization) == 0 {
		return unknownReference(), nil
	}
	diagnostic, isText := p.or("diagnostic", "").(string)
	if !isText {
		return nil, errMalformed
	}
	if characters := []rune(diagnostic); len(characters) > 2000 {
		diagnostic = string(characters[:2000])
	}

	return done(), audit.Record(ctx, audit.Entry{Action: "retention.cleanup", Organization: &organization[0], Details: map[string]any{
		"status": p.or("status", "failed"), "deleted_rows": phpInteger(p.or("deleted_rows", float64(0))), "diagnostic": diagnostic,
	}})
}

// phpInteger is PHP's `(int)` of a request value.
func phpInteger(value any) int64 {
	switch value := value.(type) {
	case float64:
		return int64(value)
	case bool:
		if value {
			return 1
		}
	case string:
		end := 0
		for end < len(value) && (value[end] >= '0' && value[end] <= '9' || end == 0 && (value[end] == '-' || value[end] == '+')) {
			end++
		}
		number, _ := strconv.ParseInt(value[:end], 10, 64)

		return number
	case []any:
		if len(value) > 0 {
			return 1
		}
	case map[string]any:
		return 1
	}

	return 0
}

// gatewayReport: a gateway came or went, or a source behind it announced its metrics.
func gatewayReport(ctx context.Context, kind string, p payload, now time.Time) (map[string]any, error) {
	uuid, err := p.boundOr("connection_uuid", "")
	if err != nil {
		return nil, err
	}
	connection, err := connectionOf(ctx, uuid)
	if err != nil {
		return nil, err
	}
	if connection == nil {
		return unknownReference(), nil
	}
	edge, err := p.boundNeed("edge_node_id")
	if err != nil {
		return nil, err
	}
	// Adapter gateways exist only while their adapter does, so a late death from a deleted adapter is stale.
	collected := strings.HasPrefix(connection.GroupID, "adapters-")
	if !collected {
		if _, err := db.Exec(ctx, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, edge_node_id, name, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) on conflict (sparkplug_connection_id, edge_node_id) do nothing`,
			connection.OrganizationID, connection.ID, edge, edge, now, now); err != nil {
			return nil, err
		}
	}
	gateways, err := db.Select[reportedGateway](ctx, `select id, session_id from public.sparkplug_gateways
		where sparkplug_connection_id = ? and edge_node_id = ? limit 1`, connection.ID, edge)
	if err != nil {
		return nil, err
	}
	if len(gateways) == 0 {
		return stale(), nil
	}
	gateway := gateways[0]

	if kind == "gateway.presence.v1" {
		if gateway.SessionID != nil && *gateway.SessionID != "" && *gateway.SessionID != "0" && !same(gateway.SessionID, p["session_id"]) && p.or("presence", "") != "online" {
			return stale(), nil
		}
		presence, err := p.boundNeed("presence")
		if err != nil {
			return nil, err
		}
		session, err := bound(p["session_id"])
		if err != nil {
			return nil, err
		}
		seen, err := bound(p["last_seen_at"])
		if err != nil {
			return nil, err
		}
		if _, err := db.Exec(ctx, `update public.sparkplug_gateways set runtime_seen_at = ?, presence = ?, session_id = ?,
			last_seen_at = coalesce(?::timestamptz, ?), updated_at = ? where id = ?`, now, presence, session, seen, now, now, gateway.ID); err != nil {
			return nil, err
		}
		if presence != "online" {
			if _, err := db.Exec(ctx, `update public.device_discovery_candidates set presence = ?, updated_at = ? where sparkplug_gateway_id = ?`,
				presence, now, gateway.ID); err != nil {
				return nil, err
			}
		}

		return done(), nil
	}

	session, err := p.boundNeed("session_id")
	if err != nil {
		return nil, err
	}
	received, err := p.boundNeed("received_at")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.sparkplug_gateways set runtime_seen_at = ?, presence = 'online', session_id = ?,
		last_seen_at = ?::timestamptz, updated_at = ? where id = ?`, now, session, received, now, gateway.ID); err != nil {
		return nil, err
	}
	source, err := p.boundOr("device_id", "")
	if err != nil {
		return nil, err
	}
	made, err := db.Exec(ctx, `insert into public.device_discovery_candidates (uuid, organization_id, sparkplug_gateway_id, source_device_id, metrics, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, '[]'::jsonb, ?, ?) on conflict (sparkplug_gateway_id, source_device_id) do nothing`,
		connection.OrganizationID, gateway.ID, source, now, now)
	if err != nil {
		return nil, err
	}
	created, err := made.RowsAffected()
	if err != nil {
		return nil, err
	}
	candidates, err := db.Select[struct {
		ID            int64
		BirthRevision int64
		Metrics       string
	}](ctx, `select id, birth_revision, metrics::text as metrics from public.device_discovery_candidates
		where sparkplug_gateway_id = ? and source_device_id = ? limit 1`, gateway.ID, source)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	candidate := candidates[0]

	reported, err := p.need("metrics")
	if err != nil {
		return nil, err
	}
	var stored any
	if err := json.Unmarshal([]byte(candidate.Metrics), &stored); err != nil {
		return nil, err
	}
	before, err := metricShape(stored)
	if err != nil {
		return nil, err
	}
	after, err := metricShape(reported)
	if err != nil {
		return nil, err
	}
	// A source seen for the first time counts its first birth only when it names a metric:
	// the PHP application reads no revision from the row it has just made.
	changed := before != after || (created == 0 && candidate.BirthRevision == 0)
	revision := candidate.BirthRevision
	if changed {
		revision++
	}
	metrics, err := json.Marshal(reported)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.device_discovery_candidates set presence = 'online', session_id = ?, birth_revision = ?, metrics = ?::jsonb,
		last_seen_at = ?::timestamptz, updated_at = ? where id = ?`, session, revision, string(metrics), received, now, candidate.ID); err != nil {
		return nil, err
	}
	// A collected device whose birth names a reading its data source's map made a command
	// follows it now (spec 040): that reconfiguration is not ported.
	if collected {
		devices, err := db.Select[int64](ctx, `select id from public.devices where device_discovery_candidate_id = ? and lifecycle = 'active' order by id limit 1`, candidate.ID)
		if err != nil {
			return nil, err
		}
		if len(devices) > 0 {
			if err := followsCommandPoints(ctx, devices[0]); err != nil {
				return nil, err
			}
		}
	}

	return done(), nil
}

// metricShape is a birth's metrics as the PHP application compares two births: each
// metric's datatype by its name, in the order of the names.
func metricShape(metrics any) (string, error) {
	var list []any
	switch metrics := metrics.(type) {
	case []any:
		list = metrics
	case map[string]any:
		for _, metric := range metrics {
			list = append(list, metric)
		}
	default:
		return "", errMalformed
	}
	shape := map[string]any{}
	for _, metric := range list {
		fields, isArray := metric.(map[string]any)
		if !isArray {
			return "", errMalformed
		}
		name, named := fields["name"]
		datatype, typed := fields["datatype"]
		if !named || !typed {
			return "", errMalformed
		}
		key, err := bound(name)
		if err != nil || key == nil {
			return "", errMalformed
		}
		shape[key.(string)] = datatype
	}
	names := make([]string, 0, len(shape))
	for name := range shape {
		names = append(names, name)
	}
	sort.Strings(names)
	var written strings.Builder
	for _, name := range names {
		datatype, _ := json.Marshal(shape[name])
		written.WriteString(strconv.Quote(name) + ":" + string(datatype) + ",")
	}

	return written.String(), nil
}

// followsCommandPoints is PointMaps::carryAfterBirth as far as this build goes: a
// collected device on a data source whose running revision reads a building's server
// already follows the map's command points when its applied configuration commands the
// same readings, of the same device type, and nothing is done, as on PHP. Reconfiguring
// one that does not is not ported, and is refused.
func followsCommandPoints(ctx context.Context, device int64) error {
	rows, err := db.Select[struct {
		Lifecycle string
		Applied   *string
		Revision  *string
		Candidate bool
		Metrics   *string
		Current   *string
	}](ctx, `select d.lifecycle, d.applied_configuration_uuid::text as applied,
			(select r.definition::text from public.device_installations i
			   join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
			   join public.device_adapters a on a.id = c.device_adapter_id
			   join public.device_adapter_revisions r on r.uuid = a.applied_revision_uuid
			  where i.device_id = d.id and i.ended_at is null order by i.id limit 1) as revision,
			exists (select 1 from public.device_discovery_candidates k where k.id = d.device_discovery_candidate_id) as candidate,
			(select k.metrics::text from public.device_discovery_candidates k where k.id = d.device_discovery_candidate_id) as metrics,
			(select c.definition::text from public.device_configurations c where c.device_id = d.id and c.uuid = d.applied_configuration_uuid limit 1) as current
		from public.devices d where d.id = ?`, device)
	if err != nil || len(rows) == 0 || rows[0].Revision == nil {
		return err
	}
	found := rows[0]
	revision, _ := php.Decode([]byte(*found.Revision))
	if rules.String(lookupPath(revision, "source", "type")) != "opcua" {
		return nil
	}
	pointMap := lookupPath(revision, "source", "point_map")
	commands := map[string]bool{}
	for _, item := range arrayValues(lookupPath(pointMap, "readings")) {
		if rules.IsArray(lookupPath(item, "command")) {
			commands[rules.String(lookupPath(item, "key"))] = true
		}
	}
	if len(commands) == 0 || found.Lifecycle != "active" || found.Applied == nil {
		return nil
	}
	artifact, err := db.Select[struct{ UUID, Definition string }](ctx, `select uuid::text as uuid, definition::text as definition from public.device_profile_artifacts
		where uuid::text = lower(?) limit 1`, rules.String(lookupPath(revision, "artifact_uuid")))
	if err != nil || len(artifact) == 0 || found.Current == nil || !found.Candidate {
		return err
	}
	// The readings the device's birth names, and what the map would have it command.
	reported := map[string]bool{}
	if found.Metrics != nil {
		birth, _ := php.Decode([]byte(*found.Metrics))
		for _, metric := range arrayValues(birth) {
			reported[rules.String(lookupPath(metric, "name"))] = true
		}
	}
	definition, _ := php.Decode([]byte(artifact[0].Definition))
	var wanted []string
	for _, parameter := range arrayValues(lookupPath(definition, "parameters")) {
		key := rules.String(lookupPath(parameter, "key"))
		if rules.Truthy(lookupPath(parameter, "reports_state")) && rules.String(lookupPath(parameter, "kind")) != "derived" && reported[key] &&
			commands[key] && rules.Truthy(lookupPath(parameter, "accepts_command")) {
			wanted = append(wanted, rules.String(lookupPath(parameter, "uuid")))
		}
	}
	current, _ := php.Decode([]byte(*found.Current))
	var commanding []string
	for _, mapping := range arrayValues(lookupPath(current, "mappings")) {
		if authentication.Filled(lookupPath(mapping, "command_metric")) {
			commanding = append(commanding, rules.String(lookupPath(mapping, "parameter_uuid")))
		}
	}
	sort.Strings(wanted)
	sort.Strings(commanding)
	sameType := rules.String(lookupPath(current, "profile_artifact_uuid")) == artifact[0].UUID
	if slices.Equal(wanted, commanding) && sameType {
		return nil
	}

	return &laterPart{"a collected device's command points"}
}

// arrayValues is an array's values in order, as a collection walks them; none for a
// value that is no array.
func arrayValues(value php.Value) []php.Value {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	values := make([]php.Value, 0, len(object.Keys))
	for _, key := range object.Keys {
		values = append(values, object.Values[key])
	}

	return values
}

// reportedDevice is the device a report names, locked.
type reportedDevice struct {
	ID                       int64
	UUID                     string
	OrganizationID           int64
	Lifecycle                string
	DeploymentGeneration     int64
	DesiredConfigurationUUID *string
	AppliedConfigurationUUID *string
	CandidateID              *int64
	Placed                   bool
}

// deviceReport applies a report about one device: its presence, a command's outcome,
// or the answer to a deployment.
func deviceReport(ctx context.Context, kind string, p payload, now time.Time) (map[string]any, error) {
	deviceUUID, err := p.boundOr("device_uuid", "")
	if err != nil {
		return nil, err
	}
	organizationUUID, err := p.boundOr("organization_uuid", "")
	if err != nil {
		return nil, err
	}
	devices, err := db.Select[reportedDevice](ctx, `select d.id, d.uuid::text as uuid, d.organization_id, d.lifecycle, d.deployment_generation,
		       d.desired_configuration_uuid::text as desired_configuration_uuid, d.applied_configuration_uuid::text as applied_configuration_uuid,
		       d.device_discovery_candidate_id as candidate_id, d.limit_place_at is not null as placed
		  from public.devices d
		 where d.uuid = ? and exists (select 1 from public.organizations o where o.id = d.organization_id and o.uuid = ? and o.deleted_at is null)
		 limit 1 for update of d`, deviceUUID, organizationUUID)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return unknownReference(), nil
	}
	device := devices[0]

	switch kind {
	case "command.status.v1":
		return commandStatus(ctx, device, p, now)
	case "device.presence.v1":
		return devicePresence(ctx, device, p, now)
	}

	return deploymentAnswer(ctx, kind, device, p, now)
}

// sameNumber is PHP's `===` between a stored integer and a payload's value.
func sameNumber(stored int64, value any) bool {
	number, isNumber := value.(float64)

	return isNumber && number == float64(stored) && number == float64(int64(number))
}

// devicePresence: the device came or went, as the configuration it runs saw it.
func devicePresence(ctx context.Context, device reportedDevice, p payload, now time.Time) (map[string]any, error) {
	if p["generation"] != nil && !sameNumber(device.DeploymentGeneration, p["generation"]) {
		return stale(), nil
	}
	if !same(device.AppliedConfigurationUUID, p["configuration_uuid"]) {
		return stale(), nil
	}
	presence, err := p.boundNeed("presence")
	if err != nil {
		return nil, err
	}
	seen, err := bound(p["last_seen_at"])
	if err != nil {
		return nil, err
	}
	diagnostic, err := bound(p["diagnostic"])
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.devices set presence = ?, last_seen_at = coalesce(?::timestamptz, last_seen_at), runtime_seen_at = ?,
		diagnostic = ?, updated_at = ? where id = ?`, presence, seen, now, diagnostic, now, device.ID); err != nil {
		return nil, err
	}
	if device.CandidateID != nil {
		if _, err := db.Exec(ctx, `update public.device_discovery_candidates set presence = ?, last_seen_at = coalesce(?::timestamptz, last_seen_at), updated_at = ?
			where id = ?`, presence, seen, now, *device.CandidateID); err != nil {
			return nil, err
		}
	}

	return done(), nil
}

// settledStatuses are the outcomes a command does not leave.
var settledStatuses = []string{"observed", "failed", "timed_out", "uncertain", "already_at_target", "cancelled"}

// reportedStatuses are the statuses the runtime may report.
var reportedStatuses = []string{"sent", "observed", "failed", "timed_out", "uncertain", "cancelled"}

// commandStatus: a command was sent, or reached its outcome.
func commandStatus(ctx context.Context, device reportedDevice, p payload, now time.Time) (map[string]any, error) {
	commandUUID, err := p.boundOr("command_uuid", "")
	if err != nil {
		return nil, err
	}
	commands, err := db.Select[struct {
		ID        int64
		UUID      string
		Status    string
		CreatedBy *int64
		Confirmed bool
	}](ctx, `select id, uuid::text as uuid, status, created_by, confirmed_at is not null as confirmed
		from public.device_commands where device_id = ? and uuid = ? limit 1`, device.ID, commandUUID)
	if err != nil {
		return nil, err
	}
	if len(commands) == 0 {
		return unknownReference(), nil
	}
	command := commands[0]
	if slices.Contains(settledStatuses, command.Status) {
		return done(), nil
	}
	reported, err := p.need("status")
	if err != nil {
		return nil, err
	}
	status, isText := reported.(string)
	if !isText || !slices.Contains(reportedStatuses, status) {
		return nil, &eventError{http.StatusUnprocessableEntity, ""}
	}
	terminal := status != "sent"
	// A refusal by a building's server or its adapter names its reason (spec 040).
	var reason *string
	if text, isText := p["reason"].(string); isText && status == "failed" {
		if characters := []rune(text); len(characters) > 32 {
			text = string(characters[:32])
		}
		reason = &text
	}
	sent, err := bound(p["sent_at"])
	if err != nil {
		return nil, err
	}
	diagnostic, err := bound(p["diagnostic"])
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.device_commands set status = ?, sent_at = coalesce(?::timestamptz, sent_at), diagnostic = ?, reason = ?,
		completed_at = case when ? then ?::timestamptz end, outstanding_key = case when ? then null else outstanding_key end, updated_at = ?
		where id = ?`, status, sent, diagnostic, reason, terminal, now, terminal, now, command.ID); err != nil {
		return nil, err
	}
	details := map[string]any{"diagnostic": diagnostic}
	if reason != nil && *reason != "" && *reason != "0" {
		details["reason"] = *reason
	}
	if err := audit.Record(ctx, audit.Entry{Action: "command." + status, Organization: &device.OrganizationID, Actor: command.CreatedBy,
		SubjectUUID: command.UUID, Details: details}); err != nil {
		return nil, err
	}
	if command.Confirmed {
		if err := journalCommand(ctx, device, command.ID, now); err != nil {
			return nil, err
		}
	}
	if terminal {
		// An observed command to an override point starts or ends an override (spec 040 FR-018).
		if err := settleOverride(ctx, command.ID); err != nil {
			return nil, err
		}
	}

	return done(), nil
}

// journalCommand is EventJournal::command: a confirmed command's status, once per
// status, in its organization's stream for the applications granted its device
// (ADR-033). The organization's stream row is locked, so sequence numbers are given
// out in commit order.
func journalCommand(ctx context.Context, device reportedDevice, command int64, now time.Time) error {
	rows, err := db.Select[struct {
		UUID          string
		ParameterUUID string
		Value         string
		Status        string
		Diagnostic    *string
		Reason        *string
		Application   *string
		OccurredAt    time.Time
	}](ctx, `select c.uuid::text as uuid, c.parameter_uuid::text as parameter_uuid, c.value::text as value, c.status, c.diagnostic, c.reason,
		       (select a.uuid::text from public.integration_applications a where a.id = c.integration_application_id) as application,
		       coalesce(c.completed_at, c.sent_at, ?::timestamptz) as occurred_at
		  from public.device_commands c where c.id = ?`, now, command)
	if err != nil || len(rows) == 0 {
		return err
	}
	row := rows[0]
	if row.Status == "pending" {
		return nil
	}
	if _, err := db.Exec(ctx, `insert into public.integration_streams (organization_id, sequence) values (?, 0) on conflict do nothing`, device.OrganizationID); err != nil {
		return err
	}
	sequence, err := db.SelectOne[int64](ctx, `select sequence from public.integration_streams where organization_id = ? for update`, device.OrganizationID)
	if err != nil {
		return err
	}
	// One event per status: each status is its own resource, named from the command and the status.
	resource := uuid5(row.UUID, row.Status)
	known, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.integration_events where resource_uuid = ? and type = 'command.status.v1')`, resource)
	if err != nil || known {
		return err
	}
	snapshot, err := json.Marshal(struct {
		CommandUUID     string          `json:"command_uuid"`
		DeviceUUID      string          `json:"device_uuid"`
		ParameterUUID   string          `json:"parameter_uuid"`
		Value           json.RawMessage `json:"value"`
		Status          string          `json:"status"`
		Diagnostic      *string         `json:"diagnostic"`
		Reason          *string         `json:"reason"`
		ApplicationUUID *string         `json:"application_uuid"`
	}{row.UUID, device.UUID, row.ParameterUUID, json.RawMessage(row.Value), row.Status, row.Diagnostic, row.Reason, row.Application})
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
		values (gen_random_uuid(), ?, ?, ?, ?, 'command.status.v1', ?::json, ?, ?)`,
		device.OrganizationID, sequence+1, device.UUID, resource, string(snapshot), row.OccurredAt, now); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.integration_streams set sequence = ? where organization_id = ?`, sequence+1, device.OrganizationID)

	return err
}

// uuid5 is a name-based UUID (version 5) in a namespace that is itself a UUID.
func uuid5(namespace, name string) string {
	space, _ := hex.DecodeString(strings.ReplaceAll(namespace, "-", ""))
	sum := sha1.Sum(append(space, name...))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	text := hex.EncodeToString(sum[:16])

	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}

// deploymentAnswer: the runtime applied, refused or stopped what the device's current
// operation asked for. A report about anything but that operation is stale.
func deploymentAnswer(ctx context.Context, kind string, device reportedDevice, p payload, now time.Time) (map[string]any, error) {
	if !sameNumber(device.DeploymentGeneration, p["generation"]) {
		return stale(), nil
	}
	operations, err := db.Select[struct {
		ID                int64
		UUID              string
		Status            string
		TargetState       string
		ConfigurationUUID *string
	}](ctx, `select id, uuid::text as uuid, status, target_state, configuration_uuid::text as configuration_uuid
		from public.device_operations where device_id = ? and generation = ? limit 1 for update`, device.ID, device.DeploymentGeneration)
	if err != nil {
		return nil, err
	}
	if len(operations) == 0 || operations[0].Status != "pending" {
		return stale(), nil
	}
	operation := operations[0]
	if p["operation_uuid"] != nil && p["operation_uuid"] != operation.UUID {
		return stale(), nil
	}
	configuration, named := p["configuration_uuid"]
	if named {
		// `?:` reads an empty value as none.
		reported := configuration
		if text, isText := reported.(string); reported == false || reported == float64(0) || (isText && text == "0") {
			reported = nil
		}
		if !same(operation.ConfigurationUUID, reported) {
			return stale(), nil
		}
	}
	if kind == "device.applied.v1" && (operation.TargetState != "active" || !same(operation.ConfigurationUUID, configuration)) {
		return stale(), nil
	}
	if kind == "device.deactivated.v1" && operation.TargetState != "inactive" {
		return stale(), nil
	}
	diagnostic, err := bound(p["diagnostic"])
	if err != nil {
		return nil, err
	}

	switch kind {
	case "device.applied.v1":
		if !same(device.DesiredConfigurationUUID, configuration) {
			return nil, &eventError{http.StatusConflict, ""}
		}
		presence, err := p.boundOr("presence", "unknown")
		if err != nil {
			return nil, err
		}
		if _, err := db.Exec(ctx, `update public.devices set applied_configuration_uuid = ?, last_applied_configuration_uuid = ?, applied_generation = deployment_generation,
			deployment_status = 'applied', lifecycle = 'active', presence = ?, diagnostic = null, runtime_seen_at = ?, updated_at = ? where id = ?`,
			configuration, configuration, presence, now, now, device.ID); err != nil {
			return nil, err
		}
	case "device.deactivated.v1":
		if device.DesiredConfigurationUUID != nil {
			return nil, &eventError{http.StatusConflict, ""}
		}
		// The last applied configuration is remembered for a later resume.
		if _, err := db.Exec(ctx, `update public.devices set applied_configuration_uuid = null, applied_generation = null, deployment_status = 'inactive',
			lifecycle = 'deactivated', presence = 'offline', diagnostic = null, updated_at = ? where id = ?`, now, device.ID); err != nil {
			return nil, err
		}
		if err := cancelOutstanding(ctx, device.ID, p["uncertain_command_uuids"], now); err != nil {
			return nil, err
		}
	default:
		refusal, err := p.boundOr("diagnostic", "The runtime rejected the configuration.")
		if err != nil {
			return nil, err
		}
		// The applied configuration and its generation stay, and so do their bindings (ADR-027).
		if _, err := db.Exec(ctx, `update public.devices set deployment_status = 'failed', diagnostic = ?, updated_at = ? where id = ?`, refusal, now, device.ID); err != nil {
			return nil, err
		}
		// Device limit (spec 029 US2): a failed deactivation leaves the device running, so
		// it takes its place back; a failed activation of a device that is not active
		// gives its place up. A failed reconfiguration keeps it.
		switch {
		case operation.TargetState == "inactive" && !device.Placed:
			return nil, &laterPart{"a device taking its place back"}
		case operation.TargetState != "inactive" && device.Lifecycle != "active" && device.Placed:
			if err := releasePlace(ctx, device, now); err != nil {
				return nil, err
			}
		}
	}

	status := "succeeded"
	if kind == "device.failed.v1" {
		status = "failed"
	}
	if _, err := db.Exec(ctx, `update public.device_operations set status = ?, outstanding_key = null, completed_at = ?, diagnostic = ? where id = ?`,
		status, now, diagnostic, operation.ID); err != nil {
		return nil, err
	}
	// A device move waits for this answer (spec 031): moves are not ported.
	moving, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_move_devices where stop_operation_uuid = ? and state = 'stopping' and ?)
		or exists (select 1 from public.device_move_devices where successor_device_id = ? and ?)`,
		operation.UUID, operation.TargetState == "inactive", device.ID, operation.TargetState == "active")
	if err != nil {
		return nil, err
	}
	if moving {
		return nil, &laterPart{"a device move"}
	}
	if _, err := db.Exec(ctx, `update public.devices set state_revision = state_revision + 1, updated_at = ? where id = ?`, now, device.ID); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: kind, Organization: &device.OrganizationID, SubjectUUID: device.UUID, Details: map[string]any{
		"generation": device.DeploymentGeneration, "operation_uuid": operation.UUID, "configuration_uuid": operation.ConfigurationUUID,
	}}); err != nil {
		return nil, err
	}
	if kind == "device.applied.v1" && device.CandidateID != nil {
		if err := followsCommandPoints(ctx, device.ID); err != nil {
			return nil, err
		}
	}

	return done(), nil
}

// cancelOutstanding settles a stopped device's outstanding commands: one never
// confirmed is cancelled, one not yet sent is cancelled unless the runtime says it may
// have gone out, and the rest are uncertain.
func cancelOutstanding(ctx context.Context, device int64, uncertain any, now time.Time) error {
	if _, err := db.Exec(ctx, `update public.device_commands set status = 'cancelled', outstanding_key = null, completed_at = ?,
		diagnostic = 'Unconfirmed command cancelled by deactivation.', updated_at = ?
		where device_id = ? and outstanding_key is not null and status = 'prepared'`, now, now, device); err != nil {
		return err
	}
	if _, isNamed := uncertain.(map[string]any); isNamed {
		uncertain = slices.Collect(func(yield func(any) bool) {
			for _, value := range uncertain.(map[string]any) {
				if !yield(value) {
					return
				}
			}
		})
	}
	if list, isList := uncertain.([]any); isList {
		kept := make([]string, 0, len(list))
		for _, value := range list {
			text, err := bound(value)
			if err != nil {
				return err
			}
			if text != nil {
				kept = append(kept, text.(string))
			}
		}
		named, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.device_commands set status = 'cancelled', outstanding_key = null, completed_at = ?,
			diagnostic = 'Unsent command cancelled by deactivation.', updated_at = ?
			where device_id = ? and outstanding_key is not null and status = 'pending'
			  and uuid not in (select value::uuid from jsonb_array_elements_text(?::jsonb))`, now, now, device, string(named)); err != nil {
			return err
		}
	}
	_, err := db.Exec(ctx, `update public.device_commands set status = 'uncertain', outstanding_key = null, completed_at = ?,
		diagnostic = 'Device deactivated while the command was outstanding.', updated_at = ?
		where device_id = ? and outstanding_key is not null`, now, now, device)

	return err
}

// releasePlace is DeviceLimit::release: the device gives its place back, and the level
// before it did is recorded as at least this month's peak for its billing account.
func releasePlace(ctx context.Context, device reportedDevice, now time.Time) error {
	accounts, err := db.Select[int64](ctx, `select a.id from public.billing_accounts a
		where a.id = (select billing_account_id from public.organizations where id = ?) and a.deleted_at is null for update`, device.OrganizationID)
	if err != nil {
		return err
	}
	if len(accounts) > 0 {
		if _, err := db.Exec(ctx, `insert into public.billing_device_peaks (billing_account_id, month, peak)
			select ?, ?::date, count(*) from public.devices
			 where limit_place_at is not null
			   and organization_id in (select id from public.organizations where billing_account_id = ? and deleted_at is null)
			on conflict (billing_account_id, month) do update set peak = greatest(excluded.peak, public.billing_device_peaks.peak)`,
			accounts[0], now.Format("2006-01")+"-01", accounts[0]); err != nil {
			return err
		}
	}
	_, err = db.Exec(ctx, `update public.devices set limit_place_at = null, updated_at = ? where id = ?`, now, device.ID)

	return err
}
