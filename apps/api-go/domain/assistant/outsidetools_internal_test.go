package assistant

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"app/domain/agents"
	"app/support/php"
)

const outsideContract = "../../../../contracts/agents/assistant-tools.json"

// notReachable are the assistant's tools and actions an agent can neither call nor is told
// why: each tool agents are offered none of, and each action their tool does not list.
func notReachable(tools []tool, offered map[string][]string) []string {
	var missing []string
	for _, t := range tools {
		if notOutside[t.Name] != "" {
			continue
		}
		name := t.Name
		if other := sameElsewhere[name]; other != "" {
			name = other
		}
		if known := outsideNames[t.Name].name; known != "" {
			name = known
		}
		actions, served := offered[name]
		if !served {
			missing = append(missing, t.Name)

			continue
		}
		for _, action := range actionsOf(t) {
			if key := t.Name + "." + action; notOutside[key] == "" && !slices.Contains(actions, action) {
				missing = append(missing, key)
			}
		}
	}

	return missing
}

func assistantsTools() []tool {
	a := &workspaceReply{automationReply{run: &run{}, conversation: &conversation{}}}
	tools, _ := everyTool(a)

	// Agents have the reports' own tools, not these.
	return append(tools, reportToolsOf(a)...)
}

// offeredOutside are the tools agents have, with the actions of those that take one.
func offeredOutside(t *testing.T) map[string][]string {
	t.Helper()
	offered := map[string][]string{}
	for _, file := range []string{"tools.json", "go-tools.json", "assistant-tools.json"} {
		raw, err := os.ReadFile("../../../../contracts/agents/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var catalogue struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Properties map[string]json.RawMessage
				}
			}
		}
		if err := json.Unmarshal(raw, &catalogue); err != nil {
			t.Fatal(err)
		}
		for _, each := range catalogue.Tools {
			if !agents.Serves(each.Name) {
				t.Errorf("%s is in contracts/agents and agents do not have it", each.Name)
			}
			var action struct{ Enum []string }
			if given, has := each.InputSchema.Properties["action"]; has {
				if err := json.Unmarshal(given, &action); err != nil {
					t.Fatal(err)
				}
			}
			offered[each.Name] = action.Enum
		}
	}

	return offered
}

// What the assistant can do, an agent can do over MCP, or notOutside says why not (ADR-078).
func TestAgentsCanDoWhatTheAssistantCan(t *testing.T) {
	tools, offered := assistantsTools(), offeredOutside(t)
	for _, missing := range notReachable(tools, offered) {
		t.Errorf("the assistant has %s and agents do not: offer it, or say why not in notOutside", missing)
	}
	// The labels name every tool and action too, whatever kind of work has them.
	known := map[string]bool{}
	for _, each := range tools {
		known[each.Name] = true
		for _, action := range actionsOf(each) {
			known[each.Name+"."+action] = true
		}
	}
	for name := range toolLabels {
		if !known[name] {
			t.Errorf("%s has a label and is in no kind of work this test reads", name)
		}
	}
	for name, reason := range notOutside {
		if !known[name] || len(reason) < 20 {
			t.Errorf("the exception %s names nothing the assistant has, or gives no reason", name)
		}
	}
	for name, other := range sameElsewhere {
		if !known[name] || offered[other] == nil && !agents.Serves(other) {
			t.Errorf("%s stands for %s, and one of them is not there", other, name)
		}
	}
}

// The check above finds a tool or an action that only the assistant has.
func TestAToolOnlyTheAssistantHasIsFound(t *testing.T) {
	offered := offeredOutside(t)
	added := profileTool(&workspaceReply{})
	added.Properties = object("action", object("enum", php.List{"schema", "a_new_action"}), "arguments_json", object())
	found := notReachable([]tool{added, {Name: "a_new_tool", Properties: object()}}, offered)
	if !slices.Equal(found, []string{profileToolName + ".a_new_action", "a_new_tool"}) {
		t.Errorf("found %v", found)
	}
}

// A tool nobody named here is offered under its own name, to a connection that may draft.
func TestANewToolReachesAgentsByDefault(t *testing.T) {
	made := outsideTool(tool{Name: "a_new_tool", Description: "New.", Properties: object("name", object("type", "string"))}, "help")
	if made.Name != "a_new_tool" || made.Level != "draft" || made.ReadOnly || made.Run == nil {
		t.Errorf("offered as %+v", made)
	}
}

// contracts/agents/assistant-tools.json is what agents are offered of the assistant's tools.
// UPDATE_CONTRACTS=1 writes it.
func TestAssistantToolsContract(t *testing.T) {
	list := php.List{}
	for _, each := range outsideCatalogue() {
		list = append(list, each)
	}
	var now bytes.Buffer
	if err := json.Indent(&now, []byte(php.EncodeFlags(object("catalogue_version", 1, "server", "iot-os", "build", "go", "tools", list), true, true)), "", "    "); err != nil {
		t.Fatal(err)
	}
	now.WriteByte('\n')
	if os.Getenv("UPDATE_CONTRACTS") != "" {
		if err := os.WriteFile(outsideContract, now.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := os.ReadFile(outsideContract)
	if err != nil || !bytes.Equal(kept, now.Bytes()) {
		t.Errorf("contracts/agents/assistant-tools.json is not what agents are offered (%v): run this test with UPDATE_CONTRACTS=1 and read the difference", err)
	}
}

// What agents read names nothing they do not have, and every action they do have.
func TestWhatAgentsReadIsForThem(t *testing.T) {
	for _, made := range outsideCatalogue() {
		name, description := made.Values["name"].(string), made.Values["description"].(string)
		for held := range notOutside {
			tool, action, several := strings.Cut(held, ".")
			if !several {
				action = tool
			} else if outsideNames[tool].name != name {
				continue
			}
			for _, said := range []string{" " + action + " {", " " + action + " (", " " + action + ",", " " + action + "."} {
				if strings.Contains(description, said) {
					t.Errorf("%s speaks of %s", name, held)
				}
			}
		}
		if strings.Contains(description, "below your answer") {
			t.Errorf("%s speaks of an answer in the portal", name)
		}
		for _, action := range values(lookup(made, "inputSchema", "properties", "action", "enum")) {
			if !strings.Contains(description, action.(string)) {
				t.Errorf("%s does not say what %s does", name, action)
			}
		}
		hints := made.Values["annotations"].(*php.Object)
		if hints.Values["readOnlyHint"] != true && hints.Values["destructiveHint"] != false {
			t.Errorf("%s may be destructive", name)
		}
	}
}
