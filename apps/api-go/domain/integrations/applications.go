package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/runtime"
	"go.laravel.com/date"
)

// Managing an organization's integration applications (spec 030, ADR-033): the PHP
// application's ApplicationController, with PartnerClients and WebhookDispatch::cancel.
// A person who may manage and view devices makes an application with a grant of devices
// or a scope of entities, changes the grant, issues its one token, revokes it, and makes
// it a partner application people connect to act for them.

// Abilities is what an application may be granted (ApplicationController::ABILITIES).
var Abilities = []string{"devices:read", "alerts:read", "events:read", "telemetry:read", "locations:read", "geofences:read",
	"geofences:manage", "geofences:activate", "entities:read", "telemetry:stream"}

const (
	// applicationLimit is how many applications one organization may have.
	applicationLimit = 50
	changedMessage   = "Application changed or was revoked. Reload before continuing."
	noPartnerMessage = "Partner applications are not available on this platform."
)

// managed is an application as the managers read it.
type managed struct {
	ID, OrganizationID      int64
	UUID, Name              string
	Abilities               *string
	DeviceUUIDs             *string `db:"device_uuids"`
	EntityUUIDs             *string `db:"entity_uuids"`
	Revision, GrantRevision int64
	RevokedAt               *time.Time
	OauthClientID           *string
}

const managedColumns = `id, organization_id, uuid::text as uuid, name, abilities::text as abilities, device_uuids::text as device_uuids,
	entity_uuids::text as entity_uuids, revision, grant_revision, revoked_at, oauth_client_id::text as oauth_client_id`

// refusal carries an answer out of a transaction, which it rolls back.
type refusal struct{ response *web.Response }

func (refusal) Error() string { return "refused" }

// finish answers what a transaction ended with: its own answer, a refusal or a failure.
func finish(err error, answer func() *web.Response) *web.Response {
	var refused refusal
	switch {
	case errors.As(err, &refused):
		return refused.response
	case err != nil:
		return web.Fail(err)
	}

	return answer()
}

// authorizeManaging is ApplicationController::authorize: the path's application belongs
// to the organization (404), and the person may manage and view its devices (403).
func authorizeManaging(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if in.Application != nil && in.Application.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if !in.Can(authorization.DeviceManage) || !in.Can(authorization.DeviceView) {
		return api.Message(http.StatusForbidden, "")
	}

	return nil
}

// ApplicationIndex answers `GET .../applications`: the organization's applications.
func ApplicationIndex(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	apps, err := db.Select[managed](ctx, `select `+managedColumns+` from public.integration_applications where organization_id = ? order by id`,
		access.In(ctx).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for _, app := range apps {
		view, err := viewOf(ctx, app)
		if err != nil {
			return web.Fail(err)
		}
		data = append(data, view)
	}

	return runtime.JSON(object("data", data))
}

// ApplicationStore answers `POST .../applications`: a new application with its grant.
func ApplicationStore(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	grant, refused, err := grantsOf(ctx, in.OrganizationID, input.JSON(r))
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	var made managed
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Select[int64](ctx, `select id from public.organizations where id = ? for update`, in.OrganizationID); err != nil {
			return err
		}
		count, err := db.SelectOne[int64](ctx, `select count(*) from public.integration_applications where organization_id = ?`, in.OrganizationID)
		if err != nil {
			return err
		}
		if count >= applicationLimit {
			return refusal{api.Message(http.StatusUnprocessableEntity, "Application limit reached.")}
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		rows, err := db.Select[managed](ctx, `insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?::json, ?::json, ?::json, ?, ?) returning `+managedColumns,
			in.OrganizationID, grant.name, grant.abilitiesJSON(), grant.devicesJSON(), grant.scopeJSON(), now, now)
		if err != nil {
			return err
		}
		made = rows[0]

		return record(ctx, "application.created", made, grant.details())
	})

	return finish(err, func() *web.Response {
		view, err := viewOf(ctx, made)
		if err != nil {
			return web.Fail(err)
		}
		response := runtime.JSON(object("data", view))
		response.Status = http.StatusCreated

		return response
	})
}

