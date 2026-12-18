<?php

declare(strict_types=1);

namespace Tests\Feature\Contract;

use App\Support\Contract\ContractException;
use App\Support\Contract\ContractExporter;
use App\Support\Contract\ContractFiles;
use App\Support\Contract\ContractJson;
use App\Support\Contract\ContractRoutes;
use App\Support\Contract\UnlistedRoutes;
use Illuminate\Routing\Router;
use Illuminate\Support\Facades\Process;
use Tests\TestCase;

/**
 * Gate G1's export (specs/001-openapi-contract/contracts/ci-gate.md).
 */
final class ExportContractTest extends TestCase
{
    use UsesContractCopy;

    /**
     * Separate processes, as in CI: Scramble caches its analysis for the life of a process.
     */
    public function test_two_exports_are_byte_identical_and_describe_only_public_routes(): void
    {
        $copy = $this->useContractCopy();
        $first = $this->exportInChildProcess($copy);
        $second = $this->exportInChildProcess($copy);

        $this->assertSame($first, $second);
        $paths = array_keys(ContractJson::decode($first)['paths']);
        $this->assertNotEmpty($paths);
        $this->assertSame([], array_values(array_filter($paths, static fn (string $path): bool => str_contains($path, '/internal/'))));
        $this->assertSame([], array_values(array_filter($paths, static fn (string $path): bool => ! preg_match('#^/(v1|integration/v1)/#', $path))));
    }

    public function test_a_supplement_key_that_matches_no_operation_fails_the_export(): void
    {
        $copy = $this->useContractCopy();
        file_put_contents($copy.'/supplements/zz-invented.yaml', <<<'YAML'
            operations:
              GET /v1/organizations/{organization}/invented:
                summary: An operation no route serves
            YAML);

        $this->expectException(ContractException::class);
        $this->expectExceptionMessage('"GET /v1/organizations/{organization}/invented" matches no generated operation');

        app(ContractExporter::class)->export();
    }

    public function test_a_go_operation_is_added_whole_and_marked_for_the_go_build(): void
    {
        $copy = $this->useContractCopy();
        file_put_contents($copy.'/supplements/zz-go.yaml', <<<'YAML'
            go_operations:
              GET /v1/organizations/{organization}/only-in-go:
                operationId: onlyInGo.show
                tags: [Agents]
                parameters:
                  - name: organization
                    in: path
                    required: true
                    schema: { type: string, format: uuid }
                responses:
                  '200':
                    description: An operation only the Go build serves.
                    content:
                      application/json:
                        schema: { type: object, properties: { ok: { type: boolean } }, required: [ok], additionalProperties: false }
                  '401': { $ref: '#/components/responses/Unauthenticated' }
                security: [{ session: [] }]
                x-audience: organization
                x-organization-scoped: true
            YAML);

        $operation = app(ContractExporter::class)->export()['paths']['/v1/organizations/{organization}/only-in-go']['get'];

        $this->assertSame('onlyInGo.show', $operation['operationId']);
        $this->assertSame('go', $operation['x-build']);
    }

    public function test_a_go_operation_cannot_stand_over_one_the_php_application_serves(): void
    {
        $copy = $this->useContractCopy();
        file_put_contents($copy.'/supplements/zz-go-twice.yaml', <<<'YAML'
            go_operations:
              GET /v1/me/agent-connections:
                operationId: agentConnections.again
                tags: [Agents]
                responses:
                  '200': { description: Twice. }
                security: [{ session: [] }]
                x-audience: organization
            YAML);

        $this->expectException(ContractException::class);
        $this->expectExceptionMessage('"GET /v1/me/agent-connections" is already an operation; go_operations adds only operations the PHP application does not serve.');

        app(ContractExporter::class)->export();
    }

    public function test_a_supplement_cannot_replace_an_inferred_request_body(): void
    {
        $copy = $this->useContractCopy();
        file_put_contents($copy.'/supplements/zz-body.yaml', <<<'YAML'
            operations:
              POST /integration/v1/organizations/{organization}/location-map/query:
                requestBody:
                  content:
                    application/json:
                      schema:
                        type: object
            YAML);

        $this->expectException(ContractException::class);
        $this->expectExceptionMessage('already has a request body inferred from its validation rules');

        app(ContractExporter::class)->export();
    }

