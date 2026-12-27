package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/domain/adapters"
	"app/routes"
	"app/tests"
)

// What a building's server is written to and collected from, where the recorded answers
// (adapter_*_test.go, commands_test.go) have no case.

const (
	floorServer     = acmeManagedPath + "/device-adapters/00000000-0000-4000-8000-0000000ad050"     // adapter-reads.setup
	floorConnection = acmeManagedPath + "/adapter-connections/00000000-0000-4000-8000-0000000ad060" // adapter-reads.setup
	collectedDevice = "00000000-0000-4000-8000-0000000b3031"                                        // adapter-servers-deploys.setup
	towerServer     = "00000000-0000-4000-8000-0000000c0e01"                                        // commands.setup
)

// agreeable answers every request of the API with a yes, and keeps what it was asked.
// deploying is what happens while it carries a deployment out.
type agreeable struct {
	*httptest.Server
	deploying func()
	mu        sync.Mutex
	asked     []string
	last      map[string]string
}

func (a *agreeable) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.asked = append(a.asked, r.URL.Path)
	a.last[r.URL.Path] = string(body)
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/deploy" {
		if a.deploying != nil {
			a.deploying()
		}
		_, _ = io.WriteString(w, `{"applied": true, "broker_url": "mqtts://adapters.example.test:41901", "ca_certificate": "-----BEGIN CERTIFICATE-----\nMIIBservers\n-----END CERTIFICATE-----\n"}`)

		return
	}
	_, _ = io.WriteString(w, `{"ok": true, "valid": true, "diagnostics": []}`)
}

func newAgreeable(t *testing.T, more map[string]string) (*laraveltest.Client, *agreeable) {
	t.Helper()
	service := &agreeable{last: map[string]string{}}
	service.Server = httptest.NewServer(service)
	t.Cleanup(service.Close)
	env := map[string]string{
		"DEVICE_RUNTIME_URL": service.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken,
		"IOT_ADAPTER_MANAGER_URL": service.URL, "IOT_ADAPTER_MANAGER_TOKEN": tests.ManagerToken,
		"DEVICE_BROKER_ADMIN_URL": service.URL, "DEVICE_BROKER_ADMIN_TOKEN": "recorded-broker-token-0123456789",
		"DEVICE_MQTT_URL": "ssl://mqtt.example.test:8883", "IOT_ADAPTERS_ENABLED": "true",
		"QUEUE_CONNECTION": "database", "IOT_ADAPTER_QUEUE_CONNECTION": "database", "IOT_BUILDING_WRITES_ENABLED": "true",
	}
	for name, value := range more {
		env[name] = value
	}

	return tests.NewWithEnv(t, env), service
}

func (a *agreeable) times(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, one := range a.asked {
		if one == path {
			count++
		}
	}

	return count
}

