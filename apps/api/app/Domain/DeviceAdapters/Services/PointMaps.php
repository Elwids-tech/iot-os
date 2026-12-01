<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Services;

use App\Domain\DeviceAdapters\Models\AdapterCandidate;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterOperation;
use App\Domain\DeviceAdapters\Models\AdapterRevision;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\DeviceProfiles\Actions\CreateDeviceProfile;
use App\Domain\DeviceProfiles\Actions\PublishDeviceProfile;
use App\Domain\DeviceProfiles\Enums\DeviceProfileStatus;
use App\Domain\DeviceProfiles\Models\DeviceProfile;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\DeviceProfiles\Permissions\DeviceProfilePermission;
use App\Domain\DeviceProfiles\Services\DeviceProfileAuthoring;
use App\Domain\DeviceProfiles\Services\DeviceProfileAuthorization;
use App\Domain\DeviceProfiles\Services\ProfileConfigurationValidator;
use App\Domain\DeviceProfiles\Support\StateLabels;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Services\DeviceConfigurationService;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use App\Support\Contracts\ContractMode;
use App\Support\Contracts\ContractValidator;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * Point maps of OPC UA data sources (spec 038 US3, contracts/pointmaps/v1): their
 * validation, suggestions from what the server says about each point, the
 * organization's point limit, and a device type made from a map's readings. A reading
 * marked as a command (spec 040, ADR-056) makes its parameter controllable, on the
 * device type and on the devices already collected.
 */
final class PointMaps
{
    public const SCHEMA = 'pointmaps/v1/point-map.v1.schema.json';

    /** FR-031: sampled every 10 s, a number counts as changed at 0.5% of its range. */
    public const SAMPLE_MS = 10_000;

    public const RHYTHM_SECONDS = 300;

    private const RULES = [
        'duplicate_reading_key' => 'Two readings have the same key.',
        'duplicate_source_id' => 'Two equipment items have the same path.',
        'unknown_reading' => 'This names a reading the map does not have.',
        'overridden_and_missing' => 'A reading cannot be both overridden and missing.',
        'mixed_addressing' => 'Use tag patterns for every reading or for none.',
        'scaled_command' => 'A command point is written as the server holds it: remove the scale and offset.',
        'limits_reversed' => 'The limits run from the lowest value to the highest.',
        'unknown_state_reading' => 'This names a reading the map does not have.',
        'automatic_outside_limits' => 'The automatic value must be one that may be sent.',
        'not_writable' => 'The server does not let this point be written, so it cannot be a command.',
        'limits_wider' => "The limits cannot be wider than the server's.",
        'states_unknown' => 'The server does not have every state this point may be set to.',
    ];

    public function __construct(private readonly Connections $connections) {}

    /**
     * The `opcua` source of a data source: its connection in this organization and a point
     * map that conforms to the contract, keeps its rules, names only readings the profile
     * publishes and stays inside the organization's point limit.
     *
     * @return array{type: 'opcua', connection_uuid: string, point_map: array}
     */
    public function source(Organization $organization, array $source, DeviceProfileArtifact $artifact, ?DeviceAdapter $adapter = null): array
    {
        $connection = $this->connection($organization, (string) ($source['connection_uuid'] ?? ''));
        $map = $source['point_map'] ?? null;
        if (! is_array($map)) {
            throw ValidationException::withMessages(['source.point_map' => 'Choose the equipment and readings to collect.']);
        }
        $this->validate($map);
        $published = collect($artifact->definition['parameters'] ?? [])
            ->filter(fn ($p) => ($p['reports_state'] ?? true) !== false && ($p['kind'] ?? null) !== 'derived')
            ->pluck('key')->all();
        $errors = [];
        foreach ($map['readings'] as $i => $reading) {
            if (! in_array($reading['key'], $published, true)) {
                $errors["source.point_map.readings.{$i}.key"] = "The device type has no reading called {$reading['key']}.";
            }
        }
        if ($errors !== []) {
            throw ValidationException::withMessages($errors);
        }
        $limit = $this->limit($organization, $map, $adapter);
        abort_if($limit['over'] > 0, 422, "This map reads {$limit['adding']} points; with the {$limit['used']} other data sources read, that is {$limit['over']} over this organization's limit of {$limit['max']}.");

        return ['type' => 'opcua', 'connection_uuid' => $connection->uuid, 'point_map' => $map];
    }

