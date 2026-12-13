package devices

import (
	"context"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/support/php"
)

// What moving devices to another organization (spec 031) asks of the device domain:
// what brings each device's messages in (Pipes::for), whether its history reaches back
// past its own moves (EarlierReadings), and what an automation names (WorkflowRewrite).
// The move domain (app/domain/devicemoves) puts these together.

// MovePipe is Pipes::for as the move review uses it: the kind and name of what brings
// a device's messages in, the organization that owns it, and the key the review groups
// devices by (`<kind>:<adapter or gateway id>`).
type MovePipe struct {
	Kind, Name, OwnerOrganizationName string
	Key                               string
}

// MoveSource is how one device of a move reports: its pipe, or, for a device directly
// connected through an onboarding gateway (which moves with it), that gateway's name.
type MoveSource struct {
	Pipe *MovePipe
	// Direct is the onboarding gateway's name, when the device has no pipe and is directly
	// connected.
	Direct *string
}

// MoveSources is Pipes::for for the devices of one organization, by device id: an
// adapter installation's adapter first, else the gateway behind the device's source,
// that gateway's adapter for an adapters connection, and none for an onboarding one.
func MoveSources(ctx context.Context, organization int64, organizationName string, ids []int64) (map[int64]MoveSource, error) {
	found := map[int64]MoveSource{}
	if len(ids) == 0 {
		return found, nil
	}
	installed, err := first[adapterRow](ctx, `select installation.device_id as owner, `+adapterColumns+`
		from public.device_installations installation
		join public.device_adapter_candidates physical on physical.id = installation.device_adapter_candidate_id
		join public.device_adapters adapter on adapter.id = physical.device_adapter_id
		where installation.device_id in (?) and installation.ended_at is null order by installation.id`, ids,
		func(a adapterRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}
	type behind struct {
		DeviceID       int64
		GatewayID      int64
		GatewayName    string
		OrganizationID int64
		GroupID        string
	}
	gateways, err := first[behind](ctx, `select device.id as device_id, gateway.id as gateway_id, gateway.name as gateway_name,
		gateway.organization_id, connection.group_id
		from public.devices device
		join public.device_discovery_candidates source on source.id = device.device_discovery_candidate_id
		join public.sparkplug_gateways gateway on gateway.id = source.sparkplug_gateway_id
		join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where device.id in (?)`, ids, func(b behind) int64 { return b.DeviceID })
	if err != nil {
		return nil, err
	}
	var gatewayIDs []int64
	for _, gateway := range gateways {
		gatewayIDs = append(gatewayIDs, gateway.GatewayID)
	}
	publishers, err := first[adapterRow](ctx, `select adapter.sparkplug_gateway_id as owner, `+adapterColumns+`
		from public.device_adapters adapter where adapter.sparkplug_gateway_id in (?) order by adapter.id`, gatewayIDs,
		func(a adapterRow) int64 { return a.Owner })
	if err != nil {
		return nil, err
	}

	// The names of the other organizations that own a pipe, deleted ones included.
	var owners []int64
	for _, adapter := range installed {
		owners = append(owners, adapter.OrganizationID)
	}
	for _, adapter := range publishers {
		owners = append(owners, adapter.OrganizationID)
	}
	for _, gateway := range gateways {
		owners = append(owners, gateway.OrganizationID)
	}
	type named struct {
		ID   int64
		Name string
	}
	names, err := first[named](ctx, `select id, name from public.organizations where id in (?)`, owners, func(n named) int64 { return n.ID })
	if err != nil {
		return nil, err
	}
	owner := func(id int64) string {
		if id == organization {
			return organizationName
		}

		return names[id].Name
	}
	adapterPipe := func(adapter adapterRow) *MovePipe {
		return &MovePipe{Kind: "adapter", Name: adapter.Name, OwnerOrganizationName: owner(adapter.OrganizationID), Key: "adapter:" + strconv.FormatInt(adapter.ID, 10)}
	}

	for _, id := range ids {
		var source MoveSource
		gateway, hasGateway := gateways[id]
		switch adapter, fed := installed[id]; {
		case fed:
			source.Pipe = adapterPipe(adapter)
		case !hasGateway:
		case strings.HasPrefix(gateway.GroupID, "adapters-"):
			if adapter, found := publishers[gateway.GatewayID]; found {
				source.Pipe = adapterPipe(adapter)
			}
		case strings.HasPrefix(gateway.GroupID, "onboarding-"):
		default:
			source.Pipe = &MovePipe{Kind: "gateway", Name: gateway.GatewayName, OwnerOrganizationName: owner(gateway.OrganizationID),
				Key: "gateway:" + strconv.FormatInt(gateway.GatewayID, 10)}
		}
		if source.Pipe == nil && hasGateway && strings.HasPrefix(gateway.GroupID, "onboarding-") {
			name := gateway.GatewayName
			source.Direct = &name
		}
		found[id] = source
	}

	return found, nil
}

// ReachesEarlier is EarlierReadings::reachesEarlier: whether the device's history reaches
// any device before it.
func ReachesEarlier(ctx context.Context, device ReadingDevice) (bool, error) {
	steps, err := chain(ctx, device)
	if err != nil {
		return false, err
	}
	for _, step := range steps {
		if step.read {
			return true, nil
		}
	}

	return false, nil
}

// ReturnsTo is EarlierReadings::returnsTo: whether the device, or one before it, was in
// the organization, so that moved there it reconnects to the readings recorded there.
func ReturnsTo(ctx context.Context, device, organization int64) (bool, error) {
	seen := map[int64]bool{device: true}
	link, err := linkTo(ctx, device)
	if err != nil {
		return false, err
	}
	for hops := 1; link != nil && hops <= maxHops; hops++ {
		if link.SourceOrganizationID == organization {
			return true, nil
		}
		if seen[link.PredecessorDeviceID] {
			return false, nil
		}
		seen[link.PredecessorDeviceID] = true
		if link, err = linkTo(ctx, link.PredecessorDeviceID); err != nil {
			return false, err
		}
	}

	return false, nil
}

// SameBillingAccount is Pipes::sameAccount: whether two organizations share a billing
// account; never for a deleted one.
func SameBillingAccount(ctx context.Context, first, second int64) (bool, error) {
	return sameBillingAccount(ctx, first, second)
}

// WorkflowDevices is WorkflowRewrite::devices: the device UUIDs an automation's bindings
// name, each once, in order.
func WorkflowDevices(graph *php.Object) []string { return boundDevices(graph) }

// WorkflowCommands is WorkflowRewrite::commands: whether a node of the automation sends
// device commands.
func WorkflowCommands(graph *php.Object) bool {
	nodes, _ := graph.Get("nodes")
	list, isArray := php.ObjectOf(nodes)
	if !isArray {
		return false
	}
	for _, key := range list.Keys {
		if node, isNode := php.ObjectOf(list.Values[key]); isNode {
			if kind, _ := node.Get("type"); kind == commandKind {
				return true
			}
		}
	}

	return false
}

// AutomationSwitches is CarriedItems::settings: whether automations are turned on in the
// organization, and whether their actions are stopped. Without a settings row they are
// off.
func AutomationSwitches(ctx context.Context, organization int64) (enabled, stopped bool, err error) {
	rows, err := db.Select[struct{ Enabled, Stopped bool }](ctx, `select enabled, stopped from public.automation_settings where organization_id = ?`, organization)
	if err != nil || len(rows) == 0 {
		return false, false, err
	}

	return rows[0].Enabled, rows[0].Stopped, nil
}