// Platform staff turning an organization's building writes off or on deploys the data
// sources that write again, without or with the write sign-in.
func Test_v1_admin_organizations_buildingWrites_RedeploysWhatWrites(t *testing.T) {
	client, service := newAgreeable(t, map[string]string{"DEVICE_MQTT_CA_FILE": tests.Root() + "/contracts/firmware/fixtures/settings/test-ca.crt"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	exec(t, client, `update public.device_adapters set status = 'running' where id = 970044`)
	staff := signedInPerson(t, client, "manager@example.test")
	staff.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil)
	turn := func(enabled bool) {
		t.Helper()
		res := staff.Send(http.MethodPut, "/api/v1/admin/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc/building-writes", map[string]any{"enabled": enabled}, nil)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, `"enabled":`+strconv.FormatBool(enabled)) {
			t.Fatalf("turning the switch %v answered %d %s", enabled, res.Status, res.Body)
		}
	}
	deploy := func() string {
		t.Helper()
		queued := value[int64](t, client, `select coalesce(max(id), 0) from public.device_adapter_operations where device_adapter_id = 970044 and status = 'queued'`)
		if queued == 0 {
			t.Fatal("no deployment is queued")
		}
		if err := (adapters.DeployAdapter{Operation: queued}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}

		return service.last["/deploy"]
	}
	const deployments = `select count(*) from public.device_adapter_operations where device_adapter_id = 970044`

	turn(false)
	if sent := deploy(); strings.Contains(sent, "recorded-writer-password") {
		t.Error("the adapter kept the write sign-in after the switch was turned off")
	}
	turn(true)
	// Off and on again before that deployment is over: it is not asked for twice, and one
	// more follows once it is.
	turn(false)
	turn(true)
	if count := value[int64](t, client, deployments); count != 2 {
		t.Errorf("%d deployments were asked for", count)
	}
	if count := value[int64](t, client, `select count(*) from api_go.jobs where queue = 'device-adapters' and available_at > created_at`); count != 2 {
		t.Errorf("%d follow-ups are queued", count)
	}
	if sent := deploy(); !strings.Contains(sent, "recorded-writer-password") {
		t.Error("the adapter did not get the write sign-in back")
	}
	if err := (adapters.FollowWriteSwitches{Connection: 970031, Actor: 13, Attempt: 1}).Handle(client.Context()); err != nil {
		t.Fatal(err)
	}
	if count := value[int64](t, client, deployments); count != 3 {
		t.Errorf("after the follow-up %d deployments were asked for", count)
	}

	// A paused connection is left alone.
	deploy()
	exec(t, client, `update public.adapter_connections set state = 'paused' where id = 970031`)
	turn(false)
	if count := value[int64](t, client, deployments); count != 3 {
		t.Errorf("a paused connection was deployed: %d", count)
	}
	logged := value[string](t, client, `select string_agg(replace(event, 'organization.building_writes_turned_', ''), ',' order by id) from public.activity_log where event like 'organization.building_writes_%'`)
	if logged != "off,on,off,on,off" {
		t.Errorf("the activity says %q", logged)
	}
}

// collectedBirth is a birth of VAV 2, the device of adapter-servers-deploys.setup.
func collectedBirth(t *testing.T, client *laraveltest.Client, uuid, session string, metrics ...string) map[string]any {
	t.Helper()
	named := []any{}
	for _, name := range metrics {
		named = append(named, map[string]any{"name": name, "datatype": "Double", "value": 12})
	}

	return map[string]any{"uuid": uuid, "type": "discovery.birth.v1", "payload": map[string]any{
		"connection_uuid": value[string](t, client, `select c.uuid::text from public.sparkplug_connections c join public.sparkplug_gateways g on g.sparkplug_connection_id = c.id where g.id = 970371`),
		"edge_node_id":    "adapter-00000000-0000-4000-8000-0000000ad050", "device_id": "src-vav-2", "session_id": session,
		"received_at": client.Now().UTC().Format("2006-01-02T15:04:05Z"), "metrics": named,
	}}
}