// ApplicationUpdate answers `PUT .../applications/{application}`: a new grant, which
// ends the application's token and stops its webhook.
func ApplicationUpdate(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	grant, refused, err := grantsOf(ctx, in.OrganizationID, fields)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	revision, refused := revisionOf(fields)
	if refused != nil {
		return refused
	}
	var changed managed
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := lockApplication(ctx, in.Application.ID, revision)
		if err != nil {
			return err
		}
		rows, err := db.Select[managed](ctx, `update public.integration_applications set name = ?, abilities = ?::json, device_uuids = ?::json, entity_uuids = ?::json,
			revision = ?, grant_revision = ?, updated_at = ? where id = ? returning `+managedColumns,
			grant.name, grant.abilitiesJSON(), grant.devicesJSON(), grant.scopeJSON(), locked.Revision+1, locked.GrantRevision+1, now(ctx), locked.ID)
		if err != nil {
			return err
		}
		changed = rows[0]
		if err := deleteTokens(ctx, locked.ID); err != nil {
			return err
		}
		if err := cancelWebhooks(ctx, locked.ID, "Application grants changed."); err != nil {
			return err
		}

		return record(ctx, "application.grants_updated", changed, grant.details())
	})

	return finish(err, func() *web.Response { return viewAnswer(ctx, changed) })
}

// ApplicationRotate answers `POST .../applications/{application}/token`: the
// application's one token, issued again with some of its abilities and shown once.
func ApplicationRotate(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"expires_in_days", "required|integer|min:1|max:90"},
		{"abilities", "required|array|min:1|max:10"}, {"abilities.*", "required|string|distinct|in:" + strings.Join(Abilities, ",")}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("revision")
	days, _ := fields.Get("expires_in_days")
	asked, _ := fields.Get("abilities")
	var changed managed
	var token string
	var expires time.Time
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := lockApplication(ctx, in.Application.ID, rules.Whole(revision))
		if err != nil {
			return err
		}
		granted, _ := php.Decode([]byte(deref(locked.Abilities)))
		for _, ability := range itemsOf(asked) {
			if !slices.Contains(textsOf(granted), rules.String(ability)) {
				return refusal{api.Message(http.StatusUnprocessableEntity, "Token abilities exceed application grants.")}
			}
		}
		if err := deleteTokens(ctx, locked.ID); err != nil {
			return err
		}
		random, err := authentication.RandomString(64)
		if err != nil {
			return err
		}
		secret := "iot_app_" + random
		at := now(ctx)
		expires = at.AddDate(0, 0, int(rules.Whole(days)))
		id, err := db.SelectOne[int64](ctx, `insert into public.personal_access_tokens (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
			values (?, ?, 'application', ?, ?, ?, ?, ?) returning id`,
			applicationType, locked.ID, hashOf(secret), php.EncodeStored(asked, false), expires, at, at)
		if err != nil {
			return err
		}
		token = strconv.FormatInt(id, 10) + "|" + secret
		rows, err := db.Select[managed](ctx, `update public.integration_applications set revision = ?, updated_at = ? where id = ? returning `+managedColumns,
			locked.Revision+1, at, locked.ID)
		if err != nil {
			return err
		}
		changed = rows[0]

		return record(ctx, "application.token_rotated", changed, map[string]any{"abilities": plain(asked), "expires_at": iso(expires)})
	})

	return finish(err, func() *web.Response {
		view, err := viewOf(ctx, changed)
		if err != nil {
			return web.Fail(err)
		}
		data := php.NewObject()
		data.Set("application", view)
		data.Set("token", token)
		data.Set("expires_at", iso(expires))
		response := runtime.JSON(object("data", data))
		response.Status = http.StatusCreated

		return response
	})
}

// ApplicationRevoke answers `POST .../applications/{application}/revoke`: the
// application stops for good, with its token, its partner client and its webhook.
func ApplicationRevoke(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	revision, refused := revisionOf(input.JSON(r))
	if refused != nil {
		return refused
	}
	var changed managed
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := lockApplication(ctx, in.Application.ID, revision)
		if err != nil {
			return err
		}
		if err := deleteTokens(ctx, locked.ID); err != nil {
			return err
		}
		at := now(ctx)
		rows, err := db.Select[managed](ctx, `update public.integration_applications set revoked_at = ?, revision = ?, updated_at = ? where id = ? returning `+managedColumns,
			at, locked.Revision+1, at, locked.ID)
		if err != nil {
			return err
		}
		changed = rows[0]
		// Nobody acts through a revoked application (ADR-033).
		if changed, err = removePartnerClient(ctx, changed, &in.User.ID, "application_revoked"); err != nil {
			return err
		}
		if err := cancelWebhooks(ctx, locked.ID, "Application revoked."); err != nil {
			return err
		}

		return record(ctx, "application.revoked", changed, nil)
	})

	return finish(err, func() *web.Response { return viewAnswer(ctx, changed) })
}

