<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\DeviceAdapters;

use App\Domain\Authorization\Enums\OrganizationRoleName;
use App\Domain\Authorization\Models\Role;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Shared\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Permission\Models\Permission;
use Tests\Feature\Domain\Devices\Moves\MoveTestCase;

/**
 * What may be written to a building's server, and by whom (spec 040 pull request 1,
 * ADR-056): the three switches, the permissions, and a collected device's command
 * points, and what a command to one becomes (pull request 2): a pending command the
 * runtime delivers, with the value before it and the reason a building refused it.
 */
final class BuildingWritesTest extends MoveTestCase
{
    private const NS = 'urn:example:bms:example-tower';

    private function staff(): User
    {
        return User::where('is_super_admin', true)->firstOrFail();
    }

    private function connection(): AdapterConnection
    {
        $uuid = $this->postJson($this->in($this->a).'/adapter-connections', ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840',
            'security_policy' => 'None', 'security_mode' => 'None', 'unencrypted_confirmed' => true, 'identity' => 'anonymous'])->assertCreated()->json('data.uuid');

        return AdapterConnection::where('uuid', $uuid)->firstOrFail();
    }

    private function map(?array $command = ['state_key' => 'flow_rate', 'limits' => [0, 50]]): array
    {
        $reading = fn (string $key, string $unit) => ['key' => $key, 'name' => Str::headline($key), 'data_type' => 'number', 'unit' => $unit,
            'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]], 'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => $key]]]];

        return ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300,
            'readings' => [[...$reading('flow_rate', 'L/min'), ...($command ? ['command' => $command] : [])], $reading('total_volume', 'm³')],
            'equipment' => [['source_id' => 'Example Tower/WM-1001', 'display_name' => 'WM-1001', 'address' => ['namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'WM-1001']]]]]];
    }

    /**
     * A's device collected through a connection, with the data source's applied revision
     * holding `$map`: the device type gets its revision and the device is carried to it,
     * as a deployment does.
     *
     * @return array{0: Device, 1: DeviceAdapter, 2: AdapterConnection}
     */
    private function collected(?array $map = null): array
    {
        $device = $this->adapterFed('WM-1001', 'Level 3 zone box');
        $adapter = $this->adapter();
        $connection = $this->connection();
        $adapter->update(['adapter_connection_id' => $connection->id]);
        $this->deployMap($adapter, $map ?? $this->map());
        $this->applied($device);

        return [$device->fresh(), $adapter->fresh(), $connection];
    }

    /** What deploying a revision with this map does to the device type and the collected devices. */
    private function deployMap(DeviceAdapter $adapter, array $map): array
    {
        $artifact = app(PointMaps::class)->deviceTypeFor($adapter->fresh()->artifact, $map, $this->staff());
        $revision = $adapter->revisions()->where('uuid', $adapter->applied_revision_uuid)->firstOrFail();
        $revision->update(['definition' => [...$revision->definition, 'artifact_uuid' => $artifact->uuid, 'source' => ['type' => 'opcua', 'connection_uuid' => AdapterConnection::findOrFail($adapter->fresh()->adapter_connection_id)->uuid, 'point_map' => $map]]]);
        $adapter->update(['device_profile_artifact_id' => $artifact->id]);

        return app(PointMaps::class)->carryCommands($adapter->fresh(), $revision->fresh(), $this->mover->id);
    }

    private function send(Device $device, mixed $value): TestResponse
    {
        $device->refresh();
        $parameter = collect(json_decode($device->configurations()->where('uuid', $device->applied_configuration_uuid)->firstOrFail()->definition['profile_canonical_json'], true)['parameters'])->firstWhere('key', 'flow_rate');

        return $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/commands/send', ['configuration_uuid' => $device->applied_configuration_uuid,
            'parameter_uuid' => $parameter['uuid'], 'idempotency_key' => (string) Str::uuid(), 'value' => $value]);
    }

    public function test_only_the_organization_administrator_holds_the_control_permissions(): void
    {
        $control = array_map(fn (DevicePermission $permission) => $permission->value, DevicePermission::control());
        $this->assertSame(['Device.command', 'Adapter.write-access', 'Device.release-override'], $control);
        foreach (OrganizationRoleName::cases() as $role) {
            $held = array_values(array_intersect($control, $role->permissions()));
            $this->assertSame($role === OrganizationRoleName::ORGANIZATION_ADMIN ? $control : [], $held, $role->value);
            // The role as the migration left it in an organization.
            $stored = Role::where('organization_id', $this->a->id)->where('name', $role->value)->firstOrFail()->permissions()->pluck('name')->all();
            $this->assertEqualsCanonicalizing($role === OrganizationRoleName::ORGANIZATION_ADMIN ? $control : [], array_values(array_intersect($control, $stored)), $role->value);
        }
        // The role page lists the three under "Control" (FR-039), for every guard a role can hold them on.
        $this->assertSame(['Control'], Permission::whereIn('name', $control)->distinct()->pluck('group')->all());
        $this->assertSame('Device', Permission::where('name', 'Device.manage')->where('guard_name', 'web')->value('group'));
        // A person sees what they may do: an administrator may give write access, a member may not.
        $capabilities = fn (User $user) => $this->as($user, fn () => collect($this->getJson('/api/v1/me')->assertOk()->json('data.organizations'))->firstWhere('uuid', $this->a->uuid)['capabilities']['devices']);
        $this->assertSame([true, true, true], array_values(array_intersect_key($capabilities($this->aOnly), array_flip(['command', 'write_access', 'release_override']))));
        $member = User::factory()->create();
        $this->join($member, $this->a, OrganizationRoleName::MEMBER);
        $this->assertSame([false, false, false], array_values(array_intersect_key($capabilities($member), array_flip(['command', 'write_access', 'release_override']))));
    }

    public function test_writing_is_off_three_times_until_each_switch_is_turned_on(): void
    {
        $this->assertFalse(config('adapters.building_writes_enabled'));
        $this->assertFalse($this->a->fresh()->building_writes_enabled);
        $connection = $this->connection();
        $this->assertFalse($connection->write_enabled);
        $this->assertNull($connection->write_identity);
        $this->assertSame(['deployment' => false, 'organization' => false, 'connection' => false, 'sign_in' => false], app(BuildingWrites::class)->switches($connection));
    }

    public function test_platform_staff_alone_turn_writing_on_for_an_organization_and_it_is_logged(): void
    {
        $url = '/api/v1/admin/organizations/'.$this->a->uuid.'/building-writes';
        // An organization administrator is not platform staff.
        $this->getJson($url)->assertForbidden();
        $this->putJson($url, ['enabled' => true])->assertForbidden();
        $this->assertFalse($this->a->fresh()->building_writes_enabled);

        $this->actingAs($this->staff(), 'sanctum');
        $this->getJson($url)->assertOk()->assertExactJson(['data' => ['enabled' => false, 'deployment_enabled' => false]]);
        $this->putJson($url, ['enabled' => true])->assertOk()->assertJsonPath('data.enabled', true);
        $this->assertTrue($this->a->fresh()->building_writes_enabled);
        // The other organizations are untouched.
        $this->assertFalse($this->b->fresh()->building_writes_enabled);
        $this->putJson($url, ['enabled' => true])->assertOk();
        $this->putJson($url, ['enabled' => false])->assertOk()->assertJsonPath('data.enabled', false);
        $log = DB::table('activity_log')->where('event', 'like', 'organization.building_writes_%')->orderBy('id')->get();
        $this->assertSame(['organization.building_writes_turned_on', 'organization.building_writes_turned_off'], $log->pluck('event')->all());
        $this->assertSame([$this->staff()->id], $log->pluck('causer_id')->unique()->values()->all());
    }

    public function test_a_deployed_command_point_makes_its_parameter_controllable_on_the_collected_device_and_no_other(): void
    {
        [$device] = $this->collected($this->map(null));
        $mappings = fn () => collect($device->fresh()->configurations()->where('uuid', $device->fresh()->desired_configuration_uuid)->firstOrFail()->definition['mappings'])->pluck('command_metric', 'metric')->all();
        // A read-only map leaves the device as its activation made it.
        $this->assertSame(['flow_rate' => null, 'total_volume' => null], $mappings());
        $revisions = $device->configurations()->count();

        $carried = $this->deployMap($this->adapter(), $this->map());
        $this->assertSame(['carried' => 1, 'waiting' => []], $carried);
        $this->applied($device);
        $this->assertSame(['flow_rate' => 'flow_rate', 'total_volume' => null], $mappings());
        $parameters = collect(json_decode($device->fresh()->configurations()->where('uuid', $device->fresh()->applied_configuration_uuid)->firstOrFail()->definition['profile_canonical_json'], true)['parameters'])->keyBy('key');
        $this->assertSame([true, false], [$parameters['flow_rate']['accepts_command'], $parameters['total_volume']['accepts_command']]);
        $this->assertEquals(['min' => 0, 'max' => 50, 'precision' => 3], $parameters['flow_rate']['display']);
        // Deployed again unchanged, nothing is reconfigured.
        $this->assertSame(['carried' => 0, 'waiting' => []], $this->deployMap($this->adapter(), $this->map()));
        $this->assertSame($revisions + 1, $device->configurations()->count());

        // A source activated after the deployment gets the command metric at once.
        $second = $this->adapterFed('WM-1002', 'Level 4 zone box');
        $this->assertSame(['flow_rate' => 'flow_rate', 'total_volume' => null],
            collect($second->configurations()->where('uuid', $second->applied_configuration_uuid)->firstOrFail()->definition['mappings'])->pluck('command_metric', 'metric')->all());

        // The reading unmarked and deployed: the device stops being controllable.
        $this->assertSame(2, $this->deployMap($this->adapter(), $this->map(null))['carried']);
        $this->assertSame(['flow_rate' => null, 'total_volume' => null], $mappings());
    }

    public function test_a_command_point_the_source_reports_only_after_the_deployment_is_carried_at_its_birth(): void
    {
        [$device] = $this->collected($this->map(null));
        $candidate = $device->candidate;
        $mappings = fn () => collect($device->fresh()->configurations()->where('uuid', $device->fresh()->desired_configuration_uuid)->firstOrFail()->definition['mappings'])->pluck('command_metric', 'metric')->all();
        // A point added and marked a command in one save: the device's last birth does not name it yet.
        $candidate->update(['metrics' => [['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]]]);
        $this->deployMap($this->adapter(), $this->map());
        $this->applied($device);
        $this->assertSame(['total_volume' => null], $mappings());

        // The adapter starts again on the revision and its birth names the point: the device follows.
        $birth = ['connection_uuid' => $candidate->gateway->connection->uuid, 'edge_node_id' => $candidate->gateway->edge_node_id, 'device_id' => $candidate->source_device_id,
            'session_id' => 'session-after-deploy', 'received_at' => now()->toIso8601String(),
            'metrics' => [['name' => 'flow_rate', 'datatype' => 'Double', 'value' => 12], ['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]]];
        $this->runtimeEvent('discovery.birth.v1', $birth)->assertOk();
        $this->applied($device);
        $this->assertSame(['flow_rate' => 'flow_rate', 'total_volume' => null], $mappings());

        // The same birth again changes nothing.
        $revisions = $device->configurations()->count();
        $this->runtimeEvent('discovery.birth.v1', [...$birth, 'session_id' => 'session-again'])->assertOk();
        $this->assertSame($revisions, $device->configurations()->count());
    }

    public function test_a_birth_that_arrives_while_the_deployment_is_pending_is_followed_once_it_is_applied(): void
    {
        [$device] = $this->collected($this->map(null));
        $candidate = $device->candidate;
        $mappings = fn () => collect($device->fresh()->configurations()->where('uuid', $device->fresh()->desired_configuration_uuid)->firstOrFail()->definition['mappings'])->pluck('command_metric', 'metric')->all();
        $candidate->update(['metrics' => [['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]]]);
        $this->deployMap($this->adapter(), $this->map());
        $this->assertSame('pending', $device->fresh()->deployment_status);

        // The adapter is quicker than the runtime: its birth names the point before the device's deployment is applied.
        $this->runtimeEvent('discovery.birth.v1', ['connection_uuid' => $candidate->gateway->connection->uuid, 'edge_node_id' => $candidate->gateway->edge_node_id, 'device_id' => $candidate->source_device_id,
            'session_id' => 'session-early', 'received_at' => now()->toIso8601String(),
            'metrics' => [['name' => 'flow_rate', 'datatype' => 'Double', 'value' => 12], ['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]]])->assertOk();
        $this->assertSame(['total_volume' => null], $mappings());

        // No other birth comes. The device follows when the deployment in its way is applied.
        $this->applied($device);
        $this->assertSame(['flow_rate' => 'flow_rate', 'total_volume' => null], $mappings());
        $this->applied($device);
        $revisions = $device->configurations()->count();
        $this->assertSame('applied', $device->fresh()->deployment_status);
        $this->assertSame($revisions, $device->configurations()->count());
    }

    public function test_a_device_left_behind_follows_at_the_next_birth_even_one_already_stored(): void
    {
        [$device] = $this->collected($this->map(null));
        $candidate = $device->candidate;
        $mappings = fn () => collect($device->fresh()->configurations()->where('uuid', $device->fresh()->desired_configuration_uuid)->firstOrFail()->definition['mappings'])->pluck('command_metric', 'metric')->all();
        $candidate->update(['metrics' => [['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]]]);
        $this->deployMap($this->adapter(), $this->map());
        $this->applied($device);
        // The new birth was stored before the platform carried devices at births.
        $metrics = [['name' => 'flow_rate', 'datatype' => 'Double', 'value' => 12], ['name' => 'total_volume', 'datatype' => 'Double', 'value' => 8400]];
        $candidate->update(['metrics' => $metrics, 'birth_revision' => $candidate->birth_revision + 1]);
        $this->assertSame(['total_volume' => null], $mappings());

        $this->runtimeEvent('discovery.birth.v1', ['connection_uuid' => $candidate->gateway->connection->uuid, 'edge_node_id' => $candidate->gateway->edge_node_id,
            'device_id' => $candidate->source_device_id, 'session_id' => 'session-restart', 'received_at' => now()->toIso8601String(), 'metrics' => $metrics])->assertOk();
        $this->assertSame(['flow_rate' => 'flow_rate', 'total_volume' => null], $mappings());
    }

    public function test_a_collected_device_is_commanded_only_with_all_three_switches_on_and_says_why_not(): void
    {
        [$device, , $connection] = $this->collected();
        $writes = fn () => $this->getJson($this->in($this->a).'/devices/'.$device->uuid)->assertOk()->json('data.building_writes');
        $refused = fn (string $reason) => $this->send($device, 20)->assertConflict()->assertJsonPath('reason', $reason);

        // A steady point is reported every rhythm (300 s here), so its state counts as current for two and a little.
        $this->assertSame(['connection' => ['uuid' => $connection->uuid, 'name' => 'Example Tower BMS'], 'state_within_seconds' => 630, 'allowed' => false, 'reason' => 'deployment_off',
            'message' => 'Writing to a building is turned off for this platform. The platform operator turns it on.'], $writes());
        $refused('deployment_off');
        config(['adapters.building_writes_enabled' => true]);
        $refused('organization_off')->assertJsonPath('message', 'Writing to a building is turned off for this organization. Platform staff turn it on.');
        $this->a->forceFill(['building_writes_enabled' => true])->save();
        $refused('no_write_sign_in')->assertJsonPath('message', 'The connection Example Tower BMS has no write sign-in.');
        $base = $this->in($this->a).'/adapter-connections/'.$connection->uuid;
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $refused('connection_off')->assertJsonPath('message', 'Writing is turned off on the connection Example Tower BMS.');
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();

        // All three on. A value outside the map's limits is refused first, whatever the device type allows.
        $this->send($device, 51)->assertUnprocessable()->assertJsonValidationErrors(['value' => 'Send a value from 0 to 50.']);
        // Nothing was prepared, nothing was asked of the runtime, and nothing waits to be published.
        $this->assertSame(0, $device->commands()->count());
        $this->assertNotContains('/internal/command-check', $this->runtime);
        $this->assertSame(0, DB::table('device_outbox')->where('type', 'device.command.v1')->count());
        $this->assertSame([true, null, null], [$writes()['allowed'], $writes()['reason'], $writes()['message']]);

        // Inside them it is a command like any other: pending, on its way to the runtime,
        // with what the parameter read before it (FR-011, FR-016).
        $sent = $this->send($device, 20)->assertSuccessful()->json('data');
        $this->assertSame(['pending', 20, 12.5, null], [$sent['status'], $sent['value'], $sent['previous_value'], $sent['reason']]);
        $this->assertSame(1, DB::table('device_outbox')->where('type', 'device.command.v1')->count());
        $confirmed = DB::table('activity_log')->where('event', 'like', '%command.confirmed')->latest('id')->value('properties');
        $this->assertSame(12.5, json_decode($confirmed, true)['previous_value'] ?? null);

        // One switch off again is enough (US1 scenario 5).
        $this->putJson("{$base}/writing", ['enabled' => false])->assertOk();
        $refused('connection_off');
        $this->assertSame('connection_off', $writes()['reason']);
        $this->assertSame(1, $device->commands()->count());
    }

    public function test_a_refusal_by_the_building_fails_the_command_with_its_reason(): void
    {
        [$device, , $connection] = $this->collected();
        config(['adapters.building_writes_enabled' => true]);
        $this->a->forceFill(['building_writes_enabled' => true])->save();
        $base = $this->in($this->a).'/adapter-connections/'.$connection->uuid;
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $sent = $this->send($device, 20)->assertSuccessful()->json('data');

        $words = "The building's server does not let this point be written. The server answered BadNotWritable.";
        $this->runtimeEvent('command.status.v1', ['organization_uuid' => $this->a->uuid, 'device_uuid' => $device->uuid, 'command_uuid' => $sent['uuid'],
            'status' => 'failed', 'reason' => 'not_writable', 'diagnostic' => $words, 'sent_at' => now()->toJSON()])->assertOk();
        $command = collect($this->getJson($this->in($this->a).'/devices/'.$device->uuid.'/commands')->assertOk()->json('data'))->firstWhere('uuid', $sent['uuid']);
        $this->assertSame(['failed', 'not_writable', $words], [$command['status'], $command['reason'], $command['diagnostic']]);
        $logged = DB::table('activity_log')->where('event', 'like', '%command.failed')->latest('id')->value('properties');
        $this->assertSame('not_writable', json_decode($logged, true)['reason']);
        // The parameter is free for the next command, and a status that is not a failure keeps no reason.
        $next = $this->send($device, 21)->assertSuccessful()->json('data');
        $this->runtimeEvent('command.status.v1', ['organization_uuid' => $this->a->uuid, 'device_uuid' => $device->uuid, 'command_uuid' => $next['uuid'],
            'status' => 'observed', 'reason' => 'not_writable', 'diagnostic' => 'The device subsequently reported the requested state.', 'sent_at' => now()->toJSON()])->assertOk();
        $this->assertNull($device->commands()->where('uuid', $next['uuid'])->value('reason'));
    }

    protected function runtimeAnswer(string $path, array $query): ?array
    {
        // What the runtime says of a command: its session, and what the parameter reads now.
        return str_ends_with($path, '/internal/command-check') ? ['session_id' => 'session-1', 'already_at_target' => false, 'current_value' => 12.5] : null;
    }

    public function test_a_device_that_is_not_collected_from_a_server_is_commanded_as_before(): void
    {
        $device = $this->adapterFed('WM-1001', 'Vendor meter');
        $this->assertNull($this->getJson($this->in($this->a).'/devices/'.$device->uuid)->assertOk()->json('data.building_writes'));
        $this->assertNull(app(BuildingWrites::class)->forDevice($device));
        // The switches are all off, and say nothing about it: its parameter simply accepts no command.
        $this->send($device, 20)->assertUnprocessable()->assertJsonPath('message', 'This parameter has no approved state-setting command mapping.');
    }
}
