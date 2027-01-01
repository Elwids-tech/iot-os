package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// DeviceMappingSuggestions answers GET .../devices/{device}/mapping-suggestions.
func DeviceMappingSuggestions(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := php.NewObject()
	if chosen, sent := api.Query(r)["artifact_uuid"]; sent {
		if listed, isList := chosen.([]any); isList {
			list := php.List{}
			for _, item := range listed {
				list = append(list, item)
			}
			chosen = list
		}
		fields.Set("artifact_uuid", chosen)
	}
	if invalid := rules.Validate(fields, [][2]string{{"artifact_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	chosen, _ := fields.Get("artifact_uuid")
	artifact, err := deviceArtifact(r.Context(), in.Device.OrganizationID, phpStringOf(chosen))
	if answerOf(err) != nil {
		return answerOf(err)
	}
	var suggestions php.List
	if err == nil {
		suggestions, err = mappingSuggestions(r.Context(), artifact)
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return web.JSON(struct {
		Data json.RawMessage `json:"data"`
	}{php.Encode(suggestions)})
}

// mappingSuggestions is MappingSuggestions::bindings: the profile's direct Sparkplug
// bindings read against the artifact's pinned parameters, leaving out bindings that
// transform or decode values.
func mappingSuggestions(ctx context.Context, artifact profileArtifact) (php.List, error) {
	definition, _ := php.Decode([]byte(artifact.Definition))
	parameters := keyBy(at(definition, "parameters"), "uuid")
	bindings, err := db.Select[struct {
		ID   int64
		UUID string
		Name string
	}](ctx, `select id, uuid::text as uuid, name from public.transport_bindings where device_profile_id = ? order by id limit 100`, artifact.ProfileID)
	if err != nil || len(bindings) == 0 {
		return php.List{}, err
	}
	ids := make([]any, len(bindings))
	marks := ""
	for i, binding := range bindings {
		ids[i] = binding.ID
		if i > 0 {
			marks += ", "
		}
		marks += "?"
	}
	// The eager load: one query for every binding, in the table's own order.
	rows, err := db.Select[struct {
		BindingID     int64
		ParameterUUID string
		Direction     string
		Locator       *string
		Codec         *string
		Transform     *string
	}](ctx, `select m.transport_binding_id as binding_id, p.uuid::text as parameter_uuid, m.direction, m.transport_locator::text as locator,
		m.codec_config::text as codec, m.transform_config::text as transform
		from public.binding_parameter_mappings m join public.profile_parameters p on p.id = m.profile_parameter_id
		where m.transport_binding_id in (`+marks+`)`, ids...)
	if err != nil {
		return nil, err
	}

	suggestions := php.List{}
	for _, binding := range bindings {
		order := []string{}
		found := map[string]*php.Object{}
		for _, mapping := range rows {
			if mapping.BindingID != binding.ID {
				continue
			}
			parameter, known := parameters.get(mapping.ParameterUUID)
			locator := decodedOrNull(mapping.Locator)
			metric := at(locator, "metric_name")
			if metric == nil {
				metric = at(locator, "metric")
			}
			text, isText := metric.(string)
			if !known || !truthy(at(parameter, "reports_state")) || at(parameter, "kind") == php.Value("derived") || !isText || text == "" ||
				truthy(decodedOrNull(mapping.Transform)) || truthy(decodedOrNull(mapping.Codec)) {
				continue
			}
			row, seen := found[mapping.ParameterUUID]
			if !seen {
				row = php.NewObject()
				row.Set("parameter_uuid", mapping.ParameterUUID)
				row.Set("metric", "")
				row.Set("command_metric", nil)
				found[mapping.ParameterUUID] = row
				order = append(order, mapping.ParameterUUID)
			}
			if mapping.Direction == "ingress" || mapping.Direction == "bidirectional" {
				row.Set("metric", text)
			}
			if truthy(at(parameter, "accepts_command")) && (mapping.Direction == "egress" || mapping.Direction == "bidirectional") {
				row.Set("command_metric", text)
			}
		}
		mappings := php.List{}
		for _, uuid := range order {
			if found[uuid].Values["metric"] != php.Value("") {
				mappings = append(mappings, found[uuid])
			}
		}
		if len(mappings) > 0 {
			suggestion := php.NewObject()
			suggestion.Set("binding_uuid", binding.UUID)
			suggestion.Set("name", binding.Name)
			suggestion.Set("mappings", mappings)
			suggestions = append(suggestions, suggestion)
		}
	}

	return suggestions, nil
}

func decodedOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*text))

	return value
}

// DeviceLifecycle answers POST .../devices/{device}/lifecycle: DeviceLifecycleService::request,
// the person's resume or stop of a configured device under an operation UUID they chose.
func DeviceLifecycle(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceActivate); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"operation_uuid", "required|uuid"}, {"target_state", "required|in:active,inactive"}, {"expected_generation", "required|integer|min:0"},
	}); invalid.Any() {
		return invalid.Response()
	}
	operationValue, _ := fields.Get("operation_uuid")
	operationUUID := phpStringOf(operationValue)
	targetValue, _ := fields.Get("target_state")
	target := phpStringOf(targetValue)
	expectedValue, _ := fields.Get("expected_generation")
	expected := rules.Whole(expectedValue)

	var warned *deviceLimitCheck
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		var err error
		warned, err = requestLifecycle(ctx, in.Device.ID, &in.User.ID, operationUUID, target, expected)

		return err
	})
	if err == nil {
		err = warned.afterCommit(r.Context())
	}
	if err != nil {
		return configurationAnswer(r, in, err, http.StatusAccepted)
	}
	operation, err := deviceOperationView(r.Context(), in.Device.ID, operationUUID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if operation == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+deviceOperationClass+"].")
	}

	return deviceDetailAnswer(r, in, in.Device.ID, http.StatusAccepted, operation)
}

