<?php

declare(strict_types=1);

namespace App\Domain\Devices\Services;

use App\Domain\Automation\Models\Alert;
use App\Domain\Automation\Models\Workflow;
use App\Domain\Automation\Notifications\AlertTransitionNotification;
use App\Domain\DeviceAdapters\Models\AdapterCandidate;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\DeviceProfiles\Support\StateLabels;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Devices\Models\DeviceConfiguration;
use App\Domain\Devices\Models\DeviceOverride;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Carbon\CarbonImmutable;
use Illuminate\Http\Exceptions\HttpResponseException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * What is out of automatic, by whom and until when (spec 040 FR-018 to FR-021).
 *
 * An override point is a command point whose map names the value that means automatic.
 * A command observed off that value opens an override; one observed on it closes it. An
 * override with a duration is released by the platform when the duration ends: one
 * command, sent once, for the person who made the override. A release that fails marks
 * the override and raises an alert, and nothing tries again until a person asks. A point
 * that reads off automatic with no override of the platform's is listed as made at the
 * building, and is never released by the platform on its own.
 */
final class Overrides
{
    /** What a person is offered (FR-019). */
    public const DURATIONS = ['one_hour', 'four_hours', 'next_morning', 'until_released'];

    /** A time of the caller's own, such as an automation's grant names. */
    public const CUSTOM = 'custom';

    /** "The next morning" ends at this hour where the device is. */
    public const MORNING_HOUR = 6;

    private const SETTLED = ['observed', 'already_at_target'];

    private const LOST = ['failed', 'timed_out', 'uncertain', 'cancelled'];

    /**
     * The override points of a device, by reading key; empty for a device that is not
     * collected from a building's server.
     *
     * @return array<string, array{automatic: mixed, state_key: string}>
     */
    public function points(Device $device): array
    {
        $adapter = app(BuildingWrites::class)->adapterOf($device);

        return $adapter ? self::pointsOf(PointMaps::appliedMap($adapter)) : [];
    }

    /** @return array<string, array{automatic: mixed, state_key: string}> */
    private static function pointsOf(array $map): array
    {
        $points = [];
        foreach (PointMaps::commands($map) as $key => $command) {
            if (is_array($command['override'] ?? null) && array_key_exists('automatic', $command['override'])) {
                $points[$key] = ['automatic' => $command['override']['automatic'], 'state_key' => (string) ($command['state_key'] ?? $key)];
            }
        }

        return $points;
    }

    /** When an override made now with this duration is released; null for until released. */
    public function releaseAt(Device $device, string $duration, ?CarbonImmutable $now = null): ?CarbonImmutable
    {
        $now ??= CarbonImmutable::now();

        return match ($duration) {
            'one_hour' => $now->addHour(),
            'four_hours' => $now->addHours(4),
            'next_morning' => self::nextMorning($now, $device->reportingTimezone()),
            default => null,
        };
    }

    private static function nextMorning(CarbonImmutable $now, string $zone): CarbonImmutable
    {
        $local = $now->setTimezone($zone);
        $morning = $local->setTime(self::MORNING_HOUR, 0);

        return ($morning->greaterThan($local) ? $morning : $morning->addDay())->utc();
    }

    /**
     * What a command keeps about the override it makes. A command that takes an override
     * point off automatic lasts as long as asked, or as long as the organization offers
     * first; any other command takes no duration.
     *
     * @param  array{duration?: string, release_at?: string}|null  $asked
     * @return array{override_duration?: string, override_release_at?: ?CarbonImmutable}
     */
    public function forCommand(Device $device, DeviceConfiguration $configuration, string $parameterUuid, mixed $value, ?array $asked): array
    {
        $point = $this->points($device)[self::keyOf($configuration, $parameterUuid) ?? ''] ?? null;
        if (! $point || self::same($value, $point['automatic'])) {
            if ($asked) {
                throw ValidationException::withMessages(['override' => 'A duration is for a command that takes equipment out of automatic.']);
            }

            return [];
        }
        if (isset($asked['release_at'])) {
            return ['override_duration' => self::CUSTOM, 'override_release_at' => CarbonImmutable::parse($asked['release_at'])->utc()];
        }
        $duration = $asked['duration'] ?? (string) Organization::whereKey($device->organization_id)->value('override_default_duration');
        $duration = in_array($duration, self::DURATIONS, true) ? $duration : 'four_hours';

        return ['override_duration' => $duration, 'override_release_at' => $this->releaseAt($device, $duration)];
    }

