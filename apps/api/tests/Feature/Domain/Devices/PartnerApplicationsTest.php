<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Devices;

use App\Domain\Agents\Models\AgentConnection;
use App\Domain\Audit\Models\Activity;
use App\Domain\Automation\Models\Alert;
use App\Domain\Automation\Models\Deployment;
use App\Domain\Automation\Models\Workflow;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Integrations\Models\IntegrationApplication;
use App\Domain\Shared\Models\User;
use Illuminate\Foundation\Http\Middleware\ValidateCsrfToken;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Permission\PermissionRegistrar;
use Tests\Support\Agents\AgentFixtures;

/**
 * Applications acting for a person (spec 040 pull request 5, ADR-033, FR-022 to FR-029):
 * a person connects a partner application at `operate`; it sends a command for a granted
 * device as that person, reads it, learns its outcome from the event feed, and
 * acknowledges an alert. Outside the grant, without the permission, with an application
 * token, or once disconnected, it is refused; an AI agent is never connected at `operate`.
 */
final class PartnerApplicationsTest extends CollectedDeviceTestCase
{
    use AgentFixtures;

    private const CALLBACK = 'https://twin.example.com/oauth/callback';

    private Device $device;

    /** @var array{uuid: string, revision: int, abilities: list<string>} */
    private array $application;

    private string $clientId;

    private string $secret;

    private ?string $applicationToken = null;

    protected function setUp(): void
    {
        parent::setUp();
        $this->usePassportTestKeys();
        config(['agents.enabled' => true, 'agents.partners_enabled' => true, 'app.frontend_url' => 'https://app.example.test']);
        $this->withoutMiddleware(ValidateCsrfToken::class);
        $this->a->forceFill(['partner_connections_enabled' => true, 'agent_access_enabled' => true])->save();
        $this->actingAs($this->mover, 'sanctum');
        $this->device = $this->collected();
        $this->application = $this->postJson($this->in($this->a).'/applications', ['name' => 'Twin Studio', 'abilities' => ['devices:read', 'alerts:read', 'events:read'], 'device_uuids' => [$this->device->uuid]])->assertCreated()->json('data');
        $client = $this->postJson($this->in($this->a).'/applications/'.$this->application['uuid'].'/partner-client', ['revision' => $this->application['revision'], 'redirect_uris' => [self::CALLBACK]])->assertCreated()->json('data');
        $this->application['revision'] = $client['revision'];
        $this->clientId = $client['client_id'];
        $this->secret = $client['client_secret'];
    }

    /** Connects the application for a person through the real flow; returns the access token. */
    private function connect(User $person): string
    {
        $verifier = Str::random(64);
        $challenge = rtrim(strtr(base64_encode(hash('sha256', $verifier, true)), '+/', '-_'), '=');
        $this->signOutEverywhere();
        $this->actingAs($person, 'web')->get('/oauth/authorize?'.http_build_query(['response_type' => 'code', 'client_id' => $this->clientId, 'redirect_uri' => self::CALLBACK,
            'state' => 's', 'code_challenge' => $challenge, 'code_challenge_method' => 'S256']))->assertRedirect();
        $pending = $this->withHeader('Origin', 'http://localhost')->actingAs($person, 'web')->getJson('/api/v1/agent-authorizations/current')->assertOk()->json('data');
        $this->assertSame(['operate'], $pending['access_levels']);
        $this->assertSame('Twin Studio', $pending['application']['name']);
        $this->assertSame([$this->a->uuid], array_column($pending['organizations'], 'uuid'));
        $redirect = $this->withHeader('Origin', 'http://localhost')->actingAs($person, 'web')->postJson('/api/v1/agent-authorizations/approve', [
            'auth_token' => $pending['auth_token'], 'organization_uuid' => $this->a->uuid, 'access_level' => 'operate'])->assertOk()->json('data.redirect_to');
        parse_str((string) parse_url($redirect, PHP_URL_QUERY), $query);
        $this->signOutEverywhere();

        return $this->post('/oauth/token', ['grant_type' => 'authorization_code', 'client_id' => $this->clientId, 'client_secret' => $this->secret,
            'redirect_uri' => self::CALLBACK, 'code_verifier' => $verifier, 'code' => $query['code']])->assertOk()->json('access_token');
    }

