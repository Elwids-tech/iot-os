package adapters

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A connection's server certificate accepted, its write sign-in given or taken away, and
// its writing switch (spec 038 FR-012, spec 040, ADR-056): AdapterConnectionController's
// acceptCertificate, setWriteSignIn, clearWriteSignIn and writing, over Connections.
// Each redeploys, as they run, the data sources reading through the connection that the
// change concerns.

// connectionSource is a data source reading through a connection that runs a revision
// and has not failed.
type connectionSource struct {
	ID      int64
	UUID    string
	Status  string
	Applied string
}

func connectionSources(ctx context.Context, connection int64) ([]connectionSource, error) {
	return db.Select[connectionSource](ctx, `select id, uuid::text as uuid, status, applied_revision_uuid::text as applied from public.device_adapters
		where adapter_connection_id = ? and applied_revision_uuid is not null and status <> 'failed' order by id`, connection)
}

// writeSources is BuildingWrites::redeploy's choice: nothing for a paused connection,
// otherwise the data sources whose running point map has a command.
func writeSources(ctx context.Context, connection int64, state string) ([]connectionSource, error) {
	if state == "paused" {
		return nil, nil
	}
	sources, err := connectionSources(ctx, connection)
	if err != nil {
		return nil, err
	}
	chosen := []connectionSource{}
	for _, source := range sources {
		revision, err := db.Select[string](ctx, `select definition::text from public.device_adapter_revisions where uuid = ?::uuid limit 1`, source.Applied)
		if err != nil {
			return nil, err
		}
		if len(revision) == 0 {
			continue
		}
		if len(mapCommands(get(get(decoded(&revision[0]), "source"), "point_map"))) > 0 {
			chosen = append(chosen, source)
		}
	}

	return chosen, nil
}

// followAttempts is how often a data source still being deployed is waited for, ten
// seconds apart.
const followAttempts = 30

// redeployWrites is BuildingWrites::redeploy: the data sources with command points
// deployed again, as they run, after a switch was turned or the write sign-in changed,
// so the adapter gains or loses the sign-in with it. One being deployed right now may
// have read the connection before this change: FollowWriteSwitches deploys it again once
// that deployment is over. It answers the data sources it concerns, by UUID.
func redeployWrites(ctx context.Context, connection int64, state string, actor int64, attempt int) (php.List, error) {
	sources, err := writeSources(ctx, connection, state)
	if err != nil {
		return nil, err
	}
	var free []int64
	busy := false
	uuids := php.List{}
	for _, source := range sources {
		uuids = append(uuids, source.UUID)
		if source.Status == "pending" {
			busy = true
		} else {
			free = append(free, source.ID)
		}
	}
	if len(free) > 0 {
		if err := RedeployOnce(ctx, free, actor); err != nil {
			return nil, err
		}
	}
	if busy && attempt < followAttempts {
		if _, err := queue.OnConnection(settings.From(ctx).AdapterQueueConnection).Delay(10*time.Second).Dispatch(ctx,
			FollowWriteSwitches{Connection: connection, Actor: actor, Attempt: attempt + 1}); err != nil {
			return nil, err
		}
	}

	return uuids, nil
}

// redeployOrganizationWrites redeploys, after the organization's building writes switch
// was turned, the data sources of each connection with a write sign-in: they gain or lose
// it with the switch.
func redeployOrganizationWrites(ctx context.Context, organization, actor int64) error {
	connections, err := db.Select[struct {
		ID    int64
		State string
	}](ctx, `select id, state from public.adapter_connections where organization_id = ? and write_identity is not null order by id`, organization)
	if err != nil {
		return err
	}
	for _, connection := range connections {
		if _, err := redeployWrites(ctx, connection.ID, connection.State, actor, 0); err != nil {
			return err
		}
	}

	return nil
}

// RedeployEveryWriter does as redeployOrganizationWrites for every organization, after the
// platform's switch was turned (spec 049, FR-016). It comes last in the transaction that
// turns it: a deployment reads the switch when it runs.
func RedeployEveryWriter(ctx context.Context, actor int64) error {
	organizations, err := db.Select[int64](ctx, `select distinct organization_id from public.adapter_connections where write_identity is not null order by organization_id`)
	if err != nil {
		return err
	}
	for _, organization := range organizations {
		if err := redeployOrganizationWrites(ctx, organization, actor); err != nil {
			return err
		}
	}

	return nil
}

