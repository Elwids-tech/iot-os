package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/domain/integrations"
	"app/support/outbound"
	"app/tests"
)

// What the integration API and webhooks do when something changes between two requests, or
// while a stream is open. The recorded answers (integration_*_test.go) are of a grant that
// stands still.

const (
	acmeManagedPath     = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	harbourManagedPath  = "/api/v1/organizations/273b9281-7968-4d18-bac3-c5c9c9bedf5b"
	acmeIntegrationPath = "/api/integration/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	livePumps           = "00000000-0000-4000-8000-0000000ab0c7" // apps.stream-setup
	livePumpsToken      = "990023|recorded-token-23"
	hallScopeApp        = "00000000-0000-4000-8000-0000000ab0e2" // apps.setup
	hallScopeToken      = "990007|recorded-token-7"
	eventReader         = "00000000-0000-4000-8000-0000000ab0e8" // apps.events-setup
	receiverURL         = "https://hooks.example.test/events"
)

// signedInPersonIntegrations is a browser with the person signed in.
func signedInPersonIntegrations(t *testing.T, client *laraveltest.Client, email string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn(email)

	return browser
}

// asApplication sends one request with an application's token.
func asApplication(browser *tests.Browser, token, path string, headers ...string) (int, map[string]any, string) {
	sent := map[string]string{"Authorization": "Bearer " + token}
	for i := 0; i+1 < len(headers); i += 2 {
		sent[headers[i]] = headers[i+1]
	}
	res := browser.Send(http.MethodGet, acmeIntegrationPath+path, nil, sent)
	body := map[string]any{}
	_ = json.Unmarshal([]byte(res.Body), &body)

	return res.Status, body, res.Body
}

func codesOf(t *testing.T, body map[string]any) string {
	t.Helper()
	codes := []string{}
	for _, one := range list(t, body["data"]) {
		codes = append(codes, object(t, one)["code"].(string))
	}

	return strings.Join(codes, ",")
}

// liveRuntime is a device runtime that answers each stream it is asked for with the next
// script. A script's frames are written first; then its change is made, and time passes until
// the relay lets the stream go. A script that ends is a runtime that went away.
type liveRuntime struct {
	*httptest.Server
	client  *laraveltest.Client
	mu      sync.Mutex
	scripts []liveScript
	asked   []string
}

type liveScript struct {
	frames string
	change func()
	pass   time.Duration
	// late is sent after `change` if the relay is still reading, and `dropped` runs
	// once it has stopped, before time passes again.
	late    string
	dropped func()
}

func (l *liveRuntime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.asked = append(l.asked, r.URL.Query().Get("devices")+" after "+r.URL.Query().Get("after"))
	var script liveScript
	if len(l.scripts) > 0 {
		script, l.scripts = l.scripts[0], l.scripts[1:]
	}
	l.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, script.frames)
	w.(http.Flusher).Flush()
	if script.pass == 0 {
		return
	}
	// The relay reads the database only once time has passed, so the change is alone on it.
	if script.change != nil {
		script.change()
	}
	for range 100 {
		select {
		case <-r.Context().Done():
			if script.dropped != nil {
				script.dropped()
				l.client.Travel(script.pass)
			}

			return
		case <-time.After(100 * time.Millisecond):
			l.client.Travel(script.pass)
		}
		if script.late != "" {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
				fmt.Fprint(w, script.late)
				w.(http.Flusher).Flush()
				script.late = ""
			}
		}
	}
}

