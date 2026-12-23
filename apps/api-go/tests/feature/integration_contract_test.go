package feature_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"app/tests"
)

// The integration API is what other people's software is written against, so every
// operation of it is refused here in each way its contract names: without a token, without
// each ability it asks for, for another organization, and, where it takes input, with input
// it cannot take. The operations come from the contract itself, so a new one is refused
// here too, or this test says what it lacks. tooling/api-conformance.mjs counts the
// statuses.

// contractOperation is what an operation of the contract says about its callers.
type contractOperation struct {
	ID         string                    `json:"operationId"`
	Security   []map[string][]string     `json:"security"`
	Audience   string                    `json:"x-audience"`
	Body       json.RawMessage           `json:"requestBody"`
	Responses  map[string]map[string]any `json:"responses"`
	Parameters []struct {
		In       string `json:"in"`
		Required bool   `json:"required"`
	} `json:"parameters"`
	Abilities struct {
		All   []string   `json:"all"`
		AnyOf [][]string `json:"any_of"`
	} `json:"x-abilities"`
}

func (o contractOperation) takesInput() bool {
	for _, parameter := range o.Parameters {
		if parameter.In == "query" && parameter.Required {
			return true
		}
	}

	return o.Body != nil
}

// integrationOperations are the contract's operations for other software, by
// "METHOD /path".
func integrationOperations(t *testing.T) map[string]contractOperation {
	t.Helper()
	raw, err := os.ReadFile(contractFile())
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	found := map[string]contractOperation{}
	for path, item := range document.Paths {
		for method, encoded := range item {
			var operation contractOperation
			if json.Unmarshal(encoded, &operation) == nil && operation.Audience == "integration" {
				found[strings.ToUpper(method)+" "+path] = operation
			}
		}
	}

	return found
}

func contractFile() string {
	return filepath.Join(tests.Root(), "contracts", "openapi", "openapi.json")
}

// unacceptable is input each operation cannot take: a query for a GET, a body otherwise.
// An operation the contract gives no required input may have some here as well.
var unacceptable = map[string]any{
	"GET /devices":                          "per_page=101",
	"GET /alerts":                           "condition=open",
	"GET /events":                           "limit=0",
	"GET /entities":                         "cursor=not-a-cursor",
	"POST /telemetry/latest/query":          map[string]any{"device_uuids": []any{}},
	"GET /telemetry/stream":                 "after=not-a-position",
	"GET /devices/{uuid}/telemetry/history": "parameter_uuid=not-a-uuid",
	"GET /devices/{uuid}/telemetry/records": "",
	"GET /devices/{uuid}/location-bindings": "per_page=0",
	"GET /devices/{uuid}/locations/{event}": "",
	"POST /location-map/query":              map[string]any{"device_uuids": []any{}, "trail_window": "2h"},
	"POST /geofences":                       map[string]any{"name": "No geometry"},
	"PUT /geofences/{uuid}":                 map[string]any{"operation_uuid": "not-a-uuid"},
}

// Operations that take a person's token alone (ADR-033), whose other refusals
// Test_integration_partner_* cover. Any other operation takes an application's.
var personsAlone = []string{
	"GET /commands/{uuid}",
	"POST /alerts/{uuid}/acknowledge",
	"POST /devices/{uuid}/commands/send",
}

