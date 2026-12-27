package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/outbox"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Profile migrations (spec 042, research R1 to R3 of spec 043's plan): one confirmed
// request moves a profile's active devices on older revisions to its latest revision,
// each by an ordinary activation, one item per device. Only this build serves them
// (ADR-060). A run settles a device when the runtime answers its activation; the job
// keeps at most migrationInFlight activations waiting on the runtime at once.

const (
	// migrationClass only names a missing run in a 404, as PHP would; no row stores it,
	// and PHP has no such model (ADR-060), so it is not a stored class name.
	migrationClass      = "App\\Domain\\DeviceProfiles\\Models\\DeviceProfileMigration"
	profileModelClass   = `App\Domain\DeviceProfiles\Models\DeviceProfile`
	profileView         = "DeviceProfile.view"
	maxMigrationDevices = 500
	migrationInFlight   = 50
	migrationItemsPage  = 100
	migrationPause      = 5 * time.Second
	// migrationPatience is how long a run waits for the runtime to answer one device.
	migrationPatience = 15 * time.Minute
)

func init() {
	access.Bind(access.Binding{Parameter: "migration", After: "migrations", Table: "device_profile_migrations", Class: migrationClass, Organization: "organization_id"})
}

// Why a device on an older revision is not moved, as a code and the words shown for it.
var migrationSkips = map[string]string{
	"moving":              "The device is moving to another organization.",
	"pending_deployment":  "Wait for the device's pending deployment to finish.",
	"outstanding_command": "Finish the device's outstanding commands first.",
	"needs_review":        "The source has a new birth certificate. Review its metrics on the device first.",
	"draft_differs":       "The device has configuration changes that are not activated. Activate or discard them first.",
	"does_not_fit":        "The new version does not fit the device's mappings. Review them on its Configuration tab.",
}

var migrationSkipOrder = []string{"moving", "pending_deployment", "outstanding_command", "needs_review", "draft_differs", "does_not_fit"}

// migrationProfile is the path's profile and its latest published revision.
type migrationProfile struct {
	ID             int64
	UUID           string
	Name           string
	Status         string
	OrganizationID int64
	ArtifactID     *int64
	ArtifactUUID   *string
	Revision       *int64
	Definition     *string
}

func (p *migrationProfile) subject() *audit.Subject {
	return &audit.Subject{Type: profileModelClass, ID: p.ID, UUID: p.UUID, Name: p.Name}
}

func migrationProfileOf(ctx context.Context, id int64) (*migrationProfile, error) {
	found, err := db.Select[migrationProfile](ctx, `select profile.id, profile.uuid::text as uuid, profile.name, profile.status, profile.organization_id,
			artifact.id as artifact_id, artifact.uuid::text as artifact_uuid, artifact.revision, artifact.definition::text as definition
		from public.device_profiles profile
		left join lateral (select id, uuid, revision, definition from public.device_profile_artifacts
			where device_profile_id = profile.id and status = 'active' order by revision desc limit 1) artifact on true
		where profile.id = ? and profile.deleted_at is null`, id)
	if err != nil || len(found) == 0 {
		return nil, errors.Join(err, errors.New("the profile is gone"))
	}

	return &found[0], nil
}

// migratingDevice is an active device of the profile on an older revision.
type migratingDevice struct {
	ID            int64
	UUID          string
	Name          string
	Draft         *string
	DraftRevision int64
	Deployment    string
	Applied       string
	Definition    string
	Revision      int64
	SourceBirth   *int64
	Commanding    bool
	Moving        bool
}

const migratingColumns = `device.id, device.uuid::text as uuid, device.name, device.draft::text as draft, device.draft_revision,
	device.deployment_status as deployment, device.applied_configuration_uuid::text as applied, configuration.definition::text as definition,
	artifact.revision, source.birth_revision as source_birth,
	exists (select 1 from public.device_commands command where command.device_id = device.id and command.outstanding_key is not null) as commanding,
	exists (select 1 from public.device_move_devices moving where moving.outstanding_key = device.id) as moving
	from public.devices device
	join public.device_configurations configuration on configuration.uuid = device.applied_configuration_uuid
	join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
	left join public.device_discovery_candidates source on source.id = device.device_discovery_candidate_id`

// skipOf is the reason a device cannot move to the target artifact now, or "".
func (d migratingDevice) skipOf(target string) string {
	definition, _ := php.Decode([]byte(d.Definition))
	switch {
	case d.Moving:
		return "moving"
	case d.Deployment == "pending":
		return "pending_deployment"
	case d.Commanding:
		return "outstanding_command"
	case !sameBirthRevision(d.SourceBirth, at(definition, "birth_revision")):
		return "needs_review"
	case draftDiffers(d.Draft, definition, target):
		return "draft_differs"
	}

	return ""
}

// migrationSkipOf is skipOf, then whether the target revision fits the device's source
// and mappings: its draft for the target is compiled as an activation would compile it,
// and a refusal (a new reported parameter with no mapping, a mapped one removed or of
// another type) skips the device before anything is written (spec 042, "does not fit").
func (d migratingDevice) migrationSkipOf(ctx context.Context, target string) (string, error) {
	if reason := d.skipOf(target); reason != "" {
		return reason, nil
	}
	configured, err := readConfiguredDevice(ctx, d.ID)
	if err != nil {
		return "", err
	}
	draft := php.EncodeStored(d.migrationDraft(target), false)
	configured.Draft = &draft
	if _, err := compileConfiguration(ctx, configured); err != nil {
		if answerOf(err) != nil {
			return "does_not_fit", nil
		}

		return "", err
	}

	return "", nil
}

