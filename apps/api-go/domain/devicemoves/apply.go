package devicemoves

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/php"
	"app/support/rules"
)

// What a move does with the dashboards and automations that come along (CarriedItems,
// spec 031 US2, research R11): the cutover's re-check, applying each confirmed choice
// in the cutover's transaction, and turning on moved automations once their devices
// are active in the target.

// noConfiguration is CarriedItems::NO_CONFIGURATION: a binding's configuration when its
// device has none yet.
const noConfiguration = "00000000-0000-0000-0000-000000000000"

// moveItem is a row of `device_move_items`.
type moveItem struct {
	ID             int64
	Kind           string
	SourceItemID   int64
	UsesOnlyMoving bool
	Action         string
	TargetItemID   *int64
}

// carriedWorkflow is an automation as a move's cutover reads it.
type carriedWorkflow struct {
	ID                   int64
	UUID                 string
	OrganizationID       int64
	Name                 string
	Workflow             *string
	Layout               *string
	NotificationSettings *string
	DraftRevision        int64
	DeploymentGeneration int64
	Desired              *string
	Applied              *string
	Pending              *string
	ArchivedAt           *time.Time
}

const carriedWorkflowColumns = `id, uuid::text as uuid, organization_id, name, workflow::text as workflow, layout::text as layout,
	notification_settings::text as notification_settings, draft_revision, deployment_generation,
	desired_deployment_uuid::text as desired, applied_deployment_uuid::text as applied, pending_operation_uuid::text as pending, archived_at`

// carriedDashboard is a dashboard as a move's cutover reads it.
type carriedDashboard struct {
	ID             int64
	UUID           string
	OrganizationID int64
	Name           string
	Widgets        *string
	Layouts        *string
	Defaults       *string
	Tags           *string
	Folder         *string
	CreatedBy      *int64
	Access         string
	ArchivedAt     *time.Time
}

const carriedDashboardColumns = `id, uuid::text as uuid, organization_id, name, widgets::text as widgets, layouts::text as layouts,
	defaults::text as defaults, tags::text as tags, folder, created_by, access, archived_at`

func (w carriedWorkflow) graph() *php.Object {
	graph, _ := php.ObjectOf(decodedColumn(w.Workflow))
	if graph == nil {
		graph = php.NewObject()
	}

	return graph
}

func (w carriedWorkflow) subject() *audit.Subject {
	return &audit.Subject{Type: php.Workflow, ID: w.ID, UUID: w.UUID, Name: w.Name}
}

func (d carriedDashboard) subject() *audit.Subject {
	return &audit.Subject{Type: php.Dashboard, ID: d.ID, UUID: d.UUID, Name: d.Name}
}

