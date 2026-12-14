// Package process_test runs the built application as a process, on a database of its
// own, for what cannot be shown inside a test's transaction.
package process_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"app/routes"
	"app/tests"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "api-go")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "api")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = filepath.Join(tests.Root(), "apps", "api-go")
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		panic("building the application: " + err.Error() + "\n" + string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// run starts the application with a command, as the Go application's role.
func run(t *testing.T, args ...string) (output string, err error) {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Dir = t.TempDir()
	command.Env = []string{
		"APP_ENV=local",
		"APP_KEY=base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"DATABASE_URL=" + tests.AppURL(t),
		"OTEL_SDK_DISABLED=true",
		"PATH=" + os.Getenv("PATH"),
	}
	out, err := command.CombinedOutput()

	return string(out), err
}

func query(t *testing.T, sql string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}

	return found
}

const publicTables = "select tablename::text from pg_tables where schemaname = 'public' order by 1"

func TestMigrateCreatesTheApplicationsTablesInItsOwnSchema(t *testing.T) {
	if out, err := run(t, "migrate", "--force"); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}

	own := " " + strings.Join(query(t, "select tablename::text from pg_tables where schemaname = 'api_go' order by 1"), " ") + " "
	for _, table := range []string{"migrations", "sessions", "jobs", "cache"} {
		if !strings.Contains(own, " "+table+" ") {
			t.Errorf("api_go has no table %s (it has:%s)", table, own)
		}
	}
	if public := strings.Join(query(t, publicTables), " "); public != tests.AtStart(t).PublicTables {
		t.Errorf("public now holds: %s", public)
	}
}

// The framework's migrate:fresh drops everything on the search path, which includes
// `public` (spec 041, research R6). The role's rights are what make that harmless.
func TestMigrateFreshLeavesPublicUntouched(t *testing.T) {
	out, err := run(t, "migrate:fresh", "--force")
	t.Logf("migrate:fresh: %v\n%s", err, out)

	if public := strings.Join(query(t, publicTables), " "); public != tests.AtStart(t).PublicTables {
		t.Fatalf("public now holds: %s", public)
	}
	if rows := query(t, "select implementation from public.api_build"); len(rows) != 1 || rows[0] != "php" {
		t.Fatalf("api_build now holds %v", rows)
	}
	if rows := query(t, "select migration::text from public.migrations"); int64(len(rows)) != tests.AtStart(t).Migrations {
		t.Fatalf("public.migrations now holds %v", rows)
	}
}

// A guarded command checks the claim before it does anything (SC-010).
func TestAWorkerExitsOnADatabaseThePHPApplicationOwns(t *testing.T) {
	for _, command := range []string{"serve", "queue:work", "schedule:run", "automation:work", "integrations:webhooks-work"} {
		out, err := run(t, command)

		exit, failed := err.(*exec.ExitError)
		if !failed || exit.ExitCode() != 1 {
			t.Errorf("%s: %v\n%s", command, err, out)
		}
		if !strings.Contains(out, "this database is claimed by php; run api:claim to change it") {
			t.Errorf("%s did not say why it stopped:\n%s", command, out)
		}
	}
}

func TestAOneOffCommandRunsOnADatabaseThePHPApplicationOwns(t *testing.T) {
	out, err := run(t, "api:claim", "--status")

	if err != nil || !strings.Contains(out, "owner: php") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The routes the built application serves, written down for the progress check's
// static comparison with the contract (spec 041, T026,
// specs/041-laravel-go-api/contracts/conformance.md).
func TestTheRouteListIsRecordedForTheProgressCheck(t *testing.T) {
	out, err := run(t, "route:list", "--json", "--middleware")
	if err != nil {
		t.Fatalf("route:list: %v\n%s", err, out)
	}
	var registered []struct {
		Methods []string `json:"methods"`
		URI     string   `json:"uri"`
	}
	if err := json.Unmarshal([]byte(out), &registered); err != nil {
		t.Fatalf("route:list --json did not print JSON: %v\n%s", err, out)
	}
	served := map[string]bool{}
	for _, route := range registered {
		served[route.URI] = true
	}
	for _, uri := range []string{"/up", "/health/build"} {
		if !served[uri] {
			t.Errorf("the application has no route %s (it has %v)", uri, registered)
		}
	}

	// An operation the router matches by a wider pattern (routes.Operation.Pattern) is
	// written down by the contract's path, which its handler narrows the pattern to.
	var listed []map[string]any
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	for _, operation := range routes.Operations {
		if operation.Pattern == "" {
			continue
		}
		for _, route := range listed {
			if route["uri"] == "/api"+operation.Pattern {
				route["uri"] = "/api" + operation.Path
			}
		}
	}
	written, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}

	directory := filepath.Join(tests.Root(), "apps", "api-go", "storage", "conformance")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "routes.json"), written, 0o644); err != nil {
		t.Fatal(err)
	}
}
