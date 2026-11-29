<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Services;

use App\Domain\Automation\Models\Alert;
use App\Domain\Automation\Services\AlertQuery;
use App\Domain\Automation\Services\DeploymentGraph;

final class AlertSnapshot
{
    public static function of(Alert $alert): array
    {
        return [...$alert->only(['uuid', 'episode', 'activated_at', 'cleared_at', 'acknowledged_at']), 'condition' => $alert->cleared_at ? 'cleared' : 'active', 'workflow_uuid' => $alert->workflow?->uuid, 'workflow_name' => $alert->workflow?->name, 'device_uuid' => self::device($alert), 'execution_stopped_reason' => $alert->deployment?->stopped_reason];
    }

    /**
     * The one device the snapshot names. A rule with a single binding names that device.
     * A DAG automation names the first device it reads, in binding order, among those
     * the alert lists: its first binding can be a device it only commands, which the
     * alert does not concern and the application may not be granted. An alert that
     * lists none of them keeps the first binding, as before.
     */
    private static function device(Alert $alert): ?string
    {
        $definition = $alert->deployment?->definition;
        if (isset($definition['binding']['device_uuid'])) {
            return $definition['binding']['device_uuid'];
        }
        $listed = $alert->devices->pluck('uuid')->all();
        foreach (DeploymentGraph::of($definition)->readDeviceUuids() as $uuid) {
            if (in_array($uuid, $listed, true)) {
                return $uuid;
            }
        }

        return AlertQuery::boundDevice($alert);
    }
}
