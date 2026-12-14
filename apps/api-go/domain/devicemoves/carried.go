package devicemoves

import (
	"context"
	"slices"
	"sort"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/php"
	"app/support/rules"
)

// The dashboards and automations that come along with a move (CarriedItems, spec 031
// US2, research R11), as the review lists them: the source's dashboards and automations
// that use a moving device, whether they use only moving devices, the choices the mover
// may make (the first preselected) and what each choice leaves out.

// movingDevice is a device of the move, as the carried items name it.
type movingDevice struct {
	ID         int64
	UUID, Name string
	Lifecycle  string
}

// workflowRow is an automation of the source that may bind a moving device.
type workflowRow struct {
	ID                    int64
	UUID                  string
	Name                  string
	Workflow              *string
	DesiredDeploymentUUID *string
	DraftRevision         int64
	DeploymentGeneration  int64
	NotificationRevision  int64
	NotificationSettings  *string
}

// dashboardRow is a dashboard of the source that may show a moving device.
type dashboardRow struct {
	ID        int64
	UUID      string
	Name      string
	Widgets   *string
	Layouts   *string
	Revision  int64
	CreatedBy *int64
	Access    string
}

// CarriedRow is one dashboard or automation of the review: the row and what it shows.
type CarriedRow struct {
	Kind string
	ID   int64
	View *php.Object
}

// Carried is CarriedItems::review: the rows, dashboards first, the state the hash
// covers, and automations in the target.
type Carried struct {
	Rows        []CarriedRow
	State       *php.Object
	Automations struct{ Enabled, Offered, TurnOn bool }
}

