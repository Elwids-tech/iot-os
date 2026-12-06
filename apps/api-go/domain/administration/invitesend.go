package administration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/conformance"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/settings"
)

// BrandedMail names the part this build does not serve yet: mail about an organization
// whose billing account has a brand in effect, which the PHP application writes in its
// own template (spec 036, research R11).
const BrandedMail = "branded mail"

// invitationLifetime is how long a link works (OrganizationInvitationManager::LIFETIME_DAYS).
const invitationLifetime = 7 * 24 * time.Hour

// InvitationLimiter is the PHP application's `organization-invitations` limiter: each
// invitation sends mail, so one person and one organization may send only so many.
var InvitationLimiter = api.Throttle{
	Name: "organization-invitations",
	Rules: []api.Rule{
		api.PerMinute(20, "user", func(r *web.Request) string {
			if user := authentication.Current(r); user != nil {
				return "invitations-user:" + user.Email
			}

			return "invitations-user:"
		}),
		{Max: 200, Every: 24 * time.Hour, By: "organization", Key: func(r *web.Request) string {
			return "invitations-organization:" + r.PathValue("organization")
		}},
	},
}

// StoreInvitation invites someone into the organization (`v1.organizations.invitations.store`)
// with roles the person could hand out, and mails them the link. An open invitation to
// the same address is revoked.
func StoreInvitation(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	email, asked, invalid := invitationInput(r)
	if invalid.Any() {
		return invalid.Response()
	}
	user, actor, refused := roleActor(r, *organization, UserCreate)
	if refused != nil {
		return refused
	}
	id, refused := invite(r, *organization, user, actor, email, asked)
	if refused != nil {
		return refused
	}
	response := invitationAnswer(r, user, *organization, id)
	if response.Status == http.StatusOK {
		response.Status = http.StatusCreated
	}

	return response
}

// invitationInput is StoreOrganizationInvitationRequest: an address, and the roles to
// offer. The address comes back trimmed and in lower case.
func invitationInput(r *web.Request) (string, []int64, *api.Invalid) {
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
	asked := roleIDsInto(fields, invalid)

	return strings.ToLower(strings.Trim(text, " \t\n\r\x00\x0B")), asked, invalid
}

// invite is OrganizationInvitationManager::invite: someone not yet a member, offered
// roles the person inviting could hand out, mailed the link. An open invitation to the
// same address is revoked.
func invite(r *web.Request, organization organizations.Organization, user *authentication.User, actor organizations.Member, email string, asked []int64) (int64, *web.Response) {
	if err := ensureNotMember(r, organization.ID, email); err != nil {
		return 0, answered(err)
	}
	roles, err := rolesFor(r, organization.ID, asked)
	if err != nil {
		return 0, answered(err)
	}
	if err := ensureChosenRoles(r, actor, organization, roles, "role_ids"); err != nil {
		return 0, answered(err)
	}
	if refused := refuseBranded(r, organization); refused != nil {
		return 0, refused
	}
	token, err := authentication.RandomString(64)
	if err != nil {
		return 0, web.Fail(err)
	}

	var id int64
	var expires time.Time
	err = db.Transaction(r, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		expires = now.Add(invitationLifetime)
		if _, err := db.Exec(ctx, `update public.organization_invitations set revoked_at = ?, updated_at = ?
			where organization_id = ? and email = ? and accepted_at is null and revoked_at is null`, now, now, organization.ID, email); err != nil {
			return err
		}
		ids := make([]int64, len(roles))
		names := make([]string, len(roles))
		for i, role := range roles {
			ids[i], names[i] = role.ID, role.DisplayName
		}
		offered, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		var uuid string
		if id, uuid, err = insertInvitation(ctx, &organization.ID, email, string(offered), token, user.ID, expires, false, now); err != nil {
			return err
		}
		slices.Sort(names)

		return audit.Record(ctx, audit.Entry{
			Action: "organization.invitation.sent", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.OrganizationInvitation, ID: id, UUID: uuid, Name: email},
			Details: map[string]any{"email": email, "roles": names},
		})
	})
	if err != nil {
		return 0, answered(err)
	}
	if err := sendInvitation(r, organization, email, token, expires); err != nil {
		return 0, web.Fail(err)
	}

	return id, nil
}

// insertInvitation writes a new invitation and answers its id and UUID.
func insertInvitation(ctx context.Context, organization *int64, email, roles, token string, by int64, expires time.Time, super bool, now time.Time) (int64, string, error) {
	made, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `insert into public.organization_invitations
		(uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?::json, ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid`,
		organization, email, roles, tokenHash(token), by, expires, super, now, now)
	if err != nil {
		return 0, "", err
	}

	return made[0].ID, made[0].UUID, nil
}

