// Command prepare-test-db builds the template database the Go API's tests copy
// (spec 041, FR-019, research R8). Run it through tooling/api-go/prepare-test-db.
//
// It loads what was frozen from the PHP application before it was removed
// (tests/template/frozen.sql.gz: its schema, the permission rows, and the recorded examples
// with their cast), runs the platform's migrations since, then the runtime's migrations and
// the application's role. So the tests meet the schema the application will meet,
// hypertables included.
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

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/database/platform"
	"app/tests/template"
)

func main() {
	force := flag.Bool("force", false, "rebuild the template even when it is up to date")
	flag.Parse()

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
	if err := loadFrozen(ctx, target.String()); err != nil {
		return err
	}
	if err := (step{"the runtime's migrations", filepath.Join(root, "services", "runtime"),
		[]string{"DEVICE_DATABASE_URL=" + target.String()}, []string{"go", "run", "./cmd/runtime", "--migrate"}}).run(); err != nil {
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

// loadFrozen puts the frozen file in the database, then the migrations and permissions
// this application has gained since, then the changes to the answers.
func loadFrozen(ctx context.Context, url string) error {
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

	database, err := db.Open(db.Config{URL: url, Init: []string{"set search_path to public"}}, postgres.Driver)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := platform.Migrate(ctx, database, func(line string) { fmt.Println("platform:migrate: " + line) }); err != nil {
		return err
	}
	// A connection of its own: the frozen file leaves its own without a search path.
	if conn, err = pgx.Connect(ctx, url); err != nil {
		return err
	}
	defer conn.Close(ctx)

	return template.Change(ctx, conn)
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
