// Package devicemoves moves devices to another organization of the same billing
// account (spec 031), as the PHP application's DeviceMoveController does: where a
// person may move an organization's devices (MoveTargets), what a move would do
// (MovePreview, with CarriedItems for the dashboards and automations that use the
// devices), and a move as one person sees it (MoveView). Every route needs
// `Device.move` in the route's organization, the source; the review also needs it in
// the target.
package devicemoves

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/billing"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// moveClass is the PHP model a missing move's 404 names.
const moveClass = `App\Domain\Devices\Models\DeviceMove`

func init() {
	access.Bind(access.Binding{Parameter: "move", After: "device-moves", Table: "device_moves", Class: moveClass})
}

// person is who acts, with the organizations they belong to and what they hold in each
// (the capabilities DeviceAuthorization, DagAuthorization and DashboardAccess answer
// for any organization).
type person struct {
	user    *authentication.User
	held    authorization.Held
	members map[int64]bool
}

func personOf(ctx context.Context, user *authentication.User) (*person, error) {
	held, err := authorization.HeldBy(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	// `$user->organizations()`: deleted organizations are no one's.
	ids, err := db.Select[int64](ctx, `select membership.organization_id from public.organization_user membership
		join public.organizations organization on organization.id = membership.organization_id and organization.deleted_at is null
		where membership.user_id = ?`, user.ID)
	if err != nil {
		return nil, err
	}
	members := map[int64]bool{}
	for _, id := range ids {
		members[id] = true
	}

	return &person{user: user, held: held, members: members}, nil
}

// member is whether the person belongs to the organization; a super administrator
// belongs to every one.
func (p *person) member(organization int64) bool {
	return p.user.IsSuperAdmin || p.members[organization]
}

// can is a capability: a member holding the permission there, or a super administrator.
func (p *person) can(organization int64, permission string) bool {
	return p.member(organization) && (p.user.IsSuperAdmin || p.held.In(organization, permission))
}

// organizationRow is an organization as a move names it.
type organizationRow struct {
	ID               int64
	UUID             string
	Name             string
	BillingAccountID *int64
}

const organizationColumns = `id, uuid::text as uuid, name, billing_account_id`

// Targets answers `GET .../device-move-targets` (MoveTargets::for): the other
// organizations of the billing account where the person holds `Device.move`, by name,
// and `new_organization` for an owner of the account with room for another one.
func Targets(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceMove); refused != nil {
		return refused
	}
	answer, err := targets(ctx, in)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return runtime.JSON(answer)
}

func targets(ctx context.Context, in *access.Context) (*php.Object, error) {
	answer := php.NewObject()
	accounts, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `select account.id, account.uuid::text as uuid from public.billing_accounts account
		join public.organizations organization on organization.billing_account_id = account.id
		where organization.id = ? and account.deleted_at is null`, in.OrganizationID)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		answer.Set("data", php.List{})

		return answer, nil
	}
	account := accounts[0]
	others, err := db.Select[organizationRow](ctx, `select `+organizationColumns+` from public.organizations
		where billing_account_id = ? and id <> ? and deleted_at is null order by name, id`, account.ID, in.OrganizationID)
	if err != nil {
		return nil, err
	}
	mover, err := personOf(ctx, in.User)
	if err != nil {
		return nil, err
	}
	data := php.List{}
	for _, other := range others {
		if mover.can(other.ID, authorization.DeviceMove) {
			target := php.NewObject()
			target.Set("uuid", other.UUID)
			target.Set("name", other.Name)
			data = append(data, target)
		}
	}
	answer.Set("data", data)

	owner, err := db.Select[int](ctx, `select 1 from public.billing_account_owners where billing_account_id = ? and user_id = ? limit 1`, account.ID, in.User.ID)
	if err != nil {
		return nil, err
	}
	if len(owner) > 0 {
		limit, err := billing.AllowanceOf(ctx, account.ID, "organizations")
		if err != nil {
			return nil, err
		}
		count, err := db.SelectOne[int64](ctx, `select count(*) from public.organizations where billing_account_id = ? and deleted_at is null`, account.ID)
		if err != nil {
			return nil, err
		}
		if limit == nil || count < *limit {
			room := php.NewObject()
			room.Set("billing_account_uuid", account.UUID)
			answer.Set("new_organization", room)
		}
	}

	return answer, nil
}

// moveRow is a move as its view reads it.
type moveRow struct {
	ID                   int64
	UUID                 string
	SourceOrganizationID int64
	TargetOrganizationID int64
	MoverID              int64
	Status               string
	FailureReason        *string
	ConfirmedAt          time.Time
	CutoverAt            *time.Time
}

