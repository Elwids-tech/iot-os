// Package platform holds the migrations of the platform's schema, `public`, and brings a
// database up to date with them. They run as the role that owns the database
// (`platform:migrate`), never as the application's own role, which cannot change
// `public`: a fault in a request handler cannot drop a table.
//
// The PHP application owned this schema until 2026-12. What its migrations made is
// baseline.sql, and the names of the migrations it ran stay in public.migrations, where
// this application goes on recording its own.
package platform

import (
	"context"
	_ "embed"
	"fmt"
	"slices"

	"go.laravel.com/db"

	"app/domain/authorization"
)

// All are the migrations of `public` since the baseline. A name starts with a timestamp
// later than Baseline's, and a migration that has been released is never edited.
var All = []db.Migration{
	{Name: "2026_12_23_000100_assistant_subjects", Run: script(assistantSubjects)},
	{Name: "2026_12_23_000200_assistant_readings", Run: script(assistantReadings)},
	{Name: "2026_12_23_000300_assistant_views", Run: script(assistantViews)},
	{Name: "2026_12_23_000400_assistant_unmet_requests", Run: script(assistantUnmetRequests)},
	{Name: "2026_12_23_000500_help_news_seen", Run: script(helpNewsSeen)},
	{Name: "2026_12_24_000100_alert_mutes", Run: script(alertMutes)},
	{Name: "2026_12_25_000100_threshold_sets", Run: script(thresholdSets)},
	{Name: "2026_12_25_000200_threshold_permission", Run: script(thresholdPermission)},
	{Name: "2026_12_25_000300_agent_work", Run: script(agentWork)},
	{Name: "2026_12_27_000100_sign_in_applications", Run: script(signInApplications)},
	{Name: "2026_12_27_000200_sign_in_permission", Run: script(signInPermission)},
	{Name: "2026_12_27_000300_sign_in_stopped_by_platform", Run: script(signInStopped)},
	{Name: "2026_12_27_000400_platform_settings", Run: script(platformSettings)},
	{Name: "2026_12_29_000100_entity_icons", Run: script(entityIcons)},
	{Name: "2026_12_29_000200_entity_dashboards", Run: script(entityDashboards)},
	{Name: "2026_12_30_000100_reports", Run: script(reports)},
	{Name: "2026_12_30_000200_report_permissions", Run: script(reportPermissions)},
	{Name: "2026_12_31_000100_report_calculations", Run: script(reportCalculations)},
	{Name: "2026_12_31_000200_product_analytics", Run: script(productAnalytics)},
	{Name: "2026_12_31_000300_assistant_group_views", Run: script(assistantGroupViews)},
	{Name: "2027_01_02_000100_assistant_reports", Run: script(assistantReports)},
	{Name: "2027_01_03_000100_report_answers", Run: script(reportAnswers)},
	{Name: "2027_01_04_000100_report_shares", Run: script(reportShares)},
	{Name: "2027_01_05_000100_report_schedules", Run: script(reportSchedules)},
	{Name: "2027_01_06_000100_report_sending", Run: script(reportSending)},
	{Name: "2027_01_07_000100_connectivity_settings_and_mutes", Run: script(connectivitySettings)},
}

//go:embed 2027_01_07_000100_connectivity_settings_and_mutes.sql
var connectivitySettings string

//go:embed 2027_01_06_000100_report_sending.sql
var reportSending string

//go:embed 2027_01_05_000100_report_schedules.sql
var reportSchedules string

//go:embed 2027_01_04_000100_report_shares.sql
var reportShares string

//go:embed 2027_01_03_000100_report_answers.sql
var reportAnswers string

//go:embed 2027_01_02_000100_assistant_reports.sql
var assistantReports string

//go:embed 2026_12_31_000300_assistant_group_views.sql
var assistantGroupViews string

//go:embed 2026_12_23_000100_assistant_subjects.sql
var assistantSubjects string

//go:embed 2026_12_23_000200_assistant_readings.sql
var assistantReadings string

//go:embed 2026_12_23_000300_assistant_views.sql
var assistantViews string

//go:embed 2026_12_23_000400_assistant_unmet_requests.sql
var assistantUnmetRequests string

//go:embed 2026_12_23_000500_help_news_seen.sql
var helpNewsSeen string

//go:embed 2026_12_24_000100_alert_mutes.sql
var alertMutes string

//go:embed 2026_12_25_000100_threshold_sets.sql
var thresholdSets string

//go:embed 2026_12_25_000200_threshold_permission.sql
var thresholdPermission string

//go:embed 2026_12_25_000300_agent_work.sql
var agentWork string

//go:embed 2026_12_27_000100_sign_in_applications.sql
var signInApplications string