// ResendInvitation mails a pending or expired invitation again with a new link
// (`v1.organizations.invitations.resend`); the old link stops working.
func ResendInvitation(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	invitation, refused := boundInvitation(r)
	if refused != nil {
		return refused
	}
	user, actor, refused := roleActor(r, *organization, UserCreate)
	if refused != nil {
		return refused
	}
	if invitation.OrganizationID == nil || *invitation.OrganizationID != organization.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if invitation.AcceptedAt != nil || invitation.RevokedAt != nil {
		return api.Refused("invitation", "Only pending or expired invitations can be sent again.")
	}
	if err := ensureNotMember(r, organization.ID, invitation.Email); err != nil {
		return answered(err)
	}
	_, asked := invitation.roleIDs()
	var unique []int64
	for _, id := range asked {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	roles, err := rolesFor(r, organization.ID, unique)
	if err != nil {
		return answered(err)
	}
	if err := ensureChosenRoles(r, actor, *organization, roles, "invitation"); err != nil {
		return answered(err)
	}
	if refused := refuseBranded(r, *organization); refused != nil {
		return refused
	}
	token, err := authentication.RandomString(64)
	if err != nil {
		return web.Fail(err)
	}

	var expires time.Time
	err = db.Transaction(r, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		expires = now.Add(invitationLifetime)
		if _, err := db.Exec(ctx, `update public.organization_invitations set token_hash = ?, expires_at = ?, updated_at = ? where id = ?`,
			tokenHash(token), expires, now, invitation.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.invitation.resent", Organization: invitation.OrganizationID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.OrganizationInvitation, ID: invitation.ID, UUID: invitation.UUID, Name: invitation.Email},
			Details: map[string]any{"email": invitation.Email},
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	if err := sendInvitation(r, *organization, invitation.Email, token, expires); err != nil {
		return web.Fail(err)
	}

	return invitationAnswer(r, user, *organization, invitation.ID)
}

// invitationAnswer is OrganizationInvitationResource for one invitation, as the PHP
// application writes it after sending: with its organization.
func invitationAnswer(r *web.Request, user *authentication.User, organization organizations.Organization, id int64) *web.Response {
	actor, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	may, err := grantable(r, actor, organization)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[invitationRow](r, `select `+invitationColumns+` from `+invitationSource+` where invitation.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := invitationResources(r, rows, nonNil(may), date.Now(r).UTC())
	if err != nil {
		return web.Fail(err)
	}
	resource := resources[0]
	resource.Organization = &InvitationOrganization{UUID: organization.UUID, Name: organization.Name, Slug: organization.Slug}

	return web.JSON(map[string]any{"data": resource})
}

// ensureNotMember: someone already in the organization is not invited into it.
func ensureNotMember(ctx context.Context, organization int64, email string) error {
	member, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users person
		join public.organization_user membership on membership.user_id = person.id
		where membership.organization_id = ? and person.email = ?)`, organization, email)
	if err != nil {
		return err
	}
	if member {
		return refuse("email", "This user already belongs to the organization.")
	}

	return nil
}

// ensureChosenRoles is OrganizationGrants::ensureRoles: the first role the person could
// not grant refuses the request.
func ensureChosenRoles(ctx context.Context, actor organizations.Member, organization organizations.Organization, roles []chosenRole, field string) error {
	may, err := grantable(ctx, actor, organization)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if !covers(may, role.permissions) {
			return refuse(field, role.DisplayName+" includes permissions you cannot grant.")
		}
	}

	return nil
}

// refuseBranded answers for an organization whose mail would carry a brand.
func refuseBranded(ctx context.Context, organization organizations.Organization) *web.Response {
	if organization.BillingAccountID == nil {
		return nil
	}
	brands, err := branding.InEffect(ctx, []int64{*organization.BillingAccountID})
	if err != nil {
		return web.Fail(err)
	}
	if _, branded := brands[*organization.BillingAccountID]; branded {
		return conformance.Refuse(BrandedMail, conformance.NotPorted)
	}

	return nil
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

// sendInvitation mails the link as the request is answered, as the PHP application does.
func sendInvitation(r *web.Request, organization organizations.Organization, email, token string, expires time.Time) error {
	deployment := settings.From(r)
	portal, err := branding.MainURL(r, organization.BillingAccountID)
	if err != nil {
		return err
	}
	base := strings.TrimRight(deployment.Portal, "/")
	if portal != nil {
		base = *portal
	}
	app := mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(r).Year()}

	return notification.Send(r, InvitationMail(base, app, organization.Name, token, expires), notification.Routes{"mail": mail.Address{Email: email}})
}

// InvitationMail is OrganizationInvitationNotification for an organization without a
// brand: the link to accept on the organization's portal and when it stops working.
func InvitationMail(portal string, app mailmessage.App, organization, token string, expires time.Time) Invitation {
	return Invitation{
		URL:          portal + "/accept-invitation?token=" + url.QueryEscape(token),
		App:          app,
		Organization: organization,
		Expires:      expires,
	}
}

// Invitation is the invitation mail.
type Invitation struct {
	URL          string
	App          mailmessage.App
	Organization string
	Expires      time.Time
}

// Messages renders the mail.
func (n Invitation) Messages(notification.Routes) (notification.Messages, error) {
	subject := "Join " + n.Organization + " on IoT OS"
	message := mailmessage.Message{
		Subject:    subject,
		Greeting:   "You have been invited to IoT OS",
		Intro:      []string{"Join " + n.Organization + " to access its IoT workspace."},
		ActionText: "Accept invitation",
		ActionURL:  n.URL,
		// Carbon's toDayDateTimeString, in the application's time zone (UTC).
		Outro: []string{"This invitation expires on " + n.Expires.UTC().Format("Mon, Jan 2, 2006 3:04 PM") + "."},
	}
	html, text, err := message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{Subject: subject, HTML: html, Text: text}}, nil
}
