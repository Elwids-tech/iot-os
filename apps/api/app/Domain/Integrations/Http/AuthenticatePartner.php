<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Http;

use App\Domain\Agents\Enums\AccessLevel;
use App\Domain\Agents\Models\AgentConnection;
use App\Domain\Agents\Services\AgentAccess;
use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\RateLimiter;
use Laravel\Passport\AccessToken;
use Spatie\Permission\PermissionRegistrar;
use Symfony\Component\HttpFoundation\Response;

/**
 * A partner application acting for a person (ADR-033). Runs after `auth:partner`, which
 * has validated the Passport bearer; this decides whether its connection may act here:
 * level `operate`, not revoked or idle, its application not revoked and still on this
 * client, the organization in the path, both switches on, and the person still a member.
 * The request then runs as that person in that organization, and every activity it
 * records carries the application (FR-026).
 *
 * An application token is not a Passport bearer, so `auth:partner` refuses it whatever
 * its abilities (FR-025).
 */
final class AuthenticatePartner
{
    public function __construct(private readonly AgentAccess $access) {}

    public function handle(Request $request, Closure $next): Response
    {
        abort_unless($this->access->partnersDeploymentEnabled(), 404, 'Partner applications are not available on this platform.');
        $user = Auth::guard('partner')->user();
        $token = $user instanceof User ? $user->token() : null;
        $clientId = $token instanceof AccessToken ? (string) $token->oauth_client_id : '';
        abort_if($clientId === '', 401, 'A person\'s token for this application is required.');
        $connection = AgentConnection::query()->active()->where('user_id', $user->getKey())->where('oauth_client_id', $clientId)
            ->where('access_level', AccessLevel::OPERATE->value)->with(['organization', 'application'])->first();
        $application = $connection?->application;
        if ($connection === null || $connection->isExpired() || $application === null || $application->revoked_at !== null || (string) $application->oauth_client_id !== $clientId) {
            AgentConnection::revokeTokens((int) $user->getKey(), $clientId);
            abort(401, 'This connection was disconnected or has expired. Ask the person to connect the application again.');
        }
        $organization = $connection->organization;
        $path = $request->route('organization');
        abort_unless($path instanceof Organization && $path->is($organization), 404);
        abort_unless($this->access->partnersEnabled($organization), 403, "Applications acting for a person are switched off for {$organization->name}.");
        abort_unless($user->organizations()->whereKey($organization->getKey())->exists(), 403, "This person is no longer a member of {$organization->name}.");
        foreach (['minute' => [config('agents.rate_per_minute'), 60], 'hour' => [config('agents.rate_per_hour'), 3600]] as $window => [$limit, $decay]) {
            $key = "partner-connection:{$connection->id}:{$window}";
            if (! RateLimiter::attempt($key, (int) $limit, fn () => true, $decay)) {
                return response()->json(['message' => 'Too many requests from this connection.'], 429)->header('Retry-After', (string) RateLimiter::availableIn($key));
            }
        }
        if ($connection->last_used_at === null || $connection->last_used_at->lt(now()->subMinute())) {
            $connection->touchUse();
        }

        $registrar = app(PermissionRegistrar::class);
        $previousTeam = $registrar->getPermissionsTeamId();
        $registrar->setPermissionsTeamId($organization->getKey());
        $user->unsetRelation('roles')->unsetRelation('permissions');
        Auth::shouldUse('partner');
        $request->attributes->set('integration_application', $application);
        $request->attributes->set('partner_connection', $connection);

        try {
            $response = ActivityLog::within(['application' => ['uuid' => (string) $application->uuid, 'name' => (string) $application->name]], fn () => $next($request));
            $response->headers->set('Cache-Control', 'no-store');

            return $response;
        } finally {
            $registrar->setPermissionsTeamId($previousTeam);
            $user->unsetRelation('roles')->unsetRelation('permissions');
        }
    }
}