    public function connection(Organization $organization, string $uuid): AdapterConnection
    {
        $connection = Str::isUuid($uuid) ? AdapterConnection::where('organization_id', $organization->id)->where('uuid', $uuid)->first() : null;
        if (! $connection) {
            throw ValidationException::withMessages(['source.connection_uuid' => 'Choose a connection to the server.']);
        }

        return $connection;
    }

    /** Schema errors and rule problems as field errors under source.point_map. */
    public function validate(array $map): void
    {
        $errors = [];
        foreach (app(ContractValidator::class)->validate(self::SCHEMA, $map, ContractMode::Strict) as $violation) {
            $field = 'source.point_map'.str_replace('/', '.', $violation->instanceLocation);
            $errors[$field] ??= $this->where($map, $violation->instanceLocation).$this->schemaMessage($violation->keyword, $violation->missing);
        }
        if ($errors === []) {
            foreach (self::problems($map) as $problem) {
                $errors['source.point_map'.str_replace('/', '.', $problem['at'])] ??= $this->where($map, $problem['at']).self::RULES[$problem['rule']];
            }
        }
        if ($errors !== []) {
            throw ValidationException::withMessages($errors);
        }
    }

    /**
     * The rules no schema states, the same as services/adapters/lib/opcua/point-map.cjs and
     * contracts/pointmaps/v1/point-map.v1.rules.json.
     *
     * `$server` is what the server says about a point of each reading, by reading key,
     * when that is known (opcua-read.v1: writable, range, states).
     *
     * @param  array<string, array{writable?: bool, range?: array{0: float|int, 1: float|int}|null, states?: list<string|null>|null}>|null  $server
     * @return list<array{rule: string, at: string}>
     */
    public static function problems(array $map, ?array $server = null): array
    {
        $found = [];
        $keys = [];
        foreach ($map['readings'] as $i => $reading) {
            if (in_array($reading['key'], $keys, true)) {
                $found[] = ['rule' => 'duplicate_reading_key', 'at' => "/readings/{$i}/key"];
            }
            $keys[] = $reading['key'];
        }
        $patterned = array_map(fn ($r) => collect($r['address']['relative_path'] ?? [])->contains(fn ($s) => array_key_exists('pattern', $s)), $map['readings']);
        if (in_array(true, $patterned, true) && in_array(false, $patterned, true)) {
            $index = array_search(! $patterned[0], $patterned, true);
            $found[] = ['rule' => 'mixed_addressing', 'at' => "/readings/{$index}/address/relative_path"];
        }
        foreach ($map['readings'] as $i => $reading) {
            array_push($found, ...self::commandProblems($reading, $i, $keys, $server[$reading['key']] ?? null));
        }
        $sources = [];
        foreach ($map['equipment'] as $i => $equipment) {
            if (in_array($equipment['source_id'], $sources, true)) {
                $found[] = ['rule' => 'duplicate_source_id', 'at' => "/equipment/{$i}/source_id"];
            }
            $sources[] = $equipment['source_id'];
            $missing = $equipment['missing'] ?? [];
            foreach (array_keys($equipment['overrides'] ?? []) as $key) {
                if (! in_array($key, $keys, true)) {
                    $found[] = ['rule' => 'unknown_reading', 'at' => "/equipment/{$i}/overrides/{$key}"];
                } elseif (in_array($key, $missing, true)) {
                    $found[] = ['rule' => 'overridden_and_missing', 'at' => "/equipment/{$i}/overrides/{$key}"];
                }
            }
            foreach ($missing as $position => $key) {
                if (! in_array($key, $keys, true)) {
                    $found[] = ['rule' => 'unknown_reading', 'at' => "/equipment/{$i}/missing/{$position}"];
                }
            }
        }

        return $found;
    }

