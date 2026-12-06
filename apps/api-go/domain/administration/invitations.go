package administration

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/php"
)

// InvitationResource is OrganizationInvitationResource as the invitation list writes it:
// the roles offered (those that still exist), who sent it, and whether the person could
// resend or revoke it without handing out access they lack.
type InvitationResource struct {
	UUID             string                  `json:"uuid"`
	Email            string                  `json:"email"`
	RoleIDs          any                     `json:"role_ids"`
	Roles            []InvitationRole        `json:"roles"`
	GrantsSuperAdmin bool                    `json:"grants_super_admin"`
	Organization     *InvitationOrganization `json:"organization,omitempty"`
	InvitedBy        *InvitedBy              `json:"invited_by"`
	Manageable       bool                    `json:"manageable"`
	ExpiresAt        string                  `json:"expires_at"`
	AcceptedAt       *string                 `json:"accepted_at"`
	RevokedAt        *string                 `json:"revoked_at"`
	Status           string                  `json:"status"`
}

// InvitationRole is a role an invitation offers.
type InvitationRole struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
}

// InvitationOrganization is the organization an invitation is to, written where the PHP
// application has loaded it.
type InvitationOrganization struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// InvitedBy is the person who sent an invitation.
type InvitedBy struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// invitationRow is a row of `organization_invitations`.
type invitationRow struct {
	ID               int64
	UUID             string
	OrganizationID   *int64
	Email            string
	OfferedRoles     string
	GrantsSuperAdmin bool
	InvitedByID      *int64
	InvitedByName    *string
	ExpiresAt        time.Time
	AcceptedAt       *time.Time
	RevokedAt        *time.Time
}

const invitationColumns = `invitation.id, invitation.uuid::text as uuid, invitation.organization_id, invitation.email,
	invitation.role_ids::text as offered_roles, invitation.grants_super_admin, inviter.id as invited_by_id, inviter.name as invited_by_name,
	invitation.expires_at, invitation.accepted_at, invitation.revoked_at`

const invitationSource = `public.organization_invitations invitation left join public.users inviter on inviter.id = invitation.invited_by_user_id`

// pending is OrganizationInvitation::isPending.
func (row invitationRow) pending(now time.Time) bool {
	return row.AcceptedAt == nil && row.RevokedAt == nil && row.ExpiresAt.After(now)
}

// roleIDs is the stored list as the PHP application's `array` cast reads it, with the
// whole numbers among it.
func (row invitationRow) roleIDs() (any, []int64) {
	var listed any
	if err := json.Unmarshal([]byte(row.OfferedRoles), &listed); err != nil {
		return nil, nil
	}
	var ids []int64
	if values, isList := listed.([]any); isList {
		for _, value := range values {
			if id, isInteger := integerOf(value); isInteger {
				ids = append(ids, id)
			}
		}
	}

	return listed, ids
}

