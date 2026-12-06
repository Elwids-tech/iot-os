// Package adapters is what an organization's adapter runtime tells the platform (the
// PHP application's DeviceAdapters domain; specs 008, 020 and 038).
package adapters

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// What an adapter runtime reports about one adapter (AdapterController::event): a
// preview of a new source, health, a poll run, a failure, outcome counts, and for an
// OPC UA source its connection's state, the points the server refuses and a changed
// server certificate. The runtime signs with its tenant's token and takes 204 or 422
// as accepted; anything else it sends again where the report matters.
//
// A report is applied in one transaction with its adapter's row held, so two reports
// about one adapter never overwrite each other's part of its health.

// bodyLimit is the longest report taken.
const bodyLimit = 1 << 20

// candidateLimit is the most undecided sources kept for one adapter.
const candidateLimit = 1000

// answer is a report's answer where it is not 204.
type answer struct {
	status  int
	message string
}

func (a *answer) Error() string { return a.message }

type reportedAdapter struct {
	ID             int64
	UUID           string
	OrganizationID int64
	Source         *string
	Health         *string
	PollState      *string
	Applied        *string
	Desired        *string
	ConnectionID   *int64
}

// Reporter is the guard of an adapter runtime's routes. The PHP application takes a
// body up to its post_max_size and then finds a report over a mebibyte no route at
// all, so the framework's own limit, which answers 413, is moved out of the way and
// the handler measures the report.
type Reporter struct{}

func (Reporter) Handle(r *web.Request, next web.Next) *web.Response {
	limits := r.Limits()
	limits.Fields, limits.Body = web.NoLimit, 26<<20
	r.SetLimits(limits)

	return next(r)
}

// ReceiveEvent answers POST /internal/adapters/events.
func ReceiveEvent(r *web.Request) *web.Response {
	ctx := r.Context()
	body, tooLong, err := bodyOf(r, bodyLimit)
	if !settings.From(ctx).Adapters || tooLong {
		return api.Message(http.StatusNotFound, "")
	}
	if err != nil {
		return web.Fail(err)
	}

	// The tenant is looked for by what the header says, which the database reads as a
	// UUID: one that is none is an error there, as it is in the PHP application.
	named := r.Header.Get("X-Adapter-Tenant")
	if named == "" {
		return api.Message(http.StatusUnauthorized, "")
	}
	if !api.IsUUID(named) {
		return api.ServerError()
	}
	type tenant struct {
		OrganizationID int64
		RuntimeToken   string
	}
	tenants, err := db.Select[tenant](ctx, `select organization_id, runtime_token from public.device_adapter_tenants where uuid = ? limit 1`, named)
	if err != nil {
		return web.Fail(err)
	}
	if len(tenants) == 0 {
		return api.Message(http.StatusUnauthorized, "")
	}
	token, err := crypt.DecryptString(ctx, tenants[0].RuntimeToken)
	if err != nil {
		return web.Fail(err)
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(api.Bearer(r.Header.Get("Authorization")))) != 1 {
		return api.Message(http.StatusUnauthorized, "")
	}

	fields := fieldsOf(r, body)
	if invalid := validate(fields, eventRules(get(fields, "kind"))); invalid.Any() {
		return invalid.Response()
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		return apply(ctx, tenants[0].OrganizationID, fields, date.Now(ctx).UTC().Truncate(time.Second))
	})
	var answered *answer
	switch {
	case errors.As(err, &answered):
		return api.Message(answered.status, answered.message)
	case err != nil:
		return web.Fail(err)
	}

	return web.NoContent()
}

// bodyOf reads a report, and says whether it is longer than the route takes. A body
// the framework itself finds too long is too long here too.
func bodyOf(r *web.Request, limit int64) (body []byte, tooLong bool, err error) {
	body, err = io.ReadAll(io.LimitReader(r.Body, limit+1))
	var refused *web.Error
	if errors.As(err, &refused) && refused.Status == http.StatusRequestEntityTooLarge {
		return nil, true, nil
	}

	return body, int64(len(body)) > limit, err
}

