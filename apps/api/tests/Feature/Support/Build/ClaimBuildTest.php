<?php

declare(strict_types=1);

namespace Tests\Feature\Support\Build;

use App\Support\Build\ApiBuild;
use App\Support\Build\BuildGuard;
use App\Support\Build\Claim;
use Illuminate\Console\Events\CommandStarting;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Queue\Events\Looping;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Input\ArrayInput;
use Symfony\Component\Console\Output\NullOutput;
use Tests\TestCase;

/**
 * `php artisan api:claim` and the process guard (spec 041, FR-005, FR-017, SC-010): one
 * test per row of specs/041-laravel-go-api/contracts/build.md.
 *
 * The Go application's queue and sessions live in the schema `api_go`, which exists
 * only on PostgreSQL; those cases are skipped on SQLite.
 */
final class ClaimBuildTest extends TestCase
{
    use RefreshDatabase;

    /** @var list<string> */
    private array $stopped = [];

    protected function setUp(): void
    {
        parent::setUp();
        BuildGuard::stopUsing(function (string $line): void {
            $this->stopped[] = $line;
        });
    }

    protected function tearDown(): void
    {
        BuildGuard::stopUsing(null);
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('DROP TABLE IF EXISTS api_go.jobs');
            DB::statement('DROP TABLE IF EXISTS api_go.sessions');
        }
        parent::tearDown();
    }

    public function test_the_database_starts_as_phps(): void
    {
        $row = DB::table('api_build')->get();

        $this->assertCount(1, $row);
        $this->assertSame('php', $row[0]->implementation);
        $this->assertNull($row[0]->previous);
    }

    public function test_claiming_what_is_already_owned_changes_nothing(): void
    {
        $before = DB::table('api_build')->first();

        $this->artisan('api:claim')->expectsOutputToContain('already claimed by php')->assertSuccessful();

        $this->assertEquals($before, DB::table('api_build')->first());
    }

    public function test_a_claim_names_the_previous_owner_and_records_who_claimed(): void
    {
        $this->ownedByGo();

        $this->artisan('api:claim', ['--by' => 'taskw'])
            ->expectsOutputToContain('claimed by php; the previous owner was go')->assertSuccessful();

        $row = DB::table('api_build')->first();
        $this->assertSame(['php', 'go', 'taskw'], [$row->implementation, $row->previous, $row->claimed_by]);
        $this->assertEqualsWithDelta(time(), strtotime((string) $row->claimed_at), 5);
    }

    public function test_a_claim_is_refused_while_the_other_application_is_running(): void
    {
        $this->ownedByGo();
        DB::table('operation_heartbeats')->insert(['name' => 'build:go:api@go-api-1', 'seen_at' => time() - 4]);

        $this->artisan('api:claim')
            ->expectsOutputToContain('go:api@go-api-1')
            ->expectsOutputToContain('go is still running on this database')
            ->assertFailed();

        $this->assertSame('go', DB::table('api_build')->value('implementation'));
    }

    public function test_a_process_last_seen_long_ago_does_not_block_a_claim(): void
    {
        $this->ownedByGo();
        DB::table('operation_heartbeats')->insert(['name' => 'build:go:api@go-api-1', 'seen_at' => time() - ApiBuild::FRESH_SECONDS - 5]);
        // The PHP application's own heartbeats never count against it.
        DB::table('operation_heartbeats')->insert(['name' => 'build:php:queue:work@php-worker-1', 'seen_at' => time()]);

        $this->artisan('api:claim')->assertSuccessful();

        $this->assertSame('php', DB::table('api_build')->value('implementation'));
    }

    public function test_a_claim_is_refused_while_the_other_application_has_queued_work(): void
    {
        $this->ownedByGo();
        $this->goTables(jobs: ['default', 'default', 'alerts']);

        $this->artisan('api:claim')
            ->expectsOutputToContain('alerts queue: 1 job')
            ->expectsOutputToContain('default queue: 2 jobs')
            ->expectsOutputToContain('go has unfinished queued work')
            ->assertFailed();

        $this->assertSame('go', DB::table('api_build')->value('implementation'));
        $this->assertSame(3, DB::table('api_go.jobs')->count());
    }

    public function test_clear_discards_the_other_applications_queued_work_after_listing_it(): void
    {
        $this->ownedByGo();
        $this->goTables(jobs: ['default', 'default']);
        DB::table('jobs')->insert(['queue' => 'default', 'payload' => '{}', 'attempts' => 0, 'available_at' => time(), 'created_at' => time()]);

        $this->artisan('api:claim', ['--clear' => true])
            ->expectsOutputToContain('default queue: 2 jobs')
            ->expectsOutputToContain('discarded the queued work above')
            ->assertSuccessful();

        $this->assertSame('php', DB::table('api_build')->value('implementation'));
        $this->assertSame(0, DB::table('api_go.jobs')->count());
        $this->assertSame(1, DB::table('jobs')->count(), 'the PHP queue is not touched');
    }

    public function test_clear_does_not_override_a_running_process(): void
    {
        $this->ownedByGo();
        DB::table('operation_heartbeats')->insert(['name' => 'build:go:worker@go-worker-1', 'seen_at' => time()]);

        $this->artisan('api:claim', ['--clear' => true])->assertFailed();

        $this->assertSame('go', DB::table('api_build')->value('implementation'));
    }

    public function test_a_successful_claim_signs_out_the_other_applications_people(): void
    {
        $this->ownedByGo();
        $this->goTables(sessions: 2);

        $this->artisan('api:claim')->assertSuccessful();

        $this->assertSame(0, DB::table('api_go.sessions')->count());
    }

    public function test_status_prints_the_row_and_changes_nothing(): void
    {
        $this->ownedByGo();
        DB::table('operation_heartbeats')->insert(['name' => 'build:go:api@go-api-1', 'seen_at' => time()]);
        $before = DB::table('api_build')->first();

        $this->artisan('api:claim', ['--status' => true])
            ->expectsOutputToContain('owner: go')
            ->expectsOutputToContain('this application: php')
            ->expectsOutputToContain('running: go:api@go-api-1')
            ->assertSuccessful();

        $this->assertEquals($before, DB::table('api_build')->first());
    }

    public function test_the_claim_reports_each_outcome(): void
    {
        $build = app(ApiBuild::class);
        $this->assertSame(Claim::ALREADY, $build->claim()->outcome);

        $this->ownedByGo();
        $claim = $build->claim(by: 'test');
        $this->assertSame([Claim::CLAIMED, 'go', true], [$claim->outcome, $claim->previous, $claim->succeeded()]);
    }

    /** SC-010: a guarded command of the PHP application does not start on the Go application's database. */
    public function test_a_guarded_command_stops_when_the_other_application_owns_the_database(): void
    {
        foreach (BuildGuard::COMMANDS as $command) {
            $this->stopped = [];
            $this->starting($command);
            $this->assertSame([], $this->stopped, "{$command} runs on its own database");
        }

        $this->ownedByGo();

        foreach (BuildGuard::COMMANDS as $command) {
            $this->stopped = [];
            $this->starting($command);
            $this->assertSame(['this database is claimed by go; run api:claim to change it'], $this->stopped, $command);
        }
    }

    public function test_other_commands_run_on_any_database(): void
    {
        $this->ownedByGo();

        foreach (['migrate', 'api:claim', 'tinker', 'contract:export'] as $command) {
            $this->starting($command);
        }

        $this->assertSame([], $this->stopped);
    }

    public function test_a_starting_command_records_that_it_is_running(): void
    {
        $this->starting('queue:work');
        $this->starting('serve');

        $names = DB::table('operation_heartbeats')->where('name', 'like', 'build:php:%')->pluck('name')
            ->map(static fn (string $name): string => explode('@', $name)[0])->sort()->values()->all();
        $this->assertSame(['build:php:api', 'build:php:queue:work'], $names);
    }

    public function test_a_starting_command_forgets_processes_not_seen_for_a_day(): void
    {
        DB::table('operation_heartbeats')->insert([
            ['name' => 'build:php:queue:work@gone', 'seen_at' => time() - 90000],
            ['name' => 'build:go:api@gone', 'seen_at' => time() - 90000],
            ['name' => 'build:php:queue:work@recent', 'seen_at' => time() - 3600],
            ['name' => 'scheduler', 'seen_at' => time() - 90000],
        ]);

        $this->starting('queue:work');

        $left = DB::table('operation_heartbeats')->where('name', 'not like', 'build:php:queue:work@'.gethostname())->orderBy('name')->pluck('name')->all();
        $this->assertSame(['build:php:queue:work@recent', 'scheduler'], $left);
    }

    /** Workers are checked on each loop, at most every few seconds. */
    public function test_a_queue_worker_stops_on_its_next_loop_after_the_database_changes_hands(): void
    {
        event(new Looping('database', 'default'));
        $this->assertSame([], $this->stopped);

        $this->ownedByGo();
        event(new Looping('database', 'default'));
        $this->assertSame([], $this->stopped, 'the claim is read again only after a few seconds');

        $this->travel(6)->seconds();
        BuildGuard::stopUsing(function (string $line): void {
            $this->stopped[] = $line;
        });
        event(new Looping('database', 'default'));
        $this->assertSame(['this database is claimed by go; run api:claim to change it'], $this->stopped);
    }

    public function test_the_long_running_commands_check_on_each_loop(): void
    {
        $this->ownedByGo();

        $this->artisan('automation:work', ['--once' => true]);
        $this->assertNotSame([], $this->stopped, 'automation:work');

        $this->stopped = [];
        BuildGuard::stopUsing(function (string $line): void {
            $this->stopped[] = $line;
        });
        $this->artisan('integrations:webhooks-work', ['--once' => true]);
        $this->assertNotSame([], $this->stopped, 'integrations:webhooks-work');
    }

    public function test_a_database_that_cannot_be_read_does_not_stop_a_process(): void
    {
        $this->ownedByGo();
        $this->app->bind(ApiBuild::class, static fn () => throw new \RuntimeException('connection refused'));

        $this->starting('queue:work');
        $this->assertNull(BuildGuard::probe());

        $this->assertSame([], $this->stopped);
    }

    private function ownedByGo(): void
    {
        DB::table('api_build')->update(['implementation' => 'go', 'previous' => 'php', 'claimed_at' => now()]);
    }

    private function starting(string $command): void
    {
        event(new CommandStarting($command, new ArrayInput([]), new NullOutput));
    }

    /**
     * The Go application's own tables, as its migrations would create them.
     *
     * @param  list<string>  $jobs  one queued job per queue name
     */
    private function goTables(array $jobs = [], int $sessions = 0): void
    {
        if (DB::getDriverName() !== 'pgsql') {
            $this->markTestSkipped('The schema api_go exists only on PostgreSQL.');
        }
        DB::statement('CREATE TABLE IF NOT EXISTS api_go.jobs (id bigserial PRIMARY KEY, queue text NOT NULL, payload text NOT NULL)');
        DB::statement('CREATE TABLE IF NOT EXISTS api_go.sessions (id text PRIMARY KEY, payload text NOT NULL)');
        foreach ($jobs as $queue) {
            DB::table('api_go.jobs')->insert(['queue' => $queue, 'payload' => '{}']);
        }
        for ($index = 0; $index < $sessions; $index++) {
            DB::table('api_go.sessions')->insert(['id' => "session-{$index}", 'payload' => '']);
        }
    }
}
