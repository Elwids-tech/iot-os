package adapters

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Data sources saved and deleted (spec 041, Part 13g): AdapterController::store,
// update and destroy with AdapterService::fields, save, persist and delete. A save
// edits the draft revision in place until a deployment uses it (ADR-055).

// artifactClass is the model a missing device type revision is reported as.
const artifactClass = `App\Domain\DeviceProfiles\Models\DeviceProfileArtifact`

// fixtureKeys are the keys of a sample the rules keep, in the order they are written.
var fixtureKeys = []string{"topic", "payload", "payload_base64", "expect_error", "expected", "source", "received_at", "http", "poll", "truncated"}

// secretKeys are the secrets a save may send, in the order the rules name them.
var secretKeys = []string{"username", "password", "ca_certificate", "api_key", "token"}

// sourceFields is AdapterService::fields: the request checked and kept as the rules
// keep it, the source settings written out.
func sourceFields(ctx context.Context, input *php.Object) (*php.Object, *web.Response) {
	opcua := text(get(get(input, "source"), "type")) == "opcua"
	if opcua {
		if get(input, "code") == nil {
			input.Set("code", "")
		}
		if get(input, "fixtures") == nil {
			input.Set("fixtures", php.List{})
		}
	}
	code, fixtures := "required|string|max:64000", "present|array|max:10"
	if opcua {
		code, fixtures = "nullable|string|max:0", "present|array|max:0"
	}
	if invalid := rules.Validate(input, [][2]string{
		{"request_uuid", "sometimes|uuid"}, {"name", "required|string|max:255"}, {"artifact_uuid", "required|uuid"}, {"code", code},
		{"fixtures", fixtures}, {"fixtures.*.topic", "nullable|string|max:255"}, {"fixtures.*.payload", "nullable"},
		{"fixtures.*.payload_base64", "nullable|string|max:1398104"}, {"fixtures.*.expect_error", "sometimes|boolean"}, {"fixtures.*.expected", "sometimes|array"},
		{"fixtures.*.source", "sometimes|in:mqtt,webhook,poll"}, {"fixtures.*.received_at", "sometimes|nullable|date"}, {"fixtures.*.http", "sometimes|nullable|array"},
		{"fixtures.*.poll", "sometimes|nullable|array"}, {"fixtures.*.truncated", "sometimes|boolean"},
		{"source", "required|array"}, {"source.type", "required|in:platform,vendor,webhook,poll,opcua"},
		{"secrets", "sometimes|array:username,password,ca_certificate,api_key,token"}, {"secrets.username", "nullable|string|max:255"},
		{"secrets.password", "nullable|string|max:4096"}, {"secrets.ca_certificate", "nullable|string|max:16384"},
		{"secrets.api_key", "nullable|string|max:4096"}, {"secrets.token", "nullable|string|max:8192"},
	}); invalid.Any() {
		return nil, invalid.Response()
	}

	// What the rules keep: each field that has one, a sample's keys in the rules' order.
	v := php.NewObject()
	for _, key := range []string{"request_uuid", "name", "artifact_uuid", "code"} {
		if value, sent := input.Get(key); sent {
			v.Set(key, value)
		}
	}
	if value, sent := input.Get("secrets"); sent {
		kept := php.NewObject()
		given := asObject(value)
		for _, key := range secretKeys {
			if secret, sent := given.Get(key); sent {
				kept.Set(key, secret)
			}
		}
		v.Set("secrets", kept)
	}
	samples := asObject(get(input, "fixtures"))
	rows := php.NewObject()
	var made []string
	for _, key := range fixtureKeys {
		for _, row := range samples.Keys {
			sample, isArray := php.ObjectOf(samples.Values[row])
			if !isArray {
				continue
			}
			value, sent := sample.Get(key)
			if !sent {
				continue
			}
			kept, _ := rows.Get(row)
			if kept == nil {
				kept = php.NewObject()
				rows.Set(row, kept)
				made = append(made, row)
			}
			kept.(*php.Object).Set(key, value)
		}
	}
	ordered := php.NewObject()
	for _, row := range made {
		ordered.Set(row, rows.Values[row])
	}
	sorted := fixtureList(php.Array(ordered))

	source, refused := sourceSettings(ctx, asObject(get(input, "source")))
	if refused != nil {
		return nil, refused
	}
	v.Set("source", source)
	if get(v, "code") == nil {
		v.Set("code", "")
	}
	v.Set("fixtures", sorted)
	if len(php.EncodeStored(sorted, false)) > 6*1024*1024 {
		return nil, unprocessable("Test fixtures are too large.")
	}
	for _, sample := range sorted {
		_, payload := asObject(sample).Get("payload")
		if !payload && !filled(get(sample, "payload_base64")) {
			return nil, unprocessable("Each fixture requires a payload.")
		}
	}

	return v, nil
}

