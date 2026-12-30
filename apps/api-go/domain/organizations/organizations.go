// Package organizations reads organizations and writes them as clients see them.
package organizations

import (
	"context"

	"go.laravel.com/db"

	"app/domain/analytics"
	"app/domain/authorization"
	"app/domain/branding"
	"app/support/platformsettings"
	"app/support/settings"
)

// Organization is a row of `organizations`, as far as the ported operations read it.
type Organization struct {
	ID                 int64
	UUID               string
	Name               string
	Slug               string
	BillingAccountID   *int64
	TwoStepRequired    bool
	AgentAccessEnabled bool
	LogoAssetID        *int64
	LogoDarkAssetID    *int64
	// PermissionsRestricted: the organization may grant only the permissions a platform
	// administrator chose for it (its ceiling), not the whole catalogue.
	PermissionsRestricted bool
	// ProductAnalytics is the organization's choice for product analytics, nil until one is
	// made (spec 055). OwnBrand: its billing account has, or had, a brand or an address of its
	// own, which decides until then.
	ProductAnalytics *bool
	OwnBrand         bool
}

const columns = `organization.id, organization.uuid::text as uuid, organization.name, organization.slug,
	organization.billing_account_id, organization.two_step_required, organization.agent_access_enabled,
	organization.logo_asset_id, organization.logo_dark_asset_id, organization.permissions_restricted, organization.product_analytics,
	exists (select 1 from public.billing_accounts account
		where account.id = organization.billing_account_id and account.branded_at is not null) as own_brand`

// All reads every organization, by name: what a super administrator sees.
func All(ctx context.Context) ([]Organization, error) {
	return db.Select[Organization](ctx, `select `+columns+`
		from public.organizations organization
		where organization.deleted_at is null order by organization.name`)
}

// Of reads the organizations a person belongs to, by name, as the PHP relation orders them.
func Of(ctx context.Context, user int64) ([]Organization, error) {
	return db.Select[Organization](ctx, `select `+columns+`
		from public.organizations organization
		join public.organization_user membership on membership.organization_id = organization.id
		where membership.user_id = ? and organization.deleted_at is null order by organization.name, organization.id`, user)
}

// Openable reads the organizations a person can open in the portal: every one for a
// super administrator, otherwise their own (spec 044).
func Openable(ctx context.Context, user int64, super bool) ([]Organization, error) {
	if super {
		return All(ctx)
	}

	return Of(ctx, user)
}

// RequiresTwoStep reports whether a person belongs to an organization whose members
// must use two-step sign-in (spec 034, FR-021).
func RequiresTwoStep(ctx context.Context, user int64) (bool, error) {
	found, err := db.Select[int](ctx, `select 1
		from public.organizations organization
		join public.organization_user membership on membership.organization_id = organization.id
		where membership.user_id = ? and organization.deleted_at is null and organization.two_step_required
		limit 1`, user)

	return len(found) > 0, err
}

// Member is the person an organization is written for: one of its members, or a
// super administrator.
type Member struct {
	// Super administrators may do everything in every organization.
	Super bool
	// ManageOrganizations is the platform permission that administers any organization.
	ManageOrganizations bool
	// Held is what the person holds in each organization.
	Held authorization.Held
}

func (m Member) can(organization int64, permission string) bool {
	return m.Super || m.Held.In(organization, permission)
}

// Resource is an organization as clients see it in the person's own account.
type Resource struct {
	UUID            string          `json:"uuid"`
	Name            string          `json:"name"`
	Slug            string          `json:"slug"`
	Logo            *branding.Image `json:"logo"`
	LogoDark        *branding.Image `json:"logo_dark"`
	Brand           Brand           `json:"brand"`
	TwoStepRequired bool            `json:"two_step_required"`
	Capabilities    Capabilities    `json:"capabilities"`
}

// Brand is what the portal shows for the organization: its own logo, else its billing
// account's brand while that is in effect. A null product name means the platform's.
type Brand struct {
	ProductName *string         `json:"product_name"`
	Logo        *branding.Image `json:"logo"`
	LogoDark    *branding.Image `json:"logo_dark"`
}

