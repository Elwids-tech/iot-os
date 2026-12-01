<?php

declare(strict_types=1);

namespace App\Domain\Agents\Http\Controllers;

use App\Domain\Agents\Services\AgentAccess;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\Request;

final class AgentAccessController
{
    public function __construct(private readonly AgentAccess $access) {}

    /**
     * The organization's agent access setting and the address agents connect to.
     *
     * @return array{data: array{enabled: bool, agents_available: bool, can_manage: bool, connector_url: string, partner_connections: array{available: bool, enabled: bool}}}
     */
    public function show(Request $request, Organization $organization): array
    {
        return ['data' => $this->settings($request, $organization)];
    }

    /**
     * Switch agent access, or partner connections (ADR-033), on or off for the organization.
     * Switching either off stops its connections at their next call.
     *
     * @return array{data: array{enabled: bool, agents_available: bool, can_manage: bool, connector_url: string, partner_connections: array{available: bool, enabled: bool}}}
     */
    public function update(Request $request, Organization $organization): array
    {
        abort_unless($this->access->canManage($request->user(), $organization), 403);
        $input = $request->validate(['enabled' => ['required_without:partner_connections_enabled', 'boolean'], 'partner_connections_enabled' => ['sometimes', 'boolean']]);
        if (array_key_exists('enabled', $input)) {
            abort_unless($this->access->deploymentEnabled(), 422, 'Agent access is not available on this platform.');
            $this->access->setEnabled($request->user(), $organization, (bool) $input['enabled']);
        }
        if (array_key_exists('partner_connections_enabled', $input)) {
            abort_unless($this->access->partnersDeploymentEnabled(), 422, 'Partner connections are not available on this platform.');
            $this->access->setPartnersEnabled($request->user(), $organization, (bool) $input['partner_connections_enabled']);
        }

        return ['data' => $this->settings($request, $organization->refresh())];
    }

    /** @return array{enabled: bool, agents_available: bool, can_manage: bool, connector_url: string, partner_connections: array{available: bool, enabled: bool}} */
    private function settings(Request $request, Organization $organization): array
    {
        return [
            'enabled' => (bool) $organization->agent_access_enabled,
            // Whether the deployment offers agents at all; the page also serves partner connections.
            'agents_available' => $this->access->deploymentEnabled(),
            'can_manage' => $this->access->canManage($request->user(), $organization),
            'connector_url' => $this->access->connectorUrl(),
            // Applications acting for a person (ADR-033): `available` is the deployment's switch.
            'partner_connections' => ['available' => $this->access->partnersDeploymentEnabled(), 'enabled' => (bool) $organization->partner_connections_enabled],
        ];
    }
}
