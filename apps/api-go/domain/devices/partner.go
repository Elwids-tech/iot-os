package devices

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// What a partner application does for the person who connected it (ADR-033): send a
// command, read one, acknowledge an alert, through the services the portal uses
// (apps/api/app/Domain/Integrations/Http/PartnerController.php). The application's
// grant has been checked by the caller.

// applicationCommandRules are PartnerController::send's: the configuration and the
// idempotency key may be left out.
var applicationCommandRules = [][2]string{
	{"parameter_uuid", "required|uuid"}, {"value", "present"},
	{"idempotency_key", "sometimes|uuid"}, {"configuration_uuid", "sometimes|uuid"},
	{"override", "sometimes|array:duration,release_at|min:1"},
	{"override.duration", "sometimes|prohibits:override.release_at|in:" + strings.Join(overrideDurations, ",")},
	{"override.release_at", "sometimes|date|after:now|before:+31 days"},
}

// SendForApplication answers PartnerController::send once the device is found in the
// grant and the person may command it: validated, then prepared and confirmed at once
// as the person, through the application.
func SendForApplication(r *web.Request, in *access.Context, device int64, application int64) *web.Response {
	ctx := r.Context()
	fields := commandFields(r)
	if invalid := rules.ValidateAt(date.Now(ctx), fields, applicationCommandRules); invalid.Any() {
		return invalid.Response()
	}
	text := func(key string) string {
		value, _ := fields.Get(key)
		found, _ := value.(string)

		return found
	}
	values := commandValues{ParameterUUID: text("parameter_uuid"), IdempotencyKey: text("idempotency_key"), ConfigurationUUID: text("configuration_uuid"), Application: &application}
	values.Value, _ = fields.Get("value")
	if override, sent := fields.Get("override"); sent {
		values.Override, _ = php.ObjectOf(override)
		if values.Override == nil {
			values.Override = php.NewObject()
		}
	}
	if values.ConfigurationUUID == "" {
		applied, err := db.Select[*string](ctx, `select applied_configuration_uuid::text from public.devices where id = ?`, device)
		if err != nil {
			return web.Fail(err)
		}
		if len(applied) == 0 || applied[0] == nil {
			return api.Message(http.StatusConflict, "The device has no applied configuration to command.")
		}
		values.ConfigurationUUID = *applied[0]
	}
	if refused, err := authorizeOverrideCommand(ctx, in, device, values.ParameterUUID, values.Value); err != nil {
		return web.Fail(err)
	} else if refused != nil {
		return refused
	}
	// A retry with the same key returns the same command; without one, every call is a new command.
	if values.IdempotencyKey == "" {
		values.IdempotencyKey = str.UUID()
	}
	command, err := sendCommand(ctx, device, values, in.User.ID)
	if refused := answerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	view, err := applicationView(ctx, command)
	if err != nil {
		return web.Fail(err)
	}

	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer).WithStatus(http.StatusCreated)
}

// CommandForApplication is PartnerController::show once the command is found in the
// grant and the person may see its device: its device's commands whose time ran out
// are settled first.
func CommandForApplication(ctx context.Context, command int64) (*php.Object, error) {
	var view *php.Object
	err := db.Transaction(ctx, func(ctx context.Context) error {
		devices, err := db.Select[commandDevice](ctx, `select `+commandDeviceColumns+` from public.devices d
			where d.id = (select device_id from public.device_commands where id = ?)`, command)
		if err != nil || len(devices) == 0 {
			return err
		}
		if err := expireCommands(ctx, devices[0]); err != nil {
			return err
		}
		rows, err := commandsWhere(ctx, `c.id = ?`, command)
		if err != nil || len(rows) == 0 {
			return err
		}
		view, err = applicationView(ctx, rows[0])

		return err
	})

	return view, err
}

