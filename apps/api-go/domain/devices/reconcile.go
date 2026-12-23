package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// ReconcileCommand answers POST /v1/organizations/{organization}/workflows/dag/commands/{command}/reconcile
// (DagController::reconcile): a person who may activate automations and command the
// device marks an uncertain or timed-out command as done, once the runtime reports the
// device already at its target. The automation's hold on that target is released and
// the note kept.
func ReconcileCommand(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowActivate)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"note", "required|string|min:10|max:2000"}, {"confirmed", "required|accepted"}}); invalid.Any() {
		return invalid.Response()
	}
	noteValue, _ := fields.Get("note")
	note := rules.String(noteValue)
	key := r.PathValue("command")

	var reconciled string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		found, err := commandsWhere(ctx, `c.uuid = ?::uuid limit 1`, key)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.DeviceCommand+"]."))
		}
		command := found[0]
		owned, err := db.Select[int64](ctx, `select id from public.devices where organization_id = ? and id = ? for update`, in.OrganizationID, command.DeviceID)
		if err != nil {
			return err
		}
		if len(owned) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"]."))
		}
		if refused := access.Authorize(ctx, authorization.DeviceCommand); refused != nil {
			return refuse(refused)
		}
		if command.Status != "uncertain" && command.Status != "timed_out" {
			return refuse(api.Message(http.StatusConflict, "This command does not require reconciliation."))
		}
		device, err := lockDevice(ctx, command.DeviceID)
		if err != nil {
			return err
		}
		answer, refused, err := runtime.Post(ctx, "/internal/command-check", phpArray("organization_uuid", in.OrganizationUUID, "device_uuid", device.UUID,
			"configuration_uuid", command.ConfigurationUUID, "parameter_uuid", command.ParameterUUID, "value", stored(&command.Value)))
		if err != nil {
			return err
		}
		if refused != nil {
			return refuse(refused)
		}
		check, _ := php.ObjectOf(answer)
		var already php.Value
		if check != nil {
			already, _ = check.Get("already_at_target")
		}
		if !rules.Truthy(already) {
			return refuse(api.Message(http.StatusConflict, "A fresh reported target state is required to reconcile this command."))
		}
		actor := in.User.ID
		if _, err := db.Exec(ctx, `insert into public.automation_command_reconciliations (command_uuid, user_id, note, created_at)
			values (?::uuid, ?, ?, ?) on conflict do nothing`, command.UUID, actor, note, date.Now(ctx).Truncate(time.Second)); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.automation_command_targets set uncertain_command_uuid = null
			where device_id = ? and parameter_uuid = ?::uuid and uncertain_command_uuid = ?::uuid`, device.ID, command.ParameterUUID, command.UUID); err != nil {
			return err
		}
		reconciled = command.UUID

		return audit.Record(ctx, audit.Entry{Action: "automation.command_reconciled", Organization: &in.OrganizationID, Actor: &actor,
			SubjectUUID: command.UUID, Details: map[string]any{"note": note}})
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(pairs("command_uuid", reconciled, "reconciled", true)))
}
