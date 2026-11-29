<?php

declare(strict_types=1);

namespace App\Domain\Administration\Http\Controllers;

use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * An organization's switch for writing to a building's server (spec 040, ADR-056): one
 * of three, with the deployment's and each connection's. Platform staff only, off by
 * default, and each change is logged with who made it (FR-008, FR-009).
 */
final class PlatformOrganizationBuildingWritesController
{
    public function show(Organization $organization): array
    {
        Gate::authorize(PlatformAdministrationPermission::MANAGE_ORGANIZATIONS->value);

        return ['data' => $this->view($organization)];
    }

    public function update(Request $request, Organization $organization): array
    {
        Gate::authorize(PlatformAdministrationPermission::MANAGE_ORGANIZATIONS->value);
        $enabled = (bool) $request->validate(['enabled' => 'required|boolean'])['enabled'];
        if ((bool) $organization->building_writes_enabled !== $enabled) {
            $organization->forceFill(['building_writes_enabled' => $enabled])->save();
            ActivityLog::record($enabled ? 'organization.building_writes_turned_on' : 'organization.building_writes_turned_off', $organization, $request->user(), $organization);
            // Each connection's adapters gain or lose the write sign-in with the switch.
            foreach (AdapterConnection::where('organization_id', $organization->id)->whereNotNull('write_identity')->get() as $connection) {
                app(BuildingWrites::class)->redeploy($connection, (int) $request->user()->id);
            }
        }

        return ['data' => $this->view($organization)];
    }

    /** @return array{enabled: bool, deployment_enabled: bool} */
    private function view(Organization $organization): array
    {
        return ['enabled' => (bool) $organization->building_writes_enabled, 'deployment_enabled' => (bool) config('adapters.building_writes_enabled')];
    }
}