    /**
     * Refuses a person's command that would release an override somebody else made,
     * unless they may release other people's (spec 040, Who may do what).
     */
    public function authorizeCommand(User $user, Organization $organization, Device $device, string $parameterUuid, mixed $value): void
    {
        $open = DeviceOverride::where('device_id', $device->id)->where('parameter_uuid', $parameterUuid)->whereNull('released_at')->first();
        if (! $open || $open->made_by === $user->id || ! self::same($value, $open->automatic)) {
            return;
        }
        if (! app(DeviceAuthorization::class)->capabilities($user, $organization)[strtolower(DevicePermission::RELEASE_OVERRIDE->name)]) {
            throw new HttpResponseException(response()->json(['reason' => 'not_your_override', 'message' => 'Somebody else made this override. Releasing it needs the permission to release overrides others made.'], 403));
        }
    }

    /**
     * After a command reached an outcome: opens, moves or closes the override of its
     * point, and marks a release of the platform's that did not arrive. Called inside the
     * transaction that stored the outcome.
     */
    public function settled(DeviceCommand $command): void
    {
        $open = DeviceOverride::where('device_id', $command->device_id)->where('parameter_uuid', $command->parameter_uuid)->whereNull('released_at')->lockForUpdate()->first();
        $key = self::keyOf($command->configuration, $command->parameter_uuid);
        $point = $key === null ? null : ($this->points($command->device)[$key] ?? null);
        if (! $point && ! $open) {
            return;
        }
        $automatic = $point ? $point['automatic'] : $open->automatic;
        $releases = self::same($command->value, $automatic);
        if (in_array($command->status, self::LOST, true)) {
            // Only the platform's own release leaves a mark: a person saw theirs fail.
            if ($open && $releases && $open->release_command_id === $command->id && $open->release_failed_at === null) {
                $this->failed($open, $command->diagnostic ?: 'The release did not reach an outcome.');
            }

            return;
        }
        if (! in_array($command->status, self::SETTLED, true)) {
            return;
        }
        if ($releases) {
            if ($open) {
                $this->close($open, $command->origin === 'override_release' ? 'duration' : 'released', $command->origin === 'override_release' ? null : $command->created_by);
            }

            return;
        }
        // An automation's override is its approver's, listed with the automation (FR-034).
        $made = ['device_command_id' => $command->id, 'made_by' => $command->created_by, 'automation_workflow_id' => $command->automation_workflow_id, 'value' => $command->value, 'automatic' => $automatic,
            'release_at' => $command->override_release_at, 'release_command_id' => null, 'release_failed_at' => null, 'release_failure' => null];
        if ($open) {
            // The newest command is the override now: its value, its person and its duration.
            $open->update($made);
            $this->clearAlert($open);
            DeviceAudit::record('override.changed', $open->organization_id, $command->created_by, $open->uuid, ['device_uuid' => $command->device->uuid, 'parameter_key' => $open->parameter_key, 'value' => $command->value, 'release_at' => $command->override_release_at?->toJSON()]);

            return;
        }
        $override = DeviceOverride::create([...$made, 'organization_id' => $command->device->organization_id, 'device_id' => $command->device_id,
            'parameter_uuid' => $command->parameter_uuid, 'parameter_key' => (string) $key, 'started_at' => $command->completed_at ?? now()]);
        DeviceAudit::record('override.started', $override->organization_id, $command->created_by, $override->uuid, ['device_uuid' => $command->device->uuid, 'parameter_key' => $override->parameter_key, 'value' => $command->value, 'release_at' => $command->override_release_at?->toJSON()]);
    }

