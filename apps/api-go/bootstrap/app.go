package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/routes"
	"app/services"
	"app/support/build"
	"app/support/conformance"
)

func Options() laravel.Options {
	return laravel.Options{
		Configure: configure,
		Routes: laravel.Routes{
			API:  routes.API,
			Bare: routes.Health,
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			// The mark goes on every response, so it is outermost. The gate sits inside
			// the CORS middleware, so a browser can read the not-available response.
			m.Global.Prepend(conformance.Mark{})
			m.Global.Append(conformance.Gate{})
		},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,

		Commands: commands.All,
		Schedule: commands.Schedule,
		Ticks:    []laravel.Tick{build.Tick},

		Services: laravel.BuildServices(services.New),
	}
}

// The PHP migrations own the schema `public`. This application's own tables (its
// sessions, queue, cache and migration records) live in `api_go`, which comes first on
// the search path so their unqualified names resolve there (spec 041, research R6).
func configure(cfg *config.Config, env *config.Env) {
	cfg.Database.Init = []string{"set search_path to api_go, public"}
}
