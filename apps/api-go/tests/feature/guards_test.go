package feature_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/routes"
	"app/tests"
)

// The progress check (tooling/api-conformance.mjs) compares what guards each route
// with the contract: sign-in, abilities and rate limits. It reads them from the table
// the routes are registered from, written here, and checks the built application's
// route list (storage/conformance/routes.json) carries the middleware that table
// stands for.
func TestTheGuardsOfEveryRouteAreRecordedForTheProgressCheck(t *testing.T) {
	declared := routes.Declared()
	seen := map[string]bool{}
	for _, guards := range declared {
		route := guards.Method + " " + guards.Path
		if seen[route] {
			t.Errorf("%s is in the table twice", route)
		}
		seen[route] = true
	}

	content, err := json.MarshalIndent(declared, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(tests.Root(), "apps", "api-go", "storage", "conformance")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "guards.json"), append(content, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