// artifactRow is a device type revision with its device type's state.
type artifactRow struct {
	ID             int64
	UUID           string
	ProfileID      int64
	DefinitionHash string
	Definition     string
	ProfileStatus  string
}

// sourceArtifact is AdapterService::artifact: a revision of one of the organization's
// device types, or PHP's 404.
func sourceArtifact(ctx context.Context, organization int64, uuid string) (*artifactRow, *web.Response, error) {
	found, err := db.Select[artifactRow](ctx, `select a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash, a.definition::text as definition,
			p.status as profile_status
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
		where a.uuid::text = ? and p.organization_id = ? limit 1`, strings.ToLower(uuid), organization)
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 {
		return nil, api.Message(http.StatusNotFound, "No query results for model ["+artifactClass+"]."), nil
	}

	return &found[0], nil, nil
}

// definitionOf is what a revision is: the settings a deployment runs.
func definitionOf(v *php.Object, artifact *artifactRow) *php.Object {
	definition := php.NewObject()
	definition.Set("name", get(v, "name"))
	definition.Set("code", get(v, "code"))
	definition.Set("fixtures", get(v, "fixtures"))
	definition.Set("source", get(v, "source"))
	definition.Set("artifact_uuid", artifact.UUID)
	definition.Set("profile_hash", artifact.DefinitionHash)

	return definition
}

// readingsKept are a device type revision's published readings by key, as
// AdapterService::droppedReadings collects them.
func readingsKept(definition string) *php.Object {
	published := php.NewObject()
	for _, parameter := range list(get(stored(&definition), "parameters")) {
		if get(parameter, "reports_state") == false || get(parameter, "kind") == "derived" {
			continue
		}
		published.Set(text(get(parameter, "key")), parameter)
	}

	return published
}

// droppedReadings is AdapterService::droppedReadings: the readings `from` publishes
// that `to` does not keep with the same parameter, data type and unit.
func droppedReadings(from, to string) []string {
	next := readingsKept(to)
	var dropped []string
	for _, key := range readingsKept(from).Keys {
		previous := readingsKept(from).Values[key]
		kept, there := next.Get(key)
		if there && kept != nil && strictlySame(get(kept, "uuid"), get(previous, "uuid")) && strictlySame(get(kept, "data_type"), get(previous, "data_type")) &&
			strictlySame(get(kept, "unit"), get(previous, "unit")) {
			continue
		}
		dropped = append(dropped, key)
	}

	return dropped
}

// sealedSecrets seals an `encrypted:array` column.
func sealedSecrets(ctx context.Context, secrets *php.Object) (string, error) {
	return crypt.EncryptString(ctx, php.EncodeStored(php.Array(secrets), false))
}

// deployedRevision is AdapterService::deployed: a revision a deployment has used.
func deployedRevision(ctx context.Context, a *adapterRow, revision *revisionRow) (bool, error) {
	if (a.Applied != nil && *a.Applied == revision.UUID) || (a.Desired != nil && *a.Desired == revision.UUID) {
		return true, nil
	}

	return db.SelectOne[bool](ctx, `select exists (select 1 from public.device_adapter_operations where revision_uuid = ?::uuid)`, revision.UUID)
}

