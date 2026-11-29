<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Integrations;

use App\Domain\Automation\Models\Alert;
use App\Domain\Automation\Models\Deployment;
use App\Domain\Automation\Models\Workflow;
use App\Domain\Automation\Services\AlertProjector;
use App\Domain\Devices\Models\Device;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Integrations\Models\Webhook;
use App\Domain\Integrations\Models\WebhookDelivery;
use App\Domain\Integrations\Services\WebhookDestination;
use App\Domain\Integrations\Services\WebhookDispatch;
use App\Domain\Integrations\Services\WebhookTransport;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Database\Seeders\DatabaseSeeder;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Tests\TestCase;

/**
 * An application sees the alert of a DAG automation (`automation-workflow.v2`) only when
 * every device the automation reads is granted, in the alert reads, the event feed and
 * webhooks alike. A rule with one binding is judged by that device, as before.
 */
final class DagAlertScopeTest extends TestCase
{
    use RefreshDatabase;

    private Organization $org;

    private User $actor;

    private Device $sensor;

    private Device $meter;

    private Device $valve;

    private IntegrationApplication $application;

    private string $token;

    private string $base;

    protected function setUp(): void
    {
        parent::setUp();
        $this->seed(DatabaseSeeder::class);
        $this->org = Organization::where('slug', 'acme-manufacturing')->firstOrFail();
        $this->actor = User::where('is_super_admin', true)->firstOrFail();
        $this->sensor = Device::create(['organization_id' => $this->org->id, 'code' => 'leak-1', 'name' => 'Leak sensor']);
        $this->meter = Device::create(['organization_id' => $this->org->id, 'code' => 'meter-1', 'name' => 'Water meter']);
        $this->valve = Device::create(['organization_id' => $this->org->id, 'code' => 'valve-1', 'name' => 'Shut-off valve']);
        $this->application = IntegrationApplication::create(['organization_id' => $this->org->id, 'name' => 'Consumer', 'abilities' => ['alerts:read', 'events:read'], 'device_uuids' => [$this->sensor->uuid]])->fresh();
        $secret = Str::random(40);
        $token = $this->application->tokens()->create(['name' => 'test', 'token' => hash('sha256', $secret), 'abilities' => ['alerts:read', 'events:read'], 'expires_at' => now()->addDay()]);
        $this->token = $token->id.'|'.$secret;
        $this->base = '/api/integration/v1/organizations/'.$this->org->uuid;
    }

    private function read(string $path)
    {
        Auth::forgetGuards();

        return $this->withToken($this->token)->getJson($this->base.$path);
    }

    /**
     * A DAG automation that reads the given devices and raises an alert; with `$commands`
     * it also commands that device, which it binds first.
     *
     * @param  list<Device>  $reads
     */
    private function graph(array $reads, ?Device $commands = null): array
    {
        $bindings = $commands ? [['role' => 'actuator', 'device_uuid' => $commands->uuid]] : [];
        $nodes = [['id' => 'alert', 'type' => 'action.alert.v1', 'config' => ['title' => 'Water leak']]];
        if ($commands) {
            $nodes[] = ['id' => 'close', 'type' => 'action.command.v1', 'config' => ['binding' => 'actuator', 'value' => false]];
        }
        foreach ($reads as $i => $device) {
            $bindings[] = ['role' => 'reading_'.$i, 'device_uuid' => $device->uuid];
            $nodes[] = ['id' => 'reading_'.$i, 'type' => 'source.parameter.v1', 'config' => ['binding' => 'reading_'.$i]];
        }

        return ['schema_version' => 'automation-workflow.v2', 'bindings' => $bindings, 'nodes' => $nodes, 'edges' => []];
    }