// review is CarriedItems::review. arriving says whether each moving device arrives
// active; parameters maps the moving devices' parameter UUIDs to themselves. A choice
// the item doesn't offer falls back to the preselected one; one for an item not listed
// is ignored.
func review(ctx context.Context, in *access.Context, mover *person, target *organizationRow, moving []movingDevice, arriving map[string]bool,
	parameters map[string]string, choices []Choice, turnOn bool,
) (*Carried, error) {
	byUUID := map[string]movingDevice{}
	var uuids []string
	for _, device := range moving {
		byUUID[device.UUID] = device
		uuids = append(uuids, device.UUID)
	}
	chosen := map[string]string{}
	for _, choice := range choices {
		chosen[choice.Kind+":"+choice.UUID] = choice.Action
	}

	workflows, workflowDevices, err := workflowsUsing(ctx, in.OrganizationID, byUUID)
	if err != nil {
		return nil, err
	}
	boards, boardDevices, err := dashboardsUsing(ctx, in.OrganizationID, byUUID)
	if err != nil {
		return nil, err
	}
	var named []string
	for _, listed := range append(slices.Clone(workflowDevices), boardDevices...) {
		for _, uuid := range listed {
			if !slices.Contains(named, uuid) {
				named = append(named, uuid)
			}
		}
	}
	known := map[string]movingDevice{}
	if len(named) > 0 {
		found, err := db.Select[movingDevice](ctx, `select id, uuid::text as uuid, name, lifecycle from public.devices where organization_id = ? and uuid::text in (?)`,
			in.OrganizationID, db.In(named))
		if err != nil {
			return nil, err
		}
		for _, device := range found {
			known[device.UUID] = device
		}
	}

	enabled, stopped, err := devices.AutomationSwitches(ctx, target.ID)
	if err != nil {
		return nil, err
	}
	canActivate := mover.can(target.ID, authorization.WorkflowActivate)
	// Turning automations on in the target is the settings toggle, so it needs what that needs.
	turning := turnOn && !enabled && canActivate
	canCreate := mover.can(target.ID, authorization.DashboardCreate)
	canManage := mover.can(target.ID, authorization.WorkflowManage)
	canArchive := mover.can(in.OrganizationID, authorization.WorkflowManage) && mover.can(in.OrganizationID, authorization.WorkflowActivate)
	running := (enabled || turning) && !stopped
	off := !enabled && !turning
	members, err := db.Select[int64](ctx, `select user_id from public.organization_user where organization_id = ?`, target.ID)
	if err != nil {
		return nil, err
	}

	carried := &Carried{}
	var automationRows []CarriedRow
	references := map[string]string{}
	moves := false
	for i, workflow := range workflows {
		listed := workflowDevices[i]
		only, others := classify(listed, byUUID, known)
		offered := []string{"keep", "archive"}
		if only {
			offered = []string{"move", "keep", "archive"}
		}
		actions := offer(offered, map[string]bool{"move": canManage, "archive": canArchive})
		action := choose(actions, chosen["automation:"+workflow.UUID])
		if action == "move" {
			references[workflow.UUID] = workflow.UUID
			moves = true
		}
		isRunning := workflow.DesiredDeploymentUUID != nil
		var why *string
		if action == "move" && isRunning {
			var inactive *string
			for _, uuid := range listed {
				if !arriving[uuid] {
					if device, found := byUUID[uuid]; found {
						name := device.Name
						inactive = &name

						break
					}
				}
			}
			why = offReason(workflow, target.Name, running, canActivate, inactive)
		}
		var usedHere []string
		for _, uuid := range listed {
			if device, found := byUUID[uuid]; found {
				usedHere = append(usedHere, device.Name)
			}
		}
		recipients := php.List{}
		if action == "move" {
			lost, err := lostRecipients(ctx, workflow, target.ID)
			if err != nil {
				return nil, err
			}
			recipients = lost
		}
		var outcome string
		switch action {
		case "move":
			switch {
			case !isRunning:
				outcome = "Moves to " + target.Name + ", off as it is now."
			case why != nil:
				outcome = "Moves to " + target.Name + " and arrives off, because " + *why + "."
			default:
				outcome = "Moves to " + target.Name + " and keeps running there once its devices are active."
			}
			if off {
				outcome += " Nobody can change or turn it on there until automations are turned on in " + target.Name + "."
			}
		case "archive":
			if isRunning {
				outcome = "Turned off and archived in " + in.OrganizationName + "."
			} else {
				outcome = "Archived in " + in.OrganizationName + "."
			}
		default:
			// PHP counts the names before making them unique.
			verb := "are"
			if len(usedHere) == 1 {
				verb = "is"
			}
			if isRunning {
				outcome = "Stays in " + in.OrganizationName + " and is turned off until " + names(usedHere) + " " + verb + " removed from it."
			} else {
				outcome = "Stays in " + in.OrganizationName + ", and can’t be turned on until " + names(usedHere) + " " + verb + " removed from it."
			}
		}
		omitted := php.NewObject()
		omitted.Set("panels", php.List{})
		omitted.Set("shares", php.List{})
		omitted.Set("recipients", recipients)
		omitted.Set("references", php.List{})
		view := php.NewObject()
		view.Set("kind", "automation")
		view.Set("uuid", workflow.UUID)
		view.Set("name", workflow.Name)
		view.Set("uses_only_moving", only)
		view.Set("actions", texts2List(actions))
		view.Set("action", action)
		view.Set("omitted", omitted)
		view.Set("other_devices", othersOf(only, others, len(moving)))
		view.Set("running", isRunning)
		if action == "move" {
			view.Set("arrives_running", isRunning && why == nil)
		} else {
			view.Set("arrives_running", nil)
		}
		view.Set("outcome", outcome)
		automationRows = append(automationRows, CarriedRow{Kind: "automation", ID: workflow.ID, View: view})
	}

	for i, board := range boards {
		listed := boardDevices[i]
		only, others := classify(listed, byUUID, known)
		mayDelete, err := dashboards.MayDelete(ctx, in, board.ID, board.CreatedBy, board.Access)
		if err != nil {
			return nil, err
		}
		offered := []string{"copy", "keep"}
		if only {
			offered = []string{"move", "keep", "archive"}
		}
		actions := offer(offered, map[string]bool{"move": canCreate, "copy": canCreate, "archive": mayDelete})
		action := choose(actions, chosen["dashboard:"+board.UUID])
		omitted := php.NewObject()
		omitted.Set("panels", php.List{})
		omitted.Set("shares", php.List{})
		omitted.Set("recipients", php.List{})
		omitted.Set("references", php.List{})
		var outcome php.Value
		switch action {
		case "archive":
			outcome = "Archived in " + in.OrganizationName + "."
		case "keep":
			// PHP's `$moving->only($devices)` is Eloquent's, which keeps the models whose ids
			// (not UUIDs) are listed: none, so the outcome always names the moved devices.
			outcome = "Stays in " + in.OrganizationName + " and shows " + names(nil) + " up to the move."
		}
		if action == "move" || action == "copy" {
			widgets, layouts := decodedColumn(board.Widgets), decodedColumn(board.Layouts)
			self := map[string]string{}
			for _, uuid := range uuids {
				self[uuid] = uuid
			}
			rewritten, err := dashboards.Rewrite(widgets, layouts, self, parameters, references, action == "copy")
			if err != nil {
				return nil, err
			}
			panels, refs, err := describe(ctx, rewritten.Omitted, in.OrganizationID, known)
			if err != nil {
				return nil, err
			}
			omitted.Set("panels", panels)
			omitted.Set("references", refs)
			if action == "move" {
				shares, err := lostShares(ctx, board.ID, members)
				if err != nil {
					return nil, err
				}
				omitted.Set("shares", shares)
				text := "Moves to " + target.Name + "."
				if board.CreatedBy == nil || !slices.Contains(members, *board.CreatedBy) {
					text += " You become its owner there."
				}
				outcome = text
			} else {
				total := 0
				if all, ok := php.ObjectOf(widgets); ok {
					total = len(all.Keys)
				}
				panel := "panels"
				if total == 1 {
					panel = "panel"
				}
				outcome = target.Name + " gets a copy with " + itoa(len(rewritten.Widgets)) + " of its " + itoa(total) + " " + panel + ", owned by you and shared with no one."
			}
		}
		view := php.NewObject()
		view.Set("kind", "dashboard")
		view.Set("uuid", board.UUID)
		view.Set("name", board.Name)
		view.Set("uses_only_moving", only)
		view.Set("actions", texts2List(actions))
		view.Set("action", action)
		view.Set("omitted", omitted)
		view.Set("other_devices", othersOf(only, others, len(moving)))
		view.Set("running", nil)
		view.Set("arrives_running", nil)
		view.Set("outcome", outcome)
		carried.Rows = append(carried.Rows, CarriedRow{Kind: "dashboard", ID: board.ID, View: view})
	}
	carried.Rows = append(carried.Rows, automationRows...)

	// `sortKeys()`: an empty array is a list.
	boardState := php.NewObject()
	sortedBoards := slices.Clone(boards)
	sort.SliceStable(sortedBoards, func(i, j int) bool { return sortedBoards[i].UUID < sortedBoards[j].UUID })
	for _, board := range sortedBoards {
		boardState.Set(board.UUID, php.Int(board.Revision))
	}
	workflowState := php.NewObject()
	sortedWorkflows := slices.Clone(workflows)
	sort.SliceStable(sortedWorkflows, func(i, j int) bool { return sortedWorkflows[i].UUID < sortedWorkflows[j].UUID })
	for _, workflow := range sortedWorkflows {
		workflowState.Set(workflow.UUID, php.List{php.Int(workflow.DraftRevision), php.Int(workflow.DeploymentGeneration), php.Int(workflow.NotificationRevision)})
	}
	carried.State = php.NewObject()
	carried.State.Set("dashboards", php.Array(boardState))
	carried.State.Set("automations", php.Array(workflowState))

	// Offered only while an automation moves into a target with automations off.
	carried.Automations.Enabled = enabled
	carried.Automations.Offered = moves && !enabled && canActivate
	carried.Automations.TurnOn = moves && turning

	return carried, nil
}

