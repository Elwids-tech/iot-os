package feature_test

import (
	"context"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/database/platform"
	"app/domain/authorization"
	"app/domain/firmware"
	"app/tests"
)

// The platform's schema (ADR-065): an empty database, and one the PHP application
// migrated, reach the same tables.

// emptyDatabase is a database of its own on the test server, dropped afterwards.
func emptyDatabase(t *testing.T, name string) *db.DB {
	t.Helper()
	asOwner(t, "drop database if exists "+name+" with (force)")
	asOwner(t, "create database "+name)
	t.Cleanup(func() { asOwner(t, "drop database if exists "+name+" with (force)") })
	at, err := url.Parse(tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	at.Path = "/" + name

	return ownerOf(t, at.String())
}

func ownerOf(t *testing.T, url string) *db.DB {
	t.Helper()
	conn, err := db.Open(db.Config{URL: url, Init: []string{"set search_path to public"}}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

func migratePlatform(conn *db.DB) (said []string, err error) {
	err = platform.Migrate(context.Background(), conn, func(line string) { said = append(said, line) })

	return said, err
}

// structure is every column, constraint and index of `public`, one line each.
func structure(t *testing.T, conn *db.DB) []string {
	t.Helper()
	lines, err := db.Select[string](conn.Context(context.Background()), `
		select 'column ' || table_name || '.' || column_name || ' ' || udt_name || ' ' || is_nullable || ' ' || coalesce(column_default, '') || ' ' || coalesce(character_maximum_length::text, '')
			from information_schema.columns where table_schema = 'public'
		union all select 'constraint ' || conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid)
			from pg_constraint where connamespace = 'public'::regnamespace and conrelid <> 0
		union all select 'index ' || indexdef from pg_indexes where schemaname = 'public'
		union all select 'trigger ' || pg_get_triggerdef(oid) from pg_trigger where not tgisinternal and tgrelid in (select oid from pg_class where relnamespace = 'public'::regnamespace)
		order by 1`)
	if err != nil {
		t.Fatal(err)
	}

	return lines
}

func Test_platform_an_empty_database_gets_what_the_PHP_application_made(t *testing.T) {
	conn := emptyDatabase(t, "api_go_platform_empty")
	if said, err := migratePlatform(conn); err != nil || !slices.Contains(said, "loading the baseline") {
		t.Fatalf("%v: %v", said, err)
	}

	got, want := structure(t, conn), structure(t, ownerOf(t, tests.AdminURL(t)))
	if len(want) < 1000 {
		t.Fatalf("the prepared database has %d columns, constraints and indexes", len(want))
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("an empty database does not get: %s", line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("only an empty database gets: %s", line)
		}
	}

	ctx := conn.Context(context.Background())
	if ran, err := db.Select[string](ctx, "select migration from public.migrations order by 1"); err != nil || !slices.Contains(ran, platform.Baseline) || slices.Max(ran) != platform.Newest() {
		t.Errorf("the migrations on record: %v (%v)", ran, err)
	}
	if permissions, err := db.SelectOne[int](ctx, "select count(*) from public.permissions"); err != nil || permissions != 2*len(authorization.All) {
		t.Errorf("%d permissions (%v), want each of the %d for both guards", permissions, err, len(authorization.All))
	}
	if owner, err := db.SelectOne[string](ctx, "select implementation from public.api_build"); err != nil || owner != "go" {
		t.Errorf("the database belongs to %q (%v)", owner, err)
	}

	// Again, as every deployment does.
	before := structure(t, conn)
	if said, err := migratePlatform(conn); err != nil || !slices.Equal(said, []string{"no migration was pending"}) {
		t.Errorf("the second time: %v (%v)", said, err)
	}
	if !slices.Equal(before, structure(t, conn)) {
		t.Error("the second time changed the schema")
	}
}

func Test_platform_a_permission_it_lacks_is_added_and_a_group_is_corrected(t *testing.T) {
	conn := emptyDatabase(t, "api_go_platform_permissions")
	if _, err := migratePlatform(conn); err != nil {
		t.Fatal(err)
	}
	ctx := conn.Context(context.Background())
	first, second := authorization.All[0], authorization.All[1]
	for _, statement := range []string{
		"delete from public.permissions where name = '" + first.Name + "'",
		"update public.permissions set \"group\" = 'elsewhere' where name = '" + second.Name + "'",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := migratePlatform(conn); err != nil {
		t.Fatal(err)
	}
	for _, permission := range []authorization.Permission{first, second} {
		if groups, err := db.Select[string](ctx, `select "group" from public.permissions where name = ?`, permission.Name); err != nil || !slices.Equal(groups, []string{permission.Group, permission.Group}) {
			t.Errorf("%s is in %v (%v), want %s for both guards", permission.Name, groups, err, permission.Group)
		}
	}
}

func Test_platform_a_database_it_cannot_bring_up_to_date_is_refused(t *testing.T) {
	conn := emptyDatabase(t, "api_go_platform_older")
	ctx := conn.Context(context.Background())
	run := func(statement string) {
		t.Helper()
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	run("create table public.users (id bigint)")
	if _, err := migratePlatform(conn); err == nil || !strings.Contains(err.Error(), "no record of its migrations") {
		t.Errorf("a database of something else: %v", err)
	}
	run("create table public.migrations (id serial primary key, migration varchar(255) not null, batch integer not null)")
	run("insert into public.migrations (migration, batch) values ('2026_11_01_000000_an_earlier_release', 1)")
	if _, err := migratePlatform(conn); err == nil || !strings.Contains(err.Error(), "is older than "+platform.Baseline) {
		t.Errorf("an older database: %v", err)
	}
	if tables, err := db.SelectOne[int](ctx, "select count(*) from pg_tables where schemaname = 'public'"); err != nil || tables != 2 {
		t.Errorf("a refused database has %d tables (%v), want the 2 it had", tables, err)
	}
}

// The application's own role runs no migration of `public`, whoever asks.
func Test_platform_the_applications_role_is_refused(t *testing.T) {
	conn := ownerOf(t, tests.AppURL(t))
	if _, err := db.Exec(conn.Context(context.Background()), "alter table public.users add column intruder text"); err == nil {
		t.Error("the application's role changed public.users")
	}
}

// Migrations are recorded by name and run in the order of their names, after the baseline.
func Test_platform_migrations_are_named_in_order(t *testing.T) {
	previous := platform.Baseline
	for _, migration := range platform.All {
		if migration.Name <= previous {
			t.Errorf("%s does not come after %s", migration.Name, previous)
		}
		previous = migration.Name
	}
}

// Firmware starters and connection settings as contracts/firmware/fixtures/expected
// holds them (spec 027, research R19).
func Test_firmware_golden_outputs(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_FIRMWARE_PATH": filepath.Join(tests.Root(), "firmware"), "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	differ, err := firmware.FixturesFrom(client.Context()).Differences()
	if err != nil {
		t.Fatal(err)
	}
	if len(differ) > 0 {
		t.Errorf("the generator makes these differently from contracts/firmware/fixtures/expected: %s\nrewrite them with `go run . firmware:starter-fixtures --golden` and review the change", strings.Join(differ, ", "))
	}
}