// A command point a source reports only after its map was deployed is carried to the
// collected device at the source's next birth, or once the deployment in its way is applied.
func Test_internal_devices_events_BirthCarriesCommandPoints(t *testing.T) {
	const collected = `select coalesce(string_agg(m->>'metric' || '=' || coalesce(m->>'command_metric', 'none'), ',' order by m->>'metric'), 'none')
		from public.devices d join public.device_configurations c on c.uuid = coalesce(d.desired_configuration_uuid, d.applied_configuration_uuid),
			jsonb_array_elements(c.definition::jsonb->'mappings') m where d.id = 970331`
	const configurations = `select count(*) from public.device_configurations where device_id = 970331`
	setup := func(t *testing.T, stored string) (*laraveltest.Client, func(map[string]any)) {
		client, _ := newAgreeable(t, nil)
		exec(t, client, recordedSQL(t, "adapter-reads.setup"))
		exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
		exec(t, client, `update public.device_adapters set status = 'running', applied_revision_uuid = '00000000-0000-4000-8000-0000000ad051' where id = 970044`)
		exec(t, client, `update public.sparkplug_connections set group_id = 'adapters-kept' where id = (select sparkplug_connection_id from public.sparkplug_gateways where id = 970371)`)
		exec(t, client, `update public.device_discovery_candidates set metrics = ?::jsonb where id = 970341`, stored)
		client.Freeze()
		runtime := tests.NewBrowser(t, client.Client)

		return client, func(event map[string]any) {
			t.Helper()
			if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", event, asRuntime); res.Status != http.StatusOK {
				t.Fatalf("the event answered %d %s", res.Status, res.Body)
			}
		}
	}
	applied := func(client *laraveltest.Client, uuid string) map[string]any {
		return map[string]any{"uuid": uuid, "type": "device.applied.v1", "payload": map[string]any{
			"organization_uuid": "5e4df502-c1d7-437b-a9a5-0a82240b21dc", "device_uuid": collectedDevice,
			"operation_uuid":     value[string](t, client, `select uuid::text from public.device_operations where device_id = 970331 order by id desc limit 1`),
			"configuration_uuid": value[string](t, client, `select desired_configuration_uuid::text from public.devices where id = 970331`),
			"generation":         value[int64](t, client, `select deployment_generation from public.devices where id = 970331`),
		}}
	}

	t.Run("at the next birth", func(t *testing.T) {
		client, report := setup(t, `[{"name": "temperature", "datatype": "Double"}]`)
		report(collectedBirth(t, client, "00000000-0000-4000-8000-ffff00000301", "after-deploy", "flow"))
		if got := value[string](t, client, collected); got != "flow=flow" {
			t.Fatalf("the device commands %s", got)
		}
		report(applied(client, "00000000-0000-4000-8000-ffff00000302"))
		made := value[int64](t, client, configurations)
		report(collectedBirth(t, client, "00000000-0000-4000-8000-ffff00000303", "again", "flow"))
		if now := value[int64](t, client, configurations); made != 2 || now != made {
			t.Errorf("the device has %d configurations, then %d", made, now)
		}
		if by := value[string](t, client, `select u.email from public.device_configurations c join public.users u on u.id = c.created_by where c.device_id = 970331 order by c.id desc limit 1`); by != "admin@example.test" {
			t.Errorf("the configuration is by %s", by)
		}
	})
	t.Run("at a birth already stored", func(t *testing.T) {
		client, report := setup(t, `[{"name": "flow", "datatype": "Double"}]`)
		report(collectedBirth(t, client, "00000000-0000-4000-8000-ffff00000304", "restart", "flow"))
		if got := value[string](t, client, collected); got != "flow=flow" {
			t.Errorf("the device commands %s", got)
		}
	})
	t.Run("once the deployment in its way is applied", func(t *testing.T) {
		client, report := setup(t, `[{"name": "flow", "datatype": "Double"}]`)
		// The map had no command when the pending deployment was made.
		exec(t, client, `update public.device_adapter_revisions set definition = replace(definition::text, '"command"', '"later"')::json where id = 970055`)
		manager := signedInPerson(t, client, "admin@example.test")
		draft := map[string]any{"draft_revision": 2, "artifact_uuid": "00000000-0000-4000-8000-0000000ad002", "candidate_uuid": "00000000-0000-4000-8000-0000000b3041",
			"birth_revision": 4, "mappings": []any{map[string]any{"parameter_uuid": "00000000-0000-4000-8000-0000000ad0a1", "metric": "flow", "conversion_mode": "none"}}}
		if res := manager.Send(http.MethodPut, acmeManagedPath+"/devices/"+collectedDevice+"/configuration", draft, nil); res.Status != http.StatusOK {
			t.Fatalf("the draft answered %d %s", res.Status, res.Body)
		}
		if res := manager.Send(http.MethodPost, acmeManagedPath+"/devices/"+collectedDevice+"/activate", map[string]any{"draft_revision": 3}, nil); res.Status != http.StatusAccepted && res.Status != http.StatusOK {
			t.Fatalf("the activation answered %d %s", res.Status, res.Body)
		}
		exec(t, client, `update public.device_adapter_revisions set definition = replace(definition::text, '"later"', '"command"')::json where id = 970055`)
		report(collectedBirth(t, client, "00000000-0000-4000-8000-ffff00000305", "early", "flow"))
		if got := value[string](t, client, collected); got != "flow=none" {
			t.Fatalf("while its deployment waits the device commands %s", got)
		}
		report(applied(client, "00000000-0000-4000-8000-ffff00000306"))
		if got := value[string](t, client, collected); got != "flow=flow" {
			t.Errorf("after its deployment the device commands %s", got)
		}
	})
}