    /**
     * Releases the overrides whose duration ended: one command each, sent once (FR-019,
     * FR-020), and settles releases whose outcome never arrived. Returns how many
     * releases were sent.
     */
    public function releaseDue(): int
    {
        $sent = 0;
        foreach (DeviceOverride::whereNull('released_at')->whereNotNull('release_at')->where('release_at', '<=', now())
            ->whereNull('release_command_id')->whereNull('release_failed_at')->orderBy('release_at')->limit(500)->pluck('id') as $id) {
            $sent += $this->releaseOne($id) ? 1 : 0;
        }
        // A release whose outcome the runtime never reported becomes uncertain once its
        // deadline passed, as any command does, and then counts as not released.
        foreach (DeviceOverride::whereNull('released_at')->whereNotNull('release_command_id')->whereNull('release_failed_at')->limit(500)->get() as $override) {
            DB::transaction(function () use ($override): void {
                $device = Device::whereKey($override->device_id)->lockForUpdate()->first();
                if (! $device) {
                    return;
                }
                app(DeviceCommandService::class)->expire($device);
                // Ended some other way than by the runtime's word, as at a deactivation.
                $command = DeviceCommand::find($override->release_command_id);
                if ($command && in_array($command->status, [...self::SETTLED, ...self::LOST], true)) {
                    $this->settled($command);
                }
            });
        }

        return $sent;
    }

    /** When the next override falls due, among those still waiting for their time; null when none does. */
    public function nextDue(): ?CarbonImmutable
    {
        $next = DeviceOverride::whereNull('released_at')->whereNotNull('release_at')->where('release_at', '>', now())
            ->whereNull('release_command_id')->whereNull('release_failed_at')->min('release_at');

        return $next === null ? null : CarbonImmutable::parse($next);
    }

    private function releaseOne(int $id): bool
    {
        return DB::transaction(function () use ($id): bool {
            $override = DeviceOverride::whereKey($id)->lockForUpdate()->first();
            if (! $override || $override->released_at || $override->release_command_id || $override->release_failed_at || ! $override->release_at?->isPast()) {
                return false;
            }
            $device = Device::with('organization')->findOrFail($override->device_id);
            try {
                // A savepoint of its own: a refusal undoes what preparing the command wrote, and the mark below still commits.
                $command = DB::transaction(fn () => app(DeviceCommandService::class)->send($device, [
                    'configuration_uuid' => (string) $device->applied_configuration_uuid, 'parameter_uuid' => $override->parameter_uuid,
                    'idempotency_key' => self::releaseKey($override), 'value' => $override->automatic, 'origin' => 'override_release',
                ], (int) ($override->made_by ?? $override->command?->created_by ?? 0)));
            } catch (Throwable $error) {
                $this->failed($override, self::words($error));

                return false;
            }
            $override = $override->fresh();
            // Already on automatic settles at once, and has closed the override.
            if ($override->released_at === null) {
                $override->update(['release_command_id' => $command->id]);
            }
            DeviceAudit::record('override.release_sent', $override->organization_id, null, $override->uuid, ['device_uuid' => $device->uuid, 'parameter_key' => $override->parameter_key, 'command_uuid' => $command->uuid, 'for_user_id' => $override->made_by]);

            return true;
        });
    }

    /** One release command an override and a release time, however often the job runs. */
    private static function releaseKey(DeviceOverride $override): string
    {
        $hash = md5('override-release:'.$override->uuid.':'.$override->release_at?->getTimestamp());

        return sprintf('%s-%s-4%s-8%s-%s', substr($hash, 0, 8), substr($hash, 8, 4), substr($hash, 13, 3), substr($hash, 17, 3), substr($hash, 20, 12));
    }

