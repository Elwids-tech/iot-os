package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Bulk onboarding (BulkOnboardingController, BulkOnboarding, OnboardDiscoveredSources,
// spec 026): discovered sources of one gateway become devices with one published
// profile revision, the suggested mappings and an activation request, one item each.

const (
	bulkRunClass     = `App\Domain\Devices\Models\DeviceBulkOnboarding`
	gatewayModel     = `App\Domain\Devices\Models\SparkplugGateway`
	maxBulkSources   = 500
	bulkChunk        = 50
	bulkItemsPerPage = 100
)

var bulkPlaceholders = []string{"{device_id}", "{gateway}", "{n}"}

func init() {
	access.Bind(access.Binding{Parameter: "run", After: "bulk-onboardings", Table: "device_bulk_onboardings", Class: bulkRunClass, Organization: "organization_id"})
}

// bulkRun is a DeviceBulkOnboarding.
type bulkRun struct {
	ID             int64
	UUID           string
	OrganizationID int64
	GatewayID      int64
	ArtifactID     int64
	NamePattern    string
	RequestHash    string
	Status         string
	CreatedBy      int64
	StartedAt      *time.Time
	FinishedAt     *time.Time
	CreatedAt      time.Time
}

const bulkRunColumns = `id, uuid::text as uuid, organization_id, sparkplug_gateway_id as gateway_id, device_profile_artifact_id as artifact_id,
	name_pattern, request_hash, status, created_by, started_at, finished_at, created_at`

func bulkRunBy(ctx context.Context, condition string, args ...any) (*bulkRun, error) {
	found, err := db.Select[bulkRun](ctx, `select `+bulkRunColumns+` from public.device_bulk_onboardings where `+condition, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func bulkFinished(status string) bool {
	return status == "succeeded" || status == "partial_failure" || status == "failed"
}

// bulkGateway is the gateway a run's sources report through.
type bulkGateway struct {
	ID               int64
	UUID             string
	Name             string
	EdgeNodeID       string
	OrganizationID   int64
	ConnectionStatus string
}

func bulkGatewayOf(ctx context.Context, id int64) (*bulkGateway, error) {
	found, err := db.Select[bulkGateway](ctx, `select gateway.id, gateway.uuid::text as uuid, gateway.name, gateway.edge_node_id, gateway.organization_id,
		connection.status as connection_status
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, errors.Join(err, errors.New("the run's gateway is missing"))
	}

	return &found[0], nil
}

func (g *bulkGateway) subject() *audit.Subject {
	return &audit.Subject{Type: gatewayModel, ID: g.ID, UUID: g.UUID, Name: g.Name}
}

var namePlaceholders = regexp.MustCompile(`\{[^}]*\}`)

// StoreBulkOnboarding answers `POST .../gateways/{gateway}/bulk-onboardings`: a run
// queued, or the run a repeated request started.
func StoreBulkOnboarding(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	bound := in.BoundAt("gateway")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceActivate); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{
		{"operation_uuid", "required|uuid"},
		{"artifact_uuid", "required|uuid"},
		{"name_pattern", "required|string|max:120"},
		{"source_device_ids", "required|array|min:1|max:" + strconv.Itoa(maxBulkSources)},
		{"source_device_ids.*", "required|string|max:128|regex:/^[a-zA-Z0-9_.:-]+$/|distinct"},
	})
	worded := &api.Invalid{}
	invalid.EachMessage(func(field, message string) {
		switch {
		case field == "source_device_ids" && strings.HasPrefix(message, "The source device ids field must not have more than"):
			message = "Onboard at most " + strconv.Itoa(maxBulkSources) + " sources at a time. Split the selection."
		case strings.HasPrefix(field, "source_device_ids.") && strings.HasSuffix(message, " field is required."):
			message = "Choose sources with a device ID. The gateway’s own source is onboarded on its own."
		}
		worded.Add(field, message)
	})
	// The pattern's closure runs after its other rules unless `required` failed, as
	// Laravel stops a field only at a failed implicit rule.
	if pattern, sent := fields.Values["name_pattern"]; sent && requiredPasses(pattern) {
		text, isText := pattern.(string)
		switch {
		case !isText || !strings.Contains(text, "{device_id}"):
			worded.Add("name_pattern", "The name pattern must contain {device_id}.")
		default:
			for _, used := range namePlaceholders.FindAllString(text, -1) {
				if !contains(bulkPlaceholders, used) {
					worded.Add("name_pattern", "The name pattern can use only {device_id}, {gateway} and {n}.")

					break
				}
			}
		}
	}
	if worded.Any() {
		return orderedInvalid(worded, []string{"operation_uuid", "artifact_uuid", "name_pattern", "source_device_ids"}).Response()
	}
	gateway, err := bulkGatewayOf(ctx, bound.ID)
	if err != nil {
		return web.Fail(err)
	}
	run, started, err := startBulk(ctx, in, gateway, fields)
	if stop := answerOf(err); stop != nil {
		return stop
	}
	if err != nil {
		return web.Fail(err)
	}
	if started {
		if _, err := queue.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, OnboardDiscoveredSources{Run: run}); err != nil {
			return web.Fail(err)
		}
	}

	return bulkAnswer(r, run, http.StatusAccepted)
}

// requiredPasses is Laravel's `required`: not null, not blank text, not an empty array.
func requiredPasses(value php.Value) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case php.List:
		return len(typed) > 0
	case *php.Object:
		return len(typed.Keys) > 0
	}

	return true
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}

// orderedInvalid is the errors in the order of the fields' rules: a field's own rule
// messages before the closures added after.
func orderedInvalid(invalid *api.Invalid, order []string) *api.Invalid {
	rank := func(field string) int {
		for i, name := range order {
			if field == name || strings.HasPrefix(field, name+".") {
				return i
			}
		}

		return len(order)
	}
	fields := append([]string(nil), invalid.Fields()...)
	sort.SliceStable(fields, func(a, b int) bool { return rank(fields[a]) < rank(fields[b]) })
	out := &api.Invalid{}
	for _, field := range fields {
		for _, message := range invalid.Messages(field) {
			out.Add(field, message)
		}
	}

	return out
}

// startBulk is BulkOnboarding::start. It reports whether it made the run.
func startBulk(ctx context.Context, in *access.Context, gateway *bulkGateway, fields *php.Object) (int64, bool, error) {
	operation := text2(fields, "operation_uuid")
	artifactUUID := text2(fields, "artifact_uuid")
	pattern := text2(fields, "name_pattern")
	var given []string
	for _, item := range listOf(fields.Values["source_device_ids"]) {
		text, _ := item.(string)
		given = append(given, text)
	}
	ids := append([]string(nil), given...)
	sort.SliceStable(ids, func(a, b int) bool { return naturalCompare(ids[a], ids[b]) < 0 })
	sorted := php.List{}
	for _, id := range ids {
		sorted = append(sorted, id)
	}
	hashed := sha256.Sum256([]byte(php.EncodeStored(php.List{gateway.UUID, artifactUUID, pattern, sorted}, false)))
	hash := hex.EncodeToString(hashed[:])
	if existing, err := existingBulk(ctx, in, operation, hash); err != nil || existing != nil {
		return idOf(existing), false, err
	}
	if gateway.ConnectionStatus != "ready" {
		return 0, false, refuse(api.Message(http.StatusUnprocessableEntity, "The gateway’s connection must be provisioned first."))
	}
	adapted, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_adapters where sparkplug_gateway_id = ?)`, gateway.ID)
	if err != nil {
		return 0, false, err
	}
	if adapted {
		return 0, false, refuse(api.Message(http.StatusUnprocessableEntity, "This gateway belongs to a device adapter. Activate its sources from the adapter."))
	}
	artifacts, err := db.Select[struct {
		ID            int64
		Revision      int64
		ProfileStatus string
	}](ctx, `select artifact.id, artifact.revision, profile.status as profile_status from public.device_profile_artifacts artifact
		join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
		where artifact.uuid::text = ? and profile.organization_id = ? order by artifact.id limit 1`, artifactUUID, in.OrganizationID)
	if err != nil {
		return 0, false, err
	}
	if len(artifacts) == 0 {
		return 0, false, invalidValue("artifact_uuid", "Choose a published revision of one of this organization’s profiles.")
	}
	artifact := artifacts[0]
	if artifact.ProfileStatus == "archived" {
		return 0, false, refuse(api.Message(http.StatusUnprocessableEntity, "This profile is archived. Restore it before using it."))
	}
	candidates, err := db.Select[struct {
		ID             int64
		SourceDeviceID string
	}](ctx, `select id, source_device_id from public.device_discovery_candidates where sparkplug_gateway_id = ? and source_device_id = any(?) order by id`,
		gateway.ID, ids)
	if err != nil {
		return 0, false, err
	}
	candidateOf := map[string]int64{}
	for _, c := range candidates {
		candidateOf[c.SourceDeviceID] = c.ID
	}
	unknown := &api.Invalid{}
	for i, id := range given {
		if _, found := candidateOf[id]; !found {
			unknown.Add("source_device_ids."+strconv.Itoa(i), id+" is not a discovered source of this gateway.")
		}
	}
	if unknown.Any() {
		return 0, false, refuse(unknown.Response())
	}

	var run int64
	made := false
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// Serialize run creation per tenant, so a retried request cannot start two runs.
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, in.OrganizationID); err != nil {
			return err
		}
		existing, err := existingBulk(ctx, in, operation, hash)
		if err != nil || existing != nil {
			run = idOf(existing)

			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if run, err = db.SelectOne[int64](ctx, `insert into public.device_bulk_onboardings (uuid, organization_id, sparkplug_gateway_id,
				device_profile_artifact_id, name_pattern, request_hash, status, created_by, created_at, updated_at)
			values (?::uuid, ?, ?, ?, ?, ?, 'queued', ?, ?, ?) returning id`,
			operation, in.OrganizationID, gateway.ID, artifact.ID, pattern, hash, in.User.ID, now, now); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := db.Exec(ctx, `insert into public.device_bulk_onboarding_items (device_bulk_onboarding_id, source_device_id,
					discovery_candidate_id, status, attempts, created_at, updated_at) values (?, ?, ?, 'pending', 0, ?, ?)`,
				run, id, candidateOf[id], now, now); err != nil {
				return err
			}
		}
		made = true
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.bulk_onboarding.started", Organization: &organization, Actor: &in.User.ID,
			Subject: gateway.subject(), Details: map[string]any{"run_uuid": operation, "profile_revision": artifact.Revision, "count": len(ids)}})
	})

	return run, made, err
}

