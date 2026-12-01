<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Services;

use App\Domain\DeviceAdapters\Jobs\FollowWriteSwitches;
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
    /** How often a data source still being deployed is waited for, ten seconds apart. */
    private const FOLLOW_ATTEMPTS = 30;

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
        return $this->switchedOff($connection);
    }

    /**
     * What a deployment of a data source carries so its adapter may write: the write
     * sign-in as the connection holds it now, and the connection's write limit. Nothing
     * when a switch is off or the map has no command point, so an adapter holds a write
     * sign-in only while it may use one (SC-005). Turning a switch or changing the
     * sign-in deploys the applied revisions again (see redeploy).
     *
     * @return array{write?: array{identity: string, rate: array{per_second: int, burst: int}}, secrets?: array<string, string>}
     */
    public function deployment(AdapterConnection $connection, array $map): array
    {
        if (PointMaps::commands($map) === [] || $this->switchedOff($connection)) {
            return [];
        }
        $secrets = [];
        foreach (array_filter($connection->write_secrets ?? [], 'filled') as $key => $value) {
            $secrets["write_{$key}"] = $value;
        }

        return ['write' => ['identity' => $connection->write_identity, 'rate' => $this->rate()], 'secrets' => $secrets];
    }

    /**
     * How many writes a second one connection takes, and how many at once (FR-017).
     *
     * @return array{per_second: int, burst: int}
     */
    public function rate(): array
    {
        return ['per_second' => max(1, (int) config('adapters.opcua.writes_per_second')), 'burst' => max(1, (int) config('adapters.opcua.write_burst'))];
    }

    /**
     * Deploys again, as they are, the applied revisions of the connection's data sources
     * that have command points: after a switch was turned or the write sign-in changed,
     * so the adapter gains or loses the sign-in with it.
     *
     * @return list<string> the data sources deployed again
     */
    public function redeploy(AdapterConnection $connection, int $actor, int $attempt = 0): array
    {
        if ($connection->state === 'paused') {
            return [];
        }
        $adapters = DeviceAdapter::where('adapter_connection_id', $connection->id)->whereNotNull('applied_revision_uuid')->where('status', '!=', 'failed')->get()
            ->filter(fn (DeviceAdapter $adapter) => PointMaps::commands(AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->value('definition')['source']['point_map'] ?? []) !== []);
        // A data source being deployed right now may have read the connection before this
        // change: it is deployed again once that deployment is over.
        [$busy, $free] = $adapters->partition(fn (DeviceAdapter $adapter) => $adapter->status === 'pending');
        if ($free->isNotEmpty()) {
            app(AdapterService::class)->redeployOnce($free->pluck('id')->all(), $actor);
        }
        if ($busy->isNotEmpty() && $attempt < self::FOLLOW_ATTEMPTS) {
            FollowWriteSwitches::dispatch($connection->id, $actor, $attempt + 1)->delay(now()->addSeconds(10))->afterCommit();
        }

        return $adapters->pluck('uuid')->values()->all();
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
     * @return array{connection: array{uuid: string, name: string}|null, state_within_seconds: int, allowed: bool, reason: string|null, message: string|null}|null
     */
    public function forDevice(Device $device): ?array
    {
        $adapter = $this->adapterOf($device);
        if (! $adapter) {
            return null;
        }
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $refusal = $this->refusal($connection);

        // A steady point is reported once every rhythm, so a control on it counts a
        // reading as current for two rhythms and a little, not for the half minute a
        // device that reports by itself gets.
        $rhythm = (int) (AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->value('definition')['source']['point_map']['rhythm_seconds'] ?? 300);

        return [
            'connection' => $connection->organization_id === $device->organization_id ? $connection->only(['uuid', 'name']) : null,
            'state_within_seconds' => 2 * $rhythm + 30,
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
        $this->ensureInside($adapter, $parameter, $value);
    }

    /**
     * Refuses a value the deployed point map does not allow, whatever the switches say:
     * what an automation's grant is checked against when it is activated (FR-033). A
     * device that is not collected passes untouched.
     *
     * @param  array{key: string, label?: string}  $parameter
     */
    public function ensureAllowed(Device $device, array $parameter, mixed $value): void
    {
        $adapter = $this->adapterOf($device);
        if ($adapter) {
            $this->ensureInside($adapter, $parameter, $value);
        }
    }

    /**
     * The command points a collected device may be sent to now, by key, with their limits
     * or states: none while writing is off. Null for a device that is not collected from a
     * server. What a partner application reads, so it shows a control only where one would
     * work (spec 040 FR-029).
     *
     * @return array<string, array<string, mixed>>|null
     */
    public function commandPoints(Device $device): ?array
    {
        $adapter = $this->adapterOf($device);
        if (! $adapter) {
            return null;
        }
        if ($this->switchedOff(AdapterConnection::findOrFail($adapter->adapter_connection_id))) {
            return [];
        }

        return PointMaps::commands(AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->value('definition')['source']['point_map'] ?? []);
    }

    /** @param  array{key: string, label?: string}  $parameter */
    private function ensureInside(DeviceAdapter $adapter, array $parameter, mixed $value): void
    {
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
    }

    /** Whether a refusal says writing is switched off, rather than something about the value. */
    public static function isSwitchedOff(?string $reason): bool
    {
        return in_array($reason, ['deployment_off', 'organization_off', 'no_write_sign_in', 'connection_off'], true);
    }
}