// Invitations lists an organization's open invitations (`v1.organizations.invitations.index`):
// pending ones, or with `status=expired` those that may be sent again, the newest first.
func Invitations(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	_, actor, refused := roleActor(r, *organization, UserViewAny)
	if refused != nil {
		return refused
	}
	status := "pending"
	if value, asked := api.Query(r)["status"]; asked {
		text, isText := value.(string)
		if !isText || (text != "pending" && text != "expired") {
			return api.Refused("status", "The selected status is invalid.")
		}
		status = text
	}
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	now := date.Now(r).UTC()
	comparison := `>`
	if status == "expired" {
		comparison = `<=`
	}
	where := ` where invitation.organization_id = ? and invitation.accepted_at is null and invitation.revoked_at is null
		and invitation.expires_at ` + comparison + ` ?`
	total, err := db.SelectOne[int](r, `select count(*) from public.organization_invitations invitation`+where, organization.ID, now)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[invitationRow](r, `select `+invitationColumns+` from `+invitationSource+where+`
		order by invitation.created_at desc, invitation.id desc limit ? offset ?`, organization.ID, now, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	may, err := grantable(r, actor, *organization)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := invitationResources(r, rows, nonNil(may), now)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// invitationResources writes invitations with the roles they offer, by id.
func invitationResources(ctx context.Context, rows []invitationRow, may []string, now time.Time) ([]InvitationResource, error) {
	var wanted []int64
	for _, row := range rows {
		_, ids := row.roleIDs()
		for _, id := range ids {
			if !slices.Contains(wanted, id) {
				wanted = append(wanted, id)
			}
		}
	}
	type offered struct {
		role        InvitationRole
		permissions []string
	}
	var roles []offered
	if len(wanted) > 0 {
		found, err := db.Select[InvitationRole](ctx, `select id, display_name from public.roles where id in (?) order by id`, db.In(wanted))
		if err != nil {
			return nil, err
		}
		for _, role := range found {
			permissions, err := rolePermissionNames(ctx, role.ID)
			if err != nil {
				return nil, err
			}
			roles = append(roles, offered{role, permissions})
		}
	}

	resources := make([]InvitationResource, len(rows))
	for i, row := range rows {
		listed, ids := row.roleIDs()
		resource := InvitationResource{UUID: row.UUID, Email: row.Email, RoleIDs: listed, Roles: []InvitationRole{}, GrantsSuperAdmin: row.GrantsSuperAdmin,
			Manageable: true, ExpiresAt: api.Stamp(row.ExpiresAt), AcceptedAt: api.StampOrNull(row.AcceptedAt), RevokedAt: api.StampOrNull(row.RevokedAt)}
		for _, role := range roles {
			if slices.Contains(ids, role.role.ID) {
				resource.Roles = append(resource.Roles, role.role)
				resource.Manageable = resource.Manageable && covers(may, role.permissions)
			}
		}
		if row.InvitedByID != nil {
			resource.InvitedBy = &InvitedBy{ID: *row.InvitedByID, Name: *row.InvitedByName}
		}
		switch {
		case row.AcceptedAt != nil:
			resource.Status = "accepted"
		case row.RevokedAt != nil:
			resource.Status = "revoked"
		case !row.ExpiresAt.After(now):
			resource.Status = "expired"
		default:
			resource.Status = "pending"
		}
		resources[i] = resource
	}

	return resources, nil
}

// boundInvitation is the invitation the path names, as the route binds it by UUID.
func boundInvitation(r *web.Request) (*invitationRow, *web.Response) {
	named := r.PathValue("invitation")
	rows, err := db.Select[invitationRow](r, `select `+invitationColumns+` from `+invitationSource+` where invitation.uuid = ?::uuid`, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(rows) == 0 {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.OrganizationInvitation+"] "+named))
	}

	return &rows[0], nil
}

// RevokeInvitation withdraws an open invitation (`v1.organizations.invitations.destroy`)
// that the person could have sent: its link stops working.
func RevokeInvitation(r *web.Request) *web.Response {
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

	return revoke(r, user, actor, invitation)
}

// revoke is OrganizationInvitationManager::revoke: a pending invitation, whose roles the
// person could hand out (a super administrator's has none to check), stops working.
func revoke(r *web.Request, user *authentication.User, actor organizations.Member, invitation *invitationRow) *web.Response {
	if !invitation.pending(date.Now(r).UTC()) {
		return api.Refused("invitation", "Only pending invitations can be revoked.")
	}
	if !invitation.GrantsSuperAdmin && invitation.OrganizationID != nil {
		organization, err := organizations.ByID(r, *invitation.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		if organization != nil {
			if err := ensureRoles(r, actor, *organization, invitation, "invitation"); err != nil {
				return answered(err)
			}
		}
	}

	err := db.Transaction(r, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.organization_invitations set revoked_at = ?, updated_at = ? where id = ?`, now, now, invitation.ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.invitation.revoked", Organization: invitation.OrganizationID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.OrganizationInvitation, ID: invitation.ID, UUID: invitation.UUID, Name: invitation.Email},
			Details: map[string]any{"email": invitation.Email},
		})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// ensureRoles is OrganizationGrants::ensureRoles for the roles an invitation offers: the
// first the person could not grant refuses it.
func ensureRoles(ctx context.Context, actor organizations.Member, organization organizations.Organization, invitation *invitationRow, field string) error {
	_, ids := invitation.roleIDs()
	if len(ids) == 0 {
		return nil
	}
	roles, err := db.Select[InvitationRole](ctx, `select id, display_name from public.roles where organization_id = ? and id in (?) order by id`,
		organization.ID, db.In(ids))
	if err != nil {
		return err
	}
	may, err := grantable(ctx, actor, organization)
	if err != nil {
		return err
	}
	for _, role := range roles {
		permissions, err := rolePermissionNames(ctx, role.ID)
		if err != nil {
			return err
		}
		if !covers(may, permissions) {
			return refuse(field, role.DisplayName+" includes permissions you cannot grant.")
		}
	}

	return nil
}
