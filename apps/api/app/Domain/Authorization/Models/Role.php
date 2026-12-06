<?php

declare(strict_types=1);

namespace App\Domain\Authorization\Models;

use App\Domain\Shared\Models\Organization;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\Relation;
use Spatie\Permission\Models\Permission;
use Spatie\Permission\Models\Role as SpatieRole;

/**
 * @property int|null $organization_id
 * @property Organization|null $organization
 * @property string $display_name
 * @property bool $is_default
 */
class Role extends SpatieRole
{
    /**
     * @return BelongsTo<Organization, $this>
     */
    public function organization(): BelongsTo
    {
        return $this->belongsTo(Organization::class);
    }

    /**
     * Puts a role's permissions in the order every answer lists them: by group, then
     * name, rather than as the rows happen to be stored.
     *
     * @param  Builder<Permission>|Relation<Permission, Role, mixed>  $query
     */
    public static function permissionsInOrder(Builder|Relation $query): void
    {
        $query->orderBy('permissions.group')->orderBy('permissions.name');
    }
}
