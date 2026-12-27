package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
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
	"app/support/platformsettings"
	"app/support/rules"
)

// An organization's agent access settings and its connections, and a person's own
// (AgentAccessController and ConnectionController).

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
	deployment := platformsettings.Effective(ctx)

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
	deployment := platformsettings.Effective(ctx)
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

// CanManage is whether the person may update the organization, by which its switches for
// agents and for the assistant are changed.
func CanManage(ctx context.Context, user *authentication.User, organization int64) (bool, error) {
	return canManage(ctx, user, organization)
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
	ID             int64
	UUID           string
	UserID         int64
	OrganizationID int64
	OauthClientID  string
	AccessLevel    string
	Reach          string
	// here: a connection across organizations shown in one of them (spec 044).
	here                      bool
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

// A connection across organizations (spec 044) has no organization: its columns read
// as zero, and its reach says so.
const connectionColumns = `select c.id, c.uuid::text as uuid, c.user_id, coalesce(c.organization_id, 0) as organization_id,
	c.oauth_client_id::text as oauth_client_id, c.access_level, c.reach,
	c.created_at, c.last_used_at, c.expires_at, c.revoked_at, c.revoked_reason,
	client.name as client_name, client.redirect_uris::text as redirect_uris,
	coalesce(o.uuid::text, '') as organization_uuid, coalesce(o.name, '') as organization_name,
	coalesce(o.agent_access_enabled, true) as agent_access_enabled, coalesce(o.partner_connections_enabled, false) as partner_connections_enabled,
	a.uuid::text as application_uuid, a.name as application_name, a.revoked_at as application_revoked_at,
	person.name as person_name, person.email as person_email
	from public.agent_connections c
	left join public.organizations o on o.id = c.organization_id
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

	var organization any
	if c.Reach == reachOrganization || c.here {
		organization = map[string]string{"uuid": c.OrganizationUUID, "name": c.OrganizationName}
	}

	return map[string]any{
		"uuid":           c.UUID,
		"agent":          map[string]string{"name": name, "redirect_host": host},
		"reach":          c.Reach,
		"organization":   organization,
		"stopped_in":     []map[string]string{},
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
	deployment := platformsettings.Effective(ctx)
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
	found, err := db.Select[connection](ctx, connectionColumns+`where `+concerns+` order by c.id desc limit 200`,
		in.OrganizationID, in.OrganizationID, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	found, err = here(ctx, found, in)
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
	stops, err := stopsOf(ctx, found)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, 0, len(found))
	for _, c := range found {
		row := present(ctx, c)
		if stopped := stops[c.ID]; len(stopped) > 0 {
			row["stopped_in"] = stopped
		}
		shown = append(shown, row)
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
	found, err := findHere(ctx, r.PathValue("connection"), in)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConnection)
	}
	if found[0].RevokedAt == nil {
		err := db.Transaction(ctx, func(ctx context.Context) error {
			// A connection across organizations stops here only (spec 044).
			if found[0].Reach != reachOrganization {
				if _, err := db.Exec(ctx, `insert into public.agent_connection_stops (agent_connection_id, organization_id, stopped_by_user_id, created_at)
					values (?, ?, ?, ?) on conflict (agent_connection_id, organization_id) do nothing`,
					found[0].ID, in.OrganizationID, user.ID, date.Now(ctx).UTC().Format(time.DateTime)); err != nil {
					return err
				}

				return audit.Record(ctx, audit.Entry{Action: "agents.connection_revoked", Organization: &in.OrganizationID, Actor: &user.ID,
					SubjectUUID: found[0].UUID, Details: map[string]any{"user_id": found[0].UserID, "stopped_here_only": true}})
			}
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
	found, err := findHere(ctx, r.PathValue("connection"), in)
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

	return activityPageOf(r, found[0].ID, &in.OrganizationID)
}

// ConnectionActivityMine answers `GET /v1/me/agent-connections/{connection}/activity`
// (`connection.activityMine`, spec 044): the person's own connection's calls in every
// organization, each naming its organization.
func ConnectionActivityMine(r *web.Request) *web.Response {
	ctx := r.Context()
	found, err := db.Select[connection](ctx, connectionColumns+`where c.uuid::text = ? and c.user_id = ? limit 1`, r.PathValue("connection"), authentication.Current(r).ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, noConnection)
	}

	return activityPageOf(r, found[0].ID, nil)
}

// activityPageOf is a page of a connection's calls, newest first: those in one
// organization, or all of them, each then naming its organization.
func activityPageOf(r *web.Request, connectionID int64, organization *int64) *web.Response {
	ctx := r.Context()
	scope, arguments := ``, []any{connectionID}
	if organization != nil {
		scope, arguments = ` and a.organization_id = ?`, append(arguments, *organization)
	}
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.agent_activity a where a.agent_connection_id = ?`+scope, arguments...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[struct {
		Tool             string
		Outcome          string
		Reason           *string
		Targets          *string
		DurationMs       *int64
		CreatedAt        time.Time
		OrganizationUUID *string
		OrganizationName *string
	}](ctx, `select a.tool, a.outcome, a.reason, a.targets::text as targets, a.duration_ms, a.created_at,
			o.uuid::text as organization_uuid, o.name as organization_name
		from public.agent_activity a left join public.organizations o on o.id = a.organization_id
		where a.agent_connection_id = ?`+scope+` order by a.id desc limit ? offset ?`, append(arguments, activityPage, (page-1)*activityPage)...)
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
		entry := map[string]any{"tool": row.Tool, "outcome": row.Outcome, "reason": row.Reason, "targets": targets,
			"duration_ms": row.DurationMs, "created_at": api.Time(row.CreatedAt)}
		if organization == nil {
			var named any
			if row.OrganizationUUID != nil {
				named = map[string]string{"uuid": *row.OrganizationUUID, "name": *row.OrganizationName}
			}
			entry["organization"] = named
		}
		shown = append(shown, entry)
	}
	last := max((total+activityPage-1)/activityPage, 1)

	return web.JSON(map[string]any{"data": shown, "meta": map[string]int{"current_page": page, "last_page": last, "total": total}})
}