    /**
     * A command point's rules (spec 040, ADR-056): against the map, and against what the
     * server says about the point when that is known.
     *
     * @param  list<string>  $keys
     * @return list<array{rule: string, at: string}>
     */
    private static function commandProblems(array $reading, int $index, array $keys, ?array $point): array
    {
        $command = $reading['command'] ?? null;
        if (! is_array($command)) {
            return [];
        }
        $at = "/readings/{$index}/command";
        $found = [];
        if (($reading['scale'] ?? 1) != 1 || ($reading['offset'] ?? 0) != 0) {
            $found[] = ['rule' => 'scaled_command', 'at' => $at];
        }
        $limits = $command['limits'] ?? null;
        $states = $command['states'] ?? null;
        if ($limits && $limits[0] >= $limits[1]) {
            $found[] = ['rule' => 'limits_reversed', 'at' => "{$at}/limits"];
        }
        if (array_key_exists('state_key', $command) && ! in_array($command['state_key'], $keys, true)) {
            $found[] = ['rule' => 'unknown_state_reading', 'at' => "{$at}/state_key"];
        }
        if (isset($command['override'])) {
            $automatic = $command['override']['automatic'] ?? null;
            $number = is_int($automatic) || is_float($automatic);
            $allowed = match ($reading['data_type']) {
                'boolean' => is_bool($automatic),
                'state' => $number && in_array($automatic, $states ?? [], false),
                default => $number && $limits && $limits[0] <= $automatic && $automatic <= $limits[1],
            };
            if (! $allowed) {
                $found[] = ['rule' => 'automatic_outside_limits', 'at' => "{$at}/override/automatic"];
            }
        }
        if ($point === null) {
            return $found;
        }
        if (! ($point['writable'] ?? false)) {
            return [...$found, ['rule' => 'not_writable', 'at' => $at]];
        }
        $served = $point['range'] ?? null;
        if ($limits && $served && ($limits[0] < $served[0] || $limits[1] > $served[1])) {
            $found[] = ['rule' => 'limits_wider', 'at' => "{$at}/limits"];
        }
        $labels = $point['states'] ?? null;
        if ($states && $labels !== null && collect($states)->contains(fn ($state) => $state >= count($labels))) {
            $found[] = ['rule' => 'states_unknown', 'at' => "{$at}/states"];
        }

        return $found;
    }

    /**
     * The command of each reading that has one, by reading key (spec 040).
     *
     * @return array<string, array{state_key: string, limits?: array{0: float|int, 1: float|int}, states?: list<int>, override?: array{automatic: mixed}}>
     */
    public static function commands(array $map): array
    {
        $commands = [];
        foreach ($map['readings'] ?? [] as $reading) {
            if (is_array($reading['command'] ?? null)) {
                $commands[$reading['key']] = $reading['command'];
            }
        }

        return $commands;
    }

    /** Readings × equipment, less what each equipment lacks. */
    public static function pointCount(array $map): int
    {
        $readings = count($map['readings'] ?? []);

        return array_sum(array_map(fn ($e) => $readings - count($e['missing'] ?? []), $map['equipment'] ?? []));
    }

    /** At least one row a point per reporting rhythm, even when nothing changes (FR-032). */
    public static function rowsPerDay(array $map): int
    {
        return self::pointCount($map) * (int) ceil(86_400 / max(1, (int) ($map['rhythm_seconds'] ?? self::RHYTHM_SECONDS)));
    }

    /**
     * The organization's point limit (FR-037) with this map in place of the adapter's own.
     *
     * @return array{max: int, used: int, adding: int, over: int}
     */
    public function limit(Organization $organization, array $map, ?DeviceAdapter $adapter = null): array
    {
        // Collected points are those of the revisions that run: a draft nobody deployed
        // takes nothing from the limit.
        $applied = DeviceAdapter::where('organization_id', $organization->id)
            ->when($adapter, fn ($q) => $q->whereKeyNot($adapter->id))
            ->whereNotNull('adapter_connection_id')->whereNotNull('applied_revision_uuid')
            ->pluck('applied_revision_uuid');
        $used = AdapterRevision::whereIn('uuid', $applied)->get(['definition'])
            ->sum(fn ($r) => ($r->definition['source']['type'] ?? null) === 'opcua' ? self::pointCount($r->definition['source']['point_map'] ?? []) : 0);
        $max = (int) config('adapters.opcua.max_points');
        $adding = self::pointCount($map);

        return ['max' => $max, 'used' => (int) $used, 'adding' => $adding, 'over' => max(0, $used + $adding - $max)];
    }

