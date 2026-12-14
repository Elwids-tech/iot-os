<?php

declare(strict_types=1);

namespace Tests\Feature\Support\Build;

use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Tests\TestCase;

/**
 * The migration that creates `api_build` and the schema `api_go` (spec 041) runs on a
 * release database, where the application role has no CREATE on the database and the
 * release tooling creates `api_go` as the superuser first (tooling/release/manage.py).
 */
final class ApiBuildMigrationTest extends TestCase
{
    use RefreshDatabase;

    public function test_it_leaves_an_existing_api_go_schema_to_a_role_that_may_not_create_schemas(): void
    {
        if (DB::getDriverName() !== 'pgsql') {
            $this->markTestSkipped('Schemas and roles are PostgreSQL\'s.');
        }
        $migration = require database_path('migrations/2026_12_18_000100_create_api_build.php');
        Schema::drop('api_build');
        $this->assertNotNull(DB::selectOne("SELECT 1 FROM pg_namespace WHERE nspname = 'api_go'"));

        // A release's iot_api: tables in public, no CREATE on the database. The role and
        // its rights are rolled back with the test's transaction.
        DB::statement('CREATE ROLE api_build_migration_release NOLOGIN');
        DB::statement('GRANT USAGE, CREATE ON SCHEMA public TO api_build_migration_release');
        DB::statement('SET LOCAL ROLE api_build_migration_release');
        $this->assertFalse((bool) DB::selectOne('SELECT has_database_privilege(current_database(), \'CREATE\') AS allowed')->allowed);

        $migration->up();

        DB::statement('RESET ROLE');
        $this->assertSame('php', DB::table('api_build')->value('implementation'));
    }
}
