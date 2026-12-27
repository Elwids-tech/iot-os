package adapters

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/administration"
	"app/domain/devices"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// What a person sees of a data source (spec 020, 038): the PHP application's
// AdapterService::view, AdapterDiagnostics and AdapterConnection::view.

func init() {
	access.Bind(access.Binding{Parameter: "adapter", After: "device-adapters", Table: "device_adapters", Class: php.DeviceAdapter, Organization: "organization_id"})
	access.Bind(access.Binding{Parameter: "connection", After: "adapter-connections", Table: "adapter_connections", Class: php.AdapterConnection, Organization: "organization_id"})
	access.Bind(access.Binding{Parameter: "credential", After: "credentials", Table: "device_adapter_credentials", Class: php.AdapterCredential})
	access.Bind(access.Binding{Parameter: "secret", After: "secrets", Table: "device_adapter_webhook_secrets", Class: php.WebhookSecret})
	access.Bind(access.Binding{Parameter: "candidate", After: "candidates", Table: "device_adapter_candidates", Class: php.AdapterCandidate, Organization: "organization_id"})
	access.Bind(access.Binding{Parameter: "proposal", After: "proposals", Under: "device-adapters", Table: "device_adapter_proposals", Class: php.AdapterProposal})
	devices.CarryAfterBirth = carryAfterBirth
	administration.RedeployWrites = redeployOrganizationWrites
}

// adapterRow is a data source with its json columns as stored.
type adapterRow struct {
	ID               int64
	UUID             string
	OrganizationID   int64
	ArtifactID       int64
	GatewayID        *int64
	Name             string
	DraftRevision    int64
	Code             string
	Fixtures         string
	Source           string
	Secrets          *string
	Applied          *string
	Desired          *string
	Status           string
	Diagnostic       *string
	Health           *string
	IngestID         *string
	PollState        *string
	ConnectionID     *int64
	CreatedAt        *time.Time
	CursorGeneration int64
	CursorStart      *time.Time
}

const adapterColumns = `id, uuid::text as uuid, organization_id, device_profile_artifact_id as artifact_id, sparkplug_gateway_id as gateway_id, name, draft_revision,
	code, fixtures::text as fixtures, source::text as source, secrets, applied_revision_uuid::text as applied, desired_revision_uuid::text as desired, status,
	diagnostic, health::text as health, ingest_id, poll_state::text as poll_state, adapter_connection_id as connection_id, created_at, cursor_generation, cursor_start`

// adapterByID reads a data source, or nil when there is none.
func adapterByID(ctx context.Context, id int64) (*adapterRow, error) {
	found, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// source is the adapter's source settings as the `array` cast reads them.
func (a *adapterRow) source() *php.Object { return stored(&a.Source) }

// sourceType is `$adapter->source['type'] ?? null` as text.
func (a *adapterRow) sourceType() string { text, _ := get(a.source(), "type").(string); return text }

// health is `$adapter->health ?? []`.
func (a *adapterRow) health() *php.Object { return stored(a.Health) }

// secrets opens the `encrypted:array` column: `$adapter->secrets ?? []`.
func (a *adapterRow) secrets(ctx context.Context) (*php.Object, error) {
	return openArray(ctx, a.Secrets)
}

// openArray opens a column the PHP application keeps with the `encrypted:array` cast.
func openArray(ctx context.Context, sealed *string) (*php.Object, error) {
	if sealed == nil {
		return php.NewObject(), nil
	}
	opened, err := crypt.DecryptString(ctx, *sealed)
	if err != nil {
		return nil, err
	}

	return stored(&opened), nil
}

// fixtureList is FixtureList::normalize: always a list, in the order the samples were
// given, also where a stored row kept them as an object with numbered keys.
func fixtureList(value php.Value) php.List {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		numbered := slices.Clone(value.Keys)
		sort.SliceStable(numbered, func(i, j int) bool {
			a, errA := strconv.Atoi(numbered[i])
			b, errB := strconv.Atoi(numbered[j])
			if errA != nil || errB != nil {
				return errA == nil && errB != nil
			}

			return a < b
		})
		out := make(php.List, len(numbered))
		for i, key := range numbered {
			out[i] = value.Values[key]
		}

		return out
	}

	return php.List{}
}

// decoded reads a json column as the `array` cast gives it: null where there is none.
func decoded(column *string) php.Value {
	if column == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*column))

	return value
}

// raw is a value written into an answer as PHP's json_encode writes it.
func raw(value php.Value) json.RawMessage { return json.RawMessage(php.Encode(value)) }

