package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"app/tests"
)

// PHP counts fields in forms only (max_input_vars): a JSON body of any number of fields
// reaches the controller. On a request from the portal the session stack's CSRF check
// reads the body first, so a route that takes a large document must lift the field
// limit before that: a handler lifting it is too late. Each route answers here whatever
// it answers to an unknown resource or an invalid body, never 413.

// largeJSONRoutes are the routes whose documents run past 1000 fields: workflow and
// scenario authoring, dashboards, device profile drafts, a device's configuration, point
// maps, bulk onboarding and the location map.
var largeJSONRoutes = [][2]string{
	{"POST", "/workflows/dag/validate"},
	{"POST", "/workflows"},
	{"PUT", "/workflows/{uuid}"},
	{"POST", "/workflows/{uuid}/simulate"},
	{"POST", "/workflows/{uuid}/deployments"},
	{"PUT", "/workflows/{uuid}/layout"},
	{"POST", "/workflows/{uuid}/scenarios"},
	{"PUT", "/workflows/{uuid}/scenarios/{uuid}"},
	{"POST", "/workflows/{uuid}/scenarios/{uuid}/runs"},
	{"POST", "/dashboards"},
	{"PUT", "/dashboards/{uuid}"},
	{"POST", "/device-profiles"},
	{"PATCH", "/device-profiles/{uuid}"},
	{"POST", "/device-profiles/{uuid}/validate"},
	{"POST", "/device-profiles/{uuid}/compile"},
	{"POST", "/device-profiles/{uuid}/preview"},
	{"PUT", "/device-profiles/{uuid}/parameter-order"},
	{"PUT", "/device-profiles/{uuid}/group-order"},
	{"POST", "/device-profiles/{uuid}/transport-bindings"},
	{"POST", "/device-profiles/{uuid}/transport-bindings/{uuid}/parameter-mappings"},
	{"POST", "/devices/{uuid}/validate"},
	{"POST", "/adapter-connections/{uuid}/endpoints"},
	{"POST", "/adapter-connections/{uuid}/point-map/suggest"},
	{"POST", "/adapter-connections/{uuid}/point-map/command-points"},
	{"POST", "/device-adapters/point-map/device-type"},
	{"POST", "/gateways/{uuid}/bulk-onboardings"},
	{"POST", "/location-map/query"},
}

// manyFields is a body of 1,500 fields, well under 2 MiB.
func manyFields() map[string]any {
	padding := make(map[string]any, 1500)
	for i := range 1500 {
		padding["f"+strconv.Itoa(i)] = i
	}

	return map[string]any{"padding": padding}
}

func Test_a_large_JSON_document_from_the_portal_reaches_the_route(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	organization := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Runtime = runtime
	browser.SignIn("admin@example.test")

	body := manyFields()
	for _, route := range largeJSONRoutes {
		path := "/api/v1/organizations/" + organization + strings.ReplaceAll(route[1], "{uuid}", "00000000-0000-4000-8000-00000000dead")
		res := browser.Send(route[0], path, body, nil)
		if res.Status == http.StatusRequestEntityTooLarge || res.Status == http.StatusMethodNotAllowed || res.Status == http.StatusNotImplemented {
			t.Errorf("%s %s answered %d: %s", route[0], route[1], res.Status, res.Body)
		}
	}

}

// bodyOf is a JSON body of exactly size bytes: {"padding":"xx…"}.
func bodyOf(size int) json.RawMessage {
	return json.RawMessage(`{"padding":"` + strings.Repeat("x", size-len(`{"padding":""}`)) + `"}`)
}

// PHP's ValidatePostSize refuses a body over post_max_size (26 MiB) before anything
// else, whoever sends it; a body up to that size goes on to the route's own checks.
func Test_a_body_over_post_max_size_is_refused_as_PHP_refuses_it(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	organization := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	path := "/api/v1/organizations/" + organization + "/workflows/dag/validate"
	token := map[string]string{"Authorization": "Bearer 1|not-a-session"}

	// With a token: just over the limit is 413, at the limit the request reaches the
	// sign-in check (this route takes the session sign-in only).
	browser := tests.NewBrowser(t, client.Client)
	res := browser.Send(http.MethodPost, path, bodyOf(26<<20+1), token)
	if res.Status != http.StatusRequestEntityTooLarge || res.Body != `{"message":"The POST data is too large."}` {
		t.Errorf("26 MiB and a byte with a token answered %d: %.200s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodPost, path, bodyOf(26<<20), token); res.Status != http.StatusUnauthorized {
		t.Errorf("26 MiB with a token answered %d: %.200s", res.Status, res.Body)
	}

	// From the portal: the same limit, not the framework's 2 MiB.
	portal := tests.NewBrowser(t, client.Client)
	portal.Runtime = runtime
	portal.SignIn("admin@example.test")
	if res := portal.Send(http.MethodPost, path, bodyOf(26<<20+1), nil); res.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("26 MiB and a byte from the portal answered %d: %.200s", res.Status, res.Body)
	}
	if res := portal.Send(http.MethodPost, path, bodyOf(3<<20), nil); res.Status == http.StatusRequestEntityTooLarge {
		t.Errorf("3 MiB from the portal answered 413: %.200s", res.Body)
	}
}
