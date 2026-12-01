<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\DeviceAdapters;

use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterRevision;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Database\Seeders\DatabaseSeeder;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request as ClientRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Tests\TestCase;

/** Point maps on OPC UA data sources (spec 038 PR 4, US3). */
final class PointMapTest extends TestCase
{
    use RefreshDatabase;

    private const NS = 'urn:example:bms:example-tower';

    private Organization $organization;

    private string $prefix;

    /** @var list<array{path: string, body: array}> */
    private array $manager = [];

    /** @var array<string, array> */
    private array $answers = [];

    protected function setUp(): void
    {
        parent::setUp();
        $this->seed(DatabaseSeeder::class);
        $this->organization = Organization::where('slug', 'acme-manufacturing')->firstOrFail();
        $this->actingAs(User::where('is_super_admin', true)->firstOrFail(), 'sanctum');
        $this->prefix = '/api/v1/organizations/'.$this->organization->uuid;
        config(['adapters.enabled' => true, 'adapters.manager_url' => 'http://adapter-manager.test', 'adapters.manager_token' => str_repeat('m', 64)]);
        $row = fn ($key, $value) => ['key' => $key, 'value' => $value, 'unit' => '°C', 'data_type' => 'number', 'quality' => 'good', 'status' => 'Good', 'reason' => null, 'source_time' => '2026-11-27T13:05:42.000Z', 'problem' => null];
        $this->answers = [
            '/opcua/check' => ['valid' => true, 'problems' => [], 'totals' => ['devices' => 2, 'readings' => 2, 'points' => 4, 'rows_per_day' => 1152],
                'equipment' => [['source_id' => 'Example Tower/L03-VAV-2', 'display_name' => 'L03-VAV-2', 'readings' => [$row('zone_temperature', 22.5), $row('temperature_setpoint', 21.0)]]]],
            '/opcua/similar' => ['matches' => [['source_id' => 'Example Tower/L03-VAV-7', 'display_name' => 'L03-VAV-7', 'address' => ['node_id' => 's=L03-VAV-7', 'namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'L03-VAV-7']]], 'missing' => ['temperature_setpoint']]], 'truncated' => false],
            '/opcua/read' => ['points' => [
                ['node_id' => 's=L03-VAV-2.zone_temperature', 'namespace_uri' => self::NS, 'value' => 22.5, 'data_type' => 'number', 'unit' => '°C', 'range' => [10, 35], 'states' => null, 'status' => 'Good', 'quality' => 'good', 'reason' => null, 'source_time' => null, 'storable' => true, 'not_storable' => null],
                ['node_id' => 's=L03-VAV-2.occupied', 'namespace_uri' => self::NS, 'value' => true, 'data_type' => 'boolean', 'unit' => null, 'range' => null, 'states' => ['Vacant', 'Occupied'], 'status' => 'Good', 'quality' => 'good', 'reason' => null, 'source_time' => null, 'storable' => true, 'not_storable' => null],
                ['node_id' => 's=L03-VAV-2.schedule', 'namespace_uri' => self::NS, 'value' => null, 'data_type' => null, 'unit' => null, 'range' => null, 'states' => null, 'status' => 'Good', 'quality' => 'good', 'reason' => null, 'source_time' => null, 'storable' => false, 'not_storable' => 'A structure cannot be stored as a reading'],
            ]],
        ];
        Http::fake(function (ClientRequest $request) {
            $path = parse_url($request->url(), PHP_URL_PATH);
            $this->manager[] = ['path' => $path, 'body' => $request->data()];

            return Http::response($this->answers[$path] ?? ['error' => 'unknown'], isset($this->answers[$path]) ? 200 : 422);
        });
    }

    private function connection(): AdapterConnection
    {
        $uuid = $this->postJson("{$this->prefix}/adapter-connections", ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840', 'security_policy' => 'Basic256Sha256',
            'security_mode' => 'SignAndEncrypt', 'identity' => 'username', 'username' => 'operator', 'password' => 'placeholder-site-password'])->assertCreated()->json('data.uuid');
        $connection = AdapterConnection::where('uuid', $uuid)->firstOrFail();
        $connection->update(['server_certificate' => ['subject' => 'CN=BMS', 'fingerprint' => str_repeat('ab', 32), 'valid_from' => null, 'valid_to' => null, 'application_uri' => self::NS]]);

        return $connection->fresh();
    }

    private function deviceType(): string
    {
        return $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Zone controller', 'readings' => [
            ['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C'],
            ['key' => 'temperature_setpoint', 'name' => 'Temperature setpoint', 'data_type' => 'number', 'unit' => '°C'],
            ['key' => 'occupied', 'name' => 'Occupied', 'data_type' => 'boolean'],
        ]])->assertOk()->json('data.artifact_uuid');
    }

