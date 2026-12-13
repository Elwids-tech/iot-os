package administration

import (
	"context"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// An organization's own logo, for light and dark appearance (spec 036 US2), as the PHP
// application's OrganizationLogoController sets it. It needs `Organization.update` and
// no allowance: every organization may show its logo.

// StoreLogo answers `POST /v1/organizations/{organization}/logo` (`v1.organizations.logo.store`).
func StoreLogo(r *web.Request) *web.Response { return setLogo(r, branding.RoleLogo) }

// DestroyLogo answers `DELETE /v1/organizations/{organization}/logo` (`v1.organizations.logo.destroy`).
func DestroyLogo(r *web.Request) *web.Response { return removeLogo(r, branding.RoleLogo) }

// StoreDarkLogo answers `POST /v1/organizations/{organization}/logo/dark` (`v1.organizations.logo.dark.store`).
func StoreDarkLogo(r *web.Request) *web.Response { return setLogo(r, branding.RoleLogoDark) }

// DestroyDarkLogo answers `DELETE /v1/organizations/{organization}/logo/dark` (`v1.organizations.logo.dark.destroy`).
func DestroyDarkLogo(r *web.Request) *web.Response { return removeLogo(r, branding.RoleLogoDark) }

// logoColumns are the organization's columns for each role (Brand::IMAGE_COLUMNS).
var logoColumns = map[string]string{branding.RoleLogo: "logo_asset_id", branding.RoleLogoDark: "logo_dark_asset_id"}

func setLogo(r *web.Request, role string) *web.Response {
	user, member, refused := logoEditor(r)
	if refused != nil {
		return refused
	}
	fields := input.Form(r)
	if invalid := rules.Validate(fields, [][2]string{{"image", "required|file"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("image")
	upload := given.(*rules.Upload)
	organization := access.In(r).OrganizationID

	var asset int64
	err := db.Transaction(r, func(ctx context.Context) error {
		var err error
		// Decoded and stored first: a refused image changes nothing.
		asset, err = branding.StoreImage(ctx, upload, role, branding.ImageOwner{Organization: &organization}, &user.ID)
		if err != nil {
			return err
		}

		return swapLogo(ctx, organization, role, &asset, user.ID)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return logosAnswer(r, organization, member)
}

func removeLogo(r *web.Request, role string) *web.Response {
	user, member, refused := logoEditor(r)
	if refused != nil {
		return refused
	}
	organization := access.In(r).OrganizationID
	err := db.Transaction(r, func(ctx context.Context) error {
		return swapLogo(ctx, organization, role, nil, user.ID)
	})
	if err != nil {
		return web.Fail(err)
	}

	return logosAnswer(r, organization, member)
}

// logoEditor is the signed-in person, when they may update the organization.
func logoEditor(r *web.Request) (*authentication.User, organizations.Member, *web.Response) {
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return nil, member, web.Fail(err)
	}
	allowed, err := allows(r, member, user.ID, access.In(r).OrganizationID, OrganizationUpdate)
	if err != nil {
		return nil, member, web.Fail(err)
	}
	if !allowed {
		return nil, member, api.Message(http.StatusForbidden, "")
	}

	return user, member, nil
}

// swapLogo is Brands::swapOrganizationLogo: the organization shows the new image, or
// none, and the one it replaces is retired. Nothing changes, and nothing is audited,
// when there was no image and none is set.
func swapLogo(ctx context.Context, organization int64, role string, asset *int64, actor int64) error {
	column := logoColumns[role]
	locked, err := db.Select[struct {
		UUID     string
		Name     string
		Previous *int64
	}](ctx, `select uuid::text as uuid, name, `+column+` as previous from public.organizations where id = ? for update`, organization)
	if err != nil {
		return err
	}
	previous := locked[0].Previous
	if asset == nil && previous == nil {
		return nil
	}
	if _, err := db.Exec(ctx, `update public.organizations set `+column+` = ?, updated_at = ? where id = ?`,
		asset, date.Now(ctx).UTC().Format("2006-01-02 15:04:05"), organization); err != nil {
		return err
	}
	if err := branding.RetireImage(ctx, previous); err != nil {
		return err
	}
	change := "set"
	if asset == nil {
		change = "removed"
	}

	return audit.Record(ctx, audit.Entry{
		Action:       "organization.logo_changed",
		Organization: &organization,
		Actor:        &actor,
		Subject:      &audit.Subject{Type: php.Organization, ID: organization, UUID: locked[0].UUID, Name: locked[0].Name},
		Details:      map[string]any{"image": role, "change": change},
	})
}

// logosAnswer is OrganizationLogosResource: the organization's logos after a change,
// the same three members the organization itself carries.
func logosAnswer(r *web.Request, id int64, member organizations.Member) *web.Response {
	organization, err := organizations.ByID(r, id)
	if err != nil {
		return web.Fail(err)
	}
	resource, err := resourceOf(r, *organization, member)
	if err != nil {
		return web.Fail(err)
	}
	type logos struct {
		UUID     string              `json:"uuid"`
		Logo     *branding.Image     `json:"logo"`
		LogoDark *branding.Image     `json:"logo_dark"`
		Brand    organizations.Brand `json:"brand"`
	}

	return web.JSON(map[string]logos{"data": {resource.UUID, resource.Logo, resource.LogoDark, resource.Brand}})
}
