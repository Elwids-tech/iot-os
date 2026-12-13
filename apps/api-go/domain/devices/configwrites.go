package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/billing"
	"app/support/api"
	"app/support/conformance"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	pendingDeploymentMessage = "Wait for the pending deployment to finish."
	discoveryCandidateStatus = "rejected"
)

// configurationAnswer is what a configuration request answers when it went through:
// the device as its page shows it, or the refusal or failure it met.
func configurationAnswer(r *web.Request, operation string, in *access.Context, err error, status int) *web.Response {
	var later *laterPart
	switch {
	case errors.As(err, &later):
		return conformance.Refuse(operation, conformance.NotPorted)
	case answerOf(err) != nil:
		return answerOf(err)
	case err != nil:
		r.Report(err)

		return api.ServerError()
	}

	return deviceDetailAnswer(r, in, in.Device.ID, status, nil)
}

// SaveDeviceConfiguration answers PUT /v1/organizations/{organization}/devices/{device}/configuration.
func SaveDeviceConfiguration(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"draft_revision", "required|integer|min:1"}, {"artifact_uuid", "required|uuid"}, {"candidate_uuid", "nullable|uuid"},
		{"birth_revision", "nullable|integer|min:0"}, {"mappings", "present|array|max:2000"},
		{"mappings.*.parameter_uuid", "required|uuid"}, {"mappings.*.metric", "required|string|max:255"},
		{"mappings.*.conversion_mode", "sometimes|in:profile,custom,none"},
		{"mappings.*.ingress_conversion", "nullable|array:source_unit,multiplier,offset"},
		{"mappings.*.command_metric", "nullable|string|max:255"},
	}); invalid.Any() {
		return invalid.Response()
	}
	revisionValue, _ := fields.Get("draft_revision")
	revision := rules.Whole(revisionValue)
	draft := validatedDraft(fields)

	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		return saveDraft(ctx, in.Device.ID, revision, in.User.ID, draft)
	})

	return configurationAnswer(r, "device.saveConfiguration", in, err, http.StatusOK)
}