// filled is Laravel's filled(): not null, not blank text, not an empty array.
func filled(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// plural is Str::plural for the words these views count.
func plural(word string, count int64) string {
	if count == 1 {
		return word
	}

	return word + "s"
}

// counted is "3 devices".
func counted(count int64, word string) string {
	return strconv.FormatInt(count, 10) + " " + plural(word, count)
}

// lowerFirst is PHP's lcfirst.
func lowerFirst(text string) string {
	if text == "" || text[0] < 'A' || text[0] > 'Z' {
		return text
	}

	return string(text[0]+('a'-'A')) + text[1:]
}

// forHumans is Carbon's diffForHumans against now: the largest whole unit between the
// two times, "3 hours ago" or "2 days from now".
func forHumans(at, now time.Time) string {
	suffix := " ago"
	earlier, later := at.UTC(), now.UTC()
	if at.After(now) {
		suffix, earlier, later = " from now", later, earlier
	}
	years := later.Year() - earlier.Year()
	months := int(later.Month()) - int(earlier.Month())
	days := later.Day() - earlier.Day()
	hours := later.Hour() - earlier.Hour()
	minutes := later.Minute() - earlier.Minute()
	seconds := later.Second() - earlier.Second()
	if later.Nanosecond() < earlier.Nanosecond() {
		seconds--
	}
	if seconds < 0 {
		seconds += 60
		minutes--
	}
	if minutes < 0 {
		minutes += 60
		hours--
	}
	if hours < 0 {
		hours += 24
		days--
	}
	if days < 0 {
		// The days of the month before the later time's.
		days += time.Date(later.Year(), later.Month(), 0, 0, 0, 0, 0, time.UTC).Day()
		months--
	}
	if months < 0 {
		months += 12
		years--
	}
	unit := func(count int, word string) string { return counted(int64(count), word) + suffix }
	switch {
	case years > 0:
		return unit(years, "year")
	case months > 0:
		return unit(months, "month")
	case days >= 7:
		return unit(days/7, "week")
	case days > 0:
		return unit(days, "day")
	case hours > 0:
		return unit(hours, "hour")
	case minutes > 0:
		return unit(minutes, "minute")
	}

	return unit(seconds, "second")
}

// storedTime is Carbon::parse of a stored time, false where it reads none.
func storedTime(value php.Value) (time.Time, bool) {
	text, isText := value.(string)
	if !isText {
		return time.Time{}, false
	}

	return rules.ParseTime(text)
}

/* ------------------------------------------------------------------ in use */

// inUse is AdapterService::inUse: why the data source cannot be deleted, or nil.
func inUse(ctx context.Context, a *adapterRow) (*string, error) {
	devices, err := db.SelectOne[int64](ctx, `select count(*) from public.device_installations
		where device_adapter_candidate_id in (select id from public.device_adapter_candidates where device_adapter_id = ?)`, a.ID)
	if err != nil {
		return nil, err
	}
	if devices > 0 {
		reason := strconv.FormatInt(devices, 10) + " devices were activated through this adapter."
		if devices == 1 {
			reason = "A device was activated through this adapter."
		}

		return &reason, nil
	}
	if a.GatewayID != nil {
		used, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_onboardings where sparkplug_gateway_id = ?)
			or exists (select 1 from public.devices where device_discovery_candidate_id in
				(select id from public.device_discovery_candidates where sparkplug_gateway_id = ?))`, *a.GatewayID, *a.GatewayID)
		if err != nil {
			return nil, err
		}
		if used {
			reason := "Devices were added from sources this adapter reported."

			return &reason, nil
		}
	}

	return nil, nil
}

/* ------------------------------------------------------------- diagnostics */

// webhookAvailable is WebhookRoutes::available.
func webhookAvailable(ctx context.Context) bool {
	return strings.TrimSpace(settings.From(ctx).WebhookPublicURL) != ""
}

// ingestURL is WebhookRoutes::url: where the vendor delivers, with a URL secret when
// one is given.
func ingestURL(ctx context.Context, a *adapterRow, token string) php.Value {
	if a.IngestID == nil || *a.IngestID == "" || !webhookAvailable(ctx) {
		return nil
	}
	url := strings.TrimRight(settings.From(ctx).WebhookPublicURL, "/") + "/w/" + *a.IngestID
	if token != "" {
		url += "/" + token
	}

	return url
}

// webhookSummary is AdapterDiagnostics::webhook.
func webhookSummary(ctx context.Context, a *adapterRow, now time.Time) (*php.Object, error) {
	out := php.NewObject()
	out.Set("available", webhookAvailable(ctx))
	if a.sourceType() != "webhook" {
		out.Set("ingest_url", nil)
		out.Set("state", nil)
		out.Set("last_delivery_at", nil)
		out.Set("active_secrets", php.Int(0))

		return out, nil
	}
	last := get(a.health(), "last_delivery_at")
	rejected, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_adapter_deliveries
		where device_adapter_id = ? and kind = 'rejected' and received_at >= ?)`, a.ID, wall(now.Add(-time.Hour)))
	if err != nil {
		return nil, err
	}
	state := "receiving"
	if at, readable := storedTime(last); rejected {
		state = "rejecting"
	} else if last == nil {
		state = "no_deliveries"
	} else if readable && at.Before(now.Add(-24*time.Hour)) {
		state = "idle"
	}
	active, err := db.SelectOne[int64](ctx, `select count(*) from public.device_adapter_webhook_secrets
		where device_adapter_id = ? and revoked_at is null and (expires_at is null or expires_at > ?)`, a.ID, wall(now))
	if err != nil {
		return nil, err
	}
	out.Set("ingest_url", ingestURL(ctx, a, ""))
	out.Set("state", state)
	out.Set("last_delivery_at", last)
	out.Set("active_secrets", php.Int(active))

	return out, nil
}

