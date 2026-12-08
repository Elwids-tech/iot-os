package integrations

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
	"app/support/settings"
)

// A partner application acting for the person who connected it (ADR-033, level
// `operate`): AuthenticatePartner and PartnerController
// (apps/api/app/Domain/Integrations/Http). The person's token is checked by Person
// first; Partner decides whether the connection may act here, and the request then
// runs as that person in that organization, every event it records naming the
// application.

const (
	// PartnerPerMinute and PartnerPerHour are how often one connection may ask
	// (`agents.rate_per_minute`, `agents.rate_per_hour`).
	PartnerPerMinute = 120
	PartnerPerHour   = 2000
	// idleDays is how long an unused connection lasts (`agents.connection_idle_days`).
	idleDays = 90
)

// partner is the connection a request acts through.
type partner struct {
	connection  int64
	application *Application
	name        string
	in          *access.Context
}

type partnerKey struct{}

func partnerOf(ctx context.Context) *partner {
	found, _ := ctx.Value(partnerKey{}).(*partner)

	return found
}

type connectionRow struct {
	ID                      int64
	OrganizationID          int64
	ExpiresAt               time.Time
	LastUsedAt              *time.Time
	ApplicationID           *int64
	ApplicationUUID         *string
	ApplicationName         *string
	ApplicationRevoked      bool
	ApplicationClient       *string
	ApplicationOrganization *int64
	Abilities               *string
	DeviceUUIDs             *string `db:"device_uuids"`
	EntityUUIDs             *string `db:"entity_uuids"`
}

// Partner is AuthenticatePartner: the organization in the path is bound first, as the
// PHP route binds it; then partner applications must be on for the deployment, the
// person must hold an `operate` connection with this client that is not revoked or
// idle, through its application, not revoked and still on this client; it must be this
// organization's, with partner applications on, the person still a member, and the
// connection within its 120 a minute and 2000 an hour.
type Partner struct{}

func (Partner) Handle(r *web.Request, next web.Next) *web.Response {
	ctx := r.Context()
	named := r.PathValue("organization")
	organizations, err := db.Select[boundOrganization](ctx, `select id, uuid::text as uuid, name, partner_connections_enabled as enabled from public.organizations where uuid = ? and deleted_at is null limit 1`, named)
	if err != nil {
		return web.Fail(err)
	}
	if len(organizations) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+named)
	}
	// From here on the person is the request's user, so every answer is kept out of
	// caches (NoStorePrivateResponses, which runs once the organization is bound).
	res := acting(r, next, organizations[0])
	if !strings.Contains(res.Header.Get("Cache-Control"), "max-age") {
		res.Header.Set("Cache-Control", "no-store, private")
	}

	return res
}

type boundOrganization struct {
	ID      int64
	UUID    string
	Name    string
	Enabled bool
}

