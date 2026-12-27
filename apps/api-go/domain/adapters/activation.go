package adapters

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A data source's sources activated (spec 038): each source a device, installed on the
// source and configured from the readings its birth named, as AdapterService::activate
// does; one source at a time from its row, or up to 200 in a queued batch
// (ActivateSources) whose results are read back by the batch's uuid.

// activationKeep is how long a batch's results stay readable (ActivateSources::KEEP_SECONDS).
const activationKeep = 86400 * time.Second

// activationKey is where a batch is kept in the cache the API and its workers share.
func activationKey(batch string) string {
	return "adapter-activation-batches:adapter-activation:" + batch
}

// activationCache is the database store whatever CACHE_STORE names, as
// ActivateSources::cache builds it: the API answers a batch the adapter worker runs, and
// a worker whose container sets no CACHE_STORE would otherwise keep its progress in its
// own memory, so the batch read back stayed "queued" for ever.
func activationCache() *cache.Cache {
	return cache.Use("database")
}

// sourceRow is a row of `device_adapter_candidates` with the installation it has now.
type sourceRow struct {
	ID                int64
	UUID              string
	AdapterID         int64
	SourceDeviceID    string
	SparkplugDeviceID string
	Status            string
	InstallationUUID  *string
	DeviceID          *int64
	DeviceUUID        *string
	DeviceName        *string
	DeviceOrg         *int64
}

const sourceColumns = `c.id, c.uuid::text as uuid, c.device_adapter_id as adapter_id, c.source_device_id, c.sparkplug_device_id, c.status,
	i.uuid::text as installation_uuid, d.id as device_id, d.uuid::text as device_uuid, d.name as device_name, d.organization_id as device_org
	from public.device_adapter_candidates c
	left join lateral (select uuid, device_id from public.device_installations where device_adapter_candidate_id = c.id and ended_at is null order by id limit 1) i on true
	left join public.devices d on d.id = i.device_id`

func sourceWhere(ctx context.Context, where string, args ...any) (*sourceRow, error) {
	found, err := db.Select[sourceRow](ctx, `select `+sourceColumns+` where `+where, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// installed is a source's installation: its uuid and the device's.
type installed struct {
	UUID       string
	DeviceID   int64
	DeviceUUID string
	DeviceName string
}

// already is AdapterService::activate on a source that has an installation: it is
// answered as it is, unless it is another organization's or another device's.
func (s *sourceRow) already(ctx context.Context, organization int64, deviceUUID string) (*installed, error) {
	if *s.DeviceOrg != organization {
		name, err := db.Select[string](ctx, `select name from public.organizations where id = ?`, *s.DeviceOrg)
		if err != nil {
			return nil, err
		}
		in := ""
		if len(name) > 0 {
			in = name[0]
		}

		return nil, &answer{status: http.StatusConflict, message: "This source is in use in " + in + "."}
	}
	if deviceUUID != "" && *s.DeviceUUID != deviceUUID {
		return nil, &answer{status: http.StatusConflict, message: "This physical source already has an installation."}
	}

	return &installed{UUID: *s.InstallationUUID, DeviceID: *s.DeviceID, DeviceUUID: *s.DeviceUUID, DeviceName: *s.DeviceName}, nil
}

// activateSource is AdapterService::activate: the source's device (the one named, or a
// new one) installed on it and configured with the readings its birth named, then the
// data source redeployed so its publisher stamps the installation, unless the caller
// redeploys once for many.
func activateSource(ctx context.Context, candidate int64, deviceUUID, name string, actor int64, keepLastReadings, redeploy bool) (*installed, error) {
	source, err := sourceWhere(ctx, `c.id = ?`, candidate)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, errGone
	}
	adapter, err := adapterByID(ctx, source.AdapterID)
	if err != nil {
		return nil, err
	}
	if source.InstallationUUID != nil {
		return source.already(ctx, adapter.OrganizationID, deviceUUID)
	}
	if adapter.Status != "running" || adapter.Applied == nil {
		return nil, &answer{status: http.StatusUnprocessableEntity, message: "Deploy the adapter before activating devices."}
	}
	type birthRow struct {
		UUID          string
		BirthRevision *int64
		Metrics       *string
	}
	births, err := db.Select[birthRow](ctx, `select uuid::text as uuid, birth_revision, metrics::text as metrics from public.device_discovery_candidates
		where sparkplug_gateway_id is not distinct from ? and source_device_id = ? order by id limit 1`, adapter.GatewayID, source.SparkplugDeviceID)
	if err != nil {
		return nil, err
	}
	if len(births) == 0 {
		return nil, &answer{status: http.StatusUnprocessableEntity, message: "Wait for a live Sparkplug birth message. Retained previews cannot activate a device."}
	}
	birth := births[0]

	var made *installed
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, adapter.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return errGone
		}
		adapter := &locked[0]
		if _, err := db.Exec(ctx, `select id from public.device_adapter_candidates where id = ? for update`, source.ID); err != nil {
			return err
		}
		source, err := sourceWhere(ctx, `c.id = ?`, source.ID)
		if err != nil {
			return err
		}
		if source.InstallationUUID != nil {
			made, err = source.already(ctx, adapter.OrganizationID, deviceUUID)

			return err
		}
		if adapter.Status != "running" {
			return &answer{status: http.StatusConflict, message: "Wait for the current adapter deployment."}
		}
		device, err := devices.SourceDevice(ctx, adapter.OrganizationID, deviceUUID, name, actor)
		if err != nil {
			return err
		}
		if made, err = install(ctx, source, adapter, device, actor, keepLastReadings); err != nil {
			return err
		}
		// Only the readings this source has reported: the adapter announces the fields its
		// decoder has seen, and the rest join when the device's configuration is upgraded.
		mappings, err := sourceMappings(ctx, adapter, decoded(birth.Metrics))
		if err != nil {
			return err
		}
		if len(mappings) == 0 {
			return &answer{status: http.StatusUnprocessableEntity,
				message: source.SourceDeviceID + " has not reported any reading of " + adapter.Name + "’s profile yet. Activate it once it reports."}
		}
		artifact, err := db.SelectOne[string](ctx, `select uuid::text from public.device_profile_artifacts where id = ?`, adapter.ArtifactID)
		if err != nil {
			return err
		}
		draft := php.NewObject()
		draft.Set("artifact_uuid", artifact)
		draft.Set("candidate_uuid", birth.UUID)
		if birth.BirthRevision != nil {
			draft.Set("birth_revision", php.Int(*birth.BirthRevision))
		} else {
			draft.Set("birth_revision", nil)
		}
		draft.Set("mappings", mappings)
		if err := devices.ConfigureFromSource(ctx, device, actor, draft); err != nil {
			return err
		}
		// Eloquent's update writes nothing when the source is activated already.
		if _, err := db.Exec(ctx, `update public.device_adapter_candidates set status = 'activated', updated_at = ? where id = ? and status is distinct from 'activated'`,
			wall(nowIn(ctx)), source.ID); err != nil {
			return err
		}
		if redeploy {
			_, err := operation(ctx, adapter.ID, "deploy", actor, adapter.Applied, "")

			return err
		}

		return nil
	})

	return made, err
}

