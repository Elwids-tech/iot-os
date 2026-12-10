package agents

import "testing"

// Every tool the catalogue lists runs in this build (spec 041, Part 12h): a tool added
// to contracts/agents/tools.json needs its Go run too.
func TestEveryListedToolRuns(t *testing.T) {
	for _, name := range toolOrder {
		if _, runs := toolRuns[name]; !runs {
			t.Errorf("%s is listed but has no run in toolRuns", name)
		}
	}
	if len(toolRuns) != len(toolOrder) {
		t.Errorf("%d tools run, %d are listed", len(toolRuns), len(toolOrder))
	}
}
