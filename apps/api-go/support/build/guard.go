package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync/atomic"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"app/internal/buildinfo"
)

// Guarded lists the commands that serve requests or do background work. Anything else,
// such as migrate or api:claim, may run on any database.
var Guarded = []string{
	"serve", "queue:work", "schedule:work", "schedule:run",
	"automation:work", "integrations:webhooks-work",
}

// Command names the command a process was started with: the first argument that is
// not an option, or serve when there is none.
func Command(args []string) string {
	for _, arg := range args {
		if arg != "" && arg[0] != '-' {
			return arg
		}
	}

	return "serve"
}

// Starting is the check a guarded command makes before it does anything
// (FR-005, FR-016, SC-010): the database must have the schema this build was made for,
// and must be claimed by the Go application. The error it returns is the one line the
// process prints before it exits.
//
// A database that cannot be read stops nothing: nothing can be written to it either,
// and the process checks again on its next tick.
func Starting(ctx context.Context, command string) error {
	if !slices.Contains(Guarded, command) {
		return nil
	}

	if err := CheckSchema(ctx); err != nil {
		if _, mismatch := errors.AsType[*SchemaMismatch](err); mismatch {
			return err
		}

		return nil
	}
	owner, err := Owner(ctx)
	if err != nil {
		return nil
	}
	if owner != Implementation {
		return errors.New(Refusal(owner))
	}

	_ = Beat(ctx, role(command))
	_ = ForgetStaleProcesses(ctx)

	return nil
}

// Tick is the check every long-running process repeats: the API, each queue worker
// and each long-running command.
var Tick = laravel.Tick{
	Name:  "build-guard",
	Every: 5 * time.Second,
	Run: func(ctx context.Context) error {
		name := "worker"
		if host, ok := laravel.CurrentHost(ctx); ok {
			switch {
			case host.IsServer():
				name = "serve"
			case host.IsWorker():
				name = "queue:work"
			case host.IsCommand():
				name = host.Command
			}
		}

		return check(ctx, role(name))
	},
}

// Scheduled is the same check as a scheduled task, since the scheduler runs no ticks.
func Scheduled(ctx context.Context) error {
	return check(ctx, "schedule:work")
}

// Probe is the check a health probe makes. It returns the owner when that is not the
// Go application, and "" otherwise. A database that cannot be read says nothing new.
func Probe(ctx context.Context) string {
	owner, err := Owner(ctx)
	if err != nil {
		return ""
	}
	if owner != Implementation {
		return owner
	}
	_ = Beat(ctx, "api")

	return ""
}

func check(ctx context.Context, role string) error {
	owner, err := Owner(ctx)
	if err != nil {
		return nil
	}
	if owner != Implementation {
		(*stop.Load())(Refusal(owner))

		return nil
	}

	return Beat(ctx, role)
}

// role names a process in its heartbeat. The API is "api" in both applications.
func role(command string) string {
	if command == "serve" {
		return "api"
	}

	return command
}

var stop atomic.Pointer[func(line string)]

func init() { StopUsing(nil) }

// StopUsing replaces stopping the process, for tests; nil restores it.
func StopUsing(with func(line string)) {
	if with == nil {
		with = func(line string) {
			slog.Error(line)
			fmt.Fprintln(os.Stderr, line)
			os.Exit(1)
		}
	}
	stop.Store(&with)
}

// SchemaMismatch says the database was not prepared from the commit this build was
// made from.
type SchemaMismatch struct {
	// Database is the newest PHP migration the database has run, or "" for none.
	Database string
	// Build is the newest PHP migration this build was made for.
	Build string
}

func (e *SchemaMismatch) Error() string {
	switch {
	case e.Database == "":
		return fmt.Sprintf("this build of the API was made for schema %s, and the database has run no PHP migration: run the api-migrate step first", e.Build)
	case e.Database > e.Build:
		return fmt.Sprintf("the database is newer than this build of the API (database %s, build %s): rebuild the Go API from the commit that migrated the database", e.Database, e.Build)
	default:
		return fmt.Sprintf("the database is older than this build of the API (database %s, build %s): run the api-migrate step first", e.Database, e.Build)
	}
}

// CheckSchema compares the newest PHP migration the database has run with the one the
// pre-build step embedded (FR-016).
func CheckSchema(ctx context.Context) error {
	built := buildinfo.Load().Schema
	newest := ""
	if exists, err := tableExists(ctx, "public.migrations"); err != nil {
		return err
	} else if exists {
		rows, err := db.Select[string](ctx, "select migration from public.migrations order by migration desc limit 1")
		if err != nil {
			return err
		}
		if len(rows) == 1 {
			newest = rows[0]
		}
	}
	if newest != built {
		return &SchemaMismatch{Database: newest, Build: built}
	}

	return nil
}
