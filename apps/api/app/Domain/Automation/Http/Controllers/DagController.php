<?php

declare(strict_types=1);

namespace App\Domain\Automation\Http\Controllers;

use App\Domain\Audit\Services\ActivityLog;
use App\Domain\Automation\Models\Workflow;
use App\Domain\Automation\Services\DagAuthoring;
use App\Domain\Automation\Services\DagAuthorization;
use App\Domain\Automation\Services\DagDeployment;
use App\Domain\Automation\Services\DagDiagnostic;
use App\Domain\Automation\Services\DagDirectory;
use App\Domain\Automation\Services\DagTimeline;
use App\Domain\Automation\Services\WorkflowRewrite;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Devices\Services\DeviceAudit;
use App\Domain\Devices\Services\DeviceAuthorization;
use App\Domain\Devices\Services\Moves\CarriedItems;
use App\Domain\Devices\Services\Moves\MovedDevices;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Devices\Services\RuntimeClient;
use App\Domain\Shared\Models\Organization;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

final class DagController
{
    public function __construct(private readonly DagAuthorization $auth, private readonly DagAuthoring $authoring, private readonly RuntimeClient $runtime) {}

    /** The node catalog, readable while automations are turned off. */
    public function registry(Request $r, Organization $organization): array
    {
        // Only Workflow.view: an automation that moved where automations are off still shows its nodes (spec 031 FR-039).
        $this->auth->authorize($r->user(), $organization, 'view');

        // The catalog changes only with runtime releases, so the last copy keeps
        // existing graphs readable while the runtime is unavailable.
        try {
            $types = $this->runtime->request('GET', '/internal/dag/node-types');
        } catch (HttpExceptionInterface $exception) {
            $cached = Cache::get('automation.dag.node-types');
            throw_unless($exception->getStatusCode() === 503 && is_array($cached), $exception);

            return ['data' => $cached['data'], 'meta' => ['stale' => true, 'cached_at' => $cached['cached_at']]];
        }
        Cache::forever('automation.dag.node-types', ['data' => $types, 'cached_at' => now()->toIso8601String()]);

        return ['data' => $types];
    }

    public function validateGraph(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage');
        $this->auth->enabled($organization);
        $v = $r->validate(['workflow' => 'required|array']);

        return $this->authoring->compile($organization, $v['workflow'], (string) Str::uuid());
    }

    /** The new automation's view; WorkflowController::store answers it with 201. */
    public function store(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage');
        $this->auth->enabled($organization);
        $v = $r->validate(['name' => 'required|string|max:255', 'workflow' => 'required|array']);

        return ['data' => $this->view($this->authoring->save($organization, $v, $r->user()->id))];
    }

    public function update(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage', $workflow);
        $this->auth->enabled($organization);
        abort_if($workflow->isArchived(), 409, DagAuthoring::ARCHIVED);
        $v = $r->validate(['name' => 'required|string|max:255', 'workflow' => 'required|array', 'draft_revision' => 'required|integer|min:1']);

        return ['data' => $this->view($this->authoring->save($organization, $v, $r->user()->id, $workflow))];
    }

    public function show(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'view', $workflow);