// ApplicationPartnerClient answers `POST .../applications/{application}/partner-client`:
// the client people connect to let the application act for them, made anew; whoever
// connected the old one is disconnected. The secret is shown once.
func ApplicationPartnerClient(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	if !platformsettings.Effective(ctx).Partners {
		return api.Message(http.StatusNotFound, noPartnerMessage)
	}
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"redirect_uris", "required|array|min:1|max:5"},
		{"redirect_uris.*", "required|string|max:2000|distinct|return_address"}}); invalid.Any() {
		return invalid.Response()
	}
	revision, _ := fields.Get("revision")
	asked, _ := fields.Get("redirect_uris")
	returns := itemsOf(asked)
	data := php.NewObject()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := lockApplication(ctx, in.Application.ID, rules.Whole(revision))
		if err != nil {
			return err
		}
		if locked, err = removePartnerClient(ctx, locked, &in.User.ID, "replaced"); err != nil {
			return err
		}
		random, err := authentication.RandomString(40)
		if err != nil {
			return err
		}
		hashed, err := authentication.HashPassword(ctx, random)
		if err != nil {
			return err
		}
		at := now(ctx)
		client, err := db.SelectOne[string](ctx, `insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, null, ?, ?, false, ?, ?) returning id::text`, locked.Name, hashed, php.EncodeStored(returns, false),
			`["authorization_code","refresh_token"]`, at.Format(time.DateTime), at.Format(time.DateTime))
		if err != nil {
			return err
		}
		rows, err := db.Select[managed](ctx, `update public.integration_applications set oauth_client_id = ?, revision = ?, updated_at = ? where id = ? returning `+managedColumns,
			client, locked.Revision+1, at, locked.ID)
		if err != nil {
			return err
		}
		if err := record(ctx, "application.partner_client_made", rows[0], map[string]any{"redirect_uris": plain(returns)}); err != nil {
			return err
		}
		data.Set("client_id", client)
		data.Set("client_secret", random)
		data.Set("redirect_uris", returns)
		data.Set("revision", php.Int(rows[0].Revision))

		return nil
	})

	return finish(err, func() *web.Response {
		response := runtime.JSON(object("data", data))
		response.Status = http.StatusCreated

		return response
	})
}

// ApplicationRemovePartnerClient answers `DELETE .../applications/{application}/partner-client`:
// the application acts for nobody any more.
func ApplicationRemovePartnerClient(r *web.Request) *web.Response {
	if refused := authorizeManaging(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	if !platformsettings.Effective(ctx).Partners {
		return api.Message(http.StatusNotFound, noPartnerMessage)
	}
	in := access.In(ctx)
	revision, refused := revisionOf(input.All(r))
	if refused != nil {
		return refused
	}
	var changed managed
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := lockApplication(ctx, in.Application.ID, revision)
		if err != nil {
			return err
		}
		changed, err = removePartnerClient(ctx, locked, &in.User.ID, "removed")

		return err
	})

	return finish(err, func() *web.Response {
		data := php.NewObject()
		data.Set("revision", php.Int(changed.Revision))

		return runtime.JSON(object("data", data))
	})
}

// revisionOf is `$request->validate(['revision' => 'required|integer|min:1'])`.
func revisionOf(fields *php.Object) (int64, *web.Response) {
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}}); invalid.Any() {
		return 0, invalid.Response()
	}
	revision, _ := fields.Get("revision")

	return rules.Whole(revision), nil
}

// lockApplication is ApplicationController::lock: the application's row, locked, when
// it is still at the revision the request names and not revoked.
func lockApplication(ctx context.Context, id, revision int64) (managed, error) {
	rows, err := db.Select[managed](ctx, `select `+managedColumns+` from public.integration_applications where id = ? for update`, id)
	if err != nil {
		return managed{}, err
	}
	if len(rows) == 0 {
		return managed{}, refusal{api.Message(http.StatusNotFound, "No query results for model ["+applicationType+"].")}
	}
	if rows[0].RevokedAt != nil || rows[0].Revision != revision {
		return managed{}, refusal{api.Message(http.StatusConflict, changedMessage)}
	}

	return rows[0], nil
}

