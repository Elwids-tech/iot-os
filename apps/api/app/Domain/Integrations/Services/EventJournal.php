<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Services;

use App\Domain\Automation\Models\Alert;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Integrations\Models\IntegrationApplication;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Ramsey\Uuid\Uuid;

final class EventJournal
{
    // Caller must hold the alert row lock in the transaction that changes it.
    public static function alert(Alert $alert, string $change): void
    {
        if (DB::transactionLevel() === 0) {
            throw new \LogicException('Integration events require the source transaction.');
        }
        // `alert.*.v1` carries workflow alerts; device connectivity alerts have their own events (spec 018).
        if (! $alert->isWorkflow()) {
            return;
        }
        $timestamp = match ($change) {
            'activated' => $alert->activated_at,
            'cleared' => $alert->cleared_at,
            'acknowledged' => $alert->acknowledged_at,
            default => throw new \LogicException('Unsupported alert event.'),
        };
        // The per-tenant lock serializes sequence allocation through COMMIT.
        // A database sequence alone could expose N+1 before N commits.
        DB::table('integration_streams')->insertOrIgnore(['organization_id' => $alert->organization_id, 'sequence' => 0]);
        $stream = DB::table('integration_streams')->where('organization_id', $alert->organization_id)->lockForUpdate()->first();
        $type = 'alert.'.$change.'.v1';
        if (DB::table('integration_events')->where('resource_uuid', $alert->uuid)->where('type', $type)->exists()) {
            return;
        }
        $sequence = $stream->sequence + 1;
        $snapshot = AlertSnapshot::of($alert);
        DB::table('integration_events')->insert(['uuid' => (string) Str::uuid(), 'organization_id' => $alert->organization_id, 'sequence' => $sequence, 'device_uuid' => $snapshot['device_uuid'], 'resource_uuid' => $alert->uuid, 'type' => $type, 'snapshot' => json_encode($snapshot, JSON_THROW_ON_ERROR), 'occurred_at' => $timestamp, 'recorded_at' => now()]);
        DB::table('integration_streams')->where('organization_id', $alert->organization_id)->update(['sequence' => $sequence]);
    }

    /**
     * `command.status.v1` (ADR-033, FR-027): a command's status after it was confirmed, for
     * applications granted its device, so a partner application learns the outcome of what
     * it sent without polling. One event per status a command reaches; a command that was
     * never confirmed has none. Call inside the transaction that stores the status.
     */
    public static function command(DeviceCommand $command): void
    {
        if (DB::transactionLevel() === 0) {
            throw new \LogicException('Integration events require the source transaction.');
        }
        if ($command->confirmed_at === null || $command->status === 'pending') {
            return;
        }
        $device = $command->device;
        DB::table('integration_streams')->insertOrIgnore(['organization_id' => $device->organization_id, 'sequence' => 0]);
        $stream = DB::table('integration_streams')->where('organization_id', $device->organization_id)->lockForUpdate()->first();
        // One event per status: the journal keeps one event per resource and type, so each
        // status is its own resource, named from the command and the status.
        $resource = Uuid::uuid5($command->uuid, $command->status)->toString();
        if (DB::table('integration_events')->where('resource_uuid', $resource)->where('type', 'command.status.v1')->exists()) {
            return;
        }
        $sequence = $stream->sequence + 1;
        $application = $command->integration_application_id ? IntegrationApplication::query()->find($command->integration_application_id, ['uuid']) : null;
        $snapshot = [
            'command_uuid' => $command->uuid, 'device_uuid' => $device->uuid, 'parameter_uuid' => $command->parameter_uuid,
            'value' => $command->value, 'status' => $command->status, 'diagnostic' => $command->diagnostic, 'reason' => $command->reason,
            // The application a person sent it through, so an application recognises its own commands.
            'application_uuid' => $application?->uuid,
        ];
        DB::table('integration_events')->insert(['uuid' => (string) Str::uuid(), 'organization_id' => $device->organization_id, 'sequence' => $sequence, 'device_uuid' => $device->uuid, 'resource_uuid' => $resource, 'type' => 'command.status.v1', 'snapshot' => json_encode($snapshot, JSON_THROW_ON_ERROR), 'occurred_at' => $command->completed_at ?? $command->sent_at ?? now(), 'recorded_at' => now()]);
        DB::table('integration_streams')->where('organization_id', $device->organization_id)->update(['sequence' => $sequence]);
    }
}
