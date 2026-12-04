package feature_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/db"

	"app/internal/buildinfo"
	"app/support/build"
	"app/tests"
)

// Who owns which schema, and the check that the database was prepared from the commit
// this build was made from (spec 041, FR-014, FR-015, FR-016).

// tables lists a schema's tables as the database's owner sees them, outside the
// test's transaction.
func tables(t *testing.T, schema string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, "select tablename::text from pg_tables where schemaname = $1 order by 1", schema)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// asOwner runs a statement as the database's owner, outside the test's transaction.
func asOwner(t testing.TB, statement string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, statement); err != nil {
		t.Fatal(err)
	}
}

func TestTheApplicationsOwnTablesLandInItsOwnSchema(t *testing.T) {
	tests.New(t)

	own := strings.Join(tables(t, "api_go"), " ")
	for _, table := range []string{"migrations", "sessions", "jobs", "failed_jobs", "job_batches", "cache", "cache_locks"} {
		if !strings.Contains(" "+own+" ", " "+table+" ") {
			t.Errorf("api_go has no table %s (it has: %s)", table, own)
		}
	}
	if public := strings.Join(tables(t, "public"), " "); public != tests.AtStart(t).PublicTables {
		t.Errorf("public now holds: %s", public)
	}
}

func TestItsMigrationRecordsAreNotThePHPApplications(t *testing.T) {
	client := tests.New(t)

	client.AssertDatabaseCount("public.migrations", int(tests.AtStart(t).Migrations))
	client.AssertDatabaseHas("public.migrations", map[string]any{"migration": buildinfo.Load().Schema})
	if own := value[int64](t, client, "select count(*) from api_go.migrations"); own < 3 {
		t.Fatalf("api_go.migrations holds %d rows", own)
	}
	// An unqualified name resolves to the application's own table first.
	if unqualified := value[int64](t, client, "select count(*) from migrations where migration like '%create_api_build'"); unqualified != 0 {
		t.Fatal("`migrations` resolved to the PHP application's table")
	}
}

func TestItsRoleCannotChangeTheStructureOfPublic(t *testing.T) {
	client := tests.New(t)

	for _, statement := range []string{
		"create table public.intruder (id integer)",
		"alter table public.api_build add column extra text",
		"drop table public.operation_heartbeats",
		"truncate public.jobs",
	} {
		if _, err := db.Exec(client.Context(), statement); err == nil {
			t.Errorf("%q succeeded", statement)
		}
	}
	// Rows are another matter: it reads and writes them, as the PHP application does.
	exec(t, client, "insert into public.operation_heartbeats (name, seen_at) values ('probe', 1)")
	exec(t, client, "delete from public.operation_heartbeats where name = 'probe'")
}

func TestADatabasePreparedFromThisCommitPassesTheSchemaCheck(t *testing.T) {
	client := tests.New(t)

	if err := build.CheckSchema(client.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestANewerDatabaseStopsTheBuildAndSaysWhichSideIsNewer(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)
	exec(t, client, "insert into public.migrations (migration, batch) values ('2999_01_01_000000_from_a_later_commit', 2)")

	err := build.Starting(client.Context(), "serve")

	mismatch, ok := errors.AsType[*build.SchemaMismatch](err)
	if !ok {
		t.Fatalf("got %v", err)
	}
	if mismatch.Database != "2999_01_01_000000_from_a_later_commit" || mismatch.Build != buildinfo.Load().Schema {
		t.Fatalf("got %+v", mismatch)
	}
	if !strings.Contains(err.Error(), "the database is newer than this build") {
		t.Fatalf("the line does not say which side is newer: %s", err)
	}
}

func TestAnOlderDatabaseStopsTheBuildAndSaysWhichSideIsNewer(t *testing.T) {
	client := tests.New(t)
	ownedByGo(t, client)
	exec(t, client, "update public.migrations set migration = '2020_01_01_000000_from_an_earlier_commit'")

	err := build.Starting(client.Context(), "queue:work")

	if err == nil || !strings.Contains(err.Error(), "the database is older than this build") {
		t.Fatalf("got %v", err)
	}
}

func TestADatabaseThePHPMigrationsHaveNotReachedStopsTheBuild(t *testing.T) {
	client := tests.New(t)
	exec(t, client, "delete from public.migrations")

	err := build.Starting(client.Context(), "serve")

	if err == nil || !strings.Contains(err.Error(), "has run no PHP migration") {
		t.Fatalf("got %v", err)
	}
}

func TestTheSchemaCheckIsForGuardedCommandsOnly(t *testing.T) {
	client := tests.New(t)
	exec(t, client, "delete from public.migrations")

	if err := build.Starting(client.Context(), "api:claim"); err != nil {
		t.Fatalf("api:claim: %v", err)
	}
}

// The tests run on what a stack runs on (FR-019): the PHP migrations, the permission
// seeders and the runtime's migrations, hypertables included. Nothing is kept by hand.
func TestTheTestDatabaseIsPreparedAsAStackIs(t *testing.T) {
	client := tests.New(t)

	for what, sql := range map[string]string{
		"permission rows the application's role can read": "select count(*) from public.permissions",
		"runtime tables it can read":                      "select count(*) from information_schema.tables where table_schema = 'device_runtime' and has_table_privilege(quote_ident(table_schema) || '.' || quote_ident(table_name), 'select')",
		"hypertables":                                     "select count(*) from timescaledb_information.hypertables",
	} {
		if count := value[int64](t, client, sql); count == 0 {
			t.Errorf("the test database has no %s", what)
		}
	}
}