// migrationDraft is the draft a migration activates: the applied configuration's source
// and mappings on the target revision.
func (d migratingDevice) migrationDraft(target string) *php.Object {
	applied, _ := php.Decode([]byte(d.Definition))
	draft := php.NewObject()
	draft.Set("artifact_uuid", target)
	draft.Set("candidate_uuid", at(at(applied, "source"), "candidate_uuid"))
	draft.Set("birth_revision", at(applied, "birth_revision"))
	mappings := php.List{}
	_, list := keysOf(at(applied, "mappings"))
	for _, mapping := range list {
		kept := php.NewObject()
		for _, key := range []string{"parameter_uuid", "metric", "conversion_mode", "ingress_conversion", "command_metric"} {
			kept.Set(key, at(mapping, key))
		}
		mappings = append(mappings, kept)
	}
	draft.Set("mappings", mappings)

	return draft
}

// draftDiffers is whether a saved draft asks for something its applied configuration
// does not: another revision, source or mappings. No draft differs from nothing, and a
// draft an earlier attempt pointed at the target, with the same source and mappings, is
// the migration's own.
func draftDiffers(saved *string, applied php.Value, target string) bool {
	if saved == nil {
		return false
	}
	draft, _ := php.Decode([]byte(*saved))
	if draft == nil {
		return false
	}
	revision := phpStringOf(at(draft, "artifact_uuid"))
	if (revision != phpStringOf(at(applied, "profile_artifact_uuid")) && revision != target) ||
		phpStringOf(at(draft, "candidate_uuid")) != phpStringOf(at(at(applied, "source"), "candidate_uuid")) {
		return true
	}

	return !slices.Equal(mappingSignature(at(draft, "mappings")), mappingSignature(at(applied, "mappings")))
}

func mappingSignature(mappings php.Value) []string {
	var signature []string
	_, list := keysOf(mappings)
	for _, mapping := range list {
		signature = append(signature, phpStringOf(at(mapping, "parameter_uuid"))+"|"+phpStringOf(at(mapping, "metric"))+"|"+phpStringOf(at(mapping, "command_metric")))
	}
	sort.Strings(signature)

	return signature
}

// migrationScope is what a request asks: the target revision and the older ones.
type migrationScope struct {
	Profile *migrationProfile
	Target  int64
	From    []int64
}

// scopeOf validates a preview's or a start's body against the path's profile.
func scopeOf(ctx context.Context, fields *php.Object) (*migrationScope, *web.Response) {
	in := access.In(ctx)
	bound := in.BoundAt("profile")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(ctx, profileView); refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceActivate); refused != nil {
		return nil, refused
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"target_revision", "sometimes|integer|min:1"},
		{"from_revisions", "sometimes|array|min:1|max:100"},
		{"from_revisions.*", "integer|min:1|distinct"},
	}); invalid.Any() {
		return nil, invalid.Response()
	}
	profile, err := migrationProfileOf(ctx, bound.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if profile.Status == "archived" {
		return nil, api.Message(http.StatusUnprocessableEntity, "This profile is archived. Restore it before using it.")
	}
	if profile.Revision == nil {
		return nil, api.Message(http.StatusUnprocessableEntity, "Publish this profile before moving devices to it.")
	}
	scope := &migrationScope{Profile: profile, Target: *profile.Revision}
	if value, sent := fields.Get("target_revision"); sent && rules.Whole(value) != scope.Target {
		invalid := &api.Invalid{}
		invalid.Add("target_revision", "Devices move to the latest version, "+strconv.FormatInt(scope.Target, 10)+".")

		return nil, invalid.Response()
	}
	if value, sent := fields.Get("from_revisions"); sent {
		invalid := &api.Invalid{}
		for i, item := range listOf(value) {
			revision := rules.Whole(item)
			if revision >= scope.Target {
				invalid.Add("from_revisions."+strconv.Itoa(i), "Choose versions older than "+strconv.FormatInt(scope.Target, 10)+".")
			}
			scope.From = append(scope.From, revision)
		}
		if invalid.Any() {
			return nil, invalid.Response()
		}
		slices.Sort(scope.From)
	}

	return scope, nil
}

// devicesOf are the organization's active devices on the scope's older revisions.
func (s *migrationScope) devicesOf(ctx context.Context) ([]migratingDevice, error) {
	where := ` where device.organization_id = ? and device.lifecycle = 'active' and artifact.device_profile_id = ? and artifact.revision < ?`
	args := []any{s.Profile.OrganizationID, s.Profile.ID, s.Target}
	if len(s.From) > 0 {
		where += ` and artifact.revision in (?)`
		args = append(args, db.In(s.From))
	}

	return db.Select[migratingDevice](ctx, `select `+migratingColumns+where+` order by device.id`, args...)
}

// Preview shapes.
type migrationChange struct {
	ParameterUUID string   `json:"parameter_uuid"`
	Key           string   `json:"key"`
	Change        string   `json:"change"`
	Fields        []string `json:"fields"`
}

type migrationVersion struct {
	Revision int64             `json:"revision"`
	Devices  int               `json:"devices"`
	Changes  []migrationChange `json:"changes"`
}

type migrationSkipCount struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Devices int    `json:"devices"`
}

type migrationDeviceShown struct {
	UUID     string  `json:"uuid"`
	Name     string  `json:"name"`
	Revision int64   `json:"revision"`
	Reason   *string `json:"reason"`
}

type migrationRule struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type migrationRules struct {
	Continue int             `json:"continue"`
	Stop     []migrationRule `json:"stop"`
}