    /** The review check of a revision's map, with the organization's limit. */
    public function check(DeviceAdapter $adapter, array $source): array
    {
        $organization = Organization::findOrFail($adapter->organization_id);
        $connection = $this->connection($organization, $source['connection_uuid']);
        $result = $this->connections->check($connection, $source['point_map']);
        $limit = $this->limit($organization, $source['point_map'], $adapter);
        $problems = $result['problems'] ?? [];
        $added = 0;
        if ($limit['over'] > 0) {
            $problems[] = ['source_id' => null, 'key' => null, 'problem' => $limit['over'].' '.Str::plural('point', $limit['over'])." over this organization's limit of {$limit['max']}."];
            $added++;
        }
        // A command point needs an identity to be written with (spec 040): the review
        // refuses a map whose connection has none, naming each point.
        if ($connection->write_identity === null) {
            foreach (array_keys(self::commands($source['point_map'])) as $key) {
                $problems[] = ['source_id' => null, 'key' => $key, 'problem' => "This reading is marked as a command, but the connection {$connection->name} has no write sign-in. Give the connection one, or leave the reading read only."];
                $added++;
            }
        }

        return [...$result, 'problems' => $problems, 'limit' => $limit, 'valid' => ($result['valid'] ?? false) && $added === 0];
    }

    /**
     * Readings suggested from what the server says about ticked points (FR-023): a key and
     * name from the point's name, its unit, data type and range, and the reporting defaults.
     *
     * @param  list<array{name: string, display_name?: string, value?: mixed, data_type?: ?string, unit?: ?string, range?: ?array, states?: ?array, storable?: bool}>  $points
     * @return list<array<string, mixed>>
     */
    public function suggest(array $points): array
    {
        $taken = [];

        return array_values(array_map(function (array $point) use (&$taken) {
            $name = (string) ($point['display_name'] ?? $point['name']);
            // A vendor tag in capitals ("ZN-T") is lower-cased first, so it becomes zn_t, not z_n_t.
            $words = preg_replace('/[^A-Za-z0-9]+/', ' ', (string) $point['name']) ?: 'reading';
            $base = Str::snake(preg_match('/[a-z]/', $words) ? $words : Str::lower($words));
            $base = preg_match('/^[a-z]/', $base) ? $base : 'reading_'.$base;
            $key = $base;
            for ($n = 2; in_array($key, $taken, true); $n++) {
                $key = "{$base}_{$n}";
            }
            $taken[] = $key;
            $type = in_array($point['data_type'] ?? null, ['number', 'boolean', 'state', 'text'], true) ? $point['data_type'] : 'number';
            $range = is_array($point['range'] ?? null) && count($point['range']) === 2 && $point['range'][1] > $point['range'][0] ? array_map('floatval', $point['range']) : null;
            $deadband = $type === 'number' && $range ? ['kind' => 'percent', 'value' => 0.5] : ['kind' => 'none', 'value' => 0];

            return [
                'key' => $key,
                'name' => Str::limit(Str::ucfirst(str_replace('_', ' ', $name)), 120, ''),
                'data_type' => $type,
                'unit' => $type === 'number' ? ($point['unit'] ?? null) : null,
                ...($range ? ['range' => $range] : []),
                'report' => ['sample_ms' => self::SAMPLE_MS, 'deadband' => $deadband],
            ];
        }, $points));
    }

    /**
     * What the server allows of each suggested reading's point (spec 040 FR-001, FR-002):
     * whether it may be written at all, and the limits or states a command starts from.
     * `$points` and `$readings` are in the same order, as suggest() answers them.
     *
     * @return array<string, array{writable: bool, limits: array{0: float, 1: float}|null, states: list<string|null>|null}>
     */
    public function commandPoints(array $points, array $readings): array
    {
        $out = [];
        foreach (array_values($readings) as $i => $reading) {
            $out[$reading['key']] = self::commandPoint(array_values($points)[$i] ?? [], $reading['data_type']);
        }

        return $out;
    }

    /**
     * The same for a map already made: each reading's point on the first equipment that
     * has it, found and read through the review check. Null for a point that was not found.
     *
     * @return array<string, array{writable: bool, limits: array{0: float, 1: float}|null, states: list<string|null>|null}|null>
     */
    public function commandPointsOf(AdapterConnection $connection, array $map): array
    {
        $this->validate($map);
        $equipment = $map['equipment'][0];
        $readings = array_map(fn ($r) => array_diff_key($r, ['command' => true]), $map['readings']);
        $probe = [...$map, 'readings' => $readings, 'equipment' => [array_diff_key($equipment, ['missing' => true])]];
        $rows = collect($this->connections->check($connection, $probe)['equipment'][0]['readings'] ?? [])->keyBy('key');
        $out = [];
        foreach ($map['readings'] as $reading) {
            $row = $rows->get($reading['key']);
            $out[$reading['key']] = $row && ($row['data_type'] ?? null) !== null ? self::commandPoint($row, $reading['data_type']) : null;
        }

        return $out;
    }

