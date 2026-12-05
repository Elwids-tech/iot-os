<?php

declare(strict_types=1);

namespace Tests\Feature\Support\Build;

use App\Support\Build\ApiBuild;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\Support\AssertsContracts;
use Tests\TestCase;

/**
 * `GET /health/build` and the API's health probes (spec 041, US1, SC-010): the contract
 * `api.build.v1`, and the 503 a PHP API gives on a database the Go application owns.
 */
final class BuildInformationTest extends TestCase
{
    use AssertsContracts, RefreshDatabase;

    public function test_the_php_application_reports_itself_as_the_owner(): void
    {
        $response = $this->getJson('/health/build')->assertOk()->assertHeader('Cache-Control', 'no-store, private');

        $this->assertProduced('api.build.v1', $response->json());
        $response->assertJsonPath('implementation', 'php')->assertJsonPath('owner', 'php');
        $this->assertSame($response->json('operations.total'), $response->json('operations.open'), 'the PHP application serves every operation');
        $this->assertGreaterThan(500, $response->json('operations.total'));
        $this->assertSame('sha256:'.hash_file('sha256', base_path('../../contracts/openapi/openapi.json')), $response->json('contract'));
    }

    public function test_a_probe_starts_no_session(): void
    {
        $response = $this->get('/health/build')->assertOk();

        $this->assertSame([], $response->headers->getCookies(), 'a probe is no visit: it sets no cookies');
    }

    public function test_it_names_the_newest_migration_as_the_schema(): void
    {
        $newest = DB::table('migrations')->orderByDesc('migration')->value('migration');

        $this->getJson('/health/build')->assertJsonPath('schema', $newest);
        $this->assertSame($newest, app(ApiBuild::class)->schema());
    }

    public function test_it_needs_no_sign_in_and_names_no_operation(): void
    {
        $body = $this->getJson('/health/build')->assertOk()->json();

        $this->assertSame(['contract', 'implementation', 'operations', 'owner', 'schema'], collect($body)->keys()->sort()->values()->all());
    }

    public function test_on_a_database_the_go_application_owns_it_answers_503_and_still_conforms(): void
    {
        DB::table('api_build')->update(['implementation' => 'go', 'previous' => 'php']);

        $response = $this->getJson('/health/build')->assertStatus(503);

        $this->assertProduced('api.build.v1', $response->json());
        $response->assertJsonPath('implementation', 'php')->assertJsonPath('owner', 'go');
    }

    public function test_the_health_probes_fail_on_a_database_the_go_application_owns(): void
    {
        config(['deployment.ops_enabled' => true]);
        Http::fake(['*/health/ready' => Http::response(['ok' => true])]);
        $this->get('/up')->assertOk();
        $this->getJson('/health/ready')->assertOk();

        DB::table('api_build')->update(['implementation' => 'go']);

        $this->get('/up')->assertStatus(500);
        $this->getJson('/health/ready')->assertStatus(503)->assertExactJson(['ok' => false]);
    }

    public function test_a_passing_probe_records_that_the_api_is_running(): void
    {
        $this->get('/up')->assertOk();

        $row = DB::table('operation_heartbeats')->where('name', 'like', 'build:php:api@%')->first();
        $this->assertNotNull($row);
        $this->assertEqualsWithDelta(time(), $row->seen_at, 5);
    }

    public function test_a_database_without_the_claim_table_belongs_to_php(): void
    {
        DB::statement('DROP TABLE api_build');

        $this->assertSame('php', app(ApiBuild::class)->owner());
        $this->getJson('/health/build')->assertOk()->assertJsonPath('owner', 'php');
    }
}
