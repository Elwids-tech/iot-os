package adapters

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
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
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
)

// A platform MQTT source's device credentials (spec 041, Part 13e): AdapterController's
// credential, kit, rotate and revoke. The adapter manager is told each credential and
// answers with the broker's address and CA, which the connection kit carries: the
// settings as JSON, the CA and a quick start, zipped.

// quickstart is AdapterConnectionKit's quickstart.md.
const quickstart = "# Connect your manufacturer MQTT device\n\n1. Configure the hardware with the broker URL, username and password in device-config.json.\n2. Install ca.crt as the trusted broker CA; keep TLS hostname verification enabled. This is a server CA, not a client certificate.\n3. Keep the manufacturer's payload unchanged. Publish on an allowed topic listed in publish_topics, replacing wildcard levels with the device's real topic.\n4. Deploy the tested adapter and review your serial in its Devices step. Activate it to start storing readings under a virtual device ID.\n5. Verify both broker and publisher connectivity, then verify stored readings on the platform device.\n\nKeep this bundle private. Rotate or revoke this credential in the adapter's Connection step. A localhost endpoint works only on the machine hosting the broker; separate hardware needs a reachable administrator-configured hostname covered by its certificate.\n"

// kitInstructions is what the kit tells whoever configures the device.
const kitInstructions = "Configure the MQTT endpoint and server CA. Keep the manufacturer payload and topic structure unchanged."

// credentialRow is a device credential, its password still sealed.
type credentialRow struct {
	ID        int64
	UUID      string
	Adapter   int64
	Username  string
	Password  string
	RevokedAt *time.Time
}

// pathCredential is the credential the path names.
func pathCredential(ctx context.Context) (*credentialRow, error) {
	found, err := db.SelectOne[credentialRow](ctx, `select id, uuid::text as uuid, device_adapter_id as adapter, username, password, revoked_at
		from public.device_adapter_credentials where id = ?`, access.In(ctx).BoundAt("credential").ID)
	if err != nil {
		return nil, err
	}

	return &found, nil
}

// CreateCredential answers POST .../device-adapters/{adapter}/credentials: a new
// credential for a platform MQTT source, answered with its connection kit.
func CreateCredential(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	if adapter.sourceType() != "platform" {
		return api.Message(http.StatusUnprocessableEntity, "Vendor credentials are supplied by the manufacturer.")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"name", "required|string|max:255"}}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	password, err := authentication.RandomString(48)
	if err != nil {
		return web.Fail(err)
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return web.Fail(err)
	}
	now := wall(nowIn(ctx))
	created, err := db.SelectOne[credentialRow](ctx, `insert into public.device_adapter_credentials (uuid, organization_id, device_adapter_id, name, username, password, created_by, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, 'device-' || gen_random_uuid()::text, ?, ?, ?, ?)
		returning id, uuid::text as uuid, device_adapter_id as adapter, username, password, revoked_at`,
		adapter.OrganizationID, adapter.ID, fields.Values["name"], sealed, authentication.Current(r).ID, now, now)
	if err != nil {
		return web.Fail(err)
	}

	return kit(r, adapter, &created)
}

// CredentialKit answers POST .../credentials/{credential}/kit: the connection kit of a
// credential that is not revoked, downloaded again.
func CredentialKit(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	credential, err := pathCredential(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if credential.Adapter != adapter.ID || credential.RevokedAt != nil {
		return api.Message(http.StatusNotFound, "")
	}

	return kit(r, adapter, credential)
}

// RotateCredential answers POST .../credentials/{credential}/rotate: a new password,
// answered with the kit that carries it.
func RotateCredential(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	credential, err := pathCredential(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if credential.Adapter != adapter.ID || credential.RevokedAt != nil {
		return api.Message(http.StatusNotFound, "")
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return web.Fail(err)
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return web.Fail(err)
	}
	if _, err := db.Exec(ctx, `update public.device_adapter_credentials set password = ?, updated_at = ? where id = ?`, sealed, wall(nowIn(ctx)), credential.ID); err != nil {
		return web.Fail(err)
	}
	credential.Password = sealed

	return kit(r, adapter, credential)
}

// RevokeCredential answers POST .../credentials/{credential}/revoke: the manager told
// to refuse the credential, and the credential marked revoked (again, if it was).
func RevokeCredential(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	credential, err := pathCredential(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if credential.Adapter != adapter.ID {
		return api.Message(http.StatusNotFound, "")
	}
	found, refused, err := tenant(ctx, adapter.OrganizationID)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	payload, err := found.payload(ctx)
	if err != nil {
		return web.Fail(err)
	}
	body := php.NewObject()
	body.Set("tenant", payload)
	body.Set("username", credential.Username)
	if _, refused, err := manager.Post(ctx, "/revoke", body); refused != nil || err != nil {
		return answered(refused, err)
	}
	now := wall(nowIn(ctx))
	if _, err := db.Exec(ctx, `update public.device_adapter_credentials set revoked_at = ?,
		updated_at = case when revoked_at is distinct from ?::timestamp then ?::timestamp else updated_at end where id = ?`, now, now, now, credential.ID); err != nil {
		return web.Fail(err)
	}
	actor := authentication.Current(r).ID
	if err := audit.Record(ctx, audit.Entry{Action: "device.adapter.credential.revoked", Organization: &adapter.OrganizationID, Actor: &actor,
		SubjectUUID: adapter.UUID, Details: map[string]any{"credential_uuid": credential.UUID}}); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]bool{"revoked": true}})
}