// install is AdapterService::install: the device installed on the source, for the data
// source's organization wherever the device is (spec 031, research R3).
func install(ctx context.Context, source *sourceRow, adapter *adapterRow, device, actor int64, keepLastReadings bool) (*installed, error) {
	busy, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_installations where device_id = ? and ended_at is null)`, device)
	if err != nil {
		return nil, err
	}
	if busy {
		return nil, &answer{status: http.StatusConflict, message: "The virtual device already has an active physical installation."}
	}
	now := wall(nowIn(ctx))
	made, err := db.SelectOne[installed](ctx, `with made as (insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid,
			manufacturer_serial, started_at, keeps_last_readings, created_by, created_at, updated_at)
		values (?::uuid, ?, ?, ?, ?::uuid, ?, ?, ?, ?, ?, ?) returning uuid, device_id)
		select made.uuid::text as uuid, d.id as device_id, d.uuid::text as device_uuid, d.name as device_name from made join public.devices d on d.id = made.device_id`,
		uuid.NewString(), adapter.OrganizationID, device, source.ID, adapter.Applied, source.SourceDeviceID, now, keepLastReadings, actor, now, now)
	if err != nil {
		return nil, err
	}

	return &made, nil
}

// sourceMappings is PointMaps::mappings of the data source's device type revision: a
// reading for each parameter that reports state, is not derived and the birth named,
// commanded where the running point map marks it a command and the parameter accepts one.
func sourceMappings(ctx context.Context, adapter *adapterRow, metrics php.Value) (php.List, error) {
	definition, err := db.SelectOne[*string](ctx, `select definition::text from public.device_profile_artifacts where id = ?`, adapter.ArtifactID)
	if err != nil {
		return nil, err
	}
	reported := map[string]bool{}
	for _, metric := range list(metrics) {
		if name, isText := get(metric, "name").(string); isText {
			reported[name] = true
		}
	}
	commands := map[string]bool{}
	if adapter.Applied != nil {
		applied, err := db.Select[*string](ctx, `select definition::text from public.device_adapter_revisions where uuid = ?::uuid order by id limit 1`, *adapter.Applied)
		if err != nil {
			return nil, err
		}
		if len(applied) > 0 {
			source := get(decoded(applied[0]), "source")
			if get(source, "type") == php.Value("opcua") {
				for _, reading := range list(get(get(source, "point_map"), "readings")) {
					if _, isCommand := php.ObjectOf(get(reading, "command")); isCommand {
						commands[text(get(reading, "key"))] = true
					}
				}
			}
		}
	}
	return profileMappings(decoded(definition), reported, commands), nil
}

// profileMappings is PointMaps::mappings: a reading for each parameter of the device
// type that reports state, is not derived and was reported, commanded where the map
// marks it a command and the parameter accepts one.
func profileMappings(artifact php.Value, reported, commands map[string]bool) php.List {
	mappings := php.List{}
	for _, parameter := range list(get(artifact, "parameters")) {
		key, _ := get(parameter, "key").(string)
		if !rules.Truthy(get(parameter, "reports_state")) || get(parameter, "kind") == php.Value("derived") || !reported[key] {
			continue
		}
		mapping := php.NewObject()
		mapping.Set("parameter_uuid", get(parameter, "uuid"))
		mapping.Set("metric", get(parameter, "key"))
		mapping.Set("conversion_mode", "none")
		if commands[key] && rules.Truthy(get(parameter, "accepts_command")) {
			mapping.Set("command_metric", get(parameter, "key"))
		}
		mappings = append(mappings, mapping)
	}

	return mappings
}

// activationRefusal is the answer of an activation refused: its own, or one devices gave.
func activationRefusal(err error) *web.Response {
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}

	return operated(err)
}

// ActivateCandidate answers POST .../device-adapters/{adapter}/candidates/{candidate}/activate.
func ActivateCandidate(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage, authorization.DeviceActivate, authorization.DeviceConnections); refused != nil {
		return refused
	}
	in := access.In(r.Context())
	candidate := in.BoundAt("candidate")
	owner, err := db.Select[int64](r.Context(), `select device_adapter_id from public.device_adapter_candidates where id = ?`, candidate.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(owner) == 0 || owner[0] != in.BoundAt("adapter").ID {
		return api.Message(http.StatusNotFound, "")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"device_uuid", "nullable|uuid"}, {"name", "required|string|max:255"}, {"keep_last_readings", "sometimes|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	device, _ := get(fields, "device_uuid").(string)
	keep := false
	if value, sent := fields.Get("keep_last_readings"); sent {
		keep = rules.Truthy(value)
	}
	made, err := activateSource(r.Context(), candidate.ID, device, text(get(fields, "name")), authentication.Current(r).ID, keep, true)
	if err != nil {
		return activationRefusal(err)
	}
	shown, err := devices.Shown(r.Context(), in, []int64{made.DeviceID})
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": struct {
		InstallationUUID string         `json:"installation_uuid"`
		Device           devices.Device `json:"device"`
	}{made.UUID, shown[made.DeviceID]}}).WithStatus(http.StatusAccepted)
}

// ActivateCandidates answers POST .../device-adapters/{adapter}/candidates/activate: up to
// 200 sources queued in one batch with one redeployment (spec 038, research R14), each
// named as given or by its name in the candidate list.
func ActivateCandidates(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage, authorization.DeviceActivate, authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"sources", "required|array|min:1|max:200"}, {"sources.*.candidate_uuid", "required|uuid|distinct"},
		{"sources.*.name", "nullable|string|max:255"}}); invalid.Any() {
		return invalid.Response()
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	if adapter.Status != "running" || adapter.Applied == nil {
		return api.Message(http.StatusUnprocessableEntity, "Deploy the data source before activating devices.")
	}
	names := sourceNames(adapter)
	type known struct {
		UUID           string
		SourceDeviceID string
	}
	listed := list(get(fields, "sources"))
	uuids := make([]string, 0, len(listed))
	for _, source := range listed {
		uuids = append(uuids, text(get(source, "candidate_uuid")))
	}
	rows, err := db.Select[known](r.Context(), `select uuid::text as uuid, source_device_id from public.device_adapter_candidates
		where device_adapter_id = ? and uuid = any(?::uuid[])`, adapter.ID, uuids)
	if err != nil {
		return web.Fail(err)
	}
	ids := map[string]string{}
	for _, row := range rows {
		ids[row.UUID] = row.SourceDeviceID
	}
	sources := make([]BatchSource, 0, len(listed))
	for _, source := range listed {
		candidate := text(get(source, "candidate_uuid"))
		name, _ := get(source, "name").(string)
		if name == "" {
			id, has := ids[candidate]
			switch {
			case has && names[id] != "":
				name = names[id]
			case has:
				name = id
			default:
				name = "Device"
			}
		}
		sources = append(sources, BatchSource{UUID: candidate, Name: name})
	}
	actor := authentication.Current(r).ID
	batch := uuid.NewString()
	state := php.NewObject()
	state.Set("uuid", batch)
	state.Set("adapter_uuid", adapter.UUID)
	state.Set("created_by", php.Int(actor))
	state.Set("status", "queued")
	state.Set("total", php.Int(int64(len(sources))))
	state.Set("results", php.List{})
	if err := keepBatch(r.Context(), batch, state); err != nil {
		return web.Fail(err)
	}
	if _, err := queue.OnConnection(settings.From(r.Context()).AdapterQueueConnection).Dispatch(r.Context(),
		ActivateSources{Batch: batch, Adapter: adapter.ID, Sources: sources, Actor: actor}); err != nil {
		return web.Fail(err)
	}

	out := php.NewObject()
	out.Set("data", batchShown(state))

	return answerWith(out).WithStatus(http.StatusAccepted)
}

// Activation answers GET .../device-adapters/{adapter}/candidates/activations/{batch}:
// the batch its person queued, as far as it has come.
func Activation(r *web.Request) *web.Response {
	// The router matches `candidates/{list}/{activation}`; only `activations` is this route.
	if r.PathValue("list") != "activations" {
		return api.RouteNotFound(r)
	}
	if refused := allowed(r, "adapter", authorization.DeviceManage); refused != nil {
		return refused
	}
	batch := r.PathValue("activation")
	var state *php.Object
	if uuid.Validate(batch) == nil && len(batch) == 36 {
		kept, err := keptBatch(r.Context(), batch)
		if err != nil {
			return web.Fail(err)
		}
		state = kept
	}
	adapter := access.In(r.Context()).BoundAt("adapter")
	adapterUUID, err := db.SelectOne[string](r.Context(), `select uuid::text from public.device_adapters where id = ?`, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	if state == nil || get(state, "adapter_uuid") != php.Value(adapterUUID) || rules.Whole(get(state, "created_by")) != authentication.Current(r).ID {
		return api.Message(http.StatusNotFound, "")
	}

	out := php.NewObject()
	out.Set("data", batchShown(state))

	return answerWith(out)
}

// batchShown is a batch without whose it is (`Arr::except($state, ['adapter_uuid', 'created_by'])`).
func batchShown(state *php.Object) *php.Object {
	shown := php.NewObject()
	for _, key := range state.Keys {
		if key != "adapter_uuid" && key != "created_by" {
			shown.Set(key, state.Values[key])
		}
	}

	return shown
}

func keepBatch(ctx context.Context, batch string, state *php.Object) error {
	return activationCache().Put(ctx, activationKey(batch), string(php.Encode(state)), activationKeep)
}

func keptBatch(ctx context.Context, batch string) (*php.Object, error) {
	kept, found, err := activationCache().Get[string](ctx, activationKey(batch))
	if err != nil || !found {
		return nil, err
	}
	value, _ := php.Decode([]byte(kept))
	state, _ := php.ObjectOf(value)

	return state, nil
}

// BatchSource is one source of a batch: its uuid and the name its device is given.
type BatchSource struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// ActivateSources is the PHP job of that name on the device-adapters queue: up to 200
// sources of one data source activated, each as a single activation would, and the data
// source redeployed once at the end (spec 038, research R14). Each source gets its own
// result: activated, already active, or failed with the reason.
type ActivateSources struct {
	Batch   string        `json:"batch"`
	Adapter int64         `json:"adapterId"`
	Sources []BatchSource `json:"sources"`
	Actor   int64         `json:"actor"`
}

func (ActivateSources) JobOptions() queue.Options {
	return queue.Options{Queue: "device-adapters", Tries: 1, Timeout: 600 * time.Second}
}

// started is the batch as it is kept, or as the job starts it when it is not.
func (j ActivateSources) started(ctx context.Context) (*php.Object, error) {
	state, err := keptBatch(ctx, j.Batch)
	if err != nil || state != nil {
		return state, err
	}
	state = php.NewObject()
	state.Set("uuid", j.Batch)
	state.Set("total", php.Int(int64(len(j.Sources))))

	return state, nil
}

func (j ActivateSources) Handle(ctx context.Context) error {
	adapter, err := adapterByID(ctx, j.Adapter)
	if err != nil {
		return err
	}
	if adapter == nil {
		return errors.New("No query results for model [" + php.DeviceAdapter + "].")
	}
	state, err := j.started(ctx)
	if err != nil {
		return err
	}
	results := php.List{}
	activated := 0
	for _, source := range j.Sources {
		result := php.NewObject()
		result.Set("candidate_uuid", source.UUID)
		candidate, err := sourceWhere(ctx, `c.device_adapter_id = ? and c.uuid = ?::uuid`, adapter.ID, source.UUID)
		if err != nil {
			return err
		}
		if candidate == nil {
			result.Set("outcome", "failed")
			result.Set("message", "This source is not part of the data source.")
			result.Set("device", nil)
		} else {
			result.Set("candidate_uuid", candidate.UUID)
			already := candidate.InstallationUUID != nil
			made, err := activateSource(ctx, candidate.ID, "", source.Name, j.Actor, false, false)
			if message, refused := activationMessage(err); refused {
				result.Set("outcome", "failed")
				result.Set("message", message)
				result.Set("device", nil)
			} else if err != nil {
				return err
			} else {
				outcome := "activated"
				if already {
					outcome = "already_active"
				} else {
					activated++
				}
				device := php.NewObject()
				device.Set("uuid", made.DeviceUUID)
				device.Set("name", made.DeviceName)
				result.Set("outcome", outcome)
				result.Set("message", nil)
				result.Set("device", device)
			}
		}
		results = append(results, result)
		state.Set("status", "running")
		state.Set("results", results)
		if err := keepBatch(ctx, j.Batch, state); err != nil {
			return err
		}
	}
	if activated > 0 {
		// One deployment stamps every new installation, instead of one per source.
		if err := j.redeploy(ctx); err != nil {
			return err
		}
	}
	state.Set("status", "done")
	state.Set("results", results)

	return keepBatch(ctx, j.Batch, state)
}

// redeploy deploys the data source's running revision; a refusal leaves the new
// installations for its next deployment.
func (j ActivateSources) redeploy(ctx context.Context) error {
	adapter, err := adapterByID(ctx, j.Adapter)
	if err != nil {
		return err
	}
	_, err = operation(ctx, adapter.ID, "deploy", j.Actor, adapter.Applied, "")
	var refused *answer
	if errors.As(err, &refused) {
		slog.WarnContext(ctx, "Activated sources wait for the next deployment of their data source.", "adapter_uuid", adapter.UUID, "reason", refused.message)

		return nil
	}

	return err
}

// activationMessage is the message of an activation refused, a validation error's too (the
// billing account's device limit is one): it is that source's own result, and the sources
// after it are still activated.
func activationMessage(err error) (string, bool) {
	var refused *answer
	if errors.As(err, &refused) {
		return refused.message, true
	}
	answer := input.AnswerOf(err)
	if answer == nil {
		return "", false
	}
	decoded, _ := php.Decode(answer.Body)
	body, _ := php.ObjectOf(decoded)
	if body == nil {
		return "", false
	}

	return text(get(body, "message")), true
}

// Failed ends a batch that stopped, for a failure or with its worker. The sources it had
// activated keep their devices, so the data source is deployed for those too.
func (j ActivateSources) Failed(ctx context.Context, _ error) error {
	state, err := keptBatch(ctx, j.Batch)
	if err == nil {
		if state == nil {
			state = php.NewObject()
			state.Set("uuid", j.Batch)
			state.Set("total", php.Int(int64(len(j.Sources))))
			state.Set("results", php.List{})
		}
		state.Set("status", "failed")
		err = keepBatch(ctx, j.Batch, state)
	}
	waiting, failed := j.undeployed(ctx)
	if failed == nil && waiting {
		failed = j.redeploy(ctx)
	}

	return errors.Join(err, failed)
}

// undeployed says whether a source of the batch was activated since the data source, which
// still runs, was last deployed.
func (j ActivateSources) undeployed(ctx context.Context) (bool, error) {
	uuids := make([]string, 0, len(j.Sources))
	for _, source := range j.Sources {
		uuids = append(uuids, source.UUID)
	}

	return db.SelectOne[bool](ctx, `select exists (select 1 from public.device_installations i join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		join public.device_adapters a on a.id = c.device_adapter_id
		where a.id = ? and a.status = 'running' and c.uuid = any(?::uuid[]) and i.ended_at is null and not exists (select 1 from public.device_adapter_operations o
			where o.device_adapter_id = a.id and o.status <> 'failed' and o.action <> 'pause' and o.created_at > i.created_at))`, j.Adapter, uuids)
}
