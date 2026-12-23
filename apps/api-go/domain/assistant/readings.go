package assistant

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/agents"
	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The organization's switch for stored readings (ADR-068). What the assistant looks up goes
// to the AI provider, so an administrator has to turn that on first.

// readingsOn is whether the organization lets stored readings, states and alerts go to the
// AI provider now.
func readingsOn(ctx context.Context, organization int64) (bool, error) {
	return db.SelectOne[bool](ctx, `select assistant_readings_enabled from public.organizations where id = ?`, organization)
}

// readingsShown is the switch as the settings show it.
func readingsShown(ctx context.Context, in *access.Context) (*php.Object, error) {
	on, err := readingsOn(ctx, in.OrganizationID)
	if err != nil {
		return nil, err
	}
	changes, err := agents.CanManage(ctx, in.User, in.OrganizationID)

	return object("enabled", on, "may_change", changes), err
}

// UpdateReadings answers `PUT /v1/organizations/{organization}/assistant/readings`
// (`assistant.readings`): those who may update the organization turn it on or off.
func UpdateReadings(r *web.Request) *web.Response {
	user, in := authentication.Current(r), access.In(r.Context())
	manages, err := agents.CanManage(r, user, in.OrganizationID)
	if err != nil {
		return failed(r, err)
	}
	if !manages {
		return api.Message(http.StatusForbidden, "")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"enabled", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	on := rules.Truthy(fields.Values["enabled"])
	err = db.Transaction(r, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Format(time.DateTime)
		changed, err := db.Exec(ctx, `update public.organizations set assistant_readings_enabled = ?, assistant_readings_changed_at = ?, updated_at = ?
			where id = ? and assistant_readings_enabled is distinct from ?`, on, now, now, in.OrganizationID, on)
		if err != nil {
			return err
		}
		if count, err := changed.RowsAffected(); err != nil || count == 0 {
			return err
		}
		event := "assistant.readings_disabled"
		if on {
			event = "assistant.readings_enabled"
		}

		return audit.Record(ctx, audit.Entry{Action: event, Organization: &in.OrganizationID, Actor: &user.ID, SubjectUUID: in.OrganizationUUID})
	})
	if err != nil {
		return failed(r, err)
	}
	shown, err := readingsShown(r, in)
	if err != nil {
		return failed(r, err)
	}

	return respondData(shown, http.StatusOK)
}