// A building is commanded only while the platform, the organization and the connection all
// allow it, and nothing is prepared or sent when one does not.
func Test_v1_organizations_devices_commands_send_NeedsEveryWriteSwitch(t *testing.T) {
	for name, one := range map[string]struct {
		env, change, reason, message string
	}{
		"the platform's": {"false", `select 1`, "deployment_off", "Writing to a building is turned off for this platform. The platform operator turns it on."},
		"the organization's": {"true", `update public.organizations set building_writes_enabled = false where id = 1`, "organization_off",
			"Writing to a building is turned off for this organization. Platform staff turn it on."},
		"the sign-in": {"true", `update public.adapter_connections set write_identity = null where uuid = '` + towerServer + `'`, "no_write_sign_in",
			"The connection Tower server has no write sign-in."},
		"the connection's": {"true", `update public.adapter_connections set write_enabled = false where uuid = '` + towerServer + `'`, "connection_off",
			"Writing is turned off on the connection Tower server."},
	} {
		t.Run(name, func(t *testing.T) {
			client, service := newAgreeable(t, map[string]string{"IOT_BUILDING_WRITES_ENABLED": one.env})
			exec(t, client, recordedSQL(t, "commands.setup"))
			exec(t, client, one.change)
			before := value[int64](t, client, `select (select count(*) from public.device_commands) + (select count(*) from public.device_outbox)`)
			res := sendDamper(t, client, 40)
			var body struct{ Message, Reason string }
			_ = json.Unmarshal([]byte(res.Body), &body)
			if res.Status != http.StatusConflict || body.Reason != one.reason || body.Message != one.message {
				t.Errorf("the command answered %d %s", res.Status, res.Body)
			}
			if after := value[int64](t, client, `select (select count(*) from public.device_commands) + (select count(*) from public.device_outbox)`); after != before {
				t.Error("a refused command was kept or published")
			}
			if asked := service.times("/internal/command-check"); asked != 0 {
				t.Errorf("the runtime was asked %d times", asked)
			}
		})
	}
}

// sendDamper sends the damper of the building's unit in commands.setup, as its organization's
// administrator.
func sendDamper(t *testing.T, client *laraveltest.Client, to float64) *webtest.Response {
	t.Helper()
	device := value[string](t, client, `select d.uuid::text from public.devices d where d.applied_configuration_uuid = '00000000-0000-4000-8000-0000000c0c03'`)

	return signedInPerson(t, client, "admin@example.test").Send(http.MethodPost, acmeManagedPath+"/devices/"+device+"/commands/send", map[string]any{
		"configuration_uuid": "00000000-0000-4000-8000-0000000c0c03", "parameter_uuid": "00000000-0000-4000-8000-0000000c0b03",
		"idempotency_key": "00000000-0000-4000-8000-0000000f" + strconv.Itoa(1000+int(to)), "value": to}, nil)
}

// A command the building refuses fails with the building's reason; any other status keeps none.
func Test_internal_devices_events_BuildingRefusesACommand(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "commands.setup"))
	runtime := tests.NewBrowser(t, client.Client)
	const words = "The building's server does not let this point be written. The server answered BadNotWritable."
	for i, one := range []struct{ status, diagnostic, reason string }{
		{"failed", words, "not_writable"}, {"observed", "The device subsequently reported the requested state.", "none"},
	} {
		res := sendDamper(t, client, float64(20+i))
		var sent struct{ Data struct{ UUID string } }
		if err := json.Unmarshal([]byte(res.Body), &sent); err != nil || res.Status != http.StatusCreated {
			t.Fatalf("the command answered %d %s", res.Status, res.Body)
		}
		device := value[string](t, client, `select d.uuid::text from public.devices d join public.device_commands c on c.device_id = d.id where c.uuid = ?::uuid`, sent.Data.UUID)
		report := map[string]any{"uuid": "00000000-0000-4000-8000-ffff0000031" + strconv.Itoa(i), "type": "command.status.v1", "payload": map[string]any{
			"organization_uuid": "5e4df502-c1d7-437b-a9a5-0a82240b21dc", "device_uuid": device, "command_uuid": sent.Data.UUID,
			"status": one.status, "reason": "not_writable", "diagnostic": one.diagnostic, "sent_at": client.Now().UTC().Format("2006-01-02T15:04:05.000Z")}}
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", report, asRuntime); res.Status != http.StatusOK {
			t.Fatalf("the report answered %d %s", res.Status, res.Body)
		}
		kept := value[string](t, client, `select status || '|' || coalesce(reason, 'none') || '|' || coalesce(diagnostic, '') from public.device_commands where uuid = ?::uuid`, sent.Data.UUID)
		if kept != one.status+"|"+one.reason+"|"+one.diagnostic {
			t.Errorf("the command is %q", kept)
		}
	}
	if logged := value[string](t, client, `select properties->>'reason' from public.activity_log where event like '%command.failed' order by id desc limit 1`); logged != "not_writable" {
		t.Errorf("the activity says %q", logged)
	}
}