    private static function words(Throwable $error): string
    {
        if ($error instanceof HttpResponseException) {
            $message = json_decode((string) $error->getResponse()->getContent(), true)['message'] ?? null;
        } elseif ($error instanceof ValidationException) {
            $message = collect($error->errors())->flatten()->first();
        } elseif ($error instanceof HttpExceptionInterface) {
            $message = $error->getMessage();
        } else {
            report($error);
            $message = null;
        }

        return Str::limit(is_string($message) && $message !== '' ? $message : 'The release could not be sent.', 480, '');
    }

    /**
     * A person releases an override: the automatic value, sent as their own command.
     * Works for an override made at the building too, which has no row.
     */
    public function release(Organization $organization, Device $device, string $parameterUuid, User $actor): DeviceCommand
    {
        $configuration = $device->configurations()->where('uuid', $device->applied_configuration_uuid)->first();
        abort_unless($configuration, 409, 'The device has no applied configuration.');
        $open = DeviceOverride::where('device_id', $device->id)->where('parameter_uuid', $parameterUuid)->whereNull('released_at')->first();
        $point = $this->points($device)[self::keyOf($configuration, $parameterUuid) ?? ''] ?? null;
        abort_unless($point || $open, 422, 'This parameter is not an override point.');
        $this->authorizeCommand($actor, $organization, $device, $parameterUuid, $point ? $point['automatic'] : $open->automatic);
        $command = app(DeviceCommandService::class)->send($device, ['configuration_uuid' => $configuration->uuid, 'parameter_uuid' => $parameterUuid,
            'idempotency_key' => (string) Str::uuid(), 'value' => $point ? $point['automatic'] : $open->automatic], $actor->id);
        if ($open) {
            DeviceAudit::record('override.release_asked', $open->organization_id, $actor->id, $open->uuid, ['device_uuid' => $device->uuid, 'parameter_key' => $open->parameter_key, 'command_uuid' => $command->uuid]);
        }

        return $command;
    }

    private function close(DeviceOverride $override, string $ended, ?int $by, ?CarbonImmutable $at = null): void
    {
        $override->update(['released_at' => $at ?? now(), 'ended' => $ended, 'released_by' => $by]);
        $this->clearAlert($override);
        DeviceAudit::record('override.ended', $override->organization_id, $by, $override->uuid, ['device_uuid' => $override->device->uuid, 'parameter_key' => $override->parameter_key, 'ended' => $ended]);
    }

    /** The platform's release did not arrive: the override stays listed, and people are told (FR-020). */
    private function failed(DeviceOverride $override, string $why): void
    {
        $override->update(['release_failed_at' => now(), 'release_failure' => Str::limit($why, 480, '')]);
        $device = $override->device;
        $alert = Alert::firstOrCreate(['episode_key' => self::alertKey($override)], [
            'organization_id' => $override->organization_id, 'kind' => Alert::OVERRIDE_UNRELEASED, 'severity' => 'warning', 'episode' => 1,
            'subject_device_id' => $device->id, 'activated_at' => now(), 'cause' => 'release_failed',
        ]);
        if ($alert->wasRecentlyCreated) {
            $alert->devices()->attach([$device->id]);
            $bell = ['organization_uuid' => (string) Organization::whereKey($override->organization_id)->value('uuid'), 'alert_uuid' => (string) $alert->uuid, 'episode' => 1,
                'transition' => 'activated', 'occurred_at' => CarbonImmutable::now()->utc()->toIso8601ZuluString(), 'kind' => Alert::OVERRIDE_UNRELEASED,
                'subject' => ['type' => 'device', 'uuid' => $device->uuid, 'name' => $device->name], 'workflow_uuid' => null, 'workflow_name' => null, 'device_uuid' => $device->uuid, 'device_name' => $device->name];
            // The people who can command the device, each with a notification of their own.
            foreach ($this->commanders($device) as $person) {
                $person->notify(new AlertTransitionNotification($bell));
            }
        }
        DeviceAudit::record('override.release_failed', $override->organization_id, null, $override->uuid, ['device_uuid' => $device->uuid, 'parameter_key' => $override->parameter_key, 'why' => $override->release_failure, 'alert_uuid' => $alert->uuid]);
    }

