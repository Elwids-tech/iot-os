// Package build is the Go application's side of "one build of the API at a time"
// (spec 041, ADR-057, specs/041-laravel-go-api/contracts/build.md).
//
// public.api_build holds one row naming the application that owns the database. Only
// api:claim writes it. Every API, worker and scheduler process reads it and stops when
// the owner is the other application: the PHP one, removed in 2026-12 (ADR-065), which a
// database or a release from before then may still name.
package build

import (
	"context"
	"os"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/database/platform"
	"app/internal/buildinfo"
)

const (
	Implementation = "go"
	Other          = "php"

	// FreshSeconds is how old a heartbeat may be for its process to count as running.
	FreshSeconds = 30

	// Rows in public.operation_heartbeats written for the claim are named
	// build:<implementation>:<role>@<host>.
	heartbeatPrefix = "build:"
)

// Refusal is the line a process logs before it stops.
func Refusal(owner string) string {
	return "this database is claimed by " + owner + "; run api:claim to change it"
}

// Owner returns the application that owns the database. A database the PHP migrations
// have not reached yet has no api_build table and belongs to PHP.
func Owner(ctx context.Context) (string, error) {
	if exists, err := tableExists(ctx, "public.api_build"); err != nil {
		return "", err
	} else if !exists {
		return Other, nil
	}

	owners, err := db.Select[string](ctx, "select implementation from public.api_build where id = 1")
	if err != nil {
		return "", err
	}
	if len(owners) == 0 {
		return Other, nil
	}

	return owners[0], nil
}

// Beat records that a process of this application is running, which is what the PHP
// application's api:claim looks for before it takes the database.
func Beat(ctx context.Context, role string) error {
	_, err := db.Exec(ctx,
		`insert into public.operation_heartbeats (name, seen_at) values (?, ?)
		 on conflict (name) do update set seen_at = excluded.seen_at`,
		heartbeatPrefix+Implementation+":"+role+"@"+host(), date.Now(ctx).Unix())

	return err
}

// ForgetStaleProcesses removes heartbeats of either application not seen for a day. A
// container's host name changes each time it is recreated, so its old rows would
// otherwise stay for good.
func ForgetStaleProcesses(ctx context.Context) error {
	_, err := db.Exec(ctx, "delete from public.operation_heartbeats where name like ? and seen_at < ?",
		heartbeatPrefix+"%", date.Now(ctx).Unix()-86400)

	return err
}

// Process is a process of the other application seen recently.
type Process struct {
	Name   string
	SeenAt int64
}

// OtherProcesses lists the PHP application's processes seen in the last FreshSeconds.
func OtherProcesses(ctx context.Context) ([]Process, error) {
	processes, err := db.Select[Process](ctx,
		"select name, seen_at from public.operation_heartbeats where name like ? and seen_at >= ? order by name",
		heartbeatPrefix+Other+":%", date.Now(ctx).Unix()-FreshSeconds)
	for i := range processes {
		processes[i].Name = strings.TrimPrefix(processes[i].Name, heartbeatPrefix)
	}

	return processes, err
}

// Queued is how many jobs wait on one queue.
type Queued struct {
	Queue   string
	Waiting int64
}

// OtherQueuedWork counts the PHP application's unfinished queued jobs, per queue.
func OtherQueuedWork(ctx context.Context) ([]Queued, error) {
	if exists, err := tableExists(ctx, "public.jobs"); err != nil || !exists {
		return nil, err
	}

	return db.Select[Queued](ctx, "select queue, count(*) as waiting from public.jobs group by queue order by queue")
}

// Information is what GET /health/build answers (contract api.build.v1).
type Information struct {
	Implementation string     `json:"implementation"`
	Owner          string     `json:"owner"`
	Schema         string     `json:"schema"`
	Contract       string     `json:"contract"`
	Operations     Operations `json:"operations"`
}

type Operations struct {
	Open  int `json:"open"`
	Total int `json:"total"`
}

// Inform builds the information for a database whose owner is already known. open is
// how many operations the gate lets through.
func Inform(owner string, open int) Information {
	info := buildinfo.Load()

	return Information{
		Implementation: Implementation,
		Owner:          owner,
		Schema:         platform.Newest(),
		Contract:       info.Contract,
		Operations:     Operations{Open: open, Total: len(info.Operations)},
	}
}

func tableExists(ctx context.Context, name string) (bool, error) {
	return db.SelectOne[bool](ctx, "select to_regclass(?) is not null", name)
}

func host() string {
	name, err := os.Hostname()
	if err != nil {
		return "unknown"
	}

	return name
}
