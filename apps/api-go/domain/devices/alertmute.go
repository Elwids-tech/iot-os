package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Muting an automation's alert (spec 047). An automation has at most one alert node, so
// the mute is the automation's, kept beside its notification settings and outside its
// definition: it takes effect without a deployment, and the runtime knows nothing of it.
// What it stops is telling people; the alert is still recorded, and the automation's
// other actions go on.

// MuteWorkflowAlert answers PUT /v1/organizations/{organization}/workflows/{workflow}/alert-mute.
// It needs what archiving needs, as both change what a running automation does.
func MuteWorkflowAlert(r *web.Request) *web.Response {
	ctx := r.Context()
	in, refused := workflowAllowed(r, authorization.WorkflowManage)
	if refused != nil {
		return refused
	}
	if _, refused := workflowAllowed(r, authorization.WorkflowActivate); refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"muted", "required|boolean"},
		{"minutes", "sometimes|nullable|integer|min:1|max:43200"},
	}); invalid.Any() {
		return invalid.Response()
	}
	asked, _ := fields.Get("muted")
	minutes, _ := fields.Get("minutes")
	mute := boolOf(asked)
	if !mute && minutes != nil {
		return api.Message(http.StatusUnprocessableEntity, "Only a mute lasts a number of minutes.")
	}
	var after workflowRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.SelectOne[int64](ctx, `select id from public.automation_workflows where id = ? for update`, in.Workflow.ID); err != nil {
			return err
		}
		before, err := loadWorkflow(ctx, in.Workflow.ID)
		if err != nil {
			return err
		}
		if !before.automation() {
			return refuse(api.Message(http.StatusUnprocessableEntity, "Only an automation's alert can be muted."))
		}
		if before.ArchivedAt != nil {
			return refuse(api.Message(http.StatusConflict, workflowArchived))
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		muted := alertsMuted(before.AlertsMutedAt, before.AlertsMutedUntil, now)
		after = before
		var until, by any
		var since any
		action, details := "workflow.alerts_unmuted", map[string]any{}
		if mute {
			since, by, action = now, in.User.ID, "workflow.alerts_muted"
			details["until"] = nil
			if minutes != nil {
				ends := now.Add(time.Duration(rules.Whole(minutes)) * time.Minute)
				until, details["until"] = ends, api.Stamp(ends)
			}
		}
		// Nothing to change: not muted, or already muted until somebody unmutes.
		if !mute && !muted || mute && muted && until == nil && before.AlertsMutedUntil == nil {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.automation_workflows set alerts_muted_at = ?, alerts_muted_until = ?, alerts_muted_by = ? where id = ?`,
			since, until, by, before.ID); err != nil {
			return err
		}
		if after, err = loadWorkflow(ctx, before.ID); err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &in.User.ID, Details: details,
			Subject: &audit.Subject{Type: php.Workflow, ID: after.ID, UUID: after.UUID, Name: after.Name}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(alertMute(ctx, after)))
}

// alertsMuted is whether a mute is in effect: one that has ended counts as none, so
// nothing has to run when it ends.
func alertsMuted(at, until *time.Time, now time.Time) bool {
	return at != nil && (until == nil || until.After(now))
}

// mutedNow is alertsMuted of the automation a report or a delivery names.
func (w automationWorkflow) mutedNow(ctx context.Context) bool {
	return alertsMuted(w.AlertsMutedAt, w.AlertsMutedUntil, date.Now(ctx))
}

// alertMute is the mute in effect as the automation's views show it, or null.
func alertMute(ctx context.Context, w workflowRow) php.Value {
	if !alertsMuted(w.AlertsMutedAt, w.AlertsMutedUntil, date.Now(ctx)) {
		return nil
	}
	var until, by php.Value
	if w.AlertsMutedUntil != nil {
		until = api.Stamp(*w.AlertsMutedUntil)
	}
	if w.AlertsMutedBy != nil {
		by = pairs("user_id", php.Int(*w.AlertsMutedBy), "name", textOrNull(w.MuterName))
	}

	return pairs("muted_at", api.Stamp(*w.AlertsMutedAt), "muted_until", until, "muted_by", by)
}
