<?php

declare(strict_types=1);

namespace App\Domain\Administration\Http\Controllers;

use App\Domain\Administration\Services\OrganizationAdministrationAuthorization;
use App\Domain\Audit\Services\ActivityChanges;
use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use App\Domain\Shared\Permissions\OrganizationPermission;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;

/**
 * An organization renames itself. People who may update the organization change its
 * name; its slug, billing account and past billing assignments keep theirs.
 */
final class OrganizationNameController
{
    public function __construct(private readonly OrganizationAdministrationAuthorization $authorization) {}

    public function update(Request $request, Organization $organization): JsonResponse
    {
        /** @var User $actor */
        $actor = $request->user();
        $allowed = $this->authorization->allows($actor, $organization, OrganizationPermission::UPDATE->value);
        // Someone outside the organization learns nothing about it.
        abort_unless($allowed || $actor->organizations()->whereKey($organization->getKey())->exists(), 404);
        abort_unless($allowed, 403);

        $request->merge(['name' => is_string($request->input('name')) ? trim($request->input('name')) : $request->input('name')]);
        $name = $request->validate(['name' => ['required', 'string', 'max:255']])['name'];

        DB::transaction(function () use ($organization, $actor, $name): void {
            $organization->name = $name;
            if (! $organization->isDirty('name')) {
                return;
            }
            $organization->save();
            ActivityLog::record('organization.updated', $organization, $actor, $organization, [], ActivityChanges::saved($organization, ['name']));
        });

        return response()->json(['data' => ['uuid' => $organization->uuid, 'name' => $organization->name]]);
    }
}