func idOf(run *bulkRun) int64 {
	if run == nil {
		return 0
	}

	return run.ID
}

func existingBulk(ctx context.Context, in *access.Context, operation, hash string) (*bulkRun, error) {
	existing, err := bulkRunBy(ctx, `uuid::text = ?`, operation)
	if err != nil || existing == nil {
		return nil, err
	}
	if existing.OrganizationID != in.OrganizationID {
		return nil, refuse(api.Message(http.StatusNotFound, ""))
	}
	if existing.RequestHash != hash {
		return nil, refuse(api.Message(http.StatusConflict, "This operation UUID was already used for a different bulk onboarding."))
	}

	return existing, nil
}

// pathRun is the path's run, refused when it is another organization's, then the
// permission.
func pathRun(r *web.Request, permission string) (*access.Bound, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("run")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return bound, nil
}

// ShowBulkOnboarding answers `GET .../bulk-onboardings/{run}`.
func ShowBulkOnboarding(r *web.Request) *web.Response {
	bound, refused := pathRun(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	query := php.NewObject()
	if value, sent := api.Query(r)["cursor"]; sent {
		query.Set("cursor", rules.From(value))
	}
	if invalid := rules.Validate(query, [][2]string{{"cursor", "sometimes|string|max:512"}}); invalid.Any() {
		return invalid.Response()
	}

	return bulkAnswer(r, bound.ID, http.StatusOK)
}

// RetryBulkOnboarding answers `POST .../bulk-onboardings/{run}/retry`: the failed
// sources queued again.
func RetryBulkOnboarding(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	bound, refused := pathRun(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceActivate); refused != nil {
		return refused
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := bulkRunBy(ctx, `id = ? for update`, bound.ID)
		if err != nil || locked == nil {
			return errors.Join(err, errors.New("the run is gone"))
		}
		if !bulkFinished(locked.Status) {
			return refuse(api.Message(http.StatusConflict, "Wait for the run to finish before retrying."))
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		result, err := db.Exec(ctx, `update public.device_bulk_onboarding_items set status = 'pending', reason = null, attempts = attempts + 1, updated_at = ?
			where device_bulk_onboarding_id = ? and status = 'failed'`, now, locked.ID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return refuse(api.Message(http.StatusConflict, "This run has no failed sources to retry."))
		}
		if _, err := db.Exec(ctx, `update public.device_bulk_onboardings set status = 'queued', finished_at = null, updated_at = ? where id = ?`, now, locked.ID); err != nil {
			return err
		}
		gateway, err := bulkGatewayOf(ctx, locked.GatewayID)
		if err != nil {
			return err
		}
		organization := locked.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.bulk_onboarding.retried", Organization: &organization, Actor: &in.User.ID,
			Subject: gateway.subject(), Details: map[string]any{"run_uuid": locked.UUID, "count": count}})
	})
	if stop := answerOf(err); stop != nil {
		return stop
	}
	if err != nil {
		return web.Fail(err)
	}
	if _, err := queue.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, OnboardDiscoveredSources{Run: bound.ID}); err != nil {
		return web.Fail(err)
	}

	return bulkAnswer(r, bound.ID, http.StatusAccepted)
}