//go:embed 2026_12_27_000200_sign_in_permission.sql
var signInPermission string

//go:embed 2026_12_27_000300_sign_in_stopped_by_platform.sql
var signInStopped string

//go:embed 2026_12_27_000400_platform_settings.sql
var platformSettings string

//go:embed 2026_12_29_000100_entity_icons.sql
var entityIcons string

//go:embed 2026_12_29_000200_entity_dashboards.sql
var entityDashboards string

//go:embed 2026_12_30_000100_reports.sql
var reports string

//go:embed 2026_12_30_000200_report_permissions.sql
var reportPermissions string

//go:embed 2026_12_31_000100_report_calculations.sql
var reportCalculations string

//go:embed 2026_12_31_000200_product_analytics.sql
var productAnalytics string

// script is a migration written in SQL.
func script(statements string) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := db.Exec(ctx, statements)

		return err
	}
}

// Baseline is the last migration baseline.sql holds. A database must have run it before
// any of All.
const Baseline = "2026_12_21_000100_agent_connections_reach"

//go:embed baseline.sql
var baseline string

// Newest is the name of the migration a database must have run for this build.
func Newest() string {
	newest := Baseline
	for _, migration := range All {
		newest = max(newest, migration.Name)
	}

	return newest
}

// Migrate brings the database conn is connected to up to date: an empty one gets the
// baseline, then every migration it has not run follows, then the permissions this build
// names. conn's search path must start with `public`. say is told what is done.
func Migrate(ctx context.Context, conn *db.DB, say func(string)) error {
	ctx = conn.Context(ctx)
	if err := start(ctx, say); err != nil {
		return err
	}
	ran, err := db.Migrator{DB: conn, Migrations: All, Starting: func(name string) { say("migrating " + name) }}.Migrate(ctx)
	if err != nil {
		return err
	}
	if ran == 0 {
		say("no migration was pending")
	}

	return db.Transaction(ctx, writePermissions)
}

// start loads the baseline into an empty database, and refuses one that is older.
func start(ctx context.Context, say func(string)) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		// Two deployments at once: the second waits, then finds the tables.
		if _, err := db.Exec(ctx, "select pg_advisory_xact_lock(hashtext('platform-baseline'))"); err != nil {
			return err
		}
		known, err := db.SelectOne[bool](ctx, "select to_regclass('public.migrations') is not null")
		if err != nil {
			return err
		}
		if known {
			reached, err := db.SelectOne[bool](ctx, "select exists (select 1 from public.migrations where migration = ?)", Baseline)
			if err == nil && !reached {
				err = fmt.Errorf("the database is older than %s, the last migration of the PHP application: deploy the last release that has it first", Baseline)
			}

			return err
		}
		used, err := db.SelectOne[bool](ctx, "select to_regclass('public.users') is not null")
		if err != nil {
			return err
		}
		if used {
			return fmt.Errorf("the database has tables and no record of its migrations: refusing to guess what it holds")
		}

		say("loading the baseline")
		// Asked first, since a role that may not create one is refused even where it exists.
		for _, step := range []struct{ exists, create string }{
			{"select exists (select 1 from pg_extension where extname = 'pg_trgm')", "create extension pg_trgm with schema public"},
			{"select exists (select 1 from pg_namespace where nspname = 'api_go')", "create schema api_go"},
		} {
			exists, err := db.SelectOne[bool](ctx, step.exists)
			if err != nil {
				return err
			}
			if !exists {
				if _, err := db.Exec(ctx, step.create); err != nil {
					return err
				}
			}
		}
		_, err = db.Exec(ctx, baseline)

		return err
	})
}

// guards are the names a permission is kept under: `sanctum` holds the same list as `web`
// because the PHP application's tokens looked there, and roles may still name it.
var guards = []string{"web", "sanctum"}

// writePermissions adds the permissions this build names and the database lacks, and puts
// each in its group.
func writePermissions(ctx context.Context) error {
	for _, permission := range authorization.All {
		for _, guard := range guards {
			if _, err := db.Exec(ctx, `insert into public.permissions (name, guard_name, "group", created_at, updated_at) values (?, ?, ?, date_trunc('second', now() at time zone 'UTC'), date_trunc('second', now() at time zone 'UTC'))
				on conflict (name, guard_name) do update set "group" = excluded."group", updated_at = excluded.updated_at
				where permissions."group" is distinct from excluded."group"`, permission.Name, guard, permission.Group); err != nil {
				return err
			}
		}
	}

	return nil
}

// Names are the baseline's last migration and every one since, in the order they run.
func Names() []string {
	names := []string{Baseline}
	for _, migration := range All {
		names = append(names, migration.Name)
	}
	slices.Sort(names)

	return names
}