func newLiveRuntime(t *testing.T, more map[string]string) (*laraveltest.Client, *liveRuntime) {
	t.Helper()
	live := &liveRuntime{}
	live.Server = httptest.NewServer(live)
	t.Cleanup(live.Close)
	env := map[string]string{"DEVICE_RUNTIME_URL": live.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
	for name, value := range more {
		env[name] = value
	}
	live.client = tests.NewWithEnv(t, env)
	exec(t, live.client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, live.client, recordedSQL(t, "apps.stream-setup"))

	return live.client, live
}

func openFrame(position string) string {
	return `event: open` + "\n" + `data: {"schema_version":"telemetry-stream-open.v1","position":"` + position + `","devices":2,"opened_at":"2026-11-07T09:41:58Z"}` + "\n\n"
}

func readingFrame(position, device string) string {
	return "event: reading\nid: " + position + "\n" + `data: {"schema_version":"telemetry-stream.v1","position":"` + position + `","device_uuid":"` + device + `"}` + "\n\n"
}

func closedFrame(reason, position string) string {
	return "event: closed\n" + `data: {"schema_version":"telemetry-stream-closed.v1","reason":"` + reason + `","position":"` + position + `"}` + "\n\n"
}

// An open stream ends, with its reason, soon after the access it was opened with does.
func Test_integration_telemetry_stream_ClosesWhenAccessEnds(t *testing.T) {
	const application = `update public.integration_applications set `
	for name, one := range map[string]struct {
		change string
		pass   time.Duration
		reason string
	}{
		"the grant changed": {application + `grant_revision = grant_revision + 1 where uuid = '` + livePumps + `'`, 31 * time.Second, "grant_changed"},
		// A saved grant also takes the token: the client learns the grant changed.
		"the grant changed and the token went": {`with gone as (delete from public.personal_access_tokens where id = 990023)
			` + application + `grant_revision = grant_revision + 1 where uuid = '` + livePumps + `'`, 31 * time.Second, "grant_changed"},
		"the application was revoked": {application + `revoked_at = now() where uuid = '` + livePumps + `'`, 31 * time.Second, "credentials_changed"},
		"the token was replaced":      {`delete from public.personal_access_tokens where id = 990023`, 31 * time.Second, "credentials_changed"},
		"the token ran out":           {`update public.personal_access_tokens set expires_at = '2020-01-01' where id = 990023`, 31 * time.Second, "credentials_changed"},
		"it has been open an hour":    {`select 1`, 30 * time.Minute, "lifetime"},
	} {
		t.Run(name, func(t *testing.T) {
			client, live := newLiveRuntime(t, nil)
			pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = 1`)
			live.scripts = []liveScript{{frames: openFrame("41") + readingFrame("42", pump), change: func() { exec(t, client, one.change) }, pass: one.pass}}
			status, _, body := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
			want := openFrame("41") + readingFrame("42", pump) + closedFrame(one.reason, "42")
			if got := strings.ReplaceAll(body, ": keepalive\n\n", ""); status != http.StatusOK || got != want {
				t.Errorf("the stream answered %d:\n%s\nwant\n%s", status, got, want)
			}
			kept := value[string](t, client, `select close_reason || ' ' || last_position || ' ' || (closed_at is not null) from public.integration_stream_sessions`)
			if kept != one.reason+" 42 true" {
				t.Errorf("the session kept %q", kept)
			}
		})
	}
}

// A stream over a scope follows the devices that enter and leave it, with one `open` to the
// client, and goes on from the last position.
func Test_integration_telemetry_stream_FollowsItsScope(t *testing.T) {
	client, live := newLiveRuntime(t, nil)
	uuid := func(code string) string {
		return value[string](t, client, `select uuid::text from public.devices where code = ? and organization_id = 1`, code)
	}
	pump1, pump2, meter := uuid("pump-01"), uuid("pump-02"), uuid("meter-03")
	exec(t, client, `update public.integration_applications set device_uuids = '[]', entity_uuids = (select json_agg(uuid::text) from public.entities where path = 'PackagingHall')
		where uuid = ?`, livePumps)
	place := func(code string, entity any) func() {
		return func() {
			exec(t, client, `update public.devices set entity_id = ?, site_id = ? where code = ? and organization_id = 1`, entity, entity, code)
		}
	}
	live.scripts = []liveScript{
		{frames: openFrame("41") + readingFrame("42", pump1), change: place("meter-03", 1), pass: 31 * time.Second},
		{frames: openFrame("42") + readingFrame("43", meter), change: place("pump-01", 2), pass: 31 * time.Second},
		{frames: openFrame("43") + readingFrame("44", pump2)},
	}
	_, _, body := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
	want := openFrame("41") + readingFrame("42", pump1) + readingFrame("43", meter) + readingFrame("44", pump2) + closedFrame("runtime_unavailable", "44")
	if got := strings.ReplaceAll(body, ": keepalive\n\n", ""); got != want {
		t.Errorf("the client read\n%s\nwant\n%s", got, want)
	}
	devices := func(uuids ...string) string {
		return value[string](t, client, `select string_agg(u, ',' order by u collate "C") from unnest(string_to_array(?, ',')) u`, strings.Join(uuids, ","))
	}
	asked := []string{devices(pump1, pump2) + " after ", devices(pump1, pump2, meter) + " after 42", devices(pump2, meter) + " after 43"}
	if fmt.Sprint(live.asked) != fmt.Sprint(asked) {
		t.Errorf("the runtime was asked\n%v\nwant\n%v", live.asked, asked)
	}

	// A list of devices stands still until a manager saves it.
	exec(t, client, `update public.integration_applications set entity_uuids = null, device_uuids = json_build_array(?::text, ?::text) where uuid = ?`, pump1, pump2, livePumps)
	live.asked, live.scripts = nil, []liveScript{{frames: openFrame("50"), change: place("pump-02", nil), pass: 45 * time.Minute}}
	asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
	if len(live.asked) != 1 {
		t.Errorf("a list was opened again: %v", live.asked)
	}
}

// A scope that empties carries nothing more, and picks up again when a device returns.
func Test_integration_telemetry_stream_AnEmptiedScopeCarriesNothing(t *testing.T) {
	client, live := newLiveRuntime(t, nil)
	uuid := func(code string) string {
		return value[string](t, client, `select uuid::text from public.devices where code = ? and organization_id = 1`, code)
	}
	pump1, pump2 := uuid("pump-01"), uuid("pump-02")
	exec(t, client, `update public.integration_applications set device_uuids = '[]', entity_uuids = (select json_agg(uuid::text) from public.entities where path = 'PackagingHall')
		where uuid = ?`, livePumps)
	live.scripts = []liveScript{
		{frames: openFrame("41") + readingFrame("42", pump1), pass: 31 * time.Second, late: readingFrame("43", pump1),
			change: func() {
				exec(t, client, `update public.devices set entity_id = null, site_id = null where code in ('pump-01', 'pump-02') and organization_id = 1`)
			},
			dropped: func() {
				exec(t, client, `update public.devices set entity_id = 1, site_id = 1 where code = 'pump-02' and organization_id = 1`)
			}},
		{frames: openFrame("42") + readingFrame("44", pump2)},
	}
	_, _, body := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
	want := openFrame("41") + readingFrame("42", pump1) + readingFrame("44", pump2) + closedFrame("runtime_unavailable", "44")
	if got := strings.ReplaceAll(body, ": keepalive\n\n", ""); got != want {
		t.Errorf("the client read\n%s\nwant\n%s", got, want)
	}
	if len(live.asked) != 2 || live.asked[1] != pump2+" after 42" {
		t.Errorf("the runtime was asked %v", live.asked)
	}
}

// Open streams are limited for an organization and for the platform; one whose worker died is not counted.
func Test_integration_telemetry_stream_Limits(t *testing.T) {
	client, live := newLiveRuntime(t, map[string]string{"IOT_STREAMS_PER_ORGANIZATION": "3", "IOT_STREAMS_MAX_OPEN": "4"})
	open := func(application string, count int) {
		exec(t, client, `insert into public.integration_stream_sessions (integration_application_id, organization_id, opened_at, last_seen_at, device_count)
			select a.id, a.organization_id, ?, ?, 1 from public.integration_applications a, generate_series(1, ?::int) where a.uuid = ?`, client.Now(), client.Now(), count, application)
	}
	ask := func() (int, string) {
		live.scripts = []liveScript{{frames: openFrame("1")}}
		status, body, _ := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
		message, _ := body["message"].(string)

		return status, message
	}
	client.Freeze()
	open("00000000-0000-4000-8000-0000000ab0c8", 3)
	if status, message := ask(); status != http.StatusTooManyRequests || message != "This organization already has 3 open telemetry streams; the limit is 3 per organization." {
		t.Errorf("a fourth stream of the organization answered %d %q", status, message)
	}
	exec(t, client, `update public.integration_stream_sessions set last_seen_at = ?`, client.Now().Add(-2*time.Minute))
	if status, message := ask(); status != http.StatusOK {
		t.Errorf("a stream beside dead ones answered %d %q", status, message)
	}
	exec(t, client, `delete from public.integration_stream_sessions`)
	exec(t, client, `insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
		values ('00000000-0000-4000-8000-0000000ab0ca', 2, 'Harbour live', '["telemetry:read"]', '[]', now(), now())`)
	open("00000000-0000-4000-8000-0000000ab0ca", 4)
	if status, message := ask(); status != http.StatusTooManyRequests || message != "The platform already has 4 open telemetry streams; the limit is 4." {
		t.Errorf("a fifth stream of the platform answered %d %q", status, message)
	}
}

// A scope grants the devices that are there when it is read.
func Test_integration_reads_FollowTheScope(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	application := tests.NewBrowser(t, client.Client)
	devices := func() string {
		status, body, text := asApplication(application, hallScopeToken, "/devices")
		if status != http.StatusOK {
			t.Fatalf("the devices answered %d %s", status, text)
		}

		return codesOf(t, body)
	}
	if got := devices(); got != "pump-01,pump-02" {
		t.Fatalf("the hall holds %s", got)
	}
	pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = 1`)
	exec(t, client, `update public.devices set entity_id = null, site_id = null where uuid = ?`, pump)
	exec(t, client, `update public.devices set entity_id = 1, site_id = 1 where code = 'meter-04' and organization_id = 1`)
	if got := devices(); got != "pump-02,meter-04" {
		t.Errorf("after the moves the hall holds %s", got)
	}
	for _, path := range []string{"/devices/" + pump, "/devices/" + pump + "/telemetry/latest", "/devices/" + pump + "/location-bindings"} {
		exec(t, client, `update public.integration_applications set abilities = '["devices:read","alerts:read","entities:read","telemetry:read"]' where uuid = ?`, hallScopeApp)
		exec(t, client, `update public.personal_access_tokens set abilities = '["devices:read","telemetry:read"]' where id = 990007`)
		if status, _, text := asApplication(application, hallScopeToken, path); status != http.StatusNotFound {
			t.Errorf("%s of a device that left the hall answered %d %s", path, status, text)
		}
	}

	// Another organization's place in a scope grants nothing, whatever stands there.
	exec(t, client, `insert into public.entity_types (uuid, organization_id, key, name, top_level, accepts_devices, carries_timezone, carries_location, parent_type_keys, member_type_keys, preset_keys, created_at, updated_at)
		select gen_random_uuid(), 2, key, name, top_level, accepts_devices, carries_timezone, carries_location, parent_type_keys, member_type_keys, preset_keys, now(), now()
		from public.entity_types where organization_id = 1 and key = 'site'`)
	exec(t, client, `insert into public.entities (id, uuid, organization_id, entity_type_id, name, path_name, path, depth, timezone, created_at, updated_at)
		values (880001, '00000000-0000-4000-8000-00000088e001', 2, (select id from public.entity_types where organization_id = 2 and key = 'site'), 'Quay', 'Quay', 'Quay', 0, 'UTC', now(), now())`)
	exec(t, client, `insert into public.entity_closure (ancestor_id, descendant_id, depth) values (880001, 880001, 0)`)
	exec(t, client, `update public.devices set entity_id = 880001, site_id = 880001 where code = 'till-01'`)
	exec(t, client, `update public.integration_applications set entity_uuids = '["00000000-0000-4000-8000-00000088e001"]' where uuid = ?`, hallScopeApp)
	if got := devices(); got != "" {
		t.Errorf("another organization's place granted %s", got)
	}
	till := value[string](t, client, `select uuid::text from public.devices where code = 'till-01'`)
	if status, _, text := asApplication(application, hallScopeToken, "/devices/"+till); status != http.StatusNotFound {
		t.Errorf("another organization's device answered %d %s", status, text)
	}
}

// A deleted site leaves the scopes that name it, and their tokens and webhooks go with it.
func Test_v1_organizations_sites_destroy_LeavesTheScopes(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, `insert into public.integration_webhooks (uuid, integration_application_id, url, secret, revision, grant_revision, enabled, cursor, created_at, updated_at)
		select gen_random_uuid(), id, 'http://webhook-sink:8080/events', 'unused', 1, grant_revision, true, 0, now(), now() from public.integration_applications where uuid = ?`, hallScopeApp)
	exec(t, client, `update public.integration_applications set entity_uuids = (select json_agg(uuid::text order by id) from public.entities where organization_id = 1 and depth = 0) where uuid = ?`, hallScopeApp)
	type grant struct {
		Scope    string
		Revision int64
		Grant    int64
	}
	kept := func(application string) grant {
		return grant{value[string](t, client, `select coalesce(entity_uuids::text, 'none') from public.integration_applications where uuid = ?`, application),
			value[int64](t, client, `select revision from public.integration_applications where uuid = ?`, application),
			value[int64](t, client, `select grant_revision from public.integration_applications where uuid = ?`, application)}
	}
	before, others := kept(hallScopeApp), kept("00000000-0000-4000-8000-0000000ab0e1")
	hall := value[string](t, client, `select uuid::text from public.entities where path = 'PackagingHall'`)
	annex := value[string](t, client, `select uuid::text from public.entities where path = 'Annex'`)

	manager := signedInPersonIntegrations(t, client, "admin@example.test")
	if res := manager.Send(http.MethodDelete, acmeManagedPath+"/sites/"+annex, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("the site was not deleted: %d %s", res.Status, res.Body)
	}
	if got, want := kept(hallScopeApp), (grant{`["` + hall + `"]`, before.Revision + 1, before.Grant + 1}); got != want {
		t.Errorf("the scope is %+v, want %+v", got, want)
	}
	if got := kept("00000000-0000-4000-8000-0000000ab0e1"); got != others {
		t.Errorf("an application of listed devices changed to %+v", got)
	}
	if status, _, text := asApplication(tests.NewBrowser(t, client.Client), hallScopeToken, "/devices"); status != http.StatusUnauthorized {
		t.Errorf("the token before the deletion answered %d %s", status, text)
	}
	if value[bool](t, client, `select enabled from public.integration_webhooks`) {
		t.Error("the webhook is still enabled")
	}
	logged := value[string](t, client, `select (properties->>'reason') || ' ' || (properties->>'site_uuid') from public.activity_log
		where event = 'application.grants_updated' and subject_uuid = ? order by id desc limit 1`, hallScopeApp)
	if logged != "site_deleted "+annex {
		t.Errorf("the activity says %q", logged)
	}

	// The last site gone leaves an empty scope, which grants nothing rather than everything.
	if res := manager.Send(http.MethodDelete, acmeManagedPath+"/sites/"+hall, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("the last site was not deleted: %d %s", res.Status, res.Body)
	}
	if got := kept(hallScopeApp).Scope; got != "[]" {
		t.Errorf("the emptied scope is %s", got)
	}
	res := manager.Send(http.MethodPost, acmeManagedPath+"/applications/"+hallScopeApp+"/token", map[string]any{"revision": before.Revision + 2, "abilities": []string{"devices:read"}, "expires_in_days": 1}, nil)
	var issued struct {
		Data struct{ Token string }
	}
	if err := json.Unmarshal([]byte(res.Body), &issued); err != nil || res.Status != http.StatusCreated {
		t.Fatalf("no token was issued: %d %s", res.Status, res.Body)
	}
	if status, body, text := asApplication(tests.NewBrowser(t, client.Client), issued.Data.Token, "/devices"); status != http.StatusOK || codesOf(t, body) != "" {
		t.Errorf("an emptied scope answered %d %s", status, text)
	}
}

// A person who may not manage devices, and one of another organization, reach no application,
// token or webhook.
func Test_integration_applications_AreManagedOnlyByTheirManagers(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, recordedSQL(t, "apps.events-setup"))
	requests := []struct {
		method, path string
		body         map[string]any
	}{
		{http.MethodPut, "", map[string]any{"revision": 1, "name": "Mine", "abilities": []string{"devices:read"}, "device_uuids": []string{board}}},
		{http.MethodPost, "/token", map[string]any{"revision": 1, "abilities": []string{"events:read"}, "expires_in_days": 1}},
		{http.MethodPost, "/revoke", map[string]any{"revision": 1}},
		{http.MethodGet, "/webhook", nil},
		{http.MethodPut, "/webhook", map[string]any{"revision": 0, "url": receiverURL}},
		{http.MethodPost, "/webhook/disable", map[string]any{"revision": 1}},
		{http.MethodGet, "/webhook/deliveries", nil},
		{http.MethodPost, "/webhook/deliveries/" + board + "/retry", map[string]any{"retry_revision": 0}},
	}
	state := `select md5(string_agg(a::text, '|' order by a.id)) || (select count(*) from public.personal_access_tokens) || (select count(*) from public.integration_webhooks)
		from public.integration_applications a`
	before := value[string](t, client, state)
	for email, wanted := range map[string]struct {
		base   string
		status int
	}{"viewer@example.test": {acmeManagedPath, http.StatusForbidden}, "admin@example.test": {harbourManagedPath, http.StatusNotFound}, "nobody@example.test": {acmeManagedPath, http.StatusForbidden}} {
		person := signedInPersonIntegrations(t, client, email)
		if email == "admin@example.test" {
			exec(t, client, `update public.model_has_roles set role_id = (select id from public.roles where organization_id = 2 and name = 'organization-admin')
				where organization_id = 2 and model_id = 1`)
		}
		for _, one := range requests {
			if res := person.Send(one.method, wanted.base+"/applications/"+eventReader+one.path, one.body, nil); res.Status != wanted.status {
				t.Errorf("%s: %s %s answered %d %s, want %d", email, one.method, one.path, res.Status, res.Body, wanted.status)
			}
		}
	}
	if value[string](t, client, state) != before {
		t.Error("a refused request changed an application")
	}
}

// The limit is the application's: a new token does not bring a new minute.
func Test_integration_reads_LimitSurvivesANewToken(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	client.Freeze()
	application := tests.NewBrowser(t, client.Client)
	for i := range 60 {
		if status, _, text := asApplication(application, hallScopeToken, "/devices"); status != http.StatusOK {
			t.Fatalf("request %d answered %d %s", i+1, status, text)
		}
	}
	manager := signedInPersonIntegrations(t, client, "admin@example.test")
	res := manager.Send(http.MethodPost, acmeManagedPath+"/applications/"+hallScopeApp+"/token", map[string]any{"revision": 1, "abilities": []string{"devices:read"}, "expires_in_days": 1}, nil)
	var issued struct {
		Data struct{ Token string }
	}
	if err := json.Unmarshal([]byte(res.Body), &issued); err != nil || res.Status != http.StatusCreated {
		t.Fatalf("no token was issued: %d %s", res.Status, res.Body)
	}
	if status, _, _ := asApplication(application, hallScopeToken, "/devices"); status != http.StatusUnauthorized {
		t.Errorf("the replaced token answered %d", status)
	}
	if status, _, text := asApplication(application, issued.Data.Token, "/devices"); status != http.StatusTooManyRequests {
		t.Errorf("the new token answered %d %s", status, text)
	}
	client.Travel(61 * time.Second)
	if status, _, text := asApplication(application, issued.Data.Token, "/devices"); status != http.StatusOK {
		t.Errorf("a minute later the new token answered %d %s", status, text)
	}
}

// A token whose id is written another way is no token.
func Test_integration_reads_TokenIDIsANumber(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	application := tests.NewBrowser(t, client.Client)
	for _, id := range []string{"abc", "", "+990007", "-1", "9.90007e5"} {
		if status, _, text := asApplication(application, id+"|recorded-token-7", "/devices"); status != http.StatusUnauthorized {
			t.Errorf("token id %q answered %d %s", id, status, text)
		}
	}
}

// webhooked is Event reader with a webhook to an approved host, from the start of the journal.
func webhooked(t *testing.T) (client *laraveltest.Client, manager *tests.Browser, hook int64, dns func(...string)) {
	t.Helper()
	resolve := outbound.Resolve
	t.Cleanup(func() { outbound.Resolve = resolve })
	client = tests.NewWithEnv(t, map[string]string{"IOT_WEBHOOK_ALLOWED_HOSTS": "hooks.example.test"})
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, recordedSQL(t, "apps.events-setup"))
	dns = func(addresses ...string) {
		outbound.Resolve = func(context.Context, string) ([]string, error) { return addresses, nil }
	}
	dns("8.8.8.8")
	client.Freeze()
	manager = signedInPersonIntegrations(t, client, "admin@example.test")
	if res := manager.Send(http.MethodPut, acmeManagedPath+"/applications/"+eventReader+"/webhook", map[string]any{"revision": 0, "url": receiverURL}, nil); res.Status != http.StatusOK {
		t.Fatalf("no webhook was made: %d %s", res.Status, res.Body)
	}
	hook = value[int64](t, client, `select id from public.integration_webhooks`)

	return client, manager, hook, dns
}