// saved is a save's outcome: the data source, or PHP's refusal.
type saved struct {
	id      int64
	refused *web.Response
}

// errRefused carries a refusal out of a transaction, which rolls it back.
type errRefused struct{ answer *web.Response }

func (e *errRefused) Error() string { return "refused" }

func refuse(answer *web.Response) error { return &errRefused{answer} }

// saveSource is AdapterService::save: the request checked, then written as a draft.
// `existing` is nil for a new data source; `expected` is the draft revision the page saw.
func saveSource(ctx context.Context, organization int64, fields *php.Object, actor int64, existing *adapterRow, expected php.Value) (int64, *web.Response, error) {
	v, refused := sourceFields(ctx, fields)
	if refused != nil {
		return 0, refused, nil
	}
	artifact, refused, err := sourceArtifact(ctx, organization, text(get(v, "artifact_uuid")))
	if refused != nil || err != nil {
		return 0, refused, err
	}
	if artifact.ProfileStatus == "archived" {
		return 0, unprocessable("This profile is archived. Restore it before using it."), nil
	}
	var connection *connectionRow
	if text(get(get(v, "source"), "type")) == "opcua" {
		var adapter int64
		if existing != nil {
			adapter = existing.ID
		}
		source, found, refused, err := pointMapSource(ctx, organization, get(v, "source"), artifact, adapter)
		if refused != nil || err != nil {
			return 0, refused, err
		}
		v.Set("source", source)
		// A command point's parameter accepts commands: the device type gets a revision
		// with exactly that, published here, when it does not have one (spec 040 FR-005).
		if artifact, refused, err = deviceTypeFor(ctx, artifact, source.Values["point_map"], found); refused != nil || err != nil {
			return 0, refused, err
		}
		v.Set("artifact_uuid", artifact.UUID)
		connection = found
	}
	var id int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		id, err = persist(ctx, organization, v, actor, existing, expected, artifact, connection)

		return err
	})
	var answer *errRefused
	if errors.As(err, &answer) {
		return 0, answer.answer, nil
	}
	if err != nil {
		return 0, nil, err
	}

	return id, nil, nil
}

// syncLater is WebhookRoutes::syncLater for a saved data source, once the save is
// committed: a webhook source's receiver is told of it by SyncWebhookRoute.
func syncLater(ctx context.Context, id int64) error {
	adapter, err := adapterByID(ctx, id)
	if err != nil || adapter == nil || adapter.IngestID == nil {
		return err
	}
	_, err = queue.OnConnection(settings.From(ctx).AdapterQueueConnection).Dispatch(ctx, SyncWebhookRoute{Adapter: adapter.ID})

	return err
}

