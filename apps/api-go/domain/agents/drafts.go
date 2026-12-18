package agents

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// The dashboard tools of the Go build (spec 004 US5, contracts/mcp-tools.md, ADR-060):
// reading dashboards, preparing one, preparing copies of one for many devices, and
// following a review. Preparing changes nothing; the person applies in the portal.

// copiesAtOnce is the most devices one prepare_dashboard_copies call copies onto.
const copiesAtOnce = 100

func init() {
	toolRuns["list_dashboards"] = runListDashboards
	toolRuns["get_dashboard"] = runGetDashboard
	toolRuns["prepare_dashboard"] = runPrepareDashboard
	toolRuns["prepare_dashboard_copies"] = runPrepareDashboardCopies
	toolRuns["get_review_status"] = runReviewStatus
}

// text is an argument as text, or "" when it is missing or null.
func text(arguments *php.Object, name string) string {
	if value, ok := arguments.Values[name]; ok && value != nil {
		return rules.String(value)
	}

	return ""
}

func invalidField(field, message string) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return &devices.AgentRefusal{Invalid: invalid}
}

// reviewURL is the portal page where the person reviews a group.
func reviewURL(ctx context.Context, call *agentCall, group string) string {
	return strings.TrimRight(settings.From(ctx).Portal, "/") + "/organizations/" + call.organizationUUID + "/agent-reviews/" + group
}

func dashboardURL(ctx context.Context, call *agentCall, uuid string) string {
	return strings.TrimRight(settings.From(ctx).Portal, "/") + "/organizations/" + call.organizationUUID + "/dashboards/" + uuid
}

// groupRules are the arguments every prepare tool takes to name its group.
var groupRules = [][2]string{
	{"group_id", "nullable|uuid"},
	{"task_title", "required_without:group_id|nullable|string|max:160"},
	{"summary", "required|string|max:240"},
}

// groupOf is the group a prepare call adds to, or the refusal when the one named is not
// the person's.
func groupOf(ctx context.Context, call *agentCall, arguments *php.Object) (*proposalGroup, *devices.AgentRefusal, error) {
	group, err := openGroup(ctx, call, text(arguments, "group_id"), strings.TrimSpace(text(arguments, "task_title")))
	if err != nil {
		return nil, nil, err
	}
	if group == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}

	return group, nil, nil
}

// prepared stores drafts in the group, a full group refused as invalid input.
func prepared(ctx context.Context, group *proposalGroup, drafts []draft) ([]string, *devices.AgentRefusal, error) {
	made, err := prepare(ctx, group, drafts)
	if errors.Is(err, errGroupFull) {
		return nil, invalidField("group_id", "A review holds at most "+strconv.Itoa(proposalsPerGroup)+" open proposals. Start another task, or ask the person to apply or discard some."), nil
	}

	return made, nil, err
}

func diagnosticsOf(problems []dashboards.Problem) []diagnostic {
	var found []diagnostic
	for _, problem := range problems {
		found = append(found, diagnostic{Severity: "error", Path: problem.Field, Message: problem.Message})
	}

	return found
}

func diagnosticList(found []diagnostic) php.List {
	list := php.List{}
	for _, each := range found {
		list = append(list, ordered("severity", each.Severity, "path", each.Path, "message", each.Message))
	}

	return list
}

// portalDefaults are the view a new dashboard opens with in the portal (DEFAULT_VIEW).
func portalDefaults() *php.Object {
	return ordered("range", ordered("mode", "relative", "preset", "6h"), "timezone", "browser", "refresh", php.Int(5))
}

func runListDashboards(ctx context.Context, call *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DashboardView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"search", "nullable|string|max:120"}, {"limit", "nullable|integer|min:1|max:50"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	limit := 20
	if text(arguments, "limit") != "" {
		limit = int(rules.Whole(arguments.Values["limit"]))
	}
	boards, err := dashboards.Visible(ctx, in, text(arguments, "search"), limit)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	var targets []string
	for _, board := range boards {
		devicesShown, err := dashboards.DevicesOf(board.Widgets)
		if err != nil {
			return nil, nil, err
		}
		listed = append(listed, ordered("uuid", board.UUID, "name", board.Name, "folder", board.Folder, "tags", board.Tags,
			"revision", php.Int(board.Revision), "devices", php.Int(len(devicesShown)), "may_edit", board.CanEdit, "portal_url", dashboardURL(ctx, call, board.UUID)))
		targets = append(targets, board.UUID)
	}

	return &devices.AgentResult{Data: ordered("dashboards", listed), Targets: targets}, nil, nil
}

