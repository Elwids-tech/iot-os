package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"app/tests"
)

// A command's labels kept from the server's list by their places in it, as earlier
// versions did, say another state than the one they send. The review refuses them, also
// when a save could not ask the server, and the next save corrects them.
func Test_domain_deviceAdapters_CommandLabelsStandAtTheServersNumbers(t *testing.T) {
	answer := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true", "QUEUE_CONNECTION": "database",
		"IOT_ADAPTER_MANAGER_URL": server.URL, "IOT_ADAPTER_MANAGER_TOKEN": tests.ManagerToken,
		"IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-saves-opcua.setup"))
	exec(t, client, `update public.adapter_connections set write_identity = 'username' where uuid = '00000000-0000-4000-8000-0000000ad060'`)
	manager := signedInPerson(t, client, "admin@example.test")
	mode := func(states string) string {
		return `{"valid": true, "problems": [], "totals": {}, "equipment": [{"source_id": "L05/AHU-1", "readings": [{"key": "mode", "data_type": "state", "writable": true, ` + states + `}]}]}`
	}
	var body map[string]any
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves-opcua.store").Request.Body, &body); err != nil {
		t.Fatal(err)
	}
	var commands map[string]any
	if err := json.Unmarshal(tests.Recorded(t, "adapter-saves-opcua.update.commands").Request.Body, &commands); err != nil {
		t.Fatal(err)
	}
	body["source"] = commands["source"]
	path := acmeManagedPath + "/device-adapters"
	adapter := path + "/" + body["request_uuid"].(string)
	save := func(method, to string) {
		t.Helper()
		res := manager.Send(method, to, body, nil)
		if res.Status != http.StatusOK && res.Status != http.StatusCreated {
			t.Fatalf("saving answered %d %s", res.Status, res.Body)
		}
		var kept struct {
			Data struct {
				ArtifactUUID  string `json:"artifact_uuid"`
				DraftRevision int64  `json:"draft_revision"`
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &kept); err != nil {
			t.Fatal(err)
		}
		body["artifact_uuid"], body["draft_revision"] = kept.Data.ArtifactUUID, kept.Data.DraftRevision
	}
	labels := func(want string) {
		t.Helper()
		if got := value[string](t, client, `select string_agg(state->>'value' || ' ' || (state->>'label'), ', ' order by state->>'value')
			from public.device_profile_artifacts a, jsonb_array_elements(a.definition::jsonb->'parameters') parameter, jsonb_array_elements(parameter->'display'->'states') state
			where parameter->>'key' = 'mode' and a.uuid::text = ?`, body["artifact_uuid"]); got != want {
			t.Errorf("the labels are %q, not %q", got, want)
		}
	}
	review := func(holds ...string) {
		t.Helper()
		answers(t, manager.Send(http.MethodPost, adapter+"/test", map[string]any{"draft_revision": body["draft_revision"]}, nil), http.StatusOK, holds...)
	}

	answer = mode(`"states": ["Fault", "Off", "Hand"]`)
	save(http.MethodPost, path)
	labels("0 Auto, 1 Off, 2 Hand")

	answer = mode(`"states": ["Fault", null, "Off", "Hand"], "listed_states": ["Fault", "Off", "Hand"]`)
	reviewed := answer
	answer = `{"reason": "unreachable", "message": "The server could not be reached."}`
	save(http.MethodPut, adapter)
	labels("0 Auto, 1 Off, 2 Hand")
	answer = reviewed
	review(`"valid":false`, `The command Mode calls state 1 Off, which is another state on the server. Save this data source again to correct its labels.`)

	save(http.MethodPut, adapter)
	labels("0 Auto, 2 Off") // 0 was labelled by a person, and 1 has no name
	review(`"valid":true`, `"problems":[]`)
}
