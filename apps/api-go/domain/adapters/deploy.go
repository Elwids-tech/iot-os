package adapters

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/broker"
	"app/domain/devices"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A data source deployed to its organization's adapter runtime (spec 041, Part 13j):
// AdapterController::deploy, PollingController::cursor and resume, with
// AdapterService::operation, gateway and deploy, PollingService::firstDeployment, reset
// and resume, and the DeployAdapter job on the device-adapters queue.

// operationRow is a device_adapter_operations row.
type operationRow struct {
	ID              int64
	UUID            string
	OrganizationID  int64
	DeviceAdapterID int64
	RevisionUUID    *string
	Action          string
	Status          string
	CreatedBy       int64
}

const operationColumns = `id, uuid::text as uuid, organization_id, device_adapter_id, revision_uuid::text as revision_uuid, action, status, created_by`

func operationWhere(ctx context.Context, where string, args ...any) (*operationRow, error) {
	found, err := db.Select[operationRow](ctx, `select `+operationColumns+` from public.device_adapter_operations where `+where+` limit 1`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// view is `$operation->only(['uuid', 'action', 'status', 'revision_uuid'])`.
func (o *operationRow) view() *php.Object {
	out := php.NewObject()
	out.Set("uuid", o.UUID)
	out.Set("action", o.Action)
	out.Set("status", o.Status)
	if o.RevisionUUID != nil {
		out.Set("revision_uuid", *o.RevisionUUID)
	} else {
		out.Set("revision_uuid", nil)
	}

	return out
}

// accepted is the 202 an operation is answered with.
func accepted(o *operationRow) *web.Response {
	out := php.NewObject()
	out.Set("data", o.view())

	return answerWith(out).WithStatus(http.StatusAccepted)
}

// revisionByUUID reads a revision of the data source by uuid.
func revisionByUUID(ctx context.Context, adapter int64, uuid string) (*revisionRow, error) {
	found, err := db.Select[revisionRow](ctx, `select `+revisionColumns+` from public.device_adapter_revisions where device_adapter_id = ? and uuid = ?::uuid limit 1`, adapter, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// passed is `$revision->tested_at && ($revision->test_result['valid'] ?? false)`.
func (r *revisionRow) passed() bool {
	return r.TestedAt != nil && rules.Truthy(get(decoded(r.TestResult), "valid"))
}

var errNoRevision = &answer{status: http.StatusNotFound, message: "No query results for model [" + php.AdapterRevision + "]."}

// operation is AdapterService::operation: the deployment asked for, once per request
// uuid, the data source marked pending for it and its job queued. It runs in a
// transaction, inside the caller's when there is one.
func operation(ctx context.Context, adapterID int64, action string, actor int64, revisionUUID *string, requestUUID string) (*operationRow, error) {
	var made *operationRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, adapterID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return &answer{status: http.StatusNotFound, message: "No query results for model [" + php.DeviceAdapter + "]."}
		}
		adapter := &locked[0]
		var revision *revisionRow
		if revisionUUID != nil {
			revision, err = revisionByUUID(ctx, adapter.ID, *revisionUUID)
		} else {
			revision, err = currentRevision(ctx, adapter.ID)
		}
		if err != nil {
			return err
		}
		if revision == nil {
			return errNoRevision
		}
		if requestUUID != "" {
			existing, err := operationWhere(ctx, `uuid = ?::uuid`, requestUUID)
			if err != nil {
				return err
			}
			if existing != nil {
				if existing.DeviceAdapterID != adapter.ID || existing.CreatedBy != actor {
					return &answer{status: http.StatusNotFound, message: ""}
				}
				if existing.Action != action || existing.RevisionUUID == nil || *existing.RevisionUUID != revision.UUID {
					return &answer{status: http.StatusConflict, message: "This operation request was already used."}
				}
				made = existing

				return queueDeployment(ctx, made)
			}
		}
		if adapter.Status == "pending" {
			return &answer{status: http.StatusConflict, message: "Wait for the current deployment."}
		}
		if !revision.passed() {
			return &answer{status: http.StatusUnprocessableEntity, message: "Test this exact revision before deployment."}
		}
		if text(get(get(decoded(&revision.Definition), "source"), "type")) == "opcua" && action != "pause" {
			if err := opcuaRefusal(ctx, adapter, revision); err != nil {
				return err
			}
		}
		uuid := requestUUID
		if uuid == "" {
			uuid = str.UUID()
		}
		now := wall(nowIn(ctx))
		created, err := db.SelectOne[operationRow](ctx, `insert into public.device_adapter_operations (uuid, organization_id, device_adapter_id, revision_uuid, action, status, created_by, created_at, updated_at)
			values (?::uuid, ?, ?, ?::uuid, ?, 'queued', ?, ?, ?) returning `+operationColumns, uuid, adapter.OrganizationID, adapter.ID, revision.UUID, action, actor, now, now)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.device_adapters set desired_revision_uuid = ?::uuid, status = 'pending', updated_at = ? where id = ?`, revision.UUID, now, adapter.ID); err != nil {
			return err
		}
		organization := adapter.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device.adapter." + action + ".requested", Organization: &organization, Actor: &actor, SubjectUUID: adapter.UUID,
			Details: map[string]any{"operation_uuid": created.UUID, "revision_uuid": revision.UUID}}); err != nil {
			return err
		}
		made = &created

		return queueDeployment(ctx, made)
	})

	return made, err
}

// operated answers an operation's error: a refusal as PHP's message, anything else as a
// failure.
func operated(err error) *web.Response {
	var refusal *answer
	if errors.As(err, &refusal) {
		return api.Message(refusal.status, refusal.message)
	}

	return web.Fail(err)
}

// queueDeployment queues DeployAdapter for a queued operation, in the operation's
// transaction: the data source refuses other deployments while one is queued. A repeated
// request queues it again, and the job runs an operation once.
func queueDeployment(ctx context.Context, o *operationRow) error {
	if o.Status != "queued" {
		return nil
	}

	return outbox.OnConnection(settings.From(ctx).AdapterQueueConnection).Dispatch(ctx, DeployAdapter{Operation: o.ID})
}

// polling window: a cursor starts at most 30 days back and a minute ahead.
func outsideWindow(start, now time.Time) bool {
	return start.Before(now.AddDate(0, 0, -30).Add(-time.Minute)) || start.After(now.Add(time.Minute))
}

// iso8601 is Carbon's toIso8601String.
func iso8601(at time.Time) string { return at.Format("2006-01-02T15:04:05-07:00") }

// firstDeployment is PollingService::firstDeployment: where a polling source's first
// deployment starts, in the transaction that asks for the deployment. While the source has
// not run, a start given with a later deployment takes the place of the one before, as a
// generation of its own: the runtime keeps where it is in the generation it has
// (services/adapters/nodes/adapter.js).
func firstDeployment(ctx context.Context, adapter int64, startAt php.Value, requestUUID string) error {
	locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, adapter)
	if err != nil || len(locked) == 0 {
		return err
	}
	a := &locked[0]
	if a.sourceType() != "poll" {
		return nil
	}
	// The same request again is answered with its deployment, and chooses nothing.
	if existing, err := operationWhere(ctx, `uuid = ?::uuid`, requestUUID); err != nil || existing != nil {
		return err
	}
	given, _ := startAt.(string)
	if a.CursorGeneration > 0 {
		applied, err := appliedSourceType(ctx, a)
		if err != nil || given == "" || applied == "poll" || a.PollState != nil {
			return err
		}
	}
	now := nowIn(ctx)
	start := now.Add(-time.Duration(rules.Whole(or(get(a.source(), "initial_lookback_seconds"), php.Int(3600)))) * time.Second)
	if given != "" {
		parsed, valid := rules.ParseTime(given)
		if !valid {
			return errors.New("Carbon could not parse " + given)
		}
		start = parsed
	}
	if outsideWindow(start, now) {
		return &answer{status: http.StatusUnprocessableEntity, message: "Start polling at most 30 days back."}
	}
	if a.CursorGeneration > 0 && a.CursorStart != nil && wall(*a.CursorStart) == wall(start) {
		return nil
	}
	_, err = db.Exec(ctx, `update public.device_adapters set cursor_generation = cursor_generation + 1, cursor_start = ?, updated_at = ? where id = ?`, wall(start), wall(now), a.ID)

	return err
}

// Deploy answers POST .../device-adapters/{adapter}/deploy: the draft deployed, paused
// or rolled back to a tested revision, by the device-adapters worker.
func Deploy(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections, authorization.DeviceManage); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"request_uuid", "required|uuid"}, {"draft_revision", "required|integer|min:1"},
		{"action", "sometimes|in:deploy,pause,rollback"}, {"revision_uuid", "nullable|uuid"}, {"cursor_start_at", "nullable|date"}}); invalid.Any() {
		return invalid.Response()
	}
	if expected, whole := fields.Values["draft_revision"].(php.Int); !whole || int64(expected) != adapter.DraftRevision {
		return api.Message(http.StatusConflict, "Review the latest draft before deployment.")
	}
	action := "deploy"
	if given, sent := fields.Get("action"); sent {
		action = text(given)
	}
	var revision *string
	if action == "pause" {
		revision = adapter.Applied
	} else if given, isText := get(fields, "revision_uuid").(string); isText {
		revision = &given
	}
	if action == "rollback" && (revision == nil || *revision == "") {
		return unprocessable("Select a tested revision to roll back.")
	}
	ctx := r.Context()
	requestUUID := text(get(fields, "request_uuid"))
	var made *operationRow
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if action != "pause" {
			if err := firstDeployment(ctx, adapter.ID, get(fields, "cursor_start_at"), requestUUID); err != nil {
				return err
			}
		}
		made, err = operation(ctx, adapter.ID, action, authentication.Current(r).ID, revision, requestUUID)

		return err
	})
	if err != nil {
		return operated(err)
	}

	return accepted(made)
}

// ResetCursor answers POST .../device-adapters/{adapter}/cursor: a polling source
// started again from a time in the last 30 days, by redeploying what runs.
func ResetCursor(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections, authorization.DeviceManage); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"request_uuid", "required|uuid"}, {"start_at", "required|date"}}); invalid.Any() {
		return invalid.Response()
	}
	if adapter.sourceType() != "poll" || adapter.Applied == nil {
		return unprocessable("Deploy the polling adapter before resetting its cursor.")
	}
	given := text(get(fields, "start_at"))
	start, valid := rules.ParseTime(given)
	if !valid {
		return web.Fail(errors.New("Carbon could not parse " + given))
	}
	ctx := r.Context()
	if outsideWindow(start, nowIn(ctx)) {
		return unprocessable("Reset the cursor to a time in the last 30 days.")
	}
	actor := authentication.Current(r).ID
	requestUUID := text(get(fields, "request_uuid"))
	var made *operationRow
	err = db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := operationWhere(ctx, `uuid = ?::uuid`, requestUUID)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.DeviceAdapterID != adapter.ID || existing.CreatedBy != actor {
				return &answer{status: http.StatusNotFound, message: ""}
			}
			made = existing

			return queueDeployment(ctx, made)
		}
		locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, adapter.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return &answer{status: http.StatusNotFound, message: "No query results for model [" + php.DeviceAdapter + "]."}
		}
		state := stored(locked[0].PollState)
		state.Set("cursor", nil)
		generation := locked[0].CursorGeneration + 1
		if _, err := db.Exec(ctx, `update public.device_adapters set cursor_generation = ?, cursor_start = ?, poll_state = ?, updated_at = ? where id = ?`,
			generation, wall(start), document(state), wall(nowIn(ctx)), adapter.ID); err != nil {
			return err
		}
		organization := locked[0].OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device.adapter.cursor.reset", Organization: &organization, Actor: &actor, SubjectUUID: locked[0].UUID,
			Details: map[string]any{"start_at": iso8601(start), "generation": generation}}); err != nil {
			return err
		}
		made, err = operation(ctx, adapter.ID, "deploy", actor, locked[0].Applied, requestUUID)

		return err
	})
	if err != nil {
		return operated(err)
	}

	return accepted(made)
}

// ResumePolling answers POST .../device-adapters/{adapter}/resume: a stopped poller
// restarted from its last committed cursor.
func ResumePolling(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections, authorization.DeviceManage); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"request_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	if text(get(stored(adapter.PollState), "state")) != "stopped" || adapter.Applied == nil {
		return unprocessable("Polling is not stopped.")
	}
	ctx := r.Context()
	actor := authentication.Current(r).ID
	made, err := operation(ctx, adapter.ID, "deploy", actor, adapter.Applied, text(get(fields, "request_uuid")))
	if err != nil {
		return operated(err)
	}
	organization := adapter.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "device.adapter.polling.resumed", Organization: &organization, Actor: &actor, SubjectUUID: adapter.UUID,
		Details: map[string]any{"operation_uuid": made.UUID}}); err != nil {
		return web.Fail(err)
	}

	return accepted(made)
}

// DeployAdapter is the PHP job of that name on the device-adapters queue: one
// operation carried to the tenant's adapter runtime. It is tried once; whatever stops
// it marks the operation failed with the revision kept.
type DeployAdapter struct {
	Operation int64 `json:"operationId"`
}

func (DeployAdapter) JobOptions() queue.Options {
	return queue.Options{Queue: "device-adapters", Tries: 1, Timeout: 180 * time.Second}
}

func (j DeployAdapter) Handle(ctx context.Context) error {
	op, err := operationWhere(ctx, `id = ?`, j.Operation)
	if err != nil {
		return err
	}
	if op == nil {
		return errors.New("No query results for model [App\\Domain\\DeviceAdapters\\Models\\AdapterOperation] " + strconv.FormatInt(j.Operation, 10))
	}
	// Duplicate HTTP retries can enqueue the same operation more than once.
	now := wall(nowIn(ctx))
	claimed, err := db.Exec(ctx, `update public.device_adapter_operations set status = 'running', updated_at = ? where id = ? and status = 'queued'`, now, op.ID)
	if err != nil {
		return err
	}
	if rows, _ := claimed.RowsAffected(); rows == 0 {
		return nil
	}
	adapter, err := adapterByID(ctx, op.DeviceAdapterID)
	if err == nil && adapter == nil {
		err = errGone
	}
	if err == nil {
		if adapter.Desired == nil || op.RevisionUUID == nil || *adapter.Desired != *op.RevisionUUID || adapter.Status != "pending" {
			_, err = db.Exec(ctx, `update public.device_adapter_operations set status = 'failed', diagnostic = 'This deployment was superseded.', updated_at = ? where id = ?`, now, op.ID)

			return err
		}
		err = deploy(ctx, op, adapter)
	}
	if err != nil {
		slog.WarnContext(ctx, "The adapter deployment failed.", "operation_id", op.ID, "error", err)

		return j.Failed(ctx, err)
	}

	return nil
}

// Failed is the job's `failed`: the operation and, while it is still the one wanted,
// the data source marked failed.
func (j DeployAdapter) Failed(ctx context.Context, _ error) error {
	op, err := operationWhere(ctx, `id = ?`, j.Operation)
	if err != nil || op == nil || op.Status == "applied" {
		return err
	}
	now := wall(nowIn(ctx))
	if _, err := db.Exec(ctx, `update public.device_adapter_operations set status = 'failed', diagnostic = ?, updated_at = ? where id = ?`,
		"Deployment could not be confirmed. The saved revision is preserved; inspect runtime health and retry.", now, op.ID); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.device_adapters set status = 'failed', diagnostic = 'The runtime has not confirmed this deployment.', updated_at = ?
		where id = ? and desired_revision_uuid = ?::uuid`, now, op.DeviceAdapterID, op.RevisionUUID)

	return err
}

// errDeploy is a deployment stopped as PHP's abort stops it; the job only marks it failed.
type errDeploy struct{ message string }

func (e *errDeploy) Error() string { return e.message }

var errNoBrokerLogin = errors.New("BrokerProvisioner::provision(): Argument #1 ($username) must be of type string, null given")

// gatewayRow is the data source's Edge Node with its connection.
type gatewayRow struct {
	ID                 int64
	Username           *string
	Password           *string
	EdgeNodeID         string
	ConnectionID       int64
	ConnectionUUID     string
	ConnectionStatus   string
	ConnectionUsername string
	ConnectionPassword string
	GroupID            string
	HostID             string
}

// adapterGateway is AdapterService::gateway: the data source's Edge Node on the
// organization's adapter connection, made the first time, then given its broker
// access.
func adapterGateway(ctx context.Context, a *adapterRow) (*gatewayRow, error) {
	var gatewayID int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, a.OrganizationID); err != nil {
			return err
		}
		current, err := db.SelectOne[*int64](ctx, `select sparkplug_gateway_id from public.device_adapters where id = ?`, a.ID)
		if err != nil {
			return err
		}
		if current != nil {
			gatewayID = *current

			return nil
		}
		organization, err := db.SelectOne[string](ctx, `select uuid::text from public.organizations where id = ?`, a.OrganizationID)
		if err != nil {
			return err
		}
		now := wall(nowIn(ctx))
		connection, err := db.Select[int64](ctx, `select id from public.sparkplug_connections where group_id = ? limit 1`, "adapters-"+organization)
		if err != nil {
			return err
		}
		if len(connection) == 0 {
			password, err := crypt.EncryptString(ctx, str.Random(48))
			if err != nil {
				return err
			}
			made, err := db.SelectOne[int64](ctx, `insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
				values (gen_random_uuid(), ?, 'Device adapter connections', ?, ?, ?, ?, ?, ?) returning id`,
				a.OrganizationID, "adapters-"+organization, "adapter-host-"+organization, "host-"+str.UUID(), password, now, now)
			if err != nil {
				return err
			}
			connection = []int64{made}
		}
		password, err := crypt.EncryptString(ctx, str.Random(48))
		if err != nil {
			return err
		}
		gatewayID, err = db.SelectOne[int64](ctx, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, username, password, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			a.OrganizationID, connection[0], a.Name, "adapter-"+a.UUID, "edge-"+str.UUID(), password, now, now)
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.device_adapters set sparkplug_gateway_id = ?, updated_at = ? where id = ?`, gatewayID, now, a.ID)

		return err
	})
	if err != nil {
		return nil, err
	}
	g, err := db.SelectOne[gatewayRow](ctx, `select gateway.id, gateway.username, gateway.password, gateway.edge_node_id, connection.id as connection_id,
			connection.uuid::text as connection_uuid, connection.status as connection_status, connection.username as connection_username,
			connection.password as connection_password, connection.group_id, connection.host_id
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = ?`, gatewayID)
	if err != nil {
		return nil, err
	}
	if g.ConnectionStatus != "ready" {
		password, err := crypt.DecryptString(ctx, g.ConnectionPassword)
		if err != nil {
			return nil, err
		}
		if err := broker.Connection(ctx, g.ConnectionUsername, password, g.GroupID, g.HostID); err != nil {
			return nil, err
		}
		now := nowIn(ctx)
		if _, err := db.Exec(ctx, `update public.sparkplug_connections set status = 'ready', diagnostic = null, updated_at = ? where id = ?`, wall(now), g.ConnectionID); err != nil {
			return nil, err
		}
		payload := php.NewObject()
		payload.Set("connection_uuid", g.ConnectionUUID)
		if _, err := db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at) values (gen_random_uuid(), 'connection.changed.v1', ?::jsonb, ?)`,
			php.EncodeStored(payload, false), wall(now)); err != nil {
			return nil, err
		}
	}
	// BrokerProvisioner::provision takes strings: a gateway people run, with no broker
	// login of its own, stops the deployment there.
	if g.Username == nil || g.Password == nil {
		return nil, errNoBrokerLogin
	}
	username := *g.Username
	password, err := crypt.DecryptString(ctx, *g.Password)
	if err != nil {
		return nil, err
	}
	if err := broker.Gateway(ctx, username, password, g.GroupID, g.EdgeNodeID, g.HostID); err != nil {
		return nil, err
	}
	g.Password = &password

	return &g, nil
}

