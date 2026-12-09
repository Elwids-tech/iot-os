// Package integrations is what an organization's integration applications reach with
// their tokens (apps/api/app/Domain/Integrations): the token guard and the reads.
package integrations

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// applicationType is the model a token of an application belongs to, as Sanctum writes
// it in `tokenable_type`.
const applicationType = `App\Domain\Integrations\Models\IntegrationApplication`

// RequestsPerMinute is how often one application may ask, whatever its address, on top
// of the route's limit for each address (AuthenticateApplication::REQUESTS_PER_MINUTE).
const RequestsPerMinute = 60

// Application is the application a request's token belongs to.
type Application struct {
	ID             int64
	UUID           string
	OrganizationID int64
	// Abilities are what the application was granted.
	Abilities []string
	// DeviceUUIDs is the device list it was granted; when empty, EntityUUIDs is its scope.
	DeviceUUIDs []string
	EntityUUIDs []string
	// GrantRevision counts the changes to its grant; an event cursor names it.
	GrantRevision int64
	// TokenID is the token the request came with, none for a person's.
	TokenID int64
}

type asked struct {
	application *Application
	abilities   []string
}

type askedKey struct{}

// Asking is the application of the request and what it may do: the abilities both the
// application and its token hold, in the application's order.
func Asking(ctx context.Context) (*Application, []string) {
	found, _ := ctx.Value(askedKey{}).(asked)

	return found.application, found.abilities
}

// Token is AuthenticateApplication: the request must carry a token of an application of
// the organization the path names, not revoked or expired, whose application and token
// both hold Ability. Neither a session nor a person's own token is enough. The
// organization is bound first, as the PHP route binds it before this middleware.
type Token struct {
	Ability string
}

func (t Token) Handle(r *web.Request, next web.Next) *web.Response { return t.handle(r, next, false) }

// Either is AuthenticateApplication with `partner`: a read a partner application may
// also make with the token of the person who connected it (ADR-033). A bearer shaped
// like a JWT is taken for a person's token; the read then runs with the application's
// grant and abilities, and may add what that person could do. Anything else is an
// application's token, as Token takes it.
type Either struct {
	Ability string
}

func (e Either) Handle(r *web.Request, next web.Next) *web.Response {
	return Token{Ability: e.Ability}.handle(r, next, true)
}

func (t Token) handle(r *web.Request, next web.Next, people bool) *web.Response {
	ctx := r.Context()
	named := r.PathValue("organization")
	organizations, err := db.Select[boundOrganization](ctx, `select id, uuid::text as uuid, name, partner_connections_enabled as enabled from public.organizations where uuid = ? and deleted_at is null limit 1`, named)
	if err != nil {
		return web.Fail(err)
	}
	if len(organizations) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+named)
	}

	plain := api.Bearer(r.Header.Get("Authorization"))
	if people && strings.Count(plain, ".") == 2 {
		return t.person(r, next, organizations[0], plain)
	}
	if plain == "" || len(plain) > 256 {
		return api.Message(http.StatusUnauthorized, "Application token required.")
	}
	token, err := find(ctx, plain)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(ctx)
	if token == nil || token.Type != applicationType || token.Revoked || token.ExpiresAt == nil || !token.ExpiresAt.After(now) {
		return api.Message(http.StatusUnauthorized, "Application token is invalid or expired.")
	}
	if token.OrganizationID != organizations[0].ID {
		return api.Message(http.StatusNotFound, "")
	}
	application := &Application{ID: token.ApplicationID, UUID: token.UUID, OrganizationID: token.OrganizationID,
		Abilities: list(&token.Abilities), DeviceUUIDs: list(&token.DeviceUUIDs), EntityUUIDs: list(token.EntityUUIDs), GrantRevision: token.GrantRevision,
		TokenID: token.ID}
	held := list(token.TokenAbilities)
	both := func(ability string) bool {
		return slices.Contains(application.Abilities, ability) && slices.Contains(held, ability)
	}
	if !both(t.Ability) {
		return api.Message(http.StatusForbidden, "Application ability is not granted.")
	}
	switch t.Ability {
	case "events:read":
		if !both("alerts:read") && !both("geofences:read") {
			return api.Message(http.StatusForbidden, "Alert or geofence read access is required for the event feed.")
		}
	case "geofences:activate":
		if !both("geofences:manage") {
			return api.Message(http.StatusForbidden, "Geofence management access is required for activation.")
		}
	case "telemetry:stream":
		if !both("telemetry:read") {
			return api.Message(http.StatusForbidden, "Telemetry read access is required for the stream.")
		}
	}
	refused, retryAfter, err := api.Attempt(r, "integration-application:"+application.UUID, api.PerMinute(RequestsPerMinute, "application", nil))
	if err != nil {
		return web.Fail(err)
	}
	if refused {
		return api.Message(http.StatusTooManyRequests, "Application rate limit exceeded.").WithHeader("Retry-After", strconv.Itoa(retryAfter))
	}
	abilities := []string{}
	for _, ability := range application.Abilities {
		if slices.Contains(held, ability) {
			abilities = append(abilities, ability)
		}
	}
	if _, err := db.Exec(ctx, `update public.personal_access_tokens set last_used_at = ?, updated_at = ? where id = ?`,
		now.UTC().Format(time.DateTime), now.UTC().Format(time.DateTime), token.ID); err != nil {
		return web.Fail(err)
	}

	res := next(r.WithContext(context.WithValue(ctx, askedKey{}, asked{application, abilities})))
	res.Header.Set("Cache-Control", "no-store, private")

	return res
}