func acting(r *web.Request, next web.Next, organization boundOrganization) *web.Response {
	ctx := r.Context()
	who := personOf(ctx)
	if !settings.From(ctx).Partners {
		return api.Message(http.StatusNotFound, "Partner applications are not available on this platform.")
	}

	connections, err := db.Select[connectionRow](ctx, `select c.id, c.organization_id, c.expires_at, c.last_used_at,
			a.id as application_id, a.uuid::text as application_uuid, a.name as application_name, coalesce(a.revoked_at is not null, false) as application_revoked,
			a.oauth_client_id::text as application_client, a.organization_id as application_organization,
			a.abilities::text as abilities, a.device_uuids::text as device_uuids, a.entity_uuids::text as entity_uuids
		from public.agent_connections c left join public.integration_applications a on a.id = c.integration_application_id
		where c.revoked_at is null and c.user_id = ? and c.oauth_client_id = ? and c.access_level = 'operate' order by c.id limit 1`,
		who.user.ID, who.client)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(ctx).UTC()
	if len(connections) == 0 || connections[0].ExpiresAt.Before(now) || connections[0].ApplicationID == nil || connections[0].ApplicationRevoked ||
		connections[0].ApplicationClient == nil || *connections[0].ApplicationClient != who.client {
		if err := revokeTokens(ctx, who.user.ID, who.client, now); err != nil {
			return web.Fail(err)
		}

		return api.Message(http.StatusUnauthorized, "This connection was disconnected or has expired. Ask the person to connect the application again.")
	}
	connection := connections[0]
	if connection.OrganizationID != organization.ID {
		return api.Message(http.StatusNotFound, "")
	}
	if !organization.Enabled {
		return api.Message(http.StatusForbidden, "Applications acting for a person are switched off for "+organization.Name+".")
	}
	member, err := db.Select[int](ctx, `select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, who.user.ID, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(member) == 0 {
		return api.Message(http.StatusForbidden, "This person is no longer a member of "+organization.Name+".")
	}
	for _, window := range []struct {
		name  string
		limit int
		every time.Duration
	}{{"minute", PartnerPerMinute, time.Minute}, {"hour", PartnerPerHour, time.Hour}} {
		refused, retryAfter, err := api.Attempt(r, "partner-connection:"+strconv.FormatInt(connection.ID, 10)+":"+window.name,
			api.Rule{Max: window.limit, Every: window.every, By: "connection"})
		if err != nil {
			return web.Fail(err)
		}
		if refused {
			return api.Message(http.StatusTooManyRequests, "Too many requests from this connection.").WithHeader("Retry-After", strconv.Itoa(retryAfter))
		}
	}
	// Used: the idle window starts again, at most once a minute.
	if connection.LastUsedAt == nil || connection.LastUsedAt.Before(now.Add(-time.Minute)) {
		at := now.Truncate(time.Second).Format(time.DateTime)
		if _, err := db.Exec(ctx, `update public.agent_connections set last_used_at = ?, expires_at = ?, updated_at = ? where id = ?`,
			at, now.Truncate(time.Second).AddDate(0, 0, idleDays).Format(time.DateTime), at, connection.ID); err != nil {
			return web.Fail(err)
		}
	}

	in, err := access.For(ctx, who.user, organization.ID, organization.UUID, organization.Name)
	if err != nil {
		return web.Fail(err)
	}
	application := &Application{ID: *connection.ApplicationID, UUID: *connection.ApplicationUUID, OrganizationID: *connection.ApplicationOrganization,
		Abilities: list(connection.Abilities), DeviceUUIDs: list(connection.DeviceUUIDs), EntityUUIDs: list(connection.EntityUUIDs)}
	name := ""
	if connection.ApplicationName != nil {
		name = *connection.ApplicationName
	}
	ctx = access.With(ctx, in)
	ctx = context.WithValue(ctx, partnerKey{}, &partner{connection: connection.ID, application: application, name: name, in: in})
	ctx = audit.Within(ctx, map[string]any{"application": map[string]any{"uuid": application.UUID, "name": name}})

	return next(r.WithContext(ctx))
}

// revokeTokens is AgentConnection::revokeTokens: every token the client holds for the
// person, and their refresh tokens, are revoked.
func revokeTokens(ctx context.Context, user int64, client string, now time.Time) error {
	if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true
		where access_token_id in (select id from public.oauth_access_tokens where user_id = ? and client_id = ?)`, user, client); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true, updated_at = ? where user_id = ? and client_id = ?`,
		now.Truncate(time.Second).Format(time.DateTime), user, client)

	return err
}

// grantedDevice is the device of the path in the application's grant, or 0.
func grantedDevice(ctx context.Context, application *Application, uuid string) (int64, error) {
	granted, args := grant(application)
	found, err := db.Select[int64](ctx, `select d.id from public.devices d where `+granted+` and d.uuid = ? limit 1`, append(args, uuid)...)
	if err != nil || len(found) == 0 {
		return 0, err
	}

	return found[0], nil
}

// Send answers POST .../devices/{uuid}/commands/send: a command to one parameter of a
// granted device, as the person.
func Send(r *web.Request) *web.Response {
	ctx := r.Context()
	acting := partnerOf(ctx)
	device, err := grantedDevice(ctx, acting.application, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if device == 0 {
		return api.Message(http.StatusNotFound, "Device not found.")
	}
	if !acting.in.Can(authorization.DeviceCommand) {
		return api.Message(http.StatusForbidden, "The person this application acts for may not command this device.")
	}

	return devices.SendForApplication(r, acting.in, device, acting.application.ID)
}

// Command answers GET .../commands/{uuid}: one command to a granted device, sent by
// anybody.
func Command(r *web.Request) *web.Response {
	ctx := r.Context()
	acting := partnerOf(ctx)
	granted, args := grant(acting.application)
	found, err := db.Select[int64](ctx, `select c.id from public.device_commands c where c.uuid = ?
		and c.device_id in (select d.id from public.devices d where `+granted+`) limit 1`, append([]any{r.PathValue("uuid")}, args...)...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "Command not found.")
	}
	if !acting.in.Can(authorization.DeviceView) {
		return api.Message(http.StatusForbidden, "The person this application acts for may not see this device.")
	}
	view, err := devices.CommandForApplication(ctx, found[0])
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer)
}

// Acknowledge answers POST .../alerts/{uuid}/acknowledge: a workflow alert the grant
// covers, as the person.
func Acknowledge(r *web.Request) *web.Response {
	ctx := r.Context()
	acting := partnerOf(ctx)
	where, args := seenAlerts(acting.application)
	found, err := db.Select[int64](ctx, `select a.id from public.automation_alerts a where `+where+` and a.uuid = ? limit 1`, append(args, r.PathValue("uuid"))...)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "Alert not found.")
	}
	if !acting.in.Can(authorization.DeviceManage) {
		return api.Message(http.StatusForbidden, "The person this application acts for may not acknowledge alerts.")
	}
	if err := devices.AcknowledgeAs(ctx, found[0], acting.in.User.ID); err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[alertRow](ctx, selectAlerts+` where a.id = ?`, found[0])
	if err != nil {
		return web.Fail(err)
	}
	data, err := snapshots(ctx, rows)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", data[0])

	return runtime.JSON(answer)
}
