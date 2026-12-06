package administration

import (
	"context"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
)

// PublicInvitation is what the accept page shows before anyone signs in
// (PublicOrganizationInvitationController::show).
type PublicInvitation struct {
	GrantsSuperAdmin bool                `json:"grants_super_admin"`
	Organization     *PublicOrganization `json:"organization"`
	Email            string              `json:"email"`
	ExpiresAt        string              `json:"expires_at"`
	// AcceptanceMode is `sign_in` for an address with an account, else `create_account`.
	AcceptanceMode string `json:"acceptance_mode"`
}

// PublicOrganization is the organization an invitation leads into.
type PublicOrganization struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// ShowInvitation answers the link in an invitation mail (`v1.invitations.show`): who it
// is for and where it leads, while it is still active.
func ShowInvitation(r *web.Request) *web.Response {
	invitation, err := activeInvitation(r, r.PathValue("token"))
	if err != nil {
		return web.Fail(err)
	}
	if invitation == nil {
		return api.Message(http.StatusNotFound, "Invitation not found or no longer active.")
	}
	shown := PublicInvitation{GrantsSuperAdmin: invitation.GrantsSuperAdmin, Email: invitation.Email,
		ExpiresAt: api.Stamp(invitation.ExpiresAt), AcceptanceMode: "create_account"}
	if invitation.OrganizationID != nil {
		organization, err := db.Select[PublicOrganization](r, `select uuid::text as uuid, name from public.organizations where id = ?`, *invitation.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		if len(organization) == 1 {
			shown.Organization = &organization[0]
		}
	}
	account, err := db.SelectOne[bool](r, `select exists (select 1 from public.users where email = ?)`, invitation.Email)
	if err != nil {
		return web.Fail(err)
	}
	if account {
		shown.AcceptanceMode = "sign_in"
	}

	return web.JSON(map[string]any{"data": shown})
}

// activeInvitation is OrganizationInvitationManager::findPending: the invitation the
// token opens while it is pending, and for a super-administrator invitation while the
// person who sent it is still one. Nil when there is none.
func activeInvitation(ctx context.Context, token string) (*invitationRow, error) {
	rows, err := db.Select[invitationRow](ctx, `select `+invitationColumns+` from `+invitationSource+` where invitation.token_hash = ? limit 1`, tokenHash(token))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	invitation := rows[0]
	if !invitation.pending(date.Now(ctx).UTC()) {
		return nil, nil
	}
	if invitation.GrantsSuperAdmin {
		backed, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users where id = ? and is_super_admin)`, invitation.InvitedByID)
		if err != nil || !backed {
			return nil, err
		}
	}

	return &invitation, nil
}