func Test_integration_operations_AreRefusedAsTheContractSays(t *testing.T) {
	const prefix = "/integration/v1/organizations/{organization}"
	const fence, missing = "00000000-0000-4000-8000-00000000fe01", "00000000-0000-4000-8000-00000000dead"
	client, _ := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, `insert into public.geofences (uuid, organization_id, name, geometry, revision, created_at, updated_at)
		values (?, 1, 'Empty fence', '{"type":"Polygon","coordinates":[[[-114.01,50.99],[-113.99,50.99],[-113.99,51.01],[-114.01,50.99]]]}', 1, now(), now())`, fence)
	pump := value[string](t, client, `select uuid::text from public.devices where code = 'pump-01' and organization_id = 1`)
	application := tests.NewBrowser(t, client.Client)

	operations := integrationOperations(t)
	every := map[string]bool{}
	for _, operation := range operations {
		for _, ability := range operation.Abilities.All {
			every[ability] = true
		}
		for _, one := range operation.Abilities.AnyOf {
			for _, ability := range one {
				every[ability] = true
			}
		}
	}
	may := func(without ...string) {
		abilities := slices.DeleteFunc(slices.Sorted(maps.Keys(every)), func(ability string) bool { return slices.Contains(without, ability) })
		granted, err := json.Marshal(abilities)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, client, `update public.integration_applications set abilities = ?::jsonb where uuid = ?`, string(granted), hallScopeApp)
		exec(t, client, `update public.personal_access_tokens set abilities = ? where id = 990007`, string(granted))
	}

	persons := []string{}
	for _, key := range slices.Sorted(maps.Keys(operations)) {
		operation := operations[key]
		method, path, _ := strings.Cut(key, " ")
		path = strings.TrimPrefix(path, prefix)
		name := method + " " + path
		subject := pump
		if strings.HasPrefix(path, "/geofences") {
			subject = fence
		}
		filled := strings.NewReplacer("{uuid}", subject, "{event}", missing, "{batch}", missing, "{item}", "1").Replace(path)
		ask := func(token, organization, query string, body any) int {
			headers := map[string]string{"Accept": "application/json"}
			if token != "" {
				headers["Authorization"] = "Bearer " + token
			}
			if query != "" {
				query = "?" + query
			}

			return application.Send(method, strings.Replace("/api"+prefix, "{organization}", organization, 1)+filled+query, body, headers).Status
		}
		expect := func(what string, got, want int) {
			t.Helper()
			if got != want {
				t.Errorf("%s %s answered %d, not %d", name, what, got, want)
			}
		}
		acme, harbour := strings.TrimPrefix(acmeManagedPath, "/api/v1/organizations/"), strings.TrimPrefix(harbourManagedPath, "/api/v1/organizations/")

		expect("without a token", ask("", acme, "", nil), http.StatusUnauthorized)
		if len(operation.Security) == 1 && operation.Security[0]["partnerToken"] != nil {
			persons = append(persons, name)
			continue
		}
		for _, ability := range operation.Abilities.All {
			may(ability)
			expect("without "+ability, ask(hallScopeToken, acme, "", nil), http.StatusForbidden)
		}
		for _, one := range operation.Abilities.AnyOf {
			may(one...)
			expect("without "+strings.Join(one, " or "), ask(hallScopeToken, acme, "", nil), http.StatusForbidden)
		}
		if len(operation.Abilities.All) == 0 {
			t.Errorf("%s names no ability in the contract", name)
		}
		may()
		expect("for another organization", ask(hallScopeToken, harbour, "", nil), http.StatusNotFound)

		input, listed := unacceptable[name]
		if !listed {
			if operation.takesInput() {
				t.Errorf("%s takes input: name some it cannot take in `unacceptable`", name)
			}
			continue
		}
		query, isQuery := input.(string)
		if isQuery {
			input = nil
		}
		expect("with input it cannot take", ask(hallScopeToken, acme, query, input), http.StatusUnprocessableEntity)
	}
	if !slices.Equal(persons, personsAlone) {
		t.Errorf("the operations that take a person's token alone are %v, not those ADR-033 names", persons)
	}
}

// The examples of the integration API and the webhook are what its readers copy: every
// success has one, and each is as its own schema says. A stream's events have one each.
func Test_integration_examples_MatchTheirSchemas(t *testing.T) {
	raw, err := os.ReadFile(contractFile())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	document := parsed.(map[string]any)
	compiler := jsonschema.NewCompiler()
	matches := func(where string, example any, pointer ...string) {
		t.Helper()
		for i, part := range pointer {
			pointer[i] = strings.NewReplacer("~", "~0", "/", "~1").Replace(part)
		}
		schema, err := compiler.Compile("file://" + filepath.ToSlash(contractFile()) + "#/" + strings.Join(pointer, "/"))
		if err != nil {
			t.Errorf("%s: %v", where, err)
			return
		}
		if err := schema.Validate(example); err != nil {
			t.Errorf("%s: its example is not as its schema says: %v", where, err)
		}
	}
	checked := 0
	body := func(where string, holder any, required bool, at ...string) {
		t.Helper()
		content, _ := holder.(map[string]any)["content"].(map[string]any)
		if media, ok := content["application/json"].(map[string]any); ok {
			example, given := media["example"]
			if given {
				checked++
				matches(where, example, append(slices.Clone(at), "content", "application/json", "schema")...)
			} else if required {
				t.Errorf("%s has no example", where)
			}
			return
		}
		media, _ := content["text/event-stream"].(map[string]any)
		events, _ := media["x-events"].(map[string]any)
		if len(events) == 0 {
			t.Errorf("%s has neither a JSON body nor events", where)
		}
		for name, described := range events {
			event := described.(map[string]any)
			data, _ := event["data"].(map[string]any)
			example, given := event["example"]
			if data["$ref"] == nil || event["id"] == nil || !given {
				t.Errorf("%s: the event %s needs a note on its id, a reference for its data and an example", where, name)
				continue
			}
			checked++
			matches(where+" event "+name, example, append(slices.Clone(at), "content", "text/event-stream", "x-events", name, "data")...)
		}
	}
	for path, item := range document["paths"].(map[string]any) {
		if !strings.HasPrefix(path, "/integration/") {
			continue
		}
		for method, described := range item.(map[string]any) {
			operation, ok := described.(map[string]any)
			if !ok || operation["responses"] == nil {
				continue
			}
			where := strings.ToUpper(method) + " " + path
			for status, response := range operation["responses"].(map[string]any) {
				if strings.HasPrefix(status, "2") {
					body(where+" "+status, response, true, "paths", path, method, "responses", status)
				}
			}
			if request := operation["requestBody"]; request != nil {
				body(where+" request", request, false, "paths", path, method, "requestBody")
			}
		}
	}
	for name, item := range document["webhooks"].(map[string]any) {
		for method, operation := range item.(map[string]any) {
			body("webhook "+name, operation.(map[string]any)["requestBody"], true, "webhooks", name, method, "requestBody")
		}
	}
	if checked < 25 {
		t.Errorf("only %d examples were found", checked)
	}
}