// bulkItemShown is BulkOnboarding::item.
type bulkItemShown struct {
	SourceDeviceID string  `json:"source_device_id"`
	Status         string  `json:"status"`
	Reason         *string `json:"reason"`
	DeviceUUID     *string `json:"device_uuid"`
	Attempts       int     `json:"attempts"`
}

type bulkProfile struct {
	UUID     *string `json:"uuid"`
	Name     *string `json:"name"`
	Revision int64   `json:"revision"`
}

// bulkShown is BulkOnboardingResource.
type bulkShown struct {
	UUID         string          `json:"uuid"`
	Status       string          `json:"status"`
	GatewayUUID  string          `json:"gateway_uuid"`
	ArtifactUUID string          `json:"artifact_uuid"`
	Profile      bulkProfile     `json:"profile"`
	NamePattern  string          `json:"name_pattern"`
	CreatedBy    int64           `json:"created_by"`
	CreatedAt    string          `json:"created_at"`
	StartedAt    *string         `json:"started_at"`
	FinishedAt   *string         `json:"finished_at"`
	Counts       json.RawMessage `json:"counts"`
	Items        []bulkItemShown `json:"items"`
	NextCursor   *string         `json:"next_cursor"`
}

func bulkAnswer(r *web.Request, id int64, status int) *web.Response {
	ctx := r.Context()
	run, err := bulkRunBy(ctx, `id = ?`, id)
	if err != nil || run == nil {
		return web.Fail(errors.Join(err, errors.New("the run is gone")))
	}
	gateway, err := bulkGatewayOf(ctx, run.GatewayID)
	if err != nil {
		return web.Fail(err)
	}
	artifacts, err := db.Select[struct {
		UUID        string
		Revision    int64
		ProfileUUID *string
		ProfileName *string
	}](ctx, `select artifact.uuid::text as uuid, artifact.revision, profile.uuid::text as profile_uuid, profile.name as profile_name
		from public.device_profile_artifacts artifact
		left join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
		where artifact.id = ?`, run.ArtifactID)
	if err != nil || len(artifacts) == 0 {
		return web.Fail(errors.Join(err, errors.New("the run's artifact is missing")))
	}
	counts, err := bulkCounts(ctx, run.ID, true)
	if err != nil {
		return web.Fail(err)
	}
	items, next, err := bulkItems(ctx, run.ID, api.CursorOf(r))
	if err != nil {
		return web.Fail(err)
	}
	artifact := artifacts[0]

	answer := web.JSON(struct {
		Data bulkShown `json:"data"`
	}{bulkShown{
		UUID: run.UUID, Status: run.Status, GatewayUUID: gateway.UUID, ArtifactUUID: artifact.UUID,
		Profile:     bulkProfile{UUID: artifact.ProfileUUID, Name: artifact.ProfileName, Revision: artifact.Revision},
		NamePattern: run.NamePattern, CreatedBy: run.CreatedBy, CreatedAt: api.Time(run.CreatedAt),
		StartedAt: api.TimeOrNull(run.StartedAt), FinishedAt: api.TimeOrNull(run.FinishedAt),
		Counts: php.Encode(counts), Items: items, NextCursor: next,
	}})
	answer.Status = status

	return answer
}