// workflowsUsing is CarriedItems::workflowsUsing: the source's automations that bind a
// moving device, by name, with the devices each binds. Geofence workflows end with
// their assignment (research R7) and are not among them.
func workflowsUsing(ctx context.Context, organization int64, moving map[string]movingDevice) ([]workflowRow, [][]string, error) {
	all, err := db.Select[workflowRow](ctx, `select id, uuid::text as uuid, name, workflow::text as workflow, desired_deployment_uuid::text as desired_deployment_uuid,
		draft_revision, deployment_generation, notification_revision, notification_settings::text as notification_settings
		from public.automation_workflows
		where organization_id = ? and workflow->>'schema_version' = 'automation-workflow.v2' and archived_at is null order by name, id`, organization)
	if err != nil {
		return nil, nil, err
	}
	var kept []workflowRow
	var bound [][]string
	for _, workflow := range all {
		graph, _ := php.ObjectOf(decodedColumn(workflow.Workflow))
		if graph == nil {
			graph = php.NewObject()
		}
		listed := devices.WorkflowDevices(graph)
		if slices.ContainsFunc(listed, func(uuid string) bool { _, found := moving[uuid]; return found }) {
			kept = append(kept, workflow)
			bound = append(bound, listed)
		}
	}

	return kept, bound, nil
}