func workflowByID(ctx context.Context, id int64, lock bool) (*carriedWorkflow, error) {
	found, err := db.Select[carriedWorkflow](ctx, `select `+carriedWorkflowColumns+` from public.automation_workflows where id = ?`+forUpdate(lock), id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// forUpdate is the row lock of a one-table read that locks.
func forUpdate(lock bool) string {
	if lock {
		return ` for update`
	}

	return ""
}

func dashboardByID(ctx context.Context, id int64, lock bool) (*carriedDashboard, error) {
	found, err := db.Select[carriedDashboard](ctx, `select `+carriedDashboardColumns+` from public.dashboards where id = ?`+forUpdate(lock), id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// moveItems reads a move's items, by id.
func moveItemsOf(ctx context.Context, move int64, where string) ([]moveItem, error) {
	return db.Select[moveItem](ctx, `select id, kind, source_item_id, uses_only_moving, action, target_item_id from public.device_move_items
		where device_move_id = ?`+where+` order by id`, move)
}

// itemsRefusal is CarriedItems::refusal: why the cutover can't apply the confirmed
// choices, or "": the mover lost a permission, or an item changed while the move waited.
func itemsRefusal(ctx context.Context, move *lockedMove, source, target *organizationRow, mover *person, uuids []string) (string, error) {
	if move.TurnsOnAutomations && !mover.can(target.ID, authorization.WorkflowActivate) {
		return "The person who moved the devices can no longer turn on automations in " + target.Name + ".", nil
	}
	items, err := moveItemsOf(ctx, move.ID, ` and action in ('move', 'copy', 'archive')`)
	if err != nil {
		return "", err
	}
	in := devices.MoverContext(source.ID, source.UUID, source.Name, mover.user)
	for _, item := range items {
		var name string
		var found, archived, owned bool
		var named []string
		var board *carriedDashboard
		var workflow *carriedWorkflow
		if item.Kind == "dashboard" {
			if board, err = dashboardByID(ctx, item.SourceItemID, false); err != nil {
				return "", err
			}
			if board != nil {
				found, name, archived, owned = true, board.Name, board.ArchivedAt != nil, board.OrganizationID == source.ID
				if named, err = dashboards.DevicesOf(decodedColumn(board.Widgets)); err != nil {
					return "", err
				}
			}
		} else {
			if workflow, err = workflowByID(ctx, item.SourceItemID, false); err != nil {
				return "", err
			}
			if workflow != nil {
				found, name, archived, owned = true, workflow.Name, workflow.ArchivedAt != nil, workflow.OrganizationID == source.ID
				named = devices.WorkflowDevices(workflow.graph())
			}
		}
		var existing []string
		if len(named) > 0 {
			if existing, err = db.Select[string](ctx, `select uuid::text from public.devices where organization_id = ? and uuid::text in (?)`, source.ID, db.In(named)); err != nil {
				return "", err
			}
		}
		shared, onlyMoving := false, true
		for _, uuid := range existing {
			if slices.Contains(uuids, uuid) {
				shared = true
			} else {
				onlyMoving = false
			}
		}
		if !found || !owned || archived || !shared || onlyMoving != item.UsesOnlyMoving {
			if !found {
				name = "A dashboard or automation"
			}

			return name + " changed in " + source.Name + " while the move waited.", nil
		}
		var allowed bool
		switch item.Kind + ":" + item.Action {
		case "dashboard:move", "dashboard:copy":
			allowed = mover.can(target.ID, authorization.DashboardCreate)
		case "dashboard:archive":
			if allowed, err = dashboards.MayDelete(ctx, in, board.ID, board.CreatedBy, board.Access); err != nil {
				return "", err
			}
		case "automation:move":
			allowed = mover.can(target.ID, authorization.WorkflowManage)
		default:
			allowed = mover.can(source.ID, authorization.WorkflowManage) && mover.can(source.ID, authorization.WorkflowActivate)
		}
		if !allowed {
			return "The person who moved the devices can no longer " + item.Action + " " + name + ".", nil
		}
		if workflow != nil && workflow.Pending != nil && workflow.Desired != nil {
			return name + " was being turned on in " + source.Name + " when the move was ready. Move the devices again once it is on.", nil
		}
	}

	return "", nil
}

// applyItems is CarriedItems::apply: the confirmed choices applied in the cutover's
// transaction, then every automation kept in the source that still binds a moved
// device turned off (FR-036). Automations are turned on in the target first when the
// mover chose to, so those that move can start.
func applyItems(ctx context.Context, move *lockedMove, source, target *organizationRow, user *authentication.User, mover *person,
	successors map[string]successorRow, order []string, parameters map[string]string) error {
	if move.TurnsOnAutomations {
		if err := turnOnAutomations(ctx, move, target, user.ID); err != nil {
			return err
		}
	}
	movedDevices := map[string]string{}
	bindings := map[string]*php.Object{}
	for _, predecessor := range order {
		successor := successors[predecessor]
		movedDevices[predecessor] = successor.UUID
		binding := php.NewObject()
		binding.Set("device_uuid", successor.UUID)
		if successor.DesiredConfigurationUUID != nil {
			binding.Set("configuration_uuid", *successor.DesiredConfigurationUUID)
			binding.Set("generation", php.Int(successor.DeploymentGeneration))
		} else {
			binding.Set("configuration_uuid", noConfiguration)
			binding.Set("generation", php.Int(0))
		}
		bindings[predecessor] = binding
	}
	items, err := moveItemsOf(ctx, move.ID, "")
	if err != nil {
		return err
	}
	inSource := devices.MoverContext(source.ID, source.UUID, source.Name, user)
	references := map[string]string{}
	for _, item := range items {
		if item.Kind != "automation" {
			continue
		}
		workflow, err := workflowByID(ctx, item.SourceItemID, true)
		if err != nil {
			return err
		}
		if workflow == nil {
			return errItemGone
		}
		switch item.Action {
		case "move":
			moved, err := moveAutomation(ctx, item, *workflow, move, source, target, user, mover, bindings, order, parameters)
			if err != nil {
				return err
			}
			references[workflow.UUID] = moved
		case "archive":
			if err := turnOff(ctx, inSource, workflow.ID, ""); err != nil {
				return err
			}
			if err := archive(ctx, "automation_workflows", workflow.ID, move.ID, user.ID); err != nil {
				return err
			}
			if err := audit.Record(ctx, audit.Entry{Action: "workflow.archived", Organization: &source.ID, Actor: &user.ID, Subject: workflow.subject(),
				Details: map[string]any{"move_uuid": move.UUID}}); err != nil {
				return err
			}
		}
	}
	for _, item := range items {
		if item.Kind != "dashboard" {
			continue
		}
		board, err := dashboardByID(ctx, item.SourceItemID, true)
		if err != nil {
			return err
		}
		if board == nil {
			return errItemGone
		}
		switch item.Action {
		case "move":
			err = moveDashboard(ctx, item, *board, move, source, target, user.ID, movedDevices, parameters, references)
		case "copy":
			err = copyDashboard(ctx, item, *board, move, target, user.ID, movedDevices, parameters, references)
		case "archive":
			if err = archive(ctx, "dashboards", board.ID, move.ID, user.ID); err == nil {
				err = audit.Record(ctx, audit.Entry{Action: "dashboard.archived", Organization: &source.ID, Actor: &user.ID, Subject: board.subject(),
					Details: map[string]any{"move_uuid": move.UUID}})
			}
		}
		if err != nil {
			return err
		}
	}
	// Kept automations, listed or new since the review, receive nothing more (FR-036).
	moving := map[string]movingDevice{}
	for _, predecessor := range order {
		moving[predecessor] = movingDevice{UUID: predecessor}
	}
	kept, _, err := workflowsUsing(ctx, source.ID, moving)
	if err != nil {
		return err
	}
	for _, workflow := range kept {
		if err := turnOff(ctx, inSource, workflow.ID, "device_moved"); err != nil {
			return err
		}
	}

	return nil
}

// errItemGone is a confirmed item deleted under the cutover's locks (PHP's firstOrFail).
var errItemGone = errorString("a dashboard or automation of the move no longer exists")

type errorString string

func (e errorString) Error() string { return string(e) }

// turnOnAutomations is CarriedItems::turnOnAutomations: automations turned on in the
// target, as the settings toggle does, unless they are on. Whether their actions are
// stopped stays as it is.
func turnOnAutomations(ctx context.Context, move *lockedMove, target *organizationRow, mover int64) error {
	if _, err := db.Exec(ctx, `insert into public.automation_settings (organization_id) values (?) on conflict do nothing`, target.ID); err != nil {
		return err
	}
	settings, err := db.SelectOne[struct {
		Enabled  bool
		Stopped  bool
		Revision int64
	}](ctx, `select enabled, stopped, revision from public.automation_settings where organization_id = ? for update`, target.ID)
	if err != nil || settings.Enabled {
		return err
	}
	if _, err := db.Exec(ctx, `update public.automation_settings set enabled = true, revision = ? where organization_id = ?`, settings.Revision+1, target.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{Action: "automation.settings_changed", Organization: &target.ID, Actor: &mover,
		Details: map[string]any{"enabled": true, "stopped": settings.Stopped, "move_uuid": move.UUID}})
}

// moveAutomation is CarriedItems::moveAutomation: the automation recreated in the
// target on the successors, then the source's turned off and archived as moved. It
// answers the new automation's UUID.
func moveAutomation(ctx context.Context, item moveItem, workflow carriedWorkflow, move *lockedMove, source, target *organizationRow,
	user *authentication.User, mover *person, bindings map[string]*php.Object, order []string, parameters map[string]string) (string, error) {
	made := uuid.NewString()
	identity := php.NewObject()
	identity.Set("uuid", made)
	identity.Set("version_uuid", uuid.NewString())
	identity.Set("organization_uuid", target.UUID)
	graph := rewriteWorkflow(workflow.graph(), identity, bindings, parameters)
	var settingsText *string
	if settings, isArray := php.ObjectOf(decodedColumn(workflow.NotificationSettings)); isArray {
		kept, err := keptRecipients(ctx, lookup(settings, "recipient_ids"), target.ID)
		if err != nil {
			return "", err
		}
		recipients := php.List{}
		for _, id := range kept {
			recipients = append(recipients, php.Int(id))
		}
		settings.Set("recipient_ids", recipients)
		settings.Set("enabled", rules.Truthy(lookup(settings, "enabled")) && len(kept) > 0)
		text := php.EncodeStored(settings, false)
		settingsText = &text
	} else if decodedColumn(workflow.NotificationSettings) != nil {
		text := php.EncodeStored(decodedColumn(workflow.NotificationSettings), false)
		settingsText = &text
	}
	graphText := php.EncodeStored(graph, false)
	sum := sha256.Sum256([]byte(php.EncodeCanonical(graph)))
	var layout *string
	if decoded := decodedColumn(workflow.Layout); decoded != nil {
		text := php.EncodeStored(arrays(decoded), false)
		layout = &text
	}
	now := date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime)
	id, err := db.SelectOne[int64](ctx, `insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition,
		definition_hash, layout, notification_settings, updated_by, created_at, updated_at)
		values (?, ?, ?, 1, ?::json, ?::json, ?, ?::json, ?::json, ?, ?, ?) returning id`,
		made, target.ID, workflow.Name, graphText, graphText, hex.EncodeToString(sum[:]), layout, settingsText, user.ID, now, now)
	if err != nil {
		return "", err
	}
	snapshot, err := devices.AutomationSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	if _, err := db.Exec(ctx, `insert into public.automation_workflow_revisions (automation_workflow_id, revision, snapshot, created_by, created_at)
		values (?, 1, ?::json, ?, ?)`, id, snapshot, user.ID, now); err != nil {
		return "", err
	}
	running := workflow.Desired != nil
	inSource := devices.MoverContext(source.ID, source.UUID, source.Name, user)
	if err := turnOff(ctx, inSource, workflow.ID, "moved"); err != nil {
		return "", err
	}
	if err := archive(ctx, "automation_workflows", workflow.ID, move.ID, user.ID); err != nil {
		return "", err
	}
	var why *string
	if running {
		var inactive *string
		movedUUIDs := map[string]bool{}
		for _, predecessor := range order {
			movedUUIDs[rules.String(bindings[predecessor].Values["device_uuid"])] = true
		}
		for _, entry := range listOf(graph.Values["bindings"]) {
			binding, _ := php.ObjectOf(entry)
			if binding == nil {
				continue
			}
			device := rules.String(binding.Values["device_uuid"])
			if binding.Values["configuration_uuid"] == noConfiguration && movedUUIDs[device] {
				name, err := db.Select[string](ctx, `select name from public.devices where uuid::text = ? limit 1`, device)
				if err != nil {
					return "", err
				}
				if len(name) > 0 {
					inactive = &name[0]
				} else {
					empty := ""
					inactive = &empty
				}

				break
			}
		}
		on, err := automationsOn(ctx, target.ID)
		if err != nil {
			return "", err
		}
		why = offReason(workflowRow{Workflow: &graphText}, target.Name, on, mover.can(target.ID, authorization.WorkflowActivate), inactive)
	}
	var attention *string
	if why != nil {
		text := "Turn it on in " + target.Name + ": it arrived off because " + *why + "."
		attention = &text
	}
	if _, err := db.Exec(ctx, `update public.device_move_items set target_item_id = ?, arrives_running = ?, attention = ?, updated_at = ? where id = ?`,
		id, running && why == nil, attention, now, item.ID); err != nil {
		return "", err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "workflow.moved_out", Organization: &source.ID, Actor: &user.ID, Subject: workflow.subject(),
		Details: map[string]any{"target": target.Name, "move_uuid": move.UUID}}); err != nil {
		return "", err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "workflow.moved_in", Organization: &target.ID, Actor: &user.ID,
		Subject: &audit.Subject{Type: php.Workflow, ID: id, UUID: made, Name: workflow.Name},
		Details: map[string]any{"source": source.Name, "move_uuid": move.UUID}}); err != nil {
		return "", err
	}

	return made, nil
}

// rewriteWorkflow is WorkflowRewrite::rewrite: the graph with the identity given, each
// binding of a moved device on its successor, and its parameter on the copy's.
func rewriteWorkflow(graph, identity *php.Object, bindings map[string]*php.Object, parameters map[string]string) *php.Object {
	rewritten := php.NewObject()
	for _, key := range graph.Keys {
		rewritten.Set(key, graph.Values[key])
	}
	for _, key := range identity.Keys {
		rewritten.Set(key, identity.Values[key])
	}
	list := php.List{}
	for _, entry := range listOf(graph.Values["bindings"]) {
		binding, isArray := php.ObjectOf(entry)
		if !isArray {
			list = append(list, entry)

			continue
		}
		device := bindings[rules.String(binding.Values["device_uuid"])]
		if device == nil {
			list = append(list, entry)

			continue
		}
		moved := php.NewObject()
		for _, key := range binding.Keys {
			moved.Set(key, binding.Values[key])
		}
		for _, key := range device.Keys {
			moved.Set(key, device.Values[key])
		}
		if parameter, has := parameters[rules.String(binding.Values["parameter_uuid"])]; has {
			moved.Set("parameter_uuid", parameter)
		} else {
			moved.Set("parameter_uuid", binding.Values["parameter_uuid"])
		}
		list = append(list, moved)
	}
	rewritten.Set("bindings", list)

	return rewritten
}

// keptRecipients is CarriedItems::recipients: of the ids, the verified members of the
// target who can view its devices.
func keptRecipients(ctx context.Context, listed php.Value, target int64) ([]int64, error) {
	var ids []int64
	for _, value := range listOf(listed) {
		if id, isInt := value.(php.Int); isInt {
			ids = append(ids, int64(id))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := db.Select[struct {
		ID           int64
		IsSuperAdmin bool
	}](ctx, `select users.id, users.is_super_admin from public.users
		where users.id in (?) and users.email_verified_at is not null
		  and exists (select 1 from public.organization_user membership
			join public.organizations organization on organization.id = membership.organization_id and organization.deleted_at is null
			where membership.user_id = users.id and membership.organization_id = ?) order by users.id`, db.In(ids), target)
	if err != nil {
		return nil, err
	}
	var kept []int64
	for _, user := range found {
		if !user.IsSuperAdmin {
			held, err := authorization.HeldBy(ctx, user.ID)
			if err != nil {
				return nil, err
			}
			if !held.In(target, authorization.DeviceView) {
				continue
			}
		}
		kept = append(kept, user.ID)
	}

	return kept, nil
}

// automationsOn is CarriedItems::automationsOn: automations on, and not stopped.
func automationsOn(ctx context.Context, organization int64) (bool, error) {
	enabled, stopped, err := devices.AutomationSwitches(ctx, organization)

	return enabled && !stopped, err
}

// turnOff is CarriedItems::turnOff: the automation's deactivation requested, unless it
// is off or a deployment is pending, with the reason it stops (`moved`,
// `device_moved`, or none).
func turnOff(ctx context.Context, in *access.Context, workflow int64, reason string) error {
	w, err := workflowByID(ctx, workflow, true)
	if err != nil || w == nil {
		return err
	}
	if w.Pending != nil || (w.Desired == nil && w.Applied == nil) {
		return nil
	}

	return devices.DeployForMove(ctx, in, workflow, "inactive", reason)
}

// archive is CarriedItems::archive: a dashboard or automation archived as this move's,
// keeping when it last changed.
func archive(ctx context.Context, table string, id, move, mover int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	_, err := db.Exec(ctx, `update public.`+table+` set archived_at = ?, archived_by = ?, archived_by_move_id = ? where id = ?`, now, mover, move, id)

	return err
}

// moveDashboard is CarriedItems::moveDashboard: the dashboard moved to the target on
// the successors, with its revisions. User shares of target members and its owner,
// when a member, come along; the mover owns it otherwise.
func moveDashboard(ctx context.Context, item moveItem, board carriedDashboard, move *lockedMove, source, target *organizationRow, mover int64,
	movedDevices, parameters, references map[string]string) error {
	members, err := db.Select[int64](ctx, `select user_id from public.organization_user where organization_id = ?`, target.ID)
	if err != nil {
		return err
	}
	rewritten, err := dashboards.Rewrite(decodedColumn(board.Widgets), decodedColumn(board.Layouts), movedDevices, parameters, references, false)
	if err != nil {
		return err
	}
	revisions, err := db.Select[struct {
		ID      int64
		Widgets *string
		Layouts *string
	}](ctx, `select id, widgets::text as widgets, layouts::text as layouts from public.dashboard_revisions where dashboard_id = ? order by id`, board.ID)
	if err != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	for _, revision := range revisions {
		earlier, err := dashboards.Rewrite(decodedColumn(revision.Widgets), decodedColumn(revision.Layouts), movedDevices, parameters, references, false)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.dashboard_revisions set widgets = ?::jsonb, layouts = ?::jsonb, updated_at = ? where id = ?`,
			php.EncodeStored(arrays(earlier.Widgets), false), php.EncodeStored(arrays(earlier.Layouts), false), now, revision.ID); err != nil {
			return err
		}
	}
	notMember := `true`
	var arguments []any
	if len(members) > 0 {
		notMember = `user_id not in (?)`
		arguments = append(arguments, db.In(members))
	}
	if _, err := db.Exec(ctx, `delete from public.dashboard_shares where dashboard_id = ? and (role_id is not null or `+notMember+`)`,
		append([]any{board.ID}, arguments...)...); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.dashboard_user where dashboard_id = ? and `+notMember, append([]any{board.ID}, arguments...)...); err != nil {
		return err
	}
	// The places that show it stay in the source.
	if _, err := db.Exec(ctx, `delete from public.entity_dashboards where dashboard_id = ?`, board.ID); err != nil {
		return err
	}
	owner := mover
	if board.CreatedBy != nil && slices.Contains(members, *board.CreatedBy) {
		owner = *board.CreatedBy
	}
	if _, err := db.Exec(ctx, `update public.dashboards set organization_id = ?, widgets = ?::jsonb, layouts = ?::jsonb, created_by = ? where id = ?`,
		target.ID, php.EncodeStored(arrays(rewritten.Widgets), false), php.EncodeStored(arrays(rewritten.Layouts), false), owner, board.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.device_move_items set target_item_id = ?, updated_at = ? where id = ?`, board.ID, now, item.ID); err != nil {
		return err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "dashboard.moved_out", Organization: &source.ID, Actor: &mover, Subject: board.subject(),
		Details: map[string]any{"target": target.Name, "move_uuid": move.UUID}}); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{Action: "dashboard.moved_in", Organization: &target.ID, Actor: &mover, Subject: board.subject(),
		Details: map[string]any{"source": source.Name, "move_uuid": move.UUID}})
}

// copyDashboard is CarriedItems::copyDashboard: a target dashboard with the panels and
// sources of the moving devices only, owned by the mover and shared with no one. The
// original is untouched.
func copyDashboard(ctx context.Context, item moveItem, board carriedDashboard, move *lockedMove, target *organizationRow, mover int64,
	movedDevices, parameters, references map[string]string) error {
	rewritten, err := dashboards.Rewrite(decodedColumn(board.Widgets), decodedColumn(board.Layouts), movedDevices, parameters, references, true)
	if err != nil {
		return err
	}
	tags := "[]"
	if decoded := decodedColumn(board.Tags); decoded != nil {
		tags = php.EncodeStored(arrays(decoded), false)
	}
	var defaults *string
	if decoded := decodedColumn(board.Defaults); decoded != nil {
		text := php.EncodeStored(arrays(decoded), false)
		defaults = &text
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	made := uuid.NewString()
	id, err := db.SelectOne[int64](ctx, `insert into public.dashboards (uuid, organization_id, name, widgets, layouts, defaults, tags, folder, revision,
		access, created_by, updated_by, created_at, updated_at) values (?, ?, ?, ?::jsonb, ?::jsonb, ?::json, ?::jsonb, ?, 1, 'restricted', ?, ?, ?, ?) returning id`,
		made, target.ID, board.Name, php.EncodeStored(arrays(rewritten.Widgets), false), php.EncodeStored(arrays(rewritten.Layouts), false),
		defaults, tags, board.Folder, mover, mover, now, now)
	if err != nil {
		return err
	}
	if err := dashboards.Snapshot(ctx, id); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.device_move_items set target_item_id = ?, updated_at = ? where id = ?`, id, now, item.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{Action: "dashboard.created", Organization: &target.ID, Actor: &mover,
		Subject: &audit.Subject{Type: php.Dashboard, ID: id, UUID: made, Name: board.Name},
		Details: map[string]any{"move_uuid": move.UUID, "copied_from": board.Name}})
}

// startItems is CarriedItems::start: each moved automation that arrives running is
// turned on once every device it binds is active in the target. One that can't start
// stays off and says why.
func startItems(ctx context.Context, id int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		move, err := db.SelectOne[struct {
			TargetOrganizationID int64
			MoverID              int64
		}](ctx, `select target_organization_id, mover_id from public.device_moves where id = ?`, id)
		if err != nil {
			return err
		}
		target, err := organizationOf(ctx, move.TargetOrganizationID, false)
		if err != nil || target == nil {
			return err
		}
		user, err := userByID(ctx, move.MoverID)
		if err != nil {
			return err
		}
		var mover *person
		if user != nil {
			if mover, err = personOf(ctx, user); err != nil {
				return err
			}
		}
		items, err := db.Select[moveItem](ctx, `select id, kind, source_item_id, uses_only_moving, action, target_item_id from public.device_move_items
			where device_move_id = ? and kind = 'automation' and action = 'move' and arrives_running and attention is null order by id for update`, id)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.TargetItemID == nil {
				continue
			}
			found, err := db.Select[carriedWorkflow](ctx, `select `+carriedWorkflowColumns+` from public.automation_workflows where id = ? and organization_id = ? for update`,
				*item.TargetItemID, target.ID)
			if err != nil {
				return err
			}
			// Someone turned it on, or archived it, before its devices were ready.
			if len(found) == 0 || found[0].DeploymentGeneration > 0 || found[0].ArchivedAt != nil {
				continue
			}
			workflow := found[0]
			graph := workflow.graph()
			bound := map[string]boundDevice{}
			if listed := devices.WorkflowDevices(graph); len(listed) > 0 {
				rows, err := db.Select[boundDevice](ctx, `select uuid::text as uuid, name, lifecycle, deployment_status,
					applied_configuration_uuid::text as applied_configuration_uuid, applied_generation
					from public.devices where organization_id = ? and uuid::text in (?)`, target.ID, db.In(listed))
				if err != nil {
					return err
				}
				for _, row := range rows {
					bound[row.UUID] = row
				}
			}
			pending := false
			for _, device := range bound {
				pending = pending || device.DeploymentStatus == "pending"
			}
			if pending {
				continue
			}
			why, err := startRefusal(ctx, graph, bound, target, mover)
			if err != nil {
				return err
			}
			if why == "" {
				err := devices.DeployForMove(ctx, devices.MoverContext(target.ID, target.UUID, target.Name, user), workflow.ID, "active", "")
				if err == nil {
					continue
				}
				message, refused := devices.RefusalMessage(err)
				if !refused {
					return err
				}
				why = "it could not be turned on: " + strings.TrimRight(message, ".")
			}
			now := date.Now(ctx).UTC().Truncate(time.Second)
			if _, err := db.Exec(ctx, `update public.device_move_items set arrives_running = false, attention = ?, updated_at = ? where id = ?`,
				"Turn it on in "+target.Name+": "+why+".", now, item.ID); err != nil {
				return err
			}
		}

		return nil
	})
}

