package administration

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// twoStepSetupRequired is RequireTwoStep::CODE: the person must set up their own second
// step first.
const twoStepSetupRequired = "two_step_setup_required"

// Security answers `GET /v1/organizations/{organization}/security`
// (`v1.organizations.security.show`): whether every member must use two-step sign-in
// (spec 034, FR-021), how many do not yet, and whether the viewer may change it.
func Security(r *web.Request) *web.Response {
	organization, user, refused := securityOf(r)
	if refused != nil {
		return refused
	}

	return securityAnswer(r, organization, user)
}

// UpdateSecurity answers `PUT /v1/organizations/{organization}/security`
// (`v1.organizations.security.update`). Only someone with their own second step set up
// may turn the requirement on or off; a change is audited.
func UpdateSecurity(r *web.Request) *web.Response {
	organization, user, refused := securityOf(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"two_step_required", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("two_step_required")
	required := rules.Truthy(given)

	satisfied, err := authentication.TwoStepSatisfied(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !satisfied {
		return web.JSON(struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{twoStepSetupRequired, "Set up two-step sign-in for your own account first."}).WithStatus(http.StatusConflict)
	}

	if organization.TwoStepRequired != required {
		err := db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set two_step_required = ?, updated_at = ? where id = ?`,
				required, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action:       "organization.two_step_required_changed",
				Organization: &organization.ID,
				Actor:        &user.ID,
				Subject:      &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
				Details:      map[string]any{"required": required},
				Changed:      map[string]any{"two_step_required": required},
				Old:          map[string]any{"two_step_required": organization.TwoStepRequired},
			})
		})
		if err != nil {
			return web.Fail(err)
		}
		organization.TwoStepRequired = required
	}

	return securityAnswer(r, organization, user)
}

// securityOf is the organization the path names and the person, when they may update
// it: someone outside the organization learns nothing about it (404), a member without
// the permission is refused (403).
func securityOf(r *web.Request) (*organizations.Organization, *authentication.User, *web.Response) {
	organization, refused := bound(r)
	if refused != nil {
		return nil, nil, refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return nil, nil, web.Fail(err)
	}
	allowed, err := allows(r, member, user.ID, organization.ID, OrganizationUpdate)
	if err != nil {
		return nil, nil, web.Fail(err)
	}
	if !allowed {
		belongs, err := belongsTo(r, user.ID, organization.ID)
		if err != nil {
			return nil, nil, web.Fail(err)
		}
		if !belongs {
			return nil, nil, api.Message(http.StatusNotFound, "")
		}

		return nil, nil, api.Message(http.StatusForbidden, "")
	}

	return organization, user, nil
}

func securityAnswer(r *web.Request, organization *organizations.Organization, user *authentication.User) *web.Response {
	without, err := db.Select[int64](r, `select count(*) from public.users u
		join public.organization_user member on member.user_id = u.id
		where member.organization_id = ? and (u.two_factor_confirmed_at is null or u.two_factor_secret is null)`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	satisfied, err := authentication.TwoStepSatisfied(r, user)
	if err != nil {
		return web.Fail(err)
	}

	type settings struct {
		TwoStepRequired       bool  `json:"two_step_required"`
		MembersWithoutTwoStep int64 `json:"members_without_two_step"`
		// CanChange: the viewer's own second step is set up.
		CanChange bool `json:"can_change"`
	}

	return web.JSON(map[string]settings{"data": {organization.TwoStepRequired, without[0], satisfied}})
}