// requestLifecycle is DeviceLifecycleService::request inside the caller's transaction:
// a configured device resumed or stopped under the operation UUID, on behalf of actor
// (nil for the system). The device limit's warnings are owed after the commit.
func requestLifecycle(ctx context.Context, device int64, actor *int64, operationUUID, target string, expected int64) (*deviceLimitCheck, error) {
	active := target == "active"
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC()
		locked, err := readConfiguredDeviceForUpdate(ctx, device)
		if err != nil {
			return err
		}
		moving, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_move_devices where outstanding_key = ?)`, locked.ID)
		if err != nil {
			return err
		}
		if moving {
			return refuse(api.Message(http.StatusConflict, deviceMovingMessage))
		}
		existing, err := db.Select[struct {
			DeviceID           int64
			ActorID            *int64
			TargetState        string
			ExpectedGeneration int64
		}](ctx, `select device_id, actor_id, target_state, expected_generation from public.device_operations where uuid = ?::uuid limit 1`, operationUUID)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			same := existing[0]
			if same.DeviceID != locked.ID || !sameActor(same.ActorID, actor) || same.TargetState != target || same.ExpectedGeneration != expected {
				return refuse(api.Message(http.StatusConflict, "Operation UUID was already used for a different request."))
			}

			return nil
		}
		if locked.Lifecycle == "archived" {
			return refuse(api.Message(http.StatusUnprocessableEntity, "Archived devices are read-only."))
		}
		if locked.DeploymentGeneration != expected {
			return refuse(api.Message(http.StatusConflict, "The device changed. Review its current state."))
		}
		if locked.DeploymentStatus == "pending" {
			return refuse(api.Message(http.StatusConflict, "Wait for the current transition to be confirmed."))
		}
		if active && locked.Lifecycle != "deactivated" || !active && locked.AppliedConfigurationUUID == nil {
			return refuse(api.Message(http.StatusConflict, "The device is not in the expected lifecycle state."))
		}
		var configuration *string
		var definition php.Value
		var candidate *discoveredSource
		if active {
			var found []struct {
				UUID       string
				Definition string
			}
			if locked.LastAppliedConfigurationID != nil {
				if found, err = db.Select[struct {
					UUID       string
					Definition string
				}](ctx, `select uuid::text as uuid, definition::text as definition from public.device_configurations
					where device_id = ? and uuid = ?::uuid limit 1`, locked.ID, *locked.LastAppliedConfigurationID); err != nil {
					return err
				}
			}
			if len(found) == 0 {
				return refuse(api.Message(http.StatusUnprocessableEntity, "No confirmed working configuration is available. Review Configuration before activation."))
			}
			if locked.CandidateID != nil {
				if candidate, err = sourceByID(ctx, *locked.CandidateID); err != nil {
					return err
				}
			}
			definition, _ = php.Decode([]byte(found[0].Definition))
			if candidate == nil || at(at(definition, "source"), "candidate_uuid") != php.Value(candidate.UUID) {
				return refuse(api.Message(http.StatusUnprocessableEntity, "The working configuration uses a different source. Review Configuration."))
			}
			configuration = &found[0].UUID
		}
		kind := "deactivate"
		if active {
			kind = "resume"
		}
		generation, operation, err := deploymentRequested(ctx, locked, configuration, kind, actor, operationUUID, now,
			`diagnostic = null, updated_by = ?`, actor)
		if err != nil {
			return err
		}
		// The device limit counts from acceptance (spec 029 US2): reactivation needs a
		// place and is refused at the limit; deactivation gives the place back.
		if active {
			if warned, err = takeDevicePlace(ctx, locked, true, now); err != nil {
				return err
			}
		} else if err := releaseDevicePlace(ctx, locked.ID, locked.OrganizationID, now.Truncate(time.Second)); err != nil {
			return err
		}
		payload := php.NewObject()
		payload.Set("device_uuid", locked.UUID)
		payload.Set("organization_uuid", locked.OrganizationUUID)
		payload.Set("generation", php.Int(generation))
		payload.Set("operation_uuid", operation)
		message := "device.deactivate.v1"
		if active {
			message = "device.activate.v1"
			payload.Set("definition", definition)
			if err := addStoredBirth(ctx, payload, definition, candidate, now); err != nil {
				return err
			}
		}
		if err := enqueueDeviceMessage(ctx, message, payload, now); err != nil {
			return err
		}
		if active {
			if err := sendActivatedSettings(ctx, locked.ID, now); err != nil {
				return err
			}
		}
		organization := locked.OrganizationID
		details := map[string]any{"operation_uuid": operation, "configuration_uuid": nil, "generation": generation}
		if configuration != nil {
			details["configuration_uuid"] = *configuration
		}
		return audit.Record(ctx, audit.Entry{Action: "device." + kind + ".requested", Organization: &organization, Actor: actor,
			SubjectUUID: locked.UUID, Details: details})
	})

	return warned, err
}

// sameActor is PHP's `$existing->actor_id === $actor`.
func sameActor(stored, actor *int64) bool {
	if stored == nil || actor == nil {
		return stored == nil && actor == nil
	}

	return *stored == *actor
}

// readConfiguredDeviceForUpdate locks the device as DeviceLifecycleService::request does,
// without the draft revision.
func readConfiguredDeviceForUpdate(ctx context.Context, device int64) (configuredDevice, error) {
	if _, err := db.Exec(ctx, `select 1 from public.devices where id = ? for update`, device); err != nil {
		return configuredDevice{}, err
	}

	return readConfiguredDevice(ctx, device)
}
