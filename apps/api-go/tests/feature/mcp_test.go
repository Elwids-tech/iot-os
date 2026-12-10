package feature_test

import (
	"encoding/json"
	"net/http"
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
	keys := oauthKeys(t)
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true",
		"IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	exec(t, client, recordedSQL(t, "mcp.setup"))
	agent := tests.NewBrowser(t, client.Client)
	// The agent's calls are checked against what the PHP application asked the runtime:
	// nothing, but for get_device_health.
	agent.Runtime = runtime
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

	// The overview (Part 12f): the portal's home for each person, and get_overview, over
	// fixtures in every state.
	exec(t, client, recordedSQL(t, "overview.setup"))
	admin, viewer, nobody, guest := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	for _, person := range []struct {
		browser *tests.Browser
		email   string
	}{{admin, "admin@example.test"}, {viewer, "viewer@example.test"}, {nobody, "nobody@example.test"}} {
		if res := person.browser.SignIn(person.email); res.Status != http.StatusOK {
			t.Fatalf("%s is not signed in: %d %s", person.email, res.Status, res.Body)
		}
	}
	overview := recordedOrder(t, "overview.order")
	if len(overview) == 0 {
		t.Fatal("no recorded overview to replay")
	}
	for _, name := range overview {
		browser := admin
		switch {
		case strings.HasPrefix(name, "mcp.tool."):
			browser = agent
		case name == "overview.viewer":
			browser = viewer
		case name == "overview.nobody":
			browser = nobody
		case name == "overview.guest":
			browser = guest
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "overview.effects")

	// One device's health (get_device_health): its state, source, offline alert and
	// readings, with the runtime answering each way it may.
	exec(t, client, recordedSQL(t, "health.setup"))
	health := recordedOrder(t, "health.order")
	if len(health) == 0 {
		t.Fatal("no recorded health call to replay")
	}
	for _, name := range health {
		agent.Replay(name)
	}
	organizationEffects(t, client, "health.effects")

	// One parameter's readings (get_measurements, Part 12g): history, increase and state,
	// with the runtime answering each way it may.
	exec(t, client, recordedSQL(t, "measurements.tool-setup"))
	measured := recordedOrder(t, "measurements.tool-order")
	if len(measured) == 0 {
		t.Fatal("no recorded get_measurements call to replay")
	}
	for _, name := range measured {
		agent.Replay(name)
	}
	organizationEffects(t, client, "measurements.tool-effects")

}

// Why a device or a data source is or is not delivering data (get_ingestion_diagnostics,
// Part 12h): every check ok, a problem and unknown, with the runtime answering each way
// it may, and data sources switched on as the PHP application had them.
func Test_mcp_ingestion_diagnostics(t *testing.T) {
	keys := oauthKeys(t)
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true",
		"IOT_ADAPTERS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	exec(t, client, recordedSQL(t, "mcp.setup"))
	exec(t, client, recordedSQL(t, "ingestion.setup"))
	agent := tests.NewBrowser(t, client.Client)
	agent.Runtime = runtime
	order := recordedOrder(t, "ingestion.order")
	if len(order) == 0 {
		t.Fatal("no recorded get_ingestion_diagnostics call to replay")
	}
	for _, name := range order {
		agent.Replay(name)
	}
	organizationEffects(t, client, "ingestion.effects")
}

// Where data sources are off, get_ingestion_diagnostics finds no data source; a device
// it still diagnoses.
func Test_mcp_ingestion_diagnostics_without_adapters(t *testing.T) {
	keys := oauthKeys(t)
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true",
		"IOT_AGENTS_REDIRECT_DOMAINS": "*", "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	exec(t, client, recordedSQL(t, "mcp.setup"))
	exec(t, client, recordedSQL(t, "ingestion.setup"))
	agent := tests.NewBrowser(t, client.Client)
	agent.Runtime = runtime
	order := recordedOrder(t, "ingestion.off-order")
	if len(order) == 0 {
		t.Fatal("no recorded call to replay")
	}
	for _, name := range order {
		agent.Replay(name)
	}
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
