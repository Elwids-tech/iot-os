<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\DeviceAdapters;

use App\Domain\DeviceAdapters\Jobs\FollowWriteSwitches;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Notifications\CertificateExpiringNotification;
use App\Domain\DeviceAdapters\Services\AdapterService;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Database\Seeders\DatabaseSeeder;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request as ClientRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Tests\TestCase;

/** Collecting from an OPC UA server (spec 038 PR 5, US4): deploying a reviewed map and what the runtime reports. */
final class OpcuaCollectingTest extends TestCase
{
    use RefreshDatabase;

    private const NS = 'urn:example:bms:example-tower';

    private Organization $organization;

    private string $prefix;

    /** @var list<array{path: string, body: array}> */
    private array $manager = [];

    /** @var array<string, array> manager answers a test sets */
    private array $answers = [];

    protected function setUp(): void
    {
        parent::setUp();
        $this->seed(DatabaseSeeder::class);
        $this->organization = Organization::where('slug', 'acme-manufacturing')->firstOrFail();
        $this->actingAs(User::where('is_super_admin', true)->firstOrFail(), 'sanctum');
        $this->prefix = '/api/v1/organizations/'.$this->organization->uuid;
        config(['adapters.enabled' => true, 'adapters.manager_url' => 'http://adapter-manager.test', 'adapters.manager_token' => str_repeat('m', 64), 'adapters.queue_connection' => 'sync',
            'devices.broker_admin_url' => 'http://broker-admin.test', 'devices.broker_admin_token' => 'test-token']);
        Http::fake(function (ClientRequest $request) {
            $path = parse_url($request->url(), PHP_URL_PATH);
            if (str_starts_with($request->url(), 'http://broker-admin.test')) {
                return Http::response(['ok' => true]);
            }
            $this->manager[] = ['path' => $path, 'body' => $request->data()];

            if (isset($this->answers[$path])) {
                return Http::response($this->answers[$path]);
            }

            return Http::response(match ($path) {
                '/opcua/check' => ['valid' => true, 'problems' => [], 'totals' => ['devices' => 2, 'readings' => 1, 'points' => 2, 'rows_per_day' => 576], 'equipment' => []],
                '/deploy' => ['applied' => true, 'broker_url' => 'mqtts://localhost:19000', 'ca_certificate' => 'public-test-ca'],
                default => ['error' => 'unknown'],
            });
        });
    }

    private function connection(): AdapterConnection
    {
        $uuid = $this->postJson("{$this->prefix}/adapter-connections", ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840', 'security_policy' => 'Basic256Sha256',
            'security_mode' => 'SignAndEncrypt', 'identity' => 'username', 'username' => 'operator', 'password' => 'placeholder-site-password'])->assertCreated()->json('data.uuid');
        $connection = AdapterConnection::where('uuid', $uuid)->firstOrFail();
        $connection->update(['server_certificate' => ['subject' => 'CN=BMS', 'fingerprint' => str_repeat('ab', 32), 'valid_from' => null, 'valid_to' => null, 'application_uri' => self::NS]]);