// Show answers `GET .../device-moves/{move}`: a move of this organization, on either
// side, for its mover or a member holding `Device.move` here.
func Show(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	bound := in.BoundAt("move")
	if bound == nil {
		return api.Message(http.StatusNotFound, "")
	}
	move, err := db.SelectOne[moveRow](ctx, `select id, uuid::text as uuid, source_organization_id, target_organization_id, mover_id, status,
		failure_reason, confirmed_at, cutover_at from public.device_moves where id = ?`, bound.ID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if in.OrganizationID != move.SourceOrganizationID && in.OrganizationID != move.TargetOrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if move.MoverID != in.User.ID {
		if refused := access.Authorize(ctx, authorization.DeviceMove); refused != nil {
			return refused
		}
	}
	view, err := moveView(ctx, move, in.User)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer)
}

// moveView is MoveView::for: a move as one person sees it. Each side is named, but only
// a member of an organization sees its UUIDs: predecessors and what stayed or was
// archived to members of the source, successors and what moved or was copied, and how
// they arrived, to members of the target.
func moveView(ctx context.Context, move moveRow, user *authentication.User) (*php.Object, error) {
	viewer, err := personOf(ctx, user)
	if err != nil {
		return nil, err
	}
	sides, err := db.Select[organizationRow](ctx, `select `+organizationColumns+` from public.organizations where id in (?, ?)`,
		move.SourceOrganizationID, move.TargetOrganizationID)
	if err != nil {
		return nil, err
	}
	var source, target *organizationRow
	for i := range sides {
		if sides[i].ID == move.SourceOrganizationID {
			source = &sides[i]
		}
		if sides[i].ID == move.TargetOrganizationID {
			target = &sides[i]
		}
	}
	inSource := source != nil && viewer.member(source.ID)
	inTarget := target != nil && viewer.member(target.ID)

	rows, err := db.Select[struct {
		Name                string
		State               string
		WasActive           bool
		ArrivesActive       bool
		PredecessorUUID     string
		PredecessorName     string
		SuccessorUUID       *string
		SuccessorName       *string
		SuccessorDeployment *string
		SuccessorLifecycle  *string
		SuccessorDiagnostic *string
	}](ctx, `select row.name, row.state, row.was_active, row.arrives_active,
		predecessor.uuid::text as predecessor_uuid, predecessor.name as predecessor_name,
		successor.uuid::text as successor_uuid, successor.name as successor_name, successor.deployment_status as successor_deployment,
		successor.lifecycle as successor_lifecycle, successor.diagnostic as successor_diagnostic
		from public.device_move_devices row
		join public.devices predecessor on predecessor.id = row.predecessor_device_id
		left join public.devices successor on successor.id = row.successor_device_id
		where row.device_move_id = ? order by row.id`, move.ID)
	if err != nil {
		return nil, err
	}
	attention := php.List{}
	shown := php.List{}
	stopping := 0
	for _, row := range rows {
		if row.State == "stopping" {
			stopping++
		}
		var state, reason php.Value
		if row.SuccessorUUID != nil {
			// MoveView::successorState.
			switch {
			case *row.SuccessorDeployment == "pending":
				state = "pending"
			case *row.SuccessorDeployment == "failed":
				state, reason = "failed", textOrNull(row.SuccessorDiagnostic)
			case *row.SuccessorLifecycle == "active":
				state = "active"
			case row.ArrivesActive && row.SuccessorDiagnostic != nil:
				state, reason = "failed", *row.SuccessorDiagnostic
			default:
				state = "inactive"
			}
			if inTarget && (state == "inactive" || state == "failed") && row.WasActive {
				needed := php.NewObject()
				needed.Set("kind", "device")
				needed.Set("uuid", *row.SuccessorUUID)
				needed.Set("name", *row.SuccessorName)
				if reason == nil {
					needed.Set("reason", "Activate it in "+target.Name+".")
				} else {
					needed.Set("reason", reason)
				}
				attention = append(attention, needed)
			}
		}
		device := php.NewObject()
		device.Set("predecessor_uuid", when(inSource, row.PredecessorUUID))
		var successorUUID php.Value
		if inTarget && row.SuccessorUUID != nil {
			successorUUID = *row.SuccessorUUID
		}
		device.Set("successor_uuid", successorUUID)
		switch {
		case inTarget && row.SuccessorName != nil:
			device.Set("name", *row.SuccessorName)
		case inTarget:
			device.Set("name", row.Name)
		default:
			device.Set("name", row.PredecessorName)
		}
		device.Set("state", row.State)
		device.Set("successor_state", when(inTarget, state))
		device.Set("successor_reason", when(inTarget, reason))
		shown = append(shown, device)
	}

	view := php.NewObject()
	view.Set("uuid", move.UUID)
	view.Set("status", move.Status)
	view.Set("source", side(source, inSource))
	view.Set("target", side(target, inTarget))
	view.Set("confirmed_at", api.Stamp(move.ConfirmedAt))
	view.Set("cutover_at", textOrNull(api.StampOrNull(move.CutoverAt)))
	waiting := php.NewObject()
	if move.Status != "stopping" {
		stopping = 0
	}
	waiting.Set("devices_stopping", php.Int(stopping))
	view.Set("waiting_for", waiting)
	view.Set("devices", shown)
	items, err := moveItems(ctx, move, target, inSource, inTarget, &attention)
	if err != nil {
		return nil, err
	}
	view.Set("items", items)
	view.Set("needs_attention", attention)
	view.Set("failure_reason", textOrNull(move.FailureReason))

	return view, nil
}