// FollowWriteSwitches is the PHP job of that name on the device-adapters queue: the data
// sources that were being deployed when a writing switch was turned or the write sign-in
// changed, deployed again.
type FollowWriteSwitches struct {
	Connection int64 `json:"connectionId"`
	Actor      int64 `json:"actorId"`
	Attempt    int   `json:"attempt"`
}

func (FollowWriteSwitches) JobOptions() queue.Options {
	return queue.Options{Queue: "device-adapters", Tries: 1}
}

func (j FollowWriteSwitches) Handle(ctx context.Context) error {
	state, err := db.Select[string](ctx, `select state from public.adapter_connections where id = ?`, j.Connection)
	if err != nil || len(state) == 0 {
		return err
	}
	_, err = redeployWrites(ctx, j.Connection, state[0], j.Actor, j.Attempt)

	return err
}

// AcceptServerCertificate answers POST .../adapter-connections/{connection}/server-certificate/accept:
// the certificate waiting for review trusted, by its fingerprint. A connection waiting
// for trust, or stopped for a changed certificate, is a draft again.
func AcceptServerCertificate(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"fingerprint", "required|string|max:200"}}); invalid.Any() {
		return invalid.Response()
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	pending := stored(connection.PendingCert)
	sent := strings.ToLower(strings.ReplaceAll(fields.Values["fingerprint"].(string), ":", ""))
	waiting, isText := get(pending, "fingerprint").(string)
	if connection.PendingCert == nil || len(pending.Keys) == 0 || !isText || subtle.ConstantTimeCompare([]byte(waiting), []byte(sent)) != 1 {
		return api.Message(http.StatusConflict, "That is not the certificate waiting for review. Ask the server again.")
	}
	actor := authentication.Current(r).ID
	accepted := spread(pending)
	// `$pending + [...]`: a key the pending certificate has already is kept.
	if _, has := accepted.Get("accepted_by"); !has {
		accepted.Set("accepted_by", php.Int(actor))
	}
	if _, has := accepted.Get("accepted_at"); !has {
		accepted.Set("accepted_at", nowIn(ctx).Format("2006-01-02T15:04:05-07:00"))
	}
	state := connection.State
	if state == "awaiting_trust" || state == "stopped" {
		state = "draft"
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set server_certificate = ?, pending_server_certificate = null, state = ?,
			updated_by = ?, updated_at = ? where id = ?`,
			php.EncodeStored(php.Array(accepted), false), state, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}
		// Data sources already collecting through it start again with the accepted
		// certificate (FR-012, T078): their applied revisions are redeployed as they are.
		redeploy, err := connectionSources(ctx, connection.ID)
		if err != nil {
			return err
		}
		redeployed := php.List{}
		ids := []int64{}
		for _, source := range redeploy {
			redeployed = append(redeployed, source.UUID)
			ids = append(ids, source.ID)
		}
		if err := connectionAudit(ctx, "server_certificate_accepted", connection, actor, map[string]any{
			"fingerprint": waiting, "subject": get(pending, "subject"), "redeployed": redeployed}); err != nil {
			return err
		}
		if len(ids) > 0 && state != "paused" {
			return RedeployOnce(ctx, ids, actor)
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}

// writeSignInRules are Connections::setWriteSignIn's rules.
var writeSignInRules = [][2]string{
	{"identity", "required|in:username,certificate"},
	{"username", "sometimes|nullable|string|max:255"},
	{"password", "sometimes|nullable|string|max:255"},
	{"user_certificate", "sometimes|nullable|string|max:16384"},
	{"user_private_key", "sometimes|nullable|string|max:16384"},
}

// SetWriteSignIn answers PUT .../adapter-connections/{connection}/write-sign-in: the
// name and password, or the certificate, the connection writes with. A secret left out
// keeps the stored one when the kind of sign-in is unchanged.
func SetWriteSignIn(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage, authorization.DeviceWriteAccess); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	fields := only(input.JSON(r), append([]string{"identity"}, connectionSecrets...))
	invalid := rules.Validate(fields, writeSignInRules)
	if invalid.Any() {
		out := &api.Invalid{}
		invalid.EachMessage(func(field, message string) {
			if field == "identity" && message == "The selected identity is invalid." {
				message = "A connection writes as a named user or with a certificate, never anonymously."
			}
			out.Add(field, message)
		})

		return out.Response()
	}
	identity := fields.Values["identity"].(string)
	stored := php.NewObject()
	if connection.WriteIdentity != nil && *connection.WriteIdentity == identity {
		if stored, err = openArray(ctx, connection.WriteSecrets); err != nil {
			return web.Fail(err)
		}
	}
	keys := []string{"user_certificate", "user_private_key"}
	if identity == "username" {
		keys = []string{"username", "password"}
	}
	secrets := php.NewObject()
	count := 0
	for _, key := range keys {
		value := get(stored, key)
		if sent := fields.Values[key]; filled(sent) {
			value = sent
		}
		secrets.Set(key, value)
		if filled(value) {
			count++
		}
	}
	if count != 2 {
		if identity == "username" {
			return api.Message(http.StatusUnprocessableEntity, "Enter the user name and password the server lets write.")
		}

		return api.Message(http.StatusUnprocessableEntity, "Add the certificate the server lets write and its private key.")
	}
	if identity == "certificate" {
		certificate, _ := secrets.Values["user_certificate"].(string)
		key, _ := secrets.Values["user_private_key"].(string)
		if !readableCertificate(certificate) || !readableKey(key) {
			return api.Message(http.StatusUnprocessableEntity, "The certificate and key must be PEM.")
		}
	}
	actor := authentication.Current(r).ID
	// Eloquent writes only what changed: the secrets compare as the JSON they hold.
	was, err := openArray(ctx, connection.WriteSecrets)
	if err != nil {
		return web.Fail(err)
	}
	secretsChanged := connection.WriteSecrets == nil || php.EncodeStored(php.Array(was), false) != php.EncodeStored(php.Array(secrets), false)
	changed := secretsChanged || connection.WriteIdentity == nil || *connection.WriteIdentity != identity
	sealed, err := sealArray(ctx, secrets)
	if err != nil {
		return web.Fail(err)
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set write_identity = ?,
			write_secrets = case when ?::bool then ? else write_secrets end, updated_by = ?,
			updated_at = case when ?::bool or updated_by is distinct from ? then ?::timestamp else updated_at end where id = ?`,
			identity, secretsChanged, sealed, actor, changed, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}

		redeployed, err := redeployWrites(ctx, connection.ID, connection.State, actor, 0)
		if err != nil {
			return err
		}

		return connectionAudit(ctx, "write_sign_in_changed", connection, actor, map[string]any{"identity": identity, "redeployed": redeployed})
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}

