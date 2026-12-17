<?php

declare(strict_types=1);

namespace Tests\Feature\Console;

use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * A checkpoint restored under either build of the API must not run the jobs it was
 * holding (spec 041): the Go build keeps its queue in `api_go.jobs`, which exists only
 * once a Go build has migrated.
 */
final class QuarantineRestoreTest extends TestCase
{
    use RefreshDatabase;

    protected function setUp(): void
    {
        parent::setUp();
        config(['deployment.recovery_mode' => true]);
        // The command also quarantines the runtime's commands; the API test database has no runtime schema.
        DB::statement('create schema if not exists device_runtime');
        DB::statement('create table if not exists device_runtime.commands (status text, expires_at timestamptz, diagnostic text)');
    }

    public function test_the_go_builds_queued_delayed_and_reserved_jobs_are_cleared(): void
    {
        // As the Go build's migration (queue.CreateTables) makes it.
        DB::statement('create table api_go.jobs (id bigserial primary key, queue varchar(255) not null, payload text not null,
            attempts integer not null default 0, reserved_at timestamp null, available_at timestamp not null, created_at timestamp not null)');
        DB::table('api_go.jobs')->insert([
            ['queue' => 'default', 'payload' => '{"job":"ChargeInvoice"}', 'reserved_at' => null, 'available_at' => now(), 'created_at' => now()],
            ['queue' => 'mail', 'payload' => '{"job":"DeliverAlertEmail"}', 'reserved_at' => null, 'available_at' => now()->addHour(), 'created_at' => now()],
            ['queue' => 'default', 'payload' => '{"job":"DeployAdapter"}', 'reserved_at' => now(), 'available_at' => now(), 'created_at' => now()],
        ]);
        DB::table('jobs')->insert(['queue' => 'default', 'payload' => '{}', 'attempts' => 0, 'available_at' => 0, 'created_at' => 0]);

        $this->artisan('deployment:quarantine-restore')->assertSuccessful();

        $this->assertSame(0, DB::table('api_go.jobs')->count());
        $this->assertSame(0, DB::table('jobs')->count());
    }

    public function test_a_database_no_go_build_has_migrated_is_still_quarantined(): void
    {
        $this->assertNull(DB::selectOne("select to_regclass('api_go.jobs') as jobs")->jobs);
        DB::table('jobs')->insert(['queue' => 'default', 'payload' => '{}', 'attempts' => 0, 'available_at' => 0, 'created_at' => 0]);

        $this->artisan('deployment:quarantine-restore')
            ->expectsOutput('Restored commands and queued notifications suppressed; webhooks disabled. Review before resuming.')
            ->assertSuccessful();

        $this->assertSame(0, DB::table('jobs')->count());
    }
}