    /** @return array{writable: bool, limits: array{0: float, 1: float}|null, states: list<string|null>|null} */
    private static function commandPoint(array $point, string $type): array
    {
        $range = is_array($point['range'] ?? null) && count($point['range']) === 2 && $point['range'][1] > $point['range'][0] ? array_map('floatval', $point['range']) : null;

        return [
            // Text is never a command, and a point the server does not mark writable cannot be one.
            'writable' => ($point['writable'] ?? false) === true && $type !== 'text',
            'limits' => $type === 'number' ? $range : null,
            'states' => $type === 'state' && is_array($point['states'] ?? null) ? array_values($point['states']) : null,
        ];
    }

    /**
     * A new device type whose readings are the map's (FR-023): a profile with one
     * parameter per reading, published so the data source can use it at once.
     *
     * @param  list<array{key: string, name: string, data_type: string, unit?: ?string}>  $readings
     */
    public function deviceType(Organization $organization, User $actor, string $name, array $readings): DeviceProfileArtifact
    {
        abort_if($readings === [] || count($readings) > 500, 422, 'A device type needs 1 to 500 readings.');

        return DB::transaction(function () use ($organization, $actor, $name, $readings) {
            $code = Str::slug($name);
            $code = preg_match('/^[a-z0-9]/', $code) ? $code : 'device-type';
            $base = $code;
            for ($n = 2; DeviceProfile::where('organization_id', $organization->id)->where('code', $code)->exists(); $n++) {
                $code = "{$base}-{$n}";
            }
            $profile = app(CreateDeviceProfile::class)->handle($organization, $actor, ['code' => $code, 'name' => $name, 'category' => null]);
            foreach (array_values($readings) as $i => $reading) {
                $values = $this->parameter($reading, $i);
                $errors = app(ProfileConfigurationValidator::class)->errors($values);
                if ($errors !== []) {
                    throw ValidationException::withMessages(collect($errors)->mapWithKeys(fn ($m, $k) => ["readings.{$i}.{$k}" => $m])->all());
                }
                $profile->parameters()->create($values);
            }

            return app(PublishDeviceProfile::class)->handle($profile->fresh(), $actor, $profile->fresh()->draft_revision);
        });
    }

    private function parameter(array $reading, int $order): array
    {
        $key = (string) $reading['key'];
        abort_unless(preg_match('/^[a-zA-Z][a-zA-Z0-9._-]*$/', $key) === 1, 422, "{$key} cannot be a reading key.");
        [$kind, $type] = match ($reading['data_type'] ?? 'number') {
            'boolean' => ['state', 'boolean'],
            'state' => ['state', 'integer'],
            'text' => ['state', 'string'],
            default => ['measurement', 'number'],
        };

        return ['key' => $key, 'label' => Str::limit((string) ($reading['name'] ?? $key), 255, ''), 'kind' => $kind, 'data_type' => $type,
            'unit' => $type === 'number' ? ($reading['unit'] ?? null) : null, 'reports_state' => true, 'accepts_command' => false, 'sort_order' => $order,
            // Only a reading marked as a command accepts one; every other parameter is as before (spec 040 FR-005).
            ...(is_array($reading['command'] ?? null) && $type !== 'string' ? self::commandAttributes($reading, [], $reading['state_names'] ?? null) : [])];
    }

    /**
     * What a command point asks of its parameter: it reports state and accepts commands,
     * and its control starts from the command's limits (a slider for a percentage, a
     * number otherwise, choices for a state). These are display hints: what may be sent
     * is checked against the deployed map (BuildingWrites), and a reading outside the
     * limits stays a good reading.
     *
     * A state's choices are numbers (the server's state indices); `$names` are the server's
     * names for them (Auto, Manual), kept as the parameter's state labels so a control
     * reads Auto, not 0. A label a person already gave stays.
     *
     * @param  list<string|null>|null  $names
     * @return array{reports_state: true, accepts_command: true, display_config: array<string, mixed>}
     */
    private static function commandAttributes(array $reading, array $display, ?array $names = null): array
    {
        $command = $reading['command'];
        if (isset($command['limits'])) {
            $display = [...$display, 'min' => $command['limits'][0], 'max' => $command['limits'][1]];
            if (($reading['unit'] ?? null) === '%') {
                $display['widget'] ??= 'slider';
            }
        }
        if (isset($command['states'])) {
            $values = array_values($command['states']);
            $display = [...$display, 'options' => $values];
            $labels = StateLabels::fromServer($values, $names, is_array($display['states'] ?? null) ? $display['states'] : []);
            if ($labels !== []) {
                $display['states'] = $labels;
            } else {
                unset($display['states']);
            }
        }

        return ['reports_state' => true, 'accepts_command' => true, 'display_config' => $display];
    }