// bulkCounts is BulkOnboarding::stored, with `active` when asked (counts).
func bulkCounts(ctx context.Context, run int64, withActive bool) (*php.Object, error) {
	rows, err := db.Select[struct {
		Status string
		Total  int64
	}](ctx, `select status, count(*) as total from public.device_bulk_onboarding_items where device_bulk_onboarding_id = ? group by status`, run)
	if err != nil {
		return nil, err
	}
	counts := php.NewObject()
	for _, key := range []string{"pending", "activation_requested", "skipped", "failed"} {
		counts.Set(key, php.Int(0))
	}
	// Laravel's pluck keeps the database's order for statuses it has not named.
	for _, row := range rows {
		counts.Set(row.Status, php.Int(row.Total))
	}
	if withActive {
		active, err := db.SelectOne[int64](ctx, `select count(*) from public.device_bulk_onboarding_items item
			join public.devices device on device.id = item.device_id
			where item.device_bulk_onboarding_id = ? and item.status = 'activation_requested' and device.applied_configuration_uuid is not null`, run)
		if err != nil {
			return nil, err
		}
		counts.Set("active", php.Int(active))
	}

	return counts, nil
}

// bulkItems is a page of a run's items, 100 at a time by id, and the next page's cursor.
func bulkItems(ctx context.Context, run int64, cursor *api.Cursor) ([]bulkItemShown, *string, error) {
	type itemRow struct {
		ID             int64
		SourceDeviceID string
		Status         string
		Reason         *string
		Attempts       int
		DeviceUUID     *string
		Applied        *string
		Deployment     *string
		Diagnostic     *string
	}
	where, order := `item.device_bulk_onboarding_id = ?`, "item.id"
	args := []any{run}
	if cursor != nil {
		if cursor.Next {
			where += ` and item.id > ?`
		} else {
			where += ` and item.id < ?`
			order = "item.id desc"
		}
		args = append(args, cursor.ID)
	}
	rows, err := db.Select[itemRow](ctx, `select item.id, item.source_device_id, item.status, item.reason, item.attempts,
			device.uuid::text as device_uuid, device.applied_configuration_uuid::text as applied, device.deployment_status as deployment, device.diagnostic
		from public.device_bulk_onboarding_items item left join public.devices device on device.id = item.device_id
		where `+where+` order by `+order+` limit ?`, append(args, bulkItemsPerPage+1)...)
	if err != nil {
		return nil, nil, err
	}
	more := len(rows) > bulkItemsPerPage
	if more {
		rows = rows[:bulkItemsPerPage]
	}
	if cursor != nil && !cursor.Next {
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	items := make([]bulkItemShown, 0, len(rows))
	for _, row := range rows {
		requested := row.Status == "activation_requested"
		active := requested && row.Applied != nil
		shown := bulkItemShown{SourceDeviceID: row.SourceDeviceID, Status: row.Status, Reason: row.Reason, DeviceUUID: row.DeviceUUID, Attempts: row.Attempts}
		if active {
			shown.Status = "active"
		}
		if requested && !active && row.Deployment != nil && *row.Deployment == "failed" {
			reason := "The runtime refused the configuration."
			if row.Diagnostic != nil && *row.Diagnostic != "" {
				reason = *row.Diagnostic
			}
			shown.Reason = &reason
		}
		items = append(items, shown)
	}
	// CursorPaginator::nextCursor: none on the last page going forward.
	if len(rows) == 0 || ((cursor == nil || cursor.Next) && !more) {
		return items, nil, nil
	}
	next := api.Cursor{ID: rows[len(rows)-1].ID, Next: true}.Encode()

	return items, &next, nil
}

// OnboardDiscoveredSources is the PHP job of that name: it onboards a run's pending
// items 50 at a time, then rolls the run up.
type OnboardDiscoveredSources struct {
	Run          int64 `json:"runId"`
	Continuation bool  `json:"continuation"`
}

func (OnboardDiscoveredSources) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 1, Timeout: 60 * time.Second}
}