// saveDraft is DeviceConfigurationService::saveDraft: the device's draft replaced at the
// revision the person saw, its source reserved when the draft names one. Call it inside
// a transaction.
func saveDraft(ctx context.Context, device, revision, actor int64, draft *php.Object) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	locked, err := lockConfiguredDevice(ctx, device, revision)
	if err != nil {
		return err
	}
	artifact, err := deviceArtifact(ctx, locked.OrganizationID, phpStringOf(at(draft, "artifact_uuid")))
	if err != nil {
		return err
	}
	if artifact.ProfileStatus == "archived" {
		return refuse(api.Message(http.StatusUnprocessableEntity, "This profile is archived. Restore it before using it."))
	}
	previous, err := db.Select[int64](ctx, `select a.device_profile_id from public.device_configurations c
		join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id where c.device_id = ? order by c.id limit 1`, locked.ID)
	if err != nil {
		return err
	}
	if len(previous) > 0 && previous[0] != artifact.ProfileID {
		return refuse(api.Message(http.StatusUnprocessableEntity, "Choose a revision of the device’s existing profile."))
	}
	candidateID, reserved := locked.CandidateID, locked.ReservedSourceUUID
	if chosen := at(draft, "candidate_uuid"); truthy(chosen) {
		candidate, err := allowedSource(ctx, locked, phpStringOf(chosen))
		if err != nil {
			return err
		}
		if candidate.Status == discoveryCandidateStatus {
			return refuse(api.Message(http.StatusUnprocessableEntity, "Restore this discovery candidate before using it."))
		}
		if err := ensureNotAdapterSource(ctx, locked, candidate); err != nil {
			return err
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.devices where reserved_source_uuid = ?::uuid and id <> ?)`, candidate.UUID, locked.ID)
		if err != nil {
			return err
		}
		if taken {
			return refuse(api.Message(http.StatusConflict, "This source is already assigned to another device."))
		}
		claimant, err := db.Select[int64](ctx, `select o.device_id from public.device_onboardings o
			where o.sparkplug_gateway_id = ? and o.source_device_id = ?
			  and exists (select 1 from public.devices d where d.id = o.device_id and d.lifecycle <> 'archived') order by o.id limit 1`,
			candidate.GatewayID, candidate.SourceDeviceID)
		if err != nil {
			return err
		}
		if len(claimant) > 0 && claimant[0] != locked.ID {
			return refuse(api.Message(http.StatusConflict, "This source is being set up as another device."))
		}
		if locked.AppliedConfigurationUUID != nil && (locked.ReservedSourceUUID == nil || *locked.ReservedSourceUUID != candidate.UUID) {
			return refuse(api.Message(http.StatusUnprocessableEntity, "Deactivate before selecting a different source."))
		}
		candidateID, reserved = &candidate.ID, &candidate.UUID
	}
	if _, err := db.Exec(ctx, `update public.devices set draft = ?::jsonb, draft_revision = draft_revision + 1, updated_by = ?,
		device_discovery_candidate_id = ?, reserved_source_uuid = ?::uuid, updated_at = ? where id = ?`,
		php.EncodeStored(draft, false), actor, candidateID, reserved, now, locked.ID); err != nil {
		return err
	}
	organization := locked.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "device.configuration.saved", Organization: &organization, Actor: &actor,
		SubjectUUID: locked.UUID, Details: map[string]any{"draft_revision": locked.DraftRevision + 1}})
}

// validatedDraft is what `$request->validate(...)` keeps of a configuration draft
// without its revision: the fields with rules that were sent, a mapping with only its
// ruled keys, in the order the rules name them.
func validatedDraft(fields *php.Object) *php.Object {
	draft := php.NewObject()
	for _, key := range []string{"artifact_uuid", "candidate_uuid", "birth_revision"} {
		if value, sent := fields.Get(key); sent {
			draft.Set(key, value)
		}
	}
	sent, _ := fields.Get("mappings")
	keys, list := keysOf(sent)
	if len(list) == 0 {
		draft.Set("mappings", php.List{})

		return draft
	}
	kept := php.NewObject()
	for _, field := range []string{"parameter_uuid", "metric", "conversion_mode", "ingress_conversion", "command_metric"} {
		for i, mapping := range list {
			object, isObject := mapping.(*php.Object)
			if !isObject {
				continue
			}
			value, present := object.Get(field)
			if !present {
				continue
			}
			row, _ := kept.Get(keys[i])
			if row == nil {
				row = php.NewObject()
				kept.Set(keys[i], row)
			}
			row.(*php.Object).Set(field, value)
		}
	}
	draft.Set("mappings", php.Array(kept))

	return draft
}

// allowedSource is Pipes::allowsSource: the organization's own discovered source, or
// the hosted one the device already holds within its billing account; else 404.
func allowedSource(ctx context.Context, device configuredDevice, candidateUUID string) (*discoveredSource, error) {
	var found []discoveredSource
	if api.IsUUID(candidateUUID) {
		var err error
		found, err = db.Select[discoveredSource](ctx, `select `+discoveredSourceColumns+`
			from public.device_discovery_candidates c join public.sparkplug_gateways g on g.id = c.sparkplug_gateway_id
			join public.sparkplug_connections n on n.id = g.sparkplug_connection_id where c.uuid = ?::uuid for update of c`, candidateUUID)
		if err != nil {
			return nil, err
		}
	}
	if len(found) == 0 {
		return nil, refuse(api.Message(http.StatusNotFound, "No query results for model ["+discoveryCandidateClass+"]."))
	}
	candidate := found[0]
	if candidate.OrganizationID == device.OrganizationID {
		return &candidate, nil
	}
	same, err := sameBillingAccount(ctx, candidate.OrganizationID, device.OrganizationID)
	if err != nil {
		return nil, err
	}
	if device.CandidateID == nil || *device.CandidateID != candidate.ID || !same {
		return nil, refuse(api.Message(http.StatusNotFound, ""))
	}

	return &candidate, nil
}

// sameBillingAccount is Pipes::sameAccount.
func sameBillingAccount(ctx context.Context, first, second int64) (bool, error) {
	accounts, err := db.Select[*int64](ctx, `select billing_account_id from public.organizations where id in (?, ?) and deleted_at is null`, first, second)
	if err != nil || len(accounts) != 2 {
		return false, err
	}

	return accounts[0] != nil && accounts[1] != nil && *accounts[0] == *accounts[1], nil
}

// ensureNotAdapterSource is DeviceConfigurationService::ensureNotAdapterSource: a source
// an adapter's gateway reported is set up from the adapter, unless the device already
// holds it or is installed on it.
func ensureNotAdapterSource(ctx context.Context, device configuredDevice, candidate *discoveredSource) error {
	adapters, err := db.Select[struct {
		ID   int64
		Name string
	}](ctx, `select id, name from public.device_adapters where sparkplug_gateway_id = ? order by id limit 1`, candidate.GatewayID)
	if err != nil {
		return err
	}
	if len(adapters) == 0 || (device.ReservedSourceUUID != nil && *device.ReservedSourceUUID == candidate.UUID) {
		return nil
	}
	installed, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_installations
		where device_id = ? and ended_at is null and device_adapter_candidate_id in (
			select id from public.device_adapter_candidates where device_adapter_id = ? and sparkplug_device_id = ?))`,
		device.ID, adapters[0].ID, candidate.SourceDeviceID)
	if err != nil {
		return err
	}
	if !installed {
		return refuse(api.Message(http.StatusUnprocessableEntity, `This source comes through the adapter "`+adapters[0].Name+`". Activate it from the adapter, which sets the device up in one step.`))
	}

	return nil
}