    /**
     * The device type revision a map with command points runs on (spec 040 FR-005): the
     * given one when each command point's parameter already accepts commands with the
     * map's limits, otherwise a new revision published with exactly that change. A device
     * type with unpublished changes is refused, so nothing else is published with it.
     */
    public function deviceTypeFor(DeviceProfileArtifact $artifact, array $map, User $actor, ?AdapterConnection $connection = null): DeviceProfileArtifact
    {
        $readings = collect($map['readings'] ?? [])->filter(fn ($r) => is_array($r['command'] ?? null))->keyBy('key');
        $parameters = collect($artifact->definition['parameters'] ?? [])
            ->filter(fn ($p) => $readings->has($p['key']) && ($p['kind'] ?? null) !== 'derived');
        $names = $connection ? $this->stateNames($connection, $map, $readings, $parameters) : [];
        $changes = [];
        foreach ($parameters as $parameter) {
            $reading = $readings->get($parameter['key']);
            $want = self::commandAttributes($reading, $parameter['display'] ?? [], $names[$parameter['key']] ?? null);
            if (! ($parameter['accepts_command'] ?? false) || ! ($parameter['reports_state'] ?? false) || ($parameter['display'] ?? []) != $want['display_config']) {
                $changes[$parameter['uuid']] = $want;
            }
        }
        if ($changes === []) {
            return $artifact;
        }
        $profile = $artifact->profile;
        $names = $readings->only(collect($artifact->definition['parameters'])->whereIn('uuid', array_keys($changes))->pluck('key'))->pluck('name')->implode(', ');
        abort_unless($artifact->revision === $profile->revision, 422, "Marking {$names} as a command publishes a new revision of the device type {$profile->name}. This data source uses revision {$artifact->revision}; choose revision {$profile->revision} first.");
        abort_unless($profile->status === DeviceProfileStatus::PUBLISHED, 422, "Marking {$names} as a command publishes a new revision of the device type {$profile->name}, which has unpublished changes. Publish or discard them first.");
        $authorization = app(DeviceProfileAuthorization::class);
        $authorization->authorize($actor, DeviceProfilePermission::UPDATE);
        $authorization->authorize($actor, DeviceProfilePermission::PUBLISH);

        return DB::transaction(function () use ($profile, $changes, $actor): DeviceProfileArtifact {
            $draft = app(DeviceProfileAuthoring::class)->mutate($profile, $actor, null, function (DeviceProfile $locked) use ($changes): void {
                foreach ($locked->parameters()->whereIn('uuid', array_keys($changes))->get() as $parameter) {
                    $errors = app(ProfileConfigurationValidator::class)->errors([...$parameter->only(['kind', 'data_type', 'validation_logic', 'reporting_config', 'counter_config']), 'display_config' => $changes[$parameter->uuid]['display_config']]);
                    if ($errors !== []) {
                        throw ValidationException::withMessages(['source.point_map' => "{$parameter->label}: ".collect($errors)->flatten()->first()]);
                    }
                    $parameter->fill($changes[$parameter->uuid])->save();
                }
            }, change: 'parameter.updated')['profile'];

            return app(PublishDeviceProfile::class)->handle($draft, $actor, $draft->draft_revision);
        });
    }