func runGetDashboard(ctx context.Context, call *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DashboardView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"dashboard_uuid", "required|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	board, err := dashboards.Find(ctx, in, text(arguments, "dashboard_uuid"))
	if err != nil {
		return nil, nil, err
	}
	if board == nil || !board.CanView {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	panels, err := dashboards.Panels(board.Widgets)
	if err != nil {
		return nil, nil, err
	}
	shown, err := dashboards.DevicesOf(board.Widgets)
	if err != nil {
		return nil, nil, err
	}
	named, err := dashboards.ParametersOf(ctx, in.OrganizationID, shown)
	if err != nil {
		return nil, nil, err
	}
	deviceList := php.List{}
	for _, uuid := range shown {
		deviceList = append(deviceList, ordered("uuid", uuid, "name", named[uuid].Name))
	}
	layouts := board.Layouts
	if layouts == nil {
		layouts = php.NewObject()
	}
	data := ordered("uuid", board.UUID, "name", board.Name, "revision", php.Int(board.Revision), "archived", board.Archived, "may_edit", board.CanEdit,
		"folder", board.Folder, "tags", board.Tags, "devices", deviceList, "widgets", panels, "layouts", layouts, "defaults", board.Defaults,
		"portal_url", dashboardURL(ctx, call, board.UUID))

	return &devices.AgentResult{Data: data, Targets: append([]string{board.UUID}, shown...)}, nil, nil
}

func runPrepareDashboard(ctx context.Context, call *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, append([][2]string{
		{"dashboard_uuid", "nullable|uuid"}, {"revision", "required_with:dashboard_uuid|nullable|integer|min:1"},
		{"name", "required|string|max:120"}, {"document", "required|array"},
	}, groupRules...)); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	given, _ := php.ObjectOf(arguments.Values["document"])
	document := php.NewObject()
	document.Set("name", arguments.Values["name"])
	for _, key := range []string{"widgets", "layouts", "defaults", "tags", "folder"} {
		if value, found := given.Get(key); found {
			document.Set(key, value)
		}
	}
	if _, found := document.Get("widgets"); !found {
		document.Set("widgets", php.List{})
	}
	var board *dashboards.Board
	var target *string
	var base *int64
	if uuid := text(arguments, "dashboard_uuid"); uuid != "" {
		var err error
		if board, err = dashboards.Find(ctx, in, uuid); err != nil {
			return nil, nil, err
		}
		if board == nil || !board.CanView {
			return nil, &devices.AgentRefusal{NotFound: true}, nil
		}
		if !board.CanEdit {
			return nil, &devices.AgentRefusal{Denied: true}, nil
		}
		revision := rules.Whole(arguments.Values["revision"])
		if revision != board.Revision {
			return nil, &devices.AgentRefusal{Status: http.StatusConflict,
				Message: "The dashboard is at revision " + strconv.FormatInt(board.Revision, 10) + " now. Read it again with get_dashboard and prepare the change from that."}, nil
		}
		target, base = &board.UUID, &board.Revision
		document.Set("revision", php.Int(revision))
	} else if !in.Can(authorization.DashboardCreate) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	// Left out, the defaults are the dashboard's own, or the portal's for a new one.
	if _, found := document.Get("defaults"); !found {
		if board != nil && board.Defaults != nil {
			document.Set("defaults", board.Defaults)
		} else {
			document.Set("defaults", portalDefaults())
		}
	}
	checked, problems, err := dashboards.Check(ctx, in.OrganizationID, document, board != nil)
	if err != nil {
		return nil, nil, err
	}
	payload := document
	if checked != nil {
		payload = checked
	}
	payload.Delete("revision")
	group, refused, err := groupOf(ctx, call, arguments)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	found := diagnosticsOf(problems)
	made, refused, err := prepared(ctx, group, []draft{{kind: kindDashboard, target: target, baseRevision: base, summary: text(arguments, "summary"),
		payload: payload, diagnostics: found, subject: subjectOf(kindDashboard, target, payload)}})
	if err != nil || refused != nil {
		return nil, refused, err
	}
	data := ordered("group_id", group.UUID, "review_url", reviewURL(ctx, call, group.UUID),
		"proposal", ordered("uuid", made[0], "kind", kindDashboard, "status", "open", "summary", text(arguments, "summary")),
		"diagnostics", diagnosticList(found), "blocking", blocking(found), "waiting_for", nil)
	targets := []string{group.UUID, made[0]}
	if target != nil {
		targets = append(targets, *target)
	}

	return &devices.AgentResult{Data: data, Targets: targets}, nil, nil
}