    private function clearAlert(DeviceOverride $override): void
    {
        Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->where('episode_key', 'like', 'override:'.$override->uuid.':%')->whereNull('cleared_at')->update(['cleared_at' => now()]);
    }

    private static function alertKey(DeviceOverride $override): string
    {
        // One alert a release that failed: a later duration of the same override gets its own.
        return 'override:'.$override->uuid.':'.($override->release_at?->getTimestamp() ?? 0);
    }

    /** @return Collection<int, User> */
    private function commanders(Device $device): Collection
    {
        $organization = $device->organization;
        $authorization = app(DeviceAuthorization::class);

        return $organization->users()->get()->filter(fn (User $user) => $authorization->capabilities($user, $organization)[strtolower(DevicePermission::COMMAND->name)])->values();
    }

    /**
     * The organization's overrides, or one device's: the open ones the platform made,
     * then what reads off automatic with no override of the platform's (made at the
     * building, FR-021). An open override whose point reads automatic again, with no
     * command of the platform's on its way, was put back at the building and is closed.
     * With `$ended`, the last hundred that ended instead.
     *
     * @return list<array<string, mixed>>
     */
    public function list(Organization $organization, User $viewer, ?Device $device = null, bool $ended = false): array
    {
        $rows = fn () => DeviceOverride::where('organization_id', $organization->id)->when($device, fn ($q) => $q->where('device_id', $device->id))
            ->with(['device', 'command:id,uuid', 'releaseCommand:id,uuid,status']);
        if ($ended) {
            return $this->views($rows()->whereNotNull('released_at')->orderByDesc('released_at')->limit(100)->get(), [], $organization, $viewer);
        }
        $states = $this->states($organization, $device);
        $open = $rows()->whereNull('released_at')->orderBy('started_at')->get();
        foreach ($open as $override) {
            $state = $states[$override->device_id.'|'.$override->parameter_uuid] ?? null;
            $read = isset($state['read_at']) ? CarbonImmutable::parse($state['read_at']) : null;
            $outstanding = $override->releaseCommand && ! in_array($override->releaseCommand->status, [...self::SETTLED, ...self::LOST], true);
            if ($state && $read && $state['quality'] === 'good' && self::same($state['value'], $override->automatic) && $read->greaterThan($override->updated_at) && ! $outstanding) {
                DB::transaction(function () use ($override, $read): void {
                    $locked = DeviceOverride::whereKey($override->id)->whereNull('released_at')->lockForUpdate()->first();
                    if ($locked) {
                        $this->close($locked, 'building', null, $read);
                    }
                });
            }
        }
        $open = $open->filter(fn (DeviceOverride $override) => $override->fresh()?->released_at === null)->values();
        $known = $open->mapWithKeys(fn (DeviceOverride $override) => [$override->device_id.'|'.$override->parameter_uuid => true]);
        $atBuilding = array_values(array_filter($states, fn (array $state, string $key) => ! $known->has($key) && $state['value'] !== null && in_array($state['quality'], ['good', 'stale'], true) && ! self::same($state['value'], $state['automatic']), ARRAY_FILTER_USE_BOTH));

        return $this->views($open, $atBuilding, $organization, $viewer);
    }

