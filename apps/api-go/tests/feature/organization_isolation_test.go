package feature_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"app/domain/integrations"
	"app/routes"
	"app/tests"
)

// One organization cannot read or change another's records (constitution, principle III).
// Every operation whose path names an organization is walked, from the table the router is
// built from, by somebody who holds every permission in one organization and is no member
// of the other, though the records of both are their own. Each operation must refuse
//
//   - the other organization, with its records, and
//   - each record of the other organization in a path that names the person's own,
//
// with 403 or 404, nothing of the other organization in the answer and nothing written.
// The same request for the person's own records must get past that, so that a refusal is
// never only a wrong path, a missing record or a feature that is off. A read of the whole
// organization must show one of its records, and on none of its pages the other's.
//
// A new operation is walked by itself. One that names a new kind of record fails until
// testdata/organization_records.sql makes one and isolationRecords says where it is named;
// a new list, until the script makes a record it shows.

const (
	isolationPerson = "isolation@example.test"
	isolationMine   = "isolation-mine"
	isolationTheirs = "isolation-theirs"
	isolationFile   = "isolation/file.txt"
)

// isolationRecords is what each path names, by the path after the organization: a name of
// testdata/organization_records.sql, or `n` for the number a record with no UUID has.
var isolationRecords = map[string]string{
	"adapter-connections/{connection}":                         "server",
	"agent-connections/{connection}":                           "agent",
	"agent-reviews/{group}":                                    "review",
	"agent-reviews/{group}/proposals/{proposal}":               "reviewProposal",
	"alerts/{alert}":                                           "alert",
	"alerts/{alert}/deliveries/{delivery}":                     "delivery",
	"alerts/{uuid}":                                            "alert",
	"applications/{application}":                               "application",
	"applications/{application}/webhook/deliveries/{delivery}": "hookDelivery",
	"assistant/conversations/{conversation}":                   "conversation",
	"assistant/conversations/{conversation}/adapter-proposals/{adapterProposal}": "adapterProposal",
	"assistant/conversations/{conversation}/proposals/{proposal}":                "proposal",
	"assistant/conversations/{conversation}/runs/{run}":                          "run",
	"assistant/conversations/{conversation}/sources/{source}":                    "source",
	"bulk-onboardings/{run}":                                                     "onboarding",
	"commands/{uuid}":                                                            "command",
	"dashboards/{dashboard}":                                                     "dashboard",
	"report-previews/{calculation}":                                              "calculation",
	"reports/{report}":                                                           "report",
	"reports/{report}/editions/{edition}":                                        "edition",
	"entities/{entity}/dashboards/{dashboard}":                                   "dashboard",
	"device-adapters/{adapter}":                                                  "adapter",
	"device-adapters/{adapter}/candidates/activations/{batch}":                   "activation",
	"device-adapters/{adapter}/candidates/{candidate}":                           "candidate",
	"device-adapters/{adapter}/credentials/{credential}":                         "credential",
	"device-adapters/{adapter}/proposals/{proposal}":                             "adapterProposal",
	"device-adapters/{adapter}/webhook/secrets/{secret}":                         "secret",
	"device-moves/{move}":                                                        "move",
	"device-profiles/{profile}":                                                  "profile",
	"device-profiles/{profile}/migrations/{migration}":                           "migration",
	"device-profiles/{profile}/parameter-groups/{group}":                         "group",
	"device-profiles/{profile}/parameters/{parameter}":                           "parameter",
	"device-profiles/{profile}/transport-bindings/{binding}":                     "binding",
	"devices/{device}":                                                           "device",
	"devices/{device}/commands/{command}":                                        "command",
	"devices/{device}/operations/{operation}":                                    "operation",
	"devices/{uuid}":                                                             "device",
	"discovery-candidates/{candidate}":                                           "discovered",
	"entities/{entity}":                                                          "site",
	"entities/{entity}/memberships/{group}":                                      "memberGroup",
	"entity-types/{type}":                                                        "type",
	"gateways/{gateway}":                                                         "gateway",
	"geofences/{geofence}":                                                       "geofence",
	"geofences/{geofence}/activations/{batch}":                                   "batch",
	"geofences/{geofence}/activations/{batch}/items/{item}":                      "n",
	"geofences/{uuid}":                                                           "geofence",
	"geofences/{uuid}/activations/{batch}":                                       "batch",
	"geofences/{uuid}/activations/{batch}/items/{item}":                          "n",
	"invitations/{invitation}":                                                   "invitation",
	"location-bindings/{device}":                                                 "device",
	"members/{member}":                                                           "n",
	"roles/{role}":                                                               "n",
	"sign-in-applications/{signInApplication}":                                   "signIn",
	"sites/{site}":                                                               "site",
	"sparkplug-connections/{connection}":                                         "connection",
	"telemetry-captures/{capture}":                                               "capture",
	"connectivity/mutes/{mute}":                                                  "mute",
	"thresholds/{set}":                                                           "set",
	"tickets/{ticket}":                                                           "ticket",
	"tickets/{ticket}/attachments/{attachment}":                                  "attachment",
	"tickets/{ticket}/participants/{user}":                                       "n",
	"workflows/dag/commands/{command}":                                           "command",
	"workflows/{workflow}":                                                       "workflow",
	"workflows/{workflow}/deployments/{operation}":                               "deployment",
	"workflows/{workflow}/scenarios/{scenario}":                                  "scenario",
}

