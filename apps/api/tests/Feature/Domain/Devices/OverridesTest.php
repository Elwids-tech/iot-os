<?php

declare(strict_types=1);

namespace Tests\Feature\Domain\Devices;

use App\Domain\Authorization\Enums\OrganizationRoleName;
use App\Domain\Automation\Models\Alert;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceCommand;
use App\Domain\Devices\Models\DeviceOverride;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Shared\Models\User;
use Carbon\CarbonImmutable;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Permission\PermissionRegistrar;
use Tests\Feature\Domain\Devices\Moves\MoveTestCase;

/**
 * Overrides (spec 040 pull request 3, FR-018 to FR-021): a command observed off a
 * point's automatic value opens one, one observed on it closes it, the platform
 * releases one whose duration ended, once, and a release that fails is marked and
 * alerted. An override made at the building is listed and left alone.
 */
final class OverridesTest extends MoveTestCase
{
    private const NS = 'urn:example:bms:example-tower';

    /** What the runtime reads now: device uuid => list of readings. */
    private array $latest = [];

    private bool $atTarget = false;

    protected function runtimeAnswer(string $path, array $query): ?array
    {
        if (str_ends_with($path, '/internal/command-check')) {
            return ['session_id' => 'session-1', 'already_at_target' => $this->atTarget, 'current_value' => 12.5];
        }
        if (str_ends_with($path, '/internal/measurements/latest-batch')) {
            return ['data' => collect(explode(',', (string) $query['devices']))->mapWithKeys(fn (string $uuid) => [$uuid => ['data' => $this->latest[$uuid] ?? []]])->all()];
        }

        return null;
    }

    private function staff(): User
    {
        return User::where('is_super_admin', true)->firstOrFail();
    }

    /** Flow rate is an override point here: 0 is automatic, anything else holds the valve by hand. */
    private function map(bool $override = true): array
    {
        $reading = fn (string $key, string $unit) => ['key' => $key, 'name' => Str::headline($key), 'data_type' => 'number', 'unit' => $unit,
            'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]], 'address' => ['relative_path' => [['namespace_uri' => self::NS, 'name' => $key]]]];

        return ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300,
            'readings' => [[...$reading('flow_rate', 'L/min'), 'command' => ['state_key' => 'flow_rate', 'limits' => [0, 50], ...($override ? ['override' => ['automatic' => 0]] : [])]], $reading('total_volume', 'm³')],
            'equipment' => [['source_id' => 'Example Tower/WM-1001', 'display_name' => 'WM-1001', 'address' => ['namespace_uri' => self::NS, 'path' => [['namespace_uri' => self::NS, 'name' => 'WM-1001']]]]]];
    }

    /** A's device collected through a connection that may write, its data source running `$map`. */
    private function collected(?array $map = null): Device
    {
        $device = $this->adapterFed('WM-1001', 'Level 3 blind group');
        $adapter = $this->adapter();
        $uuid = $this->postJson($this->in($this->a).'/adapter-connections', ['name' => 'Example Tower BMS', 'endpoint_url' => 'opc.tcp://bms.example.com:4840',
            'security_policy' => 'None', 'security_mode' => 'None', 'unencrypted_confirmed' => true, 'identity' => 'anonymous'])->assertCreated()->json('data.uuid');
        $connection = AdapterConnection::where('uuid', $uuid)->firstOrFail();
        $adapter->update(['adapter_connection_id' => $connection->id]);
        $this->deployMap($adapter, $map ?? $this->map());
        $this->applied($device);
        config(['adapters.building_writes_enabled' => true]);
        $this->a->forceFill(['building_writes_enabled' => true])->save();
        $base = $this->in($this->a).'/adapter-connections/'.$uuid;
        $this->putJson("{$base}/write-sign-in", ['identity' => 'username', 'username' => 'writer', 'password' => 'placeholder-write-password'])->assertOk();
        $this->putJson("{$base}/writing", ['enabled' => true])->assertOk();

        return $device->fresh();
    }

