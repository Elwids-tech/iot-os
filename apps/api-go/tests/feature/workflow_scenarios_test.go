package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/support/conformance"
	"app/tests"
)

// An automation's scenarios and reconciling an uncertain command (spec 041, Part 14c),
// replayed in the order they were recorded: a scenario saved, run or deleted changes
// what the next request reads. SQL steps (automations turned off and on) run where the
// recording ran them, and the rows left are compared with PHP's at the end.

// workflowScenariosPerson is who sent a recorded request, by its name: "" for nobody.
func workflowScenariosPerson(name string) string {
	switch rest := strings.TrimPrefix(name, "workflow-scenarios."); {
	case strings.HasPrefix(rest, "viewer."):
		return "viewer@example.test"
	case strings.HasPrefix(rest, "nobody."):
		return "nobody@example.test"
	case strings.HasSuffix(rest, ".guest"):
		return ""
	}

	return "admin@example.test"
}

// replayWorkflowScenarios replays the whole recording, then checks the requests of the
// operation named were among them.
func replayWorkflowScenarios(t *testing.T, operation string) {
	t.Helper()
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-scenarios.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-scenarios.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	replayed := 0
	for _, name := range order {
		example := tests.Recorded(t, name)
		if example.Request.Method == "SQL" {
			var sql string
			if err := json.Unmarshal(example.Request.Body, &sql); err != nil {
				t.Fatal(err)
			}
			exec(t, client, sql)

			continue
		}
		path, _, _ := strings.Cut(example.Request.Path, "?")
		if id, _ := conformance.Operation(example.Request.Method, path); id == operation {
			replayed++
		}
		person := workflowScenariosPerson(name)
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.Runtime = runtime
			if person != "" {
				browser.SignIn(person)
			}
			browsers[person] = browser
		}
		browser.Replay(name)
	}
	if replayed == 0 {
		t.Fatalf("no recorded request of %s", operation)
	}
	organizationEffects(t, client, "workflow-scenarios.effects")
}

// scenarioOperation is the operation a scenario request is for: the contract numbers
// the two saves.
func scenarioOperation(t *testing.T, method, path string) string {
	t.Helper()
	id, known := conformance.Operation(method, "/api/v1/organizations/o/workflows/w/scenarios"+path)
	if !known {
		t.Fatalf("no operation for %s %s", method, path)
	}

	return id
}

func Test_scenario_index(t *testing.T)   { replayWorkflowScenarios(t, "scenario.index") }
func Test_scenario_destroy(t *testing.T) { replayWorkflowScenarios(t, "scenario.destroy") }
func Test_scenario_history(t *testing.T) { replayWorkflowScenarios(t, "scenario.history") }
func Test_scenario_run(t *testing.T)     { replayWorkflowScenarios(t, "scenario.run") }
func Test_scenario_create(t *testing.T) {
	replayWorkflowScenarios(t, scenarioOperation(t, "POST", ""))
}
func Test_scenario_update(t *testing.T) {
	replayWorkflowScenarios(t, scenarioOperation(t, "PUT", "/s"))
}
func Test_dag_reconcile(t *testing.T) { replayWorkflowScenarios(t, "dag.reconcile") }
