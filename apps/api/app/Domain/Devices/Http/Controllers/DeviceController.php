<?php

declare(strict_types=1);

namespace App\Domain\Devices\Http\Controllers;

use App\Domain\Audit\Services\ActivityChanges;
use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Billing\Services\DeviceLimit;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceOnboarding;
use App\Domain\Devices\Models\DeviceOperation;
use App\Domain\Devices\Models\Site;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Devices\Services\DeviceAudit;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Devices\Services\DeviceConfigurationService;
use App\Domain\Devices\Services\DeviceDirectory;
use App\Domain\Devices\Services\DeviceLifecycleService;
use App\Domain\Devices\Services\DeviceReadings;
use App\Domain\Devices\Services\DeviceView;
use App\Domain\Devices\Services\MappingSuggestions;
use App\Domain\Entities\Models\Entity;
use App\Domain\Entities\Permissions\EntityPermission;
use App\Domain\Entities\Services\EntityAuthorization;
use App\Domain\Entities\Services\Placements;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;

final class DeviceController
{
    public function __construct(private readonly DeviceAuthorization $authorization, private readonly DeviceConfigurationService $configuration) {}

    /** List sorts: `?sort=last_seen` ascending, `?sort=-last_seen` descending. */
    private const SORTS = ['name' => 'name', 'code' => 'code', 'last_seen' => 'last_seen_at', 'created' => 'created_at'];

