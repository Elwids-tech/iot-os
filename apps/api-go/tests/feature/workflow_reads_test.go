package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/support/conformance"
	"app/tests"
)

// What a workflow's pages read (spec 041, Part 14a): the list, the geofence node
// catalog, transitions, what runs, the location and alert overviews, and archiving
// and restoring an automation, replayed operation by operation on the recording's
// fixtures with the runtime faked on both sides.

// workflowReadsPerson is who sent a recorded request, by its name: "" for nobody.
func workflowReadsPerson(name string) string {
	switch rest := strings.TrimPrefix(name, "workflow-reads."); {
	case strings.HasPrefix(rest, "viewer."), strings.HasSuffix(rest, ".viewer"):
		return "viewer@example.test"
	case strings.HasPrefix(rest, "nobody."):
		return "nobody@example.test"
	case strings.HasSuffix(rest, ".guest"):
		return ""
	}

	return "admin@example.test"
}

// replayWorkflowReads replays, in order, the recorded requests of the operations
// named, each from the person it was recorded with.
func replayWorkflowReads(t *testing.T, operations ...string) *laraveltest.Client {
	t.Helper()
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "workflow-reads.order").Request.Body, &order); err != nil {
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
		// The list after archiving is the archive tests'.
		if id, _ := conformance.Operation(example.Request.Method, path); wanted[id] && (wanted["dag.archive"] || !strings.HasSuffix(name, ".after")) {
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
		person := workflowReadsPerson(name)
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

	return client
}

func Test_workflow_index(t *testing.T)     { replayWorkflowReads(t, "workflow.index") }
func Test_workflow_nodeTypes(t *testing.T) { replayWorkflowReads(t, "workflow.nodeTypes") }
func Test_workflow_transitions(t *testing.T) {
	replayWorkflowReads(t, "workflow.transitions")
}
func Test_workflow_execution(t *testing.T) { replayWorkflowReads(t, "workflow.execution") }
func Test_workflow_locationOverview(t *testing.T) {
	replayWorkflowReads(t, "workflow.locationOverview")
}
func Test_workflow_alertOverview(t *testing.T) {
	replayWorkflowReads(t, "workflow.alertOverview")
}

// Archiving and restoring change the list that follows them, and leave what PHP left.
func replayArchiving(t *testing.T) {
	client := replayWorkflowReads(t, "dag.archive", "dag.unarchive", "workflow.index")
	organizationEffects(t, client, "workflow-reads.effects")
}
func Test_dag_archive(t *testing.T)   { replayArchiving(t) }
func Test_dag_unarchive(t *testing.T) { replayArchiving(t) }