type migrationPreview struct {
	PreviewHash    string                 `json:"preview_hash"`
	CanConfirm     bool                   `json:"can_confirm"`
	TargetRevision int64                  `json:"target_revision"`
	Versions       []migrationVersion     `json:"versions"`
	Ready          int                    `json:"ready"`
	ThisRun        int                    `json:"this_run"`
	Skipped        []migrationSkipCount   `json:"skipped"`
	Devices        []migrationDeviceShown `json:"devices"`
	Automations    migrationRules         `json:"automations"`
	Geofences      migrationRules         `json:"geofences"`
}

// preview is what a run with this scope would do now; it changes nothing.
func (s *migrationScope) preview(ctx context.Context) (*migrationPreview, []migratingDevice, error) {
	found, err := s.devicesOf(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := &migrationPreview{TargetRevision: s.Target, Versions: []migrationVersion{}, Skipped: []migrationSkipCount{}, Devices: []migrationDeviceShown{},
		Automations: migrationRules{Stop: []migrationRule{}}, Geofences: migrationRules{Stop: []migrationRule{}}}
	perVersion := map[int64]int{}
	skipped := map[string]int{}
	var ready []migratingDevice
	hashed := php.List{s.Profile.UUID, php.Int(s.Target)}
	target := ""
	if s.Profile.ArtifactUUID != nil {
		target = *s.Profile.ArtifactUUID
	}
	for _, device := range found {
		perVersion[device.Revision]++
		reason, err := device.migrationSkipOf(ctx, target)
		if err != nil {
			return nil, nil, err
		}
		shown := migrationDeviceShown{UUID: device.UUID, Name: device.Name, Revision: device.Revision}
		if reason != "" {
			skipped[reason]++
			shown.Reason = &reason
		} else {
			ready = append(ready, device)
		}
		out.Devices = append(out.Devices, shown)
		hashed = append(hashed, php.List{device.UUID, device.Applied, reason})
	}
	out.Ready = len(ready)
	out.ThisRun = min(len(ready), maxMigrationDevices)
	for _, reason := range migrationSkipOrder {
		if skipped[reason] > 0 {
			out.Skipped = append(out.Skipped, migrationSkipCount{Reason: reason, Message: migrationSkips[reason], Devices: skipped[reason]})
		}
	}
	revisions := make([]int64, 0, len(perVersion))
	for revision := range perVersion {
		revisions = append(revisions, revision)
	}
	slices.Sort(revisions)
	for _, revision := range revisions {
		changes, err := s.changesFrom(ctx, revision)
		if err != nil {
			return nil, nil, err
		}
		out.Versions = append(out.Versions, migrationVersion{Revision: revision, Devices: perVersion[revision], Changes: changes})
	}
	moving := map[string]bool{}
	for _, device := range ready[:out.ThisRun] {
		moving[device.UUID] = true
	}
	if out.Automations, err = automationsOf(ctx, s.Profile.OrganizationID, moving); err != nil {
		return nil, nil, err
	}
	if out.Geofences, err = geofencesOf(ctx, s.Profile.OrganizationID, moving); err != nil {
		return nil, nil, err
	}
	for _, rule := range out.Automations.Stop {
		hashed = append(hashed, rule.UUID)
	}
	for _, rule := range out.Geofences.Stop {
		hashed = append(hashed, rule.UUID)
	}
	sum := sha256.Sum256([]byte(php.EncodeStored(hashed, false)))
	out.PreviewHash = hex.EncodeToString(sum[:])
	out.CanConfirm = out.ThisRun > 0

	return out, ready[:out.ThisRun], nil
}

// changesFrom are the parameters that differ between an older revision and the target.
func (s *migrationScope) changesFrom(ctx context.Context, revision int64) ([]migrationChange, error) {
	older, err := db.Select[string](ctx, `select definition::text from public.device_profile_artifacts where device_profile_id = ? and revision = ? order by id limit 1`,
		s.Profile.ID, revision)
	if err != nil {
		return nil, err
	}
	changes := []migrationChange{}
	if len(older) == 0 || s.Profile.Definition == nil {
		return changes, nil
	}
	before := revisionParameters(older[0])
	after := revisionParameters(*s.Profile.Definition)
	compared := []string{"key", "label", "kind", "data_type", "unit", "reports_state", "accepts_command"}
	for _, uuid := range after.order {
		now := after.byUUID[uuid]
		was, existed := before.byUUID[uuid]
		if !existed {
			changes = append(changes, migrationChange{ParameterUUID: uuid, Key: phpStringOf(at(now, "key")), Change: "added", Fields: []string{}})

			continue
		}
		fields := []string{}
		for _, field := range compared {
			if !php.Identical(at(was, field), at(now, field)) {
				fields = append(fields, field)
			}
		}
		if len(fields) == 0 && php.EncodeCanonical(was) != php.EncodeCanonical(now) {
			fields = append(fields, "other")
		}
		if len(fields) > 0 {
			changes = append(changes, migrationChange{ParameterUUID: uuid, Key: phpStringOf(at(now, "key")), Change: "changed", Fields: fields})
		}
	}
	for _, uuid := range before.order {
		if _, kept := after.byUUID[uuid]; !kept {
			changes = append(changes, migrationChange{ParameterUUID: uuid, Key: phpStringOf(at(before.byUUID[uuid], "key")), Change: "removed", Fields: []string{}})
		}
	}

	return changes, nil
}

type definedParameters struct {
	order  []string
	byUUID map[string]php.Value
}

func revisionParameters(definition string) definedParameters {
	decoded, _ := php.Decode([]byte(definition))
	out := definedParameters{byUUID: map[string]php.Value{}}
	_, list := keysOf(at(decoded, "parameters"))
	for _, parameter := range list {
		uuid := phpStringOf(at(parameter, "uuid"))
		out.order = append(out.order, uuid)
		out.byUUID[uuid] = parameter
	}

	return out
}

// automationsOf are the running automations that bind a moving device. Rebinding them
// is not built yet (PR 4 of the plan): each stops when its device moves, as after any
// activation, and is listed so the person knows before confirming.
func automationsOf(ctx context.Context, organization int64, moving map[string]bool) (migrationRules, error) {
	out := migrationRules{Stop: []migrationRule{}}
	if len(moving) == 0 {
		return out, nil
	}
	workflows, err := db.Select[struct {
		UUID     string
		Name     string
		Workflow string
	}](ctx, `select uuid::text as uuid, name, workflow::text as workflow from public.automation_workflows
		where organization_id = ? and desired_deployment_uuid is not null and archived_at is null
		  and workflow->>'schema_version' = 'automation-workflow.v2' order by name, id`, organization)
	if err != nil {
		return out, err
	}
	for _, workflow := range workflows {
		decoded, _ := php.Decode([]byte(workflow.Workflow))
		graph, _ := php.ObjectOf(decoded)
		if graph == nil {
			continue
		}
		if slices.ContainsFunc(WorkflowDevices(graph), func(uuid string) bool { return moving[uuid] }) {
			out.Stop = append(out.Stop, migrationRule{UUID: workflow.UUID, Name: workflow.Name, Reason: "not_carried"})
		}
	}

	return out, nil
}

// geofencesOf are the geofence assignments of moving devices, which stop as automations do.
func geofencesOf(ctx context.Context, organization int64, moving map[string]bool) (migrationRules, error) {
	out := migrationRules{Stop: []migrationRule{}}
	if len(moving) == 0 {
		return out, nil
	}
	uuids := make([]string, 0, len(moving))
	for uuid := range moving {
		uuids = append(uuids, uuid)
	}
	assignments, err := db.Select[migrationRule](ctx, `select assignment.uuid::text as uuid, coalesce(fence.name, '') || ' · ' || device.name as name, 'not_carried' as reason
		from public.geofence_assignments assignment
		join public.device_location_bindings binding on binding.id = assignment.device_location_binding_id
		join public.devices device on device.id = binding.device_id
		left join public.geofences fence on fence.id = assignment.geofence_id
		where binding.organization_id = ? and device.uuid::text in (?) order by name, assignment.id`, organization, db.In(uuids))
	if err != nil {
		return out, err
	}
	out.Stop = append(out.Stop, assignments...)

	return out, nil
}

// PreviewProfileMigration answers `POST .../device-profiles/{profile}/migrations/preview`.
func PreviewProfileMigration(r *web.Request) *web.Response {
	ctx := r.Context()
	scope, refused := scopeOf(ctx, input.JSON(r))
	if refused != nil {
		return refused
	}
	preview, _, err := scope.preview(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(struct {
		Data *migrationPreview `json:"data"`
	}{preview})
}

// StoreProfileMigration answers `POST .../device-profiles/{profile}/migrations`: the
// run queued, or the run a repeated request started.
func StoreProfileMigration(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"operation_uuid", "required|uuid"},
		{"preview_hash", "required|string|size:64"},
	}); invalid.Any() {
		return invalid.Response()
	}
	scope, refused := scopeOf(ctx, fields)
	if refused != nil {
		return refused
	}
	operation := text2(fields, "operation_uuid")
	from := php.List{}
	for _, revision := range scope.From {
		from = append(from, php.Int(revision))
	}
	request := sha256.Sum256([]byte(php.EncodeStored(php.List{scope.Profile.UUID, php.Int(scope.Target), from}, false)))
	hash := hex.EncodeToString(request[:])
	if existing, refused := existingMigration(ctx, in, operation, hash); refused != nil || existing != 0 {
		if refused != nil {
			return refused
		}

		return migrationAnswer(r, existing, http.StatusOK)
	}
	preview, ready, err := scope.preview(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if text2(fields, "preview_hash") != preview.PreviewHash {
		answer := web.JSON(struct {
			Message string            `json:"message"`
			Preview *migrationPreview `json:"preview"`
		}{"What would move has changed. Check the new preview and confirm again.", preview})
		answer.Status = http.StatusConflict

		return answer
	}
	if !preview.CanConfirm {
		return api.Message(http.StatusUnprocessableEntity, "No device can move to version "+strconv.FormatInt(scope.Target, 10)+" now.")
	}
	var run int64
	repeated := false
	err = db.Transaction(ctx, func(ctx context.Context) error {
		// Serialize starts per profile, so a retried request cannot start two runs.
		if _, err := db.Exec(ctx, `select id from public.device_profiles where id = ? for update`, scope.Profile.ID); err != nil {
			return err
		}
		if existing, refused := existingMigration(ctx, in, operation, hash); refused != nil || existing != 0 {
			if refused != nil {
				return refuse(refused)
			}
			run, repeated = existing, true

			return nil
		}
		open, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profile_migrations where device_profile_id = ? and status in ('queued', 'running'))`,
			scope.Profile.ID)
		if err != nil {
			return err
		}
		if open {
			return refuse(api.Message(http.StatusConflict, "Devices of this profile are already moving. Wait for that run to finish."))
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if run, err = db.SelectOne[int64](ctx, `insert into public.device_profile_migrations (uuid, organization_id, device_profile_id, device_profile_artifact_id,
				kind, target_revision, from_revisions, request_hash, status, created_by, created_at, updated_at)
			values (?::uuid, ?, ?, ?, 'migration', ?, ?::jsonb, ?, 'queued', ?, ?, ?) returning id`,
			operation, scope.Profile.OrganizationID, scope.Profile.ID, *scope.Profile.ArtifactID, scope.Target, string(php.Encode(from)), hash, in.User.ID, now, now); err != nil {
			return err
		}
		for _, device := range ready {
			if _, err := db.Exec(ctx, `insert into public.device_profile_migration_items (device_profile_migration_id, device_id, from_configuration_uuid,
					status, attempts, created_at, updated_at) values (?, ?, ?::uuid, 'pending', 0, ?, ?)`, run, device.ID, device.Applied, now, now); err != nil {
				return err
			}
		}
		for _, shown := range preview.Devices {
			if shown.Reason == nil {
				continue
			}
			if _, err := db.Exec(ctx, `insert into public.device_profile_migration_items (device_profile_migration_id, device_id, from_configuration_uuid,
					status, reason, attempts, created_at, updated_at)
				select ?, device.id, device.applied_configuration_uuid, 'skipped', ?, 0, ?, ? from public.devices device where device.uuid = ?::uuid`,
				run, migrationSkips[*shown.Reason], now, now, shown.UUID); err != nil {
				return err
			}
		}
		organization := scope.Profile.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device_profile.migration.started", Organization: &organization, Actor: &in.User.ID,
			Subject: scope.Profile.subject(), Details: map[string]any{"run_uuid": operation, "target_revision": scope.Target, "count": len(ready),
				"skipped": len(preview.Devices) - len(ready)}}); err != nil {
			return err
		}

		return outbox.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, MigrateProfileDevices{Run: run})
	})
	if stop := answerOf(err); stop != nil {
		return stop
	}
	if err != nil {
		return web.Fail(err)
	}
	if repeated {
		return migrationAnswer(r, run, http.StatusOK)
	}

	return migrationAnswer(r, run, http.StatusAccepted)
}

// existingMigration is the run an operation UUID started, refused when it is another
// organization's or asked for something else.
func existingMigration(ctx context.Context, in *access.Context, operation, hash string) (int64, *web.Response) {
	found, err := db.Select[struct {
		ID             int64
		OrganizationID int64
		RequestHash    string
	}](ctx, `select id, organization_id, request_hash from public.device_profile_migrations where uuid::text = ?`, operation)
	if err != nil {
		return 0, web.Fail(err)
	}
	if len(found) == 0 {
		return 0, nil
	}
	if found[0].OrganizationID != in.OrganizationID {
		return 0, api.Message(http.StatusNotFound, "")
	}
	if found[0].RequestHash != hash {
		return 0, api.Message(http.StatusConflict, "This operation UUID was already used for a different migration.")
	}

	return found[0].ID, nil
}

// pathMigration is the path's run, refused when it is not the path profile's.
func pathMigration(r *web.Request, permissions ...string) (int64, *web.Response) {
	in := access.In(r.Context())
	bound, profile := in.BoundAt("migration"), in.BoundAt("profile")
	if bound == nil || profile == nil || bound.OrganizationID != in.OrganizationID || profile.OrganizationID != in.OrganizationID {
		return 0, api.Message(http.StatusNotFound, "")
	}
	same, err := db.SelectOne[bool](r.Context(), `select exists (select 1 from public.device_profile_migrations where id = ? and device_profile_id = ?)`, bound.ID, profile.ID)
	if err != nil {
		return 0, web.Fail(err)
	}
	if !same {
		return 0, api.Message(http.StatusNotFound, "")
	}
	for _, permission := range permissions {
		if refused := access.Authorize(r.Context(), permission); refused != nil {
			return 0, refused
		}
	}

	return bound.ID, nil
}

// ShowProfileMigration answers `GET .../device-profiles/{profile}/migrations/{migration}`.
func ShowProfileMigration(r *web.Request) *web.Response {
	run, refused := pathMigration(r, profileView)
	if refused != nil {
		return refused
	}
	query := php.NewObject()
	for _, key := range []string{"cursor", "status"} {
		if value, sent := api.Query(r)[key]; sent {
			query.Set(key, rules.From(value))
		}
	}
	if invalid := rules.Validate(query, [][2]string{{"cursor", "sometimes|string|max:512"}, {"status", "sometimes|in:pending,requested,applied,failed,skipped"}}); invalid.Any() {
		return invalid.Response()
	}

	return migrationAnswer(r, run, http.StatusOK)
}

// RetryProfileMigration answers `POST .../device-profiles/{profile}/migrations/{migration}/retry`.
func RetryProfileMigration(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	run, refused := pathMigration(r, profileView, authorization.DeviceActivate)
	if refused != nil {
		return refused
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := migrationRunBy(ctx, `id = ? for update`, run)
		if err != nil {
			return err
		}
		if !bulkFinished(locked.Status) {
			return refuse(api.Message(http.StatusConflict, "Wait for the run to finish before retrying."))
		}
		open, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profile_migrations where device_profile_id = ? and status in ('queued', 'running'))`,
			locked.ProfileID)
		if err != nil {
			return err
		}
		if open {
			return refuse(api.Message(http.StatusConflict, "Devices of this profile are already moving. Wait for that run to finish."))
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		result, err := db.Exec(ctx, `update public.device_profile_migration_items set status = 'pending', reason = null, operation_uuid = null,
			to_configuration_uuid = null, attempts = attempts + 1, updated_at = ? where device_profile_migration_id = ? and status = 'failed'`, now, locked.ID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return refuse(api.Message(http.StatusConflict, "This run has no failed devices to retry."))
		}
		if _, err := db.Exec(ctx, `update public.device_profile_migrations set status = 'queued', started_at = null, finished_at = null, updated_at = ? where id = ?`, now, locked.ID); err != nil {
			return err
		}
		profile, err := migrationProfileOf(ctx, locked.ProfileID)
		if err != nil {
			return err
		}
		organization := locked.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device_profile.migration.retried", Organization: &organization, Actor: &in.User.ID,
			Subject: profile.subject(), Details: map[string]any{"run_uuid": locked.UUID, "count": count}}); err != nil {
			return err
		}

		return outbox.OnConnection(settings.From(ctx).DeviceQueueConnection).Dispatch(ctx, MigrateProfileDevices{Run: locked.ID})
	})
	if stop := answerOf(err); stop != nil {
		return stop
	}
	if err != nil {
		return web.Fail(err)
	}

	return migrationAnswer(r, run, http.StatusAccepted)
}

