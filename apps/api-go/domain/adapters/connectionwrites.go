package adapters

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// OPC UA connections saved, deleted, paused and resumed (spec 041, Part 13f):
// AdapterConnectionController with Connections. Secrets are write-only: a change that
// leaves one out keeps the stored value. Each connection gets a certificate of the
// platform's own, self-signed for five years.

// connectionSecrets are the secrets a person may send.
var connectionSecrets = []string{"username", "password", "user_certificate", "user_private_key"}

// connectionSettings are what AdapterConnectionController::settings takes from a request.
var connectionSettings = append([]string{"name", "endpoint_url", "security_policy", "security_mode", "unencrypted_confirmed", "identity"}, connectionSecrets...)

// certificateDays is how long a platform certificate lasts: five years.
const certificateDays = 1826

// endpointShape is the endpoint_url rule's `#^opc\.tcp://[^/@\s:]+(:\d{1,5})?(/\S*)?$#i`
// (PHP's `$` also matches before a final line break).
var endpointShape = regexp.MustCompile(`(?i)^opc\.tcp://[^/@\s:]+(:\d{1,5})?(/\S*)?\n?\z`)

// only is `$request->only($keys)`: the keys the request has, in the order asked for.
func only(fields *php.Object, keys []string) *php.Object {
	out := php.NewObject()
	for _, key := range keys {
		if value, given := fields.Get(key); given {
			out.Set(key, value)
		}
	}

	return out
}

// connectionInput is Connections::validate: Laravel's rules first, then the checks
// that answer with one message. existing is nil when a connection is made.
func connectionInput(ctx context.Context, organization int64, fields *php.Object, existing *connectionRow, stored *php.Object) (*api.Invalid, *web.Response, error) {
	invalid := &api.Invalid{}
	merge := func(found *api.Invalid) {
		for _, field := range found.Fields() {
			for _, message := range found.Messages(field) {
				invalid.Add(field, message)
			}
		}
	}
	merge(rules.Validate(fields, [][2]string{{"name", "required|string|min:1|max:120"}}))
	if name, isText := fields.Values["name"].(string); isText && rules.Required(name) {
		query, args := `select count(*) from public.adapter_connections where name = ? and organization_id = ?`, []any{name, organization}
		if existing != nil {
			query, args = query+` and id <> ?`, append(args, existing.ID)
		}
		taken, err := db.SelectOne[int64](ctx, query, args...)
		if err != nil {
			return nil, nil, err
		}
		if taken > 0 {
			invalid.Add("name", "The name has already been taken.")
		}
	}
	merge(rules.Validate(fields, [][2]string{{"endpoint_url", "required|string|max:512"}}))
	if value, given := fields.Get("endpoint_url"); given && rules.Required(value) {
		if text, isText := value.(string); !isText || !endpointShape.MatchString(text) {
			invalid.Add("endpoint_url", "Use an opc.tcp:// address such as opc.tcp://bms.example.com:4840, without a user name or password in it.")
		}
	}
	merge(rules.Validate(fields, [][2]string{
		{"security_policy", "required|in:None,Basic256Sha256,Aes128_Sha256_RsaOaep,Aes256_Sha256_RsaPss"},
		{"security_mode", "required|in:None,Sign,SignAndEncrypt"},
		{"unencrypted_confirmed", "sometimes|boolean"},
		{"identity", "required|in:anonymous,username,certificate"},
		{"username", "sometimes|nullable|string|max:255"},
		{"password", "sometimes|nullable|string|max:255"},
		{"user_certificate", "sometimes|nullable|string|max:16384"},
		{"user_private_key", "sometimes|nullable|string|max:16384"},
	}))
	if invalid.Any() {
		return invalid, nil, nil
	}
	policy, mode, identity := fields.Values["security_policy"], fields.Values["security_mode"], fields.Values["identity"]
	if (policy == "None") != (mode == "None") {
		return nil, api.Message(http.StatusUnprocessableEntity, `Choose "None" for both the security policy and the mode, or neither.`), nil
	}
	if policy == "None" && (existing == nil || existing.SecurityPolicy != "None") && !rules.Truthy(fields.Values["unencrypted_confirmed"]) {
		return nil, api.Message(http.StatusUnprocessableEntity, "Confirm that values and sign-in may travel unencrypted."), nil
	}
	given := func(key string) php.Value { return or(fields.Values[key], get(stored, key)) }
	switch identity {
	case "username":
		if !filled(given("username")) || !filled(given("password")) {
			return nil, api.Message(http.StatusUnprocessableEntity, "Enter the user name and password the server expects."), nil
		}
	case "certificate":
		if !filled(given("user_certificate")) || !filled(given("user_private_key")) {
			return nil, api.Message(http.StatusUnprocessableEntity, "Add the user certificate and its private key."), nil
		}
		if filled(fields.Values["user_certificate"]) {
			certificate, _ := fields.Values["user_certificate"].(string)
			key, _ := given("user_private_key").(string)
			// openssl_x509_read warns on text that is not a certificate: a 500 in PHP.
			if !readableCertificate(certificate) {
				return nil, nil, errNotCertificate
			}
			if !readableKey(key) {
				return nil, api.Message(http.StatusUnprocessableEntity, "The user certificate and key must be PEM."), nil
			}
		}
	}

	return nil, nil, nil
}