    public function test_a_supplement_removes_an_inferred_status_with_null(): void
    {
        $copy = $this->useContractCopy();
        file_put_contents($copy.'/supplements/zz-status.yaml', <<<'YAML'
            operations:
              GET /v1/me:
                responses:
                  '401': null
            YAML);

        $responses = app(ContractExporter::class)->export()['paths']['/v1/me']['get']['responses'];

        $this->assertArrayNotHasKey('401', $responses);
        $this->assertArrayHasKey('200', $responses);
    }

    public function test_check_mode_names_an_operation_edited_by_hand(): void
    {
        $copy = $this->useContractCopy();
        $document = ContractJson::decode((string) file_get_contents($copy.'/openapi.json'));
        $document['paths']['/v1/me']['get']['summary'] = 'Edited by hand';
        file_put_contents($copy.'/openapi.json', ContractJson::encode($document));

        $this->artisan('contract:export', ['--check' => true])
            ->expectsOutputToContain('contract G1: GET /v1/me: changed')
            ->assertExitCode(1);
    }

    /**
     * Spec 041: with the document, the list of everything the application answers.
     */
    public function test_the_unlisted_routes_are_every_route_outside_the_contract(): void
    {
        $export = UnlistedRoutes::export();

        $this->assertSame([], ContractFiles::validate(ContractJson::decodeObjects(UnlistedRoutes::encode()), 'unlisted-routes.schema.json'));
        $paths = array_column($export['routes'], 'path');
        $this->assertSame([], array_values(array_filter($paths, static fn (string $path): bool => (bool) preg_match('#^/api/(v1|integration/v1)(/|$)#', $path))));
        $routes = array_column($export['routes'], null, 'id');
        $this->assertSame(['GET'], $routes['sanctum.csrf-cookie']['methods']);
        $this->assertSame('/sanctum/csrf-cookie', $routes['sanctum.csrf-cookie']['path']);
        $this->assertContains('web', $routes['sanctum.csrf-cookie']['middleware']);
        $this->assertArrayHasKey('GET /health/build', $routes);
        $this->assertArrayHasKey('POST /api/internal/devices/events', $routes);

        $served = array_filter(app(Router::class)->getRoutes()->getRoutes(), static fn ($route): bool => ! UnlistedRoutes::development($route));
        $inContract = count(array_filter($served, ContractRoutes::inScope(...)));
        $this->assertCount(count($served) - $inContract, $export['routes']);
    }

    /**
     * Laravel Boost adds its browser log receiver only on a developer's machine, and
     * the list must be the same there as in CI.
     */
    public function test_a_development_tool_route_is_left_out_of_the_unlisted_routes(): void
    {
        $before = UnlistedRoutes::encode();

        app(Router::class)->post('_boost/browser-logs', static fn (): string => '')->name('boost.browser-logs');

        $this->assertSame($before, UnlistedRoutes::encode());
    }

    public function test_the_committed_unlisted_routes_are_a_fresh_export(): void
    {
        $this->assertSame(
            UnlistedRoutes::encode(),
            (string) file_get_contents(ContractFiles::unlistedRoutes()),
            'run php artisan contract:export and commit contracts/openapi/unlisted-routes.json',
        );
    }

    public function test_check_mode_names_an_unlisted_route_edited_by_hand(): void
    {
        $copy = $this->useContractCopy();
        $document = ContractJson::decode((string) file_get_contents($copy.'/unlisted-routes.json'));
        $document['routes'] = array_values(array_filter($document['routes'], static fn (array $route): bool => $route['id'] !== 'sanctum.csrf-cookie'));
        file_put_contents($copy.'/unlisted-routes.json', ContractJson::encode($document));

        $this->artisan('contract:export', ['--check' => true])
            ->expectsOutputToContain('contract G1: unlisted route sanctum.csrf-cookie: added')
            ->assertExitCode(1);
    }

    private function exportInChildProcess(string $copy): string
    {
        unlink($copy.'/openapi.json');
        Process::path(base_path())
            ->env(['IOT_CONTRACTS_PATH' => dirname($copy)])
            ->timeout(300)
            ->run([PHP_BINARY, 'artisan', 'contract:export'])
            ->throw();

        return (string) file_get_contents($copy.'/openapi.json');
    }

    public function test_scramble_documentation_routes_are_not_registered(): void
    {
        $uris = array_map(static fn ($route): string => $route->uri(), app(Router::class)->getRoutes()->getRoutes());

        $this->assertNotContains('docs/api', $uris);
        $this->assertNotContains('docs/api.json', $uris);
        $this->assertSame([], array_values(array_filter($uris, static fn (string $uri): bool => str_starts_with($uri, '_scramble'))));
        $this->get('/docs/api')->assertNotFound();
    }
}
