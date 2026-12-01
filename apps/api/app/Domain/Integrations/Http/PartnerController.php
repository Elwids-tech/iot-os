<?php

declare(strict_types=1);

namespace App\Domain\Integrations\Http;

use App\Domain\Automation\Http\Controllers\AlertController;
use App\Domain\Automation\Models\Alert;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Devices\Services\DeviceCommandService;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Integrations\Services\AlertSnapshot;
use App\Domain\Integrations\Services\ApplicationGrant;
use App\Domain\Integrations\Services\ApplicationGrants;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;

/**
 * What a partner application may do for the person who connected it (ADR-033, level
 * `operate`): send a command, read a command, acknowledge an alert. Each needs the
 * device in the application's grant and the person's own permission, checked on every
 * request, and runs through the services the portal uses. Something outside the grant
 * is not found, as for every integration read, so a refusal names nothing the
 * application could not already see.
 */
final class PartnerController
{
    public function __construct(private readonly DeviceAuthorization $authorization, private readonly DeviceCommandService $commands) {}

    /** Send a command to one parameter of a granted device, as the person. */
    public function send(Request $request, Organization $organization, string $uuid)
    {
        $user = $this->person($request);
        $application = $this->application($request);
        $device = $this->grant($request)->deviceQuery()->where('uuid', $uuid)->first();
        abort_if($device === null, 404, 'Device not found.');
        abort_unless($this->may($user, $organization, 'command'), 403, 'The person this application acts for may not command this device.');
        $input = $request->validate([
            'parameter_uuid' => ['required', 'uuid'], 'value' => ['present'],
            'idempotency_key' => ['sometimes', 'uuid'], 'configuration_uuid' => ['sometimes', 'uuid'],
            'override' => ['sometimes', 'array:duration,release_at', 'min:1'], 'override.duration' => ['sometimes', 'prohibits:override.release_at', Rule::in(Overrides::DURATIONS)],
            'override.release_at' => ['sometimes', 'date', 'after:now', 'before:+31 days'],
        ]);
        $configuration = $input['configuration_uuid'] ?? $device->applied_configuration_uuid;
        abort_if($configuration === null, 409, 'The device has no applied configuration to command.');
        app(Overrides::class)->authorizeCommand($user, $organization, $device, $input['parameter_uuid'], $input['value']);
        $command = $this->commands->send($device, [
            'configuration_uuid' => $configuration, 'parameter_uuid' => $input['parameter_uuid'], 'value' => $input['value'],
            // A retry with the same key returns the same command; without one, every call is a new command.
            'idempotency_key' => $input['idempotency_key'] ?? (string) Str::uuid(),
            ...(isset($input['override']) ? ['override' => $input['override']] : []),
            'integration_application_id' => $application->id,
        ], (int) $user->id);

        return response()->json(['data' => self::view($command)], 201);
    }

    /** One command to a granted device, sent by anybody. */
    public function show(Request $request, Organization $organization, string $uuid): array
    {
        $user = $this->person($request);
        $command = DeviceCommand::query()->where('uuid', $uuid)->whereIn('device_id', $this->grant($request)->deviceQuery()->select('id'))->first();
        abort_if($command === null, 404, 'Command not found.');
        abort_unless($this->may($user, $organization, 'view'), 403, 'The person this application acts for may not see this device.');
        $this->commands->expire($command->device);

        return ['data' => self::view($command->refresh())];
    }

    /** Acknowledge a workflow alert whose every device is granted, as the person. */
    public function acknowledge(Request $request, Organization $organization, string $uuid): array
    {
        $user = $this->person($request);
        $alert = $this->grant($request)->alertQuery(Alert::where('organization_id', $organization->id)->where('kind', Alert::WORKFLOW))->where('uuid', $uuid)->first();
        abort_if($alert === null, 404, 'Alert not found.');
        abort_unless($this->may($user, $organization, 'manage'), 403, 'The person this application acts for may not acknowledge alerts.');
        DB::transaction(function () use ($alert, $user): void {
            AlertController::acknowledgeLocked(Alert::whereKey($alert->id)->lockForUpdate()->firstOrFail(), (int) $user->id);
        });

        return ['data' => AlertSnapshot::of($alert->fresh(['workflow', 'deployment', 'devices:id,uuid']))];
    }

    /**
     * A command as an application sees it: no names of people.
     *
     * @return array<string, mixed>
     */
    public static function view(DeviceCommand $command): array
    {
        return [
            'uuid' => $command->uuid,
            'device_uuid' => $command->device->uuid,
            'parameter_uuid' => $command->parameter_uuid,
            'value' => $command->value,
            'previous_value' => $command->previous_value,
            'status' => $command->status,
            'diagnostic' => $command->diagnostic,
            'reason' => $command->reason,
            'override' => $command->override_duration || $command->override_release_at ? ['duration' => $command->override_duration, 'release_at' => $command->override_release_at?->toIso8601String()] : null,
            'created_at' => $command->created_at?->toIso8601String(),
            'confirmed_at' => $command->confirmed_at?->toIso8601String(),
            'sent_at' => $command->sent_at?->toIso8601String(),
            'completed_at' => $command->completed_at?->toIso8601String(),
            'expires_at' => $command->expires_at?->toIso8601String(),
        ];
    }

    private function person(Request $request): User
    {
        $user = $request->user();
        abort_unless($user instanceof User, 401);

        return $user;
    }

    private function application(Request $request): IntegrationApplication
    {
        return $request->attributes->get('integration_application');
    }

    private function grant(Request $request): ApplicationGrant
    {
        return ApplicationGrants::for($this->application($request));
    }

    private function may(User $user, Organization $organization, string $capability): bool
    {
        return $this->authorization->capabilities($user, $organization)[$capability] ?? false;
    }
}
