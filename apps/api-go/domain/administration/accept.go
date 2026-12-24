package administration

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/settings"
	"app/support/stateful"
)

// AcceptInvitation accepts an invitation from its link (`v1.invitations.accept`) and
// signs the person in. Someone new makes their account with a name and password; an
// address with an account must be signed in as it. An organization's invitation makes
// the person a member with the roles offered and mails a welcome; a super
// administrator's makes them one.
func AcceptInvitation(r *web.Request) *web.Response {
	fields := authentication.Fields(r)
	invalid := &api.Invalid{}
	name := optionalText(fields, invalid, "name", "name", 0, 255)
	password := optionalText(fields, invalid, "password", "password", 8, 0)
	if value := fields["password"]; value != nil && !same(value, fields["password_confirmation"]) {
		invalid.Add("password", "The password field confirmation does not match.")
	}
	if invalid.Any() {
		return invalid.Response()
	}

	current := authentication.Current(r)
	var person *authentication.User
	var welcome *Welcome
	err := db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[invitationRow](ctx, `select `+invitationColumns+` from `+invitationSource+`
			where invitation.token_hash = ? limit 1 for update of invitation`, tokenHash(r.PathValue("token")))
		if err != nil {
			return err
		}
		active, err := stillActive(ctx, rows)
		if err != nil {
			return err
		}
		// On a billing account's address an invitation is accepted only into that
		// account's organizations (spec 036, FR-020); it stays pending for the right
		// address. Elsewhere nothing more is looked up, so every answer is as before.
		if branding.AddressOf(ctx) != nil {
			if active == nil {
				return refusal{api.Message(http.StatusNotFound, "Invitation not found or no longer active.")}
			}
			reached := false
			if active.OrganizationID != nil {
				account, err := db.Select[*int64](ctx, `select billing_account_id from public.organizations where id = ? and deleted_at is null`, *active.OrganizationID)
				if err != nil {
					return err
				}
				reached = len(account) > 0 && branding.Reaches(ctx, account[0])
			}
			if !reached {
				return refusal{branding.Refused()}
			}
		}
		if active == nil {
			return refuse("token", "This invitation is not active.")
		}
		invitation := *active
		now := date.Now(ctx).UTC().Truncate(time.Second)

		if person, err = (authentication.Users{}).FindForLogin(ctx, invitation.Email); err != nil {
			return err
		}
		switch {
		case person == nil && current != nil:
			return refuse("email", "Sign out before creating an account for this invitation.")
		case person == nil:
			if name == nil || password == nil {
				both := &api.Invalid{}
				both.Add("name", "Name is required to create your account.")
				both.Add("password", "Password is required to create your account.")

				return refusal{both.Response()}
			}
			hashed, err := authentication.HashPassword(ctx, *password)
			if err != nil {
				return err
			}
			// Following the emailed link proves the address.
			if _, err := db.Exec(ctx, `insert into public.users (name, email, password, email_verified_at, created_at, updated_at)
				values (?, ?, ?, ?, ?, ?)`, *name, invitation.Email, hashed, now, now, now); err != nil {
				return err
			}
			if person, err = (authentication.Users{}).FindForLogin(ctx, invitation.Email); err != nil {
				return err
			}
		case current == nil || person.Email != strings.ToLower(current.Email):
			return refuse("email", "Sign in with the invited email address before accepting this invitation.")
		case person.EmailVerifiedAt == nil:
			if _, err := db.Exec(ctx, `update public.users set email_verified_at = ?, updated_at = ? where id = ?`, now, now, person.ID); err != nil {
				return err
			}
		}

		if invitation.GrantsSuperAdmin {
			if err := promote(ctx, person, invitation, now); err != nil {
				return err
			}
		} else {
			if welcome, err = join(ctx, person, invitation, now); err != nil {
				return err
			}
		}

		if _, err := db.Exec(ctx, `update public.organization_invitations set accepted_at = ?, updated_at = ? where id = ?`, now, now, invitation.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{
			Action: "organization.invitation.accepted", Organization: invitation.OrganizationID, Actor: &person.ID,
			Subject: &audit.Subject{Type: php.OrganizationInvitation, ID: invitation.ID, UUID: invitation.UUID, Name: invitation.Email},
			Details: map[string]any{"email": invitation.Email},
		}); err != nil {
			return err
		}
		// The welcome goes as the acceptance is kept; a mail that cannot go keeps nothing.
		if welcome != nil {
			return notification.Send(ctx, *welcome, notification.Routes{"mail": mail.Address{Email: person.Email}})
		}

		return nil
	})
	if err != nil {
		return answered(err)
	}

	if err := authentication.SignInAs(r, person); err != nil {
		return web.Fail(err)
	}
	// As any sign-in: a session started on a custom domain works only there.
	if stateful.Is(r.Context()) {
		authentication.BindSession(r)
	}
	if person, err = (authentication.Users{}).FindForLogin(r, person.Email); err != nil {
		return web.Fail(err)
	}

	return authentication.Account(r, person)
}

