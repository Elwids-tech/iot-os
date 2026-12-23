package commands

import (
	"context"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/database/platform"
)

// MigratePlatform is `platform:migrate`: it brings the platform's schema, `public`, and
// the permissions up to this build. It runs once before the API and its workers start,
// as the role that owns the database, which its DATABASE_URL names; `migrate` changes
// only this application's own tables in `api_go`, as the application's role.
type MigratePlatform struct{}

func (MigratePlatform) Name() string { return "platform:migrate" }
func (MigratePlatform) Description() string {
	return "Bring the platform's schema and permissions up to date, as the role that owns the database"
}

func (MigratePlatform) Run(ctx context.Context, c *console.Console) error {
	conn, err := db.Open(db.Config{
		URL: config.From(ctx).Database.URL,
		// The application's own connections look in `api_go` first.
		Init: []string{"set search_path to public"},
	}, postgres.Driver)
	if err != nil {
		return err
	}
	defer conn.Close()

	if err := platform.Migrate(ctx, conn, func(line string) { c.Line(line) }); err != nil {
		return refuse(c, err.Error())
	}
	c.Line("The platform's schema is at " + platform.Newest() + ".")

	return nil
}