// An administrator of two organizations reaches nothing of the one through the other's
// address, on any route of a data source or a building's server.
func Test_v1_organizations_deviceAdapters_StayInTheirOrganization(t *testing.T) {
	client, service := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, `update public.model_has_roles set role_id = (select id from public.roles where organization_id = 2 and name = 'organization-admin')
		where organization_id = 2 and model_id = 1`)
	manager := signedInPerson(t, client, "admin@example.test")
	const state = `select md5(coalesce((select string_agg(a::text, '|' order by id) from public.device_adapters a), '') || coalesce((select string_agg(c::text, '|' order by id) from public.adapter_connections c), ''))
		|| (select count(*) from public.device_adapter_operations) || '/' || (select count(*) from api_go.jobs)`
	before := value[string](t, client, state)
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	tried := 0
	for _, operation := range routes.Operations {
		path, ofAdapter := strings.CutPrefix(operation.Path, "/v1/organizations/{organization}/device-adapters/{adapter}")
		base := "/device-adapters/00000000-0000-4000-8000-0000000ad050"
		if !ofAdapter {
			var ofConnection bool
			if path, ofConnection = strings.CutPrefix(operation.Path, "/v1/organizations/{organization}/adapter-connections/{connection}"); !ofConnection {
				continue
			}
			base = "/adapter-connections/00000000-0000-4000-8000-0000000ad060"
		}
		path = base + parameter.ReplaceAllString(path, board)
		tried++
		client.Travel(11 * time.Second)
		if res := manager.Send(operation.Method, harbourManagedPath+path, nil, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s answered %d %.200s", operation.Method, path, res.Status, res.Body)
		}
		if operation.Method == http.MethodGet && path == base {
			if res := manager.Send(operation.Method, acmeManagedPath+path, nil, nil); res.Status == http.StatusNotFound {
				t.Errorf("%s is not there in its own organization either", path)
			}
		}
	}
	if tried < 35 {
		t.Errorf("only %d routes were tried", tried)
	}
	if service.times("/deploy") != 0 || value[string](t, client, state) != before {
		t.Error("a request through another organization changed something")
	}
}

// Managing devices is not enough to set what a building may be written with.
func Test_v1_organizations_adapterConnections_WritingNeedsItsOwnPermission(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Adapter.write-access')`)
	manager := signedInPerson(t, client, "admin@example.test")
	const state = `select c::text from public.adapter_connections c where id = 970031`
	before := value[string](t, client, state)
	for _, one := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/write-sign-in", map[string]any{"identity": "username", "username": "writer", "password": "placeholder-write-password"}},
		{http.MethodPut, "/writing", map[string]any{"enabled": true}},
		{http.MethodDelete, "/write-sign-in", nil},
	} {
		if res := manager.Send(one.method, floorConnection+one.path, one.body, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s %s answered %d %s", one.method, one.path, res.Status, res.Body)
		}
	}
	if value[string](t, client, state) != before {
		t.Error("a refused request changed the connection")
	}
	if res := manager.Send(http.MethodPut, floorConnection, map[string]any{"name": "Floor three"}, nil); res.Status != http.StatusOK {
		t.Errorf("renaming the connection answered %d %s", res.Status, res.Body)
	}
}

