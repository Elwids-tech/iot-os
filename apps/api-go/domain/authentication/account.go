package authentication

import (
	"go.laravel.com/db"
	"go.laravel.com/web"
	"maps"

	"app/domain/authorization"
	"app/domain/organizations"
	"app/support/api"
)

// account is the signed-in person as the portal and the admin app read them.
type account struct {
	ID                   int64                    `json:"id"`
	Name                 string                   `json:"name"`
	Email                string                   `json:"email"`
	EmailVerifiedAt      *string                  `json:"email_verified_at"`
	IsSuperAdmin         bool                     `json:"is_super_admin"`
	TwoStepSetupRequired bool                     `json:"two_step_setup_required"`
	Capabilities         platformCapabilities     `json:"capabilities"`
	Organizations        []organizations.Resource `json:"organizations"`
	// Address is the portal address the request came from. A request for one is refused
	// before it gets here, so it is always the platform's own: null.
	Address *struct{} `json:"address"`
	// PushDevicesElsewhere counts the browsers the person has push on in at portal
	// addresses, where it must be turned on again (spec 036, FR-032).
	PushDevicesElsewhere int `json:"push_devices_elsewhere"`
	// Impersonation is the super administrator acting as this person, or null. The apps
	// show it and offer to leave.
	Impersonation *impersonationView `json:"impersonation"`
}

type platformCapabilities struct {
	PlatformAdministration bool `json:"platform_administration"`
	ManageOrganizations    bool `json:"manage_organizations"`
	ResetTwoStep           bool `json:"reset_two_step"`
	ManageRetention        bool `json:"manage_retention"`
	ManageAssistant        bool `json:"manage_assistant"`
	ManageTickets          bool `json:"manage_tickets"`
	ManageSignUp           bool `json:"manage_sign_up"`
	BillingAccounts        bool `json:"billing_accounts"`
}

// accountOf answers with the person's own account.
func accountOf(r *web.Request, user *User, more ...map[string]any) *web.Response {
	platform, err := authorization.Platform(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	step, err := secondStepOf(r, user, platform)
	if err != nil {
		return web.Fail(err)
	}
	allowed := func(permission string) bool { return user.IsSuperAdmin || platform[permission] }
	impersonating, err := impersonationViewOf(r, user)
	if err != nil {
		return web.Fail(err)
	}

	body := account{
		Impersonation:   impersonating,
		ID:              user.ID,
		Name:            user.Name,
		Email:           user.Email,
		EmailVerifiedAt: api.TimeOrNull(user.EmailVerifiedAt),
		IsSuperAdmin:    user.IsSuperAdmin,
		// Not while a super administrator impersonates them: setting it up is the person's own.
		TwoStepSetupRequired: impersonating == nil && step.setupRequired(),
		Capabilities: platformCapabilities{
			PlatformAdministration: allowed(authorization.PlatformAccess),
			ManageOrganizations:    allowed(authorization.PlatformManageOrganizations),
			ResetTwoStep:           allowed(authorization.PlatformResetTwoStep),
			ManageRetention:        allowed(authorization.PlatformManageRetention),
			// Super administrators alone: the assistant's keys spend the operator's money
			// (spec 010), the support queue (spec 015) and opening sign-up (spec 035).
			ManageAssistant: user.IsSuperAdmin,
			ManageTickets:   user.IsSuperAdmin,
			ManageSignUp:    user.IsSuperAdmin,
		},
	}

	owned, err := db.Select[int](r, `select 1
		from public.billing_account_owners owner
		join public.billing_accounts account on account.id = owner.billing_account_id
		where owner.user_id = ? and account.deleted_at is null limit 1`, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	body.Capabilities.BillingAccounts = len(owned) > 0

	// A super administrator sees every organization; anyone else, their own.
	var list []organizations.Organization
	if user.IsSuperAdmin {
		list, err = organizations.All(r)
	} else {
		list, err = organizations.Of(r, user.ID)
	}
	if err != nil {
		return web.Fail(err)
	}
	held, err := authorization.HeldBy(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	body.Organizations, err = organizations.Resources(r, r.Root(), list, organizations.Member{
		Super:               user.IsSuperAdmin,
		ManageOrganizations: body.Capabilities.ManageOrganizations,
		Held:                held,
	})
	if err != nil {
		return web.Fail(err)
	}

	elsewhere, err := db.Select[int](r, `select count(*) from public.push_devices
		where user_id = ? and portal_address_id is not null`, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	body.PushDevicesElsewhere = elsewhere[0]

	answer := map[string]any{"data": body}
	for _, fields := range more {
		maps.Copy(answer, fields)
	}

	return web.JSON(answer)
}