func Test_integration_webhooks_NeverReachAPrivateAddress(t *testing.T) {
	client, manager, hook, dns := webhooked(t)
	// One private address among the answers is enough.
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "224.0.0.1", "0.0.0.0", "::1"} {
		dns("8.8.8.8", address)
		if res := manager.Send(http.MethodPut, acmeManagedPath+"/applications/"+eventReader+"/webhook", map[string]any{"revision": 1, "url": receiverURL}, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("a host at %s answered %d %s", address, res.Status, res.Body)
		}
	}
	// A host that moved after it was approved is looked up again before anything is sent.
	receiver := httpclienttest.New(client).PreventStrayRequests()
	exec(t, client, `update public.integration_webhooks set cursor = 0`)
	dns("127.0.0.1")
	if err := integrations.TickWebhook(client.Context(), hook); err != nil {
		t.Fatal(err)
	}
	if sent := len(receiver.Sent()); sent != 0 {
		t.Errorf("%d requests were sent", sent)
	}
	if got := value[string](t, client, `select w.enabled || ' ' || d.status || ' ' || d.attempts from public.integration_webhooks w join public.integration_webhook_deliveries d on d.integration_webhook_id = w.id`); got != "false failed 0" {
		t.Errorf("the webhook and its delivery are %q", got)
	}
}