// wall is a time as the PHP application compares it with a `timestamp` column: UTC
// wall-clock time.
func wall(at time.Time) string { return at.UTC().Format("2006-01-02 15:04:05") }

// appliedSourceType is the source type of the revision the adapter runs, or "".
func appliedSourceType(ctx context.Context, a *adapterRow) (string, error) {
	if a.Applied == nil {
		return "", nil
	}
	found, err := db.Select[*string](ctx, `select definition::text from public.device_adapter_revisions where device_adapter_id = ? and uuid = ? limit 1`, a.ID, *a.Applied)
	if err != nil || len(found) == 0 {
		return "", err
	}
	text, _ := get(get(stored(found[0]), "source"), "type").(string)

	return text, nil
}

// pollingSummary is AdapterDiagnostics::polling: nil for a source that does not poll.
func pollingSummary(ctx context.Context, a *adapterRow) (*php.Object, error) {
	if a.sourceType() != "poll" {
		return nil, nil
	}
	state := stored(a.PollState)
	applied, err := appliedSourceType(ctx, a)
	if err != nil {
		return nil, err
	}
	out := php.NewObject()
	switch {
	case applied != "poll":
		out.Set("state", "not_deployed")
	case a.Status == "paused":
		out.Set("state", "stopped")
	default:
		out.Set("state", or(get(state, "state"), "polling"))
	}
	if a.Status == "paused" {
		out.Set("reason", "Paused")
	} else {
		out.Set("reason", get(state, "reason"))
	}
	for _, key := range []string{"next_run_at", "last_run_at", "cursor"} {
		out.Set(key, get(state, key))
	}

	return out, nil
}

// sourceState is AdapterDiagnostics::sourceState: what the source is doing, in words.
func sourceState(a *adapterRow, webhook, polling *php.Object, now time.Time) *php.Object {
	out := php.NewObject()
	switch a.sourceType() {
	case "webhook":
		state, _ := get(webhook, "state").(string)
		labels := map[string]string{"no_deliveries": "No deliveries yet", "receiving": "Receiving", "rejecting": "Rejecting", "idle": "No deliveries in 24 hours"}
		out.Set("state", state)
		out.Set("label", labels[state])
		var detail php.Value
		if at, readable := storedTime(get(webhook, "last_delivery_at")); readable {
			detail = "Last delivery " + forHumans(at, now)
		}
		out.Set("detail", detail)

		return out
	case "poll":
		state, _ := get(polling, "state").(string)
		labels := map[string]string{"not_deployed": "Not deployed", "polling": "Polling", "retrying": "Retrying", "stopped": "Stopped"}
		label, known := labels[state]
		if !known {
			label = "Polling"
		}
		reason := get(polling, "reason")
		if state == "stopped" && filledText(reason) {
			label = "Stopped: " + lowerFirst(rules.String(reason))
		}
		var detail php.Value
		if next := get(polling, "next_run_at"); state == "retrying" && filledText(next) {
			if at, readable := storedTime(next); readable {
				detail = "Next attempt " + forHumans(at, now)
			}
		}
		out.Set("state", state)
		out.Set("label", label)
		out.Set("detail", detail)

		return out
	}
	if a.Applied == nil {
		out.Set("state", "not_deployed")
		out.Set("label", "Not deployed")
		out.Set("detail", nil)

		return out
	}
	health := a.health()
	checked, readable := storedTime(or(get(health, "checked_at"), "2000-01-01"))
	if connected := rules.Truthy(get(health, "source_connected")) && readable && checked.After(now.Add(-30*time.Second)); connected {
		out.Set("state", "connected")
		out.Set("label", "Broker connected")
	} else {
		out.Set("state", "disconnected")
		out.Set("label", "Broker disconnected")
	}
	out.Set("detail", nil)

	return out
}

// filledText is PHP's truthiness of a value used as a condition (`$x ? ... : ...`).
func filledText(value php.Value) bool { return rules.Truthy(value) }

// step is one row of the setup checklist.
func step(name, state string, detail php.Value) *php.Object {
	out := php.NewObject()
	out.Set("step", name)
	out.Set("state", state)
	out.Set("detail", detail)

	return out
}