func (j OnboardDiscoveredSources) Handle(ctx context.Context) error {
	run, err := bulkRunBy(ctx, `id = ?`, j.Run)
	if err != nil || run == nil {
		return errors.Join(err, errors.New("no query results for the bulk onboarding"))
	}
	// A run starts once: a duplicate dispatch finds it already running and stops here.
	from := "queued"
	if j.Continuation {
		from = "running"
	}
	started := run.StartedAt
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if started == nil {
		started = &now
	}
	result, err := db.Exec(ctx, `update public.device_bulk_onboardings set status = 'running', started_at = ?, updated_at = ? where id = ? and status = ?`,
		*started, now, run.ID, from)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	if failure := j.onboardChunk(ctx, run.ID); failure != nil {
		return j.Failed(ctx, failure)
	}

	return nil
}

func (j OnboardDiscoveredSources) onboardChunk(ctx context.Context, id int64) error {
	run, err := bulkRunBy(ctx, `id = ?`, id)
	if err != nil || run == nil {
		return errors.Join(err, errors.New("the run is gone"))
	}
	items, err := db.Select[int64](ctx, `select id from public.device_bulk_onboarding_items where device_bulk_onboarding_id = ? and status = 'pending'
		order by id limit ?`, run.ID, bulkChunk)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := onboardItem(ctx, run, item); err != nil {
			return err
		}
	}
	more, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_bulk_onboarding_items where device_bulk_onboarding_id = ? and status = 'pending')`, run.ID)
	if err != nil {
		return err
	}
	if more {
		_, err := queue.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, OnboardDiscoveredSources{Run: run.ID, Continuation: true})

		return err
	}

	return finishBulk(ctx, run.ID)
}

// Failed is OnboardDiscoveredSources::failed: the items no job reached are marked
// failed, then the run rolls up as usual.
func (j OnboardDiscoveredSources) Failed(ctx context.Context, _ error) error {
	run, err := bulkRunBy(ctx, `id = ?`, j.Run)
	if err != nil || run == nil || bulkFinished(run.Status) {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.device_bulk_onboarding_items set status = 'failed',
		reason = 'Onboarding stopped before this source. Retry the failed sources.', updated_at = ?
		where device_bulk_onboarding_id = ? and status = 'pending'`, now, run.ID); err != nil {
		return err
	}
	// forceFill(...)->save() writes only a change.
	if _, err := db.Exec(ctx, `update public.device_bulk_onboardings set status = 'running', updated_at = ? where id = ? and status <> 'running'`, now, run.ID); err != nil {
		return err
	}

	return finishBulk(ctx, run.ID)
}

