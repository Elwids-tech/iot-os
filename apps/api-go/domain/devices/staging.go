package devices

import (
	"context"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/domain/broker"
	"app/support/php"
)

// What the deployment commands (deployment:activate-staging) ask of devices, each in a
// transaction of its own, as the PHP command calls the services outside one.

// SaveDraft is DeviceConfigurationService::saveDraft: the device's draft replaced at the
// revision given.
func SaveDraft(ctx context.Context, device, revision, actor int64, draft *php.Object) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		return saveDraft(ctx, device, revision, actor, draft)
	})
}

// Activate is DeviceConfigurationService::activate of the draft at the revision given;
// the device limit's warnings go out once it commits.
func Activate(ctx context.Context, device, revision, actor int64) error {
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		warned, err = activate(ctx, device, revision, actor, "")

		return err
	})
	if err != nil {
		return err
	}

	return warned.afterCommit(ctx)
}

// RequestLifecycle is DeviceLifecycleService::request: a configured device resumed or
// stopped under the operation UUID.
func RequestLifecycle(ctx context.Context, device, actor int64, operationUUID, target string, expected int64) error {
	var warned *deviceLimitCheck
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		warned, err = requestLifecycle(ctx, device, &actor, operationUUID, target, expected)

		return err
	})
	if err != nil {
		return err
	}

	return warned.afterCommit(ctx)
}

// ProvisionConnection is BrokerProvisioner::connection of the connection with the id:
// the host's broker access, the connection ready and the runtime told.
func ProvisionConnection(ctx context.Context, id int64) error {
	connection, err := db.SelectOne[connectionAccess](ctx, `select id, uuid::text as uuid, name, group_id, host_id, status, diagnostic, username, password
		from public.sparkplug_connections where id = ?`, id)
	if err != nil {
		return err
	}

	return giveConnectionAccess(ctx, &connection)
}

// ProvisionGateway is BrokerProvisioner::gateway of the gateway with the id: its Edge
// Node's broker access.
func ProvisionGateway(ctx context.Context, id int64) error {
	gateway, err := db.SelectOne[struct {
		EdgeNodeID string
		Username   *string
		Password   *string
		GroupID    string
		HostID     string
	}](ctx, `select gateway.edge_node_id, gateway.username, gateway.password, connection.group_id, connection.host_id
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = ?`, id)
	if err != nil {
		return err
	}
	var username, password string
	if gateway.Username != nil {
		username = *gateway.Username
	}
	if gateway.Password != nil {
		if password, err = crypt.DecryptString(ctx, *gateway.Password); err != nil {
			return err
		}
	}

	return broker.Gateway(ctx, username, password, gateway.GroupID, gateway.EdgeNodeID, gateway.HostID)
}