    /** The alert the runtime's transition raises (or clears) for an execution of this definition. */
    private function raise(array $definition, string $type = 'activated'): Alert
    {
        $workflow = Workflow::create(['organization_id' => $this->org->id, 'name' => 'Water leak', 'workflow' => $definition, 'definition' => $definition, 'definition_hash' => str_repeat('a', 64), 'updated_by' => $this->actor->id]);
        $deployment = Deployment::create(['automation_workflow_id' => $workflow->id, 'generation' => 1, 'draft_revision' => 1, 'target' => 'active', 'status' => 'succeeded', 'definition' => $definition, 'definition_hash' => str_repeat('a', 64), 'created_by' => $this->actor->id, 'created_at' => now()]);

        return $this->transition($deployment, $type);
    }

    private function transition(Deployment $deployment, string $type): Alert
    {
        $workflow = Workflow::findOrFail($deployment->automation_workflow_id);
        DB::transaction(fn () => app(AlertProjector::class)->project($workflow, $deployment, ['id' => hash('sha256', $deployment->uuid.':'.$type), 'type' => $type, 'episode' => 1, 'occurred_at' => now()->toIso8601String()]));

        return Alert::where('automation_deployment_id', $deployment->id)->firstOrFail();
    }

    /** @return list<string> */
    private function feed(): array
    {
        return $this->read('/events')->assertOk()->json('data.*.data.uuid');
    }

    public function test_an_alert_of_an_automation_on_a_granted_device_is_listed_read_and_fed(): void
    {
        $alert = $this->raise($this->graph([$this->sensor]));

        $this->read('/alerts')->assertOk()->assertJsonPath('meta.total', 1)->assertJsonPath('data.0.uuid', $alert->uuid)
            ->assertJsonPath('data.0.device_uuid', $this->sensor->uuid)->assertJsonPath('data.0.workflow_name', 'Water leak')->assertJsonPath('data.0.condition', 'active');
        $this->read('/alerts/'.$alert->uuid)->assertOk()->assertJsonPath('data.device_uuid', $this->sensor->uuid);
        $this->assertSame([$alert->uuid], $this->feed());
        $this->read('/events')->assertJsonPath('data.0.type', 'alert.activated.v1')->assertJsonPath('data.0.data.device_uuid', $this->sensor->uuid);
    }

    public function test_an_alert_that_reads_a_device_outside_the_grant_is_not_seen(): void
    {
        // The granted sensor is bound first, so the event's own device is granted.
        $alert = $this->raise($this->graph([$this->sensor, $this->meter]));

        $this->read('/alerts')->assertOk()->assertJsonPath('meta.total', 0);
        $this->read('/alerts/'.$alert->uuid)->assertNotFound();
        $this->assertSame([], $this->feed());

        // Granting the second device shows it everywhere.
        $this->application->update(['device_uuids' => [$this->sensor->uuid, $this->meter->uuid]]);
        $this->read('/alerts')->assertJsonPath('meta.total', 1)->assertJsonPath('data.0.device_uuid', $this->sensor->uuid);
        $this->read('/alerts/'.$alert->uuid)->assertOk();
        $this->assertSame([$alert->uuid], $this->feed());
    }

    public function test_an_alert_of_an_automation_on_an_ungranted_device_is_not_seen(): void
    {
        $alert = $this->raise($this->graph([$this->meter]));

        $this->read('/alerts')->assertOk()->assertJsonPath('meta.total', 0);
        $this->read('/alerts/'.$alert->uuid)->assertNotFound();
        $this->assertSame([], $this->feed());
    }

    public function test_a_device_the_automation_only_commands_neither_hides_the_alert_nor_is_named(): void
    {
        // The valve is the first binding and is not granted; the automation reads the sensor.
        $alert = $this->raise($this->graph([$this->sensor], $this->valve));

        $this->read('/alerts')->assertOk()->assertJsonPath('meta.total', 1)->assertJsonPath('data.0.uuid', $alert->uuid)->assertJsonPath('data.0.device_uuid', $this->sensor->uuid);
        $this->read('/events')->assertJsonPath('data.0.data.device_uuid', $this->sensor->uuid);
        $this->assertStringNotContainsString($this->valve->uuid, (string) $this->read('/alerts/'.$alert->uuid)->assertOk()->getContent());
    }