// fieldsOf is a report's fields as the PHP application's middleware leaves them: text
// trimmed and blank text null, at any depth. A body that is not JSON has none.
func fieldsOf(r *web.Request, body []byte) *php.Object {
	if r.IsJSON() && len(bytes.TrimSpace(body)) > 0 {
		if decoded, isJSON := php.Decode(body); isJSON {
			if fields, isArray := php.ObjectOf(cleaned(decoded)); isArray {
				return fields
			}
		}
	}

	return php.NewObject()
}

func cleaned(value php.Value) php.Value {
	switch value := value.(type) {
	case string:
		if value = strings.Trim(value, " \t\n\r\x00\x0B"); value == "" {
			return nil
		}

		return value
	case php.List:
		for i, item := range value {
			value[i] = cleaned(item)
		}
	case *php.Object:
		for key, item := range value.Values {
			value.Values[key] = cleaned(item)
		}
	}

	return value
}

// get is `$array[$key] ?? null` of anything.
func get(value php.Value, key string) php.Value {
	if inside, isArray := php.ObjectOf(value); isArray {
		found, _ := inside.Get(key)

		return found
	}

	return nil
}

// or is `$a ?? $b`.
func or(value, fallback php.Value) php.Value {
	if value == nil {
		return fallback
	}

	return value
}

// stored reads a json column as PHP holds it: an array, empty where there is none.
func stored(column *string) *php.Object {
	if column != nil {
		if decoded, isJSON := php.Decode([]byte(*column)); isJSON {
			if array, isArray := php.ObjectOf(decoded); isArray {
				return array
			}
		}
	}

	return php.NewObject()
}

// spread is `[...$array]`: text keys keep their place and numbered ones are numbered
// again from nought.
func spread(value php.Value) *php.Object {
	out := php.NewObject()
	inside, isArray := php.ObjectOf(value)
	if !isArray {
		return out
	}
	next := 0
	for _, key := range inside.Keys {
		if php.IntegerKey(key) {
			out.Set(strconv.Itoa(next), inside.Values[key])
			next++
		} else {
			out.Set(key, inside.Values[key])
		}
	}

	return out
}

// list is an array's values in order.
func list(value php.Value) php.List {
	inside, isArray := php.ObjectOf(value)
	if !isArray {
		return php.List{}
	}
	values := make(php.List, len(inside.Keys))
	for i, key := range inside.Keys {
		values[i] = inside.Values[key]
	}

	return values
}

// document is an array as a model's json cast stores it.
func document(array *php.Object) string { return php.EncodeStored(php.Array(array), false) }

// bind is a value as PHP gives it to a query: text and numbers as text, true as 1 and
// false as 0. An array cannot be written.
func bind(value php.Value) (any, error) {
	switch value := value.(type) {
	case nil:
		return nil, nil
	case bool:
		if value {
			return "1", nil
		}

		return "0", nil
	case php.List, *php.Object:
		return nil, errors.New("an array where the adapter report needs a value")
	}

	return phpString(value), nil
}

// stamp is PHP's `toIso8601String()` of a time.
func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05+00:00") }

// wallClock is a time a report names as the PHP application writes it to a column: as
// the report's own clock reads, to the second. Nothing where the report names none.
func wallClock(value php.Value) (any, error) {
	if !truthy(value) {
		return nil, nil
	}
	text, isText := value.(string)
	at, valid := parseTime(text)
	if !isText || !valid {
		return nil, errors.New("an adapter report names a time that cannot be read")
	}

	return at.Format("2006-01-02 15:04:05"), nil
}

func characters(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}

	return text
}

