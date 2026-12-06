<?php

declare(strict_types=1);

namespace App\Domain\Administration\Http\Controllers;

use App\Domain\Administration\Http\Resources\PlatformUserResource;
use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\Shared\Models\User;
use Illuminate\Http\Request;
use Illuminate\Http\Resources\Json\AnonymousResourceCollection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;

final class PlatformUserController
{
    public function index(Request $request): AnonymousResourceCollection
    {
        Gate::authorize(PlatformAdministrationPermission::MANAGE_ORGANIZATIONS->value);

        $search = trim((string) $request->query('search', ''));
        $organization = trim((string) $request->query('organization', ''));
        $perPage = min(max((int) $request->query('per_page', 25), 1), 100);

        $users = User::query()
            ->select('users.*')
            ->addSelect(['passkey_count' => DB::table('passkeys')->selectRaw('count(*)')->whereColumn('passkeys.user_id', 'users.id')])
            ->when($search !== '', function ($query) use ($search): void {
                $query->where(function ($query) use ($search): void {
                    $query->where('name', 'like', "%{$search}%")
                        ->orWhere('email', 'like', "%{$search}%");
                });
            })
            // An organization named by anything but a UUID matches no one; comparing it
            // with the uuid column would fail on PostgreSQL.
            ->when($organization !== '', function ($query) use ($organization): void {
                Str::isUuid($organization)
                    ? $query->whereHas('organizations', fn ($query) => $query->where('uuid', $organization))
                    : $query->whereRaw('false');
            })
            ->with([
                'organizations' => fn ($query) => $query->orderBy('name'),
                'platformRoles' => fn ($query) => $query->orderBy('display_name'),
            ])
            ->orderBy('name')
            ->orderBy('id')
            ->paginate($perPage)
            ->withQueryString();

        return PlatformUserResource::collection($users);
    }
}