    /**
     * The server's names for the states of each state command whose parameter does not yet
     * label every state it may be set to, by reading key. Asked of the server only then,
     * and an answer it cannot give leaves the numbers unlabelled: saving does not wait on it.
     *
     * @param  Collection<string, array>  $readings  the command readings, by key
     * @param  Collection<int, array>  $parameters  their parameters
     * @return array<string, list<string|null>>
     */
    private function stateNames(AdapterConnection $connection, array $map, Collection $readings, Collection $parameters): array
    {
        $unlabelled = $parameters->contains(function (array $parameter) use ($readings): bool {
            $states = $readings[$parameter['key']]['command']['states'] ?? null;

            return is_array($states) && collect($states)->contains(fn ($state) => StateLabels::for($parameter['display'] ?? [], $state) === null);
        });
        if (! $unlabelled) {
            return [];
        }
        try {
            $points = $this->commandPointsOf($connection, $map);
        } catch (Throwable) {
            return [];
        }

        return collect($points)->map(fn ($point) => is_array($point['states'] ?? null) ? $point['states'] : null)->filter()->all();
    }

    /**
     * A source's mappings when it is activated or carried to a new revision: one for each
     * reading it has reported, and a command metric (the reading's own) where the deployed
     * map marks the reading as a command and its parameter accepts one.
     *
     * @param  Collection<int, string>  $reported  the metric names of the source's birth
     * @return list<array{parameter_uuid: string, metric: string, conversion_mode: 'none', command_metric?: string}>
     */
    public static function mappings(DeviceProfileArtifact $artifact, Collection $reported, array $map = []): array
    {
        $commands = self::commands($map);

        return collect($artifact->definition['parameters'])
            ->filter(fn ($p) => ($p['reports_state'] ?? false) && $p['kind'] !== 'derived' && $reported->contains($p['key']))
            ->map(fn ($p) => ['parameter_uuid' => $p['uuid'], 'metric' => $p['key'], 'conversion_mode' => 'none',
                ...(isset($commands[$p['key']]) && ($p['accepts_command'] ?? false) ? ['command_metric' => $p['key']] : [])])
            ->values()->all();
    }

    /** The point map a data source runs: its applied revision's; empty for another kind of source. */
    public static function appliedMap(DeviceAdapter $adapter): array
    {
        $definition = $adapter->applied_revision_uuid ? AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->value('definition') : null;

        return ($definition['source']['type'] ?? null) === 'opcua' ? ($definition['source']['point_map'] ?? []) : [];
    }

    /**
     * After a revision is deployed, the devices already collected through the data source
     * follow its command points (spec 040 US1 scenario 4): a device whose configuration
     * commands other readings than the map marks, or runs an older revision of the device
     * type while the map has command points, is reconfigured as an activation would
     * configure it. A device someone is editing, moving or commanding is left for later
     * and named in the log; a device in another organization is its own organization's.
     *
     * @return array{carried: int, waiting: list<string>}
     */
    public function carryCommands(DeviceAdapter $adapter, AdapterRevision $revision, int $actor): array
    {
        $map = $revision->definition['source']['point_map'] ?? [];
        $artifact = DeviceProfileArtifact::where('uuid', $revision->definition['artifact_uuid'])->firstOrFail();
        $carried = 0;
        $waiting = [];
        $devices = Device::whereIn('id', DeviceInstallation::whereIn('device_adapter_candidate_id', $adapter->candidates()->select('id'))->whereNull('ended_at')->select('device_id'))
            ->where('organization_id', $adapter->organization_id)->where('lifecycle', 'active')->whereNotNull('applied_configuration_uuid')->get();
        foreach ($devices as $device) {
            $outcome = $this->carryDevice($adapter, $device, $artifact, $map, $actor);
            $carried += $outcome === true ? 1 : 0;
            if ($outcome === null) {
                $waiting[] = $device->uuid;
            }
        }

        return ['carried' => $carried, 'waiting' => $waiting];
    }

    /**
     * When a collected device's source announces a new birth, it follows its data source's
     * deployed command points (spec 040). A deployment carries each device with the
     * readings its last birth named, so a reading the same revision adds is reported only
     * after it, when the adapter starts again: the device is carried again then, so a point
     * added and marked as a command in one save becomes commandable without another deploy.
     */
    public function carryAfterBirth(Device $device): void
    {
        $installation = DeviceInstallation::where('device_id', $device->id)->whereNull('ended_at')->first();
        $adapter = $installation ? AdapterCandidate::find($installation->device_adapter_candidate_id)?->adapter : null;
        $revision = $adapter?->applied_revision_uuid ? AdapterRevision::where('uuid', $adapter->applied_revision_uuid)->first() : null;
        $map = ($revision?->definition['source']['type'] ?? null) === 'opcua' ? ($revision->definition['source']['point_map'] ?? []) : [];
        if ($map === [] || self::commands($map) === [] || $device->lifecycle !== 'active' || ! $device->applied_configuration_uuid) {
            return;
        }
        $artifact = DeviceProfileArtifact::where('uuid', $revision->definition['artifact_uuid'])->first();
        // Done for whoever deployed the revision, as the deployment's own carrying is; else whoever saved it.
        $actor = AdapterOperation::where('device_adapter_id', $adapter->id)->where('revision_uuid', $revision->uuid)->where('status', 'applied')->latest('id')->value('created_by') ?? $revision->created_by;
        if ($artifact) {
            $this->carryDevice($adapter, $device, $artifact, $map, (int) $actor);
        }
    }