// dashboardsUsing is CarriedItems::dashboardsUsing: the source's dashboards that name a
// moving device, by name, with the devices each names.
func dashboardsUsing(ctx context.Context, organization int64, moving map[string]movingDevice) ([]dashboardRow, [][]string, error) {
	all, err := db.Select[dashboardRow](ctx, `select id, uuid::text as uuid, name, widgets::text as widgets, layouts::text as layouts, revision, created_by, access
		from public.dashboards where organization_id = ? and archived_at is null order by name, id`, organization)
	if err != nil {
		return nil, nil, err
	}
	var kept []dashboardRow
	var named [][]string
	for _, board := range all {
		listed, err := dashboards.DevicesOf(decodedColumn(board.Widgets))
		if err != nil {
			return nil, nil, err
		}
		if slices.ContainsFunc(listed, func(uuid string) bool { _, found := moving[uuid]; return found }) {
			kept = append(kept, board)
			named = append(named, listed)
		}
	}

	return kept, named, nil
}

// classify is CarriedItems::classify: whether the item uses only moving devices, and
// its other devices of the source. References to devices that no longer exist don't
// count.
func classify(listed []string, moving, known map[string]movingDevice) (bool, []movingDevice) {
	var others []movingDevice
	for _, uuid := range listed {
		_, isMoving := moving[uuid]
		if device, found := known[uuid]; found && !isMoving {
			others = append(others, device)
		}
	}

	return len(others) == 0, others
}

// othersOf is CarriedItems::others: adding the other devices to the move (FR-031) is
// possible when none is archived and the move stays within its limit.
func othersOf(only bool, others []movingDevice, moving int) php.Value {
	if only {
		return nil
	}
	addable := moving+len(others) <= Limit
	uuids := php.List{}
	for _, device := range others {
		addable = addable && device.Lifecycle != "archived"
	}
	if addable {
		for _, device := range others {
			uuids = append(uuids, device.UUID)
		}
	}
	view := php.NewObject()
	view.Set("count", php.Int(len(others)))
	view.Set("can_add", addable)
	view.Set("device_uuids", uuids)

	return view
}

// offer is CarriedItems::offered: the actions the person may take, in order.
func offer(actions []string, allowed map[string]bool) []string {
	var offered []string
	for _, action := range actions {
		if may, needs := allowed[action]; !needs || may {
			offered = append(offered, action)
		}
	}

	return offered
}

// choose is CarriedItems::choose: the wanted action when offered, else the first.
func choose(actions []string, wanted string) string {
	if wanted != "" && slices.Contains(actions, wanted) {
		return wanted
	}

	return actions[0]
}

// offReason is CarriedItems::offReason: why a running automation that moves arrives
// off, or nil when it keeps running (FR-035).
func offReason(workflow workflowRow, target string, running, canActivate bool, inactive *string) *string {
	graph, _ := php.ObjectOf(decodedColumn(workflow.Workflow))
	if graph == nil {
		graph = php.NewObject()
	}
	var why string
	switch {
	case devices.WorkflowCommands(graph):
		why = "it sends device commands"
	case !running:
		why = "automations are turned off in " + target
	case !canActivate:
		why = "you can’t turn on automations in " + target
	case inactive != nil:
		why = *inactive + " arrives inactive"
	default:
		return nil
	}

	return &why
}

// lostRecipients is CarriedItems::lostRecipients: the alert recipients who would lose
// the automation, everyone but verified members of the target who can view its devices,
// by name.
func lostRecipients(ctx context.Context, workflow workflowRow, target int64) (php.List, error) {
	lost := php.List{}
	settings := decodedColumn(workflow.NotificationSettings)
	listed, ok := php.ObjectOf(lookup(settings, "recipient_ids"))
	if !ok || len(listed.Keys) == 0 {
		return lost, nil
	}
	var ids []int64
	for _, key := range listed.Keys {
		if id, isInt := listed.Values[key].(php.Int); isInt {
			ids = append(ids, int64(id))
		}
	}
	if len(ids) == 0 {
		return lost, nil
	}
	type recipient struct {
		ID           int64
		Name         string
		IsSuperAdmin bool
		Kept         bool
	}
	found, err := db.Select[recipient](ctx, `select users.id, users.name, users.is_super_admin,
		(users.email_verified_at is not null and exists (select 1 from public.organization_user membership
			join public.organizations organization on organization.id = membership.organization_id and organization.deleted_at is null
			where membership.user_id = users.id and membership.organization_id = ?)) as kept
		from public.users where users.id in (?) order by users.name`, target, db.In(ids))
	if err != nil {
		return nil, err
	}
	for _, user := range found {
		kept := user.Kept
		if kept && !user.IsSuperAdmin {
			held, err := authorization.HeldBy(ctx, user.ID)
			if err != nil {
				return nil, err
			}
			kept = held.In(target, authorization.DeviceView)
		}
		if !kept {
			lost = append(lost, user.Name)
		}
	}

	return lost, nil
}

