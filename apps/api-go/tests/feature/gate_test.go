package feature_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ported "app/conformance"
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

	// The list as it was before anything was ported: every operation is refused.
	listed(t, nil)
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
	// Sign-up as it was before it was ported (spec 041, Part 13a).
	listed(t, nil)

	// No credentials and a body that validates nowhere: the answer is still the refusal,
	// not 401, 419 or 422.
	res := client.PostBody("/api/v1/sign-up", "application/json", []byte(`{"email": 7`))

	res.AssertStatus(http.StatusNotImplemented)
	tests.AssertConforms(t, tests.InternalSchema(t, notAvailable), res.Body)
}

// unknownInvoice names an invoice for the operations no build serves yet (its PDF).
const unknownInvoice = "0b1a0000-0000-4000-8000-00000000dead"

func TestAHeadRequestIsRefusedAsItsGetOperation(t *testing.T) {
	client := tests.New(t)

	client.Head("/api/v1/admin/billing/invoices/"+unknownInvoice+".pdf").AssertStatus(http.StatusNotImplemented).AssertHeader("X-Api-Build", "go")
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

// The gate list (spec 041, specs/041-laravel-go-api/data-model.md "Gate list").

// listed swaps the gate list for one test.
func listed(t *testing.T, operations map[string]ported.Entry) {
	t.Helper()
	conformance.UseList(&ported.List{Version: 1, Operations: operations})
	t.Cleanup(func() { conformance.UseList(nil) })
}

func operation(t *testing.T, id string) buildinfo.Operation {
	t.Helper()
	for _, operation := range buildinfo.Load().Operations {
		if operation.ID == id {
			return operation
		}
	}
	t.Fatalf("the contract has no operation %s", id)

	return buildinfo.Operation{}
}

func TestAnOperationOnTheListWithTheCurrentHashIsOpen(t *testing.T) {
	me := operation(t, "v1.admin.billing.invoices.pdf")
	listed(t, map[string]ported.Entry{me.ID: {Contract: me.Hash, PortedIn: "0"}})
	client := tests.New(t)

	// Nothing serves it in this test, so past the gate it is the router's 404.
	res := client.GetJSON(strings.Replace(me.Path, "{invoice}", unknownInvoice, 1))

	res.AssertStatus(http.StatusNotFound)
	if conformance.StateOf(me.ID) != conformance.Open || conformance.OpenCount() != 1 {
		t.Fatalf("%s is %s and %d operations are open", me.ID, conformance.StateOf(me.ID), conformance.OpenCount())
	}
	// Its neighbours stay closed.
	client.PostBody("/api/v1/auth/login", "application/json", nil).AssertStatus(http.StatusNotImplemented)
}

func TestAnOperationWhoseContractChangedSincePortingIsBehind(t *testing.T) {
	me := operation(t, "v1.me")
	listed(t, map[string]ported.Entry{me.ID: {Contract: "sha256:" + strings.Repeat("0", 64), PortedIn: "0"}})
	client := tests.New(t)

	res := client.GetJSON(me.Path)

	res.AssertStatus(http.StatusNotImplemented)
	tests.AssertConforms(t, tests.InternalSchema(t, notAvailable), res.Body)
	var body conformance.NotAvailable
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Reason != conformance.Behind || *body.Operation != me.ID {
		t.Fatalf("refused as %s", res.Body)
	}
	if conformance.OpenCount() != 0 {
		t.Fatalf("%d operations are open", conformance.OpenCount())
	}
}

func TestAnEntryForAnOperationTheContractNoLongerHasOpensNothing(t *testing.T) {
	listed(t, map[string]ported.Entry{"v1.removed": {Contract: "sha256:" + strings.Repeat("0", 64)}})

	if conformance.StateOf("v1.removed") != conformance.ClosedBehind || conformance.OpenCount() != 0 {
		t.Fatalf("v1.removed is %s", conformance.StateOf("v1.removed"))
	}
}

// A route outside the contract is named on the gate list by its name, or by method and
// path when it has none, as `GET /` does. Every one is ported (Part 13g-5), so each
// resolves to its name and is let through.
func TestARouteOutsideTheContractIsKnownByItsName(t *testing.T) {
	client := tests.New(t)

	for path, id := range map[string]string{"/": "GET /", "/api/internal/portal-addresses/ask": "api.internal.portal-addresses.ask"} {
		if resolved, _ := conformance.Operation(http.MethodGet, path); resolved != id {
			t.Errorf("GET %s resolved to %q, not %q", path, resolved, id)
		}
	}
	client.Get("/").AssertStatus(http.StatusOK).AssertHeader("X-Api-Build", "go")
}

// The PHP application's `storage/{path}` takes the rest of the path, so a nested path
// is the same route at any depth: the gate knows it, and the route answers it, not the
// framework's mount of a disk at /storage.
func TestAParameterThatTakesTheRestOfThePathIsKnownAtAnyDepth(t *testing.T) {
	client := tests.New(t)

	for _, path := range []string{"/storage/a.txt", "/storage/a/b/c.txt"} {
		if id, _ := conformance.Operation(http.MethodGet, path); id != "storage.local" {
			t.Errorf("GET %s resolved to %q", path, id)
		}
		// Unsigned: Laravel's refusal outside production, not the not-available answer.
		res := client.GetJSON(path)
		res.AssertStatus(http.StatusForbidden)
	}
	if id, _ := conformance.Operation(http.MethodPut, "/storage/a/b"); id != "storage.local.upload" {
		t.Fatalf("PUT /storage/a/b resolved to %q", id)
	}
}

func TestTheCommittedListOpensTheProbesAndNamesOnlyWhatExists(t *testing.T) {
	known := map[string]bool{}
	for _, operation := range buildinfo.Load().Operations {
		known[operation.ID] = true
	}
	for _, route := range buildinfo.Load().Unlisted {
		known[route.ID] = true
	}
	for id, entry := range ported.Load().Operations {
		if !known[id] {
			t.Errorf("conformance/ported.json lists %s, which is neither an operation of the contract nor a route outside it", id)
		}
		if !strings.HasPrefix(entry.Contract, "sha256:") || entry.PortedIn == "" {
			t.Errorf("conformance/ported.json: %s needs a contract hash and the pull request that ported it", id)
		}
	}
	for _, id := range []string{"GET /up", "GET /health/build"} {
		if _, ok := ported.Load().Operations[id]; !ok {
			t.Errorf("conformance/ported.json does not list %s, which the stack's health check reads", id)
		}
	}
}