// Capabilities is what the person may do in the organization, so clients can hide
// what the API would refuse.
type Capabilities struct {
	DeviceProfiles struct {
		ViewAny     bool `json:"view_any"`
		View        bool `json:"view"`
		Create      bool `json:"create"`
		Update      bool `json:"update"`
		DeleteDraft bool `json:"delete_draft"`
		Validate    bool `json:"validate"`
		Publish     bool `json:"publish"`
	} `json:"device_profiles"`
	Devices struct {
		View            bool `json:"view"`
		Manage          bool `json:"manage"`
		Connections     bool `json:"connections"`
		Activate        bool `json:"activate"`
		Command         bool `json:"command"`
		Move            bool `json:"move"`
		WriteAccess     bool `json:"write_access"`
		ReleaseOverride bool `json:"release_override"`
	} `json:"devices"`
	Thresholds struct {
		Manage bool `json:"manage"`
	} `json:"thresholds"`
	Entities struct {
		View        bool `json:"view"`
		Manage      bool `json:"manage"`
		ManageTypes bool `json:"manage_types"`
	} `json:"entities"`
	Dashboards struct {
		View   bool `json:"view"`
		Create bool `json:"create"`
		Manage bool `json:"manage"`
	} `json:"dashboards"`
	Reports struct {
		View   bool `json:"view"`
		Create bool `json:"create"`
		Manage bool `json:"manage"`
	} `json:"reports"`
	Automation struct {
		View     bool `json:"view"`
		Manage   bool `json:"manage"`
		Activate bool `json:"activate"`
	} `json:"automation"`
	ManageAdministration bool `json:"manage_administration"`
	Administration       struct {
		MembersView   bool `json:"members_view"`
		Invite        bool `json:"invite"`
		MembersUpdate bool `json:"members_update"`
		MembersRemove bool `json:"members_remove"`
		RolesView     bool `json:"roles_view"`
		RolesCreate   bool `json:"roles_create"`
		RolesUpdate   bool `json:"roles_update"`
		RolesDelete   bool `json:"roles_delete"`
	} `json:"administration"`
	Features struct {
		DeviceAdapters     bool `json:"device_adapters"`
		AgentAccess        bool `json:"agent_access"`
		PartnerConnections bool `json:"partner_connections"`
		// ProductAnalytics: what the organization's people do in the portal is recorded.
		ProductAnalytics bool `json:"product_analytics"`
	} `json:"features"`
	// SignInApps is there only while the deployment offers signing in to other applications.
	SignInApps *struct {
		Manage bool `json:"manage"`
	} `json:"sign_in_apps,omitempty"`
	Agents struct {
		Enabled bool `json:"enabled"`
		Manage  bool `json:"manage"`
	} `json:"agents"`
}

// Resources writes organizations for one of their members. root is the address the
// request came to, which the logos' addresses start with.
func Resources(ctx context.Context, root string, list []Organization, member Member) ([]Resource, error) {
	var accounts, assets []int64
	for _, organization := range list {
		if organization.BillingAccountID != nil {
			accounts = append(accounts, *organization.BillingAccountID)
		}
		assets = appendSet(assets, organization.LogoAssetID, organization.LogoDarkAssetID)
	}
	brands, err := branding.InEffect(ctx, accounts)
	if err != nil {
		return nil, err
	}
	for _, brand := range brands {
		assets = appendSet(assets, brand.LogoAssetID, brand.LogoDarkAssetID)
	}
	images, err := branding.Images(ctx, root, assets)
	if err != nil {
		return nil, err
	}
	image := func(id *int64) *branding.Image {
		if id == nil {
			return nil
		}

		return images[*id]
	}

	adapters, on, recording := settings.From(ctx).Adapters, platformsettings.Effective(ctx), analytics.OnDeployment(ctx)
	resources := make([]Resource, 0, len(list))
	for _, organization := range list {
		resource := Resource{
			UUID:            organization.UUID,
			Name:            organization.Name,
			Slug:            organization.Slug,
			Logo:            image(organization.LogoAssetID),
			LogoDark:        image(organization.LogoDarkAssetID),
			TwoStepRequired: organization.TwoStepRequired,
			Capabilities:    capabilities(organization, member, adapters, on),
		}
		resource.Capabilities.Features.ProductAnalytics = recording && analytics.Included(organization.ProductAnalytics, organization.OwnBrand)
		var brand *branding.Brand
		if organization.BillingAccountID != nil {
			if found, shown := brands[*organization.BillingAccountID]; shown {
				brand = &found
				resource.Brand.ProductName = &found.ProductName
			}
		}
		// The organization's own logo wins as a pair: its account's dark logo is never
		// mixed with its own light one.
		switch {
		case resource.Logo != nil:
			resource.Brand.Logo, resource.Brand.LogoDark = resource.Logo, resource.LogoDark
		case brand != nil:
			resource.Brand.Logo, resource.Brand.LogoDark = image(brand.LogoAssetID), image(brand.LogoDarkAssetID)
		}
		resources = append(resources, resource)
	}

	return resources, nil
}

