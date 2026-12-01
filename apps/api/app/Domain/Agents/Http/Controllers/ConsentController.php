<?php

declare(strict_types=1);

namespace App\Domain\Agents\Http\Controllers;

use App\Domain\Agents\Enums\AccessLevel;
use App\Domain\Agents\Enums\RevocationReason;
use App\Domain\Agents\Models\AgentConnection;
use App\Domain\Agents\Services\AgentAccess;
use App\Domain\Devices\Services\DeviceAudit;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Laravel\Passport\Bridge\Client as BridgeClient;
use Laravel\Passport\Bridge\Scope;
use Laravel\Passport\Bridge\User as BridgeUser;
use Laravel\Passport\Exceptions\InvalidAuthTokenException;
use Laravel\Passport\Http\Controllers\RetrievesAuthRequestFromSession;
use Laravel\Passport\Passport;
use League\OAuth2\Server\AuthorizationServer;
use League\OAuth2\Server\Exception\OAuthServerException;
use League\OAuth2\Server\RequestTypes\AuthorizationRequest;
use League\OAuth2\Server\RequestTypes\AuthorizationRequestInterface;
use Psr\Http\Message\ResponseInterface;

/**
 * The portal's /connect page. Passport has validated the agent's request (client,
 * redirect address, PKCE) and kept it in the session; the person picks one
 * organization and an access level, and Passport then issues the code (spec 004 D5).
 *
 * A client made for an integration application is a partner application (ADR-033): it
 * is connected only at `operate`, only in that application's organization, and only by
 * a person who may command devices there. An agent's client is never connected at
 * `operate`.
 */
final class ConsentController
{
    use RetrievesAuthRequestFromSession;

    public function __construct(
        private readonly AgentAccess $access,
        private readonly AuthorizationServer $server,
    ) {}

    /**
     * The agent connection waiting for the signed-in person's decision.
     *
     * @return array{data: array{auth_token: string, client: array{name: string, self_declared: bool, client_uri: string|null}, redirect_host: string, organizations: list<array{uuid: string, name: string, available: bool, reason: string|null, can_manage: bool}>, access_levels: list<string>, application: array{uuid: string, name: string}|null}}
     */
    public function current(Request $request): array
    {
        $user = $request->user();
        // Passport keeps the request in the browser session; other clients have none.
        abort_unless($request->hasSession(), 404, 'No agent connection is waiting for approval.');
        $authToken = $request->session()->get('authToken');
        $authRequest = $this->pending($request);
        abort_unless(is_string($authToken) && $authRequest !== null && $this->belongsTo($authRequest, $user), 404, 'No agent connection is waiting for approval.');
        $client = Passport::client()->newQuery()->find($authRequest->getClient()->getIdentifier());
        $partner = $this->partner($authRequest);
        $organizations = $partner
            ? $user->organizations()->whereKey($partner->organization_id)->get()
            : $user->organizations()->orderBy('name')->get();

        return ['data' => [
            'auth_token' => $authToken,
            'client' => [
                'name' => (string) ($client?->name ?? $authRequest->getClient()->getName()),
                // Registration is dynamic, so an agent's name is its own claim (research D4). A
                // partner application's client is named by the organization that made it.
                'self_declared' => $partner === null,
                'client_uri' => is_string($client?->client_uri ?? null) ? $client->client_uri : null,
            ],
            'redirect_host' => $this->returnHost($authRequest),
            'organizations' => $organizations->map(function (Organization $organization) use ($user, $partner): array {
                $reason = $this->unavailable($user, $organization, $partner);

                return [
                    'uuid' => $organization->uuid,
                    'name' => $organization->name,
                    'available' => $reason === null,
                    'reason' => $reason,
                    'can_manage' => $this->access->canManage($user, $organization),
                ];
            })->values()->all(),
            'access_levels' => array_map(static fn (AccessLevel $level): string => $level->value, $partner ? [AccessLevel::OPERATE] : AccessLevel::agentLevels()),
            'application' => $partner ? ['uuid' => (string) $partner->uuid, 'name' => (string) $partner->name] : null,
        ]];
    }

    /**
     * The integration application a client was made for, when it is a partner
     * application's (ADR-033). Each kind needs its deployment switch; a revoked
     * application cannot be connected.
     */
    private function partner(AuthorizationRequestInterface $authRequest): ?IntegrationApplication
    {
        $application = IntegrationApplication::query()->where('oauth_client_id', $authRequest->getClient()->getIdentifier())->first();
        if ($application === null) {
            abort_unless($this->access->deploymentEnabled(), 404, 'Agent access is not available on this platform.');

            return null;
        }
        abort_unless($this->access->partnersDeploymentEnabled(), 404, 'Partner applications are not available on this platform.');
        abort_if($application->revoked_at !== null, 409, 'This application was revoked by its organization and can no longer be connected.');

        return $application;
    }

    /** Why the person cannot connect in this organization now, or null. */
    private function unavailable(User $user, Organization $organization, ?IntegrationApplication $partner): ?string
    {
        if ($partner === null) {
            return $organization->agent_access_enabled ? null : 'switched_off';
        }

        return match (true) {
            ! $this->access->partnersEnabled($organization) => 'switched_off',
            ! app(DeviceAuthorization::class)->capabilities($user, $organization)['command'] => 'no_permission',
            default => null,
        };
    }

