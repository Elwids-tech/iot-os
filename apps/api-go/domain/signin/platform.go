package signin

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
	"app/support/settings"
)

// The platform's own applications, open to every account, for the administrators who
// manage organizations (spec 052, US3). They also see the organizations' applications,
// and may turn one off.

// platformScope is every application for a platform administrator, or the refusal.
func platformScope(r *web.Request) (scope, *web.Response) {
	ctx := r.Context()
	if !settings.From(ctx).SignInApps {
		return scope{}, NotOffered()
	}
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		held, err := authorization.Platform(ctx, user.ID)
		if err != nil {
			return scope{}, web.Fail(err)
		}
		if !held[authorization.PlatformManageOrganizations] {
			return scope{}, api.Message(http.StatusForbidden, "This action is unauthorized.")
		}
	}

	return scope{actor: user.ID, platform: true, super: user.IsSuperAdmin}, nil
}

// owner is the organization an application belongs to.
type owner struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// platformView is an application as platform administrators read it.
type platformView struct {
	view
	// Organization is null for the platform's own.
	Organization *owner `json:"organization"`
	Trusted      bool   `json:"trusted"`
}

func platformViews(ctx context.Context, found []registered) ([]platformView, error) {
	shown := make([]platformView, len(found))
	for i, each := range found {
		shown[i] = platformView{view: each.view(ctx), Trusted: each.Trusted}
		if each.OrganizationID == nil {
			continue
		}
		owners, err := db.Select[owner](ctx, `select uuid::text as uuid, name from public.organizations where id = ?`, *each.OrganizationID)
		if err != nil {
			return nil, err
		}
		if len(owners) > 0 {
			shown[i].Organization = &owners[0]
		}
	}

	return shown, nil
}

func platformAnswer(ctx context.Context, made registered, secret *string, status int) *web.Response {
	shown, err := platformViews(ctx, []registered{made})
	if err != nil {
		return web.Fail(err)
	}
	shown[0].ClientSecret = secret

	return web.JSON(map[string]any{"data": shown[0]}).WithStatus(status)
}

// PlatformIndex answers `GET /v1/admin/sign-in-applications`: the platform's own first,
// then every organization's.
func PlatformIndex(r *web.Request) *web.Response {
	if _, refused := platformScope(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	query := api.Query(r)
	search, _ := query["search"].(string)
	search = strings.TrimSpace(search)
	perPage := 25
	if text, given := query["per_page"].(string); given {
		if asked, err := strconv.Atoi(text); err == nil {
			perPage = min(max(asked, 1), 100)
		}
	}
	page := api.PageNumber(r)
	from := ` from public.sign_in_applications a join public.oauth_clients c on c.id = a.oauth_client_id
		left join public.organizations o on o.id = a.organization_id
		where o.deleted_at is null and (? = '' or position(lower(?) in lower(a.name)) > 0 or position(lower(?) in lower(coalesce(o.name, ''))) > 0)`
	args := []any{search, search, search}
	total, err := db.SelectOne[int](ctx, `select count(*)`+from, args...)
	if err != nil {
		return web.Fail(err)
	}
	found, err := db.Select[registered](ctx, `select `+registeredColumns+from+`
		order by a.organization_id is not null, lower(a.name), a.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	shown, err := platformViews(ctx, found)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, shown, total, page, perPage))
}

// PlatformStore answers `POST /v1/admin/sign-in-applications`: an application anyone with
// an account can sign in to. One the platform trusts, which nobody is asked about, is for
// a super administrator to register, and stays so.
func PlatformStore(r *web.Request) *web.Response {
	of, refused := platformScope(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, append(slices.Clone(registering), [2]string{"trusted", "sometimes|required|boolean"})); invalid.Any() {
		return invalid.Response()
	}
	trusted := input.Bool(fields.Values["trusted"])
	if trusted && !of.super {
		return api.Message(http.StatusForbidden, "Only a super administrator can add an app that signs people in without asking.")
	}
	name, _ := fields.Values["name"].(string)
	made, secret, refused, err := register(ctx, nil, of.actor, name, input.Bool(fields.Values["confidential"]), addresses(fields.Values["redirect_uris"]), trusted)
	switch {
	case err != nil:
		return web.Fail(err)
	case refused != nil:
		return refused
	}

	return platformAnswer(ctx, made, secret, http.StatusCreated)
}

// PlatformUpdate answers `PATCH /v1/admin/sign-in-applications/{signInApplication}`.
func PlatformUpdate(r *web.Request) *web.Response {
	of, refused := platformScope(r)
	if refused != nil {
		return refused
	}
	changed, refused := of.change(r)
	if refused != nil {
		return refused
	}

	return platformAnswer(r.Context(), changed, nil, http.StatusOK)
}

// PlatformDestroy answers `DELETE /v1/admin/sign-in-applications/{signInApplication}`.
func PlatformDestroy(r *web.Request) *web.Response {
	of, refused := platformScope(r)
	if refused != nil {
		return refused
	}

	return of.destroy(r)
}

// PlatformSecret answers `POST /v1/admin/sign-in-applications/{signInApplication}/secret`.
func PlatformSecret(r *web.Request) *web.Response {
	of, refused := platformScope(r)
	if refused != nil {
		return refused
	}
	changed, secret, refused := of.replace(r)
	if refused != nil {
		return refused
	}

	return platformAnswer(r.Context(), changed, &secret, http.StatusOK)
}