// isolationShared is what a path may name that belongs to no organization, and why.
var isolationShared = map[string]struct{ value, because string }{
	"dashboards/{dashboard}/revisions/{number}":      {"1", "a number within the dashboard"},
	"reports/{report}/revisions/{number}":            {"1", "a number within the report"},
	"device-profiles/{profile}/artifacts/{revision}": {"1", "a number within the profile"},
	"devices/{device}/parameters/{parameter}":        {"00000000-0000-4000-8000-00000000dead", "one of the device's own readings, looked for nowhere else"},
	"devices/{uuid}/locations/{event}":               {"00000000-0000-4000-8000-00000000dead", "one of the device's own fixes, which the runtime looks for with the device"},
	"entity-presets/{preset}":                        {"buildings", "one of the platform's presets"},
	"help/articles/{slug}":                           {"alerts", "one of the platform's guides"},
	"help/news/{id}":                                 {"2026-12-one-assistant", "a piece of the guides' news"},
	"workflows/{workflow}/timeline/{evaluation}":     {"00000000-0000-4000-8000-00000000dead", "one of the automation's own evaluations, which the runtime looks for with the automation"},
}

// isolationRefusals are the refusals of another organization's record that are neither 403
// nor 404, and why each is one.
var isolationRefusals = map[string]struct {
	status  int
	because string
}{
	"GET /v1/organizations/{organization}/telemetry-captures/{capture}":           {http.StatusServiceUnavailable, captureKept},
	"POST /v1/organizations/{organization}/telemetry-captures/{capture}":          {http.StatusServiceUnavailable, captureKept},
	"POST /v1/organizations/{organization}/telemetry-captures/{capture}/diagnose": {http.StatusServiceUnavailable, captureKept},
	"PUT /v1/organizations/{organization}/tickets/{ticket}/participants/{user}": {http.StatusUnprocessableEntity,
		"the record is a person, whom only the ticket's organization's members may be: the same answer as for nobody"},
}

const captureKept = "the runtime holds captures and refuses one of another organization, which the API answers as it does any refusal of the runtime"

// isolationUnproven are the operations not asked for the person's own records, and why.
var isolationUnproven = map[string]string{
	"GET /integration/v1/organizations/{organization}/telemetry/stream":                 "it answers for as long as the application listens; integration_stream_test.go reads it",
	"GET /integration/v1/organizations/{organization}/devices/{uuid}/locations/{event}": "it wants a fix the runtime holds; its device is looked for as the device's other readings' is",
}