// finishBulk is BulkOnboarding::finish: a run rolled up once no item is pending.
func finishBulk(ctx context.Context, id int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := bulkRunBy(ctx, `id = ? for update`, id)
		if err != nil || locked == nil {
			return errors.Join(err, errors.New("the run is gone"))
		}
		counts, err := bulkCounts(ctx, locked.ID, false)
		if err != nil {
			return err
		}
		count := func(key string) int64 { value, _ := counts.Values[key].(php.Int); return int64(value) }
		if locked.Status != "running" || count("pending") > 0 {
			return nil
		}
		status := "succeeded"
		if count("skipped")+count("failed") > 0 {
			status = "failed"
			if count("activation_requested") > 0 {
				status = "partial_failure"
			}
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.device_bulk_onboardings set status = ?, finished_at = ?, updated_at = ? where id = ?`, status, now, now, locked.ID); err != nil {
			return err
		}
		gateway, err := bulkGatewayOf(ctx, locked.GatewayID)
		if err != nil {
			return err
		}
		organization := locked.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device.bulk_onboarding.finished", Organization: &organization, Subject: gateway.subject(),
			Details: map[string]any{"run_uuid": locked.UUID, "status": status, "counts": map[string]int64{"pending": count("pending"),
				"activation_requested": count("activation_requested"), "skipped": count("skipped"), "failed": count("failed")}}})
	})
}

// onboardItem is BulkOnboarding::onboard: one item claimed under a row lock and
// re-checked as pending. Its device, setup, draft and activation request are made
// together or not at all, except at the device limit, where the device stays
// registered and the item fails for a retry. A source that does not fit is skipped
// with the reason; anything else fails the item.
func onboardItem(ctx context.Context, run *bulkRun, itemID int64) error {
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		items, err := db.Select[struct {
			ID                   int64
			SourceDeviceID       string
			Status               string
			DeviceID             *int64
			DiscoveryCandidateID *int64
		}](ctx, `select id, source_device_id, status, device_id, discovery_candidate_id from public.device_bulk_onboarding_items where id = ? for update`, itemID)
		if err != nil {
			return err
		}
		if len(items) == 0 || items[0].Status != "pending" {
			return nil
		}
		item := items[0]
		candidate := item.DiscoveryCandidateID
		var device int64
		var held error
		failure := db.Transaction(ctx, func(ctx context.Context) error {
			// A source held at the limit on an earlier try is registered already.
			if item.DeviceID != nil {
				device = *item.DeviceID
			} else {
				made, found, err := registerBulkItem(ctx, run, item.ID, item.SourceDeviceID)
				if found != nil {
					candidate = found
				}
				if err != nil {
					return err
				}
				device = made
			}
			state, err := db.Select[struct {
				Desired       *string
				DraftRevision int64
			}](ctx, `select desired_configuration_uuid::text as desired, draft_revision from public.devices where id = ?`, device)
			if err != nil || len(state) == 0 {
				return errors.Join(err, errors.New("the device is gone"))
			}
			if state[0].Desired != nil {
				return nil
			}
			activation := db.Transaction(ctx, func(ctx context.Context) error {
				warned, err = activate(ctx, device, state[0].DraftRevision, run.CreatedBy, "")

				return err
			})
			var limit *limitReached
			if errors.As(activation, &limit) {
				held = activation

				return nil
			}

			return activation
		})
		now := date.Now(ctx).UTC().Truncate(time.Second)
		status, reason := "activation_requested", (*string)(nil)
		var deviceID *int64
		switch {
		case failure == nil && held == nil:
			deviceID = &device
		case failure == nil:
			deviceID, status = &device, "failed"
			text := bulkReason(firstMessage(answerOf(held)))
			reason = &text
		default:
			status, reason = itemFailure(failure)
			deviceID = item.DeviceID
		}
		_, err = db.Exec(ctx, `update public.device_bulk_onboarding_items set status = ?, reason = ?, device_id = ?, discovery_candidate_id = ?, updated_at = ? where id = ?`,
			status, reason, deviceID, candidate, now, item.ID)

		return err
	})
	if err == nil {
		err = warned.afterCommit(ctx)
	}

	return err
}

// itemFailure is how onboard's catches record what stopped an item: a validation
// refusal or a 4xx skips it, a 5xx or anything else fails it.
func itemFailure(err error) (string, *string) {
	answer := answerOf(err)
	if answer == nil {
		text := "The source could not be onboarded. Retry the failed sources."

		return "failed", &text
	}
	message := firstMessage(answer)
	if answer.Status == http.StatusNotFound && strings.HasPrefix(message, "No query results for model") {
		text := "The source could not be onboarded. Retry the failed sources."

		return "failed", &text
	}
	if message == "" {
		message = "The source could not be onboarded."
	}
	text := bulkReason(message)
	if answer.Status >= 500 {
		return "failed", &text
	}

	return "skipped", &text
}

// firstMessage is a refusal's first validation message, else its message.
func firstMessage(answer *web.Response) string {
	if answer == nil {
		return ""
	}
	var body struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}
	_ = json.Unmarshal(answer.Body, &body)
	if body.Errors != nil {
		value, _ := php.Decode(answer.Body)
		if errorsOf, isObject := lookupObject(value, "errors"); isObject {
			for _, key := range errorsOf.Keys {
				for _, message := range listOf(errorsOf.Values[key]) {
					if text, isText := message.(string); isText {
						return text
					}
				}
			}
		}
	}

	return body.Message
}

func lookupObject(value php.Value, key string) (*php.Object, bool) {
	object, isObject := value.(*php.Object)
	if !isObject {
		return nil, false
	}
	inner, isObject := object.Values[key].(*php.Object)

	return inner, isObject
}

func bulkReason(reason string) string {
	if utf8.RuneCountInString(reason) <= 500 {
		return reason
	}

	return string([]rune(reason)[:500])
}

// registerBulkItem is BulkOnboarding::register: the source's device, setup and draft,
// ready to activate. It returns the candidate it found, which the item keeps even when
// registering fails.
func registerBulkItem(ctx context.Context, run *bulkRun, itemID int64, sourceDeviceID string) (int64, *int64, error) {
	gateway, err := bulkGatewayOf(ctx, run.GatewayID)
	if err != nil {
		return 0, nil, err
	}
	sources, err := db.Select[sourceRow](ctx, `select `+sourceColumns+` from public.device_discovery_candidates source
		where source.sparkplug_gateway_id = ? and source.source_device_id = ? order by source.id limit 1 for update`, gateway.ID, sourceDeviceID)
	if err != nil {
		return 0, nil, err
	}
	if len(sources) == 0 {
		return 0, nil, refuse(api.Message(http.StatusUnprocessableEntity, "no longer discovered on this gateway"))
	}
	source := sources[0]
	found := &source.ID
	if source.Status == "rejected" {
		return 0, found, refuse(api.Message(http.StatusUnprocessableEntity, "ignored in Discovery"))
	}
	taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_onboardings where sparkplug_gateway_id = ? and source_device_id = ? and released_at is null)
		or exists (select 1 from public.devices where reserved_source_uuid = ?::uuid)`, gateway.ID, source.SourceDeviceID, source.UUID)
	if err != nil {
		return 0, found, err
	}
	if taken {
		return 0, found, refuse(api.Message(http.StatusUnprocessableEntity, "already onboarded"))
	}
	artifacts, err := db.Select[profileArtifact](ctx, `select a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash,
			a.definition::text as definition, p.status as profile_status
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.id = ?`, run.ArtifactID)
	if err != nil || len(artifacts) == 0 {
		return 0, found, errors.Join(err, errors.New("the run's artifact is missing"))
	}
	artifact := artifacts[0]
	metrics, _ := php.Decode([]byte(source.Metrics))
	mappings, problems, err := mappingsForSource(ctx, artifact, metrics)
	if err != nil {
		return 0, found, err
	}
	if len(problems) > 0 {
		return 0, found, refuse(api.Message(http.StatusUnprocessableEntity, strings.Join(problems, "; ")))
	}
	n, err := db.SelectOne[int64](ctx, `select count(*) from public.device_bulk_onboarding_items where device_bulk_onboarding_id = ? and id <= ?`, run.ID, itemID)
	if err != nil {
		return 0, found, err
	}
	name := bulkName(run.NamePattern, gateway, sourceDeviceID, n)
	code, err := freeCode(ctx, run.OrganizationID, bulkCode(gateway, sourceDeviceID))
	if err != nil {
		return 0, found, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	draft := php.NewObject()
	draft.Set("artifact_uuid", artifact.UUID)
	draft.Set("candidate_uuid", nil)
	draft.Set("birth_revision", nil)
	draft.Set("mappings", php.List{})
	device, err := db.SelectOne[struct {
		ID            int64
		UUID          string
		DraftRevision int64
	}](ctx, `insert into public.devices (uuid, organization_id, name, code, created_by, updated_by, draft, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, draft_revision`,
		run.OrganizationID, name, code, run.CreatedBy, run.CreatedBy, php.EncodeStored(draft, false), now, now)
	if err != nil {
		return 0, found, err
	}
	hashed := sha256.Sum256([]byte(php.EncodeStored(php.List{name, artifact.UUID, "gateway", gateway.UUID, source.SourceDeviceID}, false)))
	if _, err := db.Exec(ctx, `insert into public.device_onboardings (uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id,
			mode, source_device_id, provisioned_at, request_hash, created_at, updated_at) values (?::uuid, ?, ?, ?, ?, 'gateway', ?, ?, ?, ?, ?)`,
		str.UUID(), run.OrganizationID, device.ID, gateway.ID, artifact.ID, source.SourceDeviceID, now, hex.EncodeToString(hashed[:]), now, now); err != nil {
		return 0, found, err
	}
	organization := run.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "device.onboarding.started", Organization: &organization, Actor: &run.CreatedBy,
		SubjectUUID: device.UUID, Details: map[string]any{"mode": "gateway", "bulk_run_uuid": run.UUID}}); err != nil {
		return 0, found, err
	}
	saved := php.NewObject()
	saved.Set("artifact_uuid", artifact.UUID)
	saved.Set("candidate_uuid", source.UUID)
	saved.Set("birth_revision", php.Int(source.BirthRevision))
	saved.Set("mappings", mappings)
	if err := saveDraft(ctx, device.ID, device.DraftRevision, run.CreatedBy, saved); err != nil {
		return 0, found, err
	}

	return device.ID, found, nil
}

