<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Devices;

use App\Domain\Automation\Models\Deployment;
use App\Domain\Automation\Models\Workflow;
use App\Domain\Automation\Services\DagActions;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\Devices\Models\Device;
use App\Domain\Shared\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Permission\PermissionRegistrar;

/**
 * Automations that command a building (spec 040 pull request 4, FR-032 to FR-035): a
 * grant's value is checked against the point's limits at the review, a command to an
 * override point carries the grant's duration and its override is listed with the
 * automation and its approver, and commands stop with a reason on the automation when
 * writing is turned off or the approver lost the permission.
 */
final class AutomationCommandsTest extends CollectedDeviceTestCase
{
    private const SETTING = ['binding' => 'flow', 'value' => 20, 'cooldown_seconds' => 60, 'ttl_seconds' => 30];

    /** An automation that sets the flow when it reads above 25, saved and not yet on. */
    private function automationFor(Device $device, array $setting = self::SETTING): Workflow
    {
        $this->automationsOn($this->a);
        $device->refresh();
        $graph = ['schema_version' => 'automation-workflow.v2',
            'bindings' => [['role' => 'flow', 'device_uuid' => $device->uuid, 'configuration_uuid' => $device->applied_configuration_uuid, 'generation' => $device->applied_generation,
                'parameter_uuid' => $this->parameter($device), 'data_type' => 'number', 'unit' => 'L/min', 'fresh_seconds' => 120]],
            'nodes' => [['id' => 'read', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'flow']], ['id' => 'high', 'type' => 'compare.v1', 'config' => ['operator' => 'gt', 'value' => 25]],
                ['id' => 'command', 'type' => 'action.command.v1', 'config' => $setting]],
            'edges' => [['source' => 'read', 'source_port' => 'out', 'target' => 'high', 'target_port' => 'in'], ['source' => 'high', 'source_port' => 'out', 'target' => 'command', 'target_port' => 'in']]];
        $uuid = $this->postJson($this->in($this->a).'/workflows', ['name' => 'Hold the valve when it runs fast', 'workflow' => $graph])->assertCreated()->json('data.uuid');