// isolationNoRecords are the reads of a whole organization that show none of the records
// made here, and why.
var isolationNoRecords = map[string]string{
	"GET /v1/organizations/{organization}/administration":                isolationSettings,
	"GET /v1/organizations/{organization}/agent-access":                  isolationSettings,
	"GET /v1/organizations/{organization}/assistant/settings":            isolationSettings,
	"GET /v1/organizations/{organization}/context":                       isolationSettings,
	"GET /v1/organizations/{organization}/device-move-targets":           "it lists the other organizations a person may move devices to, and this one belongs to no other",
	"GET /v1/organizations/{organization}/entities/path-name-suggestion": "it suggests a name for the one its query gives",
	"GET /v1/organizations/{organization}/entity-presets":                isolationPlatform,
	"GET /v1/organizations/{organization}/firmware/targets":              isolationPlatform,
	"GET /v1/organizations/{organization}/help/articles":                 isolationPlatform,
	"GET /v1/organizations/{organization}/help/articles/{slug}":          isolationPlatform,
	"GET /v1/organizations/{organization}/help/page":                     isolationPlatform,
	"GET /v1/organizations/{organization}/product-analytics":             isolationSettings,
	"GET /v1/organizations/{organization}/role-permissions":              isolationPlatform,
	"GET /v1/organizations/{organization}/runtime-status":                isolationSettings,
	"GET /v1/organizations/{organization}/security":                      isolationSettings,
	"GET /v1/organizations/{organization}/telemetry-captures":            isolationRuntime,
	"GET /v1/organizations/{organization}/thresholds/effective":          "it answers for the devices its query names",
	"GET /v1/organizations/{organization}/tickets/summary":               "a count",
	"GET /v1/organizations/{organization}/usage":                         "counts",
	"GET /v1/organizations/{organization}/workflows/alert-limits":        "it answers for the devices its query names",
	"GET /v1/organizations/{organization}/workflows/dag/health":          isolationRuntime,
	"GET /v1/organizations/{organization}/workflows/dag/node-types":      isolationPlatform,
	"GET /v1/organizations/{organization}/workflows/dag/settings":        isolationSettings,
	"GET /v1/organizations/{organization}/workflows/node-types":          isolationPlatform,
	"GET /integration/v1/organizations/{organization}/events/checkpoint": "a place in the organization's events, sealed",
	"GET /v1/organizations/{organization}/settings/report-email":         isolationSettings,
}

const (
	isolationSettings = "the organization's own settings and state, one row by its id"
	isolationPlatform = "the platform's, the same for every organization"
	isolationRuntime  = "the runtime holds it, and is asked for the organization by its UUID"
)

// isolationBody is sent with every change: what an operation asks for before it looks at
// the record its path names. isolationBodies is what some want differently.
var isolationBody = map[string]any{
	"accepts_command": false, "action": "stop", "adapter_key": "sparkplug-b", "amount": 1, "code": "isolation", "confirmed": true, "content_hash": strings.Repeat("a", 64), "data_type": "number",
	"decision": "reject", "direction": "ingress", "display_name": "Isolation", "draft_revision": 1, "email": "somebody@example.test", "engine": "json_logic",
	"expression": map[string]any{"var": "x"}, "inputs": []any{map[string]any{"alias": "x", "parameter_uuid": "00000000-0000-4000-8000-00000000feed"}}, "key": "isolation", "kind": "measurement", "label": "Isolation", "name": "Isolation", "note": "Asked by a test of isolation.",
	"operation_uuid": "00000000-0000-4000-8000-00000000feed", "parameter_uuid": "00000000-0000-4000-8000-00000000feed", "parameter_uuids": []any{"00000000-0000-4000-8000-00000000feed"},
	"permission_names": []any{"Device.view"}, "preview_hash": strings.Repeat("a", 64), "request_id": "00000000-0000-4000-8000-00000000feed", "retry_generation": 0, "retry_revision": 0,
	"question": "Why?", "revision": 1, "role_ids": []any{1}, "sample_ids": []any{"00000000-0000-4000-8000-00000000feed"}, "transport_locator": map[string]any{"metric": "x"},
}