// bulkName is BulkOnboarding::name: `{n}` is the source's place in the sorted selection.
func bulkName(pattern string, gateway *bulkGateway, deviceID string, n int64) string {
	name := strings.NewReplacer("{device_id}", deviceID, "{gateway}", gateway.Name, "{n}", strconv.FormatInt(n, 10)).Replace(pattern)
	name = strings.Trim(name, " \t\n\r\x00\x0B")
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}

	return name
}

var (
	codeOutside = regexp.MustCompile(`[^a-z0-9._-]+`)
	codeDashes  = regexp.MustCompile(`-{2,}`)
)

// bulkCode is BulkOnboarding::code: `<edge node id>-<device id>`, lowercased, with
// characters a code cannot hold replaced.
func bulkCode(gateway *bulkGateway, deviceID string) string {
	code := codeOutside.ReplaceAllString(strings.ToLower(gateway.EdgeNodeID+"-"+deviceID), "-")
	code = strings.Trim(codeDashes.ReplaceAllString(code, "-"), "._-")
	if code == "" {
		code = "device"
	}
	if utf8.RuneCountInString(code) > 120 {
		code = string([]rune(code)[:120])
	}

	return code
}

// freeCode is the code, or the code with the first free numeric suffix (`-2`, `-3`, …).
func freeCode(ctx context.Context, organization int64, code string) (string, error) {
	taken, err := db.Select[string](ctx, `select code from public.devices where organization_id = ? and (code = ? or code like ?)`, organization, code, code+"-%")
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, one := range taken {
		used[one] = true
	}
	if !used[code] {
		return code, nil
	}
	suffix := 2
	for used[code+"-"+strconv.Itoa(suffix)] {
		suffix++
	}

	return code + "-" + strconv.Itoa(suffix), nil
}

var metricNameNoise = regexp.MustCompile(`[\s._-]`)

func normalizeMetric(name string) string {
	return metricNameNoise.ReplaceAllString(strings.ToLower(name), "")
}