// migrationRun is a device_profile_migrations row.
type migrationRun struct {
	ID             int64
	UUID           string
	OrganizationID int64
	ProfileID      int64
	ArtifactID     int64
	Kind           string
	TargetRevision int64
	FromRevisions  string
	Status         string
	CreatedBy      int64
	StartedAt      *time.Time
	FinishedAt     *time.Time
	CreatedAt      time.Time
}

const migrationRunColumns = `id, uuid::text as uuid, organization_id, device_profile_id as profile_id, device_profile_artifact_id as artifact_id, kind,
	target_revision, from_revisions::text as from_revisions, status, created_by, started_at, finished_at, created_at`

func migrationRunBy(ctx context.Context, condition string, args ...any) (*migrationRun, error) {
	found, err := db.Select[migrationRun](ctx, `select `+migrationRunColumns+` from public.device_profile_migrations where `+condition, args...)
	if err != nil || len(found) == 0 {
		return nil, errors.Join(err, errors.New("the migration is gone"))
	}

	return &found[0], nil
}

type migrationItemShown struct {
	DeviceUUID   string  `json:"device_uuid"`
	DeviceName   string  `json:"device_name"`
	FromRevision *int64  `json:"from_revision"`
	Status       string  `json:"status"`
	Reason       *string `json:"reason"`
	Attempts     int     `json:"attempts"`
}