var isolationBodies = map[string]map[string]any{
	"PATCH /v1/organizations/{organization}/device-profiles/{profile}": {"revision": nil},
	"PUT /v1/organizations/{organization}/product-analytics":           {"included": true},
	"POST /v1/organizations/{organization}/activity":                   visit(closedEditor()),
}

// isolationQueries is the query some reads want before they look at their record, and that
// some lists want before they show every kind.
var isolationQueries = map[string]string{
	"/v1/organizations/{organization}/alert-readings":                               "?alerts[]={alert}&alerts[]={their alert}",
	"/v1/organizations/{organization}/assistant/conversations":                      "?scope=all",
	"/v1/organizations/{organization}/entities/search":                              "?q=isolation",
	"/v1/organizations/{organization}/device-readings":                              "?devices[]={device}&devices[]={their device}",
	"/v1/organizations/{organization}/overrides":                                    "?state=ended",
	"/v1/organizations/{organization}/workflows":                                    "?kind=all",
	"/integration/v1/organizations/{organization}/devices/{uuid}/locations/{event}": "?version_uuid=00000000-0000-4000-8000-00000000dead",
}

var (
	isolationNamed    = regexp.MustCompile(`\{[a-zA-Z]+\}`)
	isolationLastPage = regexp.MustCompile(`"last_page":(\d+)`)
)

// isolationWalk is an application with one person, or one of their applications, that
// belongs to the first of two organizations alone.
type isolationWalk struct {
	t       *testing.T
	client  *laraveltest.Client
	browser *tests.Browser
	// headers are the request's own, or nil for the portal's.
	headers map[string]string
	// here and there are the two organizations' UUIDs; mine and theirs, one of every
	// record in each.
	here, there  string
	mine, theirs map[string]string
	made         int64
	// application is the one that asks, or empty for a person in the portal.
	application string
	// asked is what the device runtime and the adapter manager were asked since the last
	// request, but for a telemetry capture, which the runtime keeps.
	asked []string
}

func newIsolationWalk(t *testing.T, elsewhere string, env map[string]string) *isolationWalk {
	t.Helper()
	w := &isolationWalk{t: t}
	other := httptest.NewServer(http.HandlerFunc(w.runtime))
	t.Cleanup(other.Close)
	variables := map[string]string{"DEVICE_RUNTIME_URL": other.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken, "IOT_ADAPTER_MANAGER_URL": other.URL,
		"IOT_ADAPTER_MANAGER_TOKEN": tests.ManagerToken, "DEVICE_BROKER_ADMIN_URL": other.URL, "DEVICE_BROKER_ADMIN_TOKEN": tests.BrokerAdminToken,
		"IOT_ADAPTERS_ENABLED": "true", "IOT_AGENTS_ENABLED": "true", "IOT_AUTOMATION_V2_ENABLED": "true", "IOT_BUILDING_WRITES_ENABLED": "true",
		"IOT_SIGN_IN_APPLICATIONS_ENABLED": "true", "IOT_ASSISTANT_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true",
		"IOT_PRODUCT_ANALYTICS_HOST": other.URL,
		"IOT_FIRMWARE_PATH":          filepath.Join(tests.Root(), "firmware"), "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts"), "QUEUE_CONNECTION": "database"}
	maps.Copy(variables, env)
	w.client = tests.NewWithEnv(t, variables)
	exec(t, w.client, `insert into public.users (name, email, email_verified_at, password, created_at, updated_at)
		select 'Isolde', ?, now(), password, now(), now() from public.users where email = 'admin@example.test'`, isolationPerson)
	exec(t, w.client, `insert into public.organization_user (organization_id, user_id)
		select o.id, u.id from public.organizations o, public.users u where o.slug = 'acme-manufacturing' and u.email = ?`, isolationPerson)
	exec(t, w.client, `insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
		select p.id, 'App\Domain\Shared\Models\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
		where u.email = ? and o.slug = 'acme-manufacturing' and p.guard_name = 'web' and p.name not like 'Platform%'`, isolationPerson)
	exec(t, w.client, `insert into public.automation_settings (organization_id, enabled) select id, true from public.organizations where slug = 'acme-manufacturing'
		on conflict (organization_id) do update set enabled = true, stopped = false`)
	exec(t, w.client, `update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing'`)
	exec(t, w.client, `insert into public.platform_settings (key, value, revision, updated_at) values
		('product_analytics', 'true', 1, now()), ('product_analytics_key', '"phc_isolation"', 1, now()), ('privacy_notice_url', '"https://www.example.com/privacy"', 1, now())`)
	// Two of the template's devices were configured without a profile.
	exec(t, w.client, `update public.device_configurations set definition = (definition::jsonb || '{"profile_canonical_json":"{\"parameters\":[]}","mappings":[]}')::json
		where definition ->> 'profile_canonical_json' is null`)
	if err := storage.Use("local").Put(w.client.Context(), isolationFile, []byte("x")); err != nil {
		t.Fatal(err)
	}
	// The logos the template's organizations show have no files, and a report shows its logo.
	for _, file := range strings.Fields(value[string](t, w.client, `select coalesce(string_agg(variants::jsonb #>> '{logo,path}', ' '), '') from public.brand_assets where role = 'logo'`)) {
		if err := storage.Use("local").Put(w.client.Context(), file, logoFile(t, 120)); err != nil {
			t.Fatal(err)
		}
	}
	w.here, w.there = organizationUUID(t, w.client, "acme-manufacturing"), organizationUUID(t, w.client, elsewhere)
	w.theirs = w.records(w.there, isolationTheirs)
	w.fresh()

	return w
}

