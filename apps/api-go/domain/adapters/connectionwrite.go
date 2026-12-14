package adapters

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/conformance"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// A connection's server certificate accepted, its write sign-in given or taken away, and
// its writing switch (spec 038 FR-012, spec 040, ADR-056): AdapterConnectionController's
// acceptCertificate, setWriteSignIn, clearWriteSignIn and writing, over Connections.
//
// Each may redeploy the OPC UA data sources reading through the connection, and this
// build does not deploy OPC UA data sources yet (OPCUADeployments). Where PHP would
// redeploy one, the request is refused before anything changes: connectionRedeploys
// names that point, for the OPC UA deployments to replace with RedeployOnce.

// connectionRedeploys refuses a change that would redeploy data sources, which are all
// OPC UA ones on an adapter connection.
func connectionRedeploys(uuids []string) *web.Response {
	if len(uuids) == 0 {
		return nil
	}

	return conformance.Refuse(OPCUADeployments, conformance.NotPorted)
}

// AcceptedRedeploys is what accepting a connection's server certificate redeploys, as
// Connections::acceptCertificate picks it: the data sources reading through it that run
// a revision and have not failed, by UUID.
func AcceptedRedeploys(ctx context.Context, connection int64) ([]string, error) {
	return db.Select[string](ctx, `select uuid::text from public.device_adapters
		where adapter_connection_id = ? and applied_revision_uuid is not null and status <> 'failed' order by id`, connection)
}

// WriteRedeploys is BuildingWrites::redeploy's choice: nothing for a paused connection,
// otherwise the running data sources whose running point map has a command, by UUID.
func WriteRedeploys(ctx context.Context, connection int64, state string) ([]string, error) {
	if state == "paused" {
		return []string{}, nil
	}
	adapters, err := db.Select[struct {
		ID      int64
		UUID    string
		Applied string
	}](ctx, `select id, uuid::text as uuid, applied_revision_uuid::text as applied from public.device_adapters
		where adapter_connection_id = ? and applied_revision_uuid is not null and status <> 'failed' order by id`, connection)
	if err != nil {
		return nil, err
	}
	uuids := []string{}
	for _, adapter := range adapters {
		revision, err := db.Select[string](ctx, `select definition::text from public.device_adapter_revisions where uuid = ?::uuid limit 1`, adapter.Applied)
		if err != nil {
			return nil, err
		}
		if len(revision) == 0 {
			continue
		}
		definition := decoded(&revision[0])
		if len(mapCommands(get(get(definition, "source"), "point_map"))) > 0 {
			uuids = append(uuids, adapter.UUID)
		}
	}

	return uuids, nil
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
	redeploy, err := AcceptedRedeploys(ctx, connection.ID)
	if err != nil {
		return web.Fail(err)
	}
	if state != "paused" {
		if refused := connectionRedeploys(redeploy); refused != nil {
			return refused
		}
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set server_certificate = ?, pending_server_certificate = null, state = ?,
			updated_by = ?, updated_at = ? where id = ?`,
			php.EncodeStored(php.Array(accepted), false), state, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}
		redeployed := php.List{}
		for _, uuid := range redeploy {
			redeployed = append(redeployed, uuid)
		}

		return connectionAudit(ctx, "server_certificate_accepted", connection, actor, map[string]any{
			"fingerprint": waiting, "subject": get(pending, "subject"), "redeployed": redeployed})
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
		// openssl_x509_read warns on text that is not a certificate: a 500 in PHP.
		if !readableCertificate(certificate) {
			return web.Fail(errNotCertificate)
		}
		if !readableKey(key) {
			return api.Message(http.StatusUnprocessableEntity, "The certificate and key must be PEM.")
		}
	}
	redeploy, err := WriteRedeploys(ctx, connection.ID, connection.State)
	if err != nil {
		return web.Fail(err)
	}
	if refused := connectionRedeploys(redeploy); refused != nil {
		return refused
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

		return connectionAudit(ctx, "write_sign_in_changed", connection, actor, map[string]any{"identity": identity, "redeployed": listOf(redeploy)})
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
	redeploy, err := WriteRedeploys(ctx, connection.ID, connection.State)
	if err != nil {
		return web.Fail(err)
	}
	if refused := connectionRedeploys(redeploy); refused != nil {
		return refused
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
		if err := connectionAudit(ctx, "write_sign_in_removed", connection, actor, map[string]any{"redeployed": listOf(redeploy)}); err != nil {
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
	redeploy, err := WriteRedeploys(ctx, connection.ID, connection.State)
	if err != nil {
		return web.Fail(err)
	}
	if refused := connectionRedeploys(redeploy); refused != nil {
		return refused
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

		return connectionAudit(ctx, action, connection, actor, map[string]any{"redeployed": listOf(redeploy)})
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}

// listOf is a list of UUIDs as the audit log keeps it: a JSON list, empty included.
func listOf(uuids []string) php.List {
	out := php.List{}
	for _, uuid := range uuids {
		out = append(out, uuid)
	}

	return out
}
