package feature_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/internal/buildinfo"
	"app/support/conformance"
	"app/tests"
)

// The gate and the not-available response, contract api.not-available.v1
// (spec 041, FR-004, specs/041-laravel-go-api/contracts/not-available.md).

const notAvailable = "build/api.not-available.v1.schema.json"

// example fills a contract path's parameters, so `/devices/{uuid}` becomes a path a
// client could request.
func example(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		open, close := strings.Index(part, "{"), strings.LastIndex(part, "}")
		if open >= 0 && close > open {
			parts[i] = part[:open] + "x1" + part[close+1:]
		}
	}

	return strings.Join(parts, "/")
}

func TestEveryOperationOfTheContractIsRefusedByName(t *testing.T) {
	client := tests.New(t)
	schema := tests.InternalSchema(t, notAvailable)
	operations := buildinfo.Load().Operations
	if len(operations) < 500 {
		t.Fatalf("the build knows %d operations; the contract has more than 500", len(operations))
	}

	for _, operation := range operations {
		res := client.Do(httptest.NewRequest(operation.Method, example(operation.Path), nil))

		if res.Status != http.StatusNotImplemented {
			t.Fatalf("%s %s (%s) answered %d: %s", operation.Method, operation.Path, operation.ID, res.Status, res.Body)
		}
		tests.AssertConforms(t, schema, res.Body)
		var body conformance.NotAvailable
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatal(err)
		}
		if body.Operation == nil || *body.Operation != operation.ID || body.Reason != conformance.NotPorted {
			t.Fatalf("%s %s is refused as %s: it is %s", operation.Method, operation.Path, res.Body, operation.ID)
		}
		if res.Header.Get("X-Api-Build") != "go" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: headers %v", operation.Method, operation.Path, res.Header)
		}
	}
}

func TestARefusalNeedsNoSignInAndComesBeforeValidation(t *testing.T) {
	client := tests.New(t)

	// No credentials and a body that validates nowhere: the answer is still the refusal,
	// not 401, 419 or 422.
	res := client.PostBody("/api/v1/auth/login", "application/json", []byte(`{"email": 7`))

	res.AssertStatus(http.StatusNotImplemented)
	tests.AssertConforms(t, tests.InternalSchema(t, notAvailable), res.Body)
}

func TestAHeadRequestIsRefusedAsItsGetOperation(t *testing.T) {
	client := tests.New(t)

	client.Head("/api/v1/me").AssertStatus(http.StatusNotImplemented).AssertHeader("X-Api-Build", "go")
}

func TestAnUnknownPathGetsTheOrdinary404(t *testing.T) {
	client := tests.New(t)

	for _, path := range []string{"/api/v1/no-such-thing", "/api/nope", "/nope", "/api/v1/me/and/more"} {
		res := client.GetJSON(path)

		res.AssertStatus(http.StatusNotFound).AssertHeader("X-Api-Build", "go")
		if strings.Contains(res.Body, "not_available_in_this_build") {
			t.Fatalf("%s is not an operation, and was refused as one: %s", path, res.Body)
		}
	}
}

func TestAMethodTheContractDoesNotListForAPathIsNotAnOperation(t *testing.T) {
	if id, known := conformance.Operation(http.MethodDelete, "/api/v1/me"); known {
		t.Fatalf("DELETE /api/v1/me resolved to %s", id)
	}
}

func TestALiteralSegmentWinsOverAParameter(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/admin/billing/invoices/waiting": "v1.admin.billing.invoices.waiting",
		"/api/v1/admin/billing/invoices/41":      "v1.admin.billing.invoices.show",
		"/api/v1/admin/billing/invoices/41.pdf":  "v1.admin.billing.invoices.pdf",
		"/api/v1/admin/billing/invoices/41.csv":  "v1.admin.billing.invoices.csv",
		"/api/v1/admin/tickets/assignees":        "adminTicket.assignees",
		"/api/v1/admin/tickets/41":               "adminTicket.show",
	} {
		if id, _ := conformance.Operation(http.MethodGet, path); id != want {
			t.Errorf("GET %s resolved to %q; it is %s", path, id, want)
		}
	}
}

func TestTheProbesAreNotBehindTheGate(t *testing.T) {
	client := tests.New(t)

	for _, path := range []string{"/up", "/health/build"} {
		if res := client.Get(path); res.Status == http.StatusNotImplemented || res.Status == http.StatusNotFound {
			t.Fatalf("%s answered %d", path, res.Status)
		}
	}
}

func TestTheNotAvailableContractCases(t *testing.T) {
	tests.AssertCases(t, notAvailable, "build/api.not-available.v1.cases.json")
}