func apply(ctx context.Context, organization int64, fields *php.Object, now time.Time) error {
	adapters, err := db.Select[reportedAdapter](ctx, `select id, uuid::text as uuid, organization_id, source::text as source, health::text as health,
		poll_state::text as poll_state, applied_revision_uuid::text as applied, desired_revision_uuid::text as desired, adapter_connection_id as connection_id
		from public.device_adapters where organization_id = ? and uuid = ? limit 1 for update`, organization, get(fields, "adapter_uuid"))
	if err != nil {
		return err
	}
	if len(adapters) == 0 {
		return &answer{http.StatusNotFound, "No query results for model [" + php.DeviceAdapter + "]."}
	}
	adapter := &adapters[0]
	// A report about a revision the adapter no longer runs is out of date.
	if revision, named := get(fields, "revision_uuid").(string); named &&
		(adapter.Applied == nil || *adapter.Applied != revision) && (adapter.Desired == nil || *adapter.Desired != revision) {
		return nil
	}

	switch kind := get(fields, "kind"); kind {
	case "connection_status", "refused_points", "server_certificate":
		return adapter.connectionReport(ctx, kind.(string), fields, now)
	case "sample":
		return adapter.sample(ctx, fields, now)
	case "health":
		return adapter.changeHealth(ctx, now, func(health *php.Object) {
			for _, key := range []string{"source_connected", "upstream_connected", "source_state"} {
				if value, sent := fields.Get(key); sent {
					health.Set(key, value)
				}
			}
			health.Set("checked_at", stamp(now))
		})
	case "poll_run":
		return adapter.pollRun(ctx, fields, now)
	case "failure":
		return adapter.failure(ctx, fields, now)
	case "outcomes":
		return adapter.outcomes(ctx, fields, now)
	}
	// An OPC UA source has no decoder: its runtime says what went wrong itself.
	diagnostic := "A message failed decoding or profile validation. Test a representative sample to inspect the error."
	if message, said := get(fields, "message").(string); said && get(stored(adapter.Source), "type") == "opcua" {
		diagnostic = message
	}

	return adapter.diagnose(ctx, diagnostic, now)
}

func (a *reportedAdapter) changeHealth(ctx context.Context, now time.Time, change func(health *php.Object)) error {
	health := spread(php.Array(stored(a.Health)))
	change(health)
	_, err := db.Exec(ctx, `update public.device_adapters set health = ?::json, updated_at = ? where id = ?`, document(health), now, a.ID)

	return err
}

func (a *reportedAdapter) diagnose(ctx context.Context, diagnostic string, now time.Time) error {
	_, err := db.Exec(ctx, `update public.device_adapters set diagnostic = ?, updated_at = ? where id = ? and diagnostic is distinct from ?`,
		diagnostic, now, a.ID, diagnostic)

	return err
}

// sample is a message from a source the adapter has no device for yet: the source is
// kept as a candidate with the newest preview.
func (a *reportedAdapter) sample(ctx context.Context, fields *php.Object, now time.Time) error {
	source, _ := get(fields, "source_device_id").(string)
	given, _ := get(fields, "sparkplug_device_id").(string)
	digest := sha256.Sum256([]byte(source))
	expected := "src-" + hex.EncodeToString(digest[:])[:32]
	if subtle.ConstantTimeCompare([]byte(expected), []byte(given)) != 1 {
		return &answer{http.StatusUnprocessableEntity, ""}
	}
	type counted struct {
		Known bool
		Kept  int64
	}
	candidates, err := db.SelectOne[counted](ctx, `select exists (select 1 from public.device_adapter_candidates where device_adapter_id = ? and source_device_id = ?) as known,
		(select count(*) from public.device_adapter_candidates where device_adapter_id = ?) as kept`, a.ID, source, a.ID)
	if err != nil {
		return err
	}
	if !candidates.Known && candidates.Kept >= candidateLimit {
		return nil
	}
	preview := spread(get(fields, "preview"))
	preview.Set("retained", or(get(fields, "retained"), false))
	if _, err := db.Exec(ctx, `insert into public.device_adapter_candidates
		(uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?::json, ?, ?, ?)
		on conflict (device_adapter_id, source_device_id) do update set sparkplug_device_id = excluded.sparkplug_device_id,
			preview = excluded.preview, last_seen_at = excluded.last_seen_at, updated_at = excluded.updated_at`,
		a.OrganizationID, a.ID, source, expected, document(preview), now, now, now); err != nil {
		return err
	}

	return a.changeHealth(ctx, now, func(health *php.Object) { health.Set("last_message_at", stamp(now)) })
}