type migrationShown struct {
	UUID           string               `json:"uuid"`
	Kind           string               `json:"kind"`
	Status         string               `json:"status"`
	ProfileUUID    string               `json:"profile_uuid"`
	TargetRevision int64                `json:"target_revision"`
	FromRevisions  json.RawMessage      `json:"from_revisions"`
	Counts         map[string]int64     `json:"counts"`
	CreatedBy      int64                `json:"created_by"`
	CreatedAt      string               `json:"created_at"`
	StartedAt      *string              `json:"started_at"`
	FinishedAt     *string              `json:"finished_at"`
	Items          []migrationItemShown `json:"items"`
	NextCursor     *string              `json:"next_cursor"`
}

func migrationAnswer(r *web.Request, id int64, status int) *web.Response {
	ctx := r.Context()
	run, err := migrationRunBy(ctx, `id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	profile, err := db.SelectOne[string](ctx, `select uuid::text from public.device_profiles where id = ?`, run.ProfileID)
	if err != nil {
		return web.Fail(err)
	}
	counts, err := migrationCounts(ctx, run.ID)
	if err != nil {
		return web.Fail(err)
	}
	only := ""
	if value, sent := api.Query(r)["status"]; sent && r.Method == http.MethodGet {
		only, _ = value.(string)
	}
	items, next, err := migrationItems(ctx, run.ID, only, api.CursorOf(r))
	if err != nil {
		return web.Fail(err)
	}
	answer := web.JSON(struct {
		Data migrationShown `json:"data"`
	}{migrationShown{
		UUID: run.UUID, Kind: run.Kind, Status: run.Status, ProfileUUID: profile, TargetRevision: run.TargetRevision,
		FromRevisions: json.RawMessage(run.FromRevisions), Counts: counts, CreatedBy: run.CreatedBy, CreatedAt: api.Time(run.CreatedAt),
		StartedAt: api.TimeOrNull(run.StartedAt), FinishedAt: api.TimeOrNull(run.FinishedAt), Items: items, NextCursor: next,
	}})
	answer.Status = status

	return answer
}

func migrationCounts(ctx context.Context, run int64) (map[string]int64, error) {
	rows, err := db.Select[struct {
		Status string
		Total  int64
	}](ctx, `select status, count(*) as total from public.device_profile_migration_items where device_profile_migration_id = ? group by status`, run)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{"pending": 0, "requested": 0, "applied": 0, "failed": 0, "skipped": 0}
	for _, row := range rows {
		counts[row.Status] = row.Total
	}

	return counts, nil
}

// migrationItems is a page of a run's items by id, and the next page's cursor.
func migrationItems(ctx context.Context, run int64, only string, cursor *api.Cursor) ([]migrationItemShown, *string, error) {
	where, order := `item.device_profile_migration_id = ?`, "item.id"
	args := []any{run}
	if only != "" {
		where += ` and item.status = ?`
		args = append(args, only)
	}
	if cursor != nil {
		if cursor.Next {
			where += ` and item.id > ?`
		} else {
			where += ` and item.id < ?`
			order = "item.id desc"
		}
		args = append(args, cursor.ID)
	}
	rows, err := db.Select[struct {
		ID           int64
		DeviceUUID   string
		DeviceName   string
		FromRevision *int64
		Status       string
		Reason       *string
		Attempts     int
	}](ctx, `select item.id, device.uuid::text as device_uuid, device.name as device_name, artifact.revision as from_revision,
			item.status, item.reason, item.attempts
		from public.device_profile_migration_items item
		join public.devices device on device.id = item.device_id
		left join public.device_configurations configuration on configuration.uuid = item.from_configuration_uuid
		left join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
		where `+where+` order by `+order+` limit ?`, append(args, migrationItemsPage+1)...)
	if err != nil {
		return nil, nil, err
	}
	more := len(rows) > migrationItemsPage
	if more {
		rows = rows[:migrationItemsPage]
	}
	if cursor != nil && !cursor.Next {
		slices.Reverse(rows)
	}
	items := make([]migrationItemShown, 0, len(rows))
	for _, row := range rows {
		items = append(items, migrationItemShown{DeviceUUID: row.DeviceUUID, DeviceName: row.DeviceName, FromRevision: row.FromRevision,
			Status: row.Status, Reason: row.Reason, Attempts: row.Attempts})
	}
	if len(rows) == 0 || ((cursor == nil || cursor.Next) && !more) {
		return items, nil, nil
	}
	next := api.Cursor{ID: rows[len(rows)-1].ID, Next: true}.Encode()

	return items, &next, nil
}

// MigrateProfileDevices moves a run's pending devices, keeping at most
// migrationInFlight activations waiting on the runtime, and comes back every few
// seconds until every device has applied, failed or been skipped.
type MigrateProfileDevices struct {
	Run          int64 `json:"runId"`
	Continuation bool  `json:"continuation"`
	// Since is when the chain's run started (Unix seconds): a continuation left from
	// before a retry finds a later start and stops.
	Since int64 `json:"since"`
}

func (MigrateProfileDevices) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 1, Timeout: 60 * time.Second}
}

func (j MigrateProfileDevices) Handle(ctx context.Context) error {
	run, err := migrationRunBy(ctx, `id = ?`, j.Run)
	if err != nil {
		return err
	}
	// A run starts once: a duplicate dispatch finds it already running and stops here.
	from := "queued"
	if j.Continuation {
		from = "running"
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	started := run.StartedAt
	if started == nil {
		started = &now
	}
	if j.Continuation && (run.StartedAt == nil || run.StartedAt.Unix() != j.Since) {
		return nil
	}
	result, err := db.Exec(ctx, `update public.device_profile_migrations set status = 'running', started_at = ?, updated_at = ? where id = ? and status = ?`,
		*started, now, run.ID, from)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	j.Since = started.Unix()
	if failure := j.pass(ctx, run); failure != nil {
		return j.Failed(ctx, failure)
	}

	return nil
}

// pass settles what the runtime answered, gives up on devices that never answered,
// asks for more activations while there is room, then finishes or comes back later.
func (j MigrateProfileDevices) pass(ctx context.Context, run *migrationRun) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if err := settleMigrationItems(ctx, run.ID, now); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.device_profile_migration_items set status = 'failed',
		reason = 'The device did not answer in time. It stays on its version until it applies; retry later.', updated_at = ?
		where device_profile_migration_id = ? and status = 'requested' and updated_at < ?`, now, run.ID, now.Add(-migrationPatience)); err != nil {
		return err
	}
	waiting, err := db.SelectOne[int64](ctx, `select count(*) from public.device_profile_migration_items where device_profile_migration_id = ? and status = 'requested'`, run.ID)
	if err != nil {
		return err
	}
	if room := migrationInFlight - int(waiting); room > 0 {
		items, err := db.Select[int64](ctx, `select id from public.device_profile_migration_items where device_profile_migration_id = ? and status = 'pending'
			order by id limit ?`, run.ID, room)
		if err != nil {
			return err
		}
		artifact, err := db.SelectOne[string](ctx, `select uuid::text from public.device_profile_artifacts where id = ?`, run.ArtifactID)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := migrateItem(ctx, run, artifact, item); err != nil {
				return err
			}
		}
	}
	open, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profile_migration_items
		where device_profile_migration_id = ? and status in ('pending', 'requested'))`, run.ID)
	if err != nil {
		return err
	}
	if open {
		_, err := queue.OnConnection(settings.From(ctx).DeviceQueueConnection).Delay(migrationPause).Dispatch(ctx, MigrateProfileDevices{Run: run.ID, Continuation: true, Since: j.Since})

		return err
	}

	return finishMigration(ctx, run.ID)
}

// Failed marks the devices no pass reached failed, then rolls the run up.
func (j MigrateProfileDevices) Failed(ctx context.Context, _ error) error {
	run, err := migrationRunBy(ctx, `id = ?`, j.Run)
	if err != nil || bulkFinished(run.Status) {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.device_profile_migration_items set status = 'failed',
		reason = 'The move stopped before this device. Retry the failed devices.', updated_at = ?
		where device_profile_migration_id = ? and status = 'pending'`, now, run.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.device_profile_migrations set status = 'running', updated_at = ? where id = ? and status <> 'running'`, now, run.ID); err != nil {
		return err
	}

	return finishMigration(ctx, run.ID)
}

// settleMigrationItems settles requested devices whose activation the runtime has
// answered, in case the answer's hook was missed.
func settleMigrationItems(ctx context.Context, run int64, now time.Time) error {
	_, err := db.Exec(ctx, `update public.device_profile_migration_items item
		set status = case when operation.status = 'succeeded' then 'applied' else 'failed' end,
		    reason = case when operation.status = 'succeeded' then null
		                  else coalesce(nullif(operation.diagnostic, ''), 'The runtime refused the configuration.') end,
		    updated_at = ?
		from public.device_operations operation
		where item.device_profile_migration_id = ? and item.status = 'requested' and operation.uuid = item.operation_uuid
		  and operation.status in ('succeeded', 'failed')`, now, run)

	return err
}

// finishMigration rolls a run up once no device is pending or waiting on the runtime.
func finishMigration(ctx context.Context, id int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := migrationRunBy(ctx, `id = ? for update`, id)
		if err != nil {
			return err
		}
		counts, err := migrationCounts(ctx, locked.ID)
		if err != nil {
			return err
		}
		if locked.Status != "running" || counts["pending"]+counts["requested"] > 0 {
			return nil
		}
		// Devices skipped for a reason the preview showed are reported, not failures.
		status := "succeeded"
		if counts["failed"] > 0 {
			status = "failed"
			if counts["applied"] > 0 {
				status = "partial_failure"
			}
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.device_profile_migrations set status = ?, finished_at = ?, updated_at = ? where id = ?`, status, now, now, locked.ID); err != nil {
			return err
		}
		profile, err := migrationProfileOf(ctx, locked.ProfileID)
		if err != nil {
			return err
		}
		organization := locked.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device_profile.migration.finished", Organization: &organization, Subject: profile.subject(),
			Details: map[string]any{"run_uuid": locked.UUID, "status": status, "counts": counts}})
	})
}