    /** A call to the integration API with a bearer token, and nothing else signed in. */
    private function bearer(string $token, string $method, string $path, array $body = []): TestResponse
    {
        $this->signOutEverywhere();
        $response = $this->withToken($token)->json($method, '/api/integration/v1/organizations/'.$this->a->uuid.$path, $body);
        $this->signOutEverywhere();
        $this->actingAs($this->mover, 'sanctum');

        return $response;
    }

    private function command(string $token, Device $device, mixed $value): TestResponse
    {
        return $this->bearer($token, 'POST', '/devices/'.$device->uuid.'/commands/send', ['parameter_uuid' => $this->parameter($this->device), 'value' => $value, 'idempotency_key' => (string) Str::uuid()]);
    }

    /** The application's own token, with every ability it holds; issued once. */
    private function applicationToken(): string
    {
        return $this->applicationToken ??= $this->postJson($this->in($this->a).'/applications/'.$this->application['uuid'].'/token', ['revision' => $this->application['revision'], 'abilities' => $this->application['abilities'], 'expires_in_days' => 1])->assertCreated()->json('data.token');
    }

    private function withoutCommand(User $person): void
    {
        $registrar = app(PermissionRegistrar::class);
        $registrar->setPermissionsTeamId($this->a->id);
        $person->revokePermissionTo('Device.command');
        $registrar->forgetCachedPermissions();
    }

    public function test_a_person_connects_the_application_and_it_commands_for_them(): void
    {
        $operator = $this->operator();
        $token = $this->connect($operator);
        $connection = AgentConnection::where('user_id', $operator->id)->firstOrFail();
        $this->assertSame('operate', $connection->access_level->value);
        $this->assertSame(IntegrationApplication::where('uuid', $this->application['uuid'])->value('id'), $connection->integration_application_id);

        // What the person could command on the device: the flow, inside its limits (FR-029).
        $read = $this->bearer($token, 'GET', '/devices/'.$this->device->uuid)->assertOk();
        $this->assertSame([['uuid' => $this->parameter($this->device), 'key' => 'flow_rate', 'limits' => [0, 50], 'states' => null]], $read->json('data.commandable_parameters'));
        $this->assertArrayNotHasKey('commandable_parameters', $this->bearer($this->applicationToken(), 'GET', '/devices/'.$this->device->uuid)->assertOk()->json('data'));

        $sent = $this->command($token, $this->device, 0)->assertCreated()->json('data');
        $this->assertSame('pending', $sent['status']);
        $this->assertArrayNotHasKey('actor_name', $sent);
        $command = DeviceCommand::where('uuid', $sent['uuid'])->firstOrFail();
        $this->assertSame($operator->id, $command->created_by);
        $this->assertNotNull($command->integration_application_id);

        // The log names the person, with the application (FR-026).
        foreach (['command.prepared', 'command.confirmed'] as $action) {
            $entry = Activity::where('event', $action)->where('subject_uuid', $command->uuid)->firstOrFail();
            $this->assertSame($operator->id, (int) $entry->causer_id);
            $this->assertEquals(['uuid' => $this->application['uuid'], 'name' => 'Twin Studio'], $entry->properties['application']);
        }
        $this->assertEquals(['uuid' => $this->application['uuid'], 'name' => 'Twin Studio'], $this->getJson($this->in($this->a).'/devices/'.$this->device->uuid.'/commands')->assertOk()->json('data.0.application'));

        // Its outcome reaches the application's event feed without polling (FR-027).
        $this->outcome($this->device, $command->uuid, 'sent');
        $this->outcome($this->device, $command->uuid, 'observed');
        $this->assertSame('observed', $this->bearer($token, 'GET', '/commands/'.$command->uuid)->assertOk()->json('data.status'));
        $events = collect($this->bearer($this->applicationToken(), 'GET', '/events')->assertOk()->json('data'))->where('type', 'command.status.v1')->values();
        $this->assertSame(['sent', 'observed'], $events->pluck('data.status')->all());
        $this->assertSame($this->application['uuid'], $events[1]['data']['application_uuid']);
        $this->assertSame($command->uuid, $events[1]['data']['command_uuid']);
    }