// concerns selects the connections an organization's administrator oversees: those to
// the organization, and those across organizations whose person belongs to it or that
// worked in it (spec 044). It takes the organization's id three times.
const concerns = `(c.organization_id = ? or (c.reach <> 'organization' and (
	exists (select 1 from public.organization_user m where m.user_id = c.user_id and m.organization_id = ?)
	or exists (select 1 from public.agent_activity a where a.agent_connection_id = c.id and a.organization_id = ?))))`

// findHere finds a connection an organization's administrator oversees, shown as here.
func findHere(ctx context.Context, named string, in *access.Context) ([]connection, error) {
	found, err := db.Select[connection](ctx, connectionColumns+`where c.uuid::text = ? and `+concerns+` limit 1`,
		named, in.OrganizationID, in.OrganizationID, in.OrganizationID)
	if err != nil {
		return nil, err
	}

	return here(ctx, found, in)
}

// here shows connections across organizations as an organization's administrator sees
// them: in this organization, last used here, and revoked once stopped here.
func here(ctx context.Context, found []connection, in *access.Context) ([]connection, error) {
	for i := range found {
		c := &found[i]
		if c.Reach == reachOrganization {
			continue
		}
		seen, err := db.SelectOne[struct {
			LastUsedAt *time.Time
			StoppedAt  *time.Time
		}](ctx, `select (select max(created_at) from public.agent_activity where agent_connection_id = ? and organization_id = ?) as last_used_at,
			(select created_at from public.agent_connection_stops where agent_connection_id = ? and organization_id = ?) as stopped_at`,
			c.ID, in.OrganizationID, c.ID, in.OrganizationID)
		if err != nil {
			return nil, err
		}
		on, err := switchesOf(ctx, in.OrganizationID)
		if err != nil {
			return nil, err
		}
		c.OrganizationID, c.OrganizationUUID, c.OrganizationName = in.OrganizationID, in.OrganizationUUID, in.OrganizationName
		c.AgentAccessEnabled, c.LastUsedAt = on.AgentAccessEnabled, seen.LastUsedAt
		if seen.StoppedAt != nil && c.RevokedAt == nil {
			c.RevokedAt, c.RevokedReason = seen.StoppedAt, ptr("administrator")
		}
		c.here = true
	}

	return found, nil
}

func ptr(text string) *string { return &text }

// stopsOf lists, for each connection across organizations, where an administrator
// stopped it.
func stopsOf(ctx context.Context, found []connection) (map[int64][]map[string]string, error) {
	var ids []any
	marks := []string{}
	for _, c := range found {
		if c.Reach != reachOrganization {
			ids = append(ids, c.ID)
			marks = append(marks, "?")
		}
	}
	stops := map[int64][]map[string]string{}
	if len(ids) == 0 {
		return stops, nil
	}
	rows, err := db.Select[struct {
		ConnectionID int64
		UUID         string
		Name         string
	}](ctx, `select s.agent_connection_id as connection_id, o.uuid::text as uuid, o.name from public.agent_connection_stops s
		join public.organizations o on o.id = s.organization_id where s.agent_connection_id in (`+strings.Join(marks, ", ")+`) order by o.name, o.id`, ids...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		stops[row.ConnectionID] = append(stops[row.ConnectionID], map[string]string{"uuid": row.UUID, "name": row.Name})
	}

	return stops, nil
}
