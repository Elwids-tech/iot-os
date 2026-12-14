package adapters

import (
	"os"
	"testing"

	"app/support/php"
)

// The point map rules' own cases (contracts/pointmaps/v1/point-map.v1.rules.json, which
// the adapter manager's point-map.cjs is held to as well), with what the server says
// where a case gives it.
func TestThePointMapRulesFindWhatTheContractSays(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/pointmaps/v1/point-map.v1.rules.json")
	if err != nil {
		t.Fatal(err)
	}
	cases, _ := php.Decode(raw)
	for _, one := range cases.(php.List) {
		c := one.(*php.Object)
		description, _ := c.Get("description")
		data, _ := c.Get("data")
		var server *php.Object
		if given, found := c.Get("server"); found {
			server = given.(*php.Object)
		}
		wanted, _ := c.Get("problems")
		got := pointMapProblems(data, server)
		if len(got) != len(wanted.(php.List)) {
			t.Errorf("%s: found %v, want %v", description, got, wanted)

			continue
		}
		for i, problem := range wanted.(php.List) {
			if got[i].Rule != get(problem, "rule") || got[i].At != get(problem, "at") {
				t.Errorf("%s: problem %d is %v, want %v", description, i, got[i], problem)
			}
		}
	}
}
