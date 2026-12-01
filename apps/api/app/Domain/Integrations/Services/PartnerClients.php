<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Services;

use App\Domain\Agents\Enums\RevocationReason;
use App\Domain\Agents\Models\AgentConnection;
use App\Domain\Devices\Services\DeviceAudit;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Shared\Models\User;
use Laravel\Passport\ClientRepository;
use Laravel\Passport\Passport;

/**
 * A partner application's OAuth client (ADR-033). The organization that owns an
 * integration application makes it a client people can connect at `operate`: a
 * confidential authorization-code client with PKCE, named after the application, whose
 * secret is shown once. Replacing or removing the client, or revoking the application,
 * disconnects everybody who connected it. Call inside the transaction that holds the
 * application's row lock.
 */
final class PartnerClients
{
    public function __construct(private readonly ClientRepository $clients) {}

    /**
     * @param  list<string>  $redirectUris
     * @return array{client_id: string, client_secret: string}
     */
    public function make(IntegrationApplication $locked, array $redirectUris, User $actor): array
    {
        $this->remove($locked, $actor, 'replaced');
        $client = $this->clients->createAuthorizationCodeGrantClient((string) $locked->name, $redirectUris, true);
        $locked->update(['oauth_client_id' => $client->getKey(), 'revision' => $locked->revision + 1]);
        DeviceAudit::record('application.partner_client_made', $locked->organization_id, $actor->id, $locked->uuid, ['redirect_uris' => $redirectUris]);

        return ['client_id' => (string) $client->getKey(), 'client_secret' => (string) $client->plainSecret];
    }

    /**
     * Disconnects every person who connected the application and retires its client, which
     * is kept (revoked) because connections name it.
     */
    public function remove(IntegrationApplication $locked, ?User $actor, string $why): void
    {
        $clientId = $locked->oauth_client_id;
        AgentConnection::query()->active()->where('integration_application_id', $locked->id)->get()
            ->each(fn (AgentConnection $connection) => $connection->revoke(RevocationReason::APPLICATION_CHANGED, $actor));
        if ($clientId === null) {
            return;
        }
        Passport::client()->newQuery()->whereKey($clientId)->update(['revoked' => true]);
        $locked->update(['oauth_client_id' => null, 'revision' => $locked->revision + 1]);
        DeviceAudit::record('application.partner_client_removed', $locked->organization_id, $actor?->id, $locked->uuid, ['reason' => $why]);
    }

    /**
     * What the application's managers see of its client: the id, where people return
     * after connecting, and how many people have it connected now.
     *
     * @return array{client_id: string, redirect_uris: list<string>, connections: int}|null
     */
    public static function view(IntegrationApplication $application): ?array
    {
        if ($application->oauth_client_id === null) {
            return null;
        }
        $client = Passport::client()->newQuery()->find($application->oauth_client_id);

        return [
            'client_id' => (string) $application->oauth_client_id,
            'redirect_uris' => array_values($client?->redirect_uris ?? []),
            'connections' => AgentConnection::query()->active()->where('integration_application_id', $application->id)->where('expires_at', '>', now())->count(),
        ];
    }
}
