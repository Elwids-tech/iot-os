// Command prepare-test-db builds the template database the Go API's tests copy
// (spec 041, FR-019, research R8). Run it through tooling/api-go/prepare-test-db.
//
// It loads what was frozen from the PHP application (tests/template/frozen.sql.gz: its
// schema, the permission rows, and the recorded examples with their cast), runs the PHP
// migrations written since, then the runtime's migrations and the Go application's role.
// So the tests meet the schema the application will meet, hypertables included. PHP is
// needed only when there are migrations or permissions newer than the frozen file.
//
// With --record it asks the PHP application everything again and writes the file anew.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"app/domain/authorization"
	"app/tests/template"
)

// The seeders that fill reference tables every organization depends on, the ones an
// existing database is upgraded with (docs/dev/local-setup.md). No demo data.
var seeders = []string{"PermissionSeeder", "DevicePermissionSeeder", "DeviceProfilePermissionSeeder"}

func main() {
	force := flag.Bool("force", false, "rebuild the template even when it is up to date")
	record := flag.Bool("record", false, "ask the PHP application everything again and write the frozen file anew (about ten minutes)")
	flag.Parse()

	if err := run(context.Background(), *force || *record, *record); err != nil {
		fmt.Fprintln(os.Stderr, "prepare-test-db:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, force, record bool) error {
	server := os.Getenv("API_GO_TEST_DATABASE_URL")
	if server == "" {
		return fmt.Errorf("API_GO_TEST_DATABASE_URL is not set: point it at a throwaway PostgreSQL server with TimescaleDB, as a superuser")
	}
	base, err := url.Parse(server)
	if err != nil {
		return err
	}
	target := *base
	target.Path = "/" + template.Name

	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", template.Lock); err != nil {
		return err
	}

	// Recording makes the file the fingerprint is taken from: it is asked again below.
	var want string
	if !record {
		if want, err = template.Fingerprint(); err != nil {
			return err
		}
	}
	built, exists, err := template.Built(ctx, conn)
	if err != nil {
		return err
	}
	if exists && built == want && !force {
		fmt.Println("the template database is up to date")

		return nil
	}

	if exists {
		for _, statement := range []string{
			"alter database " + template.Name + " is_template false",
			"alter database " + template.Name + " allow_connections true",
			"drop database " + template.Name + " with (force)",
		} {
			if _, err := conn.Exec(ctx, statement); err != nil {
				return err
			}
		}
	}
	if _, err := conn.Exec(ctx, "create database "+template.Name); err != nil {
		return err
	}

	// The TimescaleDB image creates the extension in every new database; a plain server
	// with the extension installed does not.
	fresh, err := pgx.Connect(ctx, target.String())
	if err != nil {
		return err
	}
	_, err = fresh.Exec(ctx, "create extension if not exists timescaledb")
	fresh.Close(ctx)
	if err != nil {
		return fmt.Errorf("the server needs TimescaleDB: %w", err)
	}

	root := template.Root()
	if record {
		err = recordExamples(ctx, root, target.String())
	} else {
		err = loadFrozen(ctx, root, target.String())
	}
	if err != nil {
		return err
	}
	if err := (step{"the runtime's migrations", filepath.Join(root, "services", "runtime"),
		[]string{"DEVICE_DATABASE_URL=" + target.String()}, []string{"go", "run", "./cmd/runtime", "--migrate"}}).run(); err != nil {
		return err
	}
	if want, err = template.Fingerprint(); err != nil {
		return err
	}

	prepared, err := pgx.Connect(ctx, target.String())
	if err != nil {
		return err
	}
	role, err := os.ReadFile(filepath.Join(root, "tooling", "api-go", "role.sql"))
	if err != nil {
		return err
	}
	for _, statement := range []struct{ name, sql string }{
		{"role.sql", string(role)},
		// The recorded examples are read by the tests, as the application's own role.
		{"granting the examples", "grant usage on schema api_go_test to iot_api_go; grant select on all tables in schema api_go_test to iot_api_go"},
		// A template cannot be copied while a TimescaleDB worker is connected to it.
		{"stopping the TimescaleDB workers", "select _timescaledb_functions.stop_background_workers()"},
	} {
		if _, err := prepared.Exec(ctx, statement.sql); err != nil {
			prepared.Close(ctx)

			return fmt.Errorf("%s: %w", statement.name, err)
		}
	}
	if err := prepared.Close(ctx); err != nil {
		return err
	}

	for _, statement := range []string{
		"comment on database " + template.Name + " is 'sources:" + want + "'",
		// Nothing connects to it again, so nothing can change it or hold it open.
		"alter database " + template.Name + " allow_connections false",
		"alter database " + template.Name + " is_template true",
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return err
		}
	}
	fmt.Println("the template database " + template.Name + " is ready")

	return nil
}

