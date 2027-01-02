package assistant

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/api"
	"app/support/php"
)

// What the assistant's tools did (FR-040): one row for each call, with the things it named
// and how it ended. Never what it was called with or what it answered.

// toolLabels say what a tool does while it runs, by tool and action.
var toolLabels = map[string]string{
	guidesToolName: "Searching the guides",
	switchToolName: "Changing to the right work",
	applyToolName:  "Saving the approved section",

	"get_overview":              "Checking what needs attention",
	findDevicesTool:             "Looking for devices",
	"get_device_health":         "Reading the device's state",
	"get_measurements":          "Reading past values",
	"get_ingestion_diagnostics": "Checking how data arrives",
	"list_alerts":               "Looking for alerts",
	listSitesTool:               "Looking for sites",
	compareTool:                 "Comparing",
	totalUsageTool:              "Adding up what was used",
	listPlacesTool:              "Looking through the hierarchy",
	findReadingsTool:            "Finding what the devices measure",
	groupFiguresTool:            "Working out figures for each group",
	showPanelTool:               "Preparing a chart",
	listDashboardsTool:          "Looking for dashboards",
	getDashboardTool:            "Reading the dashboard",
	draftDashboardTool:          "Drafting the dashboard",
	decideDraftTool:             "Settling the draft",
	findItemsTool:               "Looking for it by name",
	readThresholdsTool:          "Reading the thresholds",
	proposeThresholdsTool:       "Preparing thresholds",
	listReportsTool:             "Looking for reports",
	getReportTool:               "Reading the report",
	draftReportTool:             "Drafting the report",
	decideReportTool:            "Settling the draft",
	unmetToolName:               "Noting what is missing",
	tourToolName:                "Finding what to show",

	profileToolName:                       "Working on the device profile",
	profileToolName + ".schema":           "Checking what a profile can hold",
	profileToolName + ".read_target":      "Reading the profile",
	profileToolName + ".find_profiles":    "Looking for profiles",
	profileToolName + ".read_profile":     "Reading a profile",
	profileToolName + ".source":           "Reading the attached file",
	profileToolName + ".record_facts":     "Noting what the file says",
	profileToolName + ".ask_questions":    "Preparing questions",
	profileToolName + ".preview_section":  "Preparing a section to review",
	profileToolName + ".validate":         "Checking the profile",
	profileToolName + ".test_calculation": "Testing a calculation",
	profileToolName + ".offer_firmware":   "Preparing a firmware starter",

	onboardingToolName:                        "Working on the data source",
	onboardingToolName + ".find":              "Looking for adapters and profiles",
	onboardingToolName + ".ask_questions":     "Preparing questions",
	onboardingToolName + ".recommend_path":    "Choosing how the device connects",
	onboardingToolName + ".propose_adapter":   "Preparing an adapter to review",
	onboardingToolName + ".status":            "Checking the setup steps",
	onboardingToolName + ".samples":           "Reading received samples",
	onboardingToolName + ".fetch_now":         "Fetching from the vendor's API",
	onboardingToolName + ".test_decoder":      "Testing the decoder",
	onboardingToolName + ".propose_change":    "Preparing a change to review",
	onboardingToolName + ".repropose":         "Updating a change to review",
	onboardingToolName + ".next_step":         "Finding the next step",
	onboardingToolName + ".read_source":       "Reading the attached file",
	onboardingToolName + ".offer_firmware":    "Preparing a firmware starter",
	onboardingToolName + ".opcua_browse":      "Browsing the OPC UA server",
	onboardingToolName + ".opcua_read":        "Reading from the OPC UA server",
	onboardingToolName + ".propose_point_map": "Preparing a point map to review",

	workflowToolName:                       "Working on the automation",
	workflowToolName + ".discover":         "Looking for devices and conditions",
	workflowToolName + ".schema":           "Checking what an automation can hold",
	workflowToolName + ".find_devices":     "Looking for devices",
	workflowToolName + ".find_geofences":   "Looking for boundaries",
	workflowToolName + ".preview_workflow": "Checking the automation",
}

