<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Http;

use App\Domain\Automation\Models\Alert;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Devices\Services\DeviceView;
use App\Domain\Entities\Models\Entity;
use App\Domain\Entities\Models\EntityPlacement;
use App\Domain\Entities\Models\ParameterPlacement;
use App\Domain\Entities\Services\EntityPoints;
use App\Domain\Integrations\Services\AlertSnapshot;
use App\Domain\Integrations\Services\ApplicationGrants;
use App\Domain\Shared\Models\Organization;
use Dedoc\Scramble\Attributes\QueryParameter;
use Illuminate\Http\Request;

final class ReadController
{
    // Scramble does not read the rules in pagination(); these describe them in the
    // public contract (contracts/openapi). Keep them in step with pagination().
    #[QueryParameter('page', description: 'Page number.', type: 'int<1, 100000>', default: 1)]
    #[QueryParameter('per_page', description: 'Items per page.', type: 'int<1, 100>', default: 25)]
    public function devices(Request $request, Organization $organization): array
    {
        $this->pagination($request);
        $page = $this->deviceQuery($request, $organization)->orderBy('id')->paginate($request->integer('per_page', 25));

        return ['data' => $page->getCollection()->map(fn ($device) => $this->deviceView($device)), 'meta' => $this->meta($page)];
    }

    /** The device with its profile, site and parameters (spec 030, FR-014); the list stays as it is. */
    public function device(Request $request, Organization $organization, string $uuid): array
    {
        $device = $this->deviceQuery($request, $organization)->where('uuid', $uuid)->firstOrFail();

        $view = [...$this->deviceView($device), 'profile' => DeviceView::profile($device), 'site' => DeviceView::site($device), 'parameters' => $this->parameters($device)];
        if (in_array('entities:read', $request->attributes->get('integration_abilities', []), true)) {
            $view = [...$view, ...$this->place($device)];
        }
        // Read with a person's token, an application acting for them learns what they
        // could command on this device now (ADR-033, spec 040 FR-029).
        if ($request->attributes->has('partner_connection')) {
            $view['commandable_parameters'] = $this->commandable($request, $organization, $device);
        }

        return ['data' => $view];
    }

    /**
     * Where the device is, for an application that also reads the hierarchy (spec 009,
     * FR-026): its anchor and the points its parameters make, each with its path. Points
     * whose name is taken at their entity are left out, as they have no path of their own.
     *
     * @return array{entity: array{uuid: string, path: string}|null, points: list<array{parameter_uuid: string, leaf_name: string, path: string}>}
     */
    private function place(Device $device): array
    {
        $entity = $device->entity_id === null ? null : Entity::query()->find($device->entity_id, ['id', 'uuid', 'path']);
        $at = EntityPlacement::query()->where('device_id', $device->id)->whereNull('ended_at')->pluck('entity_id')
            ->merge(ParameterPlacement::query()->where('device_id', $device->id)->whereNull('ended_at')->pluck('entity_id'))->unique()->values();
        $paths = Entity::query()->whereIn('id', $at)->pluck('path', 'id');
        $points = collect(app(EntityPoints::class)->at($at->map(fn ($id) => (int) $id)->all()))
            ->filter(fn (array $point) => $point['device']->id === $device->id && $point['state'] === 'placed')
            ->map(fn (array $point) => ['parameter_uuid' => (string) $point['parameter']['uuid'], 'leaf_name' => $point['name'], 'path' => $paths[$point['entity_id']].'/'.$point['name']])
            ->sortBy('path')->values()->all();

        return ['entity' => $entity ? ['uuid' => (string) $entity->uuid, 'path' => (string) $entity->path] : null, 'points' => $points];
    }

    // Scramble does not read the rules in pagination(); these describe them in the
    // public contract (contracts/openapi). Keep them in step with pagination().
    #[QueryParameter('page', description: 'Page number.', type: 'int<1, 100000>', default: 1)]
    #[QueryParameter('per_page', description: 'Items per page.', type: 'int<1, 100>', default: 25)]
    public function alerts(Request $request, Organization $organization): array
    {
        $this->pagination($request);
        $request->validate(['condition' => 'sometimes|in:active,cleared']);
        $query = $this->alertQuery($request, $organization);
        if ($request->input('condition') === 'active') {
            $query->whereNull('cleared_at');
        }
        if ($request->input('condition') === 'cleared') {
            $query->whereNotNull('cleared_at');
        }
        $page = $query->orderBy('id')->paginate($request->integer('per_page', 25));

        return ['data' => $page->getCollection()->map(fn ($alert) => $this->alertView($alert)), 'meta' => $this->meta($page)];
    }