// persist is AdapterService::persist, in the save's transaction.
func persist(ctx context.Context, organization int64, v *php.Object, actor int64, existing *adapterRow, expected php.Value, artifact *artifactRow, connection *connectionRow) (int64, error) {
	if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, organization); err != nil {
		return 0, err
	}
	now := nowIn(ctx)
	source := asObject(get(v, "source"))
	kind := text(get(source, "type"))
	var adapter *adapterRow
	var draft *revisionRow
	if existing != nil {
		locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, existing.ID)
		if err != nil {
			return 0, err
		}
		if len(locked) == 0 {
			return 0, refuse(api.Message(http.StatusNotFound, ""))
		}
		adapter = &locked[0]
		// `$adapter->draft_revision === $expected`: the revision is an int or null by the
		// signature, and null never matches.
		if revision, whole := expected.(php.Int); !whole || int64(revision) != adapter.DraftRevision {
			return 0, refuse(api.Message(http.StatusConflict, "The adapter changed. Refresh before saving."))
		}
		if adapter.Status == "pending" {
			return 0, refuse(api.Message(http.StatusConflict, "Wait for the current deployment."))
		}
		if draft, err = currentRevision(ctx, adapter.ID); err != nil {
			return 0, err
		}
		if draft == nil {
			return 0, errors.New("the data source has no revision")
		}
		// Active devices keep their device type revision: another revision of the same
		// device type may only keep every reading they publish.
		if adapter.ArtifactID != artifact.ID {
			active, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_installations where ended_at is null
				and device_adapter_candidate_id in (select id from public.device_adapter_candidates where device_adapter_id = ?))`, adapter.ID)
			if err != nil {
				return 0, err
			}
			if active {
				current, err := db.SelectOne[artifactRow](ctx, `select a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash,
					a.definition::text as definition, '' as profile_status from public.device_profile_artifacts a where a.id = ?`, adapter.ArtifactID)
				if err != nil {
					return 0, err
				}
				if current.ProfileID != artifact.ProfileID {
					return 0, refuse(unprocessable("Create a separate adapter for a different profile while devices are active."))
				}
				if missing := droppedReadings(current.Definition, artifact.Definition); len(missing) > 0 {
					return 0, refuse(unprocessable("Active devices use " + strings.Join(missing, ", ") +
						", which this revision drops or changes. Choose a revision that keeps them, or create a separate adapter."))
				}
			}
		}
	}

	// Credentials belong to one kind of source; a broker password never becomes an API key.
	secrets := php.NewObject()
	previousType := ""
	if adapter != nil {
		previousType = adapter.sourceType()
		if previousType == kind {
			opened, err := adapter.secrets(ctx)
			if err != nil {
				return 0, err
			}
			secrets = opened
		}
	}
	given := asObject(get(v, "secrets"))
	for _, key := range given.Keys {
		if value := given.Values[key]; value != nil && value != "" {
			secrets.Set(key, value)
		}
	}
	kept := func(keys ...string) *php.Object {
		out := php.NewObject()
		for _, key := range secrets.Keys {
			for _, wanted := range keys {
				if key == wanted {
					out.Set(key, secrets.Values[key])
				}
			}
		}

		return out
	}
	switch kind {
	case "platform", "webhook":
		password, _ := secrets.Get("password")
		if previousType != kind || password == nil {
			random, err := authentication.RandomString(48)
			if err != nil {
				return 0, err
			}
			password = random
		}
		secrets = php.NewObject()
		secrets.Set("password", password)
	case "poll":
		secrets = kept("api_key", "token", "username", "password", "ca_certificate")
	case "opcua":
		// The connection keeps its own secrets; each revision snapshots them below.
		secrets = php.NewObject()
	default:
		secrets = kept("username", "password", "ca_certificate")
	}
	sealed, err := sealedSecrets(ctx, secrets)
	if err != nil {
		return 0, err
	}
	fixtures := php.EncodeKeepingZeros(get(v, "fixtures"), true)
	settings := php.EncodeStored(source, false)
	// A revision carries the connection as it was saved: its settings in the definition
	// (so a changed certificate makes a new revision) and its secrets in the encrypted
	// snapshot (spec 038 T049).
	var connectionID *int64
	revisionSecrets, sealedSnapshot := secrets, sealed
	var payload *php.Object
	if connection != nil {
		connectionID = &connection.ID
		if payload, err = connectionPayload(ctx, connection); err != nil {
			return 0, err
		}
		revisionSecrets = asObject(payload.Values["secrets"])
		if sealedSnapshot, err = sealedSecrets(ctx, revisionSecrets); err != nil {
			return 0, err
		}
	}

	var id int64
	if adapter == nil {
		ingest, err := ingestFor(kind, nil)
		if err != nil {
			return 0, err
		}
		id, err = db.SelectOne[int64](ctx, `insert into public.device_adapters (uuid, organization_id, created_by, name, device_profile_artifact_id, draft_revision,
				code, fixtures, source, secrets, ingest_id, adapter_connection_id, created_at, updated_at)
			values (?::uuid, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			text(get(v, "request_uuid")), organization, actor, get(v, "name"), artifact.ID, get(v, "code"), fixtures, settings, sealed, ingest, connectionID, wall(now), wall(now))
		if err != nil {
			return 0, err
		}
	} else {
		id = adapter.ID
		ingest, err := ingestFor(kind, adapter.IngestID)
		if err != nil {
			return 0, err
		}
		// Eloquent writes an `array` or `encrypted:array` column only when its decoded
		// value is no longer identical, so an unchanged one keeps its stored text.
		sameSource := php.Identical(php.Array(adapter.source()), php.Array(source))
		sameSecrets := false
		if adapter.Secrets != nil {
			opened, err := adapter.secrets(ctx)
			if err != nil {
				return 0, err
			}
			sameSecrets = php.Identical(php.Array(opened), php.Array(secrets))
		}
		if _, err := db.Exec(ctx, `update public.device_adapters set name = ?, device_profile_artifact_id = ?, draft_revision = draft_revision + 1, code = ?, fixtures = ?,
				source = case when ? then source else ?::json end, secrets = case when ? then secrets else ? end, ingest_id = ?, adapter_connection_id = ?, updated_at = ? where id = ?`,
			get(v, "name"), artifact.ID, get(v, "code"), fixtures, sameSource, settings, sameSecrets, sealed, ingest, connectionID, wall(now), id); err != nil {
			return 0, err
		}
	}

	definition := definitionOf(v, artifact)
	if payload != nil {
		definition.Set("connection", payload.Values["connection"])
	}
	hash := sha256.Sum256([]byte(php.EncodeCanonical(definition)))
	contentHash := hex.EncodeToString(hash[:])
	written := php.EncodeStored(definition, false)
	revision := int64(1)
	if draft != nil {
		deployed, err := deployedRevision(ctx, adapter, draft)
		if err != nil {
			return 0, err
		}
		revision = draft.Revision
		if deployed {
			draft = nil
			revision++
		}
	}
	if draft != nil {
		// The draft is edited in place; the same content keeps its test result.
		snapshot, err := db.SelectOne[string](ctx, `select secret_snapshot from public.device_adapter_revisions where id = ?`, draft.ID)
		if err != nil {
			return 0, err
		}
		before, err := openArray(ctx, &snapshot)
		if err != nil {
			return 0, err
		}
		definitionChanged := !bytes.Equal(php.Encode(decoded(&draft.Definition)), php.Encode(definition))
		snapshotChanged := !bytes.Equal(php.Encode(php.Array(before)), php.Encode(php.Array(revisionSecrets)))
		if draft.ContentHash != contentHash || definitionChanged || snapshotChanged {
			clearTest := draft.ContentHash != contentHash && (draft.TestResult != nil || draft.TestedAt != nil)
			if _, err := db.Exec(ctx, `update public.device_adapter_revisions set content_hash = ?, definition = ?, secret_snapshot = ?,
					test_result = case when ? then null else test_result end, tested_at = case when ? then null else tested_at end, updated_at = ? where id = ?`,
				contentHash, written, sealedSnapshot, clearTest, clearTest, wall(now), draft.ID); err != nil {
				return 0, err
			}
		}
	} else {
		if _, err := db.Exec(ctx, `insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?)`, id, revision, contentHash, written, sealedSnapshot, actor, wall(now), wall(now)); err != nil {
			return 0, err
		}
	}
	draftRevision, err := db.SelectOne[int64](ctx, `select draft_revision from public.device_adapters where id = ?`, id)
	if err != nil {
		return 0, err
	}
	uuid, err := db.SelectOne[string](ctx, `select uuid::text from public.device_adapters where id = ?`, id)
	if err != nil {
		return 0, err
	}
	err = audit.Record(ctx, audit.Entry{Action: "device.adapter.draft.saved", Organization: &organization, Actor: &actor, SubjectUUID: uuid,
		Details: map[string]any{"draft_revision": draftRevision, "revision": revision}})

	return id, err
}

