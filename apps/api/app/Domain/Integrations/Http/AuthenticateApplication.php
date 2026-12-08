<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Http;

use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Shared\Models\Organization;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Laravel\Sanctum\PersonalAccessToken;

final class AuthenticateApplication
{
    /**
     * Requests per minute per application, on top of the route's per-address limit.
     * The public contract states it (App\Support\Contract\SecurityTransformer).
     */
    public const REQUESTS_PER_MINUTE = 60;

    /**
     * `$people` is `partner` on a read that a partner application may also make with a
     * person's token (ADR-033): the read then runs with the application's grant and
     * abilities, and may add what that person could do.
     */
    public function handle(Request $request, Closure $next, string $ability, ?string $people = null)
    {
        // Neither cookies nor personal user tokens grant machine access.
        $plain = $request->bearerToken();
        // A Passport access token is a JWT; an application token is `id|secret`.
        if ($people === 'partner' && is_string($plain) && substr_count($plain, '.') === 2) {
            return app(AuthenticatePartner::class)->handle($request, function (Request $request) use ($ability, $next) {
                $application = $request->attributes->get('integration_application');
                abort_unless(in_array($ability, $application->abilities, true), 403, 'Application ability is not granted.');
                $request->attributes->set('integration_abilities', $application->abilities);

                return $next($request);
            });
        }
        abort_unless($plain && strlen($plain) <= 256, 401, 'Application token required.');
        // Sanctum finds an `id|secret` token by its id: an id that is no number is no
        // token, where PostgreSQL would refuse to compare it.
        $id = strstr($plain, '|', true);
        $token = $id !== false && ! ctype_digit($id) ? null : PersonalAccessToken::findToken($plain);
        $application = $token?->tokenable;
        abort_unless($application instanceof IntegrationApplication && ! $application->revoked_at && $token->expires_at && $token->expires_at->isFuture(), 401, 'Application token is invalid or expired.');
        $organization = $request->route('organization');
        abort_unless($organization instanceof Organization && $organization->id === $application->organization_id, 404);
        abort_unless(in_array($ability, $application->abilities, true) && in_array($ability, $token->abilities, true), 403, 'Application ability is not granted.');
        if ($ability === 'events:read') {
            $canReadEvents = collect(['alerts:read', 'geofences:read'])->contains(fn ($required) => in_array($required, $application->abilities, true) && in_array($required, $token->abilities, true));
            abort_unless($canReadEvents, 403, 'Alert or geofence read access is required for the event feed.');
        }
        if ($ability === 'geofences:activate') {
            abort_unless(in_array('geofences:manage', $application->abilities, true) && in_array('geofences:manage', $token->abilities, true), 403, 'Geofence management access is required for activation.');
        }
        if ($ability === 'telemetry:stream') {
            abort_unless(in_array('telemetry:read', $application->abilities, true) && in_array('telemetry:read', $token->abilities, true), 403, 'Telemetry read access is required for the stream.');
        }
        $key = 'integration-application:'.$application->uuid;
        if (! RateLimiter::attempt($key, self::REQUESTS_PER_MINUTE, fn () => true, 60)) {
            return response()->json(['message' => 'Application rate limit exceeded.'], 429)->header('Retry-After', (string) RateLimiter::availableIn($key));
        }
        $request->attributes->set('integration_application', $application);
        // What this request may do: the abilities both the application and its token hold.
        $request->attributes->set('integration_abilities', array_values(array_intersect($application->abilities, $token->abilities ?? [])));
        $token->forceFill(['last_used_at' => now()])->save();

        // Set on the header bag so a streamed response (spec 030) carries it as JSON does.
        $response = $next($request);
        $response->headers->set('Cache-Control', 'no-store');

        return $response;
    }
}
