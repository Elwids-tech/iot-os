package agents

import (
	"context"
	"slices"

	"app/domain/access"
	"app/domain/devices"
	"app/support/php"
)

// The tools the portal's assistant shares with agents (ADR-078). The assistant has the one
// list of what it can do, and offers it here: a tool it gets reaches agents too, unless it
// says why not (domain/assistant/outsidetools.go). They run through runTool like every
// other, with the same checks, limits and activity.

// SharedTool is a tool of the assistant as an agent gets it.
type SharedTool struct {
	Name, Title, Description string
	// Level is the access level it needs, Permission what the catalogue says it needs.
	Level, Permission string
	Schema            *php.Object
	// ReadOnly is whether it changes nothing, OpenWorld whether it may reach a server that
	// is not the platform's.
	ReadOnly, OpenWorld bool
	// Activity is what a call is recorded as; nil records the name.
	Activity func(arguments *php.Object) string
	// Run runs it for the connection's person, in the organization of `in`.
	Run func(ctx context.Context, connection int64, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error)
}

// preparedWork is added to what a connection that may draft is told.
const preparedWork = " Changes you prepare with the `work_on_...` tools and `propose_thresholds` are proposals: nothing is saved until the person approves them in the portal, so give them the `portal_url` of the result."

// Share adds the assistant's tools to those agents are offered. It is called once, as the
// application starts.
func Share(tools []SharedTool) {
	for _, shared := range tools {
		if Serves(shared.Name) {
			panic("there are two agent tools named " + shared.Name)
		}
		agentTools = append(agentTools, agentTool{name: shared.Name, level: shared.Level, entry: shared.listed(), activity: shared.Activity})
		toolRuns[shared.Name] = func(ctx context.Context, call *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
			return shared.Run(ctx, call.connection, in, arguments)
		}
	}
}

// Serves is whether agents have a tool of this name.
func Serves(name string) bool {
	return slices.ContainsFunc(agentTools, func(tool agentTool) bool { return tool.name == name })
}

// listed is the tool as tools/list shows it. None can destroy anything (spec 004, FR-031).
func (t SharedTool) listed() *php.Object {
	hints := ordered("title", t.Title, "readOnlyHint", t.ReadOnly)
	if !t.ReadOnly {
		hints.Set("destructiveHint", false)
	}
	hints.Set("idempotentHint", t.ReadOnly)
	hints.Set("openWorldHint", t.OpenWorld)

	return ordered("name", t.Name, "title", t.Title, "description", t.Description, "inputSchema", t.Schema, "annotations", hints)
}

// Described is the tool as the catalogue under contracts/agents holds it.
func (t SharedTool) Described() *php.Object {
	entry := t.listed()
	entry.Set("access_level", t.Level)
	entry.Set("permission", t.Permission)

	return entry
}