    /**
     * What each override point of the organization's collected devices reads now, keyed
     * "device id|command parameter uuid".
     *
     * @return array<string, array{device: Device, parameter_uuid: string, parameter_key: string, parameter_name: string, automatic: mixed, value: mixed, quality: ?string, observed_at: ?string}>
     */
    private function states(Organization $organization, ?Device $only): array
    {
        $installed = DeviceInstallation::query()->whereNull('ended_at')
            ->whereIn('device_id', Device::where('organization_id', $organization->id)->when($only, fn ($q) => $q->whereKey($only->id))->select('id'))
            ->pluck('device_adapter_candidate_id', 'device_id');
        $adapterOf = AdapterCandidate::whereIn('id', $installed->values()->unique())->pluck('device_adapter_id', 'id');
        $points = DeviceAdapter::whereIn('id', $adapterOf->values()->unique())->whereNotNull('adapter_connection_id')->get()
            ->mapWithKeys(fn (DeviceAdapter $adapter) => [$adapter->id => self::pointsOf(PointMaps::appliedMap($adapter))])->filter();
        $deviceIds = $installed->filter(fn ($candidate) => $points->has($adapterOf[$candidate] ?? 0))->keys();
        $found = [];
        foreach (Device::whereIn('id', $deviceIds)->whereNotNull('applied_configuration_uuid')->orderBy('name')->limit(2000)->get() as $device) {
            $parameters = collect(self::parameters($device->configurations()->where('uuid', $device->applied_configuration_uuid)->first()))->keyBy('key');
            foreach ($points[$adapterOf[$installed[$device->id]]] as $key => $point) {
                $command = $parameters[$key] ?? null;
                $state = $parameters[$point['state_key']] ?? null;
                if ($command && $state) {
                    $found[$device->id.'|'.$command['uuid']] = ['device' => $device, 'parameter_uuid' => $command['uuid'], 'parameter_key' => $key, 'parameter_name' => (string) ($command['label'] ?? $key),
                        'state_uuid' => $state['uuid'], 'display' => is_array($command['display'] ?? null) ? $command['display'] : [], 'automatic' => $point['automatic'], 'value' => null, 'quality' => null, 'observed_at' => null, 'read_at' => null];
                }
            }
        }
        $devices = collect($found)->map(fn (array $entry) => $entry['device'])->unique('id')->values();
        foreach ($devices->chunk(100) as $chunk) {
            try {
                $result = app(RuntimeClient::class)->request('GET', '/internal/measurements/latest-batch', ['organization_uuid' => $organization->uuid, 'devices' => $chunk->pluck('uuid')->implode(',')]);
            } catch (Throwable) {
                // The runtime cannot say: nothing is invented, and what the platform made is still listed.
                continue;
            }
            foreach ($chunk as $device) {
                $readings = collect($result['data'][$device->uuid]['data'] ?? [])->keyBy('parameter_uuid');
                foreach ($found as $at => $entry) {
                    if ($entry['device']->id === $device->id && ($reading = $readings[$entry['state_uuid']] ?? null) && is_scalar($reading['value'] ?? null)) {
                        $found[$at] = [...$entry, 'value' => $reading['value'], 'quality' => $reading['quality'] ?? null, 'observed_at' => $reading['observed_at'] ?? null,
                            // When the platform had it, which is the clock an override's own times are on.
                            'read_at' => $reading['received_at'] ?? $reading['observed_at'] ?? null];
                    }
                }
            }
        }

        return $found;
    }

