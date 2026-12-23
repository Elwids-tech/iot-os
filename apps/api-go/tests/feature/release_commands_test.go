package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// What tooling/release/ship.py asks a release before and after it is shipped.
func Test_deployment_probe(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"FRONTEND_URL": "https://app.example.test", "APP_URL": "https://api.example.test", "IOT_AGENTS_ENABLED": "true"})
	exec(t, client, `insert into users (name, email, password, is_super_admin, created_at, updated_at) values ('Root', 'root@example.test', 'x', true, now(), now())`)
	request := `{
		"routes": [["GET", "api/v1/sign-up"], ["DELETE", "api/v1/admin/organizations/{any_name}"], ["POST", "api/v1/nothing-here"], ["DELETE", "api/v1/sign-up"]],
		"tables": ["brands", "no_such_table"],
		"columns": [["organizations", "two_step_required"], ["organizations", "no_such_column"]],
		"config": [["app.frontend_url", "https://app.example.test"], ["agents.resource", "https://api.example.test/mcp"], ["agents.enabled", true], ["agents.enabled", false], ["no.such_setting", 1]],
		"counts": [{"table": "users", "where": {"is_super_admin": true, "email": "root@example.test"}}, {"table": "users", "where": {"email": null}}, {"table": "users", "where": {"email": "root@example.test"}},
			{"table": "no_such_table", "where": {}}, {"table": "users", "where": {"no_such_column": 1}}],
		"runtime": true
	}`
	result := client.Command("deployment:probe --request=" + base64.StdEncoding.EncodeToString([]byte(request)))
	if result.Code != 0 {
		t.Fatalf("exit %d: %s%s %v", result.Code, result.Stdout, result.Stderr, result.Err)
	}
	_, line, found := strings.Cut(result.Stdout, "\nIOT-RELEASE-PROBE ")
	if !found {
		t.Fatalf("no marked line: %s", result.Stdout)
	}
	if strings.Contains(line, "example.test") {
		t.Errorf("the answer holds a setting's value: %s", line)
	}
	var answer map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &answer); err != nil {
		t.Fatal(err)
	}
	for section, want := range map[string]string{
		"routes": `[true,true,false,false]`, "tables": `[true,false]`, "columns": `[true,false]`,
		"config": `[true,true,true,false,null]`, "counts": `[1,0,1,null,null]`, "runtime": `"unavailable"`,
	} {
		if string(answer[section]) != want {
			t.Errorf("%s: %s, want %s", section, answer[section], want)
		}
	}
	for _, bad := range []string{"", "%%%", base64.StdEncoding.EncodeToString([]byte("{"))} {
		if refused := client.Command("deployment:probe --request=" + bad); refused.Code != 1 {
			t.Errorf("%q: exit %d", bad, refused.Code)
		}
	}
}

// A restart of Alertmanager leaves incidents open that it no longer reports. Only
// service incidents it does not name, last heard of over two minutes ago, are closed.
func Test_notifications_reconcile(t *testing.T) {
	client := tests.New(t)
	key := func(letter string) string { return strings.Repeat(letter, 64) }
	add := func(incident, source, seen string) {
		exec(t, client, `insert into notification_events (uuid, source, event_key, incident_key, severity, status, active, title, summary, service, environment, occurred_at, last_seen_at)
			values (gen_random_uuid(), '`+source+`', md5(random()::text), '`+incident+`', 'critical', 'firing', true, 'Down', 'It is down', 'api', 'staging', `+seen+`, `+seen+`)`)
	}
	const old = `(now() at time zone 'UTC') - interval '1 hour'`
	add(key("a"), "service", old)
	add(key("b"), "service", old)
	add(key("c"), "service", `now() at time zone 'UTC'`)
	add(key("d"), "device", old)

	for _, line := range []string{"notifications:reconcile", "notifications:reconcile --reported=nonsense"} {
		if refused := client.Command(line); refused.Code != 1 {
			t.Errorf("%s: exit %d", line, refused.Code)
		}
	}
	for _, want := range []string{`{"reconciled":1}`, `{"reconciled":0}`} {
		result := client.Command("notifications:reconcile --reported=" + key("b"))
		if result.Code != 0 || strings.TrimSpace(result.Stdout) != want {
			t.Fatalf("exit %d: %s%s, want %s", result.Code, result.Stdout, result.Stderr, want)
		}
	}
	left := value[string](t, client, `select string_agg(left(incident_key, 1) || ' ' || status || ' ' || active, ', ' order by incident_key, status) from notification_events`)
	if want := "a firing false, a resolved false, b firing true, c firing true, d firing true"; left != want {
		t.Errorf("left %s, want %s", left, want)
	}
}