// ingestFor is the webhook receiver's id for a webhook source: the one it has, or a new
// one. Other sources keep theirs.
func ingestFor(kind string, current *string) (any, error) {
	if current != nil || kind != "webhook" {
		if current == nil {
			return nil, nil
		}

		return *current, nil
	}
	random, err := authentication.RandomString(32)
	if err != nil {
		return nil, err
	}

	return random, nil
}

// StoreAdapter answers POST .../device-adapters: a new data source, its first revision
// a draft. The request's UUID makes a repeat harmless: the same setup answers the data
// source it made, another setup a 409.
func StoreAdapter(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceManage, authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"request_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	organization := access.In(ctx).OrganizationID
	actor := authentication.Current(r).ID
	request := strings.ToLower(text(get(fields, "request_uuid")))
	var made int64
	var refused *web.Response
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, organization); err != nil {
			return err
		}
		earlier, err := db.Select[struct {
			ID             int64
			OrganizationID int64
			CreatedBy      int64
		}](ctx, `select id, organization_id, created_by from public.device_adapters where uuid::text = ?`, request)
		if err != nil {
			return err
		}
		if len(earlier) == 0 {
			made, refused, err = saveSource(ctx, organization, fields, actor, nil, nil)

			return err
		}
		if earlier[0].OrganizationID != organization || earlier[0].CreatedBy != actor {
			refused = api.Message(http.StatusNotFound, "")

			return nil
		}
		v, answer := sourceFields(ctx, fields)
		if answer != nil {
			refused = answer

			return nil
		}
		artifact, answer, err := sourceArtifact(ctx, organization, text(get(v, "artifact_uuid")))
		if answer != nil || err != nil {
			refused = answer

			return err
		}
		first, err := db.Select[string](ctx, `select definition::text from public.device_adapter_revisions where device_adapter_id = ? and revision = 1 limit 1`, earlier[0].ID)
		if err != nil {
			return err
		}
		same := false
		if len(first) > 0 {
			stored := stored(&first[0])
			stored.Delete("connection")
			same = php.EncodeCanonical(php.Array(stored)) == php.EncodeCanonical(definitionOf(v, artifact))
		}
		if !same {
			refused = api.Message(http.StatusConflict, "This adapter setup request was already used.")

			return nil
		}
		made = earlier[0].ID

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	if err := syncLater(ctx, made); err != nil {
		return web.Fail(err)
	}

	return adapterAnswer(ctx, made, http.StatusCreated)
}