    /**
     * @param  Collection<int, DeviceOverride>  $rows
     * @param  list<array<string, mixed>>  $atBuilding
     * @return list<array<string, mixed>>
     */
    private function views(Collection $rows, array $atBuilding, Organization $organization, User $viewer): array
    {
        $capabilities = app(DeviceAuthorization::class)->capabilities($viewer, $organization);
        $command = $capabilities[strtolower(DevicePermission::COMMAND->name)];
        $others = $capabilities[strtolower(DevicePermission::RELEASE_OVERRIDE->name)];
        $names = User::whereIn('id', $rows->flatMap(fn (DeviceOverride $override) => [$override->made_by, $override->released_by])->filter()->unique())->pluck('name', 'id');
        $parameters = [];
        $parameter = function (DeviceOverride $override) use (&$parameters): ?array {
            $parameters[$override->device_id] ??= collect(self::parameters($override->device->configurations()->where('uuid', $override->device->applied_configuration_uuid)->first()))->keyBy('uuid');

            return $parameters[$override->device_id][$override->parameter_uuid] ?? null;
        };
        $label = fn (DeviceOverride $override): string => (string) ($parameter($override)['label'] ?? $override->parameter_key);
        // What a person reads for a value (Manual for 1), from the parameter's state labels.
        $display = fn (DeviceOverride $override): array => is_array($parameter($override)['display'] ?? null) ? $parameter($override)['display'] : [];
        $person = fn (?int $id) => $id === null ? null : ['user_id' => $id, 'name' => $names[$id] ?? 'Former user'];
        $automations = Workflow::whereIn('id', $rows->pluck('automation_workflow_id')->filter()->unique())->get(['id', 'uuid', 'name'])->keyBy('id');
        $automation = fn (?int $id) => $id !== null && isset($automations[$id]) ? $automations[$id]->only(['uuid', 'name']) : null;
        $views = $rows->map(fn (DeviceOverride $override) => [
            'uuid' => $override->uuid, 'made' => 'platform', 'device' => $override->device->only(['uuid', 'name']),
            'parameter_uuid' => $override->parameter_uuid, 'parameter_key' => $override->parameter_key, 'parameter_name' => $label($override),
            'value' => $override->value, 'automatic' => $override->automatic,
            'value_label' => StateLabels::for($display($override), $override->value), 'automatic_label' => StateLabels::for($display($override), $override->automatic),
            'made_by' => $person($override->made_by), 'automation' => $automation($override->automation_workflow_id), 'command_uuid' => $override->command?->uuid,
            'started_at' => $override->started_at->toJSON(), 'seen_at' => null, 'release_at' => $override->release_at?->toJSON(),
            'releasing' => $override->release_command_id !== null && $override->release_failed_at === null && $override->released_at === null,
            'release_failed_at' => $override->release_failed_at?->toJSON(), 'release_failure' => $override->release_failure,
            'released_at' => $override->released_at?->toJSON(), 'ended' => $override->ended, 'released_by' => $person($override->released_by),
            'can_release' => $override->released_at === null && ($override->made_by === $viewer->id ? $command : $others),
        ])->all();
        foreach ($atBuilding as $state) {
            $views[] = [
                'uuid' => null, 'made' => 'building', 'device' => $state['device']->only(['uuid', 'name']),
                'parameter_uuid' => $state['parameter_uuid'], 'parameter_key' => $state['parameter_key'], 'parameter_name' => $state['parameter_name'],
                'value' => $state['value'], 'automatic' => $state['automatic'],
                'value_label' => StateLabels::for($state['display'], $state['value']), 'automatic_label' => StateLabels::for($state['display'], $state['automatic']),
                'made_by' => null, 'automation' => null, 'command_uuid' => null,
                'started_at' => null, 'seen_at' => $state['observed_at'], 'release_at' => null, 'releasing' => false,
                'release_failed_at' => null, 'release_failure' => null, 'released_at' => null, 'ended' => null, 'released_by' => null,
                // Nobody of the platform made it: whoever may command the device may put it back.
                'can_release' => $command,
            ];
        }

        return array_values($views);
    }

    /** @return list<array<string, mixed>> */
    private static function parameters(?DeviceConfiguration $configuration): array
    {
        return $configuration ? (json_decode((string) $configuration->definition['profile_canonical_json'], true)['parameters'] ?? []) : [];
    }

    private static function keyOf(?DeviceConfiguration $configuration, string $parameterUuid): ?string
    {
        return collect(self::parameters($configuration))->firstWhere('uuid', $parameterUuid)['key'] ?? null;
    }

    /** Whether two values are the same setting: 0 and 0.0 are, 0 and false are not. */
    public static function same(mixed $a, mixed $b): bool
    {
        if ((is_int($a) || is_float($a)) && (is_int($b) || is_float($b))) {
            return (float) $a === (float) $b;
        }

        return $a === $b;
    }
}