    private function deployMap(DeviceAdapter $adapter, array $map): void
    {
        $artifact = app(PointMaps::class)->deviceTypeFor($adapter->fresh()->artifact, $map, $this->staff());
        $revision = $adapter->revisions()->where('uuid', $adapter->applied_revision_uuid)->firstOrFail();
        $revision->update(['definition' => [...$revision->definition, 'artifact_uuid' => $artifact->uuid, 'source' => ['type' => 'opcua', 'connection_uuid' => AdapterConnection::findOrFail($adapter->fresh()->adapter_connection_id)->uuid, 'point_map' => $map]]]);
        $adapter->update(['device_profile_artifact_id' => $artifact->id]);
        app(PointMaps::class)->carryCommands($adapter->fresh(), $revision->fresh(), $this->mover->id);
    }

    private function parameter(Device $device): string
    {
        $device->refresh();

        return collect(json_decode($device->configurations()->where('uuid', $device->applied_configuration_uuid)->firstOrFail()->definition['profile_canonical_json'], true)['parameters'])->firstWhere('key', 'flow_rate')['uuid'];
    }

    private function send(Device $device, mixed $value, ?array $override = null): TestResponse
    {
        return $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/commands/send', ['configuration_uuid' => $device->fresh()->applied_configuration_uuid,
            'parameter_uuid' => $this->parameter($device), 'idempotency_key' => (string) Str::uuid(), 'value' => $value, ...($override ? ['override' => $override] : [])]);
    }

    private function outcome(Device $device, string $command, string $status, array $more = []): void
    {
        $this->runtimeEvent('command.status.v1', ['organization_uuid' => $this->a->uuid, 'device_uuid' => $device->uuid, 'command_uuid' => $command,
            'status' => $status, 'sent_at' => now()->toJSON(), ...$more])->assertOk();
        $this->actingAs($this->mover, 'sanctum');
    }

    /** Sends a value and has the runtime observe it. */
    private function observed(Device $device, mixed $value, ?array $override = null): array
    {
        $sent = $this->send($device, $value, $override)->assertSuccessful()->json('data');
        $this->outcome($device, $sent['uuid'], 'observed');

        return $sent;
    }

    private function open(?Device $device = null): array
    {
        return $this->getJson($this->in($this->a).($device ? '/devices/'.$device->uuid : '').'/overrides')->assertOk()->json('data');
    }

    /** A person of A who may command and nothing more of control. */
    private function operator(): User
    {
        $operator = User::factory()->create(['name' => 'Operator']);
        $this->join($operator, $this->a, OrganizationRoleName::MEMBER);
        $registrar = app(PermissionRegistrar::class);
        $previous = $registrar->getPermissionsTeamId();
        $registrar->setPermissionsTeamId($this->a->id);
        $operator->givePermissionTo('Device.command');
        $registrar->setPermissionsTeamId($previous);

        return $operator;
    }

    public function test_a_command_observed_off_automatic_opens_an_override_and_one_on_it_closes_it(): void
    {
        $device = $this->collected();
        $view = $this->getJson($this->in($this->a).'/devices/'.$device->uuid)->assertOk()->json('data');
        $this->assertSame([['parameter_key' => 'flow_rate', 'automatic' => 0]], $view['override_points']);
        $this->assertSame('four_hours', $view['override_default_duration']);
        $this->assertSame([], $this->open());

        // Nothing is overridden until the building reports the value (FR-011).
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $sent = $this->send($device, 20)->assertSuccessful()->json('data');
        $this->assertSame(['four_hours', '2026-12-01T14:00:00.000000Z', null], [$sent['override_duration'], $sent['override_release_at'], $sent['origin']]);
        $this->assertSame([], $this->open());
        $this->outcome($device, $sent['uuid'], 'observed');

        $open = $this->open();
        $this->assertCount(1, $open);
        $this->assertSame(['platform', $device->uuid, 'flow_rate', 'Flow rate', 20, 0, $this->mover->id, 'Mover', $sent['uuid'], '2026-12-01T14:00:00.000000Z', false, null, true],
            [$open[0]['made'], $open[0]['device']['uuid'], $open[0]['parameter_key'], $open[0]['parameter_name'], $open[0]['value'], $open[0]['automatic'],
                $open[0]['made_by']['user_id'], $open[0]['made_by']['name'], $open[0]['command_uuid'], $open[0]['release_at'], $open[0]['releasing'], $open[0]['release_failed_at'], $open[0]['can_release']]);
        $this->assertSame($open, $this->open($device));
        $this->assertSame(1, DB::table('activity_log')->where('event', 'like', '%override.started')->count());

        // Another value is the same override, as the newest command left it.
        $this->travel(10)->minutes();
        $this->observed($device, 30, ['duration' => 'until_released']);
        $open = $this->open();
        $this->assertSame([1, 30, null, '2026-12-01T10:00:00.000000Z'], [count($open), $open[0]['value'], $open[0]['release_at'], $open[0]['started_at']]);

        // The automatic value, observed, ends it.
        $released = $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $this->parameter($device)])->assertCreated()->json('data');
        $this->assertSame([0, 'pending', null], [$released['value'], $released['status'], $released['override_duration']]);
        $this->assertCount(1, $this->open());
        $this->outcome($device, $released['uuid'], 'observed');
        $this->assertSame([], $this->open());
        $ended = $this->getJson($this->in($this->a).'/overrides?state=ended')->assertOk()->json('data');
        $this->assertSame(['released', $this->mover->id, false], [$ended[0]['ended'], $ended[0]['released_by']['user_id'], $ended[0]['can_release']]);
        $this->assertSame(1, DB::table('activity_log')->where('event', 'like', '%override.ended')->count());
    }

    public function test_a_duration_is_offered_and_only_for_a_command_that_overrides(): void
    {
        $device = $this->collected();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $asked = fn (array $override) => $this->send($device, 20, $override);
        // The next morning is six o'clock where the device is, within a day from now.
        $morning = CarbonImmutable::parse($asked(['duration' => 'next_morning'])->assertSuccessful()->json('data.override_release_at'));
        $this->assertSame('06:00', $morning->setTimezone($device->reportingTimezone())->format('H:i'));
        $this->assertTrue($morning->isFuture() && $morning->lessThanOrEqualTo(now()->addDay()));
        $this->outcome($device, $device->commands()->latest('id')->value('uuid'), 'failed');
        $this->assertSame('2026-12-01T11:00:00.000000Z', $asked(['duration' => 'one_hour'])->assertSuccessful()->json('data.override_release_at'));
        $this->outcome($device, $device->commands()->latest('id')->value('uuid'), 'failed');
        $custom = $asked(['release_at' => '2026-12-01T10:10:00Z'])->assertSuccessful()->json('data');
        $this->assertSame(['custom', '2026-12-01T10:10:00.000000Z'], [$custom['override_duration'], $custom['override_release_at']]);
        $this->outcome($device, $custom['uuid'], 'failed');
        // A failed command overrode nothing.
        $this->assertSame(0, DeviceOverride::count());

        $asked(['duration' => 'a_week'])->assertUnprocessable()->assertJsonValidationErrors(['override.duration']);
        $asked(['release_at' => '2026-12-01T09:00:00Z'])->assertUnprocessable()->assertJsonValidationErrors(['override.release_at']);
        $asked(['duration' => 'one_hour', 'release_at' => '2026-12-01T12:00:00Z'])->assertUnprocessable();
        // The automatic value overrides nothing, so it takes no duration.
        $this->send($device, 0, ['duration' => 'one_hour'])->assertUnprocessable()->assertJsonValidationErrors(['override' => 'A duration is for a command that takes equipment out of automatic.']);

        // The organization chooses what is offered first.
        $url = $this->in($this->a).'/settings/override-duration';
        $member = User::factory()->create();
        $this->join($member, $this->a, OrganizationRoleName::MEMBER);
        $this->as($member, fn () => $this->putJson($url, ['default_duration' => 'one_hour'])->assertForbidden());
        $this->putJson($url, ['default_duration' => 'a_week'])->assertUnprocessable();
        $this->putJson($url, ['default_duration' => 'until_released'])->assertOk()->assertJsonPath('data.default_duration', 'until_released');
        $this->assertSame('four_hours', $this->b->fresh()->override_default_duration);
        $sent = $this->send($device, 20)->assertSuccessful()->json('data');
        $this->assertSame(['until_released', null], [$sent['override_duration'], $sent['override_release_at']]);
        $this->assertSame('until_released', $this->getJson($this->in($this->a).'/overrides')->assertOk()->json('meta.default_duration'));
    }

    public function test_a_point_that_is_not_an_override_point_takes_no_duration_and_opens_nothing(): void
    {
        $device = $this->collected($this->map(false));
        $this->send($device, 20, ['duration' => 'one_hour'])->assertUnprocessable();
        $sent = $this->observed($device, 20);
        $this->assertNull($sent['override_duration']);
        $this->assertSame(0, DeviceOverride::count());
        $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $this->parameter($device)])->assertUnprocessable();
    }

    public function test_the_platform_releases_an_override_when_its_duration_ends_once(): void
    {
        $device = $this->collected();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $this->observed($device, 20, ['release_at' => '2026-12-01T10:10:00Z']);
        $this->artisan('overrides:release')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        $this->assertSame(1, $device->commands()->count());
        $this->assertSame('2026-12-01T10:10:00+00:00', app(Overrides::class)->nextDue()?->toIso8601String());

        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:10:30Z'));
        $this->artisan('overrides:release')->expectsOutput('Sent 1 override releases.')->assertSuccessful();
        $release = $device->commands()->latest('id')->firstOrFail();
        // A command of its own, for the person who overrode, marked as the platform's (US4 scenario 2).
        $this->assertSame([0, 'pending', 'override_release', $this->mover->id], [$release->value, $release->status, $release->origin, $release->created_by]);
        $this->assertSame(2, DB::table('device_outbox')->where('type', 'device.command.v1')->count());
        $this->assertTrue($this->open()[0]['releasing']);
        $sent = json_decode(DB::table('activity_log')->where('event', 'like', '%override.release_sent')->value('properties'), true);
        $this->assertSame([$release->uuid, $this->mover->id], [$sent['command_uuid'], $sent['for_user_id']]);

        // The scheduler's run stays for its minute: nothing else falls due in it, so it ends at once.
        $this->assertNull(app(Overrides::class)->nextDue());
        $this->artisan('overrides:release --wait=55')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        // Sent once, however often the job runs.
        $this->artisan('overrides:release')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        $this->assertSame(2, $device->commands()->count());

        $this->outcome($device, $release->uuid, 'observed');
        $this->assertSame([], $this->open());
        $ended = $this->getJson($this->in($this->a).'/overrides?state=ended')->assertOk()->json('data.0');
        $this->assertSame(['duration', null], [$ended['ended'], $ended['released_by']]);
        $this->assertSame(0, Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->count());
    }

    public function test_an_override_already_back_on_automatic_is_closed_by_its_release_without_a_write(): void
    {
        $device = $this->collected();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $this->observed($device, 20, ['release_at' => '2026-12-01T10:10:00Z']);
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:11:00Z'));
        $this->atTarget = true;
        $this->artisan('overrides:release')->assertSuccessful();
        $this->assertSame('already_at_target', $device->commands()->latest('id')->value('status'));
        $this->assertSame(1, DB::table('device_outbox')->where('type', 'device.command.v1')->count());
        $this->assertSame('duration', DeviceOverride::firstOrFail()->ended);
    }

    public function test_a_release_that_fails_leaves_the_override_listed_raises_an_alert_and_is_not_tried_again(): void
    {
        $device = $this->collected();
        $member = User::factory()->create();
        $this->join($member, $this->a, OrganizationRoleName::MEMBER);
        $operator = $this->operator();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $this->observed($device, 20, ['release_at' => '2026-12-01T10:10:00Z']);
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:10:30Z'));
        $this->artisan('overrides:release')->assertSuccessful();
        $release = $device->commands()->latest('id')->firstOrFail();
        $words = 'The connection to the building\'s server is down. The command was not sent.';
        $this->outcome($device, $release->uuid, 'failed', ['reason' => 'no_connection', 'diagnostic' => $words]);

        $open = $this->open();
        $this->assertSame([1, '2026-12-01T10:10:30.000000Z', $words, false, true], [count($open), $open[0]['release_failed_at'], $open[0]['release_failure'], $open[0]['releasing'], $open[0]['can_release']]);
        $alert = Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->firstOrFail();
        $this->assertSame([$this->a->id, $device->id, null, 'release_failed'], [$alert->organization_id, $alert->subject_device_id, $alert->cleared_at, $alert->cause]);
        // An alert about an override is not an offline alert: the device still reads as it did.
        $this->assertSame(0, $device->openConnectivityAlerts()->count());
        $listed = collect($this->getJson($this->in($this->a).'/alerts?condition=active')->assertOk()->json('data'))->firstWhere('uuid', $alert->uuid);
        $this->assertSame(['override_unreleased', $device->uuid, 'Level 3 blind group'], [$listed['kind'], $listed['subject']['uuid'], $listed['subject']['name']]);
        // Told to the people who can command the device, and to nobody else.
        $told = fn (User $user) => $user->notifications()->where('type', 'alert')->where('data->alert_uuid', $alert->uuid)->count();
        $this->assertSame([1, 1, 1, 0, 0], [$told($this->mover), $told($this->aOnly), $told($operator), $told($member), $told($this->bOnly)]);
        $bell = $this->getJson($this->in($this->a).'/alert-notifications')->assertOk()->json('data.0');
        $this->assertSame(['override_unreleased', 'device', 'Level 3 blind group', 'active'], [$bell['kind'], $bell['subject']['type'], $bell['subject']['name'], $bell['alert']['condition']]);

        // Nothing tries again on its own (FR-020).
        $this->travel(2)->hours();
        $this->artisan('overrides:release')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        $this->assertSame(2, $device->commands()->count());
        $this->assertSame(1, Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->count());

        // A person asks: their release, observed, ends the override and clears the alert.
        $asked = $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $this->parameter($device)])->assertCreated()->json('data');
        $this->outcome($device, $asked['uuid'], 'observed');
        $this->assertSame([], $this->open());
        $this->assertNotNull($alert->fresh()->cleared_at);
        $this->assertSame('released', DeviceOverride::firstOrFail()->ended);
    }

    public function test_a_release_the_platform_cannot_send_is_marked_with_the_reason(): void
    {
        $device = $this->collected();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $this->observed($device, 20, ['release_at' => '2026-12-01T10:10:00Z']);
        // Writing is turned off before the duration ends: the release is refused before it is a command.
        $connection = AdapterConnection::firstOrFail();
        $this->putJson($this->in($this->a).'/adapter-connections/'.$connection->uuid.'/writing', ['enabled' => false])->assertOk();
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:11:00Z'));
        $this->artisan('overrides:release')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        $this->assertSame(1, $device->commands()->count());
        $open = $this->open();
        $this->assertSame('Writing is turned off on the connection Example Tower BMS.', $open[0]['release_failure']);
        $this->assertSame(1, Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->whereNull('cleared_at')->count());

        // A release whose outcome never arrives counts as not released once its deadline passed.
        $this->putJson($this->in($this->a).'/adapter-connections/'.$connection->uuid.'/writing', ['enabled' => true])->assertOk();
        $this->observed($device, 25, ['release_at' => '2026-12-01T10:20:00Z']);
        $this->assertNull($this->open()[0]['release_failed_at']);
        $this->assertSame(0, Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->whereNull('cleared_at')->count());
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:20:30Z'));
        $this->artisan('overrides:release')->expectsOutput('Sent 1 override releases.')->assertSuccessful();
        $this->travel(2)->minutes();
        $this->artisan('overrides:release')->assertSuccessful();
        $this->assertSame('uncertain', $device->commands()->latest('id')->value('status'));
        $this->assertNotNull($this->open()[0]['release_failed_at']);
        // The second failure is an alert of its own.
        $this->assertSame([2, 1], [Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->count(), Alert::where('kind', Alert::OVERRIDE_UNRELEASED)->whereNull('cleared_at')->count()]);
    }

    public function test_releasing_an_override_somebody_else_made_needs_its_own_permission(): void
    {
        $device = $this->collected();
        $operator = $this->operator();
        $this->observed($device, 20, ['duration' => 'until_released']);
        $release = fn () => $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $this->parameter($device)]);

        $this->actingAs($operator, 'sanctum');
        $this->assertFalse($this->open()[0]['can_release']);
        $release()->assertForbidden()->assertJsonPath('reason', 'not_your_override');
        // The automatic value sent as an ordinary command is the same act.
        $this->send($device, 0)->assertForbidden()->assertJsonPath('reason', 'not_your_override');
        $this->assertSame(1, $device->commands()->count());
        // Another value is an override of their own, which they may then release.
        $theirs = $this->send($device, 30, ['duration' => 'one_hour'])->assertSuccessful()->json('data');
        $this->outcome($device, $theirs['uuid'], 'observed');
        $this->actingAs($operator, 'sanctum');
        $this->assertSame([$operator->id, true], [$this->open()[0]['made_by']['user_id'], $this->open()[0]['can_release']]);
        $release()->assertCreated();
        $this->outcome($device, $device->commands()->latest('id')->value('uuid'), 'observed');

        // An administrator may release what the operator made.
        $this->actingAs($operator, 'sanctum');
        $again = $this->send($device, 30, ['duration' => 'until_released'])->assertSuccessful()->json('data');
        $this->outcome($device, $again['uuid'], 'observed');
        $this->as($this->aOnly, function () use ($release): void {
            $this->assertTrue($this->open()[0]['can_release']);
            $release()->assertCreated();
        });
        // A person who may not command releases nothing.
        $member = User::factory()->create();
        $this->join($member, $this->a, OrganizationRoleName::MEMBER);
        $this->as($member, fn () => $release()->assertForbidden());
    }

    public function test_an_override_made_at_the_building_is_listed_without_a_person_and_never_released_by_the_platform(): void
    {
        $device = $this->collected();
        $reads = fn (mixed $value, string $quality = 'good') => $this->latest = [$device->uuid => [['parameter_uuid' => $this->parameter($device), 'key' => 'flow_rate', 'value' => $value,
            'quality' => $quality, 'observed_at' => now()->toJSON(), 'received_at' => now()->toJSON()]]];
        $this->travelTo(CarbonImmutable::parse('2026-12-01T10:00:00Z'));
        $reads(0);
        $this->assertSame([], $this->open());

        // Somebody at the building takes it out of automatic: listed, with no person (FR-021).
        $reads(35);
        $open = $this->open();
        $this->assertSame([1, 'building', null, null, 35, 0, null, '2026-12-01T10:00:00.000000Z', null, true],
            [count($open), $open[0]['made'], $open[0]['uuid'], $open[0]['made_by'], $open[0]['value'], $open[0]['automatic'], $open[0]['started_at'], $open[0]['seen_at'], $open[0]['release_at'], $open[0]['can_release']]);
        $this->assertSame($open, $this->open($device));
        $this->travel(1)->days();
        $this->artisan('overrides:release')->expectsOutput('Sent 0 override releases.')->assertSuccessful();
        $this->assertSame([0, 0], [$device->commands()->count(), DeviceOverride::count()]);
        // A person may put it back; an operator too, since nobody of the platform made it.
        $this->as($this->operator(), fn () => $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $this->parameter($device)])->assertCreated()->assertJsonPath('data.value', 0));
        $this->outcome($device, $device->commands()->latest('id')->value('uuid'), 'observed');

        // The platform's override, put back at the building, is closed as ended there.
        $this->observed($device, 20, ['duration' => 'until_released']);
        $reads(20);
        $this->assertSame('platform', $this->open()[0]['made']);
        $this->travel(5)->minutes();
        $reads(0, 'stale');
        $this->assertCount(1, $this->open());
        $reads(0);
        $this->assertSame([], $this->open());
        $this->assertSame(['building', null], [DeviceOverride::firstOrFail()->ended, DeviceOverride::firstOrFail()->released_by]);
    }

    public function test_overrides_stay_inside_their_organization(): void
    {
        $device = $this->collected();
        $this->observed($device, 20, ['duration' => 'until_released']);
        $parameter = $this->parameter($device);

        $this->actingAs($this->bOnly, 'sanctum');
        $this->getJson($this->in($this->a).'/overrides')->assertForbidden();
        $this->getJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides')->assertForbidden();
        $this->postJson($this->in($this->a).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $parameter])->assertForbidden();
        // Their own organization lists nothing of A's, and A's device is not found through it.
        $this->assertSame([], $this->getJson($this->in($this->b).'/overrides')->assertOk()->json('data'));
        $this->getJson($this->in($this->b).'/devices/'.$device->uuid.'/overrides')->assertNotFound();
        $this->postJson($this->in($this->b).'/devices/'.$device->uuid.'/overrides/release', ['parameter_uuid' => $parameter])->assertNotFound();
        $this->putJson($this->in($this->a).'/settings/override-duration', ['default_duration' => 'one_hour'])->assertForbidden();
        $this->assertSame(1, DeviceOverride::whereNull('released_at')->count());
        $this->assertSame(1, DeviceCommand::count());
        $this->assertSame('four_hours', $this->a->fresh()->override_default_duration);
        $this->assertSame(['one_hour', 'four_hours', 'next_morning', 'until_released'], Overrides::DURATIONS);
    }
}