// migrateItem moves one device under a row lock on its item. A refusal skips the item
// with the reason; the activation and the item's update commit together.
func migrateItem(ctx context.Context, run *migrationRun, artifact string, itemID int64) error {
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		items, err := db.Select[struct {
			Status   string
			DeviceID int64
		}](ctx, `select status, device_id from public.device_profile_migration_items where id = ? for update`, itemID)
		if err != nil {
			return err
		}
		if len(items) == 0 || items[0].Status != "pending" {
			return nil
		}
		var operation, configuration string
		var skip string
		attempt := db.Transaction(ctx, func(ctx context.Context) error {
			var err error
			warned, operation, configuration, skip, err = retargetAndActivate(ctx, run, artifact, items[0].DeviceID)

			return err
		})
		now := date.Now(ctx).UTC().Truncate(time.Second)
		switch {
		case attempt == nil && skip == "":
			_, err = db.Exec(ctx, `update public.device_profile_migration_items set status = 'requested', reason = null, operation_uuid = ?::uuid,
				to_configuration_uuid = ?::uuid, updated_at = ? where id = ?`, operation, configuration, now, itemID)
		case attempt == nil:
			_, err = db.Exec(ctx, `update public.device_profile_migration_items set status = 'skipped', reason = ?, updated_at = ? where id = ?`, skip, now, itemID)
		case answerOf(attempt) != nil:
			warned = nil
			reason := php.Limit(messageOf(answerOf(attempt), "The device could not move."), 500)
			_, err = db.Exec(ctx, `update public.device_profile_migration_items set status = 'skipped', reason = ?, updated_at = ? where id = ?`, reason, now, itemID)
		default:
			return attempt
		}

		return err
	})
	if err == nil {
		err = owed(ctx, warned)
	}

	return err
}

