<?php

declare(strict_types=1);

namespace App\Domain\Devices\Http\Controllers;

use App\Domain\Audit\Services\ActivityChanges;
use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Devices\Services\DeviceView;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\Rule;

/** What is out of automatic in an organization, and putting it back (spec 040 FR-018 to FR-021). */
final class OverrideController
{
    public function __construct(private readonly DeviceAuthorization $authorization, private readonly Overrides $overrides) {}

    /** The organization's open overrides, or with `state=ended` the last hundred that ended. */
    public function index(Request $request, Organization $organization): array
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization);
        $values = $request->validate(['state' => ['sometimes', Rule::in(['open', 'ended'])]]);

        return ['data' => $this->overrides->list($organization, $request->user(), null, ($values['state'] ?? 'open') === 'ended'),
            'meta' => ['default_duration' => $organization->override_default_duration, 'durations' => Overrides::DURATIONS]];
    }

    public function device(Request $request, Organization $organization, Device $device): array
    {
        $this->authorization->authorize($request->user(), DevicePermission::VIEW, $organization, $device);

        return ['data' => $this->overrides->list($organization, $request->user(), $device)];
    }

    /** Sends the automatic value as the person's own command; somebody else's override needs its own permission. */
    public function release(Request $request, Organization $organization, Device $device): JsonResponse
    {
        $this->authorization->authorize($request->user(), DevicePermission::COMMAND, $organization, $device);
        $values = $request->validate(['parameter_uuid' => ['required', 'uuid']]);

        return response()->json(['data' => DeviceView::command($this->overrides->release($organization, $device, $values['parameter_uuid'], $request->user()))], 201);
    }

    /** The duration an override is offered first (FR-019). */
    public function updateDefault(Request $request, Organization $organization): array
    {
        $this->authorization->authorize($request->user(), DevicePermission::MANAGE, $organization);
        $values = $request->validate(['default_duration' => ['required', Rule::in(Overrides::DURATIONS)]]);
        $before = $organization->override_default_duration;
        $organization->forceFill(['override_default_duration' => $values['default_duration']])->save();
        ActivityLog::record('organization.override_duration.updated', $organization, $request->user(), $organization, ['default_duration' => $values['default_duration']],
            ActivityChanges::between(['default_duration' => $before], ['default_duration' => $organization->override_default_duration]));

        return ['data' => ['default_duration' => $organization->override_default_duration, 'durations' => Overrides::DURATIONS]];
    }
}