    public function index(Request $request, Organization $organization)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization);
        $filters = $request->validate(['search' => ['nullable', 'string', 'max:255'], 'lifecycle' => ['nullable', Rule::in(DeviceDirectory::LIFECYCLES)], 'status' => ['nullable', 'array'], 'status.*' => [Rule::in(DeviceDirectory::STATUSES)], 'profile_uuid' => ['nullable', 'uuid'], 'site_uuid' => ['nullable', 'uuid'], 'entity_uuid' => ['nullable', 'uuid'], 'gateway_uuid' => ['nullable', 'uuid'], 'tag' => ['nullable', 'string', 'max:32'], 'sort' => ['nullable', Rule::in(array_merge(array_keys(self::SORTS), array_map(fn ($key) => '-'.$key, array_keys(self::SORTS))))], 'page' => ['integer', 'min:1'], 'per_page' => ['integer', 'min:1', 'max:100']]);
        $sort = $filters['sort'] ?? 'name';
        $column = self::SORTS[ltrim($sort, '-')];
        $direction = str_starts_with($sort, '-') ? 'desc' : 'asc';
        $result = app(DeviceDirectory::class)->query($organization, $filters)
            // Never-seen devices sort last either way; id breaks ties so pages never overlap.
            ->when($column === 'last_seen_at', fn ($q) => $q->orderByRaw('CASE WHEN last_seen_at IS NULL THEN 1 ELSE 0 END'))
            ->orderBy($column, $direction)->orderBy('id')->paginate($request->integer('per_page', 25));

        return response()->json(['data' => $result->getCollection()->map(fn ($d) => DeviceView::device($d)), 'meta' => ['current_page' => $result->currentPage(), 'last_page' => $result->lastPage(), 'total' => $result->total(), 'sort' => $sort]]);
    }

    private function fields(Organization $organization, ?Device $device = null): array
    {
        return ['name' => ['required', 'string', 'max:255'], 'code' => ['required', 'string', 'max:128', 'regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/', Rule::unique('devices')->where('organization_id', $organization->id)->ignore($device?->id)], 'serial_number' => ['nullable', 'string', 'max:255'], 'description' => ['nullable', 'string', 'max:5000'],
            // Deprecated: places the device at a site (spec 009). `entity_uuid` places it anywhere that accepts devices.
            'site_uuid' => ['sometimes', 'nullable', 'uuid', 'prohibits:entity_uuid', function (string $attribute, mixed $value, \Closure $fail) use ($organization): void {
                // Looked up only when well formed: PostgreSQL refuses to compare anything
                // else with a uuid column, and the `uuid` rule has already said so.
                if (is_string($value) && Str::isUuid($value) && ! Site::query()->where('organization_id', $organization->id)->where('uuid', $value)->exists()) {
                    $fail('The selected site uuid is invalid.');
                }
            }],
            'entity_uuid' => ['sometimes', 'nullable', 'uuid', function (string $attribute, mixed $value, \Closure $fail) use ($organization): void {
                if (is_string($value) && Str::isUuid($value) && ! Entity::query()->where('organization_id', $organization->id)->where('uuid', $value)->whereNull('archived_at')->exists()) {
                    $fail('The selected entity uuid is invalid.');
                }
            }],
            'tags' => ['sometimes', 'nullable', 'array', 'max:20'], 'tags.*' => ['string', 'min:1', 'max:32'],
            'attributes' => ['sometimes', 'nullable', 'array:'.self::attributeKeys(), 'max:30'],
            'attributes.*' => ['nullable', function (string $attribute, mixed $value, \Closure $fail): void {
                if (! is_string($value) && ! is_int($value) && ! is_float($value) && ! is_bool($value) && $value !== null || is_string($value) && mb_strlen($value) > 255) {
                    $fail('Attribute values are text up to 255 characters, numbers or true/false.');
                }
            }]];
    }

    /**
     * The fields people edit, with the site by name, for the activity log (spec 024).
     *
     * @return array<string, mixed>
     */
    private function described(Device $device): array
    {
        return [
            ...$device->only(['name', 'code', 'serial_number', 'description', 'tags', 'attributes']),
            'site' => $device->site_id === null ? null : Site::query()->whereKey($device->site_id)->value('name'),
        ];
    }

    /** Attribute keys are free-form identifiers; the array rule needs them listed, so accept whatever was sent when every key is valid. */
    private static function attributeKeys(): string
    {
        $attributes = request()->input('attributes');
        $keys = is_array($attributes) ? array_keys($attributes) : [];
        foreach ($keys as $key) {
            if (! is_string($key) || ! preg_match('/^[a-z][a-z0-9_.-]{0,63}$/', $key)) {
                throw ValidationException::withMessages(['attributes' => 'Attribute names start with a lowercase letter and use lowercase letters, digits, dots, dashes or underscores.']);
            }
        }

        return implode(',', $keys) ?: '_';
    }

    /** Placing anywhere but a site also needs `Entity.manage` (spec 009 FR-018); a site keeps `Device.manage`. */
    private function authorizePlace(Request $request, Organization $organization, array $values): void
    {
        if (($values['place'] ?? null) && $request->has('entity_uuid')) {
            app(EntityAuthorization::class)->authorize($request->user(), EntityPermission::MANAGE, $organization);
        }
    }

    /**
     * Takes the place out of the values (a site or an entity, placed once the device is
     * saved) and normalizes tags (trimmed, unique ignoring case).
     */
    private function context(Organization $organization, array $values): array
    {
        foreach (['site_uuid', 'entity_uuid'] as $field) {
            if (array_key_exists($field, $values)) {
                $values['place'] = $values[$field] === null ? null : Entity::query()->where('organization_id', $organization->id)->where('uuid', $values[$field])->firstOrFail();
                unset($values[$field]);
            }
        }
        if (array_key_exists('tags', $values)) {
            $tags = [];
            foreach ($values['tags'] ?? [] as $tag) {
                $tag = trim($tag);
                if ($tag !== '' && ! in_array(mb_strtolower($tag), array_map('mb_strtolower', $tags), true)) {
                    $tags[] = $tag;
                }
            }
            $values['tags'] = $tags;
        }
        if (array_key_exists('attributes', $values)) {
            $values['custom_attributes'] = $values['attributes'] ?? [];
            unset($values['attributes']);
        }

        return $values;
    }

    public function store(Request $request, Organization $organization)
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization);
        $values = $this->context($organization, $request->validate($this->fields($organization)));
        $this->authorizePlace($request, $organization, $values);
        $device = DB::transaction(function () use ($values, $organization, $request) {
            $place = $values['place'] ?? null;
            unset($values['place']);
            $device = Device::create([...$values, 'organization_id' => $organization->id, 'created_by' => $request->user()->id, 'updated_by' => $request->user()->id]);
            if ($place) {
                app(Placements::class)->place($device, $place, $request->user(), log: false);
            }
            DeviceAudit::record('device.registered', $organization->id, $request->user()->id, $device->uuid);

            return $device->refresh();
        });

        return response()->json(['data' => DeviceView::device($device, true)], 201);
    }

    public function show(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);

        return ['data' => DeviceView::device($device, true)];
    }

    public function update(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization, $device);
        $values = $this->context($organization, $request->validate([...$this->fields($organization, $device), 'draft_revision' => ['required', 'integer', 'min:1']]));
        $this->authorizePlace($request, $organization, $values);
        $updated = $this->configuration->locked($device, $values['draft_revision'], function ($locked) use ($values, $request) {
            $before = $this->described($locked);
            $placing = array_key_exists('place', $values);
            $place = $values['place'] ?? null;
            unset($values['place']);
            $locked->fill([...$values, 'draft_revision' => $locked->draft_revision + 1, 'updated_by' => $request->user()->id])->save();
            if ($placing) {
                $place ? app(Placements::class)->place($locked, $place, $request->user(), log: false) : app(Placements::class)->end($locked, $request->user(), log: false);
                $locked->refresh();
            }
            ActivityLog::record('device.updated', $locked->organization_id, $request->user(), $locked, [], ActivityChanges::between($before, $this->described($locked)));

            return $locked;
        });

        return ['data' => DeviceView::device($updated, true)];
    }

    public function archive(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization, $device);
        $revision = $this->revision($request);
        $updated = $this->configuration->locked($device, $revision, function ($locked) use ($request) {
            abort_if($locked->applied_configuration_uuid || $locked->desired_configuration_uuid || $locked->deployment_status === 'pending', 422, 'Deactivate the device and wait for runtime acknowledgement before archiving.');
            $locked->forceFill(['lifecycle' => 'archived', 'reserved_source_uuid' => null, 'draft_revision' => $locked->draft_revision + 1])->save();
            // The source is free for another device: the next adapter deploy stops sending it,
            // and a gateway source can be onboarded again (spec 031, R3 and R7).
            DeviceInstallation::end($locked, 'archived');
            // Its placement ends; it keeps that place as its anchor (spec 009, US2 AS6).
            app(Placements::class)->archived($locked, $request->user());
            DeviceOnboarding::release($locked);
            app(DeviceLimit::class)->release($locked);
            DeviceAudit::record('device.archived', $locked->organization_id, $request->user()->id, $locked->uuid);

            return $locked;
        });

        return ['data' => DeviceView::device($updated, true)];
    }

    public function saveConfiguration(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization, $device);
        $values = $request->validate(['draft_revision' => ['required', 'integer', 'min:1'], 'artifact_uuid' => ['required', 'uuid'], 'candidate_uuid' => ['nullable', 'uuid'], 'birth_revision' => ['nullable', 'integer', 'min:0'], 'mappings' => ['present', 'array', 'max:2000'], 'mappings.*.parameter_uuid' => ['required', 'uuid'], 'mappings.*.metric' => ['required', 'string', 'max:255'], 'mappings.*.conversion_mode' => ['sometimes', 'in:profile,custom,none'], 'mappings.*.ingress_conversion' => ['nullable', 'array:source_unit,multiplier,offset'], 'mappings.*.command_metric' => ['nullable', 'string', 'max:255']]);
        $revision = $values['draft_revision'];
        unset($values['draft_revision']);

        return ['data' => DeviceView::device($this->configuration->saveDraft($device, $values, $revision, $request->user()->id), true)];
    }

    public function validateConfiguration(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization, $device);

        return ['data' => $this->configuration->validate($device, $this->revision($request))];
    }

    public function mappingSuggestions(Request $request, Organization $organization, Device $device): array
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization, $device);
        $values = $request->validate(['artifact_uuid' => ['required', 'uuid']]);

        return ['data' => app(MappingSuggestions::class)->bindings($this->configuration->artifact($device, $values['artifact_uuid']))];
    }

    public function lifecycle(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::ACTIVATE, $organization, $device);
        $input = $request->validate(['operation_uuid' => ['required', 'uuid'], 'target_state' => ['required', Rule::in(['active', 'inactive'])], 'expected_generation' => ['required', 'integer', 'min:0']]);
        $result = app(DeviceLifecycleService::class)->request($device, $input, $request->user()->id);
        $operation = DeviceOperation::where('device_id', $device->id)->where('uuid', $input['operation_uuid'])->firstOrFail();

        return response()->json(['data' => DeviceView::device($result, true), 'operation' => DeviceView::operation($operation)], 202);
    }

    public function operation(Request $request, Organization $organization, Device $device, string $operation)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);
        $record = DeviceOperation::where('device_id', $device->id)->where('uuid', $operation)->firstOrFail();

        return ['data' => DeviceView::device($device->fresh(), true), 'operation' => DeviceView::operation($record)];
    }

    public function activate(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::ACTIVATE, $organization, $device);
        $values = $request->validate(['rollback_configuration_uuid' => ['nullable', 'uuid']]);

        return response()->json(['data' => DeviceView::device($this->configuration->activate($device, $this->revision($request), $request->user()->id, $values['rollback_configuration_uuid'] ?? null), true)], 202);
    }

    public function deactivate(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::ACTIVATE, $organization, $device);

        return response()->json(['data' => DeviceView::device($this->configuration->deactivate($device, $this->revision($request), $request->user()->id), true)], 202);
    }

    public function latest(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);

        return app(DeviceReadings::class)->latest($organization, $device);
    }

    public function history(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);
        $values = $request->validate(['from' => ['required', 'date'], 'to' => ['required', 'date', 'after:from'], 'parameter_uuid' => ['required', 'uuid'], 'max_points' => ['sometimes', 'integer', 'min:10', 'max:1000']]);

        return app(DeviceReadings::class)->history($organization, $device, $values);
    }

    public function historyRecords(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);
        $values = $request->validate([
            'from' => ['required', 'date'],
            'to' => ['required', 'date', 'after:from'],
            'parameter_uuid' => ['required', 'uuid'],
            'limit' => ['sometimes', 'integer', 'min:1', 'max:5000'],
            'page_size' => ['sometimes', 'integer', 'min:1', 'max:100'],
            'cursor' => ['sometimes', 'string', 'max:512'],
        ]);
        $values['limit'] ??= 500;
        $values['page_size'] ??= 50;

        return app(DeviceReadings::class)->records($organization, $device, $values);
    }

    public function stateHistory(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);
        $values = $request->validate([
            'from' => ['required', 'date'],
            'to' => ['required', 'date', 'after:from'],
            'parameter_uuid' => ['required', 'uuid'],
            'max_points' => ['sometimes', 'integer', 'min:10', 'max:500'],
        ]);
        $values['max_points'] ??= 500;

        return app(DeviceReadings::class)->stateHistory($organization, $device, $values);
    }

    /** Counter consumption per calendar bucket, with days and months cut in the given IANA time zone. */
    public function counterIncrease(Request $request, Organization $organization, Device $device)
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);
        $values = $request->validate([
            'from' => ['required', 'date'],
            'to' => ['required', 'date', 'after:from'],
            'parameter_uuid' => ['required', 'uuid'],
            'bucket' => ['required', Rule::in(['15m', '1h', '1d', '1w', '1mo', '1y'])],
            // Defaults to the device's site, then its organization, so totals match for every viewer.
            'timezone' => ['sometimes', 'timezone:all'],
        ]);

        return app(DeviceReadings::class)->increase($organization, $device, $values);
    }

    private function revision(Request $request): int
    {
        return $request->validate(['draft_revision' => ['required', 'integer', 'min:1']])['draft_revision'];
    }
}