// A name that does not resolve for a moment is a try that failed, not a destination that
// is no longer permitted.
func Test_integration_webhooks_ALookupThatFailsIsTriedAgain(t *testing.T) {
	client, _, hook, dns := webhooked(t)
	receiver := httpclienttest.New(client).Respond("*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer {
		return httpclienttest.Status(http.StatusNoContent)
	})).PreventStrayRequests()
	exec(t, client, `update public.integration_webhooks set cursor = 0`)
	tick := func() {
		t.Helper()
		if err := integrations.TickWebhook(client.Context(), hook); err != nil {
			t.Fatal(err)
		}
	}
	state := func() string {
		return value[string](t, client, `select w.enabled || ' ' || d.status || ' ' || d.attempts from public.integration_webhooks w
			join public.integration_webhook_deliveries d on d.integration_webhook_id = w.id order by d.id limit 1`)
	}
	outbound.Resolve = func(context.Context, string) ([]string, error) { return nil, errors.New("i/o timeout") }
	tick()
	if got := state(); got != "true pending 1" || len(receiver.Sent()) != 0 {
		t.Fatalf("after a failed lookup: %q, %d sent", got, len(receiver.Sent()))
	}
	// Nothing left the platform, so the person is not told that it might have arrived.
	recorded := value[string](t, client, `select a.outcome || ': ' || d.diagnostic from public.integration_webhook_attempts a
		join public.integration_webhook_deliveries d on d.id = a.integration_webhook_delivery_id`)
	if recorded != "unsent: The host name did not resolve, so nothing was sent." {
		t.Errorf("the attempt is recorded as %q", recorded)
	}
	dns("8.8.8.8")
	client.Travel(11 * time.Second)
	tick()
	if got := state(); got != "true delivered 2" || len(receiver.Sent()) != 1 {
		t.Errorf("after the next try: %q, %d sent", got, len(receiver.Sent()))
	}
}

