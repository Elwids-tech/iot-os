package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/tests"
)

// The check every test response goes through (spec 041, FR-007): these tests prove it
// bites, on an operation nothing has ported, answered by handlers that exist only here.

const recoveryCodes = "v1.me.two-step.recovery-codes"

func answering(t *testing.T, handler web.Handler) *tests.Probe {
	t.Helper()

	return &tests.Probe{
		Open: []string{recoveryCodes},
		Routes: func(route *routing.Router) {
			route.Post("/api/v1/me/two-step/recovery-codes", handler)
		},
	}
}

func TestABodyTheContractDescribesIsValidated(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.JSON(map[string]any{"recovery_codes": []string{"a", "b", "c", "d", "e", "f", "g", "h"}})
	}))

	client.PostBody("/api/v1/me/two-step/recovery-codes", "application/json", nil).AssertStatus(http.StatusOK)

	// No violation: had there been one, the check would have failed this test.
	if found := tests.ExpectViolations(t); len(found) != 0 {
		t.Fatalf("a body the contract describes was refused: %+v", found)
	}
}

func TestABodyAgainstTheContractIsAViolation(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		// Seven codes, and a member the contract does not have.
		return web.JSON(map[string]any{"recovery_codes": []string{"a", "b", "c", "d", "e", "f", "g"}, "note": "x"})
	}))
	tests.ExpectViolations(t)

	client.PostBody("/api/v1/me/two-step/recovery-codes", "application/json", nil)

	found := tests.ExpectViolations(t)
	if len(found) != 1 || found[0].Operation != recoveryCodes || found[0].Status != http.StatusOK || found[0].Result != "violation" {
		t.Fatalf("the wrong body gave: %+v", found)
	}
	for _, want := range []string{"/recovery_codes", "note"} {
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

	client.PostBody("/api/v1/me/two-step/recovery-codes", "application/json", nil)

	found := tests.ExpectViolations(t)
	if len(found) != 1 || !strings.Contains(found[0].Detail, "does not list status 418") {
		t.Fatalf("an unlisted status gave: %+v", found)
	}
}

func TestABodyThatIsNotJSONIsAViolation(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.Text("eight codes")
	}))
	tests.ExpectViolations(t)

	client.PostBody("/api/v1/me/two-step/recovery-codes", "application/json", nil)

	if found := tests.ExpectViolations(t); len(found) != 1 || !strings.Contains(found[0].Detail, "JSON body") {
		t.Fatalf("a text body gave: %+v", found)
	}
}

func TestADocumentedStatusWithoutABodyIsValidated(t *testing.T) {
	client := tests.NewProbe(t, *answering(t, func(r *web.Request) *web.Response {
		return web.JSON(map[string]any{"message": "Unauthenticated."}).WithStatus(http.StatusUnauthorized)
	}))

	client.PostBody("/api/v1/me/two-step/recovery-codes", "application/json", nil).AssertStatus(http.StatusUnauthorized)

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