        return Workflow::where('uuid', $uuid)->firstOrFail();
    }

    private function activate(Workflow $workflow, array $grant = []): TestResponse
    {
        return $this->postJson($this->in($this->a).'/workflows/'.$workflow->uuid.'/deployments', ['operation_uuid' => (string) Str::uuid(), 'target_state' => 'active',
            'draft_revision' => $workflow->fresh()->draft_revision, 'expected_generation' => $workflow->fresh()->deployment_generation,
            'command_grants' => [['node_id' => 'command', 'binding' => 'flow', 'value' => 20, 'cooldown_seconds' => 60, 'max_per_minute' => 1, 'expires_at' => null, ...$grant]]]);
    }

    /** The runtime asks for the automation's command once; returns the action row. */
    private function trigger(Workflow $workflow, string $key): object
    {
        $workflow->refresh();
        $deployment = Deployment::where('uuid', $workflow->desired_deployment_uuid)->firstOrFail();
        $intent = ['id' => hash('sha256', $key), 'operation_uuid' => $deployment->uuid, 'organization_uuid' => $this->a->uuid, 'workflow_uuid' => $workflow->uuid, 'node_id' => 'command',
            'kind' => 'action.command.v1', 'config' => $deployment->definition['nodes'][2]['config'], 'expires_at' => now()->addSeconds(30)->toIso8601String(), 'occurred_at' => now()->toIso8601String()];
        $actions = app(DagActions::class);
        DB::transaction(fn () => $actions->accept($intent));
        $actions->tick($intent['id']);

        return DB::table('automation_actions')->where('id', $intent['id'])->first();
    }

    private function held(Workflow $workflow): ?array
    {
        return $this->getJson($this->in($this->a).'/workflows/'.$workflow->uuid)->assertOk()->json('data.commands_held');
    }

    public function test_the_review_refuses_a_value_outside_the_points_limits_and_a_duration_that_overrides_nothing(): void
    {
        $device = $this->collected();
        $workflow = $this->automationFor($device, [...self::SETTING, 'value' => 80]);
        $this->activate($workflow, ['value' => 80])->assertUnprocessable()
            ->assertJsonPath('errors.command_grants.0', 'Level 3 blind group · Flow rate: Send a value from 0 to 50.');

        $automatic = $this->automationFor($device, [...self::SETTING, 'value' => 0]);
        $this->activate($automatic, ['value' => 0, 'override_duration' => 'one_hour'])->assertUnprocessable()
            ->assertJsonPath('errors.command_grants.0', 'Level 3 blind group · Flow rate: a duration is for a setting that takes equipment out of automatic.');
        $this->activate($automatic, ['value' => 0, 'override_duration' => 'a_fortnight'])->assertUnprocessable();
        $this->assertSame(0, Deployment::count());

        // The editor learns which point takes the equipment out of automatic.
        $resource = $this->getJson($this->in($this->a).'/workflows/dag/resources?controllable=1&device_uuid='.$device->uuid)->assertOk();
        $this->assertSame(['automatic' => 0], collect($resource->json('data.0.parameters'))->firstWhere('key', 'flow_rate')['override']);
        $this->assertSame('four_hours', $resource->json('meta.override_default_duration'));
    }

    public function test_an_automations_override_lasts_as_its_grant_says_and_is_listed_with_the_automation_and_its_approver(): void
    {
        $device = $this->collected();
        $workflow = $this->automationFor($device);
        $this->activate($workflow, ['override_duration' => 'one_hour'])->assertStatus(202);
        $this->deployed($workflow);

        $action = $this->trigger($workflow, 'first');
        $this->assertSame('accepted', $action->status);
        $command = $device->commands()->where('uuid', $action->command_uuid)->firstOrFail();
        $this->assertSame(['one_hour', $workflow->id, $this->mover->id], [$command->override_duration, $command->automation_workflow_id, $command->created_by]);
        $this->assertEqualsWithDelta(now()->addHour()->timestamp, $command->override_release_at->timestamp, 5);
        $this->outcome($device, $command->uuid, 'observed');

        $open = $this->open();
        $this->assertCount(1, $open);
        $this->assertSame([['uuid' => $workflow->uuid, 'name' => 'Hold the valve when it runs fast'], $this->mover->id, 20],
            [$open[0]['automation'], $open[0]['made_by']['user_id'], $open[0]['value']]);
        $this->assertNull($this->held($workflow));
    }

    public function test_commands_stop_with_a_reason_while_writing_is_off_and_start_again_when_it_is_on(): void
    {
        $device = $this->collected();
        $workflow = $this->automationFor($device);
        $this->activate($workflow)->assertStatus(202);
        $this->deployed($workflow);
        $writing = $this->in($this->a).'/adapter-connections/'.AdapterConnection::firstOrFail()->uuid.'/writing';
        $this->putJson($writing, ['enabled' => false])->assertOk();

        $action = $this->trigger($workflow, 'off');
        $this->assertSame(['failed', 'Writing is turned off on the connection Example Tower BMS.', null], [$action->status, $action->diagnostic, $action->command_uuid]);
        $this->assertSame(0, $device->commands()->count());
        $this->assertSame(['connection_off', 'Writing is turned off on the connection Example Tower BMS.'], array_values(array_intersect_key($this->held($workflow), array_flip(['reason', 'message']))));

        $this->putJson($writing, ['enabled' => true])->assertOk();
        $this->travel(2)->minutes();
        $this->assertSame('accepted', $this->trigger($workflow, 'on')->status);
        $this->assertNull($this->held($workflow));
    }

    public function test_commands_stop_with_a_reason_when_the_approver_may_no_longer_control_the_device(): void
    {
        $device = $this->collected();
        $workflow = $this->automationFor($device);
        $approver = $this->operator();
        $this->grant($approver, ['Workflow.view', 'Workflow.manage', 'Workflow.activate']);
        $this->as($approver, fn () => $this->activate($workflow)->assertStatus(202));
        $this->deployed($workflow);
        $this->grant($approver, ['Device.command'], revoke: true);

        $action = $this->trigger($workflow, 'lost');
        $message = 'Operator, who approved its commands, can no longer control Level 3 blind group. Somebody who can must activate this automation again.';
        $this->assertSame(['failed', $message], [$action->status, $action->diagnostic]);
        $this->assertSame(0, $device->commands()->count());
        $this->assertSame('approver_lost_permission', $this->held($workflow)['reason']);
    }

    /** @param  list<string>  $permissions */
    private function grant(User $user, array $permissions, bool $revoke = false): void
    {
        $registrar = app(PermissionRegistrar::class);
        $previous = $registrar->getPermissionsTeamId();
        $registrar->setPermissionsTeamId($this->a->id);
        $revoke ? $user->revokePermissionTo($permissions) : $user->givePermissionTo($permissions);
        $registrar->setPermissionsTeamId($previous);
        $registrar->forgetCachedPermissions();
    }
}