// errNotCertificate is PHP's warning for a user certificate that is not PEM.
var errNotCertificate = errors.New("the user certificate is not PEM")

// readableCertificate is openssl_x509_read on PEM text.
func readableCertificate(text string) bool {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return false
	}
	_, err := x509.ParseCertificate(block.Bytes)

	return err == nil
}

// readableKey is openssl_pkey_get_private on PEM text without a passphrase.
func readableKey(text string) bool {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return false
	}
	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return true
	}
	if _, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return true
	}
	_, err := x509.ParseECPrivateKey(block.Bytes)

	return err == nil
}

// duplicate is Connections::refuseDuplicate: another connection of the organization
// that reaches the same server the same way.
func duplicate(ctx context.Context, organization int64, fields *php.Object, except int64) (*web.Response, error) {
	twins, err := db.Select[string](ctx, `select name from public.adapter_connections where organization_id = ? and endpoint_url = ? and security_policy = ?
		and security_mode = ? and identity = ? and id <> ? order by id limit 1`,
		organization, fields.Values["endpoint_url"], fields.Values["security_policy"], fields.Values["security_mode"], fields.Values["identity"], except)
	if err != nil || len(twins) == 0 {
		return nil, err
	}

	return api.Message(http.StatusUnprocessableEntity, `The connection "`+twins[0]+`" already reaches this server the same way. Use it instead.`), nil
}

// mergedSecrets is Connections::secrets: the stored secrets with those sent, without
// those the identity does not use, and without nulls.
func mergedSecrets(current *php.Object, fields *php.Object) *php.Object {
	out := spread(current)
	for _, key := range connectionSecrets {
		if value, given := fields.Get(key); given {
			out.Set(key, value)
		}
	}
	identity := fields.Values["identity"]
	if identity != "username" {
		out.Delete("password")
	}
	if identity != "certificate" {
		out.Delete("user_certificate")
		out.Delete("user_private_key")
	}
	kept := php.NewObject()
	for _, key := range out.Keys {
		if out.Values[key] != nil {
			kept.Set(key, out.Values[key])
		}
	}

	return kept
}

// sealArray is the `encrypted:array` cast: the array as JSON, encrypted.
func sealArray(ctx context.Context, array *php.Object) (string, error) {
	return crypt.EncryptString(ctx, php.EncodeStored(php.Array(array), false))
}

// connectionSettingsOf is Connections::settings, what the audit log keeps.
func connectionSettingsOf(c *connectionRow) map[string]any {
	return map[string]any{"name": c.Name, "endpoint_url": c.EndpointURL, "security_policy": c.SecurityPolicy, "security_mode": c.SecurityMode,
		"identity": c.Identity, "state": c.State}
}

