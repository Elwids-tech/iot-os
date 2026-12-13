package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/support/conformance"
	"app/tests"
)

// What an organization's automation pages read (spec 041, Part 14b): the automation
// directory, the alert limits on a set of devices, and an automation's execution
// history (the series band, the timeline and one evaluation), replayed operation by
// operation on the recording's fixtures with the runtime faked on both sides.

// workflowHistoryPerson is who sent a recorded request, by its name: "" for nobody.
func workflowHistoryPerson(name string) string {
	switch rest := strings.TrimPrefix(name, "workflow-history."); {
	case strings.HasPrefix(rest, "viewer."):
		return "viewer@example.test"
	case strings.HasPrefix(rest, "nobody."):
		return "nobody@example.test"
	case strings.HasSuffix(rest, ".guest"):
		return ""
	}

	return "admin@example.test"
}

// replayWorkflowHistory replays, in order, the recorded requests of the operations
// named, each from the person it was recorded with.
func replayWorkflowHistory(t *testing.T, operations ...string) {
	t.Helper()
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-history.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-history.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{}
	for _, operation := range operations {
		wanted[operation] = true
	}
	names := []string{}
	for _, name := range order {
		example := tests.Recorded(t, name)
		path, _, _ := strings.Cut(example.Request.Path, "?")
		if id, _ := conformance.Operation(example.Request.Method, path); wanted[id] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		t.Fatalf("no recorded request of %v", operations)
	}
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	for _, name := range names {
		person := workflowHistoryPerson(name)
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
}

// timelineOperations are the timeline's two operations, whose ids the contract numbers.
func timelineOperations(t *testing.T) (list, one string) {
	t.Helper()
	list, _ = conformance.Operation("GET", "/api/v1/organizations/o/workflows/w/timeline")
	one, _ = conformance.Operation("GET", "/api/v1/organizations/o/workflows/w/timeline/1")

	return list, one
}

func Test_dag_index(t *testing.T)            { replayWorkflowHistory(t, "dag.index") }
func Test_workflow_alertLimits(t *testing.T) { replayWorkflowHistory(t, "workflow.alertLimits") }
func Test_dag_series(t *testing.T)           { replayWorkflowHistory(t, "dag.series") }
func Test_dag_timeline(t *testing.T) {
	list, _ := timelineOperations(t)
	replayWorkflowHistory(t, list)
}
func Test_dag_timeline_evaluation(t *testing.T) {
	_, one := timelineOperations(t)
	replayWorkflowHistory(t, one)
}