// ValidateDeviceConfiguration answers POST /v1/organizations/{organization}/devices/{device}/validate.
func ValidateDeviceConfiguration(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	revision, refused := deviceDraftRevision(r)
	if refused != nil {
		return refused
	}
	var answer *php.Object
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		locked, err := lockConfiguredDevice(ctx, in.Device.ID, revision)
		if err != nil {
			return err
		}
		definition, err := compileConfiguration(ctx, locked)
		if err != nil {
			return err
		}
		candidate, err := sourceByID(ctx, *locked.CandidateID)
		if err != nil {
			return err
		}
		preview, err := askRuntimeToValidate(ctx, definition, candidate.metricsOf())
		if err != nil {
			return err
		}
		answer = php.NewObject()
		answer.Set("draft_revision", php.Int(locked.DraftRevision))
		answer.Set("definition", definition)
		answer.Set("preview", preview)

		return nil
	})
	if answerOf(err) != nil {
		return answerOf(err)
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	return web.JSON(struct {
		Data json.RawMessage `json:"data"`
	}{php.Encode(answer)})
}

// askRuntimeToValidate is the runtime's check of a configuration against a source's
// birth metrics; its refusal is the request's.
func askRuntimeToValidate(ctx context.Context, definition, metrics php.Value) (php.Value, error) {
	body := php.NewObject()
	body.Set("definition", definition)
	body.Set("metrics", metrics)
	preview, refused, err := runtime.Post(ctx, "/internal/validate", body)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refuse(refused)
	}

	return preview, nil
}

// ActivateDevice answers POST /v1/organizations/{organization}/devices/{device}/activate.
func ActivateDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceActivate); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"rollback_configuration_uuid", "nullable|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	rollbackValue, _ := fields.Get("rollback_configuration_uuid")
	rollback, _ := rollbackValue.(string)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	revisionValue, _ := fields.Get("draft_revision")
	revision := rules.Whole(revisionValue)

	var warned *deviceLimitCheck
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		var err error
		warned, err = activate(ctx, in.Device.ID, revision, in.User.ID, rollback)

		return err
	})
	if err == nil {
		err = warned.afterCommit(r.Context())
	}

	return configurationAnswer(r, "device.activate", in, err, http.StatusAccepted)
}

