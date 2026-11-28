<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Assistant;

use App\Domain\Assistant\Models\AssistantConversation;
use App\Domain\Assistant\Models\AssistantRun;
use App\Domain\Assistant\Tools\OnboardingTools;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterOperation;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Database\Seeders\DatabaseSeeder;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request as ClientRequest;
use Illuminate\JsonSchema\JsonSchemaTypeFactory;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Laravel\Ai\Tools\Request;
use Tests\TestCase;

/**
 * The onboarding assistant's OPC UA tools (spec 038 US5 scenario 6, FR-044, T082): it
 * browses, reads and proposes point maps with the person's permissions, sees no secrets,
 * and cannot accept a certificate, deploy or activate.
 */
final class OpcuaAssistantToolsTest extends TestCase
{
    use RefreshDatabase;

    private const NS = 'urn:example:bms:example-tower';

    private Organization $organization;

    private string $prefix;

    /** @var list<array{path: string, body: array}> */
    private array $manager = [];

    protected function setUp(): void
    {
        parent::setUp();
        $this->seed(DatabaseSeeder::class);
        $this->organization = Organization::where('slug', 'acme-manufacturing')->firstOrFail();
        $this->actingAs(User::where('is_super_admin', true)->firstOrFail(), 'sanctum');
        $this->prefix = '/api/v1/organizations/'.$this->organization->uuid;
        config(['adapters.enabled' => true, 'adapters.manager_url' => 'http://adapter-manager.test', 'adapters.manager_token' => str_repeat('m', 64)]);
        Http::fake(function (ClientRequest $request) {
            $path = parse_url($request->url(), PHP_URL_PATH);
            $this->manager[] = ['path' => $path, 'body' => $request->data()];

            return Http::response(match ($path) {
                '/opcua/browse' => ['items' => array_map(fn ($i) => ['node' => 'nsu='.self::NS.";s=M-{$i}", 'name' => "Meter {$i}", 'class' => 'Object'], range(1, 3)), 'cursor' => null],
                '/opcua/search' => ['matches' => [['node' => 'nsu='.self::NS.';s=L03-EM-1', 'path' => ['Example Tower', 'L03', 'L03-EM-1']]], 'visited' => 40, 'truncated' => false],
                '/opcua/read' => ['points' => [['node' => 'nsu='.self::NS.';s=L03-EM-1.active_energy', 'value' => 1520.5, 'unit' => 'kWh', 'quality' => 'good']]],
                default => ['error' => 'unknown'],
            });
        });
        Queue::fake();
    }

    private function connection(): AdapterConnection
    {
        $uuid = $this->postJson("{$this->prefix}/adapter-connections", ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840', 'security_policy' => 'Basic256Sha256',
            'security_mode' => 'SignAndEncrypt', 'identity' => 'username', 'username' => 'operator', 'password' => 'placeholder-site-password'])->assertCreated()->json('data.uuid');

