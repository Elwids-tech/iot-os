package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// An organization's agent access settings and its connections, and a person's own
// (AgentAccessController and ConnectionController in apps/api/app/Domain/Agents/Http).

// noConnection is firstOrFail's answer for a connection that is not there.
const noConnection = `No query results for model [App\Domain\Agents\Models\AgentConnection].`

// canManage is AgentAccess::canManage: platform staff who manage organizations, or a
// member who may update this one.
func canManage(ctx context.Context, user *authentication.User, organization int64) (bool, error) {
	member, err := memberOf(ctx, user)
	if err != nil || member.ManageOrganizations {
		return member.ManageOrganizations, err
	}
	belongs, err := db.Select[int](ctx, `select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, user.ID, organization)
	if err != nil || len(belongs) == 0 {
		return false, err
	}

	return member.Held.In(organization, administration.OrganizationUpdate), nil
}

type switches struct {
	AgentAccessEnabled        bool
	PartnerConnectionsEnabled bool
}

func switchesOf(ctx context.Context, organization int64) (switches, error) {
	return db.SelectOne[switches](ctx, `select agent_access_enabled, partner_connections_enabled from public.organizations where id = ?`, organization)
}

// settingsOf is the organization's agent access as the page shows it.
func settingsOf(ctx context.Context, user *authentication.User, organization int64) (map[string]any, error) {
	on, err := switchesOf(ctx, organization)
	if err != nil {
		return nil, err
	}
	manages, err := canManage(ctx, user, organization)
	if err != nil {
		return nil, err
	}
	deployment := settings.From(ctx)

	return map[string]any{
		"enabled":             on.AgentAccessEnabled,
		"agents_available":    deployment.Agents,
		"can_manage":          manages,
		"connector_url":       resource(ctx),
		"partner_connections": map[string]bool{"available": deployment.Partners, "enabled": on.PartnerConnectionsEnabled},
	}, nil
}

// AccessShow answers `GET /v1/organizations/{organization}/agent-access`
// (`agentAccess.show`).
func AccessShow(r *web.Request) *web.Response {
	shown, err := settingsOf(r.Context(), authentication.Current(r), access.In(r.Context()).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}

// AccessUpdate answers `PUT /v1/organizations/{organization}/agent-access`
// (`agentAccess.update`): an administrator switches agents, partner applications or
// both, each change recorded.
func AccessUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	user, in := authentication.Current(r), access.In(ctx)
	manages, err := canManage(ctx, user, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if !manages {
		return api.Message(http.StatusForbidden, "")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"enabled", "required_without:partner_connections_enabled|boolean"},
		{"partner_connections_enabled", "sometimes|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	deployment := settings.From(ctx)
	if value, given := fields.Get("enabled"); given {
		if !deployment.Agents {
			return api.Message(http.StatusUnprocessableEntity, "Agent access is not available on this platform.")
		}
		if err := setSwitch(ctx, user, in, "agent_access", "agents", truthy(value)); err != nil {
			return web.Fail(err)
		}
	}
	if value, given := fields.Get("partner_connections_enabled"); given {
		if !deployment.Partners {
			return api.Message(http.StatusUnprocessableEntity, "Partner connections are not available on this platform.")
		}
		if err := setSwitch(ctx, user, in, "partner_connections", "partners", truthy(value)); err != nil {
			return web.Fail(err)
		}
	}

	return AccessShow(r)
}

// truthy is a value the `boolean` rule accepted, as PHP casts it.
func truthy(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return value
	case php.Int:
		return value == 1
	case string:
		return value == "1"
	}

	return false
}

// setSwitch is AgentAccess::setEnabled and setPartnersEnabled: nothing happens when
// the switch already stands so.
func setSwitch(ctx context.Context, user *authentication.User, in *access.Context, column, action string, enabled bool) error {
	now := date.Now(ctx).UTC().Format(time.DateTime)
	changed, err := db.Exec(ctx, `update public.organizations set `+column+`_enabled = ?, `+column+`_changed_at = ?, updated_at = ?
		where id = ? and `+column+`_enabled is distinct from ?`, enabled, now, now, in.OrganizationID, enabled)
	if err != nil {
		return err
	}
	if count, err := changed.RowsAffected(); err != nil || count == 0 {
		return err
	}
	event := action + ".access_disabled"
	if enabled {
		event = action + ".access_enabled"
	}

	return audit.Record(ctx, audit.Entry{Action: event, Organization: &in.OrganizationID, Actor: &user.ID, SubjectUUID: in.OrganizationUUID})
}

// connection is an agent_connections row with what it is shown with.
type connection struct {
	ID                        int64
	UUID                      string
	UserID                    int64
	OrganizationID            int64
	OauthClientID             string
	AccessLevel               string
	CreatedAt                 time.Time
	LastUsedAt                *time.Time
	ExpiresAt                 time.Time
	RevokedAt                 *time.Time
	RevokedReason             *string
	ClientName                *string
	RedirectURIs              *string `db:"redirect_uris"`
	OrganizationUUID          string
	OrganizationName          string
	AgentAccessEnabled        bool
	PartnerConnectionsEnabled bool
	ApplicationUUID           *string
	ApplicationName           *string
	ApplicationRevokedAt      *time.Time
	PersonName                string
	PersonEmail               string
}

const connectionColumns = `select c.id, c.uuid::text as uuid, c.user_id, c.organization_id, c.oauth_client_id::text as oauth_client_id, c.access_level,
	c.created_at, c.last_used_at, c.expires_at, c.revoked_at, c.revoked_reason,
	client.name as client_name, client.redirect_uris::text as redirect_uris,
	o.uuid::text as organization_uuid, o.name as organization_name, o.agent_access_enabled, o.partner_connections_enabled,
	a.uuid::text as application_uuid, a.name as application_name, a.revoked_at as application_revoked_at,
	person.name as person_name, person.email as person_email
	from public.agent_connections c
	join public.organizations o on o.id = c.organization_id
	join public.users person on person.id = c.user_id
	left join public.oauth_clients client on client.id = c.oauth_client_id
	left join public.integration_applications a on a.id = c.integration_application_id `

// present is ConnectionController::present.
func present(ctx context.Context, c connection) map[string]any {
	name := "Unknown agent"
	if c.ClientName != nil {
		name = *c.ClientName
	}
	host := ""
	if c.RedirectURIs != nil {
		var registered []string
		if json.Unmarshal([]byte(*c.RedirectURIs), &registered) == nil && len(registered) > 0 {
			if parsed, err := url.Parse(registered[0]); err == nil {
				host = parsed.Hostname()
			}
		}
	}
	var application any
	if c.ApplicationUUID != nil {
		application = map[string]string{"uuid": *c.ApplicationUUID, "name": *c.ApplicationName}
	}

	return map[string]any{
		"uuid":           c.UUID,
		"agent":          map[string]string{"name": name, "redirect_host": host},
		"organization":   map[string]string{"uuid": c.OrganizationUUID, "name": c.OrganizationName},
		"access_level":   c.AccessLevel,
		"application":    application,
		"created_at":     api.Time(c.CreatedAt),
		"last_used_at":   api.TimeOrNull(c.LastUsedAt),
		"expires_at":     api.Time(c.ExpiresAt),
		"state":          stateOf(ctx, c),
		"revoked_reason": c.RevokedReason,
	}
}

// stateOf is ConnectionController::state.
func stateOf(ctx context.Context, c connection) string {
	deployment := settings.From(ctx)
	switch {
	case c.RevokedAt != nil:
		return "revoked"
	case !c.ExpiresAt.After(date.Now(ctx)):
		return "expired"
	case c.ApplicationUUID != nil && (c.ApplicationRevokedAt != nil || !deployment.Partners || !c.PartnerConnectionsEnabled):
		return "unavailable"
	case c.ApplicationUUID == nil && (!deployment.Agents || !c.AgentAccessEnabled):
		return "unavailable"
	}

	return "active"
}

// ConnectionIndex answers `GET /v1/organizations/{organization}/agent-connections`
// (`connection.index`): the organization's latest connections, for an administrator.
func ConnectionIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	manages, err := canManage(ctx, authentication.Current(r), in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if !manages {
		return api.Message(http.StatusForbidden, "")
	}
	found, err := db.Select[connection](ctx, connectionColumns+`where c.organization_id = ? order by c.id desc limit 200`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, 0, len(found))
	for _, c := range found {
		row := present(ctx, c)
		row["user"] = map[string]any{"id": c.UserID, "name": c.PersonName, "email": c.PersonEmail}
		shown = append(shown, row)
	}

	return web.JSON(map[string]any{"data": shown})
}

// ConnectionMine answers `GET /v1/me/agent-connections` (`connection.mine`).
func ConnectionMine(r *web.Request) *web.Response {
	ctx := r.Context()
	found, err := db.Select[connection](ctx, connectionColumns+`where c.user_id = ? order by c.id desc limit 100`, authentication.Current(r).ID)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, 0, len(found))
	for _, c := range found {
		shown = append(shown, present(ctx, c))
	}

	return web.JSON(map[string]any{"data": shown})
}

// revokeConnection is AgentConnection::revoke: the connection ends, if it had not, and
// every token the person holds for its client is revoked either way.
func revokeConnection(ctx context.Context, c connection, reason string, by int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Format(time.DateTime)
		if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = ?, revoked_by_user_id = ?, updated_at = ?
			where id = ? and revoked_at is null`, now, reason, by, now, c.ID); err != nil {
			return err
		}

		return revokeTokens(ctx, c.UserID, c.OauthClientID)
	})
}

