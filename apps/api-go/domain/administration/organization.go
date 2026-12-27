// Package administration is the PHP application's Administration domain, as far as
// this build serves it: an organization's context, its administration overview and
// its name (spec 041, T051).
package administration

import (
	"context"
	"net/http"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/php"
)

// The organization's own permissions (the PHP application's OrganizationPermission).
const (
	OrganizationView   = "Organization.view"
	OrganizationUpdate = "Organization.update"
)

// person is the signed-in person as an organization is written for them.
func person(ctx context.Context, user *authentication.User) (organizations.Member, error) {
	member := organizations.Member{Super: user.IsSuperAdmin, ManageOrganizations: user.IsSuperAdmin}
	if !user.IsSuperAdmin {
		platform, err := authorization.Platform(ctx, user.ID)
		if err != nil {
			return member, err
		}
		member.ManageOrganizations = platform[authorization.PlatformManageOrganizations]
	}
	held, err := authorization.HeldBy(ctx, user.ID)
	member.Held = held

	return member, err
}

// allows is OrganizationAdministrationAuthorization::allows: platform staff who manage
// organizations may, and so may a member who holds the permission there.
func allows(ctx context.Context, member organizations.Member, user int64, organization int64, permission string) (bool, error) {
	if member.ManageOrganizations {
		return true, nil
	}
	belongs, err := belongsTo(ctx, user, organization)
	if err != nil || !belongs {
		return false, err
	}

	return member.Held.In(organization, permission), nil
}

func belongsTo(ctx context.Context, user, organization int64) (bool, error) {
	found, err := db.Select[int](ctx, `select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, user, organization)

	return len(found) > 0, err
}

// bound is the organization the path names, as the route binds it: a missing one is
// not found before anything else is looked at.
//
// These routes have no organization guard, so what it checks at a billing account's
// address is checked here: another account's organization is not available to its
// members there (spec 036, FR-021). The platform's staff, who reach any organization
// through these routes, still do.
func bound(r *web.Request) (*organizations.Organization, *web.Response) {
	named := r.PathValue("organization")
	organization, err := organizations.ByUUID(r, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if organization == nil {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+named))
	}
	if !branding.Reaches(r.Context(), organization.BillingAccountID) {
		member, err := person(r, authentication.Current(r))
		if err != nil {
			return nil, web.Fail(err)
		}
		if !member.ManageOrganizations {
			return nil, branding.Refusal(http.StatusNotFound, branding.NotAvailableHere, "This organization is not available at this address.", "")
		}
	}

	return organization, nil
}

func resourceOf(r *web.Request, organization organizations.Organization, member organizations.Member) (organizations.Resource, error) {
	resources, err := organizations.Resources(r, r.Root(), []organizations.Organization{organization}, member)
	if err != nil {
		return organizations.Resource{}, err
	}

	return resources[0], nil
}

// Context is what the portal loads to work in an organization
// (`v1.organizations.context`): the organization with what the person may do there,
// and where links to it should open. The organization guard has let the person in.
func Context(r *web.Request) *web.Response {
	in := access.In(r)
	organization, err := organizations.ByUUID(r, in.OrganizationUUID)
	if err != nil {
		return web.Fail(err)
	}
	member, err := person(r, in.User)
	if err != nil {
		return web.Fail(err)
	}
	resource, err := resourceOf(r, *organization, member)
	if err != nil {
		return web.Fail(err)
	}
	portal, err := branding.MainURL(r, organization.BillingAccountID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": organizations.Context{Resource: resource, PortalURL: portal}})
}

// Administration is the organization's administration overview
// (`v1.organizations.administration.show`), for those who may view it.
func Administration(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if allowed, err := allows(r, member, user.ID, organization.ID, OrganizationView); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	resource, err := resourceOf(r, *organization, member)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resource})
}

// Rename changes an organization's name (`v1.organizations.name.update`); its slug,
// billing account and past billing assignments keep theirs. Someone outside the
// organization learns nothing about it.
func Rename(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	allowed, err := allows(r, member, user.ID, organization.ID, OrganizationUpdate)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		belongs, err := belongsTo(r, user.ID, organization.ID)
		if err != nil {
			return web.Fail(err)
		}
		if !belongs {
			return api.Message(http.StatusNotFound, "")
		}

		return api.Message(http.StatusForbidden, "")
	}

	value := authentication.Fields(r)["name"]
	name, isText := value.(string)
	switch {
	case !authentication.Filled(value):
		return api.Refused("name", "The name field is required.")
	case !isText:
		return api.Refused("name", "The name field must be a string.")
	case utf8.RuneCountInString(name) > 255:
		return api.Refused("name", "The name field must not be greater than 255 characters.")
	}

	if name != organization.Name {
		err = db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set name = ?, updated_at = ? where id = ?`,
				name, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action:       "organization.updated",
				Organization: &organization.ID,
				Actor:        &user.ID,
				Subject:      &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: name},
				Changed:      map[string]any{"name": name},
				Old:          map[string]any{"name": organization.Name},
			})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"data": map[string]string{"uuid": organization.UUID, "name": name}})
}