    private function reading(string $key): array
    {
        return ['key' => $key, 'name' => Str::headline($key), 'data_type' => 'number', 'unit' => '°C', 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]],
            'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => $key]]]];
    }

    private function equipment(string $name): array
    {
        return ['source_id' => "Example Tower/{$name}", 'display_name' => $name, 'address' => ['node_id' => "s={$name}", 'namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'Example Tower'], ['namespace_uri' => self::NS, 'name' => $name]]]];
    }

    private function map(array $change = []): array
    {
        return array_replace(['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300, 'readings' => [$this->reading('zone_temperature'), $this->reading('temperature_setpoint')],
            'equipment' => [$this->equipment('L03-VAV-2'), $this->equipment('L03-VAV-7')]], $change);
    }

    private function body(string $connection, string $artifact, array $map, array $change = []): array
    {
        return array_replace(['request_uuid' => (string) Str::uuid(), 'name' => 'Zone controllers', 'artifact_uuid' => $artifact, 'source' => ['type' => 'opcua', 'connection_uuid' => $connection, 'point_map' => $map]], $change);
    }

    public function test_a_device_type_is_made_from_readings_and_published(): void
    {
        $artifact = $this->deviceType();
        $definition = DB::table('device_profile_artifacts')->where('uuid', $artifact)->value('definition');
        $parameters = collect(json_decode($definition, true)['parameters'])->keyBy('key');
        $this->assertSame(['measurement', 'number', '°C'], [$parameters['zone_temperature']['kind'], $parameters['zone_temperature']['data_type'], $parameters['zone_temperature']['unit']]);
        $this->assertSame(['state', 'boolean'], [$parameters['occupied']['kind'], $parameters['occupied']['data_type']]);
        $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Zone controller', 'readings' => [['key' => 'a', 'name' => 'A', 'data_type' => 'number'], ['key' => 'a', 'name' => 'B', 'data_type' => 'number']]])
            ->assertUnprocessable()->assertJsonValidationErrors('readings.1.key');
        $second = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Zone controller', 'readings' => [['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C']]])->assertOk();
        $this->assertNotSame($artifact, $second->json('data.artifact_uuid'));
    }

    public function test_a_point_map_is_checked_against_the_contract_its_rules_and_the_profile(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $adapters = "{$this->prefix}/device-adapters";
        $this->postJson($adapters, $this->body($connection, $artifact, $this->map(['rhythm_seconds' => 10])))->assertUnprocessable()->assertJsonValidationErrors('source.point_map.rhythm_seconds');
        $this->postJson($adapters, $this->body($connection, $artifact, $this->map(['readings' => [$this->reading('zone_temperature'), $this->reading('zone_temperature')]])))
            ->assertUnprocessable()->assertJsonValidationErrors('source.point_map.readings.1.key');
        $this->postJson($adapters, $this->body($connection, $artifact, $this->map(['readings' => [$this->reading('supply_flow')]])))
            ->assertUnprocessable()->assertJsonPath('errors', ['source.point_map.readings.0.key' => ['The device type has no reading called supply_flow.']]);
        $this->postJson($adapters, $this->body((string) Str::uuid(), $artifact, $this->map()))->assertUnprocessable()->assertJsonValidationErrors('source.connection_uuid');
        $this->postJson($adapters, $this->body($connection, $artifact, $this->map(), ['code' => 'function decode() {}']))->assertUnprocessable()->assertJsonValidationErrors('code');
        $this->assertSame(0, DeviceAdapter::count());
    }

    public function test_the_rules_match_the_contract_cases(): void
    {
        $cases = json_decode(file_get_contents(base_path('../../contracts/pointmaps/v1/point-map.v1.rules.json')), true);
        foreach ($cases as $case) {
            $this->assertSame($case['problems'], PointMaps::problems($case['data'], $case['server'] ?? null), $case['description']);
        }
    }

    public function test_a_saved_map_carries_its_connection_and_secrets_in_the_revision_only(): void
    {
        $connection = $this->connection();
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection->uuid, $this->deviceType(), $this->map()))->assertCreated()->json('data');
        $this->assertSame('opcua', $saved['source']['type']);
        $this->assertSame($connection->uuid, $saved['source']['connection_uuid']);
        $this->assertSame('', $saved['code']);
        $this->assertStringNotContainsString('placeholder-site-password', json_encode($saved));
        $adapter = DeviceAdapter::where('uuid', $saved['uuid'])->firstOrFail();
        $this->assertSame($connection->id, $adapter->adapter_connection_id);
        $this->assertSame([], $adapter->secrets);
        $revision = AdapterRevision::where('device_adapter_id', $adapter->id)->firstOrFail();
        $this->assertSame($this->map()['equipment'], $revision->definition['source']['point_map']['equipment']);
        $this->assertSame(str_repeat('ab', 32), $revision->definition['connection']['server_fingerprint']);
        $this->assertSame('placeholder-site-password', $revision->secret_snapshot['password']);
        $this->assertArrayNotHasKey('password', $revision->definition['connection']);
        $this->deleteJson("{$this->prefix}/adapter-connections/{$connection->uuid}")->assertConflict();
    }

    public function test_the_point_limit_counts_what_runs_and_refuses_deploying_past_it(): void
    {
        config(['adapters.opcua.max_points' => 5]);
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $live = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->map()))->assertCreated()->json('data');
        // A map past the limit on its own is refused when it is saved.
        $six = $this->map(['equipment' => [$this->equipment('L04-VAV-1'), $this->equipment('L04-VAV-2'), $this->equipment('L04-VAV-3')]]);
        $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $six, ['name' => 'Floor 4']))
            ->assertUnprocessable()->assertJsonPath('message', "This map reads 6 points; with the 0 other data sources read, that is 1 over this organization's limit of 5.");
        // Drafts take nothing from the limit: only revisions that run do (FR-037).
        $draft = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->map(['equipment' => [$this->equipment('L04-VAV-1')]]), ['name' => 'More']))->assertCreated()->json('data');
        $running = DeviceAdapter::where('uuid', $live['uuid'])->firstOrFail();
        $running->update(['applied_revision_uuid' => AdapterRevision::where('device_adapter_id', $running->id)->value('uuid'), 'status' => 'running']);

        $this->answers['/opcua/check'] = ['valid' => true, 'equipment' => [], 'totals' => ['devices' => 1, 'readings' => 2, 'points' => 2, 'rows_per_day' => 576], 'problems' => []];
        $review = $this->postJson("{$this->prefix}/device-adapters/{$draft['uuid']}/test", ['draft_revision' => $draft['draft_revision']])->assertOk()->json('data');
        $this->assertFalse($review['valid']);
        $this->assertSame(['max' => 5, 'used' => 4, 'adding' => 2, 'over' => 1], $review['limit']);
        $this->assertSame("1 point over this organization's limit of 5.", collect($review['problems'])->last()['problem']);
        // A revision that passed its review before the limit filled up is still refused at deploy.
        $revision = AdapterRevision::where('device_adapter_id', DeviceAdapter::where('uuid', $draft['uuid'])->value('id'))->firstOrFail();
        $revision->update(['tested_at' => now(), 'test_result' => ['valid' => true]]);
        $this->postJson("{$this->prefix}/device-adapters/{$draft['uuid']}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $draft['draft_revision']])
            ->assertUnprocessable()->assertJsonPath('message', "This point map is 1 point over this organization's limit of 5. Remove points or ask the platform operator for a higher limit.");
    }

    public function test_the_review_check_gates_deployment_of_that_exact_revision(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->map()))->assertCreated()->json('data');
        $base = "{$this->prefix}/device-adapters/{$saved['uuid']}";
        $this->postJson("{$base}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $saved['draft_revision']])->assertUnprocessable()->assertJsonPath('message', 'Test this exact revision before deployment.');

        $this->answers['/opcua/check'] = ['valid' => false, 'equipment' => [], 'totals' => ['devices' => 2, 'readings' => 2, 'points' => 4, 'rows_per_day' => 1152],
            'problems' => [['source_id' => 'Example Tower/L03-VAV-7', 'key' => 'temperature_setpoint', 'problem' => 'Not found on this equipment']]];
        $failed = $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->json('data');
        $this->assertFalse($failed['valid']);
        $this->assertSame(['max' => 10000, 'used' => 0, 'adding' => 4, 'over' => 0], $failed['limit']);
        $this->assertSame($this->map(), $this->last('/opcua/check')['point_map']);
        $this->assertSame('placeholder-site-password', $this->last('/opcua/check')['secrets']['password']);
        $this->postJson("{$base}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $saved['draft_revision']])->assertUnprocessable();

        $this->answers['/opcua/check']['valid'] = true;
        $this->answers['/opcua/check']['problems'] = [];
        $passed = $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->json('data');
        $this->assertTrue($passed['valid']);
        $checklist = collect($this->getJson($base)->assertOk()->assertJsonPath('data.revision.test_result.valid', true)->json('data.checklist'))->keyBy('step');
        $this->assertSame(['done', '2 readings from 2 devices'], [$checklist['samples']['state'], $checklist['samples']['detail']]);
        $this->assertSame(['done', 'Review passed'], [$checklist['decoder']['state'], $checklist['decoder']['detail']]);
        $this->assertSame('todo', $checklist['connect']['state']);
        // Any change needs the check again.
        $changed = $this->putJson($base, $this->body($connection, $artifact, $this->map(['rhythm_seconds' => 600]), ['draft_revision' => $saved['draft_revision']]))->assertOk()->json('data');
        $this->assertNull($changed['revision']['test_result']);
    }

    public function test_a_deployed_revision_never_changes(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->map()))->assertCreated()->json('data');
        $adapter = DeviceAdapter::where('uuid', $saved['uuid'])->firstOrFail();
        $first = AdapterRevision::where('device_adapter_id', $adapter->id)->firstOrFail();
        $adapter->update(['applied_revision_uuid' => $first->uuid]);
        $this->putJson("{$this->prefix}/device-adapters/{$saved['uuid']}", $this->body($connection, $artifact, $this->map(['equipment' => [$this->equipment('L03-VAV-2')]]), ['draft_revision' => $saved['draft_revision']]))->assertOk();
        $this->assertSame($first->content_hash, $first->fresh()->content_hash);
        $this->assertCount(2, $first->fresh()->definition['source']['point_map']['equipment']);
        $this->assertSame(2, AdapterRevision::where('device_adapter_id', $adapter->id)->count());
    }

    public function test_readings_are_suggested_from_the_server_and_unstorable_points_refused(): void
    {
        $connection = $this->connection()->uuid;
        $node = fn ($id) => 'nsu='.self::NS.";s={$id}";
        $result = $this->postJson("{$this->prefix}/adapter-connections/{$connection}/point-map/suggest", ['points' => [
            ['node' => $node('L03-VAV-2.zone_temperature'), 'name' => 'zone_temperature', 'display_name' => 'Zone temperature'],
            ['node' => $node('L03-VAV-2.occupied'), 'name' => 'Occupied'],
            ['node' => $node('L03-VAV-2.schedule'), 'name' => 'schedule'],
        ]])->assertOk()->json('data');
        $this->assertSame([
            ['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C', 'range' => [10, 35], 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'percent', 'value' => 0.5]]],
            ['key' => 'occupied', 'name' => 'Occupied', 'data_type' => 'boolean', 'unit' => null, 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]]],
        ], $result['readings']);
        $this->assertSame([['node' => $node('L03-VAV-2.schedule'), 'name' => 'schedule', 'reason' => 'A structure cannot be stored as a reading']], $result['refused']);
        // A vendor tag in capitals becomes a readable key.
        $flat = app(PointMaps::class)->suggest([['name' => 'ZN-T', 'data_type' => 'number', 'unit' => '°C'], ['name' => 'DMP-POS', 'data_type' => 'number', 'unit' => '%'], ['name' => 'ZoneTemperature', 'data_type' => 'number', 'unit' => '°C']]);
        $this->assertSame(['zn_t', 'dmp_pos', 'zone_temperature'], array_column($flat, 'key'));
    }

    public function test_similar_equipment_passes_through_with_what_it_lacks(): void
    {
        $connection = $this->connection()->uuid;
        $found = $this->postJson("{$this->prefix}/adapter-connections/{$connection}/nodes/similar", [
            'equipment' => ['node' => 'nsu='.self::NS.';s=L03-VAV-2', 'path' => [['namespace_uri' => self::NS, 'name' => 'L03-VAV-2']]],
            'points' => [['key' => 'zone_temperature', 'name' => 'zone_temperature'], ['key' => 'temperature_setpoint', 'name' => 'temperature_setpoint']], 'by' => 'type',
        ])->assertOk()->json('data');
        $this->assertSame(['temperature_setpoint'], $found['matches'][0]['missing']);
        $this->assertSame(['node_id' => 's=L03-VAV-2', 'namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'L03-VAV-2']]], $this->last('/opcua/similar')['equipment']);
        $this->postJson("{$this->prefix}/adapter-connections/{$connection}/nodes/similar", ['equipment' => ['path' => [['namespace_uri' => self::NS, 'name' => 'ET_L03_VAV_2']]], 'points' => [['key' => 'zone_temperature']], 'by' => 'pattern'])
            ->assertUnprocessable()->assertJsonValidationErrors('points.0.pattern');
    }

    public function test_another_organization_cannot_use_the_connection_or_see_the_map(): void
    {
        $connection = $this->connection()->uuid;
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $this->deviceType(), $this->map()))->assertCreated()->json('data');
        $other = Organization::where('id', '!=', $this->organization->id)->firstOrFail();
        $base = "/api/v1/organizations/{$other->uuid}";
        $this->getJson("{$base}/device-adapters/{$saved['uuid']}")->assertNotFound();
        $this->postJson("{$base}/device-adapters/{$saved['uuid']}/test", ['draft_revision' => 1])->assertNotFound();
        $this->postJson("{$base}/adapter-connections/{$connection}/nodes/similar", ['equipment' => ['path' => [['namespace_uri' => self::NS, 'name' => 'x']]], 'points' => [['key' => 'a', 'name' => 'a']], 'by' => 'type'])->assertNotFound();
        $this->postJson("{$base}/adapter-connections/{$connection}/point-map/suggest", ['points' => [['node' => 'nsu=urn:x;i=1', 'name' => 'a']]])->assertNotFound();
        $otherArtifact = DB::table('device_profile_artifacts')->join('device_profiles', 'device_profiles.id', '=', 'device_profile_artifacts.device_profile_id')
            ->where('device_profiles.organization_id', $other->id)->value('device_profile_artifacts.uuid');
        if ($otherArtifact) {
            $this->postJson("{$base}/device-adapters", $this->body($connection, $otherArtifact, $this->map()))->assertUnprocessable()->assertJsonValidationErrors('source.connection_uuid');
        }
        $this->assertSame([], array_filter($this->manager, fn ($c) => str_contains(json_encode($c['body']), (string) $other->uuid)));
    }

    // Spec 040 (ADR-056): command points.

    /** The map with its setpoint marked as a command. */
    private function commandMap(array $command = ['limits' => [18, 28]], array $change = []): array
    {
        return $this->map(['readings' => [$this->reading('zone_temperature'), [...$this->reading('temperature_setpoint'), 'command' => ['state_key' => 'temperature_setpoint', ...$command]]], ...$change]);
    }

    /** @return array<string, array> the artifact's parameters by key */
    private function parameters(string $artifact): array
    {
        return collect(json_decode(DB::table('device_profile_artifacts')->where('uuid', $artifact)->value('definition'), true)['parameters'])->keyBy('key')->all();
    }

    public function test_a_device_type_made_from_a_map_accepts_commands_only_where_a_reading_is_a_command(): void
    {
        $artifact = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Blind group', 'readings' => [
            ['key' => 'position', 'name' => 'Position', 'data_type' => 'number', 'unit' => '%'],
            ['key' => 'position_setpoint', 'name' => 'Position setpoint', 'data_type' => 'number', 'unit' => '%', 'command' => ['limits' => [0, 100]]],
            ['key' => 'temperature_setpoint', 'name' => 'Temperature setpoint', 'data_type' => 'number', 'unit' => '°C', 'command' => ['limits' => [18, 28]]],
            ['key' => 'mode', 'name' => 'Mode', 'data_type' => 'state', 'command' => ['states' => [0, 1]]],
            ['key' => 'enable', 'name' => 'Enable', 'data_type' => 'boolean', 'command' => ['state_key' => 'enable']],
        ]])->assertOk()->json('data.artifact_uuid');
        $parameters = $this->parameters($artifact);
        $this->assertSame(['position' => false, 'position_setpoint' => true, 'temperature_setpoint' => true, 'mode' => true, 'enable' => true], array_map(fn ($p) => $p['accepts_command'], $parameters));
        $this->assertSame([true], array_values(array_unique(array_column($parameters, 'reports_state'))));
        // A slider for a percentage, a number for a temperature, choices for a state, a switch for a true or false.
        $this->assertEquals(['min' => 0, 'max' => 100, 'widget' => 'slider'], $parameters['position_setpoint']['display']);
        $this->assertEquals(['min' => 18, 'max' => 28], $parameters['temperature_setpoint']['display']);
        $this->assertSame(['options' => [0, 1]], $parameters['mode']['display']);
        // The server's names for a state's numbers become its labels: the control reads Auto, and sends 0.
        $labelled = $this->parameters($this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Blind mode', 'readings' => [
            ['key' => 'mode', 'name' => 'Mode', 'data_type' => 'state', 'command' => ['states' => [0, 1]], 'state_names' => ['Auto', 'Manual', 'Off']],
        ]])->assertOk()->json('data.artifact_uuid'));
        $this->assertEquals(['options' => [0, 1], 'states' => [['value' => 0, 'label' => 'Auto'], ['value' => 1, 'label' => 'Manual']]], $labelled['mode']['display']);
        $this->assertSame('boolean', $parameters['enable']['data_type']);
        // The reading that is no command is exactly as a read-only device type has it.
        $plain = $this->parameters($this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Blind position', 'readings' => [['key' => 'position', 'name' => 'Position', 'data_type' => 'number', 'unit' => '%']]])->json('data.artifact_uuid'));
        $this->assertSame(array_diff_key($plain['position'], ['uuid' => true]), array_diff_key($parameters['position'], ['uuid' => true]));
    }

    public function test_saving_a_command_point_gives_the_device_type_a_revision_with_exactly_that(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $before = $this->parameters($artifact);
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->commandMap()))->assertCreated()->json('data');
        $this->assertNotSame($artifact, $saved['artifact_uuid']);
        $this->assertSame(2, DB::table('device_profile_artifacts')->where('uuid', $saved['artifact_uuid'])->value('revision'));
        $after = $this->parameters($saved['artifact_uuid']);
        $this->assertTrue($after['temperature_setpoint']['accepts_command']);
        $this->assertEquals(['min' => 18, 'max' => 28], $after['temperature_setpoint']['display']);
        // Every other parameter is unchanged, and the command point keeps its uuid, kind, type and unit.
        $this->assertSame([$before['zone_temperature'], $before['occupied']], [$after['zone_temperature'], $after['occupied']]);
        $this->assertSame(array_diff_key($before['temperature_setpoint'], ['accepts_command' => true, 'display' => true]), array_diff_key($after['temperature_setpoint'], ['accepts_command' => true, 'display' => true]));
        $this->assertSame($this->commandMap()['readings'][1]['command'], $saved['source']['point_map']['readings'][1]['command']);

        // Saved again unchanged: no further revision. Narrowed limits: one more, with the new range.
        $base = "{$this->prefix}/device-adapters/{$saved['uuid']}";
        $again = $this->putJson($base, [...$this->body($connection, $saved['artifact_uuid'], $this->commandMap()), 'draft_revision' => $saved['draft_revision']])->assertOk()->json('data');
        $this->assertSame($saved['artifact_uuid'], $again['artifact_uuid']);
        $narrowed = $this->putJson($base, [...$this->body($connection, $again['artifact_uuid'], $this->commandMap(['limits' => [20, 24]])), 'draft_revision' => $again['draft_revision']])->assertOk()->json('data');
        $this->assertEquals(['min' => 20, 'max' => 24], $this->parameters($narrowed['artifact_uuid'])['temperature_setpoint']['display']);
        $this->assertSame(3, DB::table('device_profile_artifacts')->where('uuid', $narrowed['artifact_uuid'])->value('revision'));

        // An older revision, or a device type with unpublished changes, is refused: nothing else is published with it.
        $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->commandMap(), ['name' => 'Older']))
            ->assertUnprocessable()->assertJsonPath('message', 'Marking Temperature Setpoint as a command publishes a new revision of the device type Zone controller. This data source uses revision 1; choose revision 3 first.');
        DB::table('device_profiles')->where('name', 'Zone controller')->update(['status' => 'draft']);
        $this->putJson($base, [...$this->body($connection, $narrowed['artifact_uuid'], $this->commandMap(['limits' => [21, 23]])), 'draft_revision' => $narrowed['draft_revision']])
            ->assertUnprocessable()->assertJsonPath('message', 'Marking Temperature Setpoint as a command publishes a new revision of the device type Zone controller, which has unpublished changes. Publish or discard them first.');
    }

    public function test_a_state_command_is_labelled_with_the_servers_names_for_its_states(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Blind group', 'readings' => [
            ['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C'],
            ['key' => 'mode', 'name' => 'Mode', 'data_type' => 'state'],
        ]])->assertOk()->json('data.artifact_uuid');
        $state = fn (array $names) => ['key' => 'mode', 'value' => 0, 'unit' => null, 'data_type' => 'state', 'quality' => 'good', 'status' => 'Good', 'reason' => null, 'source_time' => null, 'writable' => true, 'range' => null, 'states' => $names, 'problem' => null];
        $this->answers['/opcua/check']['equipment'][0]['readings'] = [$this->answers['/opcua/check']['equipment'][0]['readings'][0], $state(['Auto', 'Manual'])];
        $mode = [...$this->reading('mode'), 'data_type' => 'state', 'unit' => null, 'command' => ['state_key' => 'mode', 'states' => [0, 1], 'override' => ['automatic' => 0]]];
        $map = $this->map(['readings' => [$this->reading('zone_temperature'), $mode]]);

        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $map))->assertCreated()->json('data');
        $this->assertEquals(['options' => [0, 1], 'states' => [['value' => 0, 'label' => 'Auto'], ['value' => 1, 'label' => 'Manual']]], $this->parameters($saved['artifact_uuid'])['mode']['display']);
        // The server is asked about the map's points without the commands; the map saved keeps its numbers.
        $this->assertArrayNotHasKey('command', $this->last('/opcua/check')['point_map']['readings'][1]);
        $this->assertSame([0, 1], $saved['source']['point_map']['readings'][1]['command']['states']);

        // Labelled already: saving again neither asks the server nor publishes a revision.
        $asked = count($this->manager);
        $base = "{$this->prefix}/device-adapters/{$saved['uuid']}";
        $again = $this->putJson($base, [...$this->body($connection, $saved['artifact_uuid'], $map), 'draft_revision' => $saved['draft_revision']])->assertOk()->json('data');
        $this->assertSame($saved['artifact_uuid'], $again['artifact_uuid']);
        $this->assertCount($asked, $this->manager);

        // A label a person gave stays; a state no longer sent loses its label, and a new one takes the server's name.
        $profile = DB::table('device_profiles')->where('name', 'Blind group')->value('uuid');
        $profilePath = "{$this->prefix}/device-profiles/{$profile}";
        $parameter = collect($this->getJson($profilePath)->assertOk()->json('data.parameters'))->firstWhere('key', 'mode');
        $this->patchJson("{$profilePath}/parameters/{$parameter['uuid']}", ['draft_revision' => $this->getJson($profilePath)->json('data.draft_revision'), 'display_config' => ['options' => [0, 1], 'states' => [['value' => 0, 'label' => 'Automatic', 'tone' => 'good'], ['value' => 1, 'label' => 'Manual']]]])->assertOk();
        $this->postJson("{$profilePath}/publish", ['draft_revision' => $this->getJson($profilePath)->json('data.draft_revision')])->assertSuccessful();
        $current = DB::table('device_profile_artifacts')->where('device_profile_id', DB::table('device_profiles')->where('uuid', $profile)->value('id'))->orderByDesc('revision')->value('uuid');
        $this->answers['/opcua/check']['equipment'][0]['readings'][1] = $state(['Auto', 'Manual', 'Off']);
        $wider = $this->map(['readings' => [$this->reading('zone_temperature'), [...$mode, 'command' => [...$mode['command'], 'states' => [0, 2]]]]]);
        $moved = $this->putJson($base, [...$this->body($connection, $current, $wider), 'draft_revision' => $again['draft_revision']])->assertOk()->json('data');
        $this->assertEquals(['options' => [0, 2], 'states' => [['value' => 0, 'label' => 'Automatic', 'tone' => 'good'], ['value' => 2, 'label' => 'Off']]], $this->parameters($moved['artifact_uuid'])['mode']['display']);
    }

    public function test_a_state_command_is_saved_without_labels_when_the_server_cannot_say(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Blind group', 'readings' => [
            ['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C'],
            ['key' => 'mode', 'name' => 'Mode', 'data_type' => 'state'],
        ]])->assertOk()->json('data.artifact_uuid');
        unset($this->answers['/opcua/check']);
        $mode = [...$this->reading('mode'), 'data_type' => 'state', 'unit' => null, 'command' => ['state_key' => 'mode', 'states' => [0, 1]]];
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection, $artifact, $this->map(['readings' => [$this->reading('zone_temperature'), $mode]])))->assertCreated()->json('data');
        $this->assertSame(['options' => [0, 1]], $this->parameters($saved['artifact_uuid'])['mode']['display']);
    }

    public function test_a_command_point_is_checked_against_the_contract_and_its_rules(): void
    {
        $connection = $this->connection()->uuid;
        $artifact = $this->deviceType();
        $adapters = "{$this->prefix}/device-adapters";
        $this->postJson($adapters, $this->body($connection, $artifact, $this->commandMap(['limits' => [28, 18]])))
            ->assertUnprocessable()->assertJsonPath('errors', ['source.point_map.readings.1.command.limits' => ['Reading 2 (temperature_setpoint): The limits run from the lowest value to the highest.']]);
        $this->postJson($adapters, $this->body($connection, $artifact, $this->commandMap(['limits' => [18, 28], 'state_key' => 'effective_setpoint'])))
            ->assertUnprocessable()->assertJsonValidationErrors('source.point_map.readings.1.command.state_key');
        $this->postJson($adapters, $this->body($connection, $artifact, $this->commandMap(['states' => [0, 1]])))->assertUnprocessable()->assertJsonValidationErrors('source.point_map.readings.1.command');
        $this->assertSame(0, DeviceAdapter::count());
    }

    public function test_the_review_refuses_command_points_until_the_connection_has_a_write_sign_in(): void
    {
        $connection = $this->connection();
        $saved = $this->postJson("{$this->prefix}/device-adapters", $this->body($connection->uuid, $this->deviceType(), $this->commandMap()))->assertCreated()->json('data');
        $base = "{$this->prefix}/device-adapters/{$saved['uuid']}";
        $refused = $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->json('data');
        $this->assertFalse($refused['valid']);
        $this->assertSame([['source_id' => null, 'key' => 'temperature_setpoint', 'problem' => 'This reading is marked as a command, but the connection Example Tower BMS has no write sign-in. Give the connection one, or leave the reading read only.']], $refused['problems']);
        $this->postJson("{$base}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $saved['draft_revision']])->assertUnprocessable();
        // The map itself reaches the check with its command, so the server can be asked about it.
        $this->assertSame(['state_key' => 'temperature_setpoint', 'limits' => [18, 28]], $this->last('/opcua/check')['point_map']['readings'][1]['command']);

        $this->putJson("{$this->prefix}/adapter-connections/{$connection->uuid}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->assertJsonPath('data.valid', true)->assertJsonPath('data.problems', []);
        // What the server says against a command point is a problem like any other.
        $this->answers['/opcua/check']['valid'] = false;
        $this->answers['/opcua/check']['problems'] = [['source_id' => 'Example Tower/L03-VAV-7', 'key' => 'temperature_setpoint', 'problem' => 'The server does not let this point be written, so it cannot be a command']];
        $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->assertJsonPath('data.valid', false)->assertJsonPath('data.problems.0.source_id', 'Example Tower/L03-VAV-7');
    }

    public function test_suggestions_and_a_made_map_say_which_points_the_server_lets_be_written(): void
    {
        $connection = $this->connection()->uuid;
        $this->answers['/opcua/read']['points'][0]['writable'] = false;
        $this->answers['/opcua/read']['points'][1]['writable'] = true;
        $node = fn ($id) => 'nsu='.self::NS.";s={$id}";
        $suggested = $this->postJson("{$this->prefix}/adapter-connections/{$connection}/point-map/suggest", ['points' => [
            ['node' => $node('L03-VAV-2.zone_temperature'), 'name' => 'zone_temperature'], ['node' => $node('L03-VAV-2.occupied'), 'name' => 'Occupied'],
        ]])->assertOk()->json('data.command_points');
        $this->assertEquals(['zone_temperature' => ['writable' => false, 'limits' => [10, 35], 'states' => null], 'occupied' => ['writable' => true, 'limits' => null, 'states' => null]], $suggested);

        // A map already made asks through the review check, on its first equipment only and without the commands.
        $row = fn ($key, $writable, $range) => ['key' => $key, 'value' => 21.0, 'unit' => '°C', 'data_type' => 'number', 'quality' => 'good', 'status' => 'Good', 'reason' => null, 'source_time' => null, 'writable' => $writable, 'range' => $range, 'states' => null, 'problem' => null];
        $this->answers['/opcua/check']['equipment'] = [['source_id' => 'Example Tower/L03-VAV-2', 'display_name' => 'L03-VAV-2', 'readings' => [$row('zone_temperature', false, [10, 35]), $row('temperature_setpoint', true, [18, 28])]]];
        $made = $this->postJson("{$this->prefix}/adapter-connections/{$connection}/point-map/command-points", ['point_map' => $this->commandMap()])->assertOk()->json('data');
        $this->assertEquals(['zone_temperature' => ['writable' => false, 'limits' => [10, 35], 'states' => null], 'temperature_setpoint' => ['writable' => true, 'limits' => [18, 28], 'states' => null]], $made['command_points']);
        $this->assertFalse($made['write']['switches']['sign_in']);
        $asked = $this->last('/opcua/check')['point_map'];
        $this->assertCount(1, $asked['equipment']);
        $this->assertArrayNotHasKey('command', $asked['readings'][1]);
        $this->postJson("{$this->prefix}/adapter-connections/{$connection}/point-map/command-points", ['point_map' => ['version' => 1]])->assertUnprocessable();
    }

    private function last(string $path): array
    {
        $calls = array_values(array_filter($this->manager, fn ($call) => $call['path'] === $path));

        return end($calls)['body'];
    }
}