    /**
     * Reconfigures one device for the revision's command points as an activation would.
     *
     * @return bool|null true when carried, false when it already follows them, null when it waits (logged)
     */
    private function carryDevice(DeviceAdapter $adapter, Device $device, DeviceProfileArtifact $artifact, array $map, int $actor): ?bool
    {
        $applied = $device->configurations()->where('uuid', $device->applied_configuration_uuid)->first();
        if (! $applied || ! $device->candidate) {
            return false;
        }
        $parameters = collect($artifact->definition['parameters'])->keyBy('uuid');
        $commands = self::commands($map);
        $commanding = fn (array $mappings) => collect($mappings)->filter(fn ($m) => filled($m['command_metric'] ?? null))->pluck('parameter_uuid')->sort()->values()->all();
        $wanted = self::mappings($artifact, collect($device->candidate->metrics)->pluck('name'), $map);
        $sameType = ($applied->definition['profile_artifact_uuid'] ?? null) === $artifact->uuid;
        if ($commanding($applied->definition['mappings'] ?? []) === $commanding($wanted) && ($commands === [] || $sameType)) {
            return false;
        }
        // Mappings a person chose are kept; a reading they have not mapped is added as an activation would.
        $kept = collect($applied->definition['mappings'] ?? [])->filter(fn ($m) => $parameters->has($m['parameter_uuid']))->keyBy('parameter_uuid');
        $mappings = collect($wanted)->map(function (array $mapping) use ($kept) {
            $own = $kept->get($mapping['parameter_uuid']);

            return $own ? [...array_intersect_key($own, array_flip(['parameter_uuid', 'metric', 'conversion_mode', 'ingress_conversion'])), 'command_metric' => isset($mapping['command_metric']) ? $own['metric'] : null] : $mapping;
        })->values()->all();
        $service = app(DeviceConfigurationService::class);
        try {
            $draft = ['artifact_uuid' => $artifact->uuid, 'candidate_uuid' => $device->candidate->uuid, 'birth_revision' => $device->candidate->birth_revision, 'mappings' => $mappings];
            $saved = $service->saveDraft($device, $draft, $device->draft_revision, $actor);
            $service->activate($saved, $saved->draft_revision, $actor);

            return true;
        } catch (HttpExceptionInterface|ValidationException $exception) {
            Log::warning("A device keeps its configuration after its data source's command points changed.", ['adapter_uuid' => $adapter->uuid, 'device_uuid' => $device->uuid, 'reason' => $exception->getMessage()]);

            return null;
        }
    }

    /** "Reading 4 (occupancy): " for a pointer into the map, so the person knows which. */
    private function where(array $map, string $pointer): string
    {
        if (preg_match('#^/(readings|equipment)/(\d+)#', $pointer, $m) !== 1) {
            return '';
        }
        $item = $map[$m[1]][(int) $m[2]] ?? [];
        $name = $m[1] === 'readings' ? ($item['key'] ?? null) : ($item['display_name'] ?? null);

        return ($m[1] === 'readings' ? 'Reading ' : 'Equipment ').((int) $m[2] + 1).(is_string($name) && $name !== '' ? " ({$name})" : '').': ';
    }

    private function schemaMessage(string $keyword, array $missing): string
    {
        return match ($keyword) {
            'required' => 'Missing '.implode(', ', $missing).'.',
            'pattern' => 'This is not in the expected form.',
            'minItems' => 'Add at least one.',
            'maxItems' => 'There are too many.',
            'minimum', 'maximum' => 'This is out of range.',
            'enum', 'const' => 'This is not one of the allowed values.',
            'type' => 'This has the wrong type.',
            'additionalProperties' => 'This has a field the point map does not have.',
            default => 'This is not a valid point map.',
        };
    }
}