// pollRun is one run of a polling source (PollingService::record): the run is kept by
// its id, and the adapter remembers where polling stands.
func (a *reportedAdapter) pollRun(ctx context.Context, fields *php.Object, now time.Time) error {
	values := make([]any, 0, 16)
	for _, column := range []struct {
		key      string
		fallback php.Value
		time     bool
	}{
		{key: "run_id"}, {key: "revision_uuid"}, {key: "started_at", time: true}, {key: "finished_at", time: true}, {key: "outcome"}, {key: "http_status"},
		{key: "pages", fallback: php.Int(0)}, {key: "records", fallback: php.Int(0)}, {key: "published", fallback: php.Int(0)},
		{key: "failed", fallback: php.Int(0)}, {key: "duplicates", fallback: php.Int(0)}, {key: "cursor_before"}, {key: "cursor_after"},
		{key: "error"}, {key: "next_attempt_at", time: true},
	} {
		value := or(get(fields, column.key), column.fallback)
		if text, isText := value.(string); isText && column.key == "error" {
			value = characters(text, 300)
		}
		bound, err := bind(value)
		if column.time {
			bound, err = wallClock(value)
		}
		if err != nil {
			return err
		}
		values = append(values, bound)
	}
	if _, err := db.Exec(ctx, `insert into public.device_adapter_poll_runs
		(uuid, organization_id, device_adapter_id, run_id, revision_uuid, started_at, finished_at, outcome, http_status, pages, records, published,
		 failed, duplicates, cursor_before, cursor_after, error, next_attempt_at, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		on conflict (device_adapter_id, run_id) do update set organization_id = excluded.organization_id, revision_uuid = excluded.revision_uuid,
			started_at = excluded.started_at, finished_at = excluded.finished_at, outcome = excluded.outcome, http_status = excluded.http_status,
			pages = excluded.pages, records = excluded.records, published = excluded.published, failed = excluded.failed,
			duplicates = excluded.duplicates, cursor_before = excluded.cursor_before, cursor_after = excluded.cursor_after, error = excluded.error,
			next_attempt_at = excluded.next_attempt_at, updated_at = excluded.updated_at`,
		append(append([]any{a.OrganizationID, a.ID}, values...), now, now)...); err != nil {
		return err
	}

	state := php.NewObject()
	state.Set("state", or(get(fields, "state"), "polling"))
	state.Set("reason", get(fields, "reason"))
	state.Set("next_run_at", get(fields, "next_attempt_at"))
	state.Set("last_run_at", or(get(fields, "finished_at"), get(fields, "started_at")))
	// The cursor moves only with a run that says where it got to.
	cursor := get(stored(a.PollState), "cursor")
	if after, sent := fields.Get("cursor_after"); sent {
		moved := php.NewObject()
		moved.Set("value", after)
		moved.Set("kind", get(get(stored(a.Source), "cursor"), "kind"))
		moved.Set("committed_at", get(fields, "committed_at"))
		moved.Set("run_id", get(fields, "run_id"))
		cursor = moved
	}
	state.Set("cursor", cursor)
	_, err := db.Exec(ctx, `update public.device_adapters set poll_state = ?::json, updated_at = ? where id = ?`, document(state), now, a.ID)

	return err
}

// written is a value as a delivery keeps it: an array as JSON, anything else as PHP
// gives it to a query.
func written(value php.Value) any {
	if isArray(value) {
		return php.EncodeStored(value, true)
	}
	bound, _ := bind(value)

	return bound
}

// failureDiagnostic is what an adapter says after a message it could not turn into
// readings.
const failureDiagnostic = "A message failed decoding or profile validation. Open Activity to see it and add it as a test sample."

// failure is a message the adapter could not decode or that broke its profile
// (AdapterReports::failure). It is kept once, by the report's id.
func (a *reportedAdapter) failure(ctx context.Context, fields *php.Object, now time.Time) error {
	reason, _ := get(fields, "reason").(string)
	if reason != "decode_failed" && reason != "validation_failed" {
		return &answer{http.StatusUnprocessableEntity, ""}
	}
	report, _ := get(fields, "report_id").(string)
	input := get(fields, "input")
	var received any = now
	if sent := get(fields, "received_at"); sent != nil {
		at, err := wallClock(sent)
		if err != nil || at == nil {
			return errors.New("an adapter report names a time that cannot be read")
		}
		received = at
	}
	// The payload's length is counted where it is base64, as the adapter sends it.
	payload := or(get(input, "payload_base64"), "")
	if isArray(payload) {
		return errors.New("an adapter report's payload is an array")
	}
	text, _ := get(fields, "error").(string)
	var kept any
	if input != nil {
		kept = php.EncodeStored(input, true)
	}
	if _, err := db.Exec(ctx, `insert into public.device_adapter_deliveries
		(uuid, organization_id, device_adapter_id, report_id, kind, reason, source, received_at, path, content_type, size, delivery_id, error, input, created_at)
		values (gen_random_uuid(), ?, ?, ?, 'failed', ?, ?, ?, ?, ?, ?, ?, ?, ?::json, ?) on conflict do nothing`,
		a.OrganizationID, a.ID, characters("runtime:"+report, 80), reason, or(get(fields, "source"), "mqtt"), received,
		written(or(get(get(input, "http"), "path"), get(input, "topic"))), written(get(get(input, "http"), "contentType")),
		base64Length(phpString(payload)), written(get(fields, "delivery_id")), characters(text, 300), kept, now); err != nil {
		return err
	}
	if err := a.diagnose(ctx, failureDiagnostic, now); err != nil {
		return err
	}

	return a.trim(ctx)
}

