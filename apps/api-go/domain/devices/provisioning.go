package devices

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/broker"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Discovery provisioning (spec 041, Part 13j): DiscoveryController's writes. A Sparkplug
// connection registered and given its broker access, and a gateway registered on a
// ready connection and given its own; either given its access again. Broker-admin is
// asked through broker (BrokerProvisioner).

const sparkplugConnectionClass = `App\Domain\Devices\Models\SparkplugConnection`

func init() {
	access.Bind(access.Binding{Parameter: "connection", After: "sparkplug-connections", Table: "sparkplug_connections",
		Class: sparkplugConnectionClass, Organization: "organization_id"})
}

// connectionProvisionFailed is the diagnostic a connection keeps when broker-admin could
// not give it its access.
const connectionProvisionFailed = "Provisioning failed. Verify broker connectivity and management credentials, then retry."

// sparkplugName is the rule an Edge Node's and a group's identifier keep to.
const sparkplugName = `regex:/^[a-zA-Z0-9_.:-]+$/`

// madeTime is now as Eloquent stores a timestamp: to the second.
func madeTime(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// StoreSparkplugConnection answers POST /v1/organizations/{organization}/sparkplug-connections:
// a host application's connection registered, then provisioned as provision does.
func StoreSparkplugConnection(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := &api.Invalid{}
	judge := func(path, written string) {
		rules.Validate(fields, [][2]string{{path, written}}).EachMessage(invalid.Add)
	}
	judge("name", "required|string|max:255")
	judge("group_id", "required|string|max:128|"+sparkplugName)
	// unique:sparkplug_connections,group_id, after the rules before it, over every
	// organization's connections. Text only: PostgreSQL refuses to compare a number.
	if group, isText := fields.Values["group_id"].(string); isText && group != "" {
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.sparkplug_connections where group_id = ?)`, group)
		if err != nil {
			return web.Fail(err)
		}
		if taken {
			invalid.Add("group_id", "The group id has already been taken.")
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return web.Fail(err)
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return web.Fail(err)
	}
	made := uuid.NewString()
	now := madeTime(ctx)
	id, err := db.SelectOne[int64](ctx, `insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
		made, in.OrganizationID, fields.Values["name"], fields.Values["group_id"], "iot-host-"+made, "host-"+made, sealed, now, now)
	if err != nil {
		return web.Fail(err)
	}

	return provisionConnection(r, id)
}

// ProvisionSparkplugConnection answers POST /v1/organizations/{organization}/sparkplug-connections/{connection}/provision:
// the connection given its broker access again. A failure is kept on the connection as
// its diagnostic and answered 202, not refused.
func ProvisionSparkplugConnection(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	bound := in.BoundAt("connection")
	if bound.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
		return refused
	}

	return provisionConnection(r, bound.ID)
}

type connectionAccess struct {
	connectionView
	ID       int64
	Username string
	Password string
}

