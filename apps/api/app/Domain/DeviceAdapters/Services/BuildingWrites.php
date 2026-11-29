<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Services;

use App\Domain\DeviceAdapters\Models\AdapterCandidate;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterRevision;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\Devices\Models\Device;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\Exceptions\HttpResponseException;
use Illuminate\Validation\ValidationException;

/**
 * Whether the platform may write to a building's server (spec 040, ADR-056). Writing is
 * off three times: for the deployment, for the organization and for the connection, each
 * turned on separately, and a connection writes only with a write sign-in of its own.
 * Protocol-neutral: a later connector for another protocol asks the same questions.
 */
final class BuildingWrites
{
    /**
     * Whether the tenant's adapter delivers a device command to a building's server.
     * It does not yet: pull request 2 of spec 040 builds the delivery and turns this on.
     * Until then a control on a collected device says it cannot be delivered.
     */
    public const DELIVERS = false;

    /**
     * The three switches and the write sign-in of a connection.
     *
     * @return array{deployment: bool, organization: bool, connection: bool, sign_in: bool}
     */
    public function switches(AdapterConnection $connection): array
    {
        return [
            'deployment' => (bool) config('adapters.building_writes_enabled'),
            'organization' => (bool) Organization::whereKey($connection->organization_id)->value('building_writes_enabled'),
            'connection' => (bool) $connection->write_enabled,
            'sign_in' => $connection->write_identity !== null,
        ];
    }

    /**
     * Why a command through this connection cannot be sent, outermost switch first, in
     * words a control can show; null when it can.
     *
     * @return array{reason: string, message: string}|null
     */
    public function refusal(AdapterConnection $connection): ?array
    {
        return $this->switchedOff($connection) ?? $this->undelivered();
    }

    /** @return array{reason: string, message: string}|null */
    private function undelivered(): ?array
    {
        return self::DELIVERS ? null : ['reason' => 'delivery_unavailable', 'message' => "Commands cannot be delivered to a building's server yet."];
    }

    /** @return array{reason: string, message: string}|null */
    private function switchedOff(AdapterConnection $connection): ?array
    {
        $switches = $this->switches($connection);

        return match (true) {
            ! $switches['deployment'] => ['reason' => 'deployment_off', 'message' => 'Writing to a building is turned off for this platform. The platform operator turns it on.'],
            ! $switches['organization'] => ['reason' => 'organization_off', 'message' => 'Writing to a building is turned off for this organization. Platform staff turn it on.'],
            ! $switches['sign_in'] => ['reason' => 'no_write_sign_in', 'message' => "The connection {$connection->name} has no write sign-in."],
            ! $switches['connection'] => ['reason' => 'connection_off', 'message' => "Writing is turned off on the connection {$connection->name}."],
            default => null,
        };
    }

    /** The data source a device is collected through, when it is collected from a server. */
    public function adapterOf(Device $device): ?DeviceAdapter
    {
        $candidate = DeviceInstallation::where('device_id', $device->id)->whereNull('ended_at')->value('device_adapter_candidate_id');
        $adapter = $candidate ? DeviceAdapter::find(AdapterCandidate::whereKey($candidate)->value('device_adapter_id')) : null;

        return $adapter?->adapter_connection_id ? $adapter : null;
    }

    /**
     * What a device's page says about writing: null for a device that is not collected
     * from a server. The connection is named only inside its own organization (a device
     * moved to another organization keeps reporting through it, spec 031).
     *
     * @return array{connection: array{uuid: string, name: string}|null, allowed: bool, reason: string|null, message: string|null}|null
     */
    public function forDevice(Device $device): ?array
    {
        $adapter = $this->adapterOf($device);
        if (! $adapter) {
            return null;
        }
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $refusal = $this->refusal($connection);

        return [
            'connection' => $connection->organization_id === $device->organization_id ? $connection->only(['uuid', 'name']) : null,
            'allowed' => $refusal === null,
            'reason' => $refusal['reason'] ?? null,
            'message' => $refusal['message'] ?? null,
        ];
    }

    /**
     * Refuses a command to a collected device unless all three switches are on, the
     * deployed point map marks the reading as a command, and the value is inside the
     * map's limits (FR-008, FR-002). A device that is not collected passes untouched.
     *
     * @param  array{key: string, label?: string}  $parameter
     */
    public function ensure(Device $device, array $parameter, mixed $value): void
    {
        $adapter = $this->adapterOf($device);
        if (! $adapter) {
            return;
        }
        $refusal = $this->switchedOff(AdapterConnection::findOrFail($adapter->adapter_connection_id));
        if ($refusal) {
            throw new HttpResponseException(response()->json($refusal, 409));
        }
        $map = AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->value('definition')['source']['point_map'] ?? [];
        $command = PointMaps::commands($map)[$parameter['key']] ?? null;
        if ($command === null) {
            throw new HttpResponseException(response()->json(['reason' => 'not_a_command_point', 'message' => 'The deployed point map does not mark this reading as a command.'], 409));
        }
        $inside = match (true) {
            isset($command['limits']) => (is_int($value) || is_float($value)) && $value >= $command['limits'][0] && $value <= $command['limits'][1],
            isset($command['states']) => is_int($value) && in_array($value, $command['states'], true),
            default => true,
        };
        if (! $inside) {
            throw ValidationException::withMessages(['value' => isset($command['limits'])
                ? "Send a value from {$command['limits'][0]} to {$command['limits'][1]}."
                : 'Send one of the states this point may be set to.']);
        }
        if ($refusal = $this->undelivered()) {
            throw new HttpResponseException(response()->json([...$refusal, 'message' => $refusal['message'].' Nothing was sent.'], 409));
        }
    }
}
