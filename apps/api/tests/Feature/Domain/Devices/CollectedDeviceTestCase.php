<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Devices;

use App\Domain\Authorization\Enums\OrganizationRoleName;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Shared\Models\User;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Permission\PermissionRegistrar;
use Tests\Feature\Domain\Devices\Moves\MoveTestCase;

/**
 * A device of organization A collected from a building's server through a connection
 * that may write, with an override point (spec 040): what the overrides and the
 * automation command tests share.
 */
abstract class CollectedDeviceTestCase extends MoveTestCase
{
    protected const NS = 'urn:example:bms:example-tower';

    /** What the runtime reads now: device uuid => list of readings. */
    protected array $latest = [];

    protected bool $atTarget = false;

    protected function runtimeAnswer(string $path, array $query): ?array
    {
        if (str_ends_with($path, '/internal/command-check')) {
            return ['session_id' => 'session-1', 'already_at_target' => $this->atTarget, 'current_value' => 12.5];
        }
        if (str_ends_with($path, '/internal/measurements/latest-batch')) {
            return ['data' => collect(explode(',', (string) $query['devices']))->mapWithKeys(fn (string $uuid) => [$uuid => ['data' => $this->latest[$uuid] ?? []]])->all()];
        }

        return null;
    }

    protected function staff(): User
    {
        return User::where('is_super_admin', true)->firstOrFail();
    }

    /** Flow rate is an override point here: 0 is automatic, anything else holds the valve by hand. */
    protected function map(bool $override = true): array
    {
        $reading = fn (string $key, string $unit) => ['key' => $key, 'name' => Str::headline($key), 'data_type' => 'number', 'unit' => $unit,
            'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]], 'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => $key]]]];

        return ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300,
            'readings' => [[...$reading('flow_rate', 'L/min'), 'command' => ['state_key' => 'flow_rate', 'limits' => [0, 50], ...($override ? ['override' => ['automatic' => 0]] : [])]], $reading('total_volume', 'm³')],
            'equipment' => [['source_id' => 'Example Tower/WM-1001', 'display_name' => 'WM-1001', 'address' => ['namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'WM-1001']]]]]];
    }

    /** A's device collected through a connection that may write, its data source running `$map`. */
    protected function collected(?array $map = null): Device
    {
        $device = $this->adapterFed('WM-1001', 'Level 3 blind group');
        $adapter = $this->adapter();
        $uuid = $this->postJson($this->in($this->a).'/adapter-connections', ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840',
            'security_policy' => 'None', 'security_mode' => 'None', 'unencrypted_confirmed' => true, 'identity' => 'anonymous'])->assertCreated()->json('data.uuid');
        $connection = AdapterConnection::where('uuid', $uuid)->firstOrFail();
        $adapter->update(['adapter_connection_id' => $connection->id]);
        $this->deployMap($adapter, $map ?? $this->map());
        $this->applied($device);
        config(['adapters.building_writes_enabled' => true]);
        $this->a->forceFill(['building_writes_enabled' => true])->save();
        $base = $this->in($this->a).'/adapter-connections/'.$uuid;
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();

        return $device->fresh();
    }

    protected function deployMap(DeviceAdapter $adapter, array $map): void
    {
        $artifact = app(PointMaps::class)->deviceTypeFor($adapter->fresh()->artifact, $map, $this->staff());
        $revision = $adapter->revisions()->where('uuid', $adapter->applied_revision_uuid)->firstOrFail();
        $revision->update(['definition' => [...$revision->definition, 'artifact_uuid' => $artifact->uuid, 'source' => ['type' => 'opcua', 'connection_uuid' => AdapterConnection::findOrFail($adapter->fresh()->adapter_connection_id)->uuid, 'point_map' => $map]]]);
        $adapter->update(['device_profile_artifact_id' => $artifact->id]);
        app(PointMaps::class)->carryCommands($adapter->fresh(), $revision->fresh(), $this->mover->id);
    }

    protected function parameter(Device $device): string
    {
        $device->refresh();

        return collect(json_decode($device->configurations()->where('uuid', $device->applied_configuration_uuid)->firstOrFail()->definition['profile_canonical_json'], true)['parameters'])->firstWhere('key', 'flow_rate')['uuid'];
    }

    protected function send(Device $device, mixed $value, ?array $override = null): TestResponse
    {
        return $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/commands/send', ['configuration_uuid' => $device->fresh()->applied_configuration_uuid,
            'parameter_uuid' => $this->parameter($device), 'idempotency_key' => (string) Str::uuid(), 'value' => $value, ...($override ? ['override' => $override] : [])]);
    }

    protected function outcome(Device $device, string $command, string $status, array $more = []): void
    {
        $this->runtimeEvent('command.status.v1', ['organization_uuid' => $this->a->uuid, 'device_uuid' => $device->uuid, 'command_uuid' => $command,
            'status' => $status, 'sent_at' => now()->toJSON(), ...$more])->assertOk();
        $this->actingAs($this->mover, 'sanctum');
    }

    /** Sends a value and has the runtime observe it. */
    protected function observed(Device $device, mixed $value, ?array $override = null): array
    {
        $sent = $this->send($device, $value, $override)->assertSuccessful()->json('data');
        $this->outcome($device, $sent['uuid'], 'observed');

        return $sent;
    }

    protected function open(?Device $device = null): array
    {
        return $this->getJson($this->in($this->a).($device ? '/devices/'.$device->uuid : '').'/overrides')->assertOk()->json('data');
    }

    /** A person of A who may command and nothing more of control. */
    protected function operator(): User
    {
        $operator = User::factory()->create(['name' => 'Operator']);
        $this->join($operator, $this->a, OrganizationRoleName::MEMBER);
        $registrar = app(PermissionRegistrar::class);
        $previous = $registrar->getPermissionsTeamId();
        $registrar->setPermissionsTeamId($this->a->id);
        $operator->givePermissionTo('Device.command');
        $registrar->setPermissionsTeamId($previous);

        return $operator;
    }
}