func capabilities(organization Organization, member Member, adapters bool, on platformsettings.Values) Capabilities {
	can := func(permission string) bool { return member.can(organization.ID, permission) }
	held := func(permission string) bool {
		return member.ManageOrganizations || member.Held.In(organization.ID, permission)
	}

	var c Capabilities
	c.DeviceProfiles.ViewAny = can("DeviceProfile.view-any")
	c.DeviceProfiles.View = can("DeviceProfile.view")
	c.DeviceProfiles.Create = can("DeviceProfile.create")
	c.DeviceProfiles.Update = can("DeviceProfile.update")
	c.DeviceProfiles.DeleteDraft = can("DeviceProfile.delete-draft")
	c.DeviceProfiles.Validate = can("DeviceProfile.validate")
	c.DeviceProfiles.Publish = can("DeviceProfile.publish")

	c.Devices.View = can("Device.view")
	c.Devices.Manage = can("Device.manage")
	c.Devices.Connections = can("Device.manage-connections")
	c.Devices.Activate = can("Device.activate")
	c.Devices.Command = can("Device.command")
	c.Devices.Move = can("Device.move")
	c.Devices.WriteAccess = can("Adapter.write-access")
	c.Devices.ReleaseOverride = can("Device.release-override")

	c.Thresholds.Manage = can("Threshold.manage")

	c.Entities.View = can("Entity.view")
	c.Entities.Manage = can("Entity.manage")
	c.Entities.ManageTypes = can("EntityType.manage")

	c.Dashboards.View = can("Dashboard.view")
	c.Dashboards.Create = can("Dashboard.create")
	c.Dashboards.Manage = can("Dashboard.manage")

	c.Reports.View = can(authorization.ReportView)
	c.Reports.Create = can(authorization.ReportCreate)
	c.Reports.Manage = can(authorization.ReportManage)

	c.Automation.View = can("Workflow.view")
	c.Automation.Manage = can("Workflow.manage")
	c.Automation.Activate = can("Workflow.activate")

	// Administration is also open to platform staff who manage organizations.
	c.ManageAdministration = held("Organization.update")
	c.Administration.MembersView = held("User.view-any")
	c.Administration.Invite = held("User.create")
	c.Administration.MembersUpdate = held("User.update")
	c.Administration.MembersRemove = held("User.delete")
	c.Administration.RolesView = held("Role.view-any")
	c.Administration.RolesCreate = held("Role.create")
	c.Administration.RolesUpdate = held("Role.update")
	c.Administration.RolesDelete = held("Role.delete")

	c.Features.DeviceAdapters = adapters
	c.Features.AgentAccess = on.Agents
	c.Features.PartnerConnections = on.Partners

	if on.SignInApps {
		c.SignInApps = &struct {
			Manage bool `json:"manage"`
		}{can(authorization.SignInManage)}
	}

	c.Agents.Enabled = organization.AgentAccessEnabled
	c.Agents.Manage = c.ManageAdministration

	return c
}

func appendSet(ids []int64, more ...*int64) []int64 {
	for _, id := range more {
		if id != nil {
			ids = append(ids, *id)
		}
	}

	return ids
}

// Select reads the organizations that are not deleted and match the condition, in
// the order and window the rest of the query gives.
func Select(ctx context.Context, condition, rest string, args ...any) ([]Organization, error) {
	return db.Select[Organization](ctx, `select `+columns+`
		from public.organizations organization
		where organization.deleted_at is null and (`+condition+`) `+rest, args...)
}

// ByID reads an organization that is not deleted, or nil.
func ByID(ctx context.Context, id int64) (*Organization, error) {
	found, err := db.Select[Organization](ctx, `select `+columns+`
		from public.organizations organization
		where organization.id = ? and organization.deleted_at is null limit 1`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// ByUUID reads an organization that is not deleted, or nil.
func ByUUID(ctx context.Context, uuid string) (*Organization, error) {
	found, err := db.Select[Organization](ctx, `select `+columns+`
		from public.organizations organization
		where organization.uuid = ? and organization.deleted_at is null limit 1`, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// Context is an organization as the portal loads it to work in it: the resource, and
// where links to it should open (null when its billing account has no address).
type Context struct {
	Resource
	PortalURL *string `json:"portal_url"`
}