func Test_integration_webhooks_GiveUpAndStop(t *testing.T) {
	client, manager, hook, _ := webhooked(t)
	answer := httpclienttest.FailedConnection()
	receiver := httpclienttest.New(client).Respond("*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer { return answer })).PreventStrayRequests()
	tick := func() {
		t.Helper()
		if err := integrations.TickWebhook(client.Context(), hook); err != nil {
			t.Fatal(err)
		}
	}
	first := func() string {
		return value[string](t, client, `select status || ' ' || attempts from public.integration_webhook_deliveries order by id limit 1`)
	}
	// What happened before the webhook was made is not sent.
	tick()
	if count := value[int64](t, client, `select count(*) from public.integration_webhook_deliveries`); count != 0 {
		t.Fatalf("%d events from before the webhook were taken", count)
	}
	exec(t, client, `update public.integration_webhooks set cursor = 0`)
	for range 5 {
		tick()
		client.Travel(601 * time.Second)
	}
	if got := first(); got != "failed 5" || len(receiver.Sent()) != 5 {
		t.Fatalf("after five tries the delivery is %q, %d sent", got, len(receiver.Sent()))
	}

	// A person asks for one more round; a refusal that will not change ends it at once.
	delivery := value[string](t, client, `select uuid::text from public.integration_webhook_deliveries order by id limit 1`)
	retry := func() int {
		return manager.Send(http.MethodPost, acmeManagedPath+"/applications/"+eventReader+"/webhook/deliveries/"+delivery+"/retry", map[string]any{"retry_revision": 0}, nil).Status
	}
	if status := retry(); status != http.StatusAccepted {
		t.Fatalf("the retry answered %d", status)
	}
	if status := retry(); status != http.StatusConflict {
		t.Errorf("the same retry again answered %d", status)
	}
	answer = httpclienttest.Status(http.StatusBadRequest)
	tick()
	if got := first(); got != "failed 6" {
		t.Errorf("after the refusal the delivery is %q", got)
	}

	// Access taken away: what waits is cancelled, and nothing more is sent.
	answer = httpclienttest.Status(http.StatusServiceUnavailable)
	client.Travel(2 * time.Second)
	tick()
	if waiting := value[int64](t, client, `select count(*) from public.integration_webhook_deliveries where status = 'pending'`); waiting != 1 {
		t.Fatalf("%d deliveries wait", waiting)
	}
	sent := len(receiver.Sent())
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/applications/"+eventReader+"/revoke", map[string]any{"revision": 1}, nil); res.Status != http.StatusOK {
		t.Fatalf("the application was not revoked: %d %s", res.Status, res.Body)
	}
	client.Travel(20 * time.Second)
	tick()
	if got := value[string](t, client, `select status from public.integration_webhook_deliveries order by id desc limit 1`); got != "cancelled" || len(receiver.Sent()) != sent {
		t.Errorf("after the revocation the delivery is %q, %d more sent", got, len(receiver.Sent())-sent)
	}
	if value[bool](t, client, `select enabled from public.integration_webhooks`) {
		t.Error("the webhook is still enabled")
	}
}