// mappingsForSource is MappingSuggestions::forSource: for every reported parameter, a
// binding's metric when the birth has it, else the birth metric named like the
// parameter's key or label. Parameters with no usable metric come back as problems.
func mappingsForSource(ctx context.Context, artifact profileArtifact, metrics php.Value) (php.List, []string, error) {
	births := map[string]*php.Object{}
	byName := map[string]*php.Object{}
	for _, item := range listOf(metrics) {
		metric, isObject := item.(*php.Object)
		if !isObject {
			continue
		}
		name, _ := metric.Values["name"].(string)
		births[name] = metric
		byName[normalizeMetric(name)] = metric
	}
	bindings, err := mappingSuggestions(ctx, artifact)
	if err != nil {
		return nil, nil, err
	}
	suggested := map[string][]*php.Object{}
	for _, binding := range bindings {
		for _, item := range listOf(at(binding, "mappings")) {
			mapping, _ := item.(*php.Object)
			if mapping == nil {
				continue
			}
			uuid, _ := mapping.Values["parameter_uuid"].(string)
			suggested[uuid] = append(suggested[uuid], mapping)
		}
	}
	definition, _ := php.Decode([]byte(artifact.Definition))
	mappings := php.List{}
	var problems []string
	for _, item := range listOf(at(definition, "parameters")) {
		parameter, _ := item.(*php.Object)
		if parameter == nil || !truthy(parameter.Values["reports_state"]) || parameter.Values["kind"] == "derived" {
			continue
		}
		uuid, _ := parameter.Values["uuid"].(string)
		dataType, _ := parameter.Values["data_type"].(string)
		key, _ := parameter.Values["key"].(string)
		label, _ := parameter.Values["label"].(string)
		accepted := acceptedDatatypes(dataType, parameter.Values["ingress_conversion"] != nil)
		var metric *php.Object
		var command php.Value
		for _, mapping := range suggested[uuid] {
			name, _ := mapping.Values["metric"].(string)
			if birth, has := births[name]; has {
				metric, command = birth, mapping.Values["command_metric"]

				break
			}
		}
		if metric == nil {
			if found, has := byName[normalizeMetric(key)]; has {
				metric = found
			} else if found, has := byName[normalizeMetric(label)]; has {
				metric = found
			}
			if metric != nil {
				command = nil
				if truthy(parameter.Values["accepts_command"]) {
					command = metric.Values["name"]
				}
			}
		}
		if metric == nil {
			missing := key
			if first := suggested[uuid]; len(first) > 0 {
				missing, _ = first[0].Values["metric"].(string)
			}
			problems = append(problems, "missing metric "+missing)

			continue
		}
		datatype, _ := metric.Values["datatype"].(string)
		if !contains(accepted, datatype) {
			problems = append(problems, "datatype "+datatype+" for "+dataType+" parameter "+key)

			continue
		}
		var chosen php.Value
		if name, isText := command.(string); isText && name != "" {
			if birth, has := births[name]; has {
				if commandType, _ := birth.Values["datatype"].(string); contains(accepted, commandType) {
					chosen = name
				}
			}
		}
		mapping := php.NewObject()
		mapping.Set("parameter_uuid", uuid)
		mapping.Set("metric", metric.Values["name"])
		mapping.Set("command_metric", chosen)
		mappings = append(mappings, mapping)
	}

	return mappings, problems, nil
}

// naturalCompare is PHP's strnatcmp, as sort($ids, SORT_NATURAL) orders: runs of digits
// compare as numbers, leading zeros counting as a fraction, the rest byte by byte.
func naturalCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		for ca == ' ' || ca >= '\t' && ca <= '\r' {
			i++
			if i >= len(a) {
				break
			}
			ca = a[i]
		}
		for cb == ' ' || cb >= '\t' && cb <= '\r' {
			j++
			if j >= len(b) {
				break
			}
			cb = b[j]
		}
		if i >= len(a) || j >= len(b) {
			break
		}
		if isDigit(ca) && isDigit(cb) {
			fractional := ca == '0' || cb == '0'
			var result int
			if fractional {
				result, i, j = compareLeft(a, b, i, j)
			} else {
				result, i, j = compareRight(a, b, i, j)
			}
			if result != 0 {
				return result
			}

			continue
		}
		if ca != cb {
			if ca < cb {
				return -1
			}

			return 1
		}
		i++
		j++
	}
	switch {
	case i >= len(a) && j >= len(b):
		return 0
	case i >= len(a):
		return -1
	default:
		return 1
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// compareRight compares two whole numbers: the longer run wins, else the first
// difference.
func compareRight(a, b string, i, j int) (int, int, int) {
	bias := 0
	for ; ; i, j = i+1, j+1 {
		da, db := i < len(a) && isDigit(a[i]), j < len(b) && isDigit(b[j])
		switch {
		case !da && !db:
			return bias, i, j
		case !da:
			return -1, i, j
		case !db:
			return 1, i, j
		}
		if bias == 0 {
			if a[i] < b[j] {
				bias = -1
			} else if a[i] > b[j] {
				bias = 1
			}
		}
	}
}

// compareLeft compares two fractional parts: the first difference wins.
func compareLeft(a, b string, i, j int) (int, int, int) {
	for ; ; i, j = i+1, j+1 {
		da, db := i < len(a) && isDigit(a[i]), j < len(b) && isDigit(b[j])
		switch {
		case !da && !db:
			return 0, i, j
		case !da:
			return -1, i, j
		case !db:
			return 1, i, j
		case a[i] < b[j]:
			return -1, i, j
		case a[i] > b[j]:
			return 1, i, j
		}
	}
}