// An organization's connections and points stop at the platform's limits.
func Test_v1_organizations_adapterConnections_StopAtTheLimits(t *testing.T) {
	client, _ := newAgreeable(t, map[string]string{"IOT_OPCUA_MAX_CONNECTIONS": "2", "IOT_OPCUA_MAX_POINTS": "0"})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	// What already runs may be deployed again, however low the limit is set.
	exec(t, client, `update public.device_adapters set applied_revision_uuid = null where id = 970044`)
	manager := signedInPerson(t, client, "admin@example.test")
	connection := map[string]any{"name": "Roof BMS", "endpoint_url": "opc.tcp://roof.example.test:4840", "security_policy": "Basic256Sha256", "security_mode": "SignAndEncrypt",
		"identity": "username", "username": "roof", "password": "placeholder-roof-password"}
	res := manager.Send(http.MethodPost, acmeManagedPath+"/adapter-connections", connection, nil)
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, "This organization has reached its limit of 2 OPC UA connections.") {
		t.Errorf("a third connection answered %d %s", res.Status, res.Body)
	}
	if count := value[int64](t, client, `select count(*) from public.adapter_connections where organization_id = 1`); count != 2 {
		t.Errorf("the organization has %d connections", count)
	}
	res = manager.Send(http.MethodPost, floorServer+"/deploy", map[string]any{"request_uuid": "b5c0ffee-0000-4000-8000-00000000e0a1", "draft_revision": 1}, nil)
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, " over this organization's limit of 0. Remove points or ask the platform operator for a higher limit.") {
		t.Errorf("a deployment past the point limit answered %d %s", res.Status, res.Body)
	}
	if queued := value[int64](t, client, `select count(*) from public.device_adapter_operations where uuid = 'b5c0ffee-0000-4000-8000-00000000e0a1'`); queued != 0 {
		t.Error("the refused deployment is queued")
	}
}

// Sixty requests a minute to one building's server, over every way of browsing it; another
// server has its own sixty.
func Test_v1_organizations_adapterConnections_BrowsingIsLimited(t *testing.T) {
	client, service := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	client.Freeze()
	manager := signedInPerson(t, client, "admin@example.test")
	for range 60 {
		if res := manager.Send(http.MethodPost, floorConnection+"/nodes/search", map[string]any{"text": ""}, nil); res.Status != http.StatusUnprocessableEntity {
			t.Fatalf("a search answered %d %s", res.Status, res.Body)
		}
	}
	for path, body := range map[string]map[string]any{"/nodes/search": {"text": "Damper"}, "/nodes/read": {"nodes": []string{"nsu=urn:example:bms;s=X"}}} {
		if res := manager.Send(http.MethodPost, floorConnection+path, body, nil); res.Status != http.StatusTooManyRequests {
			t.Errorf("past the limit %s answered %d", path, res.Status)
		}
	}
	if service.times("/opcua/search")+service.times("/opcua/read") != 0 {
		t.Error("the server was asked past the limit")
	}
	annex := acmeManagedPath + "/adapter-connections/00000000-0000-4000-8000-0000000ad061"
	if res := manager.Send(http.MethodPost, annex+"/nodes/search", map[string]any{"text": ""}, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("another server answered %d", res.Status)
	}
	client.Travel(61 * time.Second)
	if res := manager.Send(http.MethodPost, floorConnection+"/nodes/search", map[string]any{"text": ""}, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("a minute later a search answered %d", res.Status)
	}
}

// Archiving a device a data source feeds ends its installation, which frees the source for
// another device.
func Test_v1_organizations_devices_archive_FreesItsSource(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-servers-deploys.setup"))
	exec(t, client, `update public.devices set applied_configuration_uuid = null, desired_configuration_uuid = null, deployment_status = 'inactive'
		where uuid = ?::uuid`, collectedDevice)
	manager := signedInPerson(t, client, "admin@example.test")
	revision := value[int64](t, client, `select draft_revision from public.devices where uuid = ?::uuid`, collectedDevice)
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/devices/"+collectedDevice+"/archive", map[string]any{"draft_revision": revision}, nil); res.Status != http.StatusOK {
		t.Fatalf("archiving answered %d %s", res.Status, res.Body)
	}
	ended := value[string](t, client, `select i.ended_reason || '|' || (i.ended_at is not null)::text || '|' || (d.reserved_source_uuid is null)::text || '|' || d.lifecycle
		from public.devices d join public.device_installations i on i.device_id = d.id where d.uuid = ?::uuid`, collectedDevice)
	if ended != "archived|true|true|archived" {
		t.Errorf("the archived device is %q", ended)
	}
}