// connectionAudit is Connections::audit: `device.adapter_connection.<action>`, with the
// connection's name.
func connectionAudit(ctx context.Context, action string, c *connectionRow, actor int64, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	details["name"] = c.Name
	organization := c.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "device.adapter_connection." + action, Organization: &organization, Actor: &actor,
		SubjectUUID: c.UUID, Details: details})
}

// connectionByID reads one connection again.
func connectionByID(ctx context.Context, id int64) (*connectionRow, error) {
	found, err := connectionsWhere(ctx, `c.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errGone
	}

	return &found[0], nil
}

// connectionAnswer is `['data' => $connection->view()]`, with status.
func connectionAnswer(ctx context.Context, id int64, status int) *web.Response {
	fresh, err := connectionByID(ctx, id)
	if err != nil {
		return failed(err)
	}
	view, err := connectionView(ctx, fresh)
	if err != nil {
		return web.Fail(err)
	}

	return data(view).WithStatus(status)
}

// platformCertificate is Connections::platformCertificate: a self-signed RSA 2048
// certificate for five years, with the application URI a server checks the client by.
func platformCertificate(organizationUUID, organizationName, connection string, now time.Time) (certificate, key string, expires time.Time, err error) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", time.Time{}, err
	}
	uri, err := url.Parse("urn:iot-os:" + organizationUUID + ":opcua:" + connection)
	if err != nil {
		return "", "", time.Time{}, err
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return "", "", time.Time{}, err
	}
	public, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		return "", "", time.Time{}, err
	}
	var spki struct {
		Algorithm pkix.AlgorithmIdentifier
		Key       asn1.BitString
	}
	if _, err := asn1.Unmarshal(public, &spki); err != nil {
		return "", "", time.Time{}, err
	}
	keyID := sha1.Sum(spki.Key.Bytes)
	subject := pkix.Name{CommonName: "IoT OS OPC UA connector"}
	if limited := php.Limit(organizationName, 60); limited != "" {
		subject.Organization = []string{limited}
	}
	expires = now.AddDate(0, 0, certificateDays)
	template := &x509.Certificate{
		SerialNumber:          serial.Add(serial, big.NewInt(1)),
		Subject:               subject,
		Issuer:                subject,
		NotBefore:             now,
		NotAfter:              expires,
		BasicConstraintsValid: true,
		IsCA:                  false,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment | x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		URIs:                  []*url.URL{uri},
		SubjectKeyId:          keyID[:],
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		return "", "", time.Time{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return "", "", time.Time{}, err
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})), expires, nil
}

// CreateConnection answers POST .../adapter-connections: a connection saved as a draft,
// with the platform's certificate for it.
func CreateConnection(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceManage); refused != nil {
		return refused
	}
	ctx := r.Context()
	organization := access.In(ctx).OrganizationID
	fields := only(input.JSON(r), connectionSettings)
	invalid, refused, err := connectionInput(ctx, organization, fields, nil, php.NewObject())
	if err != nil {
		return web.Fail(err)
	}
	if invalid != nil {
		return invalid.Response()
	}
	if refused != nil {
		return refused
	}
	most := settings.From(ctx).OPCUAConnections
	count, err := db.SelectOne[int64](ctx, `select count(*) from public.adapter_connections where organization_id = ?`, organization)
	if err != nil {
		return web.Fail(err)
	}
	if count >= int64(most) {
		return api.Message(http.StatusUnprocessableEntity, "This organization has reached its limit of "+strconv.Itoa(most)+" OPC UA connections.")
	}
	if refused, err := duplicate(ctx, organization, fields, 0); refused != nil || err != nil {
		return answered(refused, err)
	}
	owner, err := db.SelectOne[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.organizations where id = ?`, organization)
	if err != nil {
		return web.Fail(err)
	}
	actor := authentication.Current(r).ID
	var made int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		uuid, err := db.SelectOne[string](ctx, `select gen_random_uuid()::text`)
		if err != nil {
			return err
		}
		now := nowIn(ctx)
		certificate, key, expires, err := platformCertificate(owner.UUID, owner.Name, uuid, now)
		if err != nil {
			return err
		}
		secrets := mergedSecrets(php.NewObject(), fields)
		secrets.Set("client_private_key", key)
		sealed, err := sealArray(ctx, secrets)
		if err != nil {
			return err
		}
		var confirmedBy any
		if fields.Values["security_policy"] == "None" {
			confirmedBy = actor
		}
		made, err = db.SelectOne[int64](ctx, `insert into public.adapter_connections (uuid, organization_id, protocol, name, endpoint_url, runs_at, security_policy, security_mode,
				unencrypted_confirmed_by, identity, secrets, client_certificate, client_certificate_expires_at, state, created_by, updated_by, created_at, updated_at)
			values (?, ?, 'opcua', ?, ?, 'platform', ?, ?, ?, ?, ?, ?, ?, 'draft', ?, ?, ?, ?) returning id`,
			uuid, organization, fields.Values["name"], fields.Values["endpoint_url"], fields.Values["security_policy"], fields.Values["security_mode"],
			confirmedBy, fields.Values["identity"], sealed, certificate, wall(expires), actor, actor, wall(now), wall(now))
		if err != nil {
			return err
		}
		created, err := connectionByID(ctx, made)
		if err != nil {
			return err
		}

		return connectionAudit(ctx, "created", created, actor, connectionSettingsOf(created))
	})
	if err != nil {
		return failed(err)
	}

	return connectionAnswer(ctx, made, http.StatusCreated)
}

