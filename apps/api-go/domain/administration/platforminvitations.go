package administration

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/settings"
)

// PlatformInvitationResource is OrganizationInvitationResource as the platform's pages
// write it: with the organization (null for a super administrator's), without who sent
// it or whether the reader could manage it.
type PlatformInvitationResource struct {
	UUID             string                  `json:"uuid"`
	Email            string                  `json:"email"`
	RoleIDs          any                     `json:"role_ids"`
	Roles            []InvitationRole        `json:"roles"`
	GrantsSuperAdmin bool                    `json:"grants_super_admin"`
	Organization     *InvitationOrganization `json:"organization"`
	ExpiresAt        string                  `json:"expires_at"`
	AcceptedAt       *string                 `json:"accepted_at"`
	RevokedAt        *string                 `json:"revoked_at"`
	Status           string                  `json:"status"`
}

// platformStaff is the signed-in person when they manage organizations for the
// platform (`can:Platform.manage-organizations`), else the refusal.
func platformStaff(r *web.Request) (*authentication.User, organizations.Member, *web.Response) {
	user := authentication.Current(r)
	actor, err := person(r, user)
	if err != nil {
		return nil, actor, web.Fail(err)
	}
	if !actor.ManageOrganizations {
		return nil, actor, api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	return user, actor, nil
}

// PlatformInvitations lists every invitation on the platform, newest first
// (`v1.admin.invitations.index`), optionally those whose address contains a search.
func PlatformInvitations(r *web.Request) *web.Response {
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	search, _ := api.Query(r)["search"].(string)
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	where, args := ``, []any{}
	if search != "" {
		where, args = ` where invitation.email like ?`, append(args, "%"+search+"%")
	}
	total, err := db.SelectOne[int](r, `select count(*) from public.organization_invitations invitation`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[invitationRow](r, `select `+invitationColumns+` from `+invitationSource+where+`
		order by invitation.created_at desc, invitation.id desc limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := platformInvitationResources(r, rows)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// platformInvitationResources writes invitations as the platform's pages do.
func platformInvitationResources(ctx context.Context, rows []invitationRow) ([]PlatformInvitationResource, error) {
	listed, err := invitationResources(ctx, rows, nil, date.Now(ctx).UTC())
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, row := range rows {
		if row.OrganizationID != nil {
			ids = append(ids, *row.OrganizationID)
		}
	}
	names := map[int64]InvitationOrganization{}
	if len(ids) > 0 {
		found, err := db.Select[struct {
			ID   int64
			UUID string
			Name string
			Slug string
		}](ctx, `select id, uuid::text as uuid, name, slug from public.organizations where id in (?)`, db.In(ids))
		if err != nil {
			return nil, err
		}
		for _, organization := range found {
			names[organization.ID] = InvitationOrganization{UUID: organization.UUID, Name: organization.Name, Slug: organization.Slug}
		}
	}
	resources := make([]PlatformInvitationResource, len(rows))
	for i, resource := range listed {
		resources[i] = PlatformInvitationResource{UUID: resource.UUID, Email: resource.Email, RoleIDs: resource.RoleIDs, Roles: resource.Roles,
			GrantsSuperAdmin: resource.GrantsSuperAdmin, ExpiresAt: resource.ExpiresAt, AcceptedAt: resource.AcceptedAt, RevokedAt: resource.RevokedAt,
			Status: resource.Status}
		if id := rows[i].OrganizationID; id != nil {
			if organization, found := names[*id]; found {
				resources[i].Organization = &organization
			}
		}
	}

	return resources, nil
}

// platformInvitationAnswer is one invitation as the platform's pages write it.
func platformInvitationAnswer(r *web.Request, id int64) *web.Response {
	rows, err := db.Select[invitationRow](r, `select `+invitationColumns+` from `+invitationSource+` where invitation.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := platformInvitationResources(r, rows)
	if err != nil {
		return web.Fail(err)
	}
	response := web.JSON(map[string]any{"data": resources[0]})
	response.Status = http.StatusCreated

	return response
}

// StorePlatformInvitation invites someone into an organization for the platform
// (`v1.admin.organizations.invitations.store`).
func StorePlatformInvitation(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, actor, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	email, asked, invalid := invitationInput(r)
	if invalid.Any() {
		return invalid.Response()
	}
	id, refused := invite(r, *organization, user, actor, email, asked)
	if refused != nil {
		return refused
	}

	return platformInvitationAnswer(r, id)
}

// RevokePlatformInvitation revokes any pending invitation for the platform
// (`v1.admin.invitations.destroy`); a super administrator's only by one.
func RevokePlatformInvitation(r *web.Request) *web.Response {
	invitation, refused := boundInvitation(r)
	if refused != nil {
		return refused
	}
	user, actor, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	if invitation.GrantsSuperAdmin && !user.IsSuperAdmin {
		return api.Message(http.StatusForbidden, "")
	}

	return revoke(r, user, actor, invitation)
}

// StoreSuperAdministratorInvitation invites someone to become a super administrator
// (`v1.admin.super-administrators.invitations.store`); only a super administrator may.
func StoreSuperAdministratorInvitation(r *web.Request) *web.Response {
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	value := fields["email"]
	text, isText := value.(string)
	switch {
	case !authentication.Filled(value):
		invalid.Add("email", "The email field is required.")
	default:
		if !isText || !authentication.ValidEmail(text) {
			invalid.Add("email", "The email field must be a valid email address.")
		}
		if authentication.Size(value) > 255 {
			invalid.Add("email", "The email field must not be greater than 255 characters.")
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		return api.Message(http.StatusForbidden, "")
	}
	email := strings.ToLower(strings.Trim(text, " \t\n\r\x00\x0B"))
	already, err := db.SelectOne[bool](r, `select exists (select 1 from public.users where email = ? and is_super_admin)`, email)
	if err != nil {
		return web.Fail(err)
	}
	if already {
		return api.Refused("email", "This user is already a super administrator.")
	}
	token, err := authentication.RandomString(64)
	if err != nil {
		return web.Fail(err)
	}

	var id int64
	var expires time.Time
	err = db.Transaction(r, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		expires = now.Add(invitationLifetime)
		if _, err := db.Exec(ctx, `update public.organization_invitations set revoked_at = ?, updated_at = ?
			where grants_super_admin and email = ? and accepted_at is null and revoked_at is null`, now, now, email); err != nil {
			return err
		}
		var uuid string
		if id, uuid, err = insertInvitation(ctx, nil, email, "[]", token, user.ID, expires, true, now); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "super_administrator.invited", Actor: &user.ID,
			Subject: &audit.Subject{Type: php.OrganizationInvitation, ID: id, UUID: uuid, Name: email},
			Details: map[string]any{"email": email},
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	deployment := settings.From(r)
	app := mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(r).Year()}
	mailed := SuperInvitationMail(strings.TrimRight(deployment.Portal, "/"), app, token, expires)
	if err := notification.Send(r, mailed, notification.Routes{"mail": mail.Address{Email: email}}); err != nil {
		return web.Fail(err)
	}

	return platformInvitationAnswer(r, id)
}

// SuperInvitationMail is OrganizationInvitationNotification for a super administrator:
// an invitation to the platform, under its own name.
func SuperInvitationMail(portal string, app mailmessage.App, token string, expires time.Time) Welcome {
	return Welcome{App: app, Message: mailmessage.Message{
		Subject:    "You have been invited to administer IoT OS",
		Greeting:   "You have been invited to IoT OS",
		Intro:      []string{"Join as a super administrator: you will manage the platform and every organization on it."},
		ActionText: "Accept invitation",
		ActionURL:  portal + "/accept-invitation?token=" + url.QueryEscape(token),
		Outro:      []string{"This invitation expires on " + expires.UTC().Format("Mon, Jan 2, 2006 3:04 PM") + "."},
	}}
}