// stillActive is the first row when it is active (OrganizationInvitationManager::isActive).
func stillActive(ctx context.Context, rows []invitationRow) (*invitationRow, error) {
	if len(rows) == 0 || !rows[0].pending(date.Now(ctx).UTC()) {
		return nil, nil
	}
	if rows[0].GrantsSuperAdmin {
		backed, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users where id = ? and is_super_admin)`, rows[0].InvitedByID)
		if err != nil || !backed {
			return nil, err
		}
	}

	return &rows[0], nil
}

// promote is SuperAdministrators::promote, from an invitation.
func promote(ctx context.Context, person *authentication.User, invitation invitationRow, now time.Time) error {
	already, err := db.SelectOne[bool](ctx, `select is_super_admin from public.users where id = ? for update`, person.ID)
	if err != nil || already {
		return err
	}
	if _, err := db.Exec(ctx, `update public.users set is_super_admin = true, updated_at = ? where id = ?`, now, person.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{
		Action: "user.super_admin_granted", Actor: invitation.InvitedByID,
		Details: map[string]any{"user_id": person.ID, "email": person.Email, "invitation_uuid": invitation.UUID},
	})
}

// join makes the person a member of the invitation's organization with the roles it
// offers, and writes their welcome.
func join(ctx context.Context, person *authentication.User, invitation invitationRow, now time.Time) (*Welcome, error) {
	organization, err := organizations.ByID(ctx, *invitation.OrganizationID)
	if err != nil {
		return nil, err
	}
	if organization == nil {
		return nil, errors.New("the invitation's organization is gone")
	}
	member, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organization_user where organization_id = ? and user_id = ?)`, organization.ID, person.ID)
	if err != nil {
		return nil, err
	}
	if member {
		return nil, refuse("token", "This user already belongs to the organization.")
	}
	_, asked := invitation.roleIDs()
	var unique []int64
	for _, id := range asked {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	roles, err := rolesFor(ctx, organization.ID, unique)
	if err != nil {
		return nil, err
	}

	if _, err := db.Exec(ctx, `insert into public.organization_user (organization_id, user_id) values (?, ?)`, organization.ID, person.ID); err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `delete from public.model_has_roles where model_type = ? and model_id = ? and organization_id = ?`, php.User, person.ID, organization.ID); err != nil {
		return nil, err
	}
	for _, role := range roles {
		if _, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id) values (?, ?, ?, ?)`,
			role.ID, php.User, person.ID, organization.ID); err != nil {
			return nil, err
		}
	}

	held, err := authorization.HeldBy(ctx, person.ID)
	if err != nil {
		return nil, err
	}
	deployment := settings.From(ctx)
	portal, err := branding.MainURL(ctx, organization.BillingAccountID)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(deployment.Portal, "/")
	if portal != nil {
		base = *portal
	}
	brand, err := branding.MailBrand(ctx, organization.ID)
	if err != nil {
		return nil, err
	}
	welcome := WelcomeMail(base, mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: now.Year(), Brand: brand},
		person.Name, organization.Name, organization.UUID, held[organization.ID])

	welcome.From = branding.MailSender(ctx, brand)

	return &welcome, nil
}

// Welcome is OrganizationWelcomeNotification: what the person can do in the
// organization, by what they hold, in its brand when one is in effect (App.Brand, and
// From with the brand's name).
type Welcome struct {
	Message mailmessage.Message
	App     mailmessage.App
	From    mail.Address
}

// WelcomeMail writes the welcome to an organization for someone who holds the
// permissions named.
func WelcomeMail(portal string, app mailmessage.App, person, organization, uuid string, held map[string]bool) Welcome {
	can := func(permission string) bool { return held[permission] }
	lines := []string{"You are now a member of " + organization + ". Your role decides what you can do there; here is where to start."}
	add := func(when bool, line string) {
		if when {
			lines = append(lines, line)
		}
	}
	add(can(authorization.DeviceView), "**Follow your devices.** **Devices** shows live readings, history and meter consumption by hour, day or month. Stale and invalid readings are marked, never shown as good data.")
	add(can(authorization.DashboardCreate), "**Build dashboards.** Pick the readings you care about and add a suggested panel: charts, gauges, maps, consumption bars or device controls. Share a dashboard with people or roles, or show it full screen on a wall display.")
	add(!can(authorization.DashboardCreate) && can(authorization.DashboardView), "**Open dashboards.** **Dashboards** lists the ones your team has shared with you.")
	add(can(authorization.DeviceManage), "**Respond to alerts.** The **Alerts** inbox shows what needs attention. Acknowledge, assign and comment so your team knows who is on it.")
	add(!can(authorization.DeviceManage) && can(authorization.DeviceView), "**Keep an eye on alerts.** The **Alerts** inbox shows active conditions and their history.")
	add(can(authorization.DeviceCommand), "**Control devices.** Use switches, sliders and set points on a device's Control tab or on a dashboard. A command counts as done only when the device reports the new value, and every command is recorded.")
	add(can(authorization.DeviceManage), "**Connect devices.** Describe a device type once in **Device profiles**, then add devices with the guided setup or onboard what **Discovery** finds when a gateway connects. **Integrations** gives your own systems scoped access to the data.")
	add(can(WorkflowManage), "**Automate.** Build automations in the visual editor under **Automations** and test them on simulated readings before they go live.")
	add(can(UserCreate), "**Invite your team.** Add colleagues and give them roles in **Settings → Members**.")
	lines = append(lines, "**Get help.** Every page has a step-by-step guide behind its **Help** button, and **Support** takes bug reports and feature requests. Choose which alerts reach your inbox and your phone in **My notifications** in your user menu.")

	return Welcome{App: app, Message: mailmessage.Message{
		Subject:    "Welcome to " + organization + " on " + branding.MailProduct(app.Brand, "IoT OS"),
		Greeting:   "Welcome, " + person,
		Intro:      lines,
		ActionText: "Open " + organization,
		ActionURL:  portal + "/organizations/" + uuid + "/home",
		Outro:      []string{"You receive this because you accepted an invitation to " + organization + "."},
	}}
}

// Messages renders the mail.
func (n Welcome) Messages(_ context.Context, _ notification.Routes) (notification.Messages, error) {
	html, text, err := n.Message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{From: n.From, Subject: n.Message.Subject, HTML: html, Text: text}}, nil
}

// optionalText is `nullable|string|min|max`: nil when left out or blank.
func optionalText(fields map[string]any, invalid *api.Invalid, key, label string, least, most int) *string {
	value := fields[key]
	if value == nil {
		return nil
	}
	text, isText := value.(string)
	if !isText {
		invalid.Add(key, "The "+label+" field must be a string.")

		return nil
	}
	if least > 0 && authentication.Size(value) < least {
		invalid.Add(key, "The "+label+" field must be at least "+strconv.Itoa(least)+" characters.")
	}
	if most > 0 && authentication.Size(value) > most {
		invalid.Add(key, "The "+label+" field must not be greater than "+strconv.Itoa(most)+" characters.")
	}

	return &text
}

// same is Laravel's `confirmed`: the confirmation is the same value, strictly.
func same(value, confirmation any) bool {
	return reflect.DeepEqual(value, confirmation)
}