    public function test_outside_the_grant_or_without_the_permission_it_is_refused(): void
    {
        $operator = $this->operator();
        $token = $this->connect($operator);
        $other = $this->unsourced('Not granted');

        // Outside the grant: not found, as for every integration read (FR-024).
        $this->command($token, $other, 0)->assertNotFound();
        $elsewhere = $this->bearer($token, 'GET', '/commands/'.Str::uuid())->assertNotFound();
        $this->assertSame('Command not found.', $elsewhere->json('message'));

        // A command without a parameter is refused before anything is prepared.
        $this->bearer($token, 'POST', '/devices/'.$this->device->uuid.'/commands/send', ['value' => 0])->assertUnprocessable();
        // Without a token, nothing is reached.
        $this->signOutEverywhere();
        $this->getJson('/api/integration/v1/organizations/'.$this->a->uuid.'/commands/'.Str::uuid())->assertUnauthorized();
        $this->postJson('/api/integration/v1/organizations/'.$this->a->uuid.'/alerts/'.Str::uuid().'/acknowledge')->assertUnauthorized();
        $this->actingAs($this->mover, 'sanctum');

        // In the grant, without the permission: refused at once.
        $this->withoutCommand($operator);
        $this->command($token, $this->device, 0)->assertForbidden();
        $this->assertSame([], $this->bearer($token, 'GET', '/devices/'.$this->device->uuid)->assertOk()->json('data.commandable_parameters'));
        $this->assertSame(0, DeviceCommand::count());

        // An application token never commands, whatever its abilities (FR-025).
        $applicationToken = $this->applicationToken();
        $this->command($applicationToken, $this->device, 0)->assertUnauthorized();
        $this->signOutEverywhere();
        $this->withToken($applicationToken)->postJson($this->in($this->a).'/devices/'.$this->device->uuid.'/commands/send', ['configuration_uuid' => $this->device->applied_configuration_uuid,
            'parameter_uuid' => $this->parameter($this->device), 'idempotency_key' => (string) Str::uuid(), 'value' => 0])->assertUnauthorized();
        $this->actingAs($this->mover, 'sanctum');
    }

    public function test_switching_off_disconnecting_or_revoking_stops_it(): void
    {
        $operator = $this->operator();
        $token = $this->connect($operator);
        $this->command($token, $this->device, 0)->assertCreated();

        $this->a->forceFill(['partner_connections_enabled' => false])->save();
        $this->command($token, $this->device, 0)->assertForbidden();
        $this->bearer($token, 'GET', '/commands/'.DeviceCommand::firstOrFail()->uuid)->assertForbidden();
        $this->a->forceFill(['partner_connections_enabled' => true])->save();

        // The person disconnects it from the portal: the next request is refused.
        $connection = AgentConnection::where('user_id', $operator->id)->firstOrFail();
        $this->signOutEverywhere();
        $this->actingAs($operator, 'sanctum')->deleteJson('/api/v1/me/agent-connections/'.$connection->uuid)->assertNoContent();
        $this->command($token, $this->device, 0)->assertUnauthorized();

        // Revoking the application disconnects whoever connected it again.
        $again = $this->connect($operator);
        $this->bearer($again, 'GET', '/devices/'.$this->device->uuid)->assertOk();
        $revision = IntegrationApplication::where('uuid', $this->application['uuid'])->value('revision');
        $this->postJson($this->in($this->a).'/applications/'.$this->application['uuid'].'/revoke', ['revision' => $revision])->assertOk();
        $this->bearer($again, 'GET', '/devices/'.$this->device->uuid)->assertUnauthorized();
        $this->assertSame('application_changed', AgentConnection::where('user_id', $operator->id)->latest('id')->firstOrFail()->revoked_reason->value);
    }

    public function test_a_second_command_is_told_who_holds_the_outstanding_one(): void
    {
        $operator = $this->operator();
        $token = $this->connect($operator);
        $this->command($token, $this->device, 0)->assertCreated();
        $refused = $this->command($token, $this->device, 1)->assertStatus(409)->json('message');
        $this->assertSame("A command for this parameter is already outstanding, sent by {$operator->name} through Twin Studio. Wait for its outcome.", $refused);
    }