// adapterAnswer is `['data' => $this->service->view($adapter)]`.
func adapterAnswer(ctx context.Context, id int64, status int) *web.Response {
	adapter, err := adapterByID(ctx, id)
	if err != nil {
		return web.Fail(err)
	}
	view, err := adapterView(ctx, adapter, nowIn(ctx))
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", view)

	return answerWith(out).WithStatus(status)
}

// errNotWhole is PHP's TypeError for a draft revision sent as anything but a whole
// number: the service's parameter is an int under strict types.
var errNotWhole = errors.New("AdapterService::save(): Argument #5 ($expected) must be of type ?int")

// UpdateAdapter answers PUT .../device-adapters/{adapter}: the draft saved again, for
// the revision the page saw.
func UpdateAdapter(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage, authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	expected, whole := fields.Values["draft_revision"].(php.Int)
	if !whole {
		return web.Fail(errNotWhole)
	}
	ctx := r.Context()
	id, refused, err := saveSource(ctx, access.In(ctx).OrganizationID, fields, authentication.Current(r).ID, adapter, expected)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	if err := syncLater(ctx, id); err != nil {
		return web.Fail(err)
	}

	return adapterAnswer(ctx, id, http.StatusOK)
}

// DestroyAdapter answers DELETE .../device-adapters/{adapter}: a data source nothing
// uses, after the runtime let go of it.
func DestroyAdapter(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage, authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	if adapter.Status == "pending" {
		return api.Message(http.StatusConflict, "Wait for the current deployment to finish.")
	}
	reason, err := inUse(ctx, adapter)
	if err != nil {
		return web.Fail(err)
	}
	if reason != nil {
		return api.Message(http.StatusConflict, *reason+" Adapters in use cannot be deleted.")
	}
	tenants, err := db.Select[tenantRow](ctx, `select id, uuid::text as uuid, listen_port, runtime_token, ingress_admin_password
		from public.device_adapter_tenants where organization_id = ? limit 1`, adapter.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	usernames, err := db.Select[string](ctx, `select username from public.device_adapter_credentials where device_adapter_id = ? order by id`, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(tenants) > 0 && (adapter.Applied != nil || adapter.IngestID != nil || len(usernames) > 0) {
		payload, err := tenants[0].payload(ctx)
		if err != nil {
			return web.Fail(err)
		}
		names := php.List{}
		for _, name := range usernames {
			names = append(names, name)
		}
		body := php.NewObject()
		body.Set("tenant", payload)
		body.Set("adapter_uuid", adapter.UUID)
		body.Set("usernames", names)
		if _, refused, err := manager.Post(ctx, "/remove", body); refused != nil || err != nil {
			return answered(refused, err)
		}
	}
	if adapter.GatewayID != nil {
		if refused, err := revokeGateway(ctx, *adapter.GatewayID); refused != nil || err != nil {
			return answered(refused, err)
		}
	}
	actor := authentication.Current(r).ID
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where id = ? for update`, adapter.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return refuse(api.Message(http.StatusNotFound, ""))
		}
		again, err := inUse(ctx, &locked[0])
		if err != nil {
			return err
		}
		if locked[0].Status == "pending" || again != nil {
			return refuse(api.Message(http.StatusConflict, "The adapter changed while it was being deleted. Reload and try again."))
		}
		if _, err := db.Exec(ctx, `delete from public.device_adapters where id = ?`, adapter.ID); err != nil {
			return err
		}
		if adapter.GatewayID != nil {
			if _, err := db.Exec(ctx, `delete from public.device_discovery_candidates where sparkplug_gateway_id = ?`, *adapter.GatewayID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `delete from public.sparkplug_gateways where id = ?`, *adapter.GatewayID); err != nil {
				return err
			}
		}

		return audit.Record(ctx, audit.Entry{Action: "device.adapter.deleted", Organization: &locked[0].OrganizationID, Actor: &actor, SubjectUUID: locked[0].UUID,
			Details: map[string]any{"name": locked[0].Name}})
	})
	var answer *errRefused
	if errors.As(err, &answer) {
		return answer.answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// revokeGateway is BrokerProvisioner::revoke: the gateway's broker identity given a
// password nobody keeps and only the STATE subscription broker-admin needs.
func revokeGateway(ctx context.Context, gateway int64) (*web.Response, error) {
	config := settings.From(ctx)
	if strings.TrimSpace(config.BrokerAdminToken) == "" {
		return api.Message(http.StatusServiceUnavailable, "Broker provisioning is not configured."), nil
	}
	found, err := db.SelectOne[struct {
		Username string
		HostID   string
	}](ctx, `select g.username, c.host_id from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where g.id = ?`, gateway)
	if err != nil {
		return nil, err
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return nil, err
	}
	rule := php.NewObject()
	rule.Set("permission", "allow")
	rule.Set("action", "subscribe")
	rule.Set("topic", "spBv1.0/STATE/"+found.HostID)
	body := php.NewObject()
	body.Set("username", found.Username)
	body.Set("password", password)
	body.Set("rules", php.List{rule})
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(config.BrokerAdminURL, "/")+"/clients", bytes.NewReader(php.Encode(body)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+config.BrokerAdminToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		// Laravel's client throws on a connection that fails: a 500.
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return api.Message(http.StatusServiceUnavailable, "Broker credential or namespace provisioning failed."), nil
	}

	return nil, nil
}
