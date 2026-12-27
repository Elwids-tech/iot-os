package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// The runtime sends a suspension's error text as its reason. Only a binding failure may
// tell the person that a bound device changed.
func Test_automation_suspension_says_why_it_stopped(t *testing.T) {
	const changed = "a bound device configuration changed"
	for i, each := range []struct{ reason, stopped, issue string }{
		{"binding_changed", "binding_changed", changed},
		{"binding_changed: sensor", "binding_changed", changed},
		{"binding unavailable: sensor", "binding_changed", changed},
		{"unmapped or incompatible binding: sensor", "binding_changed", changed},
		{"device_review_required: sensor", "device_review_required", "review"},
		{"source sample limit exceeded", "evaluation_failed", "could not be evaluated"},
		{"invalid serialized rule state", "evaluation_failed", "could not be evaluated"},
	} {
		t.Run(each.reason, func(t *testing.T) {
			a := newAlerting(t, 201)
			// The list shows the latest issue, and the recording has a later failed action.
			exec(t, a.client, `update public.automation_deployments set completed_at = '2027-01-01' where uuid = '`+coldRoomRuns+`'`)
			browser := tests.NewBrowser(t, a.client.Client)
			acme := value[string](t, a.client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
			res := browser.Send(http.MethodPost, "/api/internal/devices/events", map[string]any{
				"uuid": fmt.Sprintf("00000000-0000-4000-8000-0000000fd%03d", i), "type": "workflow.suspended.v1", "payload": map[string]any{
					"rule_uuid": coldRoom, "organization_uuid": acme,
					"operation_uuid": coldRoomRuns, "reason": each.reason}}, asRuntime)
			if res.Status != http.StatusOK {
				t.Fatalf("the suspension: %d %s", res.Status, res.Body)
			}
			if stopped := value[string](t, a.client, `select stopped_reason from public.automation_deployments where uuid = '`+coldRoomRuns+`'`); stopped != each.stopped {
				t.Errorf("recorded as %q", stopped)
			}
			person := tests.NewBrowser(t, a.client.Client)
			person.SignIn("admin@example.test")
			list := person.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/workflows/dag?search=Cold+room", nil, nil)
			var listed struct {
				Data []struct {
					LastIssue struct{ Message string } `json:"last_issue"`
				}
			}
			if err := json.Unmarshal([]byte(list.Body), &listed); err != nil || len(listed.Data) != 1 {
				t.Fatalf("the list: %d %s", list.Status, list.Body)
			}
			if message := listed.Data[0].LastIssue.Message; !strings.Contains(strings.ToLower(message), each.issue) {
				t.Errorf("the person is told: %s", message)
			}
		})
	}
}