    public function test_removing_the_client_disconnects_everybody_who_connected_it(): void
    {
        $operator = $this->operator();
        $token = $this->connect($operator);
        $this->bearer($token, 'GET', '/devices/'.$this->device->uuid)->assertOk();

        $this->signOutEverywhere();
        $this->actingAs($this->mover, 'sanctum');
        $revision = $this->deleteJson($this->in($this->a).'/applications/'.$this->application['uuid'].'/partner-client', ['revision' => $this->application['revision']])
            ->assertOk()->json('data.revision');
        $this->assertGreaterThan($this->application['revision'], $revision);
        $this->assertNull(IntegrationApplication::where('uuid', $this->application['uuid'])->value('oauth_client_id'));
        $this->bearer($token, 'GET', '/devices/'.$this->device->uuid)->assertUnauthorized();
        $this->assertNotNull(AgentConnection::where('user_id', $operator->id)->firstOrFail()->revoked_at);
    }

    public function test_it_acknowledges_an_alert_for_a_person_who_may(): void
    {
        $workflow = Workflow::create(['organization_id' => $this->a->id, 'name' => 'Valve watch', 'updated_by' => $this->mover->id, 'workflow' => [], 'definition' => [], 'definition_hash' => str_repeat('a', 64)]);
        $deployment = Deployment::create(['automation_workflow_id' => $workflow->id, 'created_by' => $this->mover->id, 'created_at' => now(), 'generation' => 1, 'draft_revision' => 1, 'target' => 'active', 'status' => 'applied', 'definition_hash' => str_repeat('a', 64), 'definition' => ['binding' => ['device_uuid' => $this->device->uuid]]]);
        $alert = Alert::create(['organization_id' => $this->a->id, 'automation_workflow_id' => $workflow->id, 'automation_deployment_id' => $deployment->id, 'episode' => 1, 'activated_at' => now()]);

        // A person who may command but not manage devices cannot acknowledge.
        $this->bearer($this->connect($this->operator()), 'POST', '/alerts/'.$alert->uuid.'/acknowledge')->assertForbidden();
        $this->bearer($this->connect($this->mover), 'POST', '/alerts/'.Str::uuid().'/acknowledge')->assertNotFound();
        $token = $this->connect($this->mover);
        $this->assertNotNull($this->bearer($token, 'POST', '/alerts/'.$alert->uuid.'/acknowledge')->assertOk()->json('data.acknowledged_at'));
        $this->assertSame($this->mover->id, $alert->fresh()->acknowledged_by);
        $this->assertSame('Twin Studio', Activity::where('event', 'alert.acknowledged')->firstOrFail()->properties['application']['name']);
        $this->assertSame(1, DB::table('integration_events')->where('type', 'alert.acknowledged.v1')->count());
    }

    public function test_an_ai_agent_is_never_connected_at_operate(): void
    {
        // Through consent: the agent's client offers read and draft, and operate is refused.
        $callback = 'https://claude.ai/api/mcp/auth_callback';
        $this->signOutEverywhere();
        $client = $this->postJson('/oauth/register', ['client_name' => 'Claude', 'redirect_uris' => [$callback]])->assertCreated()->json('client_id');
        $this->actingAs($this->mover, 'web')->get('/oauth/authorize?'.http_build_query(['response_type' => 'code', 'client_id' => $client, 'redirect_uri' => $callback, 'state' => 's',
            'code_challenge' => str_repeat('a', 43), 'code_challenge_method' => 'S256']))->assertRedirect();
        $pending = $this->withHeader('Origin', 'http://localhost')->actingAs($this->mover, 'web')->getJson('/api/v1/agent-authorizations/current')->assertOk()->json('data');
        $this->assertSame(['read', 'draft'], $pending['access_levels']);
        $this->assertNull($pending['application']);
        $this->withHeader('Origin', 'http://localhost')->actingAs($this->mover, 'web')->postJson('/api/v1/agent-authorizations/approve', [
            'auth_token' => $pending['auth_token'], 'organization_uuid' => $this->a->uuid, 'access_level' => 'operate'])->assertStatus(422);
        $this->assertSame(0, AgentConnection::count());

        // And a partner connection's token does not reach the MCP server.
        $token = $this->connect($this->operator());
        $refused = $this->mcp($token, 'tools/list')->assertOk();
        $this->assertStringContainsString('not for an AI agent', $refused->json('error.message'));
    }
}