// removePartnerClient is PartnerClients::remove: everybody who connected the application
// is disconnected and its client retired, kept (revoked) because connections name it.
func removePartnerClient(ctx context.Context, locked managed, actor *int64, why string) (managed, error) {
	at := now(ctx)
	connections, err := db.Select[struct {
		ID            int64
		UserID        int64
		OauthClientID string
	}](ctx, `select id, user_id, oauth_client_id::text as oauth_client_id from public.agent_connections
		where revoked_at is null and integration_application_id = ? order by id`, locked.ID)
	if err != nil {
		return locked, err
	}
	for _, connection := range connections {
		if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = 'application_changed', revoked_by_user_id = ?, updated_at = ?
			where id = ?`, at, actor, at, connection.ID); err != nil {
			return locked, err
		}
		if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true where access_token_id in
			(select id from public.oauth_access_tokens where user_id = ? and client_id = ?)`, connection.UserID, connection.OauthClientID); err != nil {
			return locked, err
		}
		if _, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true, updated_at = ? where user_id = ? and client_id = ?`,
			at.Format(time.DateTime), connection.UserID, connection.OauthClientID); err != nil {
			return locked, err
		}
	}
	if locked.OauthClientID == nil {
		return locked, nil
	}
	if _, err := db.Exec(ctx, `update public.oauth_clients set revoked = true, updated_at = ? where id = ?`, at.Format(time.DateTime), *locked.OauthClientID); err != nil {
		return locked, err
	}
	rows, err := db.Select[managed](ctx, `update public.integration_applications set oauth_client_id = null, revision = ?, updated_at = ? where id = ? returning `+managedColumns,
		locked.Revision+1, at, locked.ID)
	if err != nil {
		return locked, err
	}

	return rows[0], record(ctx, "application.partner_client_removed", rows[0], map[string]any{"reason": why})
}

// deleteTokens ends the application's tokens.
func deleteTokens(ctx context.Context, application int64) error {
	_, err := db.Exec(ctx, `delete from public.personal_access_tokens where tokenable_type = ? and tokenable_id = ?`, applicationType, application)

	return err
}

// cancelWebhooks is WebhookDispatch::cancel: the application's webhooks stop, and their
// deliveries still to send are cancelled, for the reason given.
func cancelWebhooks(ctx context.Context, application int64, reason string) error {
	at := now(ctx)
	if _, err := db.Exec(ctx, `update public.integration_webhooks set enabled = false, diagnostic = ?, updated_at = ? where integration_application_id = ?`,
		reason, at, application); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.integration_webhook_deliveries set status = 'cancelled', diagnostic = ?, updated_at = ?
		where status = 'pending' and integration_webhook_id in (select id from public.integration_webhooks where integration_application_id = ?)`, reason, at, application)

	return err
}

// record is DeviceAudit::record for an application, by the person asking.
func record(ctx context.Context, action string, app managed, details map[string]any) error {
	actor := access.In(ctx).User.ID

	return audit.Record(ctx, audit.Entry{Action: action, Organization: &app.OrganizationID, Actor: &actor, SubjectUUID: app.UUID, Details: details})
}

// grants is a checked grant (ApplicationController::grants).
type grants struct {
	name           string
	abilities      php.Value
	devices, scope []string
}

func (g grants) abilitiesJSON() string { return php.EncodeStored(g.abilities, false) }
func (g grants) devicesJSON() string   { return php.EncodeStored(texts(g.devices), false) }
func (g grants) scopeJSON() string     { return php.EncodeStored(texts(g.scope), false) }

func (g grants) details() map[string]any {
	return map[string]any{"name": g.name, "abilities": plain(g.abilities), "device_uuids": orEmpty(g.devices), "entity_uuids": orEmpty(g.scope)}
}