type revisionRow struct {
	ID          int64
	UUID        string
	Revision    int64
	ContentHash string
	Definition  string
	TestResult  *string
	TestedAt    *time.Time
}

const revisionColumns = `id, uuid::text as uuid, revision, content_hash, definition::text as definition, test_result::text as test_result, tested_at`

// currentRevision is AdapterService::current: the newest revision, or nil.
func currentRevision(ctx context.Context, adapter int64) (*revisionRow, error) {
	found, err := db.Select[revisionRow](ctx, `select `+revisionColumns+` from public.device_adapter_revisions where device_adapter_id = ? order by revision desc limit 1`, adapter)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// activation counts the sources activated and those waiting.
func activation(ctx context.Context, a *adapterRow) (activated, waiting int64, err error) {
	activated, err = db.SelectOne[int64](ctx, `select count(*) from public.device_installations where ended_at is null
		and device_adapter_candidate_id in (select id from public.device_adapter_candidates where device_adapter_id = ?)`, a.ID)
	if err != nil {
		return 0, 0, err
	}
	waiting, err = db.SelectOne[int64](ctx, `select count(*) from public.device_adapter_candidates where device_adapter_id = ? and status = 'discovered'`, a.ID)

	return activated, waiting, err
}

// activateStep is the checklist's last row.
func activateStep(activated, waiting int64, discovered string) *php.Object {
	switch {
	case activated > 0:
		return step("activate", "done", counted(activated, "device")+" active")
	case waiting > 0:
		return step("activate", "waiting", strconv.FormatInt(waiting, 10)+discovered+" "+plural("source", waiting)+" waiting")
	}

	return step("activate", "todo", nil)
}

// deployState is the checklist's deploy row's state.
func deployState(a *adapterRow, deployed bool) string {
	switch {
	case deployed:
		return "done"
	case a.Status == "pending":
		return "waiting"
	case a.Status == "failed":
		return "attention"
	}

	return "todo"
}

// checklist is AdapterDiagnostics::checklist: what to do next.
func checklist(ctx context.Context, a *adapterRow, profileName string, webhook, polling *php.Object) (php.List, error) {
	current, err := currentRevision(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	var test php.Value
	var currentUUID string
	if current != nil {
		test, currentUUID = decoded(current.TestResult), current.UUID
	}
	if a.sourceType() == "opcua" {
		return opcuaChecklist(ctx, a, profileName, test, currentUUID)
	}
	source := a.source()
	var connect *php.Object
	switch a.sourceType() {
	case "webhook":
		switch {
		case whole(get(webhook, "active_secrets")) == 0:
			connect = step("connect", "todo", "Create a secret and paste it into the vendor cloud")
		case rules.Truthy(get(webhook, "last_delivery_at")):
			connect = step("connect", "done", "Deliveries arriving")
		default:
			connect = step("connect", "waiting", "Waiting for the first delivery")
		}
	case "poll":
		saved, err := a.secrets(ctx)
		if err != nil {
			return nil, err
		}
		state, detail := pollConnect(a, saved, polling)
		connect = step("connect", state, detail)
	case "vendor":
		if url := get(source, "url"); filled(url) {
			connect = step("connect", "done", url)
		} else {
			connect = step("connect", "todo", nil)
		}
	default:
		connect = step("connect", "done", "Devices publish to the tenant broker")
	}

	samples, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_adapter_deliveries where device_adapter_id = ? and kind in ('sample', 'failed'))
		or exists (select 1 from public.device_adapter_candidates where device_adapter_id = ?)`, a.ID, a.ID)
	if err != nil {
		return nil, err
	}
	fixtures := int64(len(fixtureList(decoded(&a.Fixtures))))
	tested := false
	for _, result := range list(get(test, "results")) {
		if get(result, "output") != nil {
			tested = true
		}
	}
	failed := rules.Truthy(test) && !rules.Truthy(get(test, "valid"))
	deployed := a.Applied != nil && current != nil && *a.Applied == current.UUID && a.Status == "running"
	activated, waiting, err := activation(ctx, a)
	if err != nil {
		return nil, err
	}

	var samplesStep *php.Object
	switch {
	case fixtures > 0:
		samplesStep = step("samples", "done", counted(fixtures, "test sample"))
	case samples:
		samplesStep = step("samples", "waiting", "Samples captured; add them as fixtures")
	default:
		samplesStep = step("samples", "todo", nil)
	}
	decoderStep := step("decoder", "todo", nil)
	if failed {
		decoderStep = step("decoder", "attention", "The last test failed")
	} else if tested {
		decoderStep = step("decoder", "done", nil)
	}
	var deployDetail php.Value
	if deployed {
		deployDetail = "Revision " + strconv.FormatInt(current.Revision, 10) + " running"
	} else if a.Status == "failed" && a.Diagnostic != nil {
		deployDetail = *a.Diagnostic
	}

	return php.List{
		step("type", "done", profileName),
		connect,
		samplesStep,
		decoderStep,
		step("deploy", deployState(a, deployed), deployDetail),
		activateStep(activated, waiting, " discovered"),
	}, nil
}

// pollConnect is AdapterDiagnostics::pollConnect: whether the vendor API can be reached.
func pollConnect(a *adapterRow, saved *php.Object, polling *php.Object) (string, php.Value) {
	placement, isText := get(get(a.source(), "credentials"), "placement").(string)
	if !isText {
		placement = "none"
	}
	needs := map[string][]string{"header": {"api_key"}, "query": {"api_key"}, "bearer": {"token"}, "basic": {"username", "password"}}[placement]
	for _, key := range needs {
		if !filled(get(saved, key)) {
			return "todo", "Enter the vendor API credentials"
		}
	}
	switch get(polling, "state") {
	case "stopped":
		return "attention", "Polling stopped: " + lowerFirst(rules.String(or(get(polling, "reason"), "see Activity")))
	case "retrying":
		return "waiting", "Retrying the vendor API"
	}
	fetch := get(a.health(), "last_fetch")
	if !rules.Truthy(fetch) {
		return "todo", "Run Fetch now to check the request"
	}
	if rules.Truthy(get(fetch, "ok")) {
		records := whole(get(fetch, "records"))

		return "done", "Fetch now returned " + rules.String(get(fetch, "records")) + " " + plural("record", records)
	}

	return "attention", "Last Fetch now failed: " + rules.String(get(fetch, "error"))
}

// opcuaChecklist is the checklist of an OPC UA data source: its connection, the point
// map and the review check in place of samples and a decoder.
func opcuaChecklist(ctx context.Context, a *adapterRow, profileName string, test php.Value, current string) (php.List, error) {
	var connection *struct{ Name, State string }
	if a.ConnectionID != nil {
		found, err := db.Select[struct{ Name, State string }](ctx, `select name, state from public.adapter_connections where id = ?`, *a.ConnectionID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			connection = &found[0]
		}
	}
	pointMap := get(a.source(), "point_map")
	readings := int64(len(list(get(pointMap, "readings"))))
	devices := int64(len(list(get(pointMap, "equipment"))))
	deployed := a.Applied != nil && *a.Applied == current && a.Status == "running"
	activated, waiting, err := activation(ctx, a)
	if err != nil {
		return nil, err
	}
	problems := int64(len(list(get(test, "problems"))))

	connectState, connectDetail := "todo", php.Value(nil)
	if connection != nil {
		connectDetail = connection.Name
		switch connection.State {
		case "connected":
			connectState = "done"
		case "unreachable", "stopped":
			connectState = "attention"
		case "draft":
		default:
			connectState = "waiting"
		}
	}
	samplesStep := step("samples", "todo", nil)
	if readings > 0 && devices > 0 {
		samplesStep = step("samples", "done", nil)
	}
	if readings > 0 {
		samplesStep.Set("detail", counted(readings, "reading")+" from "+counted(devices, "device"))
	}
	decoderStep := step("decoder", "todo", nil)
	if test != nil {
		if rules.Truthy(get(test, "valid")) {
			decoderStep = step("decoder", "done", "Review passed")
		} else {
			decoderStep = step("decoder", "attention", counted(problems, "problem")+" to fix")
		}
	}
	var deployDetail php.Value
	if deployed {
		deployDetail = "Collecting"
	}

	return php.List{
		step("type", "done", profileName),
		step("connect", connectState, connectDetail),
		samplesStep,
		decoderStep,
		step("deploy", deployState(a, deployed), deployDetail),
		activateStep(activated, waiting, ""),
	}, nil
}

// outcomeCounts is AdapterDiagnostics::counts: each outcome over the last day and week.
func outcomeCounts(ctx context.Context, a *adapterRow, now time.Time) (day, week *php.Object, err error) {
	rows, err := db.Select[struct {
		Bucket  time.Time
		Outcome string
		Count   int64
	}](ctx, `select bucket, outcome, count from public.device_adapter_outcome_counts where device_adapter_id = ? and bucket >= ?`,
		a.ID, wall(now.Add(-7*24*time.Hour).Truncate(time.Hour)))
	if err != nil {
		return nil, nil, err
	}
	day, week = php.NewObject(), php.NewObject()
	since := now.Add(-24 * time.Hour).Truncate(time.Hour)
	add := func(into *php.Object, outcome string, count int64) {
		before, _ := into.Get(outcome)
		into.Set(outcome, php.Int(whole(before)+count))
	}
	for _, row := range rows {
		add(week, row.Outcome, row.Count)
		if !row.Bucket.Before(since) {
			add(day, row.Outcome, row.Count)
		}
	}

	return day, week, nil
}

/* ---------------------------------------------------------- the whole view */

// adapterView is AdapterService::view. A data source with no revision has no view:
// nil, as `firstOrFail` answers 404.
func adapterView(ctx context.Context, a *adapterRow, now time.Time) (*php.Object, error) {
	current, err := currentRevision(ctx, a.ID)
	if err != nil || current == nil {
		return nil, err
	}
	reason, err := inUse(ctx, a)
	if err != nil {
		return nil, err
	}
	artifact, err := db.SelectOne[struct {
		UUID        string
		ProfileName string
		Definition  string
	}](ctx, `select a.uuid::text as uuid, p.name as profile_name, a.definition::text as definition
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.id = ?`, a.ArtifactID)
	if err != nil {
		return nil, err
	}
	secrets, err := a.secrets(ctx)
	if err != nil {
		return nil, err
	}
	webhook, err := webhookSummary(ctx, a, now)
	if err != nil {
		return nil, err
	}
	polling, err := pollingSummary(ctx, a)
	if err != nil {
		return nil, err
	}
	steps, err := checklist(ctx, a, artifact.ProfileName, webhook, polling)
	if err != nil {
		return nil, err
	}

	view := php.NewObject()
	view.Set("uuid", a.UUID)
	view.Set("name", a.Name)
	view.Set("code", a.Code)
	view.Set("fixtures", fixtureList(decoded(&a.Fixtures)))
	view.Set("source", decoded(&a.Source))
	view.Set("draft_revision", php.Int(a.DraftRevision))
	view.Set("status", a.Status)
	view.Set("diagnostic", textOrNull(a.Diagnostic))
	view.Set("health", decoded(a.Health))
	view.Set("applied_revision_uuid", textOrNull(a.Applied))
	view.Set("desired_revision_uuid", textOrNull(a.Desired))
	view.Set("artifact_uuid", artifact.UUID)
	view.Set("profile_name", artifact.ProfileName)
	view.Set("profile", decoded(&artifact.Definition))
	configured := false
	for _, key := range secrets.Keys {
		if key != "ca_certificate" && filled(secrets.Values[key]) {
			configured = true
		}
	}
	view.Set("credentials_configured", configured)
	saved := php.NewObject()
	for _, key := range []string{"api_key", "token", "username", "password", "ca_certificate"} {
		saved.Set(key, filled(get(secrets, key)))
	}
	view.Set("saved_secrets", saved)
	view.Set("webhook", webhook)
	if polling == nil {
		view.Set("polling", nil)
	} else {
		view.Set("polling", polling)
	}
	view.Set("source_state", sourceState(a, webhook, polling, now))
	view.Set("checklist", steps)
	view.Set("revision", revisionView(current))

	revisions, err := db.Select[revisionRow](ctx, `select `+revisionColumns+` from public.device_adapter_revisions where device_adapter_id = ? order by revision desc limit 30`, a.ID)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for i := range revisions {
		listed = append(listed, revisionView(&revisions[i]))
	}
	view.Set("revisions", listed)

	operations, err := db.Select[struct {
		UUID       string
		Action     string
		Status     string
		Diagnostic *string
		Revision   *string
		CreatedAt  *time.Time
	}](ctx, `select uuid::text as uuid, action, status, diagnostic, revision_uuid::text as revision, created_at from public.device_adapter_operations
		where device_adapter_id = ? order by created_at desc, id desc limit 10`, a.ID)
	if err != nil {
		return nil, err
	}
	done := php.List{}
	for _, operation := range operations {
		row := php.NewObject()
		row.Set("uuid", operation.UUID)
		row.Set("action", operation.Action)
		row.Set("status", operation.Status)
		row.Set("diagnostic", textOrNull(operation.Diagnostic))
		row.Set("revision_uuid", textOrNull(operation.Revision))
		row.Set("created_at", stampOrNull(operation.CreatedAt))
		done = append(done, row)
	}
	view.Set("operations", done)
	deletion := php.NewObject()
	deletion.Set("allowed", reason == nil)
	deletion.Set("reason", textOrNull(reason))
	view.Set("deletion", deletion)
	opcua, err := opcuaView(ctx, a, now)
	if err != nil {
		return nil, err
	}
	if opcua == nil {
		view.Set("opcua", nil)
	} else {
		view.Set("opcua", opcua)
	}

	return view, nil
}

// revisionView is a revision's `only(['uuid', 'revision', 'content_hash', 'tested_at', 'test_result'])`.
func revisionView(r *revisionRow) *php.Object {
	out := php.NewObject()
	out.Set("uuid", r.UUID)
	out.Set("revision", php.Int(r.Revision))
	out.Set("content_hash", r.ContentHash)
	out.Set("tested_at", stampOrNull(r.TestedAt))
	out.Set("test_result", decoded(r.TestResult))

	return out
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// stampOrNull is a date a model writes in JSON (`2026-01-05T08:30:00.000000Z`).
func stampOrNull(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// isoOrNull is `toIso8601String()` of a date that may be empty.
func isoOrNull(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return stamp(*at)
}

/* ------------------------------------------------------------- connections */

type connectionRow struct {
	ID              int64
	UUID            string
	OrganizationID  int64
	Name            string
	Protocol        string
	EndpointURL     string
	RunsAt          string
	SecurityPolicy  string
	SecurityMode    string
	UnencryptedBy   *int64
	Identity        string
	Secrets         string
	ClientCert      string
	ClientExpiresAt *time.Time
	ServerCert      *string
	PendingCert     *string
	State           string
	Status          *string
	Refused         *string
	Notices         *string
	WriteEnabled    bool
	WriteIdentity   *string
	WriteSecrets    *string
	OrganizationOn  bool
	CreatedAt       *time.Time
	UpdatedAt       *time.Time
}

const connectionColumns = `c.id, c.uuid::text as uuid, c.organization_id, c.name, c.protocol, c.endpoint_url, c.runs_at, c.security_policy, c.security_mode,
	c.unencrypted_confirmed_by as unencrypted_by, c.identity, c.secrets, c.client_certificate as client_cert, c.client_certificate_expires_at as client_expires_at,
	c.server_certificate::text as server_cert, c.pending_server_certificate::text as pending_cert, c.state, c.status::text as status,
	c.refused_points::text as refused, c.certificate_notices::text as notices, c.write_enabled, c.write_identity, c.write_secrets,
	coalesce(o.building_writes_enabled, false) as organization_on, c.created_at, c.updated_at`

// connectionsWhere reads the connections a condition finds, in the order it gives.
func connectionsWhere(ctx context.Context, condition string, args ...any) ([]connectionRow, error) {
	return db.Select[connectionRow](ctx, `select `+connectionColumns+` from public.adapter_connections c
		left join public.organizations o on o.id = c.organization_id where `+condition, args...)
}

// pemBlock is a PEM certificate's armour and spacing, which DER does without.
var pemBlock = regexp.MustCompile(`-----[^-]+-----|\s+`)

// certificateDER is the DER of a PEM certificate, as the controller makes it.
func certificateDER(pem string) []byte {
	der, _ := base64.StdEncoding.DecodeString(pemBlock.ReplaceAllString(pem, ""))

	return der
}

// fingerprint is openssl_x509_fingerprint($pem, 'sha256'): null for no certificate.
func fingerprint(pem string) php.Value {
	if pem == "" {
		return nil
	}
	der := certificateDER(pem)
	if len(der) == 0 {
		return nil
	}
	sum := sha256.Sum256(der)

	return hex.EncodeToString(sum[:])
}

// certificateView is a server certificate without its DER; null for none.
func certificateView(column *string) php.Value {
	certificate, isArray := php.ObjectOf(decoded(column))
	if !isArray || len(certificate.Keys) == 0 {
		return nil
	}
	certificate.Delete("der")

	return php.Array(certificate)
}

// connectionView is AdapterConnection::view: never a secret, never a private key.
func connectionView(ctx context.Context, c *connectionRow) (*php.Object, error) {
	secrets, err := openArray(ctx, &c.Secrets)
	if err != nil {
		return nil, err
	}
	writeSecrets, err := openArray(ctx, c.WriteSecrets)
	if err != nil {
		return nil, err
	}
	label := "Not encrypted"
	if c.SecurityPolicy != "None" {
		label = "Encrypted (" + c.SecurityPolicy + ")"
		if c.SecurityMode == "Sign" {
			label = "Signed (" + c.SecurityPolicy + ")"
		}
	}
	view := php.NewObject()
	view.Set("uuid", c.UUID)
	view.Set("name", c.Name)
	view.Set("protocol", c.Protocol)
	view.Set("endpoint_url", c.EndpointURL)
	view.Set("runs_at", c.RunsAt)
	view.Set("security_policy", c.SecurityPolicy)
	view.Set("security_mode", c.SecurityMode)
	view.Set("security_label", label)
	if c.UnencryptedBy == nil {
		view.Set("unencrypted_confirmed_by", nil)
	} else {
		view.Set("unencrypted_confirmed_by", php.Int(*c.UnencryptedBy))
	}
	view.Set("identity", c.Identity)
	view.Set("username", get(secrets, "username"))
	view.Set("has_password", filled(get(secrets, "password")))
	view.Set("has_user_certificate", filled(get(secrets, "user_certificate")))
	client := php.NewObject()
	client.Set("fingerprint", fingerprint(c.ClientCert))
	client.Set("expires_at", isoOrNull(c.ClientExpiresAt))
	view.Set("client_certificate", client)
	view.Set("server_certificate", certificateView(c.ServerCert))
	view.Set("pending_server_certificate", certificateView(c.PendingCert))
	write, err := writeView(ctx, c, writeSecrets)
	if err != nil {
		return nil, err
	}
	view.Set("write", write)
	view.Set("state", c.State)
	if status, isArray := php.ObjectOf(decoded(c.Status)); isArray && len(status.Keys) > 0 {
		status.Delete("sources")
		view.Set("status", php.Array(status))
	} else {
		view.Set("status", nil)
	}
	view.Set("refused_points", or(decoded(c.Refused), php.List{}))
	view.Set("certificate_notices", list(decoded(c.Notices)))
	view.Set("created_at", isoOrNull(c.CreatedAt))
	view.Set("updated_at", isoOrNull(c.UpdatedAt))

	return view, nil
}

// writeView is AdapterConnection::writeView: the write sign-in and the three switches.
func writeView(ctx context.Context, c *connectionRow, secrets *php.Object) (*php.Object, error) {
	deployment, err := platformsettings.WritesToBuildings(ctx)
	if err != nil {
		return nil, err
	}
	signIn := c.WriteIdentity != nil
	view := php.NewObject()
	view.Set("identity", textOrNull(c.WriteIdentity))
	view.Set("username", get(secrets, "username"))
	view.Set("has_password", filled(get(secrets, "password")))
	view.Set("has_user_certificate", filled(get(secrets, "user_certificate")))
	view.Set("enabled", c.WriteEnabled)
	rate := php.NewObject()
	rate.Set("per_second", php.Int(max(1, settings.From(ctx).WritesPerSecond)))
	rate.Set("burst", php.Int(max(1, settings.From(ctx).WriteBurst)))
	view.Set("rate", rate)
	switches := php.NewObject()
	switches.Set("deployment", deployment)
	switches.Set("organization", c.OrganizationOn)
	switches.Set("connection", c.WriteEnabled)
	switches.Set("sign_in", signIn)
	view.Set("switches", switches)
	var reason, message php.Value
	switch {
	case !deployment:
		reason, message = "deployment_off", "Writing to a building is turned off for this platform. The platform operator turns it on."
	case !c.OrganizationOn:
		reason, message = "organization_off", "Writing to a building is turned off for this organization. Platform staff turn it on."
	case !signIn:
		reason, message = "no_write_sign_in", "The connection "+c.Name+" has no write sign-in."
	case !c.WriteEnabled:
		reason, message = "connection_off", "Writing is turned off on the connection "+c.Name+"."
	}
	view.Set("allowed", reason == nil)
	view.Set("reason", reason)
	view.Set("message", message)

	return view, nil
}

// opcuaView is the overview of an OPC UA data source's connection: its state and last
// problems, this source's counts and refused points. Nil for any other source.
func opcuaView(ctx context.Context, a *adapterRow, now time.Time) (*php.Object, error) {
	if a.sourceType() != "opcua" || a.ConnectionID == nil {
		return nil, nil
	}
	found, err := connectionsWhere(ctx, `c.id = ?`, *a.ConnectionID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	connection := &found[0]
	full, err := connectionView(ctx, connection)
	if err != nil {
		return nil, err
	}
	sources, err := db.SelectOne[int64](ctx, `select count(*) from public.device_adapters where adapter_connection_id = ? and applied_revision_uuid is not null`, connection.ID)
	if err != nil {
		return nil, err
	}
	summary := php.NewObject()
	for _, key := range full.Keys {
		if slices.Contains([]string{"uuid", "name", "endpoint_url", "security_label", "state", "status", "server_certificate", "pending_server_certificate", "client_certificate", "certificate_notices"}, key) {
			summary.Set(key, full.Values[key])
		}
	}
	summary.Set("data_sources", php.Int(sources))

	mine := get(get(decoded(connection.Status), "sources"), a.UUID)
	checked, _ := get(mine, "checked_at").(string)
	fresh := mine != nil && checked > stamp(now.Add(-sourceStale))
	source := php.NewObject()
	if fresh {
		source.Set("points_read", get(mine, "points_read"))
		source.Set("points_bad", get(mine, "points_bad"))
		hourAgo := stamp(now.Add(-time.Hour))
		var sum int64
		if minutes, isArray := php.ObjectOf(get(mine, "minutes")); isArray {
			for _, at := range minutes.Keys {
				if at > hourAgo {
					sum += whole(minutes.Values[at])
				}
			}
		}
		source.Set("values_last_hour", php.Int(sum))
	} else {
		source.Set("points_read", nil)
		source.Set("points_bad", nil)
		source.Set("values_last_hour", nil)
	}
	source.Set("checked_at", get(mine, "checked_at"))
	refused := php.List{}
	for _, point := range list(decoded(connection.Refused)) {
		if get(point, "adapter_uuid") == a.UUID {
			refused = append(refused, point)
		}
	}
	source.Set("refused_points", refused)

	out := php.NewObject()
	out.Set("connection", summary)
	out.Set("source", source)

	return out, nil
}