// UpdateConnection answers PUT .../adapter-connections/{connection}: what was sent
// changes, the rest stays; another server, sign-in or security makes it a draft again.
func UpdateConnection(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	sent := only(input.JSON(r), connectionSettings)
	// `$input + $connection->only([...])`: what was not sent is what is saved.
	fields := spread(sent)
	for key, value := range map[string]string{"name": connection.Name, "endpoint_url": connection.EndpointURL, "security_policy": connection.SecurityPolicy,
		"security_mode": connection.SecurityMode, "identity": connection.Identity} {
		if _, given := fields.Get(key); !given {
			fields.Set(key, value)
		}
	}
	stored, err := openArray(ctx, &connection.Secrets)
	if err != nil {
		return web.Fail(err)
	}
	invalid, refused, err := connectionInput(ctx, connection.OrganizationID, fields, connection, stored)
	if err != nil {
		return web.Fail(err)
	}
	if invalid != nil {
		return invalid.Response()
	}
	if refused != nil {
		return refused
	}
	if refused, err := duplicate(ctx, connection.OrganizationID, fields, connection.ID); refused != nil || err != nil {
		return answered(refused, err)
	}
	actor := authentication.Current(r).ID
	credentialsChanged := false
	for _, key := range connectionSecrets {
		if _, given := sent.Get(key); given {
			credentialsChanged = true
		}
	}
	name, _ := fields.Values["name"].(string)
	endpoint, _ := fields.Values["endpoint_url"].(string)
	policy, _ := fields.Values["security_policy"].(string)
	mode, _ := fields.Values["security_mode"].(string)
	identity, _ := fields.Values["identity"].(string)
	secrets := mergedSecrets(stored, fields)
	sets, args := []string{}, []any{}
	set := func(column string, value any) { sets, args = append(sets, column+" = ?"), append(args, value) }
	if name != connection.Name {
		set("name", name)
	}
	if endpoint != connection.EndpointURL {
		set("endpoint_url", endpoint)
		// Another server: its certificate is reviewed again.
		if connection.ServerCert != nil {
			set("server_certificate", nil)
		}
		if connection.PendingCert != nil {
			set("pending_server_certificate", nil)
		}
	}
	if policy != connection.SecurityPolicy {
		set("security_policy", policy)
		if policy == "None" && (connection.UnencryptedBy == nil || *connection.UnencryptedBy != actor) {
			set("unencrypted_confirmed_by", actor)
		}
	}
	if mode != connection.SecurityMode {
		set("security_mode", mode)
	}
	if identity != connection.Identity {
		set("identity", identity)
	}
	if php.EncodeCanonical(php.Array(secrets)) != php.EncodeCanonical(php.Array(stored)) {
		sealed, err := sealArray(ctx, secrets)
		if err != nil {
			return web.Fail(err)
		}
		set("secrets", sealed)
	}
	changed := endpoint != connection.EndpointURL || policy != connection.SecurityPolicy || mode != connection.SecurityMode || identity != connection.Identity
	if changed || credentialsChanged {
		state := "draft"
		if connection.State == "paused" {
			state = "paused"
		}
		if state != connection.State {
			set("state", state)
		}
	}
	if updatedBy, err := db.SelectOne[*int64](ctx, `select updated_by from public.adapter_connections where id = ?`, connection.ID); err != nil {
		return web.Fail(err)
	} else if updatedBy == nil || *updatedBy != actor {
		set("updated_by", actor)
	}
	before := connectionSettingsOf(connection)
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if len(sets) > 0 {
			query := `update public.adapter_connections set `
			for _, one := range sets {
				query += one + ", "
			}
			if _, err := db.Exec(ctx, query+`updated_at = ? where id = ?`, append(args, wall(nowIn(ctx)), connection.ID)...); err != nil {
				return err
			}
		}
		after, err := connectionByID(ctx, connection.ID)
		if err != nil {
			return err
		}
		if !sameSettings(before, connectionSettingsOf(after)) {
			if err := connectionAudit(ctx, "changed", after, actor, map[string]any{"before": before, "after": connectionSettingsOf(after)}); err != nil {
				return err
			}
		}
		if credentialsChanged {
			return connectionAudit(ctx, "credentials_changed", after, actor, map[string]any{"identity": after.Identity})
		}

		return nil
	})
	if err != nil {
		return failed(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}

// sameSettings is `$before === $after` for two settings arrays.
func sameSettings(a, b map[string]any) bool {
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}

	return len(a) == len(b)
}