// grantsOf validates a grant: a list of 1 to 100 of the organization's devices or a
// scope of 1 to 50 of its active entities, never both and never neither; `site_uuids`
// names a scope of sites. Anything of another organization is refused alike.
func grantsOf(ctx context.Context, organization int64, fields *php.Object) (grants, *web.Response, error) {
	if invalid := rules.Validate(fields, [][2]string{
		{"name", "required|string|max:255"}, {"abilities", "required|array|min:1|max:10"},
		{"abilities.*", "required|string|distinct|in:" + strings.Join(Abilities, ",")},
		{"device_uuids", "sometimes|array|max:100"}, {"device_uuids.*", "required|uuid|distinct"},
		{"entity_uuids", "sometimes|array|max:50"}, {"entity_uuids.*", "required|uuid|distinct"},
		{"site_uuids", "sometimes|array|max:50"}, {"site_uuids.*", "required|uuid|distinct"},
	}); invalid.Any() {
		return grants{}, invalid.Response(), nil
	}
	lowered := func(name string) []string {
		value, _ := fields.Get(name)
		var out []string
		for _, item := range itemsOf(value) {
			out = append(out, strings.ToLower(rules.String(item)))
		}

		return out
	}
	name, _ := fields.Get("name")
	abilities, _ := fields.Get("abilities")
	devices, entities, sites := lowered("device_uuids"), lowered("entity_uuids"), lowered("site_uuids")
	if len(entities) > 0 && len(sites) > 0 {
		return grants{}, api.Refused("entity_uuids", "Send the scope as entity_uuids or as site_uuids, not both."), nil
	}
	scope := entities
	if len(entities) == 0 {
		scope = sites
	}
	if (len(devices) == 0) == (len(scope) == 0) {
		return grants{}, api.Refused("device_uuids", "Grant either a list of devices or a scope of entities: exactly one of device_uuids and entity_uuids must be non-empty."), nil
	}
	ok, err := allOf(ctx, `select count(*) from public.devices where organization_id = ? and uuid in (%s)`, organization, devices)
	if err != nil || !ok {
		return grants{}, api.Message(http.StatusUnprocessableEntity, "Every device must belong to this organization."), err
	}
	if len(sites) > 0 {
		ok, err := allOf(ctx, `select count(*) from public.entities where organization_id = ? and uuid in (%s) and archived_at is null
			and entity_type_id in (select id from public.entity_types where key = 'site')`, organization, sites)
		if err != nil || !ok {
			return grants{}, api.Message(http.StatusUnprocessableEntity, "Every site must belong to this organization."), err
		}
	} else {
		ok, err := allOf(ctx, `select count(*) from public.entities where organization_id = ? and archived_at is null and uuid in (%s)`, organization, entities)
		if err != nil || !ok {
			return grants{}, api.Message(http.StatusUnprocessableEntity, "Every entity must belong to this organization."), err
		}
	}

	return grants{name: rules.String(name), abilities: abilities, devices: devices, scope: scope}, nil, nil
}

// allOf reports whether the UUIDs are each named once and every one is found.
func allOf(ctx context.Context, query string, organization int64, uuids []string) (bool, error) {
	if len(slices.Compact(slices.Sorted(slices.Values(uuids)))) != len(uuids) {
		return false, nil
	}
	if len(uuids) == 0 {
		return true, nil
	}
	args := []any{organization}
	for _, one := range uuids {
		args = append(args, one)
	}
	count, err := db.SelectOne[int64](ctx, strings.Replace(query, "%s", strings.TrimSuffix(strings.Repeat("?, ", len(uuids)), ", "), 1), args...)

	return count == int64(len(uuids)), err
}

// viewAnswer is `['data' => $this->view($application)]`.
func viewAnswer(ctx context.Context, app managed) *web.Response {
	view, err := viewOf(ctx, app)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(object("data", view))
}