// as makes the requests from here on those of an application with a token, granted the
// device among the person's own records.
func (w *isolationWalk) as(application, token string) {
	w.t.Helper()
	w.application, w.browser, w.headers = application, tests.NewBrowser(w.t, w.client.Client), map[string]string{"Accept": "application/json", "Authorization": "Bearer " + token}
	w.fresh()
}

// fresh makes the person's own records anew.
func (w *isolationWalk) fresh() {
	w.t.Helper()
	w.mine = w.records(w.here, isolationMine)
	if w.application != "" {
		exec(w.t, w.client, `update public.integration_applications set device_uuids = json_build_array(?::text), entity_uuids = null where uuid = ?`, w.mine["device"], w.application)
	}
}

// records makes one of every record in an organization.
func (w *isolationWalk) records(organization, mark string) map[string]string {
	w.t.Helper()
	script, err := os.ReadFile(filepath.Join("testdata", "organization_records.sql"))
	if err != nil {
		w.t.Fatal(err)
	}
	sealed, err := crypt.EncryptString(w.client.Context(), "{}")
	if err != nil {
		w.t.Fatal(err)
	}
	w.made++
	n := strconv.FormatInt(990000+w.made, 10)
	made := map[string]string{"n": n, "capture": ""}
	uuid := func() string { return fmt.Sprintf("00000000-0000-4000-8000-%s%06d", n, len(made)) }
	made["capture"] = uuid()
	made["activation"] = uuid()
	exec(w.t, w.client, isolationNamed.ReplaceAllStringFunc(string(script), func(name string) string {
		switch name = strings.Trim(name, "{}"); name {
		case "n":
			return n
		case "mark":
			return mark
		case "file":
			return isolationFile
		case "sealed":
			return sealed
		case "person":
			return isolationPerson
		case "org":
			return "(select id from public.organizations where uuid = '" + organization + "')"
		}
		if made[name] == "" {
			made[name] = uuid()
		}

		return "'" + made[name] + "'::uuid"
	}))
	// A batch of activations is kept in the cache the API and its workers share.
	batch, err := json.Marshal(map[string]any{"uuid": made["activation"], "adapter_uuid": made["adapter"], "created_by": personID(w.t, w.client, isolationPerson),
		"status": "done", "total": 0, "results": []any{}})
	if err == nil {
		err = cache.Use("database").Put(w.client.Context(), "adapter-activation-batches:adapter-activation:"+made["activation"], string(batch), time.Hour)
	}
	if err != nil {
		w.t.Fatal(err)
	}

	return made
}