// activate is DeviceConfigurationService::activate: the draft compiled (or an earlier
// configuration again, for a rollback) and sent to the runtime. The device limit's
// warnings are owed after the transaction commits. Call it inside a transaction.
func activate(ctx context.Context, device, revision, actor int64, rollback string) (*deviceLimitCheck, error) {
	now := date.Now(ctx).UTC()
	locked, err := lockConfiguredDevice(ctx, device, revision)
	if err != nil {
		return nil, err
	}
	if locked.DeploymentStatus == "pending" {
		return nil, refuse(api.Message(http.StatusConflict, pendingDeploymentMessage))
	}
	outstanding, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_commands where device_id = ? and outstanding_key is not null)`, locked.ID)
	if err != nil {
		return nil, err
	}
	if outstanding {
		return nil, refuse(api.Message(http.StatusConflict, "Finish outstanding commands before changing configuration."))
	}
	// A first activation or a reactivation needs a place in the billing account's
	// device limit; an active device keeps its own (spec 029 US2).
	warned, err := takeDevicePlace(ctx, locked, locked.Lifecycle != "active", now)
	if err != nil {
		return nil, err
	}
	var candidate *discoveredSource
	if locked.CandidateID != nil {
		if candidate, err = sourceByID(ctx, *locked.CandidateID); err != nil {
			return nil, err
		}
	}
	var definition *php.Object
	if rollback != "" {
		old, err := db.Select[string](ctx, `select definition::text from public.device_configurations where device_id = ? and uuid = ?::uuid`, locked.ID, rollback)
		if err != nil {
			return nil, err
		}
		if len(old) == 0 {
			return nil, refuse(api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Devices\\Models\\DeviceConfiguration]."))
		}
		decoded, _ := php.Decode([]byte(old[0]))
		definition, _ = decoded.(*php.Object)
		if definition == nil {
			definition = php.NewObject()
		}
		if candidate == nil || at(at(definition, "source"), "candidate_uuid") != php.Value(candidate.UUID) {
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, "The rollback uses a different source."))
		}
		definition.Set("birth_revision", intOrNull(candidate.BirthRevision))
	} else if definition, err = compileConfiguration(ctx, locked); err != nil {
		return nil, err
	}
	if _, err := askRuntimeToValidate(ctx, definition, candidate.metricsOf()); err != nil {
		return nil, err
	}
	artifact, err := deviceArtifact(ctx, locked.OrganizationID, phpStringOf(at(definition, "profile_artifact_uuid")))
	if err != nil {
		return nil, err
	}
	configuration := uuid.NewString()
	definition.Set("configuration_uuid", configuration)
	sum := sha256.Sum256([]byte(php.EncodeCanonical(definition)))
	if _, err := db.Exec(ctx, `insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_by, created_at)
		values (?::uuid, ?, ?, (select coalesce(max(revision), 0) + 1 from public.device_configurations where device_id = ?), ?, ?::jsonb, ?, ?)`,
		configuration, locked.ID, artifact.ID, locked.ID, hex.EncodeToString(sum[:]), php.EncodeStored(definition, false), actor, now.Truncate(time.Second)); err != nil {
		return nil, err
	}
	kind := "configure"
	if rollback != "" {
		kind = "rollback"
	}
	generation, operation, err := deploymentRequested(ctx, locked, &configuration, kind, &actor, "", now,
		`draft_revision = draft_revision + 1, diagnostic = null, updated_by = ?`, actor)
	if err != nil {
		return nil, err
	}
	// Eloquent's update saves nothing, and leaves updated_at, when the source is approved already.
	if _, err := db.Exec(ctx, `update public.device_discovery_candidates set status = 'approved', updated_at = ? where id = ? and status is distinct from 'approved'`, now.Truncate(time.Second), candidate.ID); err != nil {
		return nil, err
	}
	payload := php.NewObject()
	payload.Set("organization_uuid", locked.OrganizationUUID)
	payload.Set("device_uuid", locked.UUID)
	payload.Set("generation", php.Int(generation))
	payload.Set("operation_uuid", operation)
	payload.Set("definition", definition)
	if err := addStoredBirth(ctx, payload, definition, candidate, now); err != nil {
		return nil, err
	}
	if err := enqueueDeviceMessage(ctx, "device.activate.v1", payload, now); err != nil {
		return nil, err
	}
	action := "device.activation.requested"
	if rollback != "" {
		action = "device.rollback.requested"
	}
	organization := locked.OrganizationID
	return warned, audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &actor, SubjectUUID: locked.UUID,
		Details: map[string]any{"configuration_uuid": configuration}})
}

// DeactivateDevice answers POST /v1/organizations/{organization}/devices/{device}/deactivate.
func DeactivateDevice(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceActivate); refused != nil {
		return refused
	}
	revision, refused := deviceDraftRevision(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		_, err := deactivate(ctx, in.Device.ID, revision, in.User.ID, false)

		return err
	})

	return configurationAnswer(r, "device.deactivate", in, err, http.StatusAccepted)
}

// deactivate is DeviceConfigurationService::deactivate inside the caller's transaction:
// the device asked to stop under its next generation. A move keeps its device-limit
// place, which the cutover hands to the successor (spec 031, research R4). It answers
// the stop's operation UUID.
func deactivate(ctx context.Context, device, revision, actor int64, keepPlace bool) (string, error) {
	now := date.Now(ctx).UTC()
	locked, err := lockConfiguredDevice(ctx, device, revision)
	if err != nil {
		return "", err
	}
	if locked.DeploymentStatus == "pending" {
		return "", refuse(api.Message(http.StatusConflict, pendingDeploymentMessage))
	}
	generation, operation, err := deploymentRequested(ctx, locked, nil, "deactivate", &actor, "", now, `draft_revision = draft_revision + 1`)
	if err != nil {
		return "", err
	}
	if !keepPlace {
		if err := releaseDevicePlace(ctx, locked.ID, locked.OrganizationID, now.Truncate(time.Second)); err != nil {
			return "", err
		}
	}
	payload := php.NewObject()
	payload.Set("organization_uuid", locked.OrganizationUUID)
	payload.Set("device_uuid", locked.UUID)
	payload.Set("generation", php.Int(generation))
	payload.Set("operation_uuid", operation)
	if err := enqueueDeviceMessage(ctx, "device.deactivate.v1", payload, now); err != nil {
		return "", err
	}
	organization := locked.OrganizationID

	return operation, audit.Record(ctx, audit.Entry{Action: "device.deactivation.requested", Organization: &organization, Actor: &actor, SubjectUUID: locked.UUID})
}

// deploymentRequested is Device::deploymentRequested and DeviceLifecycleService::record:
// the device asks for a configuration (nil stops it) under its next generation, with
// the other columns `also` sets, and the operation that follows it. It answers the new
// generation and the operation's UUID.
func deploymentRequested(ctx context.Context, device configuredDevice, configuration *string, kind string, actor *int64, operation string,
	now time.Time, also string, alsoArguments ...any) (int64, string, error) {
	stamp := now.Truncate(time.Second)
	arguments := append([]any{configuration}, alsoArguments...)
	arguments = append(arguments, stamp, device.ID)
	if _, err := db.Exec(ctx, `update public.devices set desired_configuration_uuid = ?::uuid, deployment_status = 'pending',
		deployment_generation = deployment_generation + 1, state_revision = state_revision + 1, `+also+`, updated_at = ? where id = ?`, arguments...); err != nil {
		return 0, "", err
	}
	generation := device.DeploymentGeneration + 1
	if operation == "" {
		operation = uuid.NewString()
	}
	target := "inactive"
	if configuration != nil {
		target = "active"
	}
	if _, err := db.Exec(ctx, `insert into public.device_operations (uuid, device_id, actor_id, target_state, kind, expected_generation, generation,
		configuration_uuid, status, outstanding_key, created_at) values (?::uuid, ?, ?, ?, ?, ?, ?, ?::uuid, 'pending', ?, ?)`,
		operation, device.ID, actor, target, kind, generation-1, generation, configuration, device.UUID, stamp); err != nil {
		return 0, "", err
	}

	return generation, operation, nil
}

// addStoredBirth adds DeviceConfigurationService::storedBirth to an outbox payload.
func addStoredBirth(ctx context.Context, payload *php.Object, definition php.Value, candidate *discoveredSource, now time.Time) error {
	birth, err := storedBirth(ctx, definition, candidate.metricsOf(), now)
	if err != nil {
		return err
	}
	if birth != nil {
		payload.Set("birth_metrics", birth)
	}

	return nil
}

// enqueueDeviceMessage is DeviceAudit::enqueue: a message for the runtime in the outbox.
func enqueueDeviceMessage(ctx context.Context, kind string, payload php.Value, now time.Time) error {
	_, err := db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at) values (gen_random_uuid(), ?, ?::jsonb, ?)`,
		kind, php.EncodeStored(payload, false), now.Truncate(time.Second))

	return err
}

