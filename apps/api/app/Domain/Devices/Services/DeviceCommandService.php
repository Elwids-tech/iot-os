<?php

declare(strict_types=1);

namespace App\Domain\Devices\Services;

use App\Domain\Automation\Models\Workflow;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Devices\Models\DeviceConfiguration;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Integrations\Services\EventJournal;
use App\Domain\Shared\Models\User;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\DB;

final class DeviceCommandService
{
    public function __construct(private readonly RuntimeClient $runtime, private readonly ParameterValue $values) {}

    /** An intentional control interaction prepares and confirms one audited request. */
    public function send(Device $device, array $values, int $actor): DeviceCommand
    {
        return DB::transaction(function () use ($device, $values, $actor) {
            $command = $this->prepare($device, $values, $actor);

            return $this->confirm($device, $command, $actor);
        });
    }

    /** Only the durable automation dispatcher calls this after checking its immutable grant. */
    public function sendAutomation(Device $device, array $values, int $actor, CarbonInterface $deadline, string $actionId): DeviceCommand
    {
        abort_unless($deadline->isFuture(), 409, 'Automation action expired.');

        return DB::transaction(function () use ($device, $values, $actor, $deadline, $actionId) {
            $command = $this->prepare($device, $values, $actor);

            return $this->confirm($device, $command, $actor, $deadline, $actionId);
        });
    }

    public function expire(Device $device): void
    {
        // Execution stops at 30 seconds in the runtime. Allow its durable outcome to arrive
        // before declaring delivery uncertain during a control-plane interruption.
        // One transaction (a savepoint inside the caller's): the outcome, its override and its event are stored together.
        DB::transaction(fn () => $device->commands()->whereNotNull('outstanding_key')->where(function ($query): void {
            $query->where(fn ($query) => $query->where('status', 'prepared')->where('expires_at', '<=', now()))
                ->orWhere(fn ($query) => $query->where('status', '!=', 'prepared')->where('expires_at', '<=', now()->subSeconds(10)));
        })->get()->each(function ($command): void {
            $command->update(['status' => $command->status === 'prepared' ? 'cancelled' : 'uncertain', 'outstanding_key' => null,
                'completed_at' => now(), 'diagnostic' => $command->status === 'prepared' ? 'The unconfirmed request expired.' : 'No terminal runtime outcome was received before the deadline. Do not assume the command failed to reach the device.']);
            // A release of the platform's that reached no outcome leaves its override marked (spec 040 FR-020).
            app(Overrides::class)->settled($command);
            EventJournal::command($command);
        }));
    }

    /**
     * Who sent an outstanding command, for the refusal of a second one (spec 040 edge
     * case): the automation, else the person, through the application they used.
     */
    private static function sender(DeviceCommand $command): string
    {
        if ($command->automation_workflow_id) {
            return 'the automation '.(Workflow::query()->whereKey($command->automation_workflow_id)->value('name') ?? 'that was removed');
        }
        $person = User::query()->whereKey($command->created_by)->value('name') ?? 'a former user';
        $application = $command->integration_application_id ? IntegrationApplication::query()->whereKey($command->integration_application_id)->value('name') : null;

        return $application ? "{$person} through {$application}" : $person;
    }

    private function configuration(Device $device, string $uuid, string $parameterUuid, mixed $value): DeviceConfiguration
    {
        abort_unless($device->lifecycle === 'active' && in_array($device->deployment_status, ['applied', 'failed'], true) && $device->applied_configuration_uuid === $uuid, 409, 'The applied device configuration changed or is unavailable.');
        $configuration = $device->configurations()->where('uuid', $uuid)->firstOrFail();
        $profile = json_decode($configuration->definition['profile_canonical_json'], true, 512, JSON_THROW_ON_ERROR);
        $parameter = collect($profile['parameters'])->firstWhere('uuid', $parameterUuid);
        $mapping = collect($configuration->definition['mappings'])->firstWhere('parameter_uuid', $parameterUuid);
        abort_unless($parameter && $parameter['accepts_command'] && $parameter['reports_state'] && ($mapping['command_metric'] ?? null), 422, 'This parameter has no approved state-setting command mapping.');
        // A device collected from a building's server is commanded only where writing is on
        // for the deployment, the organization and its connection, and inside the limits its
        // point map gives the point (spec 040 FR-008). Checked at prepare, at confirmation and
        // at each automated send, since each of them passes here.
        app(BuildingWrites::class)->ensure($device, $parameter, $value);
        $this->values->validate($parameter, $value);

        return $configuration;
    }