// recordExamples builds the PHP application's side from the application itself and
// freezes it.
func recordExamples(ctx context.Context, root, url string) error {
	steps := append(phpSchema(root, url),
		// The cast and what the PHP application answers them, for the tests to match
		// (tooling/api-go/record-examples.php). After the seeders: the cast's roles come
		// from them.
		step{"the PHP recorder", root, php(url), []string{"php", filepath.Join("tooling", "api-go", "record-examples.php")}})
	for _, step := range steps {
		if err := step.run(); err != nil {
			return err
		}
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	// The answers hold times counted from when they were given: the tests' clock stands
	// at this moment (tests.build).
	if _, err := conn.Exec(ctx, "create table api_go_test.recording as select date_trunc('second', clock_timestamp()) as finished_at"); err != nil {
		return fmt.Errorf("the recorder left no examples (it exits 0 when it throws; run it by hand to see why): %w", err)
	}

	return template.Freeze(ctx, url)
}

// loadFrozen puts the frozen file in the database, then runs what the PHP application
// has gained since: migrations, and permissions this build names.
func loadFrozen(ctx context.Context, root, url string) error {
	started := time.Now()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	err = template.Load(ctx, conn)
	conn.Close(ctx)
	if err != nil {
		return fmt.Errorf("loading the frozen PHP answers: %w", err)
	}
	fmt.Printf("loaded the frozen PHP answers in %s\n", time.Since(started).Round(time.Millisecond))

	// A connection of its own: the file leaves the one it was loaded on without a search path.
	if conn, err = pgx.Connect(ctx, url); err != nil {
		return err
	}
	defer conn.Close(ctx)
	newer, err := newerThanFrozen(ctx, conn, root)
	if err != nil || len(newer) == 0 {
		return err
	}
	fmt.Println("newer than the frozen file: " + strings.Join(newer, ", "))
	for _, step := range phpSchema(root, url) {
		if err := step.run(); err != nil {
			return err
		}
	}

	return nil
}

// newerThanFrozen names the PHP migrations the frozen file has not run, and the
// permissions this build asks for that it does not hold.
func newerThanFrozen(ctx context.Context, conn *pgx.Conn, root string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(root, "apps", "api", "database", "migrations", "*.php"))
	if err != nil {
		return nil, err
	}
	var newer []string
	for _, list := range []struct {
		names []string
		sql   string
	}{
		{names(files), "select migration from public.migrations"},
		{authorization.Names, "select name from public.permissions where guard_name = 'web'"},
	} {
		rows, err := conn.Query(ctx, list.sql)
		if err != nil {
			return nil, err
		}
		held, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, name := range list.names {
			if !slices.Contains(held, name) {
				newer = append(newer, name)
			}
		}
	}

	return newer, nil
}

func names(files []string) []string {
	var names []string
	for _, file := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(file), ".php"))
	}

	return names
}

// php is the environment a PHP step runs in.
func php(url string) []string {
	return []string{
		"APP_ENV=local", "APP_KEY=base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"DB_CONNECTION=pgsql", "DB_URL=" + url,
		"CACHE_STORE=array", "QUEUE_CONNECTION=sync", "SESSION_DRIVER=array", "MAIL_MAILER=array",
	}
}

// phpSchema are the PHP migrations and seeders, all safe to run on a database that has
// some of them.
func phpSchema(root, url string) []step {
	api := filepath.Join(root, "apps", "api")
	steps := []step{{"the PHP migrations", api, php(url), []string{"php", "artisan", "migrate", "--force", "--no-interaction"}}}
	for _, seeder := range seeders {
		steps = append(steps, step{"the seeder " + seeder, api, php(url), []string{"php", "artisan", "db:seed", "--class=" + seeder, "--force", "--no-interaction"}})
	}

	return steps
}

type step struct {
	name      string
	directory string
	env       []string
	command   []string
}

func (s step) run() error {
	fmt.Println("running " + s.name)
	command := exec.Command(s.command[0], s.command[1:]...)
	command.Dir = s.directory
	// This program runs with GOWORK=off, as everything in apps/api-go does; the runtime
	// is a module of the repository's workspace.
	command.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool {
		return strings.HasPrefix(variable, "GOWORK=") || strings.HasPrefix(variable, "GOFLAGS=")
	}), s.env...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed: %w\n%s", s.name, err, output)
	}

	return nil
}