// AcknowledgeAs acknowledges an alert as a person, as the portal does.
func AcknowledgeAs(ctx context.Context, alert, user int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.automation_alerts where id = ? for update`, alert); err != nil {
			return err
		}

		return acknowledgeLocked(ctx, alert, user, nil)
	})
}

// applicationView is PartnerController::view: a command as an application sees it, with
// no names of people.
func applicationView(ctx context.Context, command commandRow) (*php.Object, error) {
	device, err := db.Select[string](ctx, `select uuid::text from public.devices where id = ?`, command.DeviceID)
	if err != nil {
		return nil, err
	}
	view := php.NewObject()
	view.Set("uuid", command.UUID)
	view.Set("device_uuid", device[0])
	view.Set("parameter_uuid", command.ParameterUUID)
	view.Set("value", stored(&command.Value))
	view.Set("previous_value", stored(command.PreviousValue))
	view.Set("status", command.Status)
	view.Set("diagnostic", optional(command.Diagnostic))
	view.Set("reason", optional(command.Reason))
	var override php.Value
	if (command.OverrideDuration != nil && *command.OverrideDuration != "") || command.OverrideReleaseAt != nil {
		made := php.NewObject()
		made.Set("duration", optional(command.OverrideDuration))
		made.Set("release_at", iso8601(command.OverrideReleaseAt))
		override = made
	}
	view.Set("override", override)
	view.Set("created_at", iso8601(command.CreatedAt))
	view.Set("confirmed_at", iso8601(command.ConfirmedAt))
	view.Set("sent_at", iso8601(command.SentAt))
	view.Set("completed_at", iso8601(command.CompletedAt))
	view.Set("expires_at", iso8601(&command.ExpiresAt))

	return view, nil
}

// iso8601 is Carbon's toIso8601String in the application's time zone, UTC.
func iso8601(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

func optional(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// CommandableFor is ReadController::commandable: the parameters a person could command
// on the device now, for a partner application reading it with their token (ADR-033,
// spec 040 FR-029). Nothing unless they may command devices and the device is active
// and running its configuration; then each parameter that accepts commands and reports
// state through the applied mapping and, for a device collected from a building's
// server, that the deployed point map marks a command while writing is on, with its
// limits or states.
func CommandableFor(ctx context.Context, device int64, mayCommand bool) (php.List, error) {
	commandable := php.List{}
	if !mayCommand {
		return commandable, nil
	}
	found, err := db.Select[struct {
		Lifecycle        string
		DeploymentStatus string
		Profile          *string
		Mappings         *string
	}](ctx, `select d.lifecycle, d.deployment_status, c.definition->>'profile_canonical_json' as profile, (c.definition->'mappings')::text as mappings
		from public.devices d left join public.device_configurations c on c.device_id = d.id and c.uuid = d.applied_configuration_uuid
		where d.id = ? order by c.id limit 1`, device)
	if err != nil || len(found) == 0 {
		return commandable, err
	}
	row := found[0]
	if row.Lifecycle != "active" || (row.DeploymentStatus != "applied" && row.DeploymentStatus != "failed") {
		return commandable, nil
	}

	// BuildingWrites::commandPoints: none for a device that is not collected, and every
	// point closed while writing is off.
	var points map[string]*php.Object
	adapter, err := adapterOf(ctx, device)
	if err != nil {
		return nil, err
	}
	if adapter != nil {
		points = map[string]*php.Object{}
		refusal, err := writingRefusal(ctx, adapter.ConnectionID)
		if err != nil {
			return nil, err
		}
		if refusal == nil {
			pointMap, err := appliedPointMap(ctx, adapter.AppliedRevisionUUID, false)
			if err != nil {
				return nil, err
			}
			points = mapCommands(pointMap)
		}
	}

	mappings := decodedList(row.Mappings)
	for _, value := range parametersOf(row.Profile) {
		parameter, _ := php.ObjectOf(value)
		if parameter == nil {
			continue
		}
		uuid, _ := parameter.Get("uuid")
		key, _ := parameter.Get("key")
		var metric php.Value
		if mapping := firstWhere(mappings, "parameter_uuid", rules.String(uuid)); mapping != nil {
			metric, _ = mapping.Get("command_metric")
		}
		if !truthyKey(parameter, "accepts_command") || !truthyKey(parameter, "reports_state") || !rules.Truthy(metric) {
			continue
		}
		entry := php.NewObject()
		entry.Set("uuid", uuid)
		entry.Set("key", key)
		entry.Set("limits", nil)
		entry.Set("states", nil)
		if points != nil {
			command := points[rules.String(key)]
			if command == nil {
				continue
			}
			if limits, _ := command.Get("limits"); limits != nil {
				entry.Set("limits", limits)
			}
			if states, _ := command.Get("states"); states != nil {
				entry.Set("states", states)
			}
		}
		commandable = append(commandable, entry)
	}

	return commandable, nil
}
