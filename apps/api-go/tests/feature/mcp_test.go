package feature_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"app/tests"
)

// The MCP endpoint (spec 041, Part 12d, T076): laravel/mcp's JSON-RPC over HTTP behind
// an agent's token and its connection, replayed in the order the PHP application was
// asked, then what it left behind held against what PHP left.

func Test_mcp(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "true", "true", "*")
	exec(t, client, recordedSQL(t, "mcp.setup"))
	agent := tests.NewBrowser(t, client.Client)
	order := recordedOrder(t, "mcp.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		agent.Replay(name)
	}
	// A connection that calls too often: 120 calls in the minute, then the 121st.
	busy := tests.Recorded(t, "mcp.busy")
	headers := map[string]string{}
	for header, value := range busy.Request.Headers {
		headers[header] = value
	}
	for n := range 120 {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": n + 1, "method": "ping"})
		if res := agent.Send("POST", "/mcp", json.RawMessage(body), headers); res.Status != 200 || strings.Contains(res.Body, `"error"`) {
			t.Fatalf("ping %d: %d %s", n+1, res.Status, res.Body)
		}
	}
	agent.Replay("mcp.busy")
	t.Logf("%d recorded requests replayed", len(order)+1)
	organizationEffects(t, client, "mcp.effects")

	// The tools, each recorded in the connection's activity.
	tools := recordedOrder(t, "mcp.tool.order")
	if len(tools) == 0 {
		t.Fatal("no recorded tool call to replay")
	}
	for _, name := range tools {
		agent.Replay(name)
	}
	organizationEffects(t, client, "mcp.tool.effects")
}

// With agents switched off the endpoint is not there, whatever the token.
func Test_mcp_switched_off(t *testing.T) {
	client := oauthBuild(t, oauthKeys(t), "false", "true", "*")
	agent := tests.NewBrowser(t, client.Client)
	for _, name := range []string{"mcp.off", "mcp.off.get"} {
		agent.Replay(name)
	}
}

// The Go build lists the tools of contracts/agents/tools.json, its own copy of which
// must not drift from it.
func Test_mcp_tool_catalogue(t *testing.T) {
	contract, err := os.ReadFile("../../../../contracts/agents/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile("../../domain/agents/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(contract, copied) {
		t.Fatal("domain/agents/tools.json differs from contracts/agents/tools.json: copy it again")
	}
}