func provisionConnection(r *web.Request, id int64) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	connection, err := db.SelectOne[connectionAccess](ctx, `select id, uuid::text as uuid, name, group_id, host_id, status, diagnostic, username, password
		from public.sparkplug_connections where id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	// What failed is reported and kept as the connection's diagnostic.
	if failure := giveConnectionAccess(ctx, &connection); failure != nil {
		r.Report(failure)
		diagnostic := connectionProvisionFailed
		if err := setConnectionStatus(ctx, &connection, "failed", &diagnostic); err != nil {
			return web.Fail(err)
		}
	}
	organization := in.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "connection.provisioned", Organization: &organization, Actor: &in.User.ID,
		SubjectUUID: connection.UUID, Details: map[string]any{"status": connection.Status}}); err != nil {
		return web.Fail(err)
	}
	status := http.StatusAccepted
	if connection.Status == "ready" {
		status = http.StatusOK
	}

	return web.JSON(struct {
		Data connectionView `json:"data"`
	}{connection.connectionView}).WithStatus(status)
}

// giveConnectionAccess is BrokerProvisioner::connection: the host's access, then the
// connection ready and the runtime told.
func giveConnectionAccess(ctx context.Context, connection *connectionAccess) error {
	password, err := crypt.DecryptString(ctx, connection.Password)
	if err != nil {
		return err
	}
	if err := broker.Connection(ctx, connection.Username, password, connection.GroupID, connection.HostID); err != nil {
		return err
	}
	if err := setConnectionStatus(ctx, connection, "ready", nil); err != nil {
		return err
	}
	payload := php.NewObject()
	payload.Set("connection_uuid", connection.UUID)

	return enqueueDeviceMessage(ctx, "connection.changed.v1", payload, madeTime(ctx))
}

// setConnectionStatus is Eloquent's update: nothing is written, updated_at included,
// when nothing changes.
func setConnectionStatus(ctx context.Context, connection *connectionAccess, status string, diagnostic *string) error {
	same := connection.Status == status && ((connection.Diagnostic == nil) == (diagnostic == nil)) &&
		(diagnostic == nil || *connection.Diagnostic == *diagnostic)
	if same {
		return nil
	}
	if _, err := db.Exec(ctx, `update public.sparkplug_connections set status = ?, diagnostic = ?, updated_at = ? where id = ?`,
		status, diagnostic, madeTime(ctx), connection.ID); err != nil {
		return err
	}
	connection.Status, connection.Diagnostic = status, diagnostic

	return nil
}

// StoreSparkplugGateway answers POST /v1/organizations/{organization}/gateways: an Edge
// Node registered on one of the organization's ready connections, with credentials of
// its own, and given its broker access. A refusal from broker-admin leaves the gateway
// registered.
func StoreSparkplugGateway(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"connection_uuid", "required|uuid"}, {"name", "required|string|max:255"}, {"edge_node_id", "required|string|max:128|" + sparkplugName},
	}); invalid.Any() {
		return invalid.Response()
	}
	connections, err := db.Select[struct {
		ID      int64
		Status  string
		GroupID string
		HostID  string
	}](ctx, `select id, status, group_id, host_id from public.sparkplug_connections where organization_id = ? and uuid = ?::uuid limit 1`,
		in.OrganizationID, fields.Values["connection_uuid"])
	if err != nil {
		return web.Fail(err)
	}
	if len(connections) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+sparkplugConnectionClass+"].")
	}
	connection := connections[0]
	if connection.Status != "ready" {
		return api.Message(http.StatusUnprocessableEntity, "Provision the connection first.")
	}
	if len(connection.GroupID) >= len("adapters-") && connection.GroupID[:len("adapters-")] == "adapters-" {
		return api.Message(http.StatusUnprocessableEntity, "This connection belongs to the device adapters. Register gateways on a connection of your own.")
	}
	edgeNode, _ := fields.Values["edge_node_id"].(string)
	taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.sparkplug_gateways where sparkplug_connection_id = ? and edge_node_id = ?)`,
		connection.ID, edgeNode)
	if err != nil {
		return web.Fail(err)
	}
	if taken {
		return api.Message(http.StatusUnprocessableEntity, "This Edge Node is already registered.")
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return web.Fail(err)
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return web.Fail(err)
	}
	made := uuid.NewString()
	now := madeTime(ctx)
	id, err := db.SelectOne[int64](ctx, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, username, password, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
		made, in.OrganizationID, connection.ID, fields.Values["name"], edgeNode, "edge-"+made, sealed, now, now)
	if err != nil {
		return web.Fail(err)
	}
	if refused := gatewayAccess(ctx, "edge-"+made, password, connection.GroupID, edgeNode, connection.HostID); refused != nil {
		return refused
	}
	organization := in.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "gateway.registered", Organization: &organization, Actor: &in.User.ID, SubjectUUID: made}); err != nil {
		return web.Fail(err)
	}

	return gatewayAnswer(ctx, id, http.StatusCreated)
}

// ProvisionSparkplugGateway answers POST /v1/organizations/{organization}/gateways/{gateway}/provision:
// a gateway with platform-managed credentials given its broker access again.
func ProvisionSparkplugGateway(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	bound := in.BoundAt("gateway")
	if bound.OrganizationID != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
		return refused
	}
	gateway, err := db.SelectOne[struct {
		UUID       string
		EdgeNodeID string
		Username   *string
		Password   *string
		GroupID    string
		HostID     string
	}](ctx, `select gateway.uuid::text as uuid, gateway.edge_node_id, gateway.username, gateway.password, connection.group_id, connection.host_id
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = ?`, bound.ID)
	if err != nil {
		return web.Fail(err)
	}
	var password string
	if gateway.Password != nil {
		if password, err = crypt.DecryptString(ctx, *gateway.Password); err != nil {
			return web.Fail(err)
		}
	}
	// `$gateway->username && $gateway->password`: PHP's truth, "0" false.
	truthy := func(text string) bool { return text != "" && text != "0" }
	if gateway.Username == nil || !truthy(*gateway.Username) || !truthy(password) {
		return api.Message(http.StatusUnprocessableEntity, "This source has no platform-managed gateway credentials.")
	}
	if refused := gatewayAccess(ctx, *gateway.Username, password, gateway.GroupID, gateway.EdgeNodeID, gateway.HostID); refused != nil {
		return refused
	}
	organization := in.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "gateway.provisioned", Organization: &organization, Actor: &in.User.ID, SubjectUUID: gateway.UUID}); err != nil {
		return web.Fail(err)
	}

	return gatewayAnswer(ctx, bound.ID, http.StatusOK)
}

// gatewayAccess asks broker-admin for an Edge Node's access: its refusal is the 503
// PHP aborts with; a broker-admin that cannot be reached is a server error.
func gatewayAccess(ctx context.Context, username, password, groupID, edgeNode, hostID string) *web.Response {
	err := broker.Gateway(ctx, username, password, groupID, edgeNode, hostID)
	var unavailable *broker.Unavailable
	if errors.As(err, &unavailable) {
		return api.Message(http.StatusServiceUnavailable, unavailable.Message)
	}
	if err != nil {
		return web.Fail(err)
	}

	return nil
}

// gatewayAnswer is the gateway as DeviceView::gateway shows it.
func gatewayAnswer(ctx context.Context, id int64, status int) *web.Response {
	set, err := loadGateways(ctx, []int64{id})
	if err != nil {
		return web.Fail(err)
	}
	gateway, found := set.gateways[id]
	if !found {
		return web.Fail(errors.New("the gateway is gone"))
	}

	return web.JSON(struct {
		Data *Gateway `json:"data"`
	}{set.view(gateway, date.Now(ctx))}).WithStatus(status)
}