        return AdapterConnection::where('uuid', $uuid)->firstOrFail();
    }

    private function startRun(): AssistantRun
    {
        $conversation = AssistantConversation::findOrFail($this->postJson($this->prefix.'/assistant/conversations', ['scope' => 'onboarding'])->assertCreated()->json('data.id'));

        return $conversation->runs()->create(['request_id' => (string) Str::uuid(), 'status' => 'running']);
    }

    private function act(AssistantRun $run, string $action, array $args = []): array
    {
        return json_decode((string) (new OnboardingTools($run))->handle(new Request(['action' => $action, 'arguments_json' => json_encode($args)])), true);
    }

    private function map(): array
    {
        return ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300,
            'readings' => [['key' => 'active_energy', 'name' => 'Active energy', 'data_type' => 'number', 'unit' => 'kWh', 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]],
                'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => 'active_energy']]]]],
            'equipment' => [['source_id' => 'Example Tower/L03/L03-EM-1', 'display_name' => 'Level 3 meter', 'address' => ['namespace_uri' => self::NS,
                'path' => [['namespace_uri' => self::NS, 'name' => 'Example Tower'], ['namespace_uri' => self::NS, 'name' => 'L03'], ['namespace_uri' => self::NS, 'name' => 'L03-EM-1']]]]]];
    }

    public function test_it_browses_and_reads_through_a_connection_without_seeing_secrets(): void
    {
        $connection = $this->connection();
        $run = $this->startRun();
        $listed = $this->act($run, 'opcua_browse');
        $this->assertSame([$connection->uuid], array_column($listed['connections'], 'uuid'));
        $this->assertStringNotContainsString('placeholder-site-password', json_encode($listed));

        $children = $this->act($run, 'opcua_browse', ['connection_uuid' => $connection->uuid, 'parent' => 'nsu='.self::NS.';s=Example Tower']);
        $this->assertCount(3, $children['items']);
        $this->assertSame(['node_id' => 's=Example Tower', 'namespace_uri' => self::NS], collect($this->manager)->last()['body']['parent']);
        $found = $this->act($run, 'opcua_browse', ['connection_uuid' => $connection->uuid, 'search' => 'EM-1']);
        $this->assertSame('/opcua/search', collect($this->manager)->last()['path']);
        $this->assertCount(1, $found['matches']);
        $read = $this->act($run, 'opcua_read', ['connection_uuid' => $connection->uuid, 'nodes' => ['nsu='.self::NS.';s=L03-EM-1.active_energy']]);
        $this->assertSame(1520.5, $read['points'][0]['value']);
        $this->assertStringNotContainsString('placeholder-site-password', json_encode([$children, $found, $read]));

        // Another organization's connection is not there.
        $other = Organization::whereKeyNot($this->organization->id)->firstOrFail();
        $foreign = $connection->replicate(['uuid'])->fill(['uuid' => (string) Str::uuid(), 'organization_id' => $other->id]);
        $foreign->save();
        $this->assertSame('The onboarding action did not complete.', $this->act($run, 'opcua_browse', ['connection_uuid' => $foreign->uuid])['error']);
    }

    public function test_a_point_map_is_only_proposed_and_the_person_applies_deploys_and_activates(): void
    {
        $connection = $this->connection();
        $artifact = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Electricity meter', 'readings' => [['key' => 'active_energy', 'name' => 'Active energy', 'data_type' => 'number', 'unit' => 'kWh']]])->assertOk()->json('data.artifact_uuid');
        $run = $this->startRun();
        $proposal = $this->act($run, 'propose_point_map', ['mode' => 'create', 'name' => 'Electricity meters', 'artifact_uuid' => $artifact, 'connection_uuid' => $connection->uuid, 'summary' => 'Collect the floor meters', 'point_map' => $this->map()]);
        $this->assertSame(1, $proposal['points']);
        $this->assertSame('create', $proposal['kind']);
        $this->assertSame(0, DeviceAdapter::where('organization_id', $this->organization->id)->where('name', 'Electricity meters')->count());

        // The person decides once the run has finished.
        $run->update(['status' => 'completed']);
        $applied = $this->postJson($this->prefix.'/assistant/conversations/'.$run->conversation_id.'/adapter-proposals/'.$proposal['uuid'].'/decision',
            ['action' => 'apply', 'content_hash' => $proposal['content_hash'], 'request_id' => (string) Str::uuid()])->assertOk()->json('data');
        $adapter = DeviceAdapter::where('uuid', $applied['adapter']['uuid'])->firstOrFail();
        // A saved draft, not a deployment.
        $this->assertSame(['opcua', '', null], [$adapter->source['type'], $adapter->code, $adapter->applied_revision_uuid]);
        $this->assertSame(0, AdapterOperation::where('device_adapter_id', $adapter->id)->count());
        $this->assertNotContains('/deploy', array_column($this->manager, 'path'));

        // A map naming a reading the device type lacks is refused before anyone sees it.
        $run = $this->startRun();
        $wrong = $this->map();
        $wrong['readings'][0]['key'] = 'reactive_energy';
        $this->assertSame('The onboarding action did not complete.', $this->act($run, 'propose_point_map', ['mode' => 'create', 'name' => 'More meters', 'artifact_uuid' => $artifact, 'connection_uuid' => $connection->uuid, 'summary' => 'x', 'point_map' => $wrong])['error']);
    }

    public function test_it_has_no_way_to_accept_a_certificate_deploy_or_activate(): void
    {
        $connection = $this->connection();
        $connection->update(['pending_server_certificate' => ['subject' => 'CN=BMS', 'fingerprint' => str_repeat('cd', 32), 'valid_from' => null, 'valid_to' => null, 'application_uri' => self::NS]]);
        $run = $this->startRun();
        $actions = (new OnboardingTools($run))->schema(new JsonSchemaTypeFactory)['action']->toArray()['enum'];
        foreach ($actions as $action) {
            $this->assertDoesNotMatchRegularExpression('/accept|trust|deploy|activate|certificate|secret|password/i', $action);
        }
        foreach (['accept_certificate', 'deploy', 'activate'] as $action) {
            $this->assertSame('The onboarding action did not complete.', $this->act($run, $action, ['connection_uuid' => $connection->uuid, 'fingerprint' => str_repeat('cd', 32)])['error']);
        }
        $this->assertSame(str_repeat('cd', 32), $connection->fresh()->pending_server_certificate['fingerprint']);
        $this->assertNull($connection->fresh()->server_certificate);
    }
}