// moveItems is MoveView::items: the dashboards and automations the move listed. Moved
// automations that arrived off, or could not start, need someone in the target, and so
// does every moved automation while automations are turned off there (FR-039).
func moveItems(ctx context.Context, move moveRow, target *organizationRow, inSource, inTarget bool, attention *php.List) (php.List, error) {
	type itemRow struct {
		Kind           string
		SourceItemID   int64
		TargetItemID   *int64
		Action         string
		ArrivesRunning *bool
		Attention      *string
	}
	items, err := db.Select[itemRow](ctx, `select kind, source_item_id, target_item_id, action, arrives_running, attention
		from public.device_move_items where device_move_id = ? order by id`, move.ID)
	if err != nil {
		return nil, err
	}
	type model struct {
		ID      int64
		UUID    string
		Name    string
		Running bool
	}
	ids := map[string][]int64{"dashboard": {}, "automation": {}}
	moves := false
	for _, item := range items {
		ids[item.Kind] = append(ids[item.Kind], item.SourceItemID)
		if item.TargetItemID != nil {
			ids[item.Kind] = append(ids[item.Kind], *item.TargetItemID)
		}
		moves = moves || (item.Kind == "automation" && item.Action == "move")
	}
	models := map[string]map[int64]model{"dashboard": {}, "automation": {}}
	for kind, query := range map[string]string{
		"dashboard":  `select id, uuid::text as uuid, name, false as running from public.dashboards where id in (?)`,
		"automation": `select id, uuid::text as uuid, name, desired_deployment_uuid is not null as running from public.automation_workflows where id in (?)`,
	} {
		if len(ids[kind]) == 0 {
			continue
		}
		found, err := db.Select[model](ctx, query, db.In(ids[kind]))
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			models[kind][one.ID] = one
		}
	}
	off := false
	if inTarget && target != nil && moves {
		enabled, _, err := devices.AutomationSwitches(ctx, target.ID)
		if err != nil {
			return nil, err
		}
		off = !enabled
	}

	shown := php.List{}
	for _, item := range items {
		source, hasSource := models[item.Kind][item.SourceItemID]
		var landed *model
		if item.TargetItemID != nil {
			if found, ok := models[item.Kind][*item.TargetItemID]; ok {
				landed = &found
			}
		}
		if inTarget && landed != nil && item.Kind == "automation" && !landed.Running && item.Action == "move" && (item.Attention != nil || off) {
			needed := php.NewObject()
			needed.Set("kind", "automation")
			needed.Set("uuid", landed.UUID)
			needed.Set("name", landed.Name)
			if item.Attention != nil {
				needed.Set("reason", *item.Attention)
			} else {
				needed.Set("reason", "Turn on automations in "+target.Name+" to change or run it.")
			}
			*attention = append(*attention, needed)
		}
		view := php.NewObject()
		view.Set("kind", item.Kind)
		switch {
		case landed != nil:
			view.Set("name", landed.Name)
		case hasSource:
			view.Set("name", source.Name)
		default:
			view.Set("name", nil)
		}
		view.Set("action", item.Action)
		// A moved dashboard keeps its row, so only the target can open it.
		var sourceUUID php.Value
		if inSource && hasSource && (item.TargetItemID == nil || *item.TargetItemID != item.SourceItemID) {
			sourceUUID = source.UUID
		}
		view.Set("source_uuid", sourceUUID)
		var targetUUID php.Value
		if inTarget && landed != nil {
			targetUUID = landed.UUID
		}
		view.Set("target_uuid", targetUUID)
		if item.ArrivesRunning == nil {
			view.Set("arrives_running", nil)
		} else {
			view.Set("arrives_running", *item.ArrivesRunning)
		}
		shown = append(shown, view)
	}

	return shown, nil
}

// side is one organization of a move: named for everyone, its UUID only for members.
func side(organization *organizationRow, member bool) *php.Object {
	named := php.NewObject()
	var uuid, name php.Value
	if organization != nil {
		name = organization.Name
		if member {
			uuid = organization.UUID
		}
	}
	named.Set("uuid", uuid)
	named.Set("name", name)

	return named
}

// when is the value for someone allowed to see it, else null.
func when(allowed bool, value php.Value) php.Value {
	if !allowed {
		return nil
	}

	return value
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}