// deploy is AdapterService::deploy: the revision sent to the tenant's runtime with
// what it runs on, and recorded as applied once the runtime acknowledged it.
func deploy(ctx context.Context, op *operationRow, a *adapterRow) error {
	found, refused, err := tenant(ctx, a.OrganizationID)
	if err != nil {
		return err
	}
	if refused != nil {
		return &errDeploy{"Tenant MQTT endpoint capacity reached."}
	}
	revision, err := revisionByUUID(ctx, a.ID, *op.RevisionUUID)
	if err != nil {
		return err
	}
	if revision == nil {
		return errNoRevision
	}
	if !revision.passed() {
		return &errDeploy{"This revision has not passed decoder tests."}
	}
	definition := stored(&revision.Definition)
	opcua := text(get(get(definition, "source"), "type")) == "opcua"
	gateway, err := adapterGateway(ctx, a)
	if err != nil {
		return err
	}
	snapshot, err := db.SelectOne[*string](ctx, `select secret_snapshot from public.device_adapter_revisions where id = ?`, revision.ID)
	if err != nil {
		return err
	}
	secrets, err := openArray(ctx, snapshot)
	if err != nil {
		return err
	}
	source := spread(get(definition, "source"))
	for _, key := range secrets.Keys {
		source.Set(key, secrets.Values[key])
	}
	if opcua {
		if source, err = opcuaSource(ctx, a, definition, secrets); err != nil {
			return err
		}
	}
	kind := text(get(source, "type"))
	artifact, refusedArtifact, err := sourceArtifact(ctx, a.OrganizationID, text(get(definition, "artifact_uuid")))
	if err != nil {
		return err
	}
	if refusedArtifact != nil {
		return &errDeploy{"No query results for model [" + artifactClass + "]."}
	}
	if kind == "vendor" && op.Action != "pause" {
		if _, refused, err := manager.Post(ctx, "/connection-test", source); err != nil || refused != nil {
			return errors.Join(err, &errDeploy{"The vendor connection test failed."})
		}
	}
	retention, err := administration.EffectiveRetentionOf(ctx, a.OrganizationID)
	if err != nil {
		return err
	}
	config := settings.From(ctx)
	var ca php.Value
	if config.CAFile != "" {
		if content, err := os.ReadFile(config.CAFile); err == nil {
			ca = string(content)
		}
	}
	upstream := php.NewObject()
	upstream.Set("url", config.BrokerURL)
	upstream.Set("username", nullable(gateway.Username))
	upstream.Set("password", nullable(gateway.Password))
	upstream.Set("ca_certificate", ca)
	upstream.Set("group_id", gateway.GroupID)
	upstream.Set("host_id", gateway.HostID)
	upstream.Set("edge_node_id", gateway.EdgeNodeID)
	installed, err := db.Select[struct {
		Installation string
		Source       string
		Device       string
	}](ctx, `select i.uuid::text as installation, c.source_device_id as source, d.uuid::text as device
		from public.device_installations i join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id join public.devices d on d.id = i.device_id
		where c.device_adapter_id = ? and i.ended_at is null order by i.id`, a.ID)
	if err != nil {
		return err
	}
	bindings := php.List{}
	for _, binding := range installed {
		row := php.NewObject()
		row.Set("installation_uuid", binding.Installation)
		row.Set("source_device_id", binding.Source)
		row.Set("virtual_device_uuid", binding.Device)
		bindings = append(bindings, row)
	}
	hardware := php.List{}
	if kind == "platform" {
		credentials, err := db.Select[struct {
			Username string
			Password string
		}](ctx, `select username, password from public.device_adapter_credentials where device_adapter_id = ? and revoked_at is null order by id`, a.ID)
		if err != nil {
			return err
		}
		for _, credential := range credentials {
			password, err := crypt.DecryptString(ctx, credential.Password)
			if err != nil {
				return err
			}
			row := php.NewObject()
			row.Set("username", credential.Username)
			row.Set("password", password)
			hardware = append(hardware, row)
		}
	}
	payload, err := found.payload(ctx)
	if err != nil {
		return err
	}
	body := php.NewObject()
	body.Set("tenant", payload)
	body.Set("action", op.Action)
	body.Set("adapter_uuid", a.UUID)
	body.Set("name", a.Name)
	body.Set("revision_uuid", revision.UUID)
	body.Set("code", get(definition, "code"))
	body.Set("source", source)
	body.Set("profile", decoded(&artifact.Definition))
	body.Set("upstream", upstream)
	body.Set("bindings", bindings)
	body.Set("hardware_credentials", hardware)
	body.Set("retention_days", php.Int(retention.Days))
	if kind == "poll" {
		cursor := php.NewObject()
		cursor.Set("generation", php.Int(a.CursorGeneration))
		var start php.Value
		if a.CursorStart != nil {
			start = iso8601(a.CursorStart.UTC())
		}
		cursor.Set("start_at", start)
		cursor.Set("fallback", get(get(stored(a.PollState), "cursor"), "value"))
		body.Set("cursor", cursor)
	}
	result, refused, err := manager.Post(ctx, "/deploy", body)
	if err != nil {
		return err
	}
	if refused != nil || !rules.Truthy(get(result, "applied")) {
		return &errDeploy{"The runtime has not acknowledged the revision."}
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		desired, err := db.Select[*string](ctx, `select desired_revision_uuid::text from public.device_adapters where id = ? for update`, a.ID)
		if err != nil {
			return err
		}
		if len(desired) == 0 || desired[0] == nil || *desired[0] != revision.UUID {
			return &errDeploy{"Deployment was superseded."}
		}
		status := "running"
		if op.Action == "pause" {
			status = "paused"
		}
		polled, err := devices.AdapterPollInterval(ctx, a.ID)
		if err != nil {
			return err
		}
		now := wall(nowIn(ctx))
		if _, err := db.Exec(ctx, `update public.device_adapters set applied_revision_uuid = ?::uuid, status = ?, diagnostic = null, updated_at = ? where id = ?`,
			revision.UUID, status, now, a.ID); err != nil {
			return err
		}
		// How long its devices may be silent counts its poll interval (spec 018, D16).
		polls, err := devices.AdapterPollInterval(ctx, a.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(polled, polls) {
			if err := devices.SendAdapterConnectivity(ctx, a.ID, nowIn(ctx)); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.device_adapter_tenants set status = 'ready', ca_certificate = ?, broker_url = ?, diagnostic = null, updated_at = ? where id = ?`,
			bind0(get(result, "ca_certificate")), bind0(get(result, "broker_url")), now, found.ID); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.device_adapter_operations set status = 'applied', diagnostic = null, updated_at = ? where id = ?`, now, op.ID)

		return err
	})
	if err != nil {
		return err
	}
	// The webhook receiver learns the route; the deployment stands whatever it answers.
	fresh, err := adapterByID(ctx, a.ID)
	if err == nil && fresh != nil && fresh.IngestID != nil {
		if refused, err := syncWebhook(ctx, fresh); err != nil || refused != nil {
			if err == nil {
				err = errSyncRefused
			}
			slog.WarnContext(ctx, "The webhook route was not synced after a deployment.", "adapter_uuid", a.UUID, "error", err)
		}
	}
	// The devices already collected follow the revision's command points (spec 040); the
	// deployment stands whatever happens here, and a device left behind is logged.
	if opcua && op.Action == "deploy" {
		if err == nil && fresh != nil {
			err = carryCommands(ctx, fresh, definition, op.CreatedBy)
		}
		if err != nil {
			slog.WarnContext(ctx, "Command points were not carried to the collected devices.", "adapter_uuid", a.UUID, "reason", err.Error())
		}
	}

	return nil
}

func nullable(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// bind0 is a value from the runtime's answer written to a text column.
func bind0(value php.Value) any {
	bound, err := bind(value)
	if err != nil {
		return nil
	}

	return bound
}
