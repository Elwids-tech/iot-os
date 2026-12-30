package feature_test

import (
	"encoding/base64"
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
	// This build lists its own tools after the PHP application's (ADR-060).
	agent.Amend = withGoTools(t)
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

// The Go build lists the tools of contracts/agents/tools.json and of
// contracts/agents/go-tools.json, its own copies of which must not drift from them.
func Test_mcp_tool_catalogue(t *testing.T) {
	for _, file := range []string{"tools.json", "go-tools.json"} {
		contract, err := os.ReadFile("../../../../contracts/agents/" + file)
		if err != nil {
			t.Fatal(err)
		}
		copied, err := os.ReadFile("../../domain/agents/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(contract, copied) {
			t.Fatalf("domain/agents/%s differs from contracts/agents/%s: copy it again", file, file)
		}
	}
}

// withGoTools changes the PHP application's recorded tool lists to this build's: its
// own tools (contracts/agents/go-tools.json, then the assistant's) follow the PHP application's, those a read
// connection may use for one, all of them for a connection that also prepares drafts.
// A page that stops before the PHP tools end is unchanged. The server's instructions
// become this build's (withGoInstructions).
func withGoTools(t *testing.T) func(name string, body []byte) []byte {
	t.Helper()
	var tools []map[string]any
	for _, file := range []string{"go-tools.json", "assistant-tools.json"} {
		raw, err := os.ReadFile("../../../../contracts/agents/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var catalogue struct {
			Tools []map[string]any `json:"tools"`
		}
		if err := json.Unmarshal(raw, &catalogue); err != nil {
			t.Fatal(err)
		}
		tools = append(tools, catalogue.Tools...)
	}
	var read, all []any
	for _, tool := range tools {
		// Offered only on a connection to all of a person's organizations (spec 044).
		if tool["name"] == "list_organizations" {
			continue
		}
		level := tool["access_level"]
		delete(tool, "access_level")
		delete(tool, "permission")
		if level == "read" {
			read = append(read, tool)
		}
		all = append(all, tool)
	}
	// Its list_alerts also takes when they were raised (spec 046).
	var alerts map[string]any
	raw, err := os.ReadFile("../../../../contracts/agents/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool["name"] == "list_alerts" {
			alerts = tool
			delete(alerts, "access_level")
			delete(alerts, "permission")
		}
	}
	extra := map[string][]any{"mcp.tools": read, "mcp.tools.many": read, "mcp.tools.last": read, "mcp.tools.bad-cursor": read, "mcp.latest.tools": read, "mcp.tools.drafts": all}

	return func(name string, body []byte) []byte {
		body = withGoInstructions(body)
		more, listed := extra[name]
		if !listed && name != "mcp.tools.next" {
			return body
		}
		var answer map[string]any
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatal(err)
		}
		result, _ := answer["result"].(map[string]any)
		tools, _ := result["tools"].([]any)
		for i, tool := range tools {
			if recorded, _ := tool.(map[string]any); recorded["name"] == "list_alerts" {
				tools[i] = alerts
			}
		}
		tools = append(tools, more...)
		// This one asks for three a page from the seventh, and the read tools now go on past it.
		if name == "mcp.tools.last" && len(tools) > 3 {
			tools = tools[:3]
			result["nextCursor"] = base64.StdEncoding.EncodeToString([]byte(`{"offset":9}`))
		}
		result["tools"] = tools
		changed, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}

		return changed
	}
}

// phpClosing ends the PHP application's instructions, which still speak of reviews;
// this build's agents save dashboards instead (ADR-064).
const phpClosing = "Never ask the person for passwords, keys or device credentials. Prepared changes are proposals: give the person the `review_url` so they can review and apply them."

// withGoInstructions changes the instructions in a recorded answer to this build's: the
// same, but for how they end, which depends on the connection's access level.
func withGoInstructions(body []byte) []byte {
	text := string(body)
	if !strings.Contains(text, phpClosing) {
		return body
	}
	closing := "Never ask the person for passwords, keys or device credentials."
	if strings.Contains(text, "with Read and drafts access") {
		closing += " Dashboards you save are the person's and start private to them (a change keeps a dashboard's access): give them the `portal_url` so they can open it, ask for changes, and share it when they choose." +
			" Reports you save are drafts in the person's name: the platform calculates every figure, and the person checks and issues them in the portal." +
			" Changes you prepare with the `work_on_...` tools and `propose_thresholds` are proposals: nothing is saved until the person approves them in the portal, so give them the `portal_url` of the result."
	}

	return []byte(strings.NewReplacer(phpClosing, closing, "You cannot publish, activate", "You cannot publish, issue, activate").Replace(text))
}