    public function alert(Request $request, Organization $organization, string $uuid): array
    {
        return ['data' => $this->alertView($this->alertQuery($request, $organization)->where('uuid', $uuid)->firstOrFail())];
    }

    /** The granted devices, judged by the one resolver (spec 030); the middleware proved the organization. */
    private function deviceQuery(Request $request, Organization $organization)
    {
        return ApplicationGrants::for($request->attributes->get('integration_application'))->deviceQuery(Device::where('organization_id', $organization->id));
    }

    /** Workflow alerts whose every device is granted: the rule is ApplicationGrant::alertQuery(). */
    private function alertQuery(Request $request, Organization $organization)
    {
        // Workflow alerts only: IntegrationAlert requires a workflow (spec 018, FR-029).
        return ApplicationGrants::for($request->attributes->get('integration_application'))
            ->alertQuery(Alert::where('organization_id', $organization->id)->where('kind', Alert::WORKFLOW))
            ->with(['workflow', 'deployment', 'devices:id,uuid']);
    }

    private function pagination(Request $request): void
    {
        $request->validate(['page' => 'sometimes|integer|min:1|max:100000', 'per_page' => 'sometimes|integer|min:1|max:100']);
    }

    private function meta($page): array
    {
        return ['current_page' => $page->currentPage(), 'last_page' => $page->lastPage(), 'total' => $page->total()];
    }

    private function deviceView(Device $device): array
    {
        return [...$device->only(['uuid', 'code', 'name', 'lifecycle', 'last_seen_at']), 'presence' => DeviceView::presence($device)];
    }

    /**
     * The parameters of the configuration's profile, as the latest read names them
     * (research R9): the name is the profile's label and the decimals its display
     * precision. Empty when the device has no profile revision, never an error.
     *
     * @return list<array<string, mixed>>
     */
    private function parameters(Device $device): array
    {
        $canonical = ($device->appliedConfiguration ?? $device->lastAppliedConfiguration)?->definition['profile_canonical_json'] ?? null;
        $profile = is_string($canonical) ? json_decode($canonical, true) : $canonical;

        return collect(is_array($profile) ? ($profile['parameters'] ?? []) : [])->map(fn (array $parameter) => [
            'uuid' => $parameter['uuid'], 'key' => $parameter['key'], 'name' => $parameter['label'] ?? $parameter['key'],
            'unit' => $parameter['unit'] ?? null, 'data_type' => $parameter['data_type'] ?? null,
            'decimals' => isset($parameter['display']['precision']) ? (int) $parameter['display']['precision'] : null,
            'accepts_command' => (bool) ($parameter['accepts_command'] ?? false), 'reports_state' => (bool) ($parameter['reports_state'] ?? false),
        ])->values()->all();
    }

    /**
     * The parameters the connected person could command on the device now: their
     * permission, a parameter that accepts commands and reports state through the applied
     * mapping, and for a collected device writing on and the point marked a command, with
     * its limits or states.
     *
     * @return list<array{uuid: string, key: string, limits: array{0: int|float, 1: int|float}|null, states: list<int>|null}>
     */
    private function commandable(Request $request, Organization $organization, Device $device): array
    {
        if (! app(DeviceAuthorization::class)->capabilities($request->user(), $organization)['command']
            || $device->lifecycle !== 'active' || ! in_array($device->deployment_status, ['applied', 'failed'], true)) {
            return [];
        }
        $configuration = $device->configurations()->where('uuid', $device->applied_configuration_uuid)->first();
        $canonical = $configuration?->definition['profile_canonical_json'] ?? null;
        $profile = is_string($canonical) ? json_decode($canonical, true) : $canonical;
        $mappings = collect($configuration?->definition['mappings'] ?? []);
        $points = app(BuildingWrites::class)->commandPoints($device);

        return collect(is_array($profile) ? ($profile['parameters'] ?? []) : [])
            ->filter(fn (array $parameter) => ($parameter['accepts_command'] ?? false) && ($parameter['reports_state'] ?? false)
                && ($mappings->firstWhere('parameter_uuid', $parameter['uuid'])['command_metric'] ?? null)
                && ($points === null || isset($points[$parameter['key']])))
            ->map(fn (array $parameter) => [
                'uuid' => $parameter['uuid'], 'key' => $parameter['key'],
                'limits' => $points[$parameter['key']]['limits'] ?? null, 'states' => $points[$parameter['key']]['states'] ?? null,
            ])->values()->all();
    }

    private function alertView(Alert $alert): array
    {
        return AlertSnapshot::of($alert);
    }
}