// query is the operation's isolationQueries, with the records it names filled in: `{device}`
// is the person's own and `{their device}` the other organization's.
func (w *isolationWalk) query(path string) string {
	query := isolationQueries[path]
	for record, uuid := range w.mine {
		query = strings.ReplaceAll(query, "{"+record+"}", uuid)
		query = strings.ReplaceAll(query, "{their "+record+"}", w.theirs[record])
	}

	return query
}

// runtime stands in for the device runtime and the adapter manager. It holds a telemetry
// capture for the organization that took it, as the runtime does.
func (w *isolationWalk) runtime(res http.ResponseWriter, r *http.Request) {
	var sent struct {
		Organization string `json:"organization_uuid"`
	}
	_ = json.NewDecoder(r.Body).Decode(&sent)
	if capture, taken := strings.CutPrefix(r.URL.Path, "/internal/telemetry/captures/"); taken {
		organization := cmp.Or(r.URL.Query().Get("organization_uuid"), sent.Organization)
		if organization != w.here || capture != w.mine["capture"] {
			res.WriteHeader(http.StatusNotFound)
		}
		fmt.Fprintf(res, `{"data":{"uuid":%q,"samples":[]}}`, capture)

		return
	}
	w.asked = append(w.asked, r.Method+" "+r.URL.Path)
	fmt.Fprint(res, `{"items":[],"cursor":null,"from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","broker_url":"tls://broker.example.test:8883","ca_certificate":"x"}`)
}

// named is the path of an operation in an organization, where the records from the
// from-th on are the other organization's, and how many records the path names.
func (w *isolationWalk) named(operation routes.Operation, organization string, from int) (path string, records int) {
	w.t.Helper()
	before, rest, _ := strings.Cut(operation.Path, "{organization}")
	seen := []string{}
	for _, segment := range strings.Split(strings.Trim(rest, "/"), "/") {
		seen = append(seen, segment)
		if !strings.HasPrefix(segment, "{") {
			continue
		}
		key := strings.Join(seen, "/")
		if shared, known := isolationShared[key]; known {
			rest = strings.Replace(rest, segment, shared.value, 1)

			continue
		}
		record, known := isolationRecords[key]
		if !known {
			w.t.Errorf("%s %s names %s: add one to testdata/organization_records.sql and isolationRecords, or to isolationShared with why it is nobody's", operation.Method, operation.Path, key)

			continue
		}
		set := w.mine
		if records >= from {
			set = w.theirs
		}
		if set[record] == "" {
			w.t.Fatalf("testdata/organization_records.sql makes no %s", record)
		}
		rest = strings.Replace(rest, segment, set[record], 1)
		records++
	}

	return "/api" + before + organization + rest + w.query(operation.Path), records
}

func (w *isolationWalk) send(operation routes.Operation, path string) *webtest.Response {
	w.t.Helper()
	// Every request is the first of its minute.
	if err := cache.Flush(w.client.Context()); err != nil {
		w.t.Fatal(err)
	}
	w.asked = nil
	var body map[string]any
	if operation.Method != http.MethodGet {
		body = maps.Clone(isolationBody)
		for field, value := range isolationBodies[operation.Method+" "+operation.Path] {
			if body[field] = value; value == nil {
				delete(body, field)
			}
		}
	}

	return w.browser.Send(operation.Method, path, body, w.headers)
}

// written is how many rows of the platform's tables this test has written so far, but for
// when a token was last used, and whether a person's own review is open.
func (w *isolationWalk) written() int64 {
	w.t.Helper()

	return value[int64](w.t, w.client, `select coalesce(sum(n_tup_ins + n_tup_upd + n_tup_del), 0)::bigint from pg_stat_xact_user_tables
		where schemaname = 'public' and relname not in ('personal_access_tokens', 'agent_connections', 'agent_proposal_groups')`)
}

