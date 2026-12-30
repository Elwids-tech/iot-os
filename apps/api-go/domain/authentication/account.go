package authentication

import (
	"go.laravel.com/db"
	"go.laravel.com/web"
	"maps"
	"slices"

	"app/domain/authorization"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/platformsettings"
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
	// Address is the portal address the request came from, or null on the platform's own.
	Address *addressView `json:"address"`
	// PushDevicesElsewhere counts the browsers the person has push on in at portal
	// addresses, where it must be turned on again (spec 036, FR-032).
	PushDevicesElsewhere int `json:"push_devices_elsewhere"`
	// Impersonation is the super administrator acting as this person, or null. The apps
	// show it and offer to leave.
	Impersonation *impersonationView `json:"impersonation"`
	// ProductAnalytics is the person's side of product analytics, or null where they have
	// nothing to be told: then the portal says nothing of it and sends nothing (spec 055).
	ProductAnalytics *analyticsView `json:"product_analytics"`
}

type addressView struct {
	Kind string `json:"kind"`
	Host string `json:"host"`
}

type platformCapabilities struct {
	PlatformAdministration bool `json:"platform_administration"`
	ManageOrganizations    bool `json:"manage_organizations"`
	ResetTwoStep           bool `json:"reset_two_step"`
	ManageRetention        bool `json:"manage_retention"`
	ManageAssistant        bool `json:"manage_assistant"`
	ManageTickets          bool `json:"manage_tickets"`
	ManageSignUp           bool `json:"manage_sign_up"`
	// ManagePlatformSettings is absent for anyone but a super administrator.
	ManagePlatformSettings bool `json:"manage_platform_settings,omitzero"`
	BillingAccounts        bool `json:"billing_accounts"`
	// SignInApps is absent while the platform does not offer them.
	SignInApps bool `json:"sign_in_apps,omitzero"`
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
			// (spec 010), the support queue (spec 015), opening sign-up (spec 035) and the
			// platform's features (spec 049).
			ManageAssistant:        user.IsSuperAdmin,
			ManageTickets:          user.IsSuperAdmin,
			ManageSignUp:           user.IsSuperAdmin,
			ManagePlatformSettings: user.IsSuperAdmin,
			SignInApps:             platformsettings.Effective(r.Context()).SignInApps && allowed(authorization.PlatformManageOrganizations),
		},
	}

	if body.ProductAnalytics, err = analyticsOf(r, user); err != nil {
		return web.Fail(err)
	}

	owned, err := db.Select[int64](r, `select account.id
		from public.billing_account_owners owner
		join public.billing_accounts account on account.id = owner.billing_account_id
		where owner.user_id = ? and account.deleted_at is null`, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	body.Capabilities.BillingAccounts = slices.ContainsFunc(owned, func(account int64) bool { return branding.Reaches(r.Context(), &account) })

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
	// On a billing account's address, only its organizations (spec 036, FR-021).
	address := branding.AddressOf(r.Context())
	if address != nil {
		body.Address = &addressView{Kind: address.Kind, Host: address.Host}
		list = slices.DeleteFunc(list, func(organization organizations.Organization) bool {
			return !branding.Reaches(r.Context(), organization.BillingAccountID)
		})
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

	// Push belongs to the address it was turned on at (PushDevice::elsewhere).
	elsewhere, err := db.Select[int](r, `select count(*) from public.push_devices
		where user_id = ? and portal_address_id is not null`, user.ID)
	if address != nil {
		elsewhere, err = db.Select[int](r, `select count(*) from public.push_devices
			where user_id = ? and (portal_address_id is null or portal_address_id != ?)`, user.ID, address.ID)
	}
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