func runPrepareDashboardCopies(ctx context.Context, call *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) || !in.Can(authorization.DashboardCreate) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, append([][2]string{
		{"source_dashboard_uuid", "required|uuid"},
		{"devices", "required|array|min:1|max:" + strconv.Itoa(copiesAtOnce)},
		{"devices.*", "array:device_uuid,name"},
		{"devices.*.device_uuid", "required|uuid|distinct"},
		{"devices.*.name", "nullable|string|max:120"},
		{"name_template", "nullable|string|max:120"},
	}, groupRules...)); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	board, err := dashboards.Find(ctx, in, text(arguments, "source_dashboard_uuid"))
	if err != nil {
		return nil, nil, err
	}
	if board == nil || !board.CanView {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	shown, err := dashboards.DevicesOf(board.Widgets)
	if err != nil {
		return nil, nil, err
	}
	if len(shown) != 1 {
		return nil, invalidField("source_dashboard_uuid", "The source dashboard must show exactly one device; it shows "+strconv.Itoa(len(shown))+"."), nil
	}
	source := strings.ToLower(shown[0])
	asked, _ := php.ObjectOf(arguments.Values["devices"])
	type wanted struct{ uuid, name string }
	var targets []wanted
	uuids := []string{source}
	for _, at := range asked.Keys {
		entry, _ := php.ObjectOf(asked.Values[at])
		uuid := strings.ToLower(rules.String(entry.Values["device_uuid"]))
		if uuid == source {
			return nil, invalidField("devices."+at+".device_uuid", "This is the device the source dashboard shows already."), nil
		}
		if slices.Contains(uuids, uuid) {
			return nil, invalidField("devices."+at+".device_uuid", "The devices."+at+".device_uuid field has a duplicate value."), nil
		}
		targets = append(targets, wanted{uuid, strings.TrimSpace(text(entry, "name"))})
		uuids = append(uuids, uuid)
	}
	parameters, err := dashboards.ParametersOf(ctx, in.OrganizationID, uuids)
	if err != nil {
		return nil, nil, err
	}
	for _, each := range targets {
		if _, found := parameters[each.uuid]; !found {
			return nil, &devices.AgentRefusal{NotFound: true}, nil
		}
	}
	template := text(arguments, "name_template")
	if strings.TrimSpace(template) == "" {
		template = board.Name + " – {device}"
	}
	var drafts []draft
	type copied struct {
		device, name string
		found        []diagnostic
		omitted      php.List
	}
	var copies []copied
	for _, each := range targets {
		onto := parameters[each.uuid]
		rewritten, err := dashboards.CopyOnto(board, parameters[source], onto)
		if err != nil {
			return nil, nil, err
		}
		deviceName := each.name
		if deviceName == "" {
			deviceName = onto.Name
		}
		name := strings.ReplaceAll(template, "{device}", deviceName)
		document := ordered("name", name, "widgets", rewritten.Widgets, "layouts", rewritten.Layouts, "defaults", board.Defaults, "tags", board.Tags, "folder", board.Folder)
		if board.Defaults == nil {
			document.Set("defaults", portalDefaults())
		}
		checked, problems, err := dashboards.Check(ctx, in.OrganizationID, document, false)
		if err != nil {
			return nil, nil, err
		}
		payload := document
		if checked != nil {
			payload = checked
		}
		found := diagnosticsOf(problems)
		omitted := php.List{}
		for _, panel := range rewritten.Omitted.Panels {
			omitted = append(omitted, ordered("id", panel.ID, "title", panel.Title))
			found = append(found, diagnostic{Severity: "warning", Path: "widgets", Message: "Left out \"" + panel.Title + "\": " + deviceName + " does not report what it shows."})
		}
		if len(rewritten.Widgets) == 0 {
			found = append(found, diagnostic{Severity: "error", Path: "widgets", Message: "No panel of the source shows anything " + deviceName + " reports."})
		}
		payload.Set("copy_of", ordered("dashboard_uuid", board.UUID, "revision", php.Int(board.Revision), "device_uuid", each.uuid, "source_device_uuid", source))
		payload.Set("omitted_panels", omitted)
		drafts = append(drafts, draft{kind: kindDashboard, summary: text(arguments, "summary"), payload: payload, diagnostics: found,
			subject: subjectOf(kindDashboard, nil, payload)})
		copies = append(copies, copied{each.uuid, rules.String(payload.Values["name"]), found, omitted})
	}
	group, refused, err := groupOf(ctx, call, arguments)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	made, refused, err := prepared(ctx, group, drafts)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	listed := php.List{}
	blocked := 0
	touched := []string{group.UUID, board.UUID}
	for i, each := range copies {
		if blocking(each.found) {
			blocked++
		}
		listed = append(listed, ordered("device_uuid", each.device, "name", each.name, "proposal_uuid", made[i], "blocking", blocking(each.found),
			"diagnostics", diagnosticList(each.found), "omitted_panels", each.omitted))
		touched = append(touched, each.device)
	}
	data := ordered("group_id", group.UUID, "review_url", reviewURL(ctx, call, group.UUID),
		"source", ordered("uuid", board.UUID, "name", board.Name, "revision", php.Int(board.Revision), "device_uuid", source),
		"copies", listed, "prepared", php.Int(len(made)), "blocking", php.Int(blocked))

	return &devices.AgentResult{Data: data, Targets: touched}, nil, nil
}