// retargetAndActivate points a device's draft at the target revision, keeping its
// source, birth and mappings as applied, and activates it. A device that can no longer
// move comes back with the reason; a refused activation is an error answerOf reads.
func retargetAndActivate(ctx context.Context, run *migrationRun, artifact string, deviceID int64) (*deviceLimitCheck, string, string, string, error) {
	found, err := db.Select[migratingDevice](ctx, `select `+migratingColumns+` where device.id = ? and device.lifecycle = 'active'
		and artifact.device_profile_id = ?`, deviceID, run.ProfileID)
	if err != nil {
		return nil, "", "", "", err
	}
	if len(found) == 0 {
		return nil, "", "", "The device is no longer active on this profile.", nil
	}
	device := found[0]
	if device.Revision >= run.TargetRevision {
		return nil, "", "", "The device is already on version " + strconv.FormatInt(device.Revision, 10) + ".", nil
	}
	reason, err := device.migrationSkipOf(ctx, artifact)
	if err != nil || reason != "" {
		return nil, "", "", migrationSkips[reason], err
	}
	draft := device.migrationDraft(artifact)
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.devices set draft = ?::jsonb, draft_revision = draft_revision + 1, updated_by = ?, updated_at = ? where id = ?`,
		php.EncodeStored(draft, false), run.CreatedBy, now, device.ID); err != nil {
		return nil, "", "", "", err
	}
	warned, err := activate(ctx, device.ID, device.DraftRevision+1, run.CreatedBy, "")
	if err != nil {
		return nil, "", "", "", err
	}
	state, err := db.Select[struct {
		Operation     string
		Configuration string
	}](ctx, `select operation.uuid::text as operation, device.desired_configuration_uuid::text as configuration
		from public.devices device join public.device_operations operation on operation.device_id = device.id and operation.generation = device.deployment_generation
		where device.id = ?`, device.ID)
	if err != nil || len(state) == 0 {
		return nil, "", "", "", errors.Join(err, errors.New("the activation left no operation"))
	}

	return warned, state[0].Operation, state[0].Configuration, "", nil
}

// profileMigrationAnswered is RuntimeController's hook for profile migrations: the
// runtime's answer to a device's activation settles the run's item at once, and a run
// waiting on nothing else is rolled up.
func profileMigrationAnswered(ctx context.Context, kind, operation string, device int64, now time.Time) error {
	status, reason := "applied", (*string)(nil)
	switch kind {
	case "device.applied.v1":
	case "device.failed.v1":
		status = "failed"
		diagnostic, err := db.SelectOne[*string](ctx, `select diagnostic from public.devices where id = ?`, device)
		if err != nil {
			return err
		}
		text := "The runtime refused the configuration."
		if diagnostic != nil && strings.TrimSpace(*diagnostic) != "" {
			text = php.Limit(*diagnostic, 500)
		}
		reason = &text
	default:
		return nil
	}
	runs, err := db.Select[int64](ctx, `update public.device_profile_migration_items set status = ?, reason = ?, updated_at = ?
		where operation_uuid = ?::uuid and status = 'requested' returning device_profile_migration_id`, status, reason, now, operation)
	if err != nil || len(runs) == 0 {
		return err
	}

	return finishMigration(ctx, runs[0])
}