// recorded is the tool with each call shown to the person as it starts and kept when it
// ends.
func (a *workspaceReply) recorded(t tool) tool {
	run, organization, user := t.Handle, a.conversation.OrganizationID, a.conversation.UserID
	t.Handle = func(ctx context.Context, arguments php.Value) (string, error) {
		// An action is the model's text, so only one there is is kept.
		name := t.Name
		if action, _ := lookup(arguments, "action").(string); toolLabels[name+"."+action] != "" {
			name += "." + action
		}
		if a.unified() {
			label := toolLabels[name]
			if name == compareTool {
				label = comparing(arguments)
			}
			if err := emit(ctx, a.conversation.ID, &a.run.ID, "tool", object("name", name, "label", label)); err != nil {
				return "", err
			}
		}
		a.called, a.lookedUp = a.called || t.Name != switchToolName, a.lookedUp || slices.Contains(lookups, t.Name)
		started := time.Now()
		answer, failure := run(ctx, arguments)
		outcome, reason := outcomeOf(answer, failure)
		_, err := db.Exec(context.WithoutCancel(ctx), `insert into public.assistant_activity (run_id, organization_id, user_id, tool, targets, outcome, reason, duration_ms, created_at)
			values (?::uuid, ?, ?, ?, ?::jsonb, ?, ?, ?, ?)`, a.run.ID, organization, user, name, php.EncodeStored(targetsOf(arguments), false), outcome, reason,
			time.Since(started).Milliseconds(), date.Now(ctx).UTC().Format(time.DateTime))
		if failure != nil {
			return answer, failure
		}

		return answer, err
	}

	return t
}

// outcomeOf is how a call ended: a refusal the model can act on, or a failure it is told
// nothing of. The reason is a code, as a refusal's words may name what was asked for.
func outcomeOf(answer string, failure error) (outcome string, reason any) {
	if failure != nil {
		var refusal *toolRefusal
		if errors.As(failure, &refusal) && (refusal.Reason != nil || refusal.Details != nil) {
			return "refused", "refused"
		}

		return "failed", nil
	}
	if !strings.HasPrefix(answer, `{"error"`) {
		return "answered", nil
	}
	refused, _ := php.Decode([]byte(answer))
	code, _ := lookup(refused, "code").(string)
	switch {
	case code != "":
		return "refused", code
	case !empty(lookup(refused, "details")):
		return "refused", "invalid_input"
	case lookup(refused, "reason") != nil:
		return "refused", "refused"
	case strings.Contains(rulesText(lookup(refused, "error")), "too large") || strings.Contains(rulesText(lookup(refused, "error")), "Too many"):
		return "refused", "too_large"
	}

	return "failed", nil
}

func rulesText(value php.Value) string {
	text, _ := value.(string)

	return text
}

// targetsOf are the things a call named: the first twenty UUIDs its arguments give under
// `uuid`, `..._uuid`, `..._uuids` or `proposal_id`.
func targetsOf(arguments php.Value) php.List {
	targets := php.List{}
	add := func(value php.Value) {
		text, _ := value.(string)
		text = strings.ToLower(text)
		if !api.IsUUID(text) || len(targets) == 20 {
			return
		}
		for _, known := range targets {
			if known == php.Value(text) {
				return
			}
		}
		targets = append(targets, text)
	}
	var walk func(value php.Value)
	walk = func(value php.Value) {
		switch v := value.(type) {
		case php.List:
			for _, one := range v {
				walk(one)
			}
		case *php.Object:
			for _, key := range v.Keys {
				one := v.Values[key]
				switch {
				case key == "arguments_json":
					if text, isText := one.(string); isText && len(text) <= maxWorkflowBytes*2 {
						inside, _ := php.Decode([]byte(text))
						walk(inside)
					}
				case key == "uuid", strings.HasSuffix(key, "_uuid"), key == "proposal_id":
					add(one)
				case strings.HasSuffix(key, "_uuids"):
					for _, each := range values(one) {
						add(each)
					}
				default:
					walk(one)
				}
			}
		}
	}
	walk(arguments)

	return targets
}
