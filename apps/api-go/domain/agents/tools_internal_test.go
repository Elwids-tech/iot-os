package agents

import (
	"encoding/json"
	"testing"
)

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

// Agents never get a tool that can destroy something (spec 004, FR-031). A tool that does
// not say it only reads has to say it is not destructive: MCP reads silence as "may be".
func TestNoToolIsDestructive(t *testing.T) {
	for name, file := range map[string][]byte{"tools.json": catalogueJSON, "go-tools.json": goCatalogueJSON} {
		var catalogue struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnly    bool  `json:"readOnlyHint"`
					Destructive *bool `json:"destructiveHint"`
				} `json:"annotations"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(file, &catalogue); err != nil || len(catalogue.Tools) == 0 {
			t.Fatalf("%s: %d tools, %v", name, len(catalogue.Tools), err)
		}
		for _, tool := range catalogue.Tools {
			hint := tool.Annotations.Destructive
			if (hint != nil && *hint) || (hint == nil && !tool.Annotations.ReadOnly) {
				t.Errorf("%s: %s may be destructive", name, tool.Name)
			}
		}
	}
}