// ConnectionDisconnect answers `DELETE .../agent-connections/{connection}`
// (`connection.disconnect`): an administrator ends a connection in the organization.
func ConnectionDisconnect(r *web.Request) *web.Response {
	ctx := r.Context()
	user, in := authentication.Current(r), access.In(ctx)
	manages, err := canManage(ctx, user, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if !manages {
		return api.Message(http.StatusForbidden, "")
	}
	found, err := db.Select[connection](ctx, connectionColumns+`where c.uuid::text = ? and c.organization_id = ? limit 1`, r.PathValue("connection"), in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConnection)
	}
	if found[0].RevokedAt == nil {
		err := db.Transaction(ctx, func(ctx context.Context) error {
			if err := revokeConnection(ctx, found[0], "administrator", user.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{Action: "agents.connection_revoked", Organization: &in.OrganizationID, Actor: &user.ID,
				SubjectUUID: found[0].UUID, Details: map[string]any{"user_id": found[0].UserID}})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return web.NoContent()
}

// ConnectionDisconnectMine answers `DELETE /v1/me/agent-connections/{connection}`
// (`connection.disconnectMine`): the person ends one of their own connections.
func ConnectionDisconnectMine(r *web.Request) *web.Response {
	ctx := r.Context()
	user := authentication.Current(r)
	found, err := db.Select[connection](ctx, connectionColumns+`where c.uuid::text = ? and c.user_id = ? limit 1`, r.PathValue("connection"), user.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConnection)
	}
	if err := revokeConnection(ctx, found[0], "person", user.ID); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// activityPage is how many tool calls a page of a connection's activity holds.
const activityPage = 50

// ConnectionActivity answers `GET .../agent-connections/{connection}/activity`
// (`connection.activity`): the tool calls made through a connection, newest first, for
// the person who made it or an administrator.
func ConnectionActivity(r *web.Request) *web.Response {
	ctx := r.Context()
	user, in := authentication.Current(r), access.In(ctx)
	found, err := db.Select[connection](ctx, connectionColumns+`where c.uuid::text = ? and c.organization_id = ? limit 1`, r.PathValue("connection"), in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConnection)
	}
	if found[0].UserID != user.ID {
		manages, err := canManage(ctx, user, in.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		if !manages {
			return api.Message(http.StatusNotFound, "")
		}
	}

	page := api.PageNumber(r)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.agent_activity where agent_connection_id = ?`, found[0].ID)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		Tool       string
		Outcome    string
		Reason     *string
		Targets    *string
		DurationMs *int64
		CreatedAt  time.Time
	}](ctx, `select tool, outcome, reason, targets::text as targets, duration_ms, created_at from public.agent_activity
		where agent_connection_id = ? order by id desc limit ? offset ?`, found[0].ID, activityPage, (page-1)*activityPage)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		var targets any = []any{}
		if row.Targets != nil {
			if decoded, ok := php.Decode([]byte(*row.Targets)); ok && decoded != nil {
				targets = json.RawMessage(php.EncodeStored(decoded, false))
			}
		}
		shown = append(shown, map[string]any{"tool": row.Tool, "outcome": row.Outcome, "reason": row.Reason, "targets": targets,
			"duration_ms": row.DurationMs, "created_at": api.Time(row.CreatedAt)})
	}
	last := max((total+activityPage-1)/activityPage, 1)

	return web.JSON(map[string]any{"data": shown, "meta": map[string]int{"current_page": page, "last_page": last, "total": total}})
}
