package agents

import (
	"encoding/json"
	"slices"
	"strings"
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

// An agent never issues, sends, shares, schedules or deletes a report (spec 046, SC-011): there is
// no such tool, and saving takes nothing that does it.
func TestNoToolSendsAReport(t *testing.T) {
	var catalogue struct {
		Tools []struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(goCatalogueJSON, &catalogue); err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, tool := range catalogue.Tools {
		if !strings.Contains(tool.Name, "report") {
			continue
		}
		found = append(found, tool.Name)
		for _, word := range []string{"recipient", "email", "schedule", `"issue`, "share", "delete"} {
			// A share of the time is a figure.
			if strings.Contains(strings.ReplaceAll(string(tool.InputSchema), "share:time", ""), word) {
				t.Errorf("%s takes %s", tool.Name, word)
			}
		}
	}
	slices.Sort(found)
	if !slices.Equal(found, []string{"get_report", "list_reports", "save_report"}) {
		t.Errorf("the tools for reports are %v", found)
	}
}