// DeleteConnection answers DELETE .../adapter-connections/{connection}, refused while a
// data source reads through it.
func DeleteConnection(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	used, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_adapters where adapter_connection_id = ?)`, connection.ID)
	if err != nil {
		return web.Fail(err)
	}
	if used {
		return api.Message(http.StatusConflict, "A data source reads through this connection. Remove the data source first.")
	}
	actor := authentication.Current(r).ID
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := connectionAudit(ctx, "deleted", connection, actor, connectionSettingsOf(connection)); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `delete from public.adapter_connections where id = ?`, connection.ID)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// PauseConnection answers POST .../adapter-connections/{connection}/pause.
func PauseConnection(r *web.Request) *web.Response {
	return switchConnection(r, "paused")
}

// ResumeConnection answers POST .../adapter-connections/{connection}/resume: a paused
// connection is a draft again.
func ResumeConnection(r *web.Request) *web.Response {
	return switchConnection(r, "resumed")
}

// switchConnection pauses or resumes a connection, as Connections::pause and ::resume.
func switchConnection(r *web.Request, action string) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	state := "paused"
	if action == "resumed" {
		if connection.State != "paused" {
			return api.Message(http.StatusConflict, "The connection is not paused.")
		}
		state = "draft"
	}
	actor := authentication.Current(r).ID
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.adapter_connections set state = ?, updated_by = ?,
			updated_at = case when state is distinct from ? or updated_by is distinct from ? then ?::timestamp else updated_at end where id = ?`,
			state, actor, state, actor, wall(nowIn(ctx)), connection.ID); err != nil {
			return err
		}

		return connectionAudit(ctx, action, connection, actor, nil)
	})
	if err != nil {
		return web.Fail(err)
	}

	return connectionAnswer(ctx, connection.ID, http.StatusOK)
}
