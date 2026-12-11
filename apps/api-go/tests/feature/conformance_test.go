package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/support/api"
	"app/tests"
)

// The check every test response goes through (spec 041, FR-007): these tests prove it
// bites, on an operation nothing has ported, answered by handlers that exist only here.

// The probe's operation is one this build does not serve yet (a point map's similar
// nodes): when it is ported, pick another.
const probed = "pointMap.similar"

const probedPath = "/api/v1/organizations/00000000-0000-4000-8000-000000000001/adapter-connections/" +
	"00000000-0000-4000-8000-000000000002/nodes/similar"

func answering(t *testing.T, handler web.Handler) *tests.Probe {
	t.Helper()

	return &tests.Probe{
		Open: []string{probed},
		Routes: func(route *routing.Router) {
			route.Post(probedPath, handler)
		},
	}
}

func TestABodyTheContractDescribesIsValidated(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.JSON(map[string]any{"data": map[string]any{"matches": []any{}, "truncated": false}})
	}))

	client.PostBody(probedPath, "application/json", nil).AssertStatus(http.StatusOK)

	// No violation: had there been one, the check would have failed this test.
	if found := tests.ExpectViolations(t); len(found) != 0 {
		t.Fatalf("a body the contract describes was refused: %+v", found)
	}
}

func TestABodyAgainstTheContractIsAViolation(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		// A word where the contract has a boolean, and a member missing.
		return web.JSON(map[string]any{"data": map[string]any{"truncated": "yes"}})
	}))
	tests.ExpectViolations(t)

	client.PostBody(probedPath, "application/json", nil)

	found := tests.ExpectViolations(t)
	if len(found) != 1 || found[0].Operation != probed || found[0].Status != http.StatusOK || found[0].Result != "violation" {
		t.Fatalf("the wrong body gave: %+v", found)
	}
	for _, want := range []string{"/data/truncated", "matches"} {
		if !strings.Contains(found[0].Detail, want) {
			t.Errorf("the violation does not name %s: %s", want, found[0].Detail)
		}
	}
}

func TestAStatusTheContractDoesNotListIsAViolation(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.JSON(map[string]any{"message": "no"}).WithStatus(http.StatusTeapot)
	}))
	tests.ExpectViolations(t)

	client.PostBody(probedPath, "application/json", nil)

	found := tests.ExpectViolations(t)
	if len(found) != 1 || !strings.Contains(found[0].Detail, "does not list status 418") {
		t.Fatalf("an unlisted status gave: %+v", found)
	}
}

func TestABodyThatIsNotJSONIsAViolation(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.Text("ok")
	}))
	tests.ExpectViolations(t)

	client.PostBody(probedPath, "application/json", nil)

	if found := tests.ExpectViolations(t); len(found) != 1 || !strings.Contains(found[0].Detail, "JSON body") {
		t.Fatalf("a text body gave: %+v", found)
	}
}

func TestADocumentedStatusWithoutABodyIsValidated(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.JSON(map[string]any{"message": "Unauthenticated."}).WithStatus(http.StatusUnauthorized)
	}))

	client.PostBody(probedPath, "application/json", nil).AssertStatus(http.StatusUnauthorized)

	if found := tests.ExpectViolations(t); len(found) != 0 {
		t.Fatalf("a documented status was refused: %+v", found)
	}
}

func TestTheRecordIsWritten(t *testing.T) {
	client := tests.New(t)
	client.Get("/health/build")

	if err := tests.RecordError(); err != nil {
		t.Fatalf("storage/conformance could not be written: %v", err)
	}
}

// A refusal lists its fields in the order the rules ran, every time, as the PHP
// application does: not in the order a map happens to give.
func TestRefusalsKeepTheirFieldOrder(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		invalid := &api.Invalid{}
		for _, field := range []string{"zeta", "alpha", "mid", "beta", "omega", "gamma"} {
			invalid.Add(field, "The "+field+" field is required.")
		}

		return invalid.Response()
	}))

	want := `"errors":{"zeta":["The zeta field is required."],"alpha":["The alpha field is required."],` +
		`"mid":["The mid field is required."],"beta":["The beta field is required."],` +
		`"omega":["The omega field is required."],"gamma":["The gamma field is required."]}`
	for range 20 {
		body := string(client.PostBody(probedPath, "application/json", nil).AssertStatus(http.StatusUnprocessableEntity).Body)
		if !strings.Contains(body, want) {
			t.Fatalf("a refusal was written as %s", body)
		}
	}
}
