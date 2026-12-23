package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"app/support/api"
)

const repliesBusy = "The server is being browsed too often. Wait a minute, then browse less widely: search instead of opening every folder."

// A connection takes only so many of the assistant's calls a minute: past them the tool
// answers with the refusal, and the plant's server is not asked. PHP's words, from
// OnboardingTools::connectionCall.
func Test_kept_replies_leave_a_busy_connection_alone(t *testing.T) {
	client, server := repliesStart(t)
	const connection = "a6c0ffee-0000-4000-8000-000000000a01"
	for range 60 {
		if refused, _, err := api.Attempt(client.Context(), "opcua-assistant:"+connection, api.PerMinute(60, "connection", nil)); err != nil || refused {
			t.Fatalf("refused %v, %v", refused, err)
		}
	}
	var step *repliesStep
	for i := range server.recording.Steps {
		found := &server.recording.Steps[i]
		if strings.HasPrefix(found.SQL, "insert into public.assistant_settings") {
			continue
		}
		if found.Name == "onboarding.opcua.ask" {
			exec(t, client, found.SQL)
		}
		if found.Name == "onboarding.opcua" {
			step = found
		}
	}
	var asked []string
	var outputs map[string]string
	server.instead = func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		var body struct {
			Input []struct {
				Type, Output string
				CallID       string `json:"call_id"`
			}
		}
		read, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(read, &body); err != nil {
			t.Error(err)
		}
		outputs = map[string]string{}
		for _, item := range body.Input {
			if item.Type == "function_call_output" {
				outputs[item.CallID] = item.Output
			}
		}
		// The first answer calls the tools; the last only speaks.
		answer := step.Exchanges[0].Answer
		if len(outputs) > 0 {
			answer = step.Exchanges[len(step.Exchanges)-1].Answer
		}
		w.Header().Set("Content-Type", answer.Type)
		io.WriteString(w, answer.Body)
	}
	repliesWrite(t, client, step.Run)

	refused := 0
	for _, output := range outputs {
		if strings.Contains(output, repliesBusy) {
			refused++
		}
	}
	// Every call naming the busy connection, the two with a wrong node too: the call is
	// counted before the node is read, as PHP does. The other connection still answers.
	if refused != 6 {
		t.Errorf("%d calls refused: %v", refused, outputs)
	}
	manager := 0
	for _, path := range asked {
		if strings.HasPrefix(path, "/opcua/") {
			manager++
		}
	}
	if manager != 1 {
		t.Errorf("asked %v", asked)
	}
	if status := value[string](t, client, `select status from public.assistant_runs where id = ?::uuid`, step.Run); status != "completed" {
		t.Errorf("status %s", status)
	}
}