// refuses sends a request about the other organization and wants it refused.
func (w *isolationWalk) refuses(operation routes.Operation, what, path string, accepted int) {
	w.t.Helper()
	before := w.written()
	res := w.send(operation, path)
	asked := operation.Method + " " + operation.Path + " for " + what
	if res.Status != accepted && res.Status != http.StatusForbidden && res.Status != http.StatusNotFound {
		w.t.Errorf("%s answered %d, not 403 or 404: %.300s", asked, res.Status, res.Body)
	}
	if strings.Contains(res.Body, isolationTheirs) {
		w.t.Errorf("%s says what the other organization holds: %.300s", asked, res.Body)
	}
	if wrote := w.written() - before; wrote != 0 {
		w.t.Errorf("%s wrote %d rows", asked, wrote)
	}
	if len(w.asked) > 0 {
		w.t.Errorf("%s asked the runtime %s", asked, w.asked)
	}
}

// walk asks an operation for the other organization and its records, then for the
// asker's own.
func (w *isolationWalk) walk(operation routes.Operation) {
	w.t.Helper()
	path, records := w.named(operation, w.there, 0)
	w.refuses(operation, "another organization", path, http.StatusForbidden)
	key := operation.Method + " " + operation.Path
	for from := range records {
		path, _ := w.named(operation, w.here, from)
		accepted := http.StatusNotFound
		if listed, is := isolationRefusals[key]; is && from == records-1 {
			accepted = listed.status
		}
		w.refuses(operation, fmt.Sprintf("another organization's record %d in their own", from+1), path, accepted)
	}
	if _, listed := isolationUnproven[key]; listed {
		return
	}
	path, _ = w.named(operation, w.here, records)
	res := w.send(operation, path)
	if strings.HasPrefix(operation.Path, "/v1/admin/") {
		// The platform's staff's: a member is refused their own organization too.
		if res.Status != http.StatusForbidden {
			w.t.Errorf("%s answered %d to a member who is not of the platform's staff: %.300s", key, res.Status, res.Body)
		}

		return
	}
	if res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden || res.Status == http.StatusNotFound {
		w.t.Errorf("%s answered %d for their own records, so its refusals prove nothing: %.300s", key, res.Status, res.Body)
	}
	body := res.Body + w.laterPages(operation, path, res)
	if at := strings.Index(body, isolationTheirs); at >= 0 {
		w.t.Errorf("%s of their own organization shows another's: %.600s", key, body[max(0, at-300):])
	}
	if _, listed := isolationNoRecords[key]; operation.Method == http.MethodGet && records == 0 && !listed {
		shown := strings.Contains(body, isolationMine)
		for _, own := range w.mine {
			shown = shown || strings.Contains(body, own)
		}
		if !shown {
			w.t.Errorf("%s shows none of their own records, so that it shows none of another's proves nothing: have testdata/organization_records.sql make one it shows, or list it in isolationNoRecords with why: %.300s", key, body)
		}
	}
	// A change uses up what it changes.
	if operation.Method != http.MethodGet {
		w.fresh()
	}
}