// answered is a refusal PHP's AdapterManager aborts with, or the error behind a 500.
func answered(refused *web.Response, err error) *web.Response {
	if err != nil {
		return web.Fail(err)
	}

	return refused
}

// kit is AdapterController::kit: the manager told the credential, the tenant given the
// broker's address and CA it answers with, the download recorded, and the kit made.
func kit(r *web.Request, adapter *adapterRow, credential *credentialRow) *web.Response {
	ctx := r.Context()
	found, refused, err := tenant(ctx, adapter.OrganizationID)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	payload, err := found.payload(ctx)
	if err != nil {
		return web.Fail(err)
	}
	password, err := crypt.DecryptString(ctx, credential.Password)
	if err != nil {
		return web.Fail(err)
	}
	topics := get(adapter.source(), "topics")
	body := php.NewObject()
	body.Set("tenant", payload)
	body.Set("username", credential.Username)
	body.Set("password", password)
	body.Set("topics", topics)
	result, refused, err := manager.Post(ctx, "/credential", body)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	if err := ready(ctx, found.ID, result); err != nil {
		return web.Fail(err)
	}
	actor := authentication.Current(r).ID
	if err := audit.Record(ctx, audit.Entry{Action: "device.adapter.credential.downloaded", Organization: &adapter.OrganizationID, Actor: &actor,
		SubjectUUID: adapter.UUID, Details: map[string]any{"credential_uuid": credential.UUID}}); err != nil {
		return web.Fail(err)
	}
	configuration := spread(result)
	configuration.Set("credential_uuid", credential.UUID)
	configuration.Set("username", credential.Username)
	configuration.Set("password", password)
	configuration.Set("publish_topics", topics)
	configuration.Set("instructions", kitInstructions)
	made, err := connectionKit(configuration)
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", made)

	return answerWith(out).WithHeader("Cache-Control", "no-store, private").WithHeader("Pragma", "no-cache")
}

// ready is `$tenant->update([...broker_url and ca_certificate the manager answered,
// 'status' => 'ready'])`: only what changed is written, updated_at with it.
func ready(ctx context.Context, tenantID int64, result php.Value) error {
	current, err := db.SelectOne[struct {
		BrokerURL     *string
		CACertificate *string
		Status        string
	}](ctx, `select broker_url, ca_certificate, status from public.device_adapter_tenants where id = ?`, tenantID)
	if err != nil {
		return err
	}
	sets, args := []string{}, []any{}
	answer, _ := php.ObjectOf(result)
	for _, column := range []struct {
		name string
		was  *string
	}{{"broker_url", current.BrokerURL}, {"ca_certificate", current.CACertificate}} {
		if answer == nil {
			break
		}
		value, given := answer.Get(column.name)
		if !given {
			continue
		}
		bound, err := bind(value)
		if err != nil {
			return err
		}
		text, isText := bound.(string)
		if (bound == nil && column.was == nil) || (isText && column.was != nil && text == *column.was) {
			continue
		}
		sets, args = append(sets, column.name+" = ?"), append(args, bound)
	}
	if current.Status != "ready" {
		sets = append(sets, "status = 'ready'")
	}
	if len(sets) == 0 {
		return nil
	}
	sets, args = append(sets, "updated_at = ?"), append(args, wall(nowIn(ctx)), tenantID)
	query := `update public.device_adapter_tenants set `
	for i, set := range sets {
		if i > 0 {
			query += ", "
		}
		query += set
	}
	_, err = db.Exec(ctx, query+` where id = ?`, args...)

	return err
}

// connectionKit is AdapterConnectionKit::make: the configuration with the zip's name
// and the zip, base64-encoded.
func connectionKit(configuration *php.Object) (*php.Object, error) {
	certificate, isText := get(configuration, "ca_certificate").(string)
	if !isText {
		return nil, errNoCertificate
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(php.EncodeFlags(configuration, true, false)), "", "    "); err != nil {
		return nil, err
	}
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	for _, file := range []struct{ name, content string }{
		{"device-config.json", pretty.String()},
		{"ca.crt", certificate},
		{"quickstart.md", quickstart},
	} {
		writer, err := zipped.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := writer.Write([]byte(file.content)); err != nil {
			return nil, err
		}
	}
	if err := zipped.Close(); err != nil {
		return nil, err
	}
	made := spread(configuration)
	uuid, _ := get(configuration, "credential_uuid").(string)
	made.Set("filename", "device-connection-"+uuid+".zip")
	made.Set("archive_base64", base64.StdEncoding.EncodeToString(archive.Bytes()))

	return made, nil
}

// errNoCertificate is PHP's TypeError when the manager names no CA: a 500.
var errNoCertificate = errors.New("the adapter manager answered without a CA certificate")
