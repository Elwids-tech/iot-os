package devices

import (
	"context"
	"errors"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/broker"
	"app/support/php"
)

// Reprovisioned is what devices:reprovision-broker did: the connections and managed
// gateways given their access again, and a line for each broker-admin refused.
type Reprovisioned struct {
	Connections, Gateways int
	Failed                []string
}

// ReprovisionBroker gives every Sparkplug connection, and every gateway with managed
// credentials, its broker access again without new passwords (the PHP application's
// ReprovisionBroker command): a connection is ready afterwards and its change queued for
// the runtime. One identity broker-admin refuses is noted and the rest still go, as on
// a fresh broker; one it cannot be asked at all stops the run, as in PHP.
func ReprovisionBroker(ctx context.Context) (Reprovisioned, error) {
	var done Reprovisioned
	connections, err := db.Select[struct {
		ID                 int64
		UUID               string
		Username, Password string
		GroupID, HostID    string
	}](ctx, `select id, uuid::text as uuid, username, password, group_id, host_id from public.sparkplug_connections order by id`)
	if err != nil {
		return done, err
	}
	refused := func(label string, err error) (bool, error) {
		var unavailable *broker.Unavailable
		if errors.As(err, &unavailable) {
			done.Failed = append(done.Failed, label+": "+unavailable.Message)

			return false, nil
		}

		return err == nil, err
	}
	for _, connection := range connections {
		password, err := crypt.DecryptString(ctx, connection.Password)
		if err != nil {
			return done, err
		}
		ok, err := refused("connection "+connection.UUID, reprovisionConnection(ctx, connection.ID, connection.UUID, connection.Username, password,
			connection.GroupID, connection.HostID))
		if err != nil {
			return done, err
		}
		if ok {
			done.Connections++
		}
		gateways, err := db.Select[struct {
			UUID               string
			EdgeNodeID         string
			Username, Password *string
		}](ctx, `select uuid::text as uuid, edge_node_id, username, password from public.sparkplug_gateways where sparkplug_connection_id = ? order by id`,
			connection.ID)
		if err != nil {
			return done, err
		}
		for _, gateway := range gateways {
			// Auto-discovered sources can have no managed credentials.
			if gateway.Username == nil || *gateway.Username == "" || gateway.Password == nil {
				continue
			}
			password, err := crypt.DecryptString(ctx, *gateway.Password)
			if err != nil {
				return done, err
			}
			if password == "" {
				continue
			}
			ok, err := refused("gateway "+gateway.UUID, broker.Gateway(ctx, *gateway.Username, password, connection.GroupID, gateway.EdgeNodeID, connection.HostID))
			if err != nil {
				return done, err
			}
			if ok {
				done.Gateways++
			}
		}
	}

	return done, nil
}

// reprovisionConnection is BrokerProvisioner::connection: the access, then the
// connection ready (saved only when that changes it) and its change queued.
func reprovisionConnection(ctx context.Context, id int64, uuid, username, password, groupID, hostID string) error {
	if err := broker.Connection(ctx, username, password, groupID, hostID); err != nil {
		return err
	}
	now := date.Now(ctx).UTC()
	if _, err := db.Exec(ctx, `update public.sparkplug_connections set status = 'ready', diagnostic = null, updated_at = ?
		where id = ? and (status is distinct from 'ready' or diagnostic is not null)`, now.Truncate(time.Second), id); err != nil {
		return err
	}
	payload := php.NewObject()
	payload.Set("connection_uuid", uuid)

	return enqueueDeviceMessage(ctx, "connection.changed.v1", payload, now)
}