type found struct {
	ID             int64
	Type           string
	Secret         string
	TokenAbilities *string
	ExpiresAt      *time.Time
	ApplicationID  int64
	UUID           string
	OrganizationID int64
	Abilities      string
	DeviceUUIDs    string  `db:"device_uuids"`
	EntityUUIDs    *string `db:"entity_uuids"`
	GrantRevision  int64
	Revoked        bool
}

const selectTokens = `select t.id, t.tokenable_type as type, t.token as secret, t.abilities as token_abilities, t.expires_at,
	coalesce(a.id, 0) as application_id, coalesce(a.uuid::text, '') as uuid, coalesce(a.organization_id, 0) as organization_id,
	coalesce(a.abilities::text, '[]') as abilities, coalesce(a.device_uuids::text, '[]') as device_uuids, a.entity_uuids::text as entity_uuids, coalesce(a.grant_revision, 0) as grant_revision,
	a.revoked_at is not null as revoked
	from public.personal_access_tokens t
	left join public.integration_applications a on t.tokenable_type = '` + applicationType + `' and a.id = t.tokenable_id`

// find is Sanctum's `PersonalAccessToken::findToken`: `id|secret` by its id, compared in
// constant time, or a bare secret by its hash.
func find(ctx context.Context, plain string) (*found, error) {
	id, secret, split := strings.Cut(plain, "|")
	if !split {
		rows, err := db.Select[found](ctx, selectTokens+` where t.token = ? limit 1`, hash(plain))
		if err != nil || len(rows) == 0 {
			return nil, err
		}

		return &rows[0], nil
	}
	// An id that is no number is no token (ctype_digit, as the PHP guard checks it).
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil || strings.TrimLeft(id, "0123456789") != "" {
		return nil, nil
	}
	rows, err := db.Select[found](ctx, selectTokens+` where t.id = ? limit 1`, number)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(rows[0].Secret), []byte(hash(secret))) != 1 {
		return nil, nil
	}

	return &rows[0], nil
}

func hash(plain string) string {
	sum := sha256.Sum256([]byte(plain))

	return hex.EncodeToString(sum[:])
}

// list is a stored JSON list of text; nothing for null or anything else.
func list(stored *string) []string {
	var values []string
	if stored == nil || json.Unmarshal([]byte(*stored), &values) != nil {
		return nil
	}

	return values
}

// person is AuthenticatePartner in front of a read: partner applications must be on for
// the deployment and the token must be a person's (Passport's guard, asked for the user);
// then the connection decides as it does for what a partner does, and the application
// must hold the ability. Only what the read answers is kept out of caches.
func (t Token) person(r *web.Request, next web.Next, organization boundOrganization, plain string) *web.Response {
	ctx := r.Context()
	if !settings.From(ctx).Partners {
		return api.Message(http.StatusNotFound, "Partner applications are not available on this platform.")
	}
	found, err := personFor(ctx, "Bearer "+plain)
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusUnauthorized, "A person's token for this application is required.")
	}

	return acting(r.WithContext(context.WithValue(ctx, personKey{}, found)), func(r *web.Request) *web.Response {
		// Refused here or answered by the read, it leaves through AuthenticatePartner,
		// which keeps it out of caches.
		res := api.Message(http.StatusForbidden, "Application ability is not granted.")
		if application := partnerOf(r.Context()).application; slices.Contains(application.Abilities, t.Ability) {
			res = next(r.WithContext(context.WithValue(r.Context(), askedKey{}, asked{application, application.Abilities})))
		}
		res.Header.Set("Cache-Control", "no-store, private")

		return res
	}, organization)
}
