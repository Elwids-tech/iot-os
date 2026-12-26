package agents

import (
	"context"
	"strings"

	"go.laravel.com/db"

	"app/domain/authorization"
	"app/domain/devices"
	"app/support/php"
)

// A connection's reach (spec 044, ADR-063): one organization, as spec 004 made it, the
// person's organizations, or every organization for a super administrator. Only a
// connection of reach `organization` names its organization; on the others each tool
// call names the one it is for, and is decided when it is made.

const (
	reachOrganization = "organization"
	reachMember       = "member"
	reachPlatform     = "platform"
)

// reachedOrganization is an organization a call may run in.
type reachedOrganization struct {
	ID                 int64
	UUID               string
	Name               string
	Timezone           *string
	AgentAccessEnabled bool
}

// wide reports whether the call's connection covers more than one organization.
func (c *agentCall) wide() bool { return c.reach != reachOrganization }

// everywhere reports whether the call may reach organizations the person is not a
// member of: a platform connection whose person is still a super administrator.
func (c *agentCall) everywhere() bool { return c.reach == reachPlatform && c.user.IsSuperAdmin }

// reachSQL selects the organizations the call's connection may reach now, the ones
// with agent access off included: not deleted, the person can open it, and no
// administrator of it stopped the connection.
const reachSQL = `select o.id, o.uuid::text as uuid, o.name, o.timezone, o.agent_access_enabled
	from public.organizations o
	where o.deleted_at is null
	and (? or exists (select 1 from public.organization_user m where m.organization_id = o.id and m.user_id = ?))
	and not exists (select 1 from public.agent_connection_stops s where s.agent_connection_id = ? and s.organization_id = o.id)`

// reachable lists the organizations the call may run in now, and those the person can
// open whose agent access is off.
func reachable(ctx context.Context, call *agentCall) (on, off []reachedOrganization, err error) {
	found, err := db.Select[reachedOrganization](ctx, reachSQL+` order by o.name, o.id`, call.everywhere(), call.user.ID, call.connection)
	if err != nil {
		return nil, nil, err
	}
	for _, organization := range found {
		if organization.AgentAccessEnabled {
			on = append(on, organization)
		} else {
			off = append(off, organization)
		}
	}

	return on, off, nil
}

// reach finds the organization a call names, when the call may run in it now; nil
// when it does not exist, the person cannot open it, it was stopped, or agent access is
// off there, which all answer alike.
func reach(ctx context.Context, call *agentCall, named string) (*reachedOrganization, error) {
	if !isUUID(named) {
		return nil, nil
	}
	found, err := db.Select[reachedOrganization](ctx, reachSQL+` and o.uuid = ?::uuid and o.agent_access_enabled limit 1`,
		call.everywhere(), call.user.ID, call.connection, strings.ToLower(named))
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// in is the call as it runs in one organization.
func (c *agentCall) in(organization reachedOrganization) *agentCall {
	scoped := *c
	scoped.organizationID, scoped.organizationUUID, scoped.organizationName, scoped.timezone =
		organization.ID, organization.UUID, organization.Name, organization.Timezone

	return &scoped
}

// isUUID reports whether text is a UUID in its usual form.
func isUUID(text string) bool {
	if len(text) != 36 {
		return false
	}
	for i, r := range text {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}

	return true
}

const (
	// listOrganizations is the tool that lists what a wider connection may reach.
	listOrganizations = "list_organizations"
	// organizationArgument names the organization of a call on a wider connection.
	organizationArgument = "organization_uuid"
)

// toolPermissions are the permissions the tools need, as list_organizations reports
// them for each organization.
var toolPermissions = []string{"Device.view", "Dashboard.view", "Dashboard.create", "Dashboard.update",
	"DeviceProfile.view", "DeviceProfile.create", "DeviceProfile.update", "Device.manage", "Device.connections", "Threshold.manage", "Workflow.manage"}

// organizationRefusal is why a call on a wider connection has no organization.
type organizationRefusal struct {
	code    string
	message string
	details *php.Object
}

// organizationOf is the organization a call on a wider connection runs in: the one it
// names, or the only one it may reach when it names none.
func organizationOf(ctx context.Context, call *agentCall, named php.Value) (*reachedOrganization, *organizationRefusal, error) {
	if named != nil {
		text, _ := named.(string)
		found, err := reach(ctx, call, text)
		if err != nil || found != nil {
			return found, nil, err
		}

		return nil, &organizationRefusal{code: "not_found", message: "Not found, or you may not see it."}, nil
	}
	on, _, err := reachable(ctx, call)
	if err != nil {
		return nil, nil, err
	}
	switch len(on) {
	case 1:
		return &on[0], nil, nil
	case 0:
		return nil, &organizationRefusal{code: "not_found", message: "No organization allows agents for you now. Call list_organizations to see where agent access is off."}, nil
	}
	listed := php.List{}
	for _, organization := range on {
		listed = append(listed, ordered("uuid", organization.UUID, "name", organization.Name))
	}

	return nil, &organizationRefusal{code: "organization_required", message: "Name the organization with organization_uuid: this connection reaches several.",
		details: ordered("organizations", listed)}, nil
}

// runListOrganizations is list_organizations: where the connection may work now, what
// the person may do in each, and where agent access is off.
func runListOrganizations(ctx context.Context, call *agentCall) (*devices.AgentResult, error) {
	on, off, err := reachable(ctx, call)
	if err != nil {
		return nil, err
	}
	held, err := authorization.HeldBy(ctx, call.user.ID)
	if err != nil {
		return nil, err
	}
	listed, targets := php.List{}, []string{}
	for _, organization := range on {
		permissions := php.List{}
		for _, permission := range toolPermissions {
			if call.user.IsSuperAdmin || held.In(organization.ID, permission) {
				permissions = append(permissions, permission)
			}
		}
		var zone php.Value
		if organization.Timezone != nil {
			zone = *organization.Timezone
		}
		listed = append(listed, ordered("uuid", organization.UUID, "name", organization.Name, "time_zone", zone, "access", permissions))
		targets = append(targets, organization.UUID)
	}
	switchedOff := php.List{}
	for _, organization := range off {
		switchedOff = append(switchedOff, ordered("uuid", organization.UUID, "name", organization.Name))
	}

	return &devices.AgentResult{Data: ordered("organizations", listed, "switched_off", switchedOff), Targets: targets}, nil
}