    /**
     * Approve the connection for one organization and access level, and return the agent's callback address.
     *
     * @return array{data: array{redirect_to: string}}
     */
    public function approve(Request $request, ResponseInterface $psrResponse): array
    {
        $input = $request->validate([
            'auth_token' => ['required', 'string'],
            'organization_uuid' => ['required', 'uuid'],
            'access_level' => ['required', Rule::enum(AccessLevel::class)],
        ]);
        $user = $request->user();
        $organization = $user->organizations()->where('organizations.uuid', $input['organization_uuid'])->first();
        abort_unless($organization instanceof Organization, 403, 'You are not a member of this organization.');
        $authRequest = $this->retrieve($request, $user);
        $partner = $this->partner($authRequest);
        $level = AccessLevel::from($input['access_level']);
        if ($partner === null) {
            abort_unless($this->access->organizationEnabled($organization), 403, 'Agent access is switched off for this organization.');
            // Constitution V: an AI agent is never connected at a level that acts (ADR-033).
            if (! $level->forAgents()) {
                throw ValidationException::withMessages(['access_level' => 'An AI agent cannot be connected at this access level.']);
            }
        } else {
            abort_unless($partner->organization_id === $organization->id, 403, 'This application belongs to another organization.');
            if ($level !== AccessLevel::OPERATE) {
                throw ValidationException::withMessages(['access_level' => 'This application acts for you, at the access level operate.']);
            }
            $reason = $this->unavailable($user, $organization, $partner);
            abort_if($reason === 'switched_off', 403, 'Partner applications are switched off for this organization.');
            abort_if($reason === 'no_permission', 403, 'You may not command devices in this organization, so this application cannot act for you.');
        }

        DB::transaction(function () use ($user, $organization, $authRequest, $level, $partner): void {
            $clientId = $authRequest->getClient()->getIdentifier();
            AgentConnection::query()->active()->where('user_id', $user->id)->where('oauth_client_id', $clientId)->lockForUpdate()
                ->each(fn (AgentConnection $previous) => $previous->revoke(RevocationReason::REPLACED, $user));
            AgentConnection::create([
                'user_id' => $user->id,
                'organization_id' => $organization->id,
                'oauth_client_id' => $clientId,
                'access_level' => $level,
                'integration_application_id' => $partner?->id,
                'expires_at' => now()->addDays((int) config('agents.connection_idle_days')),
            ]);
            if ($partner) {
                DeviceAudit::record('partners.connected', $organization->id, $user->id, $partner->uuid, ['application' => ['uuid' => $partner->uuid, 'name' => $partner->name]]);
            }
        });

        $authRequest->setUser(new BridgeUser((string) $user->getAuthIdentifier()));
        $authRequest->setAuthorizationApproved(true);

        return ['data' => ['redirect_to' => $this->location($this->server->completeAuthorizationRequest($authRequest, $psrResponse))]];
    }

    /**
     * Refuse the connection and return the agent's callback address with access_denied.
     *
     * @return array{data: array{redirect_to: string}}
     */
    public function deny(Request $request, ResponseInterface $psrResponse): array
    {
        $request->validate(['auth_token' => ['required', 'string']]);
        $authRequest = $this->retrieve($request, $request->user());
        $authRequest->setAuthorizationApproved(false);

        try {
            $response = $this->server->completeAuthorizationRequest($authRequest, $psrResponse);
        } catch (OAuthServerException $denied) {
            $response = $denied->generateHttpResponse($psrResponse);
        }

        return ['data' => ['redirect_to' => $this->location($response)]];
    }

    private function retrieve(Request $request, User $user): AuthorizationRequestInterface
    {
        abort_unless($request->hasSession(), 404, 'No agent connection is waiting for approval.');
        try {
            $authRequest = $this->getAuthRequestFromSession($request);
        } catch (InvalidAuthTokenException) {
            abort(409, 'This connection request was replaced or has expired. Start it again from your agent.');
        } catch (\Exception) {
            abort(404, 'No agent connection is waiting for approval.');
        }
        abort_unless($this->belongsTo($authRequest, $user), 409, 'This connection request was started by someone else. Start it again from your agent.');

        return $authRequest;
    }

    /** Read the pending request without consuming it. */
    private function pending(Request $request): ?AuthorizationRequestInterface
    {
        $serialized = $request->session()->get('authRequest');
        if (! is_string($serialized)) {
            return null;
        }
        $authRequest = unserialize($serialized, ['allowed_classes' => [AuthorizationRequest::class, BridgeClient::class, Scope::class, BridgeUser::class]]);

        return $authRequest instanceof AuthorizationRequestInterface ? $authRequest : null;
    }

    /** Passport records the signed-in person when it stores the request. */
    private function belongsTo(AuthorizationRequestInterface $authRequest, User $user): bool
    {
        return (string) $authRequest->getUser()?->getIdentifier() === (string) $user->getAuthIdentifier();
    }

    /**
     * Where the code will go. An agent may omit redirect_uri when it registered one
     * address, and the code then goes to that address, so show it too.
     */
    private function returnHost(AuthorizationRequestInterface $authRequest): string
    {
        $uri = $authRequest->getRedirectUri();
        if ($uri === null) {
            $registered = $authRequest->getClient()->getRedirectUri();
            $uri = is_array($registered) ? ($registered[0] ?? null) : $registered;
        }
        $host = (string) parse_url((string) $uri, PHP_URL_HOST);
        abort_if($host === '', 409, 'This connection request has no return address. Start it again from your agent.');

        return $host;
    }

    private function location(ResponseInterface $response): string
    {
        $location = $response->getHeaderLine('Location');
        abort_if($location === '', 500, 'The authorization server returned no redirect.');

        return $location;
    }
}
