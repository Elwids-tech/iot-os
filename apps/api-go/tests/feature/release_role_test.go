package feature_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"app/tests"
)

// A release's PHP role is no superuser, as a development stack's is, and the way back
// runs as it: the claim reads this build's queue and heartbeats and deletes its
// sessions, in tables this build's role made after the release's role script ran.
func Test_a_release_lets_the_PHP_role_take_the_database_back(t *testing.T) {
	ctx := t.Context()
	admin, err := url.Parse(tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	server, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close(ctx)

	const name = "api_go_release_role"
	run := func(conn *pgx.Conn, statements ...string) {
		t.Helper()
		for _, statement := range statements {
			if _, err := conn.Exec(ctx, statement); err != nil {
				t.Fatalf("%.90s: %v", statement, err)
			}
		}
	}
	for _, role := range []string{"iot_api", "iot_runtime"} {
		run(server, `do $$ begin if not exists (select from pg_roles where rolname = '`+role+`') then create role `+role+`; end if; end $$`)
	}
	run(server, "drop database if exists "+name+" with (force)", "create database "+name)
	defer func() { _, _ = server.Exec(ctx, "drop database if exists "+name+" with (force)") }()

	script, err := os.ReadFile(filepath.Join(tests.Root(), "deploy", "release", "api-go-role.sql"))
	if err != nil {
		t.Fatal(err)
	}
	// Roles belong to the whole test server: the password stays the tests' own.
	sql := strings.ReplaceAll(string(script), "__API_GO_DB_PASSWORD__", "iot_api_go_test_only")
	sql = strings.ReplaceAll(sql, "DATABASE iot ", "DATABASE "+name+" ")

	admin.Path = "/" + name
	conn, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	run(conn,
		// deploy/release/init-db.sql's schemas, then a table made before the script runs.
		"create schema api_go authorization iot_api", "create schema device_runtime authorization iot_runtime",
		"grant create on schema api_go to iot_api_go",
		"set role iot_api_go", "create table api_go.before (id int)", "reset role",
		sql,
		"set role iot_api_go", "create table api_go.jobs (id int)", "create table api_go.sessions (id int)", "reset role",
		"set role iot_api",
		"select count(*) from api_go.jobs", "delete from api_go.jobs", "delete from api_go.sessions", "delete from api_go.before",
	)
	if _, err := conn.Exec(ctx, "insert into api_go.jobs values (1)"); err == nil {
		t.Error("PHP's role may write this build's queue")
	}
}