// A stream whose access cannot be checked again is closed, not left to run.
func Test_integration_telemetry_stream_ClosesWhenItCannotBeChecked(t *testing.T) {
	client, live := newLiveRuntime(t, nil)
	pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = 1`)
	live.scripts = []liveScript{{frames: openFrame("41") + readingFrame("42", pump), pass: 31 * time.Second, late: readingFrame("43", pump),
		// The token's end cannot be read as a time, so the check fails.
		change: func() {
			exec(t, client, `update public.personal_access_tokens set expires_at = 'infinity' where id = 990023`)
		}}}
	status, _, body := asApplication(tests.NewBrowser(t, client.Client), livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
	want := openFrame("41") + readingFrame("42", pump) + closedFrame("runtime_unavailable", "42")
	if got := strings.ReplaceAll(body, ": keepalive\n\n", ""); status != http.StatusOK || got != want {
		t.Errorf("the stream answered %d:\n%s\nwant\n%s", status, got, want)
	}
}

// The organization's and the platform's stream limits are counted by one opening at a
// time: another application's opening waits until this one's session is written.
func Test_integration_telemetry_stream_LimitsAreCountedOneOpeningAtATime(t *testing.T) {
	client, live := newLiveRuntime(t, nil)
	live.scripts = []liveScript{{frames: openFrame("1")}}
	ctx := context.Background()
	other, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(ctx)
	if _, err := other.Exec(ctx, `select pg_advisory_lock(hashtext('integration_streams'), 0)`); err != nil {
		t.Fatal(err)
	}
	browser := tests.NewBrowser(t, client.Client)
	answered := make(chan int, 1)
	go func() {
		status, _, _ := asApplication(browser, livePumpsToken, "/telemetry/stream", "Accept", "text/event-stream")
		answered <- status
	}()
	select {
	case status := <-answered:
		t.Errorf("a stream opened (%d) while another opening held the limits", status)
		return
	case <-time.After(time.Second):
	}
	if _, err := other.Exec(ctx, `select pg_advisory_unlock(hashtext('integration_streams'), 0)`); err != nil {
		t.Fatal(err)
	}
	if status := <-answered; status != http.StatusOK {
		t.Errorf("the waiting stream answered %d", status)
	}
}

// An opening that waits for its organization's row, as one does behind a device move,
// does so before it takes the platform's turn: another organization's stream opens.
func Test_integration_telemetry_stream_AHeldOrganizationDoesNotHoldUpTheOthers(t *testing.T) {
	live := &liveRuntime{}
	live.Server = httptest.NewServer(live)
	t.Cleanup(live.Close)
	client, owner := tests.NewCommitted(t, map[string]string{"DEVICE_RUNTIME_URL": live.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, client, recordedSQL(t, "apps.stream-setup"))
	exec(t, client, `with application as (
			insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
			select '00000000-0000-4000-8000-0000000ab0cb', 2, 'Harbour live', '["telemetry:read","telemetry:stream"]', json_agg(uuid::text), now(), now()
			from public.devices where organization_id = 2 returning id)
		insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
		select 990026, 'App\Domain\Integrations\Models\IntegrationApplication', id, 'application',
			encode(sha256(convert_to('recorded-token-26', 'UTF8')), 'hex'), '["telemetry:read","telemetry:stream"]', '2099-01-01', now(), now() from application`)
	live.scripts = []liveScript{{frames: openFrame("1")}, {frames: openFrame("1")}}

	ctx := context.Background()
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(ctx) })

		return conn
	}
	holder, watcher := connect(), connect()
	held, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx)
	if _, err := held.Exec(ctx, `select id from public.organizations where id = 1 for update`); err != nil {
		t.Fatal(err)
	}
	open := func(token, path string) <-chan int {
		browser := tests.NewBrowser(t, client.Client)
		answered := make(chan int, 1)
		go func() {
			answered <- browser.Send(http.MethodGet, path+"/telemetry/stream", nil,
				map[string]string{"Authorization": "Bearer " + token, "Accept": "text/event-stream"}).Status
		}()

		return answered
	}
	acme := open(livePumpsToken, acmeIntegrationPath)
	for tries, waiting := 0, 0; waiting == 0; tries++ {
		if err := watcher.QueryRow(ctx, `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if tries == 500 {
			t.Fatal("acme's opening never waited for its organization")
		}
		time.Sleep(10 * time.Millisecond)
	}

	harbour := open("990026|recorded-token-26", "/api/integration/v1/organizations/273b9281-7968-4d18-bac3-c5c9c9bedf5b")
	select {
	case status := <-harbour:
		if status != http.StatusOK {
			t.Errorf("harbour's stream answered %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Error("harbour's stream waits for acme's organization")
		defer func() { <-harbour }()
	}
	if err := held.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if status := <-acme; status != http.StatusOK {
		t.Errorf("acme's stream answered %d once its organization was free", status)
	}
}

// An earlier try may have arrived, so a later failed lookup does not say that nothing was
// sent.
func Test_integration_webhooks_AFailedLookupAfterASendStaysUncertain(t *testing.T) {
	client, _, hook, _ := webhooked(t)
	receiver := httpclienttest.New(client).Respond("*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer {
		return httpclienttest.FailedConnection()
	})).PreventStrayRequests()
	exec(t, client, `update public.integration_webhooks set cursor = 0`)
	tick := func() {
		t.Helper()
		if err := integrations.TickWebhook(client.Context(), hook); err != nil {
			t.Fatal(err)
		}
	}
	tick()
	integrations.Resolve = func(context.Context, string) ([]string, error) { return nil, errors.New("i/o timeout") }
	client.Travel(11 * time.Second)
	tick()
	got := value[string](t, client, `select d.attempts || ' ' || string_agg(a.outcome, ',' order by a.attempt) || ': ' || d.diagnostic
		from public.integration_webhook_deliveries d join public.integration_webhook_attempts a on a.integration_webhook_delivery_id = d.id
		group by d.id order by d.id limit 1`)
	if len(receiver.Sent()) != 1 || got != "2 unconfirmed,unsent: Receiver did not confirm delivery; outcome may be uncertain." {
		t.Errorf("after a send and then a failed lookup: %q, %d sent", got, len(receiver.Sent()))
	}
}
