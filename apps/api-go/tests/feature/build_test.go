package feature_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/support/build"
	"app/support/conformance"
	"app/tests"
)

// GET /health/build, contract api.build.v1 (spec 041,
// specs/041-laravel-go-api/contracts/build.md). The PHP application's side of the
// same contract is apps/api/tests/Feature/Support/Build/BuildInformationTest.php.

const buildSchema = "build/api.build.v1.schema.json"

func ownedByGo(t testing.TB, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, "update public.api_build set implementation = 'go', previous = 'php', claimed_at = now()")
}

// sqlNow is the database's clock in a test's own SQL, and sqlToday its date.
var (
	sqlNow   = regexp.MustCompile(`(?i)\b(now|clock_timestamp)\(\)`)
	sqlToday = regexp.MustCompile(`(?i)\bcurrent_date\b`)
)

// atTestTime is a test's SQL with the database's clock read as the time it is for the
// application under test (tests.RecordedAt).
func atTestTime(client *laraveltest.Client, query string) string {
	now := client.Now().UTC()
	query = sqlNow.ReplaceAllString(query, "'"+now.Format(time.RFC3339Nano)+"'::timestamptz")

	return sqlToday.ReplaceAllString(query, "'"+now.Format(time.DateOnly)+"'::date")
}

// exec runs a test's SQL. Its `now()` is the test clock's.
func exec(t testing.TB, client *laraveltest.Client, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(client.Context(), atTestTime(client, query), args...); err != nil {
		t.Fatal(err)
	}
}

// value reads one value with a test's SQL. Its `now()` is the test clock's.
func value[T any](t testing.TB, client *laraveltest.Client, query string, args ...any) T {
	t.Helper()
	found, err := db.SelectOne[T](client.Context(), atTestTime(client, query), args...)
	if err != nil {
		t.Fatal(err)
	}

	return found
}

func information(t testing.TB, body string) build.Information {
	t.Helper()
	var info build.Information
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		t.Fatal(err)
	}

	return info
}

func TestTheGoApplicationReportsItselfAsTheOwner(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)

	res := client.GetJSON("/health/build").AssertOK().AssertHeader("Cache-Control", "no-store")

	tests.AssertConforms(t, tests.InternalSchema(t, buildSchema), res.Body)
	info := information(t, res.Body)
	if info.Implementation != "go" || info.Owner != "go" {
		t.Fatalf("got %+v", info)
	}
	if open := info.Operations.Open; open != conformance.OpenCount() || open < 3 || open > info.Operations.Total || info.Operations.Total < 500 {
		t.Fatalf("the gate has %d operations open and the contract has more than 500: %+v", conformance.OpenCount(), info.Operations)
	}
}

func TestItReportsTheContractAndSchemaItWasBuiltWith(t *testing.T) {
	client := tests.New(t)

	info := information(t, client.GetJSON("/health/build").Body)

	contract, err := os.ReadFile(filepath.Join(tests.Root(), "contracts", "openapi", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(contract)
	if want := "sha256:" + hex.EncodeToString(sum[:]); info.Contract != want {
		t.Errorf("contract %s; the committed document is %s (run node tooling/api-go/prebuild.mjs)", info.Contract, want)
	}

	entries, err := os.ReadDir(filepath.Join(tests.Root(), "apps", "api", "database", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".php"); ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if newest := names[len(names)-1]; info.Schema != newest {
		t.Errorf("schema %s; the newest PHP migration is %s (run node tooling/api-go/prebuild.mjs)", info.Schema, newest)
	}
}

func TestItNeedsNoSignInAndNamesNoOperation(t *testing.T) {
	client := tests.New(t)

	var body map[string]any
	if err := json.Unmarshal([]byte(client.GetJSON("/health/build").Body), &body); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(body))
	for key := range body {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"contract", "implementation", "operations", "owner", "schema"}; !slices.Equal(keys, want) {
		t.Fatalf("keys %v", keys)
	}
}

func TestOnADatabaseThePHPApplicationOwnsItAnswers503AndStillConforms(t *testing.T) {
	client := tests.New(t)

	res := client.GetJSON("/health/build").AssertStatus(http.StatusServiceUnavailable)

	tests.AssertConforms(t, tests.InternalSchema(t, buildSchema), res.Body)
	if info := information(t, res.Body); info.Implementation != "go" || info.Owner != "php" {
		t.Fatalf("got %+v", info)
	}
}

func TestTheHealthProbeFailsOnADatabaseThePHPApplicationOwns(t *testing.T) {
	client := tests.New(t)

	client.Get("/up").AssertStatus(http.StatusInternalServerError)

	ownedByGo(t, client)
	client.Get("/up").AssertOK()
}

func TestAPassingProbeRecordsThatTheAPIIsRunning(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)

	client.Get("/up").AssertOK()

	seen := value[int64](t, client, "select seen_at from public.operation_heartbeats where name like 'build:go:api@%'")
	if age := value[int64](t, client, "select extract(epoch from now())::bigint") - seen; age < -5 || age > 5 {
		t.Fatalf("the heartbeat is %d seconds old", age)
	}
}

func TestAFailingProbeRecordsNothing(t *testing.T) {
	client := tests.New(t)

	client.Get("/up").AssertStatus(http.StatusInternalServerError)

	client.AssertDatabaseCount("operation_heartbeats", 0)
}

func TestTheBuildContractCases(t *testing.T) {
	tests.AssertCases(t, buildSchema, "build/api.build.v1.cases.json")
}