        return $connection->fresh();
    }

    private function equipment(string ...$path): array
    {
        return ['source_id' => implode('/', $path), 'display_name' => end($path), 'address' => ['namespace_uri' => self::NS, 'path' => array_map(fn ($name) => ['namespace_uri' => self::NS, 'name' => $name], $path)]];
    }

    /** A reviewed OPC UA data source, deployed through the API. */
    private function deployed(array $equipment = [], ?AdapterConnection $connection = null, string $name = 'Zone controllers'): DeviceAdapter
    {
        $connection ??= $this->connection();
        $artifact = $this->postJson("{$this->prefix}/device-adapters/point-map/device-type", ['name' => 'Zone controller', 'readings' => [['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C']]])->assertOk()->json('data.artifact_uuid');
        $map = ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 600,
            'readings' => [['key' => 'zone_temperature', 'name' => 'Zone temperature', 'data_type' => 'number', 'unit' => '°C', 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]], 'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => 'zone_temperature']]]]],
            'equipment' => $equipment ?: [$this->equipment('Example Tower', 'L03', 'L03-VAV-2'), $this->equipment('Example Tower', 'L04', 'L04-VAV-2')]];
        $saved = $this->postJson("{$this->prefix}/device-adapters", ['request_uuid' => (string) Str::uuid(), 'name' => $name, 'artifact_uuid' => $artifact, 'source' => ['type' => 'opcua', 'connection_uuid' => $connection->uuid, 'point_map' => $map]])->assertCreated()->json('data');
        $base = "{$this->prefix}/device-adapters/{$saved['uuid']}";
        $this->postJson("{$base}/test", ['draft_revision' => $saved['draft_revision']])->assertOk()->assertJsonPath('data.valid', true);
        $this->postJson("{$base}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $saved['draft_revision']])->assertAccepted();

        return DeviceAdapter::where('uuid', $saved['uuid'])->firstOrFail();
    }

    private function runtime(array $event)
    {
        $tenant = app(AdapterService::class)->tenant($this->organization);

        return $this->withHeaders(['X-Adapter-Tenant' => $tenant->uuid, 'Authorization' => 'Bearer '.$tenant->runtime_token])->postJson('/api/internal/adapters/events', $event);
    }

    public function test_a_reviewed_map_is_deployed_with_its_connection_and_secrets(): void
    {
        $adapter = $this->deployed();
        $this->assertSame('running', $adapter->status);
        $deploy = collect($this->manager)->where('path', '/deploy')->last()['body'];
        $source = $deploy['source'];
        $this->assertSame(['type', 'point_map', 'connection', 'secrets', 'private_ranges', 'platform_ranges'], array_keys($source));
        $this->assertSame('opc.tcp://bms.example.com:4840', $source['connection']['endpoint_url']);
        $this->assertSame(str_repeat('ab', 32), $source['connection']['server_fingerprint']);
        $this->assertSame('placeholder-site-password', $source['secrets']['password']);
        $this->assertSame(600, $source['point_map']['rhythm_seconds']);
        $this->assertSame('', $deploy['code']);
        // The rhythm is the poll interval of the automatic Offline after (T069).
        $this->assertSame(600, $adapter->pollIntervalSeconds());
        $checklist = collect($this->getJson("{$this->prefix}/device-adapters/{$adapter->uuid}")->assertOk()->json('data.checklist'))->keyBy('step');
        $this->assertSame(['done', 'Collecting'], [$checklist['deploy']['state'], $checklist['deploy']['detail']]);
    }

    public function test_a_deployment_carries_the_write_sign_in_only_while_every_switch_is_on(): void
    {
        $adapter = $this->deployed();
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $base = "{$this->prefix}/adapter-connections/{$connection->uuid}";
        $deploys = fn () => collect($this->manager)->where('path', '/deploy')->values();
        $source = fn () => $deploys()->last()['body']['source'];
        $writes = fn () => array_values(array_filter(array_keys($source()['secrets']), fn ($key) => str_starts_with($key, 'write_')));
        // The applied revision gets a command point, as a deployed map has one.
        $command = function () use ($adapter): void {
            $revision = $adapter->revisions()->where('uuid', $adapter->applied_revision_uuid)->firstOrFail();
            $definition = $revision->definition;
            $definition['source']['point_map']['readings'][0]['command'] = ['state_key' => 'zone_temperature', 'limits' => [18, 26]];
            $revision->update(['definition' => $definition]);
        };
        config(['adapters.building_writes_enabled' => true]);
        $this->organization->forceFill(['building_writes_enabled' => true])->save();

        // A data source without a command point never gets the sign-in, and is left alone.
        $count = $deploys()->count();
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $this->assertCount($count, $deploys());
        $this->putJson("{$base}/writing", ['enabled' => false])->assertOk();

        // With one, turning the connection's switch deploys the applied revision again with it.
        $command();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $this->assertCount($count + 1, $deploys());
        $this->assertSame($adapter->applied_revision_uuid, $deploys()->last()['body']['revision_uuid']);
        $this->assertSame(['identity' => 'username', 'rate' => ['per_second' => 10, 'burst' => 20]], $source()['write']);
        $this->assertSame(['write_username' => 'writer', 'write_password' => 'placeholder-write-password'], array_intersect_key($source()['secrets'], array_flip($writes())));
        // The read sign-in is still the revision's own.
        $this->assertSame('placeholder-site-password', $source()['secrets']['password']);
        $logged = DB::table('activity_log')->where('event', 'device.adapter_connection.writing_turned_on')->latest('id')->value('properties');
        $this->assertSame([$adapter->uuid], json_decode($logged, true)['redeployed']);
        $this->assertStringNotContainsString('placeholder-write-password', (string) $logged);

        // A switch turned while the data source is being deployed is followed up: that
        // deployment may have read the connection before the change.
        $adapter->update(['status' => 'pending']);
        Queue::fake([FollowWriteSwitches::class]);
        $this->putJson("{$base}/writing", ['enabled' => false])->assertOk();
        $this->assertCount($count + 1, $deploys());
        Queue::assertPushed(FollowWriteSwitches::class, fn (FollowWriteSwitches $job) => $job->connectionId === $connection->id && $job->attempt === 1);
        $adapter->update(['status' => 'running']);
        (new FollowWriteSwitches($connection->id, (int) auth()->id(), 1))->handle(app(BuildingWrites::class));
        $this->assertCount($count + 2, $deploys());
        $this->assertSame([false, []], [isset($source()['write']), $writes()]);
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $this->assertTrue(isset($source()['write']));

        // Each switch turned off takes it away again (SC-005): the connection's,
        $this->putJson("{$base}/writing", ['enabled' => false])->assertOk();
        $this->assertSame([false, []], [isset($source()['write']), $writes()]);
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $this->assertTrue(isset($source()['write']));
        // the organization's, by platform staff,
        $this->putJson('/api/v1/admin/organizations/'.$this->organization->uuid.'/building-writes', ['enabled' => false])->assertOk();
        $this->assertSame([false, []], [isset($source()['write']), $writes()]);
        $this->putJson('/api/v1/admin/organizations/'.$this->organization->uuid.'/building-writes', ['enabled' => true])->assertOk();
        $this->assertTrue(isset($source()['write']));
        // a changed sign-in replaces it, and a removed one leaves none.
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-second-password'])->assertOk();
        $this->assertSame('placeholder-second-password', $source()['secrets']['write_password']);
        $this->deleteJson("{$base}/write-sign-in")->assertOk();
        $this->assertSame([false, []], [isset($source()['write']), $writes()]);
        // The deployment's switch is read at each deployment.
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();
        $this->assertTrue(isset($source()['write']));
        config(['adapters.building_writes_enabled' => false]);
        $this->postJson("{$this->prefix}/device-adapters/{$adapter->uuid}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $adapter->fresh()->draft_revision, 'revision_uuid' => $adapter->applied_revision_uuid])->assertAccepted();
        $this->assertSame([false, []], [isset($source()['write']), $writes()]);
    }

    public function test_a_paused_connection_is_not_collected_from(): void
    {
        $adapter = $this->deployed();
        AdapterConnection::whereKey($adapter->adapter_connection_id)->update(['state' => 'paused']);
        $revision = $adapter->revisions()->firstOrFail();
        $this->postJson("{$this->prefix}/device-adapters/{$adapter->uuid}/deploy", ['request_uuid' => (string) Str::uuid(), 'draft_revision' => $adapter->draft_revision, 'revision_uuid' => $revision->uuid])
            ->assertConflict()->assertJsonPath('message', 'The connection is paused. Resume it before collecting.');
    }

    public function test_the_runtime_reports_the_connection_its_refused_points_and_a_changed_certificate(): void
    {
        $adapter = $this->deployed();
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $event = ['adapter_uuid' => $adapter->uuid, 'revision_uuid' => $adapter->applied_revision_uuid, 'connection_uuid' => $connection->uuid];
        $status = $event + ['kind' => 'connection_status', 'state' => 'connected', 'reason' => null, 'message' => null, 'fix' => null, 'since' => '2026-11-27T09:00:00Z',
            'security' => ['policy' => 'Basic256Sha256', 'mode' => 'SignAndEncrypt'], 'points_read' => 2, 'points_bad' => 1, 'values_last_minute' => 12, 'clock_difference_ms' => -40, 'limits' => ['MaxNodesPerRead' => 1000]];
        // What a person's last test found of the write sign-in stays through the runtime's reports (spec 040).
        $connection->update(['status' => ['write' => ['signed_in' => true, 'point' => null, 'writable' => null, 'checked_at' => '2026-11-27T08:59:00Z']]]);
        $this->runtime($status)->assertNoContent();
        $connection->refresh();
        $this->assertSame('connected', $connection->state);
        $this->assertSame([2, 1, 12], [$connection->status['points_read'], $connection->status['points_bad'], $connection->status['values_last_minute']]);
        $this->assertTrue($connection->status['write']['signed_in']);
        $this->assertTrue($adapter->fresh()->health['source_connected']);

        $this->runtime([...$status, 'state' => 'unreachable', 'reason' => 'unreachable', 'message' => "The server's address could not be reached", 'fix' => 'Check the address and port'])->assertNoContent();
        $connection->refresh();
        $this->assertSame(['unreachable', 'unreachable', 'Check the address and port'], [$connection->state, $connection->status['reason'], $connection->status['fix']]);
        $this->assertSame('unreachable', $connection->status['problems'][0]['reason']);

        $refused = $event + ['kind' => 'refused_points', 'points' => [['source_id' => 'Example Tower/L04/L04-VAV-2', 'key' => 'zone_temperature', 'reason' => 'The point was not found on this equipment']], 'polled' => []];
        $this->runtime($refused)->assertNoContent();
        $first = $connection->fresh()->refused_points[0]['first_seen'];
        $this->travel(5)->minutes();
        $this->runtime($refused)->assertNoContent();
        $rows = $connection->fresh()->refused_points;
        $this->assertCount(1, $rows);
        $this->assertSame([$adapter->uuid, 'zone_temperature', $first, false], [$rows[0]['adapter_uuid'], $rows[0]['key'], $rows[0]['first_seen'], $rows[0]['polled']]);
        $this->assertNotSame($first, $rows[0]['last_seen']);

        $presented = ['subject' => 'CN=BMS renewed', 'fingerprint' => str_repeat('cd', 32), 'valid_from' => '2026-11-01T00:00:00Z', 'valid_to' => '2027-11-01T00:00:00Z', 'application_uri' => self::NS, 'der' => 'MIIB'];
        $this->runtime($event + ['kind' => 'server_certificate', 'presented' => $presented])->assertNoContent();
        $connection->refresh();
        $this->assertSame(['stopped', 'server_certificate_changed', str_repeat('cd', 32)], [$connection->state, $connection->status['reason'], $connection->pending_server_certificate['fingerprint']]);
        // Only accepting the new certificate resumes it, whatever the runtime says next.
        $this->runtime($status)->assertNoContent();
        $this->assertSame('stopped', $connection->fresh()->state);
        $this->getJson("{$this->prefix}/adapter-connections/{$connection->uuid}")->assertOk()->assertJsonPath('data.pending_server_certificate.subject', 'CN=BMS renewed')->assertJsonMissingPath('data.pending_server_certificate.der');

        // A diagnostic is the runtime's own words: there is no decoder to blame.
        $this->runtime(['adapter_uuid' => $adapter->uuid, 'kind' => 'diagnostic', 'message' => 'The point map could not be collected: BadTooManySessions'])->assertNoContent();
        $this->assertSame('The point map could not be collected: BadTooManySessions', $adapter->fresh()->diagnostic);

        // Another connection's events change nothing.
        $this->runtime(['connection_uuid' => (string) Str::uuid()] + $status)->assertNoContent();
        $this->runtime([...$status, 'state' => 'awaiting_trust'])->assertUnprocessable();
    }

    private function statusEvent(DeviceAdapter $adapter, array $change = []): array
    {
        return ['adapter_uuid' => $adapter->uuid, 'revision_uuid' => $adapter->applied_revision_uuid, 'connection_uuid' => AdapterConnection::findOrFail($adapter->adapter_connection_id)->uuid,
            'kind' => 'connection_status', 'state' => 'connected', 'reason' => null, 'message' => null, 'fix' => null, 'since' => '2026-11-28T09:00:00Z',
            'security' => ['policy' => 'Basic256Sha256', 'mode' => 'SignAndEncrypt'], 'points_read' => 2, 'points_bad' => 0, 'values_last_minute' => 10, 'clock_difference_ms' => 0, 'limits' => null, ...$change];
    }

    public function test_data_sources_sharing_a_connection_add_up_and_values_count_for_an_hour(): void
    {
        $first = $this->deployed();
        $connection = AdapterConnection::findOrFail($first->adapter_connection_id);
        $second = $this->deployed([$this->equipment('Example Tower', 'L05', 'L05-VAV-1')], $connection, 'Floor 5 zone controllers');
        $this->travelTo('2026-11-28 10:00:20');
        $this->runtime($this->statusEvent($first, ['points_read' => 2, 'points_bad' => 1, 'values_last_minute' => 12]))->assertNoContent();
        $this->runtime($this->statusEvent($second, ['points_read' => 3, 'values_last_minute' => 5]))->assertNoContent();
        $status = $connection->fresh()->status;
        $this->assertSame([5, 1, 17, 17], [$status['points_read'], $status['points_bad'], $status['values_last_minute'], $status['values_last_hour']]);

        // A report repeated within the same minute replaces the earlier one.
        $this->runtime($this->statusEvent($first, ['points_read' => 2, 'points_bad' => 1, 'values_last_minute' => 12]))->assertNoContent();
        $this->assertSame(17, $connection->fresh()->status['values_last_hour']);
        $this->travelTo('2026-11-28 10:01:20');
        $this->runtime($this->statusEvent($first, ['points_read' => 2, 'values_last_minute' => 9]))->assertNoContent();
        $this->assertSame(26, $connection->fresh()->status['values_last_hour']);

        // Each data source's overview shows its own part, its connection and no secrets.
        $view = $this->getJson("{$this->prefix}/device-adapters/{$first->uuid}")->assertOk()->json('data.opcua');
        $this->assertSame([2, 0, 21], [$view['source']['points_read'], $view['source']['points_bad'], $view['source']['values_last_hour']]);
        $this->assertSame(['connected', 2, 5], [$view['connection']['state'], $view['connection']['data_sources'], $view['connection']['status']['points_read']]);
        $this->assertArrayNotHasKey('sources', $view['connection']['status']);
        $this->assertStringNotContainsString('placeholder-site-password', json_encode($view));

        // A data source silent for 15 minutes no longer counts; values older than an hour drop out.
        $this->travelTo('2026-11-28 10:20:20');
        $this->runtime($this->statusEvent($first, ['points_read' => 2, 'values_last_minute' => 4]))->assertNoContent();
        $status = $connection->fresh()->status;
        $this->assertSame([2, 25], [$status['points_read'], $status['values_last_hour']]);
        $this->assertNull($this->getJson("{$this->prefix}/device-adapters/{$second->uuid}")->assertOk()->json('data.opcua.source.points_read'));
        $this->travelTo('2026-11-28 11:15:00');
        $this->runtime($this->statusEvent($first, ['values_last_minute' => 1]))->assertNoContent();
        $this->assertSame(5, $connection->fresh()->status['values_last_hour']);
    }

    public function test_a_test_refused_while_the_runtime_collects_leaves_the_connection_connected(): void
    {
        $adapter = $this->deployed();
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $this->runtime($this->statusEvent($adapter))->assertNoContent();
        $this->answers['/opcua/test'] = ['reason' => 'server_busy', 'message' => 'The server is busy', 'fix' => 'Close another client'];
        $tested = $this->postJson("{$this->prefix}/adapter-connections/{$connection->uuid}/test")->assertOk()->json('data');
        $this->assertSame([false, 'server_busy', true], [$tested['connected'], $tested['reason'], $tested['collecting']]);
        $this->assertStringContainsString('keep collecting', $tested['message']);
        $this->assertSame('connected', $connection->fresh()->state);
        // Without a recent report from the runtime, the failure is the connection's state.
        $this->travel(5)->minutes();
        $this->postJson("{$this->prefix}/adapter-connections/{$connection->uuid}/test")->assertOk()->assertJsonPath('data.connected', false);
        $this->assertSame(['unreachable', 'server_busy'], [$connection->fresh()->state, $connection->fresh()->status['reason']]);
    }

    public function test_accepting_a_changed_certificate_redeploys_the_applied_revision_with_it(): void
    {
        $adapter = $this->deployed();
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $applied = $adapter->applied_revision_uuid;
        $presented = ['subject' => 'CN=BMS renewed', 'fingerprint' => str_repeat('cd', 32), 'valid_from' => '2026-11-01T00:00:00Z', 'valid_to' => '2027-11-01T00:00:00Z', 'application_uri' => self::NS, 'der' => 'MIIB'];
        $this->runtime(['adapter_uuid' => $adapter->uuid, 'revision_uuid' => $applied, 'connection_uuid' => $connection->uuid, 'kind' => 'server_certificate', 'presented' => $presented])->assertNoContent();
        $view = $this->getJson("{$this->prefix}/device-adapters/{$adapter->uuid}")->assertOk()->json('data.opcua.connection');
        $this->assertSame(['stopped', 'server_certificate_changed', str_repeat('cd', 32)], [$view['state'], $view['status']['reason'], $view['pending_server_certificate']['fingerprint']]);
        $deploys = collect($this->manager)->where('path', '/deploy')->count();

        $this->postJson("{$this->prefix}/adapter-connections/{$connection->uuid}/server-certificate/accept", ['fingerprint' => str_repeat('cd', 32)])->assertOk();
        $redeploy = collect($this->manager)->where('path', '/deploy')->values();
        $this->assertCount($deploys + 1, $redeploy);
        // The same revision, now trusting the accepted certificate.
        $this->assertSame($applied, $redeploy->last()['body']['revision_uuid']);
        $this->assertSame(str_repeat('cd', 32), $redeploy->last()['body']['source']['connection']['server_fingerprint']);
        $this->assertSame(str_repeat('ab', 32), $adapter->revisions()->where('uuid', $applied)->firstOrFail()->definition['connection']['server_fingerprint']);
        $this->assertSame(['running', $applied], [$adapter->fresh()->status, $adapter->fresh()->applied_revision_uuid]);
        $accepted = DB::table('activity_log')->where('event', 'device.adapter_connection.server_certificate_accepted')->latest('id')->value('properties');
        $this->assertSame([$adapter->uuid], json_decode($accepted, true)['redeployed']);
        $this->assertDatabaseHas('activity_log', ['event' => 'device.adapter_connection.server_certificate_changed']);
    }

    public function test_certificates_about_to_expire_are_shown_and_announced_once(): void
    {
        Notification::fake();
        $adapter = $this->deployed();
        $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
        $connection->update(['server_certificate' => [...$connection->server_certificate, 'valid_to' => now()->addDays(20)->toIso8601String()]]);
        $this->artisan('adapters:check-certificates')->assertSuccessful();
        $notices = $connection->fresh()->certificate_notices;
        $this->assertSame(['server'], array_keys($notices));
        $this->assertNotNull($notices['server']['notified_at']);
        $fake = Notification::getFacadeRoot();
        $sent = fn () => collect($fake->sentNotifications())->sum(fn ($byId) => collect($byId)->sum(fn ($byClass) => count($byClass[CertificateExpiringNotification::class] ?? [])));
        $told = $sent();
        $this->assertGreaterThan(0, $told, 'The organization\'s device managers are told.');
        $this->assertSame('server', $this->getJson("{$this->prefix}/device-adapters/{$adapter->uuid}")->assertOk()->json('data.opcua.connection.certificate_notices.0.certificate'));

        // Told once: the next day's check sends nothing more.
        $this->artisan('adapters:check-certificates', ['--now' => now()->addDay()->toIso8601String()])->assertSuccessful();
        $this->assertSame($told, $sent());

        // A renewed certificate clears its notice; the platform's is announced 30 days ahead.
        $connection->update(['server_certificate' => [...$connection->server_certificate, 'fingerprint' => str_repeat('ef', 32), 'valid_to' => now()->addYears(10)->toIso8601String()]]);
        $this->artisan('adapters:check-certificates', ['--now' => $connection->client_certificate_expires_at->copy()->subDays(10)->toIso8601String()])->assertSuccessful();
        $this->assertSame(['platform'], array_keys($connection->fresh()->certificate_notices));
        $this->assertDatabaseHas('activity_log', ['event' => 'device.adapter_connection.certificate_expiring']);
    }

    public function test_each_source_is_named_by_its_equipment_with_parents_until_unique(): void
    {
        $adapter = $this->deployed([
            $this->equipment('Example Tower', 'L03', 'Z2', 'VAV-2'),
            $this->equipment('Example Tower', 'L04', 'Z2', 'VAV-2'),
            $this->equipment('Example Tower', 'L04', 'Z3', 'VAV-2'),
            $this->equipment('Example Tower', 'L04', 'Z3', 'VAV-9'),
        ]);
        $this->assertSame([
            'Example Tower/L03/Z2/VAV-2' => 'L03 / Z2 / VAV-2',
            'Example Tower/L04/Z2/VAV-2' => 'L04 / Z2 / VAV-2',
            'Example Tower/L04/Z3/VAV-2' => 'Z3 / VAV-2',
            'Example Tower/L04/Z3/VAV-9' => 'VAV-9',
        ], AdapterService::sourceNames($adapter));
        $adapter->candidates()->create(['organization_id' => $this->organization->id, 'source_device_id' => 'Example Tower/L04/Z3/VAV-9', 'sparkplug_device_id' => 'src-'.substr(hash('sha256', 'Example Tower/L04/Z3/VAV-9'), 0, 32), 'preview' => [], 'last_seen_at' => now()]);
        $this->getJson("{$this->prefix}/device-adapters/{$adapter->uuid}/candidates")->assertOk()->assertJsonPath('data.0.name', 'VAV-9')->assertJsonPath('data.0.source_device_id', 'Example Tower/L04/Z3/VAV-9');
    }
}