func runReviewStatus(ctx context.Context, call *agentCall, _ *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"group_id", "required|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	group, err := openGroup(ctx, call, text(arguments, "group_id"), "")
	if err != nil {
		return nil, nil, err
	}
	if group == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	if err := expire(ctx, group.ID); err != nil {
		return nil, nil, err
	}
	rows, err := db.Select[proposal](ctx, proposalColumns+`where p.agent_proposal_group_id = ? order by p.id`, group.ID)
	if err != nil {
		return nil, nil, err
	}
	status, err := db.SelectOne[string](ctx, `select status from public.agent_proposal_groups where id = ?`, group.ID)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	counts := map[string]int{}
	for _, row := range rows {
		counts[row.Status]++
		result, _ := php.Decode([]byte(stringOr(row.Result, "null")))
		listed = append(listed, ordered("uuid", row.UUID, "kind", row.Kind, "status", row.Status, "summary", row.Summary, "name", nameIn(row.Payload), "result", result))
	}
	tally := php.NewObject()
	for _, state := range []string{"open", "applied", "discarded", "expired", "superseded"} {
		tally.Set(state, php.Int(counts[state]))
	}
	data := ordered("group_id", group.UUID, "title", group.Title, "status", status, "review_url", reviewURL(ctx, call, group.UUID),
		"counts", tally, "proposals", listed)

	return &devices.AgentResult{Data: data, Targets: []string{group.UUID}}, nil, nil
}

// nameIn is a dashboard payload's name.
func nameIn(payload string) php.Value {
	decoded, _ := php.Decode([]byte(payload))
	object, _ := php.ObjectOf(decoded)
	if object == nil {
		return nil
	}

	return object.Values["name"]
}