// lostShares is CarriedItems::lostShares: shares that can't come along, every role
// share, since roles belong to one organization, and user shares of people who aren't
// members of the target.
func lostShares(ctx context.Context, dashboard int64, members []int64) (php.List, error) {
	query := `select case when share.role_id is not null then 'Role ' || coalesce(role.display_name, role.name, '') else coalesce(person.name, '') end
		from public.dashboard_shares share
		left join public.roles role on role.id = share.role_id
		left join public.users person on person.id = share.user_id
		where share.dashboard_id = ? and (share.role_id is not null`
	args := []any{dashboard}
	if len(members) == 0 {
		query += ` or true)`
	} else {
		query += ` or share.user_id not in (?))`
		args = append(args, db.In(members))
	}
	found, err := db.Select[string](ctx, query, args...)
	if err != nil {
		return nil, err
	}
	sort.Strings(found)
	lost := php.List{}
	for _, name := range found {
		lost = append(lost, name)
	}

	return lost, nil
}

// describe is CarriedItems::describe: what a rewrite leaves out, as the review lists it.
func describe(ctx context.Context, omitted dashboards.Omitted, organization int64, known map[string]movingDevice) (php.List, php.List, error) {
	name := func(uuid string) string {
		if device, found := known[uuid]; found {
			return device.Name
		}

		return "a removed device"
	}
	panels := php.List{}
	for _, panel := range omitted.Panels {
		text := panel.Title
		if len(panel.Devices) > 0 {
			var listed []string
			for _, uuid := range panel.Devices {
				listed = append(listed, name(uuid))
			}
			text += " (" + strings.Join(listed, ", ") + ")"
		}
		panels = append(panels, text)
	}
	for _, source := range omitted.Sources {
		panels = append(panels, source.Panel+" without "+name(source.DeviceUUID))
	}
	references := php.List{}
	if len(omitted.References) == 0 {
		return panels, references, nil
	}
	namesOf := func(table, kind string) (map[string]string, error) {
		var wanted []string
		for _, reference := range omitted.References {
			if reference.Kind == kind {
				wanted = append(wanted, reference.UUID)
			}
		}
		found := map[string]string{}
		if len(wanted) == 0 {
			return found, nil
		}
		rows, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.`+table+` where organization_id = ? and uuid::text in (?)`,
			organization, db.In(wanted))
		for _, row := range rows {
			found[row.UUID] = row.Name
		}

		return found, err
	}
	fences, err := namesOf("geofences", "geofence")
	if err != nil {
		return nil, nil, err
	}
	flows, err := namesOf("automation_workflows", "workflow")
	if err != nil {
		return nil, nil, err
	}
	for _, reference := range omitted.References {
		text := reference.Panel + ": "
		if reference.Kind == "geofence" {
			text += "geofence " + fences[reference.UUID]
		} else {
			text += "automation " + flows[reference.UUID]
		}
		references = append(references, strings.TrimRight(text, " \t\n\r\x00\x0B"))
	}

	return panels, references, nil
}

// names is CarriedItems::names: names in words, each once.
func names(listed []string) string {
	listed = unique(listed)
	switch len(listed) {
	case 0:
		return "the moved devices"
	case 1:
		return listed[0]
	}

	return strings.Join(listed[:len(listed)-1], ", ") + " and " + listed[len(listed)-1]
}

func unique(listed []string) []string {
	var kept []string
	for _, item := range listed {
		if !slices.Contains(kept, item) {
			kept = append(kept, item)
		}
	}

	return kept
}

func texts2List(listed []string) php.List {
	out := php.List{}
	for _, item := range listed {
		out = append(out, item)
	}

	return out
}

// decodedColumn is a stored JSON column as Eloquent's array cast reads it.
func decodedColumn(stored *string) php.Value {
	if stored == nil {
		return nil
	}
	decoded, _ := php.Decode([]byte(*stored))

	return decoded
}

func itoa(n int) string { return rules.String(php.Int(int64(n))) }