        return ['data' => $this->view($workflow)];
    }

    /** Archived automations are left out unless `archived` is `only` or `include`; `archived_count` counts those matching the search. */
    public function index(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, 'view');
        $r->validate(['page' => 'sometimes|integer|min:1', 'search' => 'sometimes|nullable|string|max:255', 'archived' => 'sometimes|nullable|in:'.implode(',', Workflow::ARCHIVED_FILTERS)]);
        $matching = Workflow::where('organization_id', $organization->id)->where('workflow->schema_version', 'automation-workflow.v2')->when($r->filled('search'), fn ($q) => $q->where('name', 'like', '%'.$r->string('search').'%'));
        $p = (clone $matching)->archiveFilter($r->input('archived'))->with('archiver:id,name')->orderByDesc('id')->paginate(25);
        $summaries = app(DagDirectory::class)->summarize($organization, $p->getCollection());
        $movedTo = CarriedItems::movedTo($p->getCollection()->whereNotNull('archived_by_move_id')->modelKeys());

        return ['data' => $p->getCollection()->map(fn ($w) => [...$w->only(self::VIEW), ...$w->archiveState(), 'moved_to' => $movedTo[$w->id] ?? null, ...$summaries[$w->id]]), 'meta' => ['current_page' => $p->currentPage(), 'last_page' => $p->lastPage(), 'total' => $p->total(), 'archived_count' => $matching->whereNotNull('archived_at')->count()]];
    }

    /**
     * Turns the automation off, then hides it from lists.
     *
     * Needs Workflow.manage and, because it requests a disable deployment, Workflow.activate.
     */
    public function archive(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage', $workflow);
        $this->auth->authorize($r->user(), $organization, 'activate', $workflow);
        abort_unless($workflow->kind() === 'automation', 422, 'Only automations can be archived.');

        return DB::transaction(function () use ($r, $organization, $workflow) {
            $w = Workflow::whereKey($workflow->id)->lockForUpdate()->firstOrFail();
            if (! $w->isArchived()) {
                // The runtime runs the applied deployment until a disable succeeds; a pending
                // disable is already turning it off, while a pending activation must finish first.
                if ($w->pending_operation_uuid !== null) {
                    abort_if($w->desired_deployment_uuid !== null, 409, 'This automation is being activated. Archive it once that finishes.');
                } elseif ($w->desired_deployment_uuid !== null || $w->applied_deployment_uuid !== null) {
                    app(DagDeployment::class)->request($w, ['operation_uuid' => (string) Str::uuid(), 'target_state' => 'inactive', 'draft_revision' => $w->draft_revision, 'expected_generation' => $w->deployment_generation], $r->user());
                }
                // Archiving isn't a draft edit, so updated_at keeps saying when the draft last changed.
                $w->refresh();
                $w->timestamps = false;
                $w->update(['archived_at' => now(), 'archived_by' => $r->user()->id]);
                ActivityLog::record('workflow.archived', $organization, $r->user(), $w);
            }

            return ['data' => ['uuid' => $w->uuid, ...$w->archiveState()]];
        });
    }

    /** Brings an archived automation back to the list. It stays off until someone activates it. */
    public function unarchive(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage', $workflow);

        return DB::transaction(function () use ($r, $organization, $workflow) {
            $w = Workflow::whereKey($workflow->id)->lockForUpdate()->firstOrFail();
            $w->timestamps = false;
            if ($w->isArchived()) {
                $w->update(['archived_at' => null, 'archived_by' => null]);
                ActivityLog::record('workflow.unarchived', $organization, $r->user(), $w);
            }

            return ['data' => ['uuid' => $w->uuid, ...$w->archiveState()]];
        });
    }

    /** Canvas presentation: node positions, the viewport and node names. None of it reaches the deployed definition. */
    public function layout(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage', $workflow);
        $v = $r->validate(['layout_revision' => 'required|integer|min:0', 'layout' => 'required|array:positions,viewport,labels', 'layout.positions' => 'present|array|max:100', 'layout.labels' => 'sometimes|array|max:100', 'layout.labels.*' => 'string|max:80', 'layout.positions.*' => 'array:x,y', 'layout.positions.*.x' => 'required|numeric|between:-100000,100000', 'layout.positions.*.y' => 'required|numeric|between:-100000,100000', 'layout.viewport' => 'sometimes|array:x,y,zoom', 'layout.viewport.x' => 'required_with:layout.viewport|numeric', 'layout.viewport.y' => 'required_with:layout.viewport|numeric', 'layout.viewport.zoom' => 'required_with:layout.viewport|numeric|between:0.1,4']);

        return DB::transaction(function () use ($workflow, $v) {
            $w = Workflow::whereKey($workflow->id)->lockForUpdate()->firstOrFail();
            abort_if($w->isArchived(), 409, DagAuthoring::ARCHIVED);
            abort_unless($w->layout_revision === $v['layout_revision'], 409, 'Layout changed.');
            $w->update(['layout' => $v['layout'], 'layout_revision' => $w->layout_revision + 1]);

            return ['data' => $this->view($w)];
        });
    }

    public function simulate(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'manage', $workflow);
        $this->auth->enabled($organization);
        $v = $r->validate(['draft_revision' => 'required|integer|min:1', 'steps' => 'required|array|min:1|max:1000', 'steps.*' => 'array:at,event', 'steps.*.at' => 'required|date', 'steps.*.event' => 'nullable|array']);
        abort_unless($v['draft_revision'] === $workflow->draft_revision, 409, 'Draft changed.');
        foreach ($v['steps'] as $step) {
            if ($event = $step['event'] ?? null) {
                abort_unless(($event['organization_uuid'] ?? null) === $organization->uuid && collect($workflow->workflow['bindings'])->contains('device_uuid', $event['device_uuid'] ?? null), 422, 'Simulation event is outside this workflow.');
            }
        }

        return [...$this->runtime->request('POST', '/internal/dag/simulate', ['workflow' => $workflow->workflow, 'steps' => $v['steps']]), 'draft_revision' => $workflow->draft_revision];
    }

    /** The automation and the deployment asked for; WorkflowController::deploy answers it with 202. */
    public function deploy(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'activate', $workflow);
        $v = $r->validate(['operation_uuid' => 'required|uuid', 'target_state' => 'required|in:active,inactive', 'draft_revision' => 'required|integer|min:1', 'expected_generation' => 'required|integer|min:0', 'command_grants' => 'sometimes|array|max:100']);
        $d = app(DagDeployment::class)->request($workflow, $v, $r->user());

        return ['data' => $this->view($workflow->fresh()), 'deployment' => $d];
    }

    public function execution(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'view', $workflow);

        $execution = $workflow->applied_deployment_uuid ? $this->runtime->request('GET', '/internal/dag/execution', ['operation_uuid' => $workflow->applied_deployment_uuid, 'organization_uuid' => $organization->uuid]) : null;
        if (is_string($execution['stopped_reason'] ?? null)) {
            $execution['stopped_reason'] = DagDiagnostic::forWorkflow($execution['stopped_reason'], $workflow->workflow, $organization->id);
        }

        return ['data' => $execution];
    }

    public function history(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'view', $workflow);
        $p = DB::table('automation_actions')->whereIn('automation_deployment_id', DB::table('automation_deployments')->where('automation_workflow_id', $workflow->id)->select('id'))->orderByDesc('created_at')->paginate(25);

        return ['data' => $p->items(), 'meta' => ['current_page' => $p->currentPage(), 'last_page' => $p->lastPage(), 'total' => $p->total()]];
    }

    public function timeline(Request $r, Organization $organization, Workflow $workflow, ?string $evaluation = null): array
    {
        $this->auth->authorize($r->user(), $organization, 'view', $workflow);
        abort_unless(($workflow->workflow['schema_version'] ?? '') === 'automation-workflow.v2', 422, 'Execution timelines require a v2 workflow.');
        $input = $r->validate(['before' => 'sometimes|integer|min:1|max:9223372036854775807']);
        if ($evaluation !== null) {
            validator(['evaluation' => $evaluation], ['evaluation' => 'required|integer|min:1|max:9223372036854775807'])->validate();
        }

        return app(DagTimeline::class)->read($organization, $workflow, isset($input['before']) ? (string) $input['before'] : null, $evaluation);
    }

    public function series(Request $r, Organization $organization, Workflow $workflow): array
    {
        $this->auth->authorize($r->user(), $organization, 'view', $workflow);
        abort_unless(($workflow->workflow['schema_version'] ?? '') === 'automation-workflow.v2', 422, 'Execution history requires a v2 workflow.');
        $input = $r->validate(['hours' => 'sometimes|integer|min:1|max:168']);

        return app(DagTimeline::class)->series($organization, $workflow, (int) ($input['hours'] ?? 6));
    }

    public function settings(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, $r->isMethod('PUT') ? 'activate' : 'view');
        DB::table('automation_settings')->insertOrIgnore(['organization_id' => $organization->id]);
        if ($r->isMethod('PUT')) {
            $v = $r->validate(['revision' => 'required|integer|min:0', 'enabled' => 'required|boolean', 'stopped' => 'required|boolean']);
            DB::transaction(function () use ($organization, $v, $r) {
                $q = DB::table('automation_settings')->where('organization_id', $organization->id);
                $s = (clone $q)->lockForUpdate()->first();
                abort_unless($s->revision === $v['revision'], 409, 'Settings changed.');
                $q->update([...$v, 'revision' => $s->revision + 1]);
                if (! $v['enabled'] || $v['stopped']) {
                    DB::table('automation_actions')->where('organization_id', $organization->id)->where('status', 'accepted')->update(['status' => 'cancelled', 'diagnostic' => 'Organization automation stopped.', 'updated_at' => now()]);
                }DeviceAudit::record('automation.settings_changed', $organization->id, $r->user()->id, null, $v);
            });
        }
        $settings = (array) DB::table('automation_settings')->where('organization_id', $organization->id)->first();
        $settings['enabled'] = (bool) $settings['enabled'];
        $settings['stopped'] = (bool) $settings['stopped'];

        return ['data' => $settings];
    }

    public function resources(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, 'view');
        $r->validate(['search' => 'sometimes|nullable|string|max:255', 'page' => 'sometimes|integer|min:1', 'controllable' => 'sometimes|boolean', 'device_uuid' => 'sometimes|uuid']);
        $controllable = $r->boolean('controllable');
        $query = Device::where('organization_id', $organization->id)->whereNotNull('applied_configuration_uuid')
            ->when($r->filled('search'), fn ($q) => $q->where('name', 'like', '%'.$r->string('search').'%'))
            ->when($r->filled('device_uuid'), fn ($q) => $q->where('uuid', $r->string('device_uuid')));
        if ($controllable) {
            app(DeviceAuthorization::class)->authorize($r->user(), DevicePermission::COMMAND, $organization);
            // Filter before pagination, including the applied mapping rather than just profile capability.
            $query->where('lifecycle', 'active')->whereIn('deployment_status', ['applied', 'failed'])->whereHas('configurations', function ($q) {
                $q->whereColumn('device_configurations.uuid', 'devices.applied_configuration_uuid');
                if (DB::connection()->getDriverName() === 'pgsql') {
                    $q->whereRaw("EXISTS (SELECT 1 FROM jsonb_array_elements((definition->>'profile_canonical_json')::jsonb->'parameters') p, jsonb_array_elements(definition->'mappings') m WHERE p->>'uuid' = m->>'parameter_uuid' AND p->>'accepts_command' = 'true' AND p->>'reports_state' = 'true' AND COALESCE(m->>'command_metric', '') <> '')");
                } else {
                    $q->whereRaw("EXISTS (SELECT 1 FROM json_each(json_extract(definition, '$.profile_canonical_json'), '$.parameters') p, json_each(definition, '$.mappings') m WHERE json_extract(p.value, '$.uuid') = json_extract(m.value, '$.parameter_uuid') AND json_extract(p.value, '$.accepts_command') = 1 AND json_extract(p.value, '$.reports_state') = 1 AND COALESCE(json_extract(m.value, '$.command_metric'), '') <> '')");
                }
            });
        }
        $page = $query->orderBy('id')->paginate(25, ['*'], 'page', $r->integer('page', 1));
        // Polled readings arrive up to one poll interval after they were observed, and a
        // binding's freshness counts from the observed time; the editor sizes it from this.
        $polled = DeviceInstallation::whereIn('device_id', $page->getCollection()->modelKeys())->whereNull('ended_at')->with('candidate.adapter')->get()
            ->mapWithKeys(fn ($installation) => [$installation->device_id => $installation->candidate?->adapter?->pollIntervalSeconds()]);

        return ['data' => $page->getCollection()->map(function ($device) use ($controllable, $polled) {
            $c = $device->configurations()->where('uuid', $device->applied_configuration_uuid)->first();
            $p = $c ? json_decode($c->definition['profile_canonical_json'], true) : [];
            // A command point that takes equipment out of automatic says which value is automatic (spec 040).
            $overrides = $controllable ? app(Overrides::class)->points($device) : [];
            $parameters = collect($p['parameters'] ?? [])->filter(function ($p) use ($c, $controllable) {
                $mapping = collect($c->definition['mappings'] ?? [])->firstWhere('parameter_uuid', $p['uuid']);

                return $mapping && (! $controllable || (($p['accepts_command'] ?? false) && ($p['reports_state'] ?? false) && ($mapping['command_metric'] ?? null)));
            })->map(fn (array $p) => isset($overrides[$p['key'] ?? '']) ? [...$p, 'override' => ['automatic' => $overrides[$p['key']]['automatic']]] : $p)->values();

            return ['device_uuid' => $device->uuid, 'name' => $device->name, 'configuration_uuid' => $device->applied_configuration_uuid, 'generation' => $device->applied_generation, 'poll_interval_seconds' => $polled[$device->id] ?? null, 'parameters' => $parameters];
        }), 'meta' => ['current_page' => $page->currentPage(), 'last_page' => $page->lastPage(), 'total' => $page->total(), 'override_default_duration' => $organization->override_default_duration]];
    }

    public function health(Request $r, Organization $organization): array
    {
        $this->auth->authorize($r->user(), $organization, 'view');

        return ['data' => [...$this->runtime->request('GET', '/internal/dag/health', ['organization_uuid' => $organization->uuid]), 'actions' => DB::table('automation_actions')->where('organization_id', $organization->id)->selectRaw('status, count(*) as count')->groupBy('status')->pluck('count', 'status')]];
    }

    public function reconcile(Request $r, Organization $organization, string $command): array
    {
        $this->auth->authorize($r->user(), $organization, 'activate');
        $v = $r->validate(['note' => 'required|string|min:10|max:2000', 'confirmed' => 'required|accepted']);

        return DB::transaction(function () use ($r, $organization, $command, $v) {
            $c = DeviceCommand::where('uuid', $command)->firstOrFail();
            $device = Device::where('organization_id', $organization->id)->whereKey($c->device_id)->lockForUpdate()->firstOrFail();
            app(DeviceAuthorization::class)->authorize($r->user(), DevicePermission::COMMAND, $organization, $device);
            abort_unless(in_array($c->status, ['uncertain', 'timed_out'], true), 409, 'This command does not require reconciliation.');
            $check = $this->runtime->request('POST', '/internal/command-check', ['organization_uuid' => $organization->uuid, 'device_uuid' => $device->uuid, 'configuration_uuid' => $c->configuration->uuid, 'parameter_uuid' => $c->parameter_uuid, 'value' => $c->value]);
            abort_unless($check['already_at_target'] ?? false, 409, 'A fresh reported target state is required to reconcile this command.');
            DB::table('automation_command_reconciliations')->insertOrIgnore(['command_uuid' => $c->uuid, 'user_id' => $r->user()->id, 'note' => $v['note'], 'created_at' => now()]);
            DB::table('automation_command_targets')->where('device_id', $device->id)->where('parameter_uuid', $c->parameter_uuid)->where('uncertain_command_uuid', $c->uuid)->update(['uncertain_command_uuid' => null]);
            DeviceAudit::record('automation.command_reconciled', $organization->id, $r->user()->id, $c->uuid, ['note' => $v['note']]);

            return ['data' => ['command_uuid' => $c->uuid, 'reconciled' => true]];
        });
    }

    private const VIEW = ['uuid', 'name', 'draft_revision', 'workflow', 'definition_hash', 'layout', 'layout_revision', 'deployment_generation', 'deployment_status', 'desired_deployment_uuid', 'applied_deployment_uuid', 'pending_operation_uuid'];

    public function view(Workflow $w): array
    {
        $deployment = DB::table('automation_deployments')->where('automation_workflow_id', $w->id)->orderByDesc('generation')->first();
        // The draft revision that runs (or is being applied), so the editor knows whether saved changes still need applying.
        $desired = $w->desired_deployment_uuid ? DB::table('automation_deployments')->where('uuid', $w->desired_deployment_uuid)->first(['draft_revision', 'commands_held']) : null;
        $active = $desired?->draft_revision;
        // Why its commands are not being sent: writing is off, or the approver lost the permission (spec 040 FR-035).
        $held = $desired?->commands_held ? json_decode($desired->commands_held, true) : null;

        // Archived as moved, and the bound devices that moved away (spec 031): the editor names them.
        $movedTo = $w->archived_by_move_id ? CarriedItems::movedTo([$w->id]) : [];

        return [...$w->only(self::VIEW), ...$w->archiveState(), 'moved_to' => $movedTo[$w->id] ?? null,
            'moved_devices' => array_values(MovedDevices::among($w->organization_id, WorkflowRewrite::devices($w->workflow ?? []))),
            'deployment_diagnostic' => DagDiagnostic::forWorkflow($deployment?->diagnostic, $w->workflow, $w->organization_id), 'active_revision' => $active, 'commands_held' => $held];
    }
}