// deviceLimitCheck is the 80% and 100% warnings a place taken may owe.
type deviceLimitCheck struct {
	account int64
	month   string
	count   int64
	limit   *int64
}

// afterCommit is DeviceLimit::take's DB::afterCommit: the account's owners hear when the
// device limit passes a threshold.
func (c *deviceLimitCheck) afterCommit(ctx context.Context) error {
	if c == nil {
		return nil
	}

	return billing.CheckThresholds(ctx, c.account, "devices", c.month, c.count, c.limit)
}

// takeDevicePlace is DeviceLimit::claim (checked) or ::retake: the device takes a place
// in its billing account's device limit unless it holds one, and the month's peak
// rises with it. A checked claim at the limit is refused on `device`.
func takeDevicePlace(ctx context.Context, device configuredDevice, checked bool, now time.Time) (*deviceLimitCheck, error) {
	if device.LimitPlaceAt != nil {
		return nil, nil
	}
	accounts, err := db.Select[int64](ctx, `select a.id from public.billing_accounts a
		where a.id = (select billing_account_id from public.organizations where id = ?) and a.deleted_at is null for update`, device.OrganizationID)
	if err != nil {
		return nil, err
	}
	var account int64
	var limit *int64
	var count int64
	if len(accounts) > 0 {
		account = accounts[0]
		if limit, err = billing.AllowanceOf(ctx, account, "devices"); err != nil {
			return nil, err
		}
		if count, err = db.SelectOne[int64](ctx, `select count(*) from public.devices where limit_place_at is not null
			and organization_id in (select id from public.organizations where billing_account_id = ? and deleted_at is null)`, account); err != nil {
			return nil, err
		}
	}
	if checked && limit != nil && count >= *limit {
		return nil, &limitReached{invalidValue("device", "Your billing account's device limit ("+numberFormat(*limit)+") is reached. Deactivate a device or contact the platform operator.")}
	}
	stamp := now.Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.devices set limit_place_at = ?, updated_at = ? where id = ?`, stamp, stamp, device.ID); err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, nil
	}
	month := now.Format("2006-01") + "-01"
	if _, err := db.Exec(ctx, `insert into public.billing_device_peaks (billing_account_id, month, peak) values (?, ?::date, ?)
		on conflict (billing_account_id, month) do update set peak = case when excluded.peak > billing_device_peaks.peak then excluded.peak else billing_device_peaks.peak end`,
		account, month, count+1); err != nil {
		return nil, err
	}

	return &deviceLimitCheck{account: account, month: month, count: count + 1, limit: limit}, nil
}

// limitReached is DeviceLimitReached: the validation refusal a device gets at its
// billing account's device limit, told apart so a bulk run can hold the device.
type limitReached struct{ refusal error }

func (l *limitReached) Error() string { return l.refusal.Error() }
func (l *limitReached) Unwrap() error { return l.refusal }

// numberFormat is PHP's number_format of a whole number: thousands with commas.
func numberFormat(value int64) string {
	text := strconv.FormatInt(value, 10)
	var out strings.Builder
	for i, c := range text {
		if i > 0 && c != '-' && text[i-1] != '-' && (len(text)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(c)
	}

	return out.String()
}