// laterPages is what a list shows after its first page: another organization's records may
// be only there.
func (w *isolationWalk) laterPages(operation routes.Operation, path string, first *webtest.Response) string {
	w.t.Helper()
	paged := isolationLastPage.FindStringSubmatch(first.Body)
	if operation.Method != http.MethodGet || paged == nil {
		return ""
	}
	last, err := strconv.Atoi(paged[1])
	if err != nil {
		w.t.Fatal(err)
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	var rest strings.Builder
	for page := 2; page <= last; page++ {
		res := w.send(operation, path+separator+"page="+strconv.Itoa(page))
		if res.Status != http.StatusOK {
			w.t.Errorf("page %d of %s answered %d: %.300s", page, operation.Path, res.Status, res.Body)
		}
		rest.WriteString(res.Body)
	}

	return rest.String()
}

// isolationAsker is who an operation is for: `person`, `application` or `partner`, or
// nothing when nobody is asked who they are.
func isolationAsker(operation routes.Operation) string {
	switch {
	case operation.SignedIn:
		return "person"
	case operation.Application != "":
		return "application"
	case operation.Partner:
		return "partner"
	}

	return ""
}

// isolationOperations are the operations whose path names an organization, by asker. The
// reads come first: every change makes the person's own records anew, and in a list of
// hundreds another organization's could be past what one answer shows.
func isolationOperations(asker string) []routes.Operation {
	operations := slices.DeleteFunc(slices.Clone(routes.Operations), func(operation routes.Operation) bool {
		return !strings.Contains(operation.Path, "{organization}") || isolationAsker(operation) != asker
	})
	reads := func(operation routes.Operation) bool { return operation.Method == http.MethodGet }

	return slices.Concat(slices.DeleteFunc(slices.Clone(operations), func(operation routes.Operation) bool { return !reads(operation) }), slices.DeleteFunc(operations, reads))
}

// Every operation that names an organization asks who is there, and what this file lists of
// one that is gone goes with it.
func Test_every_organization_operation_IsListedAsItIs(t *testing.T) {
	for _, operation := range isolationOperations("") {
		t.Errorf("%s %s names an organization and asks nobody who they are", operation.Method, operation.Path)
	}
	named := map[string]bool{}
	for _, operation := range routes.Operations {
		_, rest, inOrganization := strings.Cut(operation.Path, "{organization}")
		if !inOrganization {
			continue
		}
		named[operation.Path], named[operation.Method+" "+operation.Path] = true, true
		seen := []string{}
		for _, segment := range strings.Split(strings.Trim(rest, "/"), "/") {
			seen = append(seen, segment)
			named[strings.Join(seen, "/")] = true
		}
	}
	for _, listed := range slices.Concat(slices.Sorted(maps.Keys(isolationRecords)), slices.Sorted(maps.Keys(isolationShared)), slices.Sorted(maps.Keys(isolationQueries)),
		slices.Sorted(maps.Keys(isolationBodies)), slices.Sorted(maps.Keys(isolationRefusals)), slices.Sorted(maps.Keys(isolationUnproven)), slices.Sorted(maps.Keys(isolationNoRecords))) {
		if !named[listed] {
			t.Errorf("%s is listed here and no operation is or names it", listed)
		}
	}
}

func Test_every_organization_operation_RefusesAnotherOrganizationsPeople(t *testing.T) {
	// Of another billing account, and of the same one, which by itself gives no access.
	for _, elsewhere := range []string{"beacon-labs", "harbour-shop"} {
		t.Run(elsewhere, func(t *testing.T) {
			w := newIsolationWalk(t, elsewhere, nil)
			w.browser = browserOf(t, w.client, isolationPerson)
			for _, operation := range isolationOperations("person") {
				w.walk(operation)
			}
		})
	}
}

func Test_every_organization_operation_RefusesAnotherOrganizationsApplications(t *testing.T) {
	w := newIsolationWalk(t, "beacon-labs", nil)
	exec(t, w.client, recordedSQL(t, "apps.setup"))
	granted, err := json.Marshal(integrations.Abilities)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.client, `update public.integration_applications set abilities = ?::json where uuid = ?`, string(granted), hallScopeApp)
	exec(t, w.client, `update public.personal_access_tokens set abilities = ? where id = 990007`, string(granted))
	w.as(hallScopeApp, hallScopeToken)
	for _, operation := range isolationOperations("application") {
		w.walk(operation)
	}
}

func Test_every_organization_operation_RefusesAnotherOrganizationsPartners(t *testing.T) {
	var key string
	if err := json.Unmarshal(tests.Recorded(t, "partners.key").Request.Body, &key); err != nil {
		t.Fatal(err)
	}
	w := newIsolationWalk(t, "beacon-labs", map[string]string{"PASSPORT_PUBLIC_KEY": key})
	exec(t, w.client, recordedSQL(t, "partners.setup"))
	exec(t, w.client, recordedSQL(t, "partners.tokens"))
	w.as("00000000-0000-4000-8000-0000000ad1e1", strings.TrimPrefix(tests.Recorded(t, "partners.read").Request.Headers["Authorization"], "Bearer "))
	for _, operation := range isolationOperations("partner") {
		w.walk(operation)
	}
}