// trim keeps an adapter's newest hundred deliveries of each kind.
func (a *reportedAdapter) trim(ctx context.Context) error {
	for _, kind := range []string{"sample", "rejected", "failed"} {
		if _, err := db.Exec(ctx, `delete from public.device_adapter_deliveries where device_adapter_id = ? and kind = ? and id <= (
			select id from public.device_adapter_deliveries where device_adapter_id = ? and kind = ? order by received_at desc, id desc offset 100 limit 1)`,
			a.ID, kind, a.ID, kind); err != nil {
			return err
		}
	}

	return nil
}

// base64Length is `strlen(base64_decode($text, true) ?: ”)`: the bytes strict base64
// decodes to, and none where it is not base64.
func base64Length(text string) int {
	symbols, padding := 0, 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		case c == '=':
			padding++
		case padding > 0:
			return 0
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			symbols++
		default:
			return 0
		}
	}
	if symbols%4 == 1 || (padding > 0 && (padding > 2 || (symbols+padding)%4 != 0)) {
		return 0
	}

	return symbols * 3 / 4
}

// outcomes are what an adapter counts between reports.
var outcomes = []string{
	"accepted", "unauthenticated", "stale_signature", "too_large", "rate_limited", "paused", "broker_unavailable", "bad_request",
	"decoded", "decode_failed", "validation_failed", "duplicate", "historical",
}

// countLimit is the most one report adds to one count.
const countLimit = 1000000

// outcomes adds a report's counts to the adapter's hour (AdapterDiagnostics::addCounts),
// once for each report id.
func (a *reportedAdapter) outcomes(ctx context.Context, fields *php.Object, now time.Time) error {
	report, _ := get(fields, "report_id").(string)
	bucket, _ := get(fields, "bucket").(string)
	at, valid := parseTime(bucket)
	if !valid {
		return errors.New("an adapter report names a time that cannot be read")
	}
	counts := spread(get(fields, "counts"))
	for _, outcome := range counts.Keys {
		if _, isNumber := numeric(counts.Values[outcome]); !isNumber {
			counts.Delete(outcome)
		}
	}

	return a.count(ctx, "runtime:"+report, at, counts, now)
}

// count adds counts to the adapter's hour, once for each report (the PHP
// application's AdapterDiagnostics::addCounts).
func (a *reportedAdapter) count(ctx context.Context, report string, at time.Time, counts *php.Object, now time.Time) error {
	first, err := db.Exec(ctx, `insert into public.device_adapter_reports (report_id, created_at) values (?, ?) on conflict do nothing`, report, now)
	if err != nil {
		return err
	}
	if added, err := first.RowsAffected(); err != nil || added == 0 {
		return err
	}
	for _, outcome := range counts.Keys {
		count := min(whole(counts.Values[outcome]), countLimit)
		if count <= 0 || !contains(outcomes, outcome) {
			continue
		}
		if _, err := db.Exec(ctx, `insert into public.device_adapter_outcome_counts as counted (device_adapter_id, organization_id, bucket, outcome, count)
			values (?, ?, ?, ?, ?) on conflict (device_adapter_id, bucket, outcome) do update set count = counted.count + excluded.count`,
			a.ID, a.OrganizationID, at.Format("2006-01-02 15:00:00"), outcome, count); err != nil {
			return err
		}
	}

	return nil
}