// viewOf is ApplicationController::view: the application, its scope's entities (as
// sites too while every one is a site), its listed devices, its token and its client.
func viewOf(ctx context.Context, app managed) (*php.Object, error) {
	decoded := func(stored *string) php.Value {
		if stored == nil {
			return nil
		}
		value, _ := php.Decode([]byte(*stored))

		return value
	}
	view := php.NewObject()
	view.Set("uuid", app.UUID)
	view.Set("name", app.Name)
	view.Set("abilities", decoded(app.Abilities))
	view.Set("device_uuids", decoded(app.DeviceUUIDs))
	view.Set("revision", php.Int(app.Revision))
	view.Set("grant_revision", php.Int(app.GrantRevision))
	if app.RevokedAt != nil {
		view.Set("revoked_at", api.Stamp(*app.RevokedAt))
	} else {
		view.Set("revoked_at", nil)
	}
	scope := decoded(app.EntityUUIDs)
	if scope == nil {
		scope = php.List{}
	}
	view.Set("entity_uuids", scope)

	entities := php.List{}
	sites := php.List{}
	allSites := true
	if uuids := textsOf(scope); len(uuids) > 0 {
		args := []any{app.OrganizationID}
		for _, one := range uuids {
			args = append(args, one)
		}
		rows, err := db.Select[struct {
			UUID, Name, Path, TypeKey string
		}](ctx, `select entities.uuid::text as uuid, entities.name, entities.path, entity_types.key as type_key from public.entities
			inner join public.entity_types on entity_types.id = entities.entity_type_id
			where entities.organization_id = ? and entities.uuid in (`+strings.TrimSuffix(strings.Repeat("?, ", len(uuids)), ", ")+`) order by entities.path`, args...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entity := php.NewObject()
			entity.Set("uuid", row.UUID)
			entity.Set("name", row.Name)
			entity.Set("path", row.Path)
			entity.Set("type_key", row.TypeKey)
			entities = append(entities, entity)
			allSites = allSites && row.TypeKey == "site"
		}
		byName := slices.Clone(rows)
		slices.SortStableFunc(byName, func(a, b struct{ UUID, Name, Path, TypeKey string }) int { return strings.Compare(a.Name, b.Name) })
		for _, row := range byName {
			site := php.NewObject()
			site.Set("uuid", row.UUID)
			site.Set("name", row.Name)
			sites = append(sites, site)
		}
	}
	view.Set("entities", entities)
	if allSites {
		view.Set("site_uuids", scope)
		view.Set("sites", sites)
	} else {
		view.Set("site_uuids", nil)
		view.Set("sites", nil)
	}

	devices := php.List{}
	if listed := textsOf(decoded(app.DeviceUUIDs)); len(listed) > 0 {
		args := []any{app.OrganizationID}
		for _, one := range listed {
			args = append(args, one)
		}
		rows, err := db.Select[struct{ UUID, Name, Code string }](ctx, `select uuid::text as uuid, name, code from public.devices where organization_id = ? and uuid in (`+
			strings.TrimSuffix(strings.Repeat("?, ", len(listed)), ", ")+`) order by id`, args...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			device := php.NewObject()
			device.Set("uuid", row.UUID)
			device.Set("name", row.Name)
			device.Set("code", row.Code)
			devices = append(devices, device)
		}
	}
	view.Set("devices", devices)

	credentials, err := db.Select[struct {
		Abilities *string
		ExpiresAt *time.Time
	}](ctx, `select abilities, expires_at from public.personal_access_tokens where tokenable_type = ? and tokenable_id = ? order by id desc limit 1`, applicationType, app.ID)
	if err != nil {
		return nil, err
	}
	if len(credentials) == 0 {
		view.Set("credential", nil)
	} else {
		credential := php.NewObject()
		credential.Set("abilities", decoded(credentials[0].Abilities))
		if at := credentials[0].ExpiresAt; at != nil {
			credential.Set("expires_at", api.Stamp(*at))
		} else {
			credential.Set("expires_at", nil)
		}
		view.Set("credential", credential)
	}

	partner, err := partnerView(ctx, app)
	if err != nil {
		return nil, err
	}
	view.Set("partner", partner)

	return view, nil
}

// partnerView is PartnerClients::view: the client's id, where people return after
// connecting, and how many have it connected now; nil without a client.
func partnerView(ctx context.Context, app managed) (php.Value, error) {
	if app.OauthClientID == nil {
		return nil, nil
	}
	clients, err := db.Select[string](ctx, `select redirect_uris from public.oauth_clients where id = ?`, *app.OauthClientID)
	if err != nil {
		return nil, err
	}
	returns := php.List{}
	if len(clients) > 0 {
		value, _ := php.Decode([]byte(clients[0]))
		returns = append(returns, itemsOf(value)...)
	}
	connections, err := db.SelectOne[int64](ctx, `select count(*) from public.agent_connections where revoked_at is null and integration_application_id = ? and expires_at > ?`,
		app.ID, date.Now(ctx))
	if err != nil {
		return nil, err
	}
	partner := php.NewObject()
	partner.Set("client_id", *app.OauthClientID)
	partner.Set("redirect_uris", returns)
	partner.Set("connections", php.Int(connections))

	return partner, nil
}

// now is Laravel's `now()` as a model stores it: to the second.
func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

func deref(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}

func object(key string, value php.Value) *php.Object {
	out := php.NewObject()
	out.Set(key, value)

	return out
}

func itemsOf(value php.Value) php.List {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		out := make(php.List, 0, len(value.Keys))
		for _, key := range value.Keys {
			out = append(out, value.Values[key])
		}

		return out
	}

	return nil
}

func textsOf(value php.Value) []string {
	var out []string
	for _, item := range itemsOf(value) {
		if text, isText := item.(string); isText {
			out = append(out, text)
		}
	}

	return out
}

func texts(values []string) php.List {
	out := php.List{}
	for _, value := range values {
		out = append(out, value)
	}

	return out
}

func orEmpty(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

// plain is a PHP value as encoding/json writes it, for an audit event's details.
func plain(value php.Value) any {
	var out any
	_ = json.Unmarshal(php.Encode(value), &out)

	return out
}
