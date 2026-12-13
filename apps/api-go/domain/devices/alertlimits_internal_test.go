package devices

import (
	"encoding/json"
	"os"
	"testing"

	"app/support/php"
)

// The limits read out of each graph of contracts/rules/v2/alert-limits.fixture.json are
// the fixture's, as the PHP application's DeploymentGraph and the runtime read them.
func TestAlertLimitsFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/rules/v2/alert-limits.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name     string          `json:"name"`
			Workflow json.RawMessage `json:"workflow"`
			Limits   json.RawMessage `json:"limits"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, c := range file.Cases {
		graph, _ := php.Decode(c.Workflow)
		want, _ := php.Decode(c.Limits)
		got := php.List{}
		for _, limit := range alertLimitsOf(graph) {
			got = append(got, limit.object())
		}
		if string(php.Encode(got)) != string(php.Encode(want)) {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, php.Encode(got), php.Encode(want))
		}
	}
	for _, definition := range []string{`null`, `{"binding":{"device_uuid":"x"}}`, `{"nodes":"none","edges":[[]],"bindings":[1]}`,
		`{"bindings":[],"nodes":[{"id":"a","type":"cooldown.v1","config":[]},{"id":"b","type":"cooldown.v1","config":[]},{"id":"alert","type":"action.alert.v1","config":[]}],` +
			`"edges":[{"source":"a","source_port":"out","target":"b","target_port":"in"},{"source":"b","source_port":"out","target":"a","target_port":"in"},{"source":"a","source_port":"out","target":"alert","target_port":"in"}]}`} {
		graph, _ := php.Decode([]byte(definition))
		if limits := alertLimitsOf(graph); len(limits) != 0 {
			t.Errorf("%s has limits %v", definition, limits)
		}
	}
	for value, want := range map[float64]float64{1.005: 1.01, 2.5: 3, -2.5: -3, 123456.75: 123456.8, 0.000123456789012: 0.000123456789} {
		places := 1
		if value == 1.005 {
			places = 2
		} else if value == 2.5 || value == -2.5 {
			places = 0
		} else if value < 1 {
			places = 12
		}
		if got := phpRound(value, places); got != want {
			t.Errorf("round(%v, %d) = %v, want %v", value, places, got, want)
		}
	}
}
