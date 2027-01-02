package agents

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// The dashboard tools of the Go build (spec 004 US5, contracts/mcp-tools.md, ADR-060,
// ADR-064): reading dashboards, saving one, and saving copies of one for many devices.
// Saves are the person's, checked as a portal save is; a new dashboard starts private
// to the person until they share it.

// copiesAtOnce is the most devices one copy_dashboard call copies onto.
const copiesAtOnce = 100

func init() {
	toolRuns["list_dashboards"] = runListDashboards
	toolRuns["get_dashboard"] = runGetDashboard
	toolRuns["save_dashboard"] = runSaveDashboard
	toolRuns["copy_dashboard"] = runCopyDashboard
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

func dashboardURL(ctx context.Context, in *access.Context, uuid string) string {
	return dashboards.Address(settings.From(ctx).Portal, in, uuid)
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

func runListDashboards(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	return dashboards.ToolList(ctx, in, settings.From(ctx).Portal, arguments)
}

func runGetDashboard(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DashboardView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"dashboard_uuid", "required|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	board, refusal, err := dashboards.ToolFind(ctx, in, text(arguments, "dashboard_uuid"))
	if err != nil || refusal != nil {
		return nil, refusal, err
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
		"portal_url", dashboardURL(ctx, in, board.UUID))

	return &devices.AgentResult{Data: data, Targets: append([]string{board.UUID}, shown...)}, nil, nil
}

// saveRefusal is a failed check as the refusal a portal save answers with, the document's
// fields under `document.`.
func saveRefusal(problems []dashboards.Problem) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	for _, problem := range problems {
		field := problem.Field
		if field != "name" {
			field = "document." + field
		}
		invalid.Add(field, problem.Message)
	}

	return &devices.AgentRefusal{Invalid: invalid}
}

// savedBoard is a saved dashboard as the save tools answer it.
func savedBoard(ctx context.Context, in *access.Context, board *dashboards.Board) *php.Object {
	return ordered("uuid", board.UUID, "name", board.Name, "revision", php.Int(board.Revision), "access", board.Access,
		"portal_url", dashboardURL(ctx, in, board.UUID))
}

func runSaveDashboard(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{
		{"dashboard_uuid", "nullable|uuid"}, {"revision", "required_with:dashboard_uuid|nullable|integer|min:1"},
		{"name", "required|string|max:120"}, {"document", "required|array"},
	}); invalid.Any() {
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
	uuid, revision := text(arguments, "dashboard_uuid"), int64(0)
	if uuid != "" {
		revision = rules.Whole(arguments.Values["revision"])
	}
	board, refusal, err := dashboards.ToolEdit(ctx, in, uuid, revision)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	checked, problems, err := dashboards.Checked(ctx, in, board, document)
	if err != nil {
		return nil, nil, err
	}
	if len(problems) > 0 {
		return nil, saveRefusal(problems), nil
	}
	// Links the dashboard has already may lead to one this person cannot open.
	links := dashboards.AllLinksOf(document.Values["widgets"])
	if board != nil {
		had := dashboards.AllLinksOf(board.Widgets)
		links = slices.DeleteFunc(links, func(uuid string) bool { return slices.Contains(had, uuid) })
	}
	for _, uuid := range links {
		if why, err := dashboards.LinkRefused(ctx, in, []string{uuid}); err != nil {
			return nil, nil, err
		} else if why != "" {
			return nil, invalidField("document.widgets", why), nil
		}
	}
	saved, err := dashboards.SaveChecked(ctx, in, board, checked, dashboards.AgentOrigin)
	if errors.Is(err, dashboards.ErrChanged) {
		return nil, dashboards.Moved, nil
	}
	if err != nil {
		return nil, nil, err
	}

	return &devices.AgentResult{Data: ordered("dashboard", savedBoard(ctx, in, saved), "created", board == nil), Targets: []string{saved.UUID}}, nil, nil
}

func runCopyDashboard(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) || !in.Can(authorization.DashboardCreate) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{
		{"source_dashboard_uuid", "required|uuid"},
		{"devices", "required|array|min:1|max:" + strconv.Itoa(copiesAtOnce)},
		{"devices.*", "array:device_uuid,name"},
		{"devices.*.device_uuid", "required|uuid|distinct"},
		{"devices.*.name", "nullable|string|max:120"},
		{"name_template", "nullable|string|max:120"},
	}); invalid.Any() {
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
	listed := php.List{}
	saved, skipped := 0, 0
	touched := []string{board.UUID}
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
		omitted := php.List{}
		for _, panel := range rewritten.Omitted.Panels {
			omitted = append(omitted, ordered("id", panel.ID, "title", panel.Title))
		}
		entry := ordered("device_uuid", each.uuid, "name", name, "saved", false, "dashboard", nil, "problems", php.List{}, "omitted_panels", omitted)
		touched = append(touched, each.uuid)
		if len(rewritten.Widgets) == 0 {
			entry.Set("problems", php.List{ordered("path", "widgets", "message", "No panel of the source shows anything "+deviceName+" reports.")})
			listed = append(listed, entry)
			skipped++
			continue
		}
		document := ordered("name", name, "widgets", rewritten.Widgets, "layouts", rewritten.Layouts, "defaults", board.Defaults, "tags", board.Tags, "folder", board.Folder)
		if board.Defaults == nil {
			document.Delete("defaults")
		}
		checked, problems, err := dashboards.Checked(ctx, in, nil, document)
		if err != nil {
			return nil, nil, err
		}
		if len(problems) > 0 {
			found := php.List{}
			for _, problem := range problems {
				found = append(found, ordered("path", problem.Field, "message", problem.Message))
			}
			entry.Set("problems", found)
			listed = append(listed, entry)
			skipped++
			continue
		}
		made, err := dashboards.SaveChecked(ctx, in, nil, checked, dashboards.AgentOrigin)
		if err != nil {
			return nil, nil, err
		}
		entry.Set("saved", true)
		entry.Set("dashboard", savedBoard(ctx, in, made))
		listed = append(listed, entry)
		touched = append(touched, made.UUID)
		saved++
	}
	data := ordered("source", ordered("uuid", board.UUID, "name", board.Name, "revision", php.Int(board.Revision), "device_uuid", source),
		"copies", listed, "saved", php.Int(saved), "skipped", php.Int(skipped))

	return &devices.AgentResult{Data: data, Targets: touched}, nil, nil
}