// ClearWriteSignIn answers DELETE .../adapter-connections/{connection}/write-sign-in:
// the write sign-in taken away, and writing with it.
func ClearWriteSignIn(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage, authorization.DeviceWriteAccess); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	if connection.WriteIdentity == nil {
		return connectionAnswer(ctx, connection.ID, http.StatusOK)
	}
	// `unset($status['write'])`: the rest of what the runtime reported stays.
	var status any
	if connection.Status != nil {
		if value, isJSON := php.Decode([]byte(*connection.Status)); isJSON && value != nil {
			if array, isArray := php.ObjectOf(value); isArray {
				kept := spread(array)
				kept.Delete("write")
				status = php.EncodeStored(php.Array(kept), false)
			} else {
				status = *connection.Status
			}
		}
	}
	actor := authentication.Current(r).ID
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set write_identity = null, write_secrets = null, write_enabled = false,
			status = ?, updated_by = ?, updated_at = ? where id = ?`, status, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}
		redeployed, err := redeployWrites(ctx, connection.ID, connection.State, actor, 0)
		if err != nil {
			return err
		}
		if err := connectionAudit(ctx, "write_sign_in_removed", connection, actor, map[string]any{"redeployed": redeployed}); err != nil {
			return err
		}
		if connection.WriteEnabled {
			return connectionAudit(ctx, "writing_turned_off", connection, actor, map[string]any{"because": "write_sign_in_removed"})
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}

// SetWriting answers PUT .../adapter-connections/{connection}/writing: the connection's
// own writing switch, one of three. Turning it on needs a write sign-in.
func SetWriting(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage, authorization.DeviceWriteAccess); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"enabled", "required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	enabled := rules.Truthy(fields.Values["enabled"])
	if enabled && connection.WriteIdentity == nil {
		return api.Message(http.StatusUnprocessableEntity, "Give the connection a write sign-in before turning writing on.")
	}
	if connection.WriteEnabled == enabled {
		return connectionAnswer(ctx, connection.ID, http.StatusOK)
	}
	actor := authentication.Current(r).ID
	action := "writing_turned_off"
	if enabled {
		action = "writing_turned_on"
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set write_enabled = ?, updated_by = ?, updated_at = ? where id = ?`,
			enabled, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}

		redeployed, err := redeployWrites(ctx, connection.ID, connection.State, actor, 0)
		if err != nil {
			return err
		}

		return connectionAudit(ctx, action, connection, actor, map[string]any{"redeployed": redeployed})
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}