    public function prepare(Device $device, array $values, int $actor): DeviceCommand
    {
        return DB::transaction(function () use ($device, $values, $actor) {
            // How long an override is to last, and whether the platform sends this to
            // release one (spec 040 FR-019): kept on the command, not sent to the runtime.
            $asked = $values['override'] ?? null;
            $origin = $values['origin'] ?? null;
            // The automation that sends it, so the override it makes is listed with it (FR-034).
            $automation = $values['automation_workflow_id'] ?? null;
            // The application a person sent it through (ADR-033), for the command's log and events.
            $application = $values['integration_application_id'] ?? null;
            unset($values['override'], $values['origin'], $values['automation_workflow_id'], $values['integration_application_id']);
            $locked = Device::whereKey($device->id)->lockForUpdate()->firstOrFail();
            $this->expire($locked);
            $configuration = $this->configuration($locked, $values['configuration_uuid'], $values['parameter_uuid'], $values['value']);
            $existing = $locked->commands()->where('idempotency_key', $values['idempotency_key'])->first();
            if ($existing) {
                abort_unless($existing->created_by === $actor && $existing->device_configuration_id === $configuration->id && $existing->parameter_uuid === $values['parameter_uuid'] && $existing->value === $values['value'], 409, 'This idempotency key belongs to a different request.');

                return $existing;
            }
            $held = $locked->commands()->where('parameter_uuid', $values['parameter_uuid'])->whereNotNull('outstanding_key')->first();
            if ($held !== null) {
                abort(409, 'A command for this parameter is already outstanding, sent by '.self::sender($held).'. Wait for its outcome.');
            }
            $this->runtime->request('POST', '/internal/command-check', ['organization_uuid' => $locked->organization->uuid, 'device_uuid' => $locked->uuid, ...$values]);
            $command = $locked->commands()->create(['device_configuration_id' => $configuration->id, 'parameter_uuid' => $values['parameter_uuid'],
                'idempotency_key' => $values['idempotency_key'], 'value' => $values['value'], 'created_by' => $actor,
                'outstanding_key' => $locked->uuid.':'.$values['parameter_uuid'], 'expires_at' => now()->addMinutes(5), 'origin' => $origin, 'automation_workflow_id' => $automation, 'integration_application_id' => $application,
                ...app(Overrides::class)->forCommand($locked, $configuration, $values['parameter_uuid'], $values['value'], $asked)]);
            DeviceAudit::record('command.prepared', $locked->organization_id, $actor, $command->uuid, ['device_uuid' => $locked->uuid, 'parameter_uuid' => $command->parameter_uuid, 'value' => $command->value]);

            return $command->refresh();
        });
    }

    public function confirm(Device $device, DeviceCommand $command, int $actor, ?CarbonInterface $deadline = null, ?string $actionId = null): DeviceCommand
    {
        return DB::transaction(function () use ($device, $command, $actor, $deadline, $actionId) {
            $locked = Device::whereKey($device->id)->lockForUpdate()->firstOrFail();
            $this->expire($locked);
            $command = $locked->commands()->whereKey($command->id)->lockForUpdate()->firstOrFail();
            abort_unless($command->created_by === $actor, 403, 'Only the user who prepared this command may confirm it.');
            if ($command->confirmed_at) {
                return $command;
            }
            abort_unless($command->status === 'prepared' && $command->expires_at->isFuture(), 409, 'Prepare a new command; this request is no longer confirmable.');
            $configuration = $this->configuration($locked, $command->configuration->uuid, $command->parameter_uuid, $command->value);
            $check = $this->runtime->request('POST', '/internal/command-check', ['organization_uuid' => $locked->organization->uuid, 'device_uuid' => $locked->uuid, 'configuration_uuid' => $configuration->uuid, 'parameter_uuid' => $command->parameter_uuid, 'value' => $command->value]);
            $already = $check['already_at_target'] ?? false;
            // What the parameter read before the command, where the runtime knows (FR-016).
            $command->update(['status' => $already ? 'already_at_target' : 'pending', 'confirmed_at' => now(), 'previous_value' => $check['current_value'] ?? null, 'expires_at' => $deadline ? now()->addSeconds(30)->min($deadline) : now()->addSeconds(30),
                'completed_at' => $already ? now() : null, 'outstanding_key' => $already ? null : $command->outstanding_key]);
            if (! $already) {
                DeviceAudit::enqueue('device.command.v1', ['command_uuid' => $command->uuid, 'generation' => $locked->deployment_generation, 'organization_uuid' => $locked->organization->uuid,
                    'device_uuid' => $locked->uuid, 'configuration_uuid' => $configuration->uuid, 'parameter_uuid' => $command->parameter_uuid,
                    'value' => $command->value, 'confirmed_at' => $command->confirmed_at->toIso8601String(), 'expires_at' => $command->expires_at->toIso8601String(),
                    'session_id' => $check['session_id'] ?? null, ...($actionId ? ['automation_action_id' => $actionId] : [])]);
            }
            DeviceAudit::record('command.confirmed', $locked->organization_id, $actor, $command->uuid, ['status' => $command->status, ...(array_key_exists('current_value', $check) ? ['previous_value' => $check['current_value']] : []),
                ...($command->origin ? ['origin' => $command->origin] : [])]);
            if ($already) {
                // Nothing is sent, and the point is where the command wanted it: an override starts or ends here.
                app(Overrides::class)->settled($command);
                EventJournal::command($command);
            }

            return $command->fresh();
        });
    }
}
