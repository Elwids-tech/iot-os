package adapters

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// tenantRow is an organization's adapter tenant: its MQTT endpoint in the adapter
// manager, with the two secrets PHP keeps encrypted.
type tenantRow struct {
	ID                   int64
	UUID                 string
	ListenPort           int64
	RuntimeToken         string
	IngressAdminPassword string
}

// tenant is AdapterService::tenant: the organization's tenant, made with the next free
// port when it has none (the organizations locked, so two are never given one port).
// A refusal is PHP's answer when every port is taken.
func tenant(ctx context.Context, organization int64) (*tenantRow, *web.Response, error) {
	var found *tenantRow
	var refused *web.Response
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations order by id for update`); err != nil {
			return err
		}
		rows, err := db.Select[tenantRow](ctx, `select id, uuid::text as uuid, listen_port, runtime_token, ingress_admin_password
			from public.device_adapter_tenants where organization_id = ? limit 1`, organization)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			found = &rows[0]

			return nil
		}
		config := settings.From(ctx)
		highest, err := db.SelectOne[*int64](ctx, `select max(listen_port) from public.device_adapter_tenants`)
		if err != nil {
			return err
		}
		port := int64(config.AdapterPortBase)
		if highest != nil && *highest+1 > port {
			port = *highest + 1
		}
		if port > int64(config.AdapterPortLimit) {
			refused = api.Message(http.StatusServiceUnavailable, "Tenant MQTT endpoint capacity reached.")

			return nil
		}
		token, err := authentication.RandomString(64)
		if err != nil {
			return err
		}
		password, err := authentication.RandomString(64)
		if err != nil {
			return err
		}
		sealedToken, err := crypt.EncryptString(ctx, token)
		if err != nil {
			return err
		}
		sealedPassword, err := crypt.EncryptString(ctx, password)
		if err != nil {
			return err
		}
		now := wall(nowIn(ctx))
		created, err := db.SelectOne[tenantRow](ctx, `insert into public.device_adapter_tenants (uuid, organization_id, listen_port, runtime_token, ingress_admin_password, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, listen_port, runtime_token, ingress_admin_password`,
			organization, port, sealedToken, sealedPassword, now, now)
		found = &created

		return err
	})

	return found, refused, err
}

// payload is AdapterService::tenantPayload: what the manager is told of the tenant,
// its secrets opened.
func (t *tenantRow) payload(ctx context.Context) (*php.Object, error) {
	token, err := crypt.DecryptString(ctx, t.RuntimeToken)
	if err != nil {
		return nil, err
	}
	password, err := crypt.DecryptString(ctx, t.IngressAdminPassword)
	if err != nil {
		return nil, err
	}
	out := php.NewObject()
	out.Set("uuid", t.UUID)
	out.Set("listen_port", php.Int(t.ListenPort))
	out.Set("runtime_token", token)
	out.Set("ingress_admin_password", password)

	return out, nil
}

// nowIn is the request's time, as the database keeps it: UTC, whole seconds.
func nowIn(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }
