// Package migrations holds this application's own housekeeping tables only. They land
// in the schema `api_go`, first on the connection's search path. Everything in
// `public` and `device_runtime` belongs to the PHP and runtime migrations
// (spec 041, FR-014, FR-015).
package migrations

import (
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/session"
)

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_sessions_table", Run: session.CreateTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: cache.CreateTables},
	{Name: "0001_01_01_000002_create_jobs_table", Run: queue.CreateTables},
}
