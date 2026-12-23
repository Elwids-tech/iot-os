// Command prepare-test-db builds the template database the Go API's tests copy
// (spec 041, FR-019, research R8). Run it through tooling/api-go/prepare-test-db.
//
// It prepares a database the way a stack's is prepared: the PHP migrations, the
// permission seeders, the runtime's migrations, then the Go application's role. So
// the tests meet the schema the application will meet, hypertables included, and
// nothing about it is kept by hand.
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

	"github.com/jackc/pgx/v5"

	"app/tests/template"
)

// The seeders that fill reference tables every organization depends on, the ones an
// existing database is upgraded with (docs/dev/local-setup.md). No demo data.
var seeders = []string{"PermissionSeeder", "DevicePermissionSeeder", "DeviceProfilePermissionSeeder"}

func main() {
	force := flag.Bool("force", false, "rebuild the template even when it is up to date")
	fingerprint := flag.Bool("fingerprint", false, "print what the template is built from, as one hash, and stop; it needs no server")
	flag.Parse()

	// CI keeps a built template between runs under this name (api-go.yml).
	if *fingerprint {
		sources, err := template.Fingerprint()
		if err != nil {
			fmt.Fprintln(os.Stderr, "prepare-test-db:", err)
			os.Exit(1)
		}
		fmt.Println(sources)

		return
	}

	if err := run(context.Background(), *force); err != nil {
		fmt.Fprintln(os.Stderr, "prepare-test-db:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, force bool) error {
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

	want, err := template.Fingerprint()
	if err != nil {
		return err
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
	php := []string{
		"APP_ENV=local", "APP_KEY=base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"DB_CONNECTION=pgsql", "DB_URL=" + target.String(),
		"CACHE_STORE=array", "QUEUE_CONNECTION=sync", "SESSION_DRIVER=array", "MAIL_MAILER=array",
	}
	steps := []step{{"the PHP migrations", filepath.Join(root, "apps", "api"), php, []string{"php", "artisan", "migrate", "--force", "--no-interaction"}}}
	for _, seeder := range seeders {
		steps = append(steps, step{"the seeder " + seeder, filepath.Join(root, "apps", "api"), php, []string{"php", "artisan", "db:seed", "--class=" + seeder, "--force", "--no-interaction"}})
	}
	// The cast and what the PHP application answers them, for the tests to match
	// (tooling/api-go/record-examples.php). After the seeders: the cast's roles come
	// from them.
	steps = append(steps, step{"the recorded PHP examples", root, php, []string{"php", filepath.Join("tooling", "api-go", "record-examples.php")}})
	steps = append(steps, step{"the runtime's migrations", filepath.Join(root, "services", "runtime"),
		[]string{"DEVICE_DATABASE_URL=" + target.String()}, []string{"go", "run", "./cmd/runtime", "--migrate"}})
	for _, step := range steps {
		if err := step.run(); err != nil {
			return err
		}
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