    public function test_condition_filters_the_alerts_of_automations(): void
    {
        $active = $this->raise($this->graph([$this->sensor]));
        $cleared = $this->raise($this->graph([$this->sensor]));
        $this->transition(Deployment::findOrFail($cleared->automation_deployment_id), 'cleared');

        $this->read('/alerts')->assertJsonPath('meta.total', 2);
        $this->read('/alerts?condition=active')->assertJsonPath('meta.total', 1)->assertJsonPath('data.0.uuid', $active->uuid);
        $this->read('/alerts?condition=cleared')->assertJsonPath('meta.total', 1)->assertJsonPath('data.0.uuid', $cleared->uuid)->assertJsonPath('data.0.condition', 'cleared');
    }

    public function test_a_rule_with_one_binding_is_judged_by_that_device_as_before(): void
    {
        $alerts = [];
        foreach ([$this->sensor, $this->meter] as $device) {
            $alerts[] = $this->raise(['binding' => ['device_uuid' => $device->uuid]]);
        }
        // One made without its listed devices, as older rows and fixtures are.
        $bare = Deployment::create(['automation_workflow_id' => $alerts[0]->automation_workflow_id, 'generation' => 2, 'draft_revision' => 1, 'target' => 'active', 'status' => 'succeeded', 'definition' => ['binding' => ['device_uuid' => $this->sensor->uuid]], 'definition_hash' => str_repeat('a', 64), 'created_by' => $this->actor->id, 'created_at' => now()]);
        $unlisted = Alert::create(['organization_id' => $this->org->id, 'automation_workflow_id' => $bare->automation_workflow_id, 'automation_deployment_id' => $bare->id, 'episode' => 1, 'activated_at' => now()]);

        $this->assertEqualsCanonicalizing([$alerts[0]->uuid, $unlisted->uuid], $this->read('/alerts')->assertOk()->json('data.*.uuid'));
        $this->read('/alerts/'.$alerts[0]->uuid)->assertOk()->assertJsonPath('data.device_uuid', $this->sensor->uuid);
        $this->read('/alerts/'.$unlisted->uuid)->assertOk()->assertJsonPath('data.device_uuid', $this->sensor->uuid);
        $this->read('/alerts/'.$alerts[1]->uuid)->assertNotFound();
        $this->assertSame([$alerts[0]->uuid], $this->feed());
    }

    public function test_a_webhook_does_not_deliver_the_alert_of_an_automation_that_reads_an_ungranted_device(): void
    {
        config(['webhooks.allowed_hosts' => ['receiver.example.test']]);
        app()->instance(WebhookDestination::class, new class extends WebhookDestination
        {
            protected function resolve(string $host): array
            {
                return ['8.8.8.8'];
            }
        });
        Auth::forgetGuards();
        $this->actingAs($this->actor)->putJson('/api/v1/organizations/'.$this->org->uuid.'/applications/'.$this->application->uuid.'/webhook', ['revision' => 0, 'url' => 'https://receiver.example.test/events'])->assertOk();
        $hook = Webhook::firstOrFail();
        $hidden = $this->raise($this->graph([$this->sensor, $this->meter]));
        $seen = $this->raise($this->graph([$this->sensor]));
        $transport = $this->mock(WebhookTransport::class);
        $transport->shouldReceive('send')->once()->withArgs(fn ($url, $target, $body) => json_decode($body, true)['data']['uuid'] === $seen->uuid)->andReturn(200);

        app(WebhookDispatch::class)->tick($hook->id);
        $this->travel(2)->seconds();
        app(WebhookDispatch::class)->tick($hook->id);

        $this->assertSame(1, WebhookDelivery::count());
        $this->assertSame('delivered', WebhookDelivery::firstOrFail()->status);
        $this->assertStringNotContainsString($hidden->uuid, WebhookDelivery::firstOrFail()->body);
    }
}