// boundDevice is a device a moved automation binds, in the target.
type boundDevice struct {
	UUID                     string
	Name                     string
	Lifecycle                string
	DeploymentStatus         string
	AppliedConfigurationUUID *string
	AppliedGeneration        *int64
}

// startRefusal is CarriedItems::startRefusal: why a moved automation can't start yet,
// as a clause, or "".
func startRefusal(ctx context.Context, graph *php.Object, bound map[string]boundDevice, target *organizationRow, mover *person) (string, error) {
	if mover == nil || !mover.can(target.ID, authorization.WorkflowActivate) {
		return "you can’t turn on automations there", nil
	}
	on, err := automationsOn(ctx, target.ID)
	if err != nil {
		return "", err
	}
	if !on {
		return "automations are turned off there", nil
	}
	for _, entry := range listOf(graph.Values["bindings"]) {
		binding, _ := php.ObjectOf(entry)
		if binding == nil {
			binding = php.NewObject()
		}
		device, has := bound[rules.String(binding.Values["device_uuid"])]
		if !has || device.Lifecycle != "active" || (device.DeploymentStatus != "applied" && device.DeploymentStatus != "failed") {
			name := "a device it uses"
			if has {
				name = device.Name
			}

			return name + " isn’t active there", nil
		}
		generation, isInt := binding.Values["generation"].(php.Int)
		configuration, isText := binding.Values["configuration_uuid"].(string)
		if device.AppliedConfigurationUUID == nil || !isText || *device.AppliedConfigurationUUID != configuration ||
			device.AppliedGeneration == nil || !isInt || *device.AppliedGeneration != int64(generation) {
			return device.Name + " changed since it arrived, so check the automation first", nil
		}
	}

	return "", nil
}

// arrays is a decoded document as PHP holds it after `json_decode(..., true)`: an
// object keyed 0..n-1, or empty, is a list, at every depth.
func arrays(value php.Value) php.Value {
	switch value := value.(type) {
	case *php.Object:
		out := php.NewObject()
		for _, key := range value.Keys {
			out.Set(key, arrays(value.Values[key]))
		}
		if len(out.Keys) == 0 {
			return php.List{}
		}

		return php.Array(out)
	case php.List:
		out := make(php.List, len(value))
		for i, item := range value {
			out[i] = arrays(item)
		}

		return out
	}

	return value
}
