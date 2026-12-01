<?php

declare(strict_types=1);

namespace App\Domain\Devices\Services;

use App\Domain\Administration\Services\OrganizationPermissionCeiling;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Shared\Models\Organization;
use Spatie\Permission\Models\Permission;
use Spatie\Permission\PermissionRegistrar;

/**
 * Adds `Adapter.write-access` and `Device.release-override` (spec 040, FR-036 to FR-039)
 * for every guard but `mcp`, as PermissionSeeder does, and lists them with
 * `Device.command` under "Control" on the role page. Organization Admin gets them
 * through the permission ceiling: unrestricted ceilings take them from the catalogue,
 * restricted ceilings stay as their platform administrator left them, and no other
 * role gets them. Idempotent.
 */
final class ControlPermissionBackfill
{
    public function run(): void
    {
        $guards = array_values(array_diff(array_keys(config('auth.guards')), ['mcp', 'partner']));
        foreach (DevicePermission::control() as $permission) {
            foreach ($guards as $guard) {
                Permission::query()->updateOrCreate(
                    ['name' => $permission->value, 'guard_name' => $guard],
                    ['group' => DevicePermission::CONTROL_GROUP],
                );
            }
        }
        app(PermissionRegistrar::class)->forgetCachedPermissions();

        Organization::query()->where('permissions_restricted', false)
            ->each(fn (Organization $organization) => app(OrganizationPermissionCeiling::class)->reconcile($organization));
    }
}
