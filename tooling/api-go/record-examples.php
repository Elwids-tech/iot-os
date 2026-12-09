<?php

declare(strict_types=1);

/*
 * Records what the PHP application answers, for the Go application's tests to match
 * (spec 041, research R11): it puts a small cast of people and organizations in the
 * database it is pointed at, sends the PHP application real requests in this process,
 * and keeps each request with its answer in `api_go_test.examples`.
 *
 * tooling/api-go/prepare-test-db runs it on the template database, so every copy the
 * Go tests work on holds the cast and the answers together. It runs against no other
 * database: it refuses one that already has people in it.
 *
 *   DB_URL=postgres://... php tooling/api-go/record-examples.php
 */

// Every request boots the application again in this one process, and every answer is
// kept until the end: past a few thousand examples PHP's default 128 MB is not enough.
// No cap: a fixed one lowers a machine whose own limit is higher (Herd sets 8 GB).
ini_set('memory_limit', '-1');

use App\Domain\Automation\Services\DagActions;
use App\Domain\Administration\Services\OrganizationDefaultRoles;
use App\Domain\Administration\Services\OrganizationRoleManager;
use App\Domain\Authorization\Enums\OrganizationRoleName;
use App\Domain\Authorization\Enums\PlatformRoleName;
use App\Domain\Authorization\Models\PlatformRole;
use App\Domain\Authorization\Models\Role;
use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\Billing\Models\BillingAccount;
use App\Domain\Branding\Models\Brand;
use App\Domain\Branding\Models\BrandAsset;
use App\Domain\DeviceProfiles\Models\DeviceProfile;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceConfiguration;
use App\Domain\Devices\Models\DiscoveryCandidate;
use App\Domain\Devices\Models\Site;
use App\Domain\Devices\Models\SparkplugConnection;
use App\Domain\Devices\Models\SparkplugGateway;
use App\Domain\Integrations\Services\WebhookDispatch;
use App\Domain\Integrations\Services\WebhookTransport;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use App\Domain\Support\Models\Ticket;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Foundation\Application;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Http\Client\Request as RuntimeRequest;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use PragmaRX\Google2FA\Google2FA;
use Spatie\Permission\Models\Permission;
use Spatie\Permission\PermissionRegistrar;
use Symfony\Component\HttpFoundation\StreamedResponse;

$api = dirname(__DIR__, 2).'/apps/api';
require $api.'/vendor/autoload.php';

// Everything the answers depend on is set here (not the `testing` environment: there
// Laravel skips the anti-forgery check), so a developer's own `.env` changes
// nothing; apps/api-go/tests/tests.go gives the Go application the same. Sessions and
// counted attempts are kept in the database, because every request below is answered
// by an application of its own, as a request to a server is.
foreach ([
    'APP_ENV' => 'local', 'APP_DEBUG' => 'false', 'APP_NAME' => 'Laravel', 'APP_URL' => 'http://localhost',
    'APP_KEY' => 'base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=', 'BCRYPT_ROUNDS' => '4',
    'DB_CONNECTION' => 'pgsql',
    'SESSION_DRIVER' => 'database', 'SESSION_COOKIE' => 'laravel-session', 'SESSION_DOMAIN' => '',
    'CACHE_STORE' => 'database', 'QUEUE_CONNECTION' => 'sync', 'MAIL_MAILER' => 'array',
    'FRONTEND_URL' => 'http://localhost:5173', 'ADMIN_FRONTEND_URL' => 'http://localhost:5174',
    'SANCTUM_STATEFUL_DOMAINS' => 'localhost:5173,localhost:5174', 'CORS_ALLOWED_ORIGINS' => 'http://localhost:5173,http://localhost:5174', 'PASSKEYS_RP_ID' => '', 'PASSKEYS_ALLOWED_ORIGINS' => '',
    'IOT_ADAPTERS_ENABLED' => 'false', 'IOT_AGENTS_ENABLED' => 'false', 'IOT_PARTNER_CONNECTIONS_ENABLED' => 'false',
    'IOT_OPS_ENABLED' => 'false', 'PORTAL_ADDRESSES' => 'off',
    // A runtime no request reaches: each request that asks it something is given an answer of its own below.
    'DEVICE_RUNTIME_URL' => 'http://runtime.test:8081', 'DEVICE_RUNTIME_TOKEN' => 'recorded-runtime-token-0123456789',
] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$boot = static function () use ($api): Application {
    // The application before lets go of its connections, which it would otherwise hold
    // to the end: the server takes only so many.
    $before = \Illuminate\Container\Container::getInstance();
    if ($before->resolved('db')) {
        foreach (array_keys($before->make('db')->getConnections()) as $connection) {
            $before->make('db')->disconnect($connection);
        }
    }
    // An application one request booted is let go of whole: otherwise each keeps about
    // 2 MB to the end, and thousands of requests run out of memory.
    if ($before->bound('recorder.request')) {
        $before->flush();
    }
    $app = require $api.'/bootstrap/app.php';
    $app->make(ConsoleKernel::class)->bootstrap();

    return $app;
};
$app = $boot();

if (User::query()->exists()) {
    fwrite(STDERR, "record-examples: this database already has people in it; it runs on a freshly built template only\n");
    exit(1);
}

const ORIGIN = 'http://localhost:5173';
// What tells a browser whether a page on another origin may read the answer.
const CROSS_ORIGIN = [
    'Access-Control-Allow-Origin', 'Access-Control-Allow-Credentials', 'Access-Control-Allow-Methods',
    'Access-Control-Allow-Headers', 'Access-Control-Max-Age', 'Access-Control-Expose-Headers',
];
const PASSWORD = 'password';

/* ---------------------------------------------------------------- the cast */

$person = static function (string $name, string $email, array $more = []): User {
    $user = new User;
    $user->forceFill(['name' => $name, 'email' => $email, 'password' => Hash::make(PASSWORD), 'email_verified_at' => '2026-01-05 08:30:00', ...$more])->save();

    return $user;
};
$organization = static function (BillingAccount $account, string $name, string $slug, array $more = []): Organization {
    $created = new Organization(['name' => $name, 'slug' => $slug]);
    $created->forceFill(['billing_account_id' => $account->getKey(), ...$more])->save();
    app(OrganizationDefaultRoles::class)->ensure($created);

    return $created;
};
$join = static function (User $user, Organization $organization, OrganizationRoleName $role): void {
    $user->organizations()->attach($organization->getKey());
    $roleId = DB::table('roles')->where('organization_id', $organization->getKey())->where('name', $role->value)->value('id');
    app(OrganizationRoleManager::class)->syncMemberRoles($organization, $user, [(int) $roleId]);
};
$asset = static function (array $owner, string $role, int $width, int $height): BrandAsset {
    return BrandAsset::query()->create([
        ...$owner,
        'role' => $role,
        'content_hash' => hash('sha256', $role.json_encode($owner)),
        'variants' => ['logo' => ['path' => 'brand/'.Str::uuid().'.png', 'width' => $width, 'height' => $height, 'bytes' => 1024]],
    ]);
};

$admin = $person('Asha Admin', 'admin@example.test');
$viewer = $person('Vik Viewer', 'viewer@example.test', ['email_verified_at' => null]);
$nobody = $person('Nora Nobody', 'nobody@example.test');
$super = $person('Sam Super', 'super@example.test', ['is_super_admin' => true]);
$staff = $person('Stef Staff', 'staff@example.test');
$strict = $person('Rae Required', 'required@example.test');
$twoStep = $person('Tess Twostep', 'twostep@example.test');

// A billing account with a brand in effect, and one with nothing of its own.
$branded = BillingAccount::query()->create(['name' => 'Acme Group', 'contact_email' => 'billing@example.test']);
DB::table('billing_account_owners')->insert(['billing_account_id' => $branded->getKey(), 'user_id' => $admin->getKey(), 'added_by' => $admin->getKey(), 'created_at' => now()]);
DB::table('billing_allowance_overrides')->insert(['billing_account_id' => $branded->getKey(), 'kind' => 'branding', 'value' => 1, 'note' => 'recorded example', 'set_by' => $super->getKey(), 'created_at' => now(), 'updated_at' => now()]);
$brand = new Brand(['billing_account_id' => $branded->getKey()]);
$brand->forceFill([
    'product_name' => 'Acme Monitor',
    'logo_asset_id' => $asset(['billing_account_id' => $branded->getKey()], BrandAsset::LOGO, 320, 80)->getKey(),
    'logo_dark_asset_id' => $asset(['billing_account_id' => $branded->getKey()], BrandAsset::LOGO_DARK, 320, 80)->getKey(),
    'revision' => 1,
])->save();
$plain = BillingAccount::query()->create(['name' => 'Beacon Holdings']);
// A brand that is written but not allowed: it must not show.
(new Brand(['billing_account_id' => $plain->getKey()]))->forceFill(['product_name' => 'Beacon View', 'revision' => 1])->save();

$acme = $organization($branded, 'Acme Manufacturing', 'acme-manufacturing', ['agent_access_enabled' => true]);
$harbour = $organization($branded, 'Harbour Shop', 'harbour-shop');
$harbour->forceFill(['logo_asset_id' => $asset(['organization_id' => $harbour->getKey()], BrandAsset::LOGO, 200, 60)->getKey()])->save();
$beacon = $organization($plain, 'Beacon Labs', 'beacon-labs');
$vault = $organization($plain, 'Vault Works', 'vault-works', ['two_step_required' => true]);
// One nobody in the cast belongs to: only a super administrator sees it.
$organization($plain, 'Zenith Depot', 'zenith-depot');

$join($admin, $acme, OrganizationRoleName::ORGANIZATION_ADMIN);
$join($admin, $harbour, OrganizationRoleName::MODERATOR);
$join($viewer, $acme, OrganizationRoleName::MEMBER);
$join($viewer, $beacon, OrganizationRoleName::MODERATOR);
$join($strict, $vault, OrganizationRoleName::MEMBER);
$join($twoStep, $acme, OrganizationRoleName::MEMBER);

// A permission granted to the person directly, not through a role.
DB::table('model_has_permissions')->insert([
    'permission_id' => Permission::query()->where('name', 'Device.manage')->where('guard_name', 'web')->value('id'),
    'model_type' => $viewer->getMorphClass(),
    'model_id' => $viewer->getKey(),
    'organization_id' => $beacon->getKey(),
]);

// Platform staff who may open administration and nothing more.
$support = PlatformRole::query()->create(['key' => 'recorded-support', 'display_name' => 'Recorded support']);
$support->permissions()->attach(Permission::query()->where('name', PlatformAdministrationPermission::ACCESS->value)->value('id'));
$staff->platformRoles()->attach($support->getKey());

// Two-step sign-in set up and confirmed.
$twoStep->forceFill([
    'two_factor_secret' => encrypt('JBSWY3DPEHPK3PXP'),
    'two_factor_recovery_codes' => encrypt((string) json_encode(['aaaaaaaaaa-bbbbbbbbbb', 'cccccccccc-dddddddddd'])),
    'two_factor_confirmed_at' => now(),
])->save();

// Push turned on at a portal address, for `push_devices_elsewhere`.
$addressId = DB::table('portal_addresses')->insertGetId([
    'uuid' => (string) Str::uuid(), 'billing_account_id' => $branded->getKey(), 'kind' => 'name', 'host' => 'acme.portal.example.test',
    'state' => 'active', 'created_at' => now(), 'updated_at' => now(),
]);
DB::table('push_devices')->insert([
    'uuid' => (string) Str::uuid(), 'user_id' => $admin->getKey(), 'endpoint' => 'https://push.example.test/recorded',
    'endpoint_hash' => hash('sha256', 'https://push.example.test/recorded'), 'public_key' => 'recorded', 'auth_token' => 'recorded',
    'label' => 'Chrome on macOS', 'created_at' => now(), 'last_synced_at' => now(), 'portal_address_id' => $addressId,
]);

// A sign-up nobody confirmed yet.
DB::table('sign_ups')->insert([
    'uuid' => (string) Str::uuid(), 'name' => 'Pat Pending', 'email' => 'pending@example.test', 'organization_name' => 'Pending Works',
    'password' => Hash::make(PASSWORD), 'state' => 'waiting', 'token_hash' => hash('sha256', 'recorded'), 'token_expires_at' => now()->addDay(),
    'sends' => 1, 'last_sent_at' => now(), 'created_at' => now(), 'updated_at' => now(),
]);

/* ------------------------------------------------------------- the devices */

// Times that stay on one side of "now" for as long as the examples are replayed.
const LONG_AGO = '2026-01-10 09:00:00+00';
const FAR_AHEAD = '2099-01-01 00:00:00+00';

$connection = static function (Organization $organization, string $name, string $group): SparkplugConnection {
    return SparkplugConnection::create(['organization_id' => $organization->getKey(), 'name' => $name, 'group_id' => $group, 'host_id' => $group.'-host', 'username' => $group.'-user', 'password' => 'recorded-secret', 'status' => 'ready']);
};
$gateway = static function (SparkplugConnection $connection, string $name, string $edge, array $more = []): SparkplugGateway {
    $created = SparkplugGateway::create(['organization_id' => $connection->organization_id, 'sparkplug_connection_id' => $connection->getKey(), 'name' => $name, 'edge_node_id' => $edge]);
    $created->forceFill(['presence' => 'online', 'runtime_seen_at' => FAR_AHEAD, 'last_seen_at' => LONG_AGO, ...$more])->save();

    return $created;
};
$source = static function (SparkplugGateway $gateway, string $id, array $more = []): DiscoveryCandidate {
    $created = DiscoveryCandidate::create(['organization_id' => $gateway->organization_id, 'sparkplug_gateway_id' => $gateway->getKey(), 'source_device_id' => $id, 'birth_revision' => 1,
        'metrics' => [['name' => 'temperature', 'datatype' => 'Double']]]);
    $created->forceFill(['status' => 'available', 'presence' => 'online', 'session_id' => 'session-'.$id, 'last_seen_at' => LONG_AGO, ...$more])->save();

    return $created;
};
$device = static function (Organization $organization, string $code, string $name, array $more = []) use ($admin): Device {
    $created = new Device;
    $created->forceFill(['organization_id' => $organization->getKey(), 'code' => $code, 'name' => $name, 'lifecycle' => 'active', 'deployment_status' => 'applied',
        'deployment_generation' => 1, 'applied_generation' => 1, 'presence' => 'online', 'runtime_seen_at' => FAR_AHEAD, 'last_seen_at' => LONG_AGO,
        'created_by' => $admin->getKey(), ...$more])->save();

    return $created;
};
$configure = static function (Device $device, DeviceProfileArtifact $artifact, bool $applied = true): DeviceConfiguration {
    $configuration = DeviceConfiguration::create(['device_id' => $device->getKey(), 'device_profile_artifact_id' => $artifact->getKey(), 'revision' => 1, 'definition_hash' => str_repeat('b', 64),
        'definition' => ['device_uuid' => $device->uuid], 'created_at' => LONG_AGO]);
    $device->forceFill(['last_applied_configuration_uuid' => $configuration->uuid, ...($applied ? ['applied_configuration_uuid' => $configuration->uuid, 'desired_configuration_uuid' => $configuration->uuid] : [])])->save();

    return $configuration;
};
$offline = static function (Organization $organization, string $kind, array $subject, array $devices, array $more = []): void {
    $id = DB::table('automation_alerts')->insertGetId(['uuid' => (string) Str::uuid(), 'organization_id' => $organization->getKey(), 'episode' => 1, 'kind' => $kind, 'severity' => 'warning',
        'episode_key' => (string) Str::uuid(), 'activated_at' => LONG_AGO, 'offline_since' => LONG_AGO, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO, ...$subject, ...$more]);
    foreach ($devices as $listed) {
        DB::table('automation_alert_devices')->insert(['automation_alert_id' => $id, 'device_id' => $listed->getKey()]);
    }
};

$plant = $gateway($connection($acme, 'Plant broker', 'plant'), 'Line gateway', 'line-1');
$yard = $gateway($connection($acme, 'Yard broker', 'yard'), 'Yard gateway', 'yard-1', ['presence' => 'offline']);
$hall = Site::create(['organization_id' => $acme->getKey(), 'name' => 'Packaging hall', 'timezone' => 'America/Toronto']);
$annex = Site::create(['organization_id' => $acme->getKey(), 'name' => 'Annex', 'timezone' => 'UTC']);

$meter = DeviceProfile::create(['organization_id' => $acme->getKey(), 'code' => 'meter', 'name' => 'Meter']);
$meterArtifact = DeviceProfileArtifact::create(['device_profile_id' => $meter->getKey(), 'revision' => 3, 'definition' => [], 'definition_hash' => str_repeat('a', 64), 'status' => 'active', 'compiled_at' => LONG_AGO, 'compiled_by' => $admin->getKey()]);
$sensor = DeviceProfile::create(['organization_id' => $acme->getKey(), 'code' => 'sensor', 'name' => 'Sensor']);
$sensorArtifact = DeviceProfileArtifact::create(['device_profile_id' => $sensor->getKey(), 'revision' => 1, 'definition' => [], 'definition_hash' => str_repeat('c', 64), 'status' => 'active', 'compiled_at' => LONG_AGO, 'compiled_by' => $admin->getKey()]);

// Online behind a live gateway, with everything a row can carry.
$pump = $device($acme, 'pump-01', 'Pump 01', ['serial_number' => 'SN-0001', 'description' => 'Feeds line A.', 'site_id' => $hall->getKey(), 'entity_id' => $hall->getKey(),
    'tags' => ['line-a', 'critical'], 'custom_attributes' => ['floor' => 2, 'vendor' => 'Northwind'], 'state_revision' => 7, 'draft_revision' => 2,
    'device_discovery_candidate_id' => $source($plant, 'src-pump-01', ['status' => 'assigned'])->getKey()]);
$pumpConfiguration = $configure($pump, $meterArtifact);
DB::table('device_operations')->insert(['uuid' => (string) Str::uuid(), 'device_id' => $pump->getKey(), 'actor_id' => $admin->getKey(), 'target_state' => 'active', 'kind' => 'activate',
    'expected_generation' => 0, 'generation' => 1, 'configuration_uuid' => $pumpConfiguration->uuid, 'status' => 'applied', 'created_at' => LONG_AGO, 'completed_at' => LONG_AGO]);
// Reported online, and the runtime has not heard of it lately: unknown.
$device($acme, 'pump-02', 'Pump 02', ['runtime_seen_at' => LONG_AGO, 'site_id' => $hall->getKey(), 'entity_id' => $hall->getKey(), 'tags' => ['line-a'],
    'device_discovery_candidate_id' => $source($plant, 'src-pump-02', ['status' => 'assigned'])->getKey()]);
// Offline with its own open alert.
$silent = $device($acme, 'meter-03', 'Meter 03', ['presence' => 'offline', 'site_id' => $annex->getKey(), 'entity_id' => $annex->getKey()]);
$configure($silent, $sensorArtifact);
$offline($acme, 'device_offline', ['subject_device_id' => $silent->getKey()], [$silent], ['cause' => 'missed_checkin']);
// Online, behind a gateway with an open alert of its own.
$behind = $device($acme, 'meter-04', 'Meter 04', ['device_discovery_candidate_id' => $source($yard, 'src-meter-04', ['status' => 'assigned'])->getKey()]);
$offline($acme, 'gateway_offline', ['subject_gateway_id' => $yard->getKey()], [$behind], ['cause' => 'gateway_offline']);
// Never configured, never seen.
$device($acme, 'valve-05', 'Valve 05', ['lifecycle' => 'registered', 'deployment_status' => 'inactive', 'presence' => 'unseen', 'runtime_seen_at' => null, 'last_seen_at' => null, 'deployment_generation' => 0, 'applied_generation' => null]);
// Deactivated: its profile is the last one applied.
$resting = $device($acme, 'fan-06', 'Fan 06', ['lifecycle' => 'deactivated', 'deployment_status' => 'inactive', 'presence' => 'offline', 'applied_generation' => null]);
$configure($resting, $sensorArtifact, applied: false);
$device($acme, 'old-07', 'Old 07', ['lifecycle' => 'archived', 'deployment_status' => 'inactive', 'presence' => 'offline', 'applied_generation' => null]);
$device($acme, 'fail-08', 'Fail 08', ['deployment_status' => 'failed', 'diagnostic' => 'The gateway refused the configuration.']);
$device($acme, 'wait-09', 'Wait 09', ['deployment_status' => 'pending', 'deployment_generation' => 2]);
// Online and quiet: no reading for a long time.
$device($acme, 'quiet-10', 'Quiet 10', ['last_seen_at' => null, 'tags' => ['Line-A']]);

// A data source (an adapter) of Acme's that collects from a building's server, publishing
// through a gateway of its own; a second one that is paused.
$adapter = static function (string $name, string $edge, string $status, array $source, array $units) use ($acme, $admin, $meterArtifact, $gateway, $connection): array {
    static $managed = null;
    $managed ??= $connection($acme, 'Data sources', 'adapters-acme');
    $publisher = $gateway($managed, $name.' publisher', $edge);
    $id = DB::table('device_adapters')->insertGetId(['uuid' => (string) Str::uuid(), 'organization_id' => $acme->getKey(), 'device_profile_artifact_id' => $meterArtifact->getKey(),
        'sparkplug_gateway_id' => $publisher->getKey(), 'name' => $name, 'code' => '', 'fixtures' => '[]', 'source' => json_encode($source), 'status' => $status,
        'created_by' => $admin->getKey(), 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    $physical = [];
    foreach ($units as $published => $serial) {
        $physical[$published] = DB::table('device_adapter_candidates')->insertGetId(['uuid' => (string) Str::uuid(), 'organization_id' => $acme->getKey(), 'device_adapter_id' => $id,
            'source_device_id' => $serial, 'sparkplug_device_id' => $published, 'preview' => '{}', 'last_seen_at' => LONG_AGO, 'status' => 'installed', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    }

    return [$id, $publisher, $physical];
};
$install = static function (Device $device, int $physical) use ($acme, $admin): void {
    DB::table('device_installations')->insert(['uuid' => (string) Str::uuid(), 'organization_id' => $acme->getKey(), 'device_id' => $device->getKey(), 'device_adapter_candidate_id' => $physical,
        'adapter_revision_uuid' => (string) Str::uuid(), 'manufacturer_serial' => 'serial', 'started_at' => LONG_AGO, 'created_by' => $admin->getKey(), 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
};
[$building, $buildingPublisher, $buildingUnits] = $adapter('Building server', 'building-1', 'running',
    ['type' => 'opcua', 'point_map' => ['equipment' => [['source_id' => 'L03/Z2/VAV-2'], ['source_id' => 'L04/Z2/VAV-2'], ['source_id' => 'L03/AHU-1', 'display_name' => 'Air handler']]]],
    ['vav-a' => 'L03/Z2/VAV-2', 'vav-b' => 'L04/Z2/VAV-2', 'ahu' => 'L03/AHU-1']);
[$feed, $feedPublisher, $feedUnits] = $adapter('Vendor feed', 'feed-1', 'paused', ['type' => 'http'], ['tracker-1' => 'TRK-1']);
// Installed on the building's server: named as its equipment is, twice the same name told apart by its floor.
$install($device($acme, 'vav-11', 'VAV 11', ['device_discovery_candidate_id' => $source($buildingPublisher, 'vav-a', ['status' => 'assigned'])->getKey()]), $buildingUnits['vav-a']);
// Reported by the data source's gateway, with no installation: the gateway's data source is its pipe.
$device($acme, 'ahu-12', 'AHU 12', ['device_discovery_candidate_id' => $source($buildingPublisher, 'ahu', ['status' => 'assigned'])->getKey()]);
// A source the data source never listed.
$device($acme, 'odd-13', 'Odd 13', ['device_discovery_candidate_id' => $source($buildingPublisher, 'unlisted', ['status' => 'assigned'])->getKey()]);
// Behind a paused data source that was restarting: unknown, never offline.
$install($device($acme, 'track-14', 'Tracker 14', ['presence' => 'offline', 'diagnostic' => 'Adapter restarting; waiting for it to reconnect.',
    'device_discovery_candidate_id' => $source($feedPublisher, 'tracker-1', ['status' => 'assigned'])->getKey()]), $feedUnits['tracker-1']);
// The vendor's connection is lost: unknown, and the list says to what.
$lost = $device($acme, 'lost-15', 'Lost 15');
$offline($acme, 'connection_lost', ['subject_adapter_id' => $feed], [$lost]);
// Two open alerts: the newest is the one shown.
$twice = $device($acme, 'twice-16', 'Twice 16');
$offline($acme, 'device_offline', ['subject_device_id' => $twice->getKey()], [$twice], ['cause' => 'missed_checkin']);
$offline($acme, 'device_offline', ['subject_device_id' => $twice->getKey()], [$twice], ['cause' => 'death_certificate', 'offline_since' => null]);
// In guided setup, on the gateway setup made for it: no pipe yet, and the source names the device being set up.
$setupGateway = $gateway($connection($acme, 'Setup', 'onboarding-acme'), 'Setup gateway', 'setup-1');
$setup = $device($acme, 'new-17', 'New 17', ['lifecycle' => 'registered', 'deployment_status' => 'inactive', 'presence' => 'unseen', 'runtime_seen_at' => null, 'last_seen_at' => null,
    'device_discovery_candidate_id' => $source($setupGateway, 'src-new-17', ['status' => 'pending'])->getKey()]);
DB::table('device_onboardings')->insert(['uuid' => (string) Str::uuid(), 'organization_id' => $acme->getKey(), 'device_id' => $setup->getKey(), 'sparkplug_gateway_id' => $setupGateway->getKey(),
    'device_profile_artifact_id' => $meterArtifact->getKey(), 'mode' => 'guided', 'source_device_id' => 'src-new-17', 'request_hash' => str_repeat('d', 64), 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
// The pump holds its source: the source names the device it is assigned to.
$pump->forceFill(['reserved_source_uuid' => DiscoveryCandidate::whereKey($pump->device_discovery_candidate_id)->value('uuid')])->save();

// A device Harbour Shop holds on Acme's gateway: hosted, in one billing account.
$tillSource = $source($plant, 'src-till-01', ['status' => 'assigned']);
$till = $device($harbour, 'till-01', 'Till 01', ['device_discovery_candidate_id' => $tillSource->getKey(), 'reserved_source_uuid' => $tillSource->uuid]);
$moved = $device($harbour, 'till-02', 'Till 02', ['presence' => 'offline']);
// The device Acme had on that source before: it sees where the source is in use now, and nothing of the device.
$device($acme, 'till-18', 'Till 18', ['lifecycle' => 'deactivated', 'deployment_status' => 'inactive', 'presence' => 'offline', 'device_discovery_candidate_id' => $tillSource->getKey()]);
// Till 02 moved from Acme, where it was Old 07; its history stopped being shared.
DB::table('device_links')->insert(['uuid' => (string) Str::uuid(), 'predecessor_device_id' => Device::where('code', 'old-07')->value('id'), 'successor_device_id' => $moved->getKey(),
    'source_organization_id' => $acme->getKey(), 'target_organization_id' => $harbour->getKey(), 'cutover_at' => LONG_AGO, 'history_included' => true,
    'history_stopped_at' => LONG_AGO, 'history_stopped_reason' => 'stopped', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
// A gateway of Acme's with an open alert, as Harbour Shop's hosted device sees it: by name alone.
$offline($harbour, 'gateway_offline', ['subject_gateway_id' => $plant->getKey()], [$till], ['cause' => 'gateway_offline']);
// Another organization's devices, which nobody in Acme may see.
$device($beacon, 'pump-01', 'Beacon pump', ['tags' => ['line-a']]);

// A member with no role at all: belongs, and may do nothing.
$nobody->organizations()->attach($harbour->getKey());

app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ------------------------------------------------------------ the requests */

$examples = [];

/**
 * A browser: it keeps the cookies it is given and sends the CSRF token back, as the
 * portal does.
 */
$browser = static function () use ($boot, &$examples): object {
    static $browsers = 0;
    $browsers++;

    $browser = new class($boot, $examples)
    {
        /** @var array<string, string> */
        public array $cookies = [];

        public bool $sendToken = true;

        public string $address = '198.51.100.10';

        /**
         * What the device runtime answers the next request, if it asks: `status` and the
         * raw `body`, or `refuse` for a runtime that cannot be reached. Null: the
         * runtime is not configured at all.
         *
         * @var array{status?: int, body?: string, refuse?: bool}|null
         */
        public ?array $runtime = ['status' => 500, 'body' => '{"message":"no answer was set for this request"}'];

        /**
         * Answers the runtime gives the next request's calls one after the other, the
         * last given again to any more; `runtime` answers them all when this is empty.
         *
         * @var list<array{status?: int, body?: string, refuse?: bool}>
         */
        public array $runtimeAnswers = [];

        public function __construct(private readonly Closure $boot, private array &$examples) {}

        /**
         * @param  array<string, mixed>|null  $body
         * @param  array<string, string>  $headers
         */
        /**
         * A form, sent as an OAuth client sends one: urlencoded, kept as the text sent.
         *
         * @param  array<string, string>  $headers
         */
        public function sendForm(string $name, string $method, string $path, string $form, array $headers = []): int
        {
            $this->form = $form;
            try {
                return $this->send($name, $method, $path, null, ['Content-Type' => 'application/x-www-form-urlencoded', ...$headers]);
            } finally {
                $this->form = null;
            }
        }

        private ?string $form = null;

        /**
         * A multipart form for the next request, as a browser's FormData sends one: text
         * fields `[name, value]` in order, then files `[field, name, bytes]`. It is kept
         * with the example with each file's bytes in base64.
         *
         * @var array{fields: list<array{0: string, 1: string}>, files: list<array{0: string, 1: string, 2: string}>}|null
         */
        public ?array $multipart = null;

        /**
         * Sends a multipart form, as the portal sends a ticket with its files.
         *
         * @param  list<array{0: string, 1: string}>  $fields
         * @param  list<array{0: string, 1: string, 2: string}>  $files
         */
        public function sendMultipart(string $name, string $method, string $path, array $fields, array $files = []): int
        {
            $this->multipart = ['fields' => $fields, 'files' => $files];
            try {
                return $this->send($name, $method, $path);
            } finally {
                $this->multipart = null;
            }
        }

        /** Headers kept besides the usual ones, such as a download's. */
        public array $keep = [];

        /** Whether each example says when it was asked, for an answer that shows the time. */
        public bool $stamp = false;

        public function send(string $name, string $method, string $path, ?array $body = null, array $headers = ['Origin' => ORIGIN]): int
        {
            $headers = ['Accept' => 'application/json', ...$headers];
            if ($body !== null) {
                $headers['Content-Type'] = 'application/json';
            }
            if ($this->multipart !== null) {
                $headers['Content-Type'] = 'multipart/form-data';
            }
            $server = ['REMOTE_ADDR' => $this->address];
            foreach ($headers as $header => $value) {
                $key = strtoupper(str_replace('-', '_', $header));
                $server[in_array($key, ['CONTENT_TYPE', 'CONTENT_LENGTH'], true) ? $key : 'HTTP_'.$key] = $value;
            }
            if ($this->sendToken && isset($this->cookies['XSRF-TOKEN']) && isset($headers['Origin'])) {
                $server['HTTP_X_XSRF_TOKEN'] = $this->cookies['XSRF-TOKEN'];
            }

            // An application of its own, so nothing of the request before carries over.
            $app = ($this->boot)();
            $app->instance('recorder.request', true);
            // The runtime is faked, and what the application asked it is kept with the example.
            $asked = [];
            $given = [];
            $answer = $this->runtime;
            $queue = $this->runtimeAnswers;
            if ($answer === null) {
                $app['config']->set('devices.runtime_token', null);
            }
            Http::preventStrayRequests();
            Http::fake(static function (RuntimeRequest $runtime) use (&$asked, &$given, &$queue, $answer) {
                // A push service a test push reaches answers by its address; what it was sent is kept.
                if (str_starts_with($runtime->url(), 'https://push.example.test/')) {
                    $GLOBALS['pushesSent'][] = ['url' => $runtime->url(),
                        'headers' => collect(['TTL', 'Urgency', 'Topic', 'Content-Type', 'Content-Encoding', 'Content-Length', 'Encryption', 'Crypto-Key', 'Authorization'])
                            ->mapWithKeys(fn (string $name): array => [$name => $runtime->header($name)[0] ?? null])->all(),
                        'body' => base64_encode($runtime->body())];

                    return match (substr((string) parse_url($runtime->url(), PHP_URL_PATH), 1)) {
                        'gone' => Http::response('', 410),
                        'refused' => Http::response('bad request', 400),
                        default => Http::response('', 201),
                    };
                }
                $url = parse_url($runtime->url());
                parse_str($url['query'] ?? '', $query);
                $asked[] = ['method' => $runtime->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
                    'headers' => ['Authorization' => $runtime->header('Authorization')[0] ?? null, 'Accept' => $runtime->header('Accept')[0] ?? null],
                    // What a request that is not a read sends, as JSON.
                    ...($runtime->method() === 'GET' ? [] : ['body' => json_decode($runtime->body(), false, 512, JSON_THROW_ON_ERROR)])];
                if ($queue !== []) {
                    $answer = count($queue) > 1 ? array_shift($queue) : $queue[0];
                }
                $given[] = $answer;
                if ($answer['refuse'] ?? false) {
                    return Http::failedConnection();
                }

                return Http::response($answer['body'] ?? '', $answer['status'] ?? 200, ['Content-Type' => 'application/json']);
            });
            $kernel = $app->make(HttpKernel::class);
            $posted = [];
            if ($this->form !== null) {
                parse_str($this->form, $posted);
            }
            // A multipart form: its fields as PHP parses them, and its files as uploads.
            $uploads = [];
            $recordedForm = null;
            if ($this->multipart !== null) {
                $pairs = array_map(static fn (array $field): string => urlencode($field[0]).'='.urlencode($field[1]), $this->multipart['fields']);
                parse_str(implode('&', $pairs), $posted);
                $recordedForm = ['fields' => $this->multipart['fields'], 'files' => []];
                foreach ($this->multipart['files'] as [$field, $fileName, $bytes]) {
                    $temporary = tempnam(sys_get_temp_dir(), 'recorded-upload-');
                    file_put_contents($temporary, $bytes);
                    $upload = new \Illuminate\Http\UploadedFile($temporary, $fileName, null, null, true);
                    $key = substr($field, -2) === '[]' ? substr($field, 0, -2) : $field;
                    if (substr($field, -2) === '[]') {
                        $uploads[$key][] = $upload;
                    } else {
                        $uploads[$key] = $upload;
                    }
                    $recordedForm['files'][] = ['field' => $field, 'name' => $fileName, 'content' => base64_encode($bytes)];
                }
                $server['CONTENT_TYPE'] = 'multipart/form-data; boundary=recorded';
            }
            $request = Request::create($path, $method, $posted, $this->cookies, $uploads, $server, $this->form ?? ($body === null ? null : (string) json_encode($body)));
            $response = $kernel->handle($request);
            // A streamed answer is written as it is made: what it wrote is its body.
            $streamed = null;
            if ($response instanceof StreamedResponse) {
                $streamed = '';
                ob_start(static function (string $chunk) use (&$streamed): string {
                    $streamed .= $chunk;

                    return '';
                });
                $response->sendContent();
                ob_end_flush();
            }
            $kernel->terminate($request, $response);
            $app->make('db')->disconnect();

            $cookies = [];
            $keptSignIn = null;
            foreach ($response->headers->getCookies() as $cookie) {
                $cookies[] = $cookie->getName();
                // Symfony's isCleared() asks the real clock; a request answered at a set time
                // (support tickets) would see its own fresh cookies as already gone.
                $cleared = $cookie->getExpiresTime() !== 0 && $cookie->getExpiresTime() < now()->getTimestamp();
                // What the browser now holds to stay signed in, as the server encrypted it.
                if ($cookie->getName() === 'iot_kept' && ! $cleared) {
                    $keptSignIn = (string) $cookie->getValue();
                }
                if ($cleared) {
                    unset($this->cookies[$cookie->getName()]);
                } else {
                    $this->cookies[$cookie->getName()] = (string) $cookie->getValue();
                }
            }
            sort($cookies);

            $kept = [];
            foreach (['Content-Type', 'Cache-Control', 'Pragma', 'WWW-Authenticate', 'Location', 'X-RateLimit-Limit', 'X-RateLimit-Remaining', 'X-RateLimit-Reset', 'Retry-After', 'Allow', 'Vary', ...CROSS_ORIGIN, ...$this->keep] as $header) {
                if ($response->headers->has($header)) {
                    $kept[$header] = (string) $response->headers->get($header);
                }
            }
            $content = $streamed ?? (string) $response->getContent();
            // Bytes that are not text, such as a downloaded image, are kept in base64.
            $binary = $content !== '' && ! json_validate($content) && ! mb_check_encoding($content, 'UTF-8');
            $this->examples[$name] = [
                'request' => ['method' => $method, 'path' => $path, 'body' => $this->form ?? $recordedForm ?? $body, 'headers' => $headers],
                'response' => [
                    'status' => $response->getStatusCode(),
                    'headers' => $kept,
                    'cookies' => $cookies,
                    ...($keptSignIn === null ? [] : ['kept_sign_in' => $keptSignIn]),
                    'body' => $content === '' || $binary ? null : (json_validate($content) ? json_decode($content, false, 512, JSON_THROW_ON_ERROR) : $content),
                    ...($binary ? ['body_base64' => base64_encode($content)] : []),
                ],
                ...($this->stamp ? ['at' => now()->toIso8601String()] : []),
                // One request to the runtime, or every one of several in the order they were sent.
                ...(match (count($asked)) {
                    0 => [],
                    1 => ['runtime' => ['request' => $asked[0], 'response' => $given[0]]],
                    default => ['runtimes' => array_map(static fn (array $one, array $answered) => ['request' => $one, 'response' => $answered], $asked, $given)],
                }),
            ];

            return $response->getStatusCode();
        }

        public function signIn(string $name, string $email, array $more = []): int
        {
            $this->send($name.'.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

            return $this->send($name, 'POST', '/api/v1/auth/login', ['email' => $email, 'password' => PASSWORD, ...$more]);
        }
    };
    // Each from an address of its own: sign-in attempts are counted per address.
    $browser->address = '198.51.100.'.$browsers;

    return $browser;
};
$login = '/api/v1/auth/login';
$expect = static function (int $got, int $want, string $what): void {
    if ($got !== $want) {
        fwrite(STDERR, "record-examples: {$what} answered {$got}, not {$want}\n");
        exit(1);
    }
};

// Nobody signed in.
$guest = $browser();
$expect($guest->send('csrf-cookie', 'GET', '/sanctum/csrf-cookie'), 204, 'the CSRF cookie route');
$expect($guest->send('me.guest', 'GET', '/api/v1/me'), 401, 'me for a guest');
$expect($guest->send('logout.guest', 'POST', '/api/v1/auth/logout'), 401, 'sign-out for a guest');
$expect($guest->send('login.empty', 'POST', $login, []), 422, 'an empty sign-in');
$expect($guest->send('login.invalid', 'POST', $login, ['email' => 'not an address', 'password' => ['a'], 'remember' => 'perhaps']), 422, 'an invalid sign-in');
$expect($guest->send('login.unknown', 'POST', $login, ['email' => 'stranger@example.test', 'password' => PASSWORD]), 422, 'an unknown address');
$expect($guest->send('login.wrong-password', 'POST', $login, ['email' => 'admin@example.test', 'password' => 'not-the-password']), 422, 'a wrong password');
$expect($guest->send('login.method', 'GET', $login), 405, 'a GET of sign-in');

// Another origin's page: the browser asks first, and reads the answer only when told it may.
$asks = ['Access-Control-Request-Method' => 'POST', 'Access-Control-Request-Headers' => 'content-type,x-xsrf-token'];
$expect($guest->send('cors.preflight', 'OPTIONS', $login, null, ['Origin' => ORIGIN, ...$asks]), 204, 'a preflight from the portal');
$expect($guest->send('cors.preflight.stranger', 'OPTIONS', $login, null, ['Origin' => 'https://elsewhere.example.com', ...$asks]), 204, 'a preflight from elsewhere');
$expect($guest->send('cors.stranger', 'GET', '/api/v1/me', null, ['Origin' => 'https://elsewhere.example.com']), 401, 'me from elsewhere');

// The browser's token left out: the request is refused before anything is read.
$forged = $browser();
$forged->send('forged.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$forged->sendToken = false;
$expect($forged->send('login.no-token', 'POST', $login, ['email' => 'admin@example.test', 'password' => PASSWORD]), 419, 'a sign-in without the token');

// Not from a page of ours: no session, so no token is asked for.
$script = $browser();
$expect($script->send('login.no-origin.wrong-password', 'POST', $login, ['email' => 'admin@example.test', 'password' => 'not-the-password'], []), 422, 'a wrong password without an origin');
$expect($script->send('me.no-origin', 'GET', '/api/v1/me', null, []), 401, 'me without an origin');
$expect($script->send('me.bearer', 'GET', '/api/v1/me', null, ['Authorization' => 'Bearer 1|not-a-token']), 401, 'me with a bearer token');

// People who sign in with a password alone.
foreach (['admin' => $admin, 'viewer' => $viewer, 'nobody' => $nobody] as $who => $user) {
    $session = $browser();
    $expect($session->signIn("login.{$who}", $user->email), 200, "sign-in for {$who}");
    $expect($session->send("me.{$who}", 'GET', '/api/v1/me'), 200, "me for {$who}");
    $expect($session->send("logout.{$who}", 'POST', '/api/v1/auth/logout'), 200, "sign-out for {$who}");
    $expect($session->send("me.{$who}.signed-out", 'GET', '/api/v1/me'), 401, "me after sign-out for {$who}");
}

// The space around an address is dropped; its case is not changed.
$typed = $browser();
$expect($typed->signIn('login.admin.spaces', '  admin@example.test '), 200, 'sign-in with space around the address');
$typed = $browser();
$expect($typed->signIn('login.admin.case', 'Admin@Example.TEST'), 422, 'sign-in with the address in another case');

// People for whom the password is not the whole sign-in, or who must set more up.
$session = $browser();
$expect($session->signIn('login.twostep', $twoStep->email), 202, 'sign-in with two-step on');
foreach (['super' => $super, 'staff' => $staff, 'required' => $strict] as $who => $user) {
    $session = $browser();
    $expect($session->signIn("login.{$who}", $user->email), 200, "sign-in for {$who}");
    $expect($session->send("me.{$who}", 'GET', '/api/v1/me'), 200, "me for {$who}");
}

// Keep me signed in, and a sign-up nobody confirmed.
$session = $browser();
$expect($session->signIn('login.remember', $admin->email, ['remember' => true]), 200, 'a kept sign-in');
$session = $browser();
$expect($session->signIn('login.pending', 'pending@example.test'), 403, 'sign-in to an unconfirmed sign-up');

// Guessing: the sixth try for one account from one address is refused.
$guesser = $browser();
$guesser->address = '203.0.113.7';
foreach (range(1, 5) as $try) {
    $expect($guesser->send("throttle.{$try}", 'POST', $login, ['email' => 'viewer@example.test', 'password' => 'guess'], []), 422, "guess {$try}");
}
$expect($guesser->send('throttle.6', 'POST', $login, ['email' => ' Viewer@example.test', 'password' => 'guess'], []), 429, 'the sixth guess');

/* ------------------------------------------------- the second step of sign-in */

// Spec 034's challenge. Codes are the authenticator app's for Tess's secret: a right one
// is worked out when it is sent (the Go tests work out their own), a wrong one is none
// of the three the window accepts now.
$twoStepPath = '/api/v1/auth/two-step';
$authenticator = new Google2FA;
$wrongCode = (static function () use ($authenticator): string {
    $now = $authenticator->getTimestamp();
    $valid = array_map(static fn (int $at): string => $authenticator->oathTotp('JBSWY3DPEHPK3PXP', $at), [$now - 1, $now, $now + 1]);
    foreach (['000000', '111111', '222222'] as $code) {
        if (! in_array($code, $valid, true)) {
            return $code;
        }
    }
    throw new RuntimeException('no wrong code');
})();

// What is sent is checked before anything else, a pending sign-in or not. Each browser
// sends at most five: they all count against one account and address.
$checks = [
    'empty' => [], 'short' => ['code' => '12345'], 'letters' => ['code' => 'abcdef'], 'number' => ['code' => 123456],
    'both' => ['code' => '123456', 'recovery_code' => 'aaaaaaaaaa-bbbbbbbbbb'],
    'recovery-long' => ['recovery_code' => str_repeat('a', 65)], 'recovery-number' => ['recovery_code' => 12345],
    'nulls' => ['code' => null, 'recovery_code' => null], 'spaces' => ['code' => '12 456'],
];
foreach (array_chunk($checks, 4, true) as $chunk) {
    $session = $browser();
    $session->send('two-step.check.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
    foreach ($chunk as $case => $body) {
        $expect($session->send("two-step.check.{$case}", 'POST', $twoStepPath, $body), 422, "a second step with {$case}");
    }
}
$session = $browser();
$session->send('two-step.unasked.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($session->send('two-step.unasked', 'POST', $twoStepPath, ['code' => $wrongCode]), 422, 'a code nobody asked for');

// A wrong code, a wrong recovery code, then the right code.
$session = $browser();
$session->signIn('two-step.login', $twoStep->email);
$expect($session->send('two-step.wrong-code', 'POST', $twoStepPath, ['code' => $wrongCode]), 422, 'a wrong code');
$expect($session->send('two-step.wrong-recovery-code', 'POST', $twoStepPath, ['recovery_code' => 'zzzzzzzzzz-zzzzzzzzzz']), 422, 'a wrong recovery code');
$expect($session->send('two-step.code', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp('JBSWY3DPEHPK3PXP')]), 200, 'the right code');
$expect($session->send('two-step.code.me', 'GET', '/api/v1/me'), 200, 'me after the second step');
$expect($session->send('two-step.code.again', 'POST', $twoStepPath, ['code' => $wrongCode]), 422, 'a second step after signing in');

// A recovery code signs in once, says how many are left and is used up.
$session = $browser();
$session->signIn('two-step.recovery.login', $twoStep->email);
$expect($session->send('two-step.recovery-code', 'POST', $twoStepPath, ['recovery_code' => ' aaaaaaaaaa-bbbbbbbbbb ']), 200, 'a recovery code');
$session = $browser();
$session->signIn('two-step.recovery.again.login', $twoStep->email);
$expect($session->send('two-step.recovery-code.used', 'POST', $twoStepPath, ['recovery_code' => 'aaaaaaaaaa-bbbbbbbbbb']), 422, 'a recovery code already used');
// The use mailed Tess on the `alerts` queue, which is never the sync one. Nothing sends
// the template's mail, and queued work would stop the Go tests' claims.
DB::table('jobs')->where('queue', 'alerts')->delete();

// Five wrong codes start the sign-in again. The sign-in limiter counts the password
// too, so the last try comes after its minute.
$session = $browser();
$session->signIn('two-step.attempts.login', $twoStep->email);
foreach (range(1, 4) as $try) {
    $expect($session->send("two-step.attempts.{$try}", 'POST', $twoStepPath, ['code' => $wrongCode]), 422, "wrong code {$try}");
}
Carbon\Carbon::setTestNow(now()->addSeconds(61));
$expect($session->send('two-step.attempts.5', 'POST', $twoStepPath, ['code' => $wrongCode]), 422, 'the fifth wrong code');
$expect($session->send('two-step.attempts.after', 'POST', $twoStepPath, ['code' => $wrongCode]), 422, 'a code after the fifth');
Carbon\Carbon::setTestNow();

// A pending sign-in lasts five minutes.
$session = $browser();
$session->signIn('two-step.expired.login', $twoStep->email);
Carbon\Carbon::setTestNow(now()->addSeconds(301));
$expect($session->send('two-step.expired', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp('JBSWY3DPEHPK3PXP')]), 422, 'a code after five minutes');
Carbon\Carbon::setTestNow();

/* ------------------------------------------------------ a forgotten password */

// Asking for a link answers the same whoever has the address. The link's token is the
// broker's row; the template keeps none, and the mail is the queue's, not the template's.
$forgot = '/api/v1/auth/forgot-password';
$reset = '/api/v1/auth/reset-password';
$resetPerson = $person('Reese Reset', 'reset@example.test');
$session = $browser();
$session->send('forgot.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
foreach ([
    'empty' => [], 'number' => ['email' => 7], 'invalid' => ['email' => 'not an address'],
    'long' => ['email' => str_repeat('a', 250).'@example.test'],
] as $case => $body) {
    $expect($session->send("forgot.check.{$case}", 'POST', $forgot, $body), 422, "a forgotten password with {$case}");
}
$expect($session->send('forgot.unknown', 'POST', $forgot, ['email' => 'nobody-here@example.test']), 200, 'a forgotten password nobody has');
$expect($session->send('forgot.known', 'POST', $forgot, ['email' => '  Reset@Example.TEST ']), 200, 'a forgotten password');
if (DB::table('password_reset_tokens')->where('email', $resetPerson->email)->count() !== 1) {
    fwrite(STDERR, "record-examples: no reset token was made\n");
    exit(1);
}
$expect($session->send('forgot.again', 'POST', $forgot, ['email' => 'reset@example.test']), 200, 'a forgotten password asked for again');
DB::table('password_reset_tokens')->delete();
DB::table('jobs')->where('queue', 'alerts')->delete();

// A reset ends every sign-in the person has, and every agent's access: what it changed is
// kept as an example of its own, read by the query beside it. The person is then put
// back as they were, so the Go tests reset the same password.
const RESET_TOKEN = 'recorded-reset-token';
$resetEffects = <<<'SQL'
    select json_build_object(
        'kept', (select json_agg(json_build_object('label', label, 'ended', ended_at is not null, 'reason', end_reason) order by label) from public.kept_sign_ins where user_id = u.id),
        'push_devices', (select count(*) from public.push_devices where user_id = u.id),
        'sessions', (select count(*) from public.sessions where user_id = u.id),
        'agents', (select json_agg(json_build_object('revoked', revoked_at is not null, 'reason', revoked_reason, 'by', revoked_by_user_id)) from public.agent_connections where user_id = u.id),
        'access_tokens', (select json_agg(revoked) from public.oauth_access_tokens where user_id = u.id),
        'refresh_tokens', (select json_agg(r.revoked) from public.oauth_refresh_tokens r join public.oauth_access_tokens a on a.id = r.access_token_id where a.user_id = u.id),
        'reset_tokens', (select count(*) from public.password_reset_tokens where email = u.email),
        'remember_token', length(u.remember_token)
    )::text as effects from public.users u where u.email = 'reset@example.test'
    SQL;
$resetSignIns = static function () use ($resetPerson, $acme): void {
    $id = $resetPerson->getKey();
    foreach (['live' => [null, '+30 days'], 'ended' => [LONG_AGO, '+30 days'], 'lapsed' => [null, '-1 day']] as $label => [$ended, $expires]) {
        DB::table('kept_sign_ins')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $id, 'secret_hash' => hash('sha256', $label), 'label' => $label,
            'created_at' => LONG_AGO, 'expires_at' => now()->modify($expires), 'ended_at' => $ended, 'end_reason' => $ended === null ? null : 'signed_out']);
    }
    DB::table('push_devices')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $id, 'endpoint' => 'https://push.example.test/reset', 'endpoint_hash' => hash('sha256', 'reset'),
        'public_key' => 'key', 'auth_token' => 'auth', 'content_encoding' => 'aes128gcm', 'label' => 'Phone', 'created_at' => LONG_AGO, 'last_synced_at' => LONG_AGO]);
    DB::table('sessions')->insert(['id' => 'reset-person-php-session', 'user_id' => $id, 'payload' => '', 'last_activity' => now()->getTimestamp()]);
    $client = (string) Str::uuid();
    DB::table('oauth_clients')->insert(['id' => $client, 'name' => 'Reset agent', 'redirect_uris' => '[]', 'grant_types' => '[]', 'revoked' => false, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('agent_connections')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $id, 'organization_id' => $acme->getKey(), 'oauth_client_id' => $client,
        'access_level' => 'read', 'expires_at' => now()->addYear(), 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('oauth_access_tokens')->insert(['id' => str_repeat('r', 80), 'user_id' => $id, 'client_id' => $client, 'revoked' => false, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('oauth_refresh_tokens')->insert(['id' => str_repeat('s', 80), 'access_token_id' => str_repeat('r', 80), 'revoked' => false]);
    DB::table('password_reset_tokens')->insert(['email' => $resetPerson->email, 'token' => Hash::make(RESET_TOKEN), 'created_at' => now()]);
};
$resetSignIns();

$elsewhere = $browser();
$expect($elsewhere->signIn('reset.elsewhere.login', $resetPerson->email), 200, 'the person signed in elsewhere');
$session = $browser();
$session->send('reset.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$newPassword = 'a much longer password';
foreach ([
    'empty' => [], 'types' => ['email' => 7, 'token' => 7, 'password' => 123456789012345, 'password_confirmation' => 123456789012345],
    'short' => ['email' => 'reset@example.test', 'token' => 'x', 'password' => 'short', 'password_confirmation' => 'other'],
    'long' => ['email' => 'reset@example.test', 'token' => str_repeat('t', 257), 'password' => str_repeat('p', 257), 'password_confirmation' => str_repeat('p', 257)],
    'unconfirmed' => ['email' => 'reset@example.test', 'token' => RESET_TOKEN, 'password' => $newPassword],
    'spaces' => ['email' => 'reset@example.test', 'token' => '   ', 'password' => '            ', 'password_confirmation' => '            '],
] as $case => $body) {
    $expect($session->send("reset.check.{$case}", 'POST', $reset, $body), 422, "a reset with {$case}");
}
$expect($session->send('reset.wrong-token', 'POST', $reset, ['email' => 'reset@example.test', 'token' => 'not-the-token', 'password' => $newPassword, 'password_confirmation' => $newPassword]), 422, 'a reset with a wrong token');
$expect($session->send('reset.unknown', 'POST', $reset, ['email' => 'nobody-here@example.test', 'token' => RESET_TOKEN, 'password' => $newPassword, 'password_confirmation' => $newPassword]), 422, 'a reset for nobody');
$expect($session->send('reset.done', 'POST', $reset, ['email' => ' RESET@example.test', 'token' => RESET_TOKEN, 'password' => $newPassword, 'password_confirmation' => $newPassword]), 200, 'a reset');
$examples['reset.done.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $resetEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($resetEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$expect($session->send('reset.again', 'POST', $reset, ['email' => 'reset@example.test', 'token' => RESET_TOKEN, 'password' => $newPassword, 'password_confirmation' => $newPassword]), 422, 'a reset token used twice');
$expect($elsewhere->send('reset.elsewhere.me', 'GET', '/api/v1/me'), 401, 'the other browser after a reset');
$session = $browser();
$session->send('reset.signin.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($session->send('reset.signin', 'POST', $login, ['email' => $resetPerson->email, 'password' => $newPassword]), 200, 'a sign-in with the new password');

// Back as they were.
foreach (['kept_sign_ins', 'push_devices', 'sessions', 'agent_connections', 'oauth_access_tokens'] as $table) {
    DB::table($table)->where('user_id', $resetPerson->getKey())->delete();
}
DB::table('oauth_refresh_tokens')->delete();
DB::table('oauth_clients')->where('name', 'Reset agent')->delete();
DB::table('password_reset_tokens')->delete();
$resetPerson->forceFill(['password' => Hash::make(PASSWORD), 'remember_token' => null])->save();
$resetSignIns();

/* --------------------------------------------------- confirming the password */

// Before a security change. The route's own limit is six a minute for one person.
$confirm = '/api/v1/auth/confirm-password';
$expect($guest->send('confirm.guest', 'POST', $confirm, ['password' => PASSWORD]), 401, 'a confirmation for a guest');
$session = $browser();
$session->signIn('confirm.login', $admin->email);
foreach (['empty' => [], 'number' => ['password' => 123], 'spaces' => ['password' => '   ']] as $case => $body) {
    $expect($session->send("confirm.check.{$case}", 'POST', $confirm, $body), 422, "a confirmation with {$case}");
}
$expect($session->send('confirm.wrong', 'POST', $confirm, ['password' => 'not the password']), 422, 'a wrong password');
$expect($session->send('confirm.right', 'POST', $confirm, ['password' => PASSWORD]), 204, 'the right password');
$expect($session->send('confirm.again', 'POST', $confirm, ['password' => PASSWORD]), 204, 'the sixth confirmation');
$expect($session->send('confirm.limited', 'POST', $confirm, ['password' => PASSWORD]), 429, 'a seventh in the minute');

/* ------------------------------------------------------- keeping a browser */

// Keep me signed in (spec 033): the cookie brings a browser with no session back in, a
// sign-out ends it for every browser that holds it, and a session it started ends on
// its next request. The person's kept sign-ins are gone again afterwards.
$keptPerson = $person('Kim Kept', 'kept@example.test');
$session = $browser();
$expect($session->signIn('kept.login', $keptPerson->email, ['remember' => true]), 200, 'a sign-in kept');
$keptCookie = $examples['kept.login']['response']['kept_sign_in'];
$holder = static function () use ($browser, $keptCookie): object {
    $held = $browser();
    $held->cookies['iot_kept'] = $keptCookie;

    return $held;
};
$resumed = $holder();
$expect($resumed->send('kept.resume.me', 'GET', '/api/v1/me'), 200, 'a browser brought back by its kept sign-in');
$expect($resumed->send('kept.resume.again', 'GET', '/api/v1/me'), 200, 'the resumed session');
$leaving = $holder();
$leaving->send('kept.leave.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($leaving->send('kept.leave', 'POST', '/api/v1/auth/logout'), 200, 'a sign-out from a kept browser');
$expect($resumed->send('kept.ended.resumed', 'GET', '/api/v1/me'), 401, 'a session its ended kept sign-in started');
$expect($holder()->send('kept.ended.me', 'GET', '/api/v1/me'), 401, 'a kept sign-in that ended');
$forged = $browser();
$forged->cookies['iot_kept'] = 'forged';
$expect($forged->send('kept.forged.me', 'GET', '/api/v1/me'), 401, 'a forged kept sign-in');
DB::table('kept_sign_ins')->where('user_id', $keptPerson->getKey())->delete();

/* ----------------------------------------------------- setting up two-step */

// Spec 034's enrolment: set up, confirm, new recovery codes, turn off. Each change
// needs a confirmed password and ends the person's sign-ins on every other browser.
// The secret and the codes are random, so the Go tests check those answers' shape;
// the rest is compared as it is.
$setupPerson = $person('Sid Setup', 'setup@example.test');
$setupElsewhere = static function () use ($setupPerson): void {
    $id = $setupPerson->getKey();
    DB::table('kept_sign_ins')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $id, 'secret_hash' => hash('sha256', 'elsewhere'), 'label' => 'elsewhere',
        'created_at' => LONG_AGO, 'expires_at' => now()->addDays(30)]);
    DB::table('push_devices')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $id, 'endpoint' => 'https://push.example.test/setup', 'endpoint_hash' => hash('sha256', 'setup'),
        'public_key' => 'key', 'auth_token' => 'auth', 'content_encoding' => 'aes128gcm', 'label' => 'Phone', 'created_at' => LONG_AGO, 'last_synced_at' => LONG_AGO]);
    DB::table('sessions')->insert(['id' => 'setup-person-php-session', 'user_id' => $id, 'payload' => '', 'last_activity' => now()->getTimestamp()]);
};
$setupElsewhere();
$setupEffects = <<<'SQL'
    select json_build_object(
        'elsewhere', (select json_build_object('ended', ended_at is not null, 'reason', end_reason) from public.kept_sign_ins where user_id = u.id and label = 'elsewhere'),
        'this_browser', (select count(*) from public.kept_sign_ins where user_id = u.id and label <> 'elsewhere' and ended_at is null),
        'push_devices', (select count(*) from public.push_devices where user_id = u.id),
        'php_session', (select count(*) from public.sessions where id = 'setup-person-php-session'),
        'two_step', u.two_factor_secret is not null,
        'confirmed', u.two_factor_confirmed_at is not null,
        'activity', (select json_agg(event order by id) from public.activity_log where subject_id = u.id and event like 'person.%')
    )::text as effects from public.users u where u.email = 'setup@example.test'
    SQL;
$twoStepSetup = '/api/v1/me/two-step';
$expect($guest->send('setup.guest', 'POST', $twoStepSetup), 401, 'a setup for a guest');
$other = $browser();
$other->signIn('setup.other.login', $setupPerson->email);
$session = $browser();
$session->signIn('setup.login', $setupPerson->email, ['remember' => true]);
$expect($session->send('setup.unconfirmed', 'POST', $twoStepSetup), 423, 'a setup without a confirmed password');
$expect($session->send('setup.codes.off', 'POST', $twoStepSetup.'/recovery-codes'), 423, 'new codes without a confirmed password');
$expect($session->send('setup.confirm-password', 'POST', $confirm, ['password' => PASSWORD]), 204, 'the password confirmed');
$expect($session->send('setup.codes.not-on', 'POST', $twoStepSetup.'/recovery-codes'), 409, 'new codes with two-step off');
$expect($session->send('setup.confirm.unstarted', 'POST', $twoStepSetup.'/confirm', ['code' => '123456']), 422, 'a confirmation before setup');
$expect($session->send('setup.start', 'POST', $twoStepSetup), 200, 'a setup started');
$expect($session->send('setup.restart', 'POST', $twoStepSetup), 200, 'a setup started again');
foreach (['empty' => [], 'number' => ['code' => 123456], 'short' => ['code' => '12345'], 'letters' => ['code' => '12345a']] as $case => $body) {
    $expect($session->send("setup.confirm.check.{$case}", 'POST', $twoStepSetup.'/confirm', $body), 422, "a confirmation with {$case}");
}
$setupSecret = decrypt($setupPerson->refresh()->two_factor_secret);
$setupWrong = (static function () use ($authenticator, $setupSecret): string {
    $now = $authenticator->getTimestamp();
    $near = array_map(static fn (int $step): string => $authenticator->oathTotp($setupSecret, $now + $step), [-1, 0, 1]);
    for ($code = 0; in_array(sprintf('%06d', $code), $near, true); $code++);

    return sprintf('%06d', $code);
})();
$expect($session->send('setup.confirm.wrong', 'POST', $twoStepSetup.'/confirm', ['code' => $setupWrong]), 422, 'a wrong code');
$expect($session->send('setup.confirm.right', 'POST', $twoStepSetup.'/confirm', ['code' => $authenticator->getCurrentOtp($setupSecret)]), 200, 'the right code');
$expect($other->send('setup.other.me', 'GET', '/api/v1/me'), 401, 'another browser after the setup');
$expect($session->send('setup.me', 'GET', '/api/v1/me'), 200, 'this browser after the setup');
$expect($session->send('setup.start.on', 'POST', $twoStepSetup), 409, 'a setup with two-step on');
$expect($session->send('setup.confirm.on', 'POST', $twoStepSetup.'/confirm', ['code' => '123456']), 409, 'a confirmation with two-step on');
$expect($session->send('setup.codes', 'POST', $twoStepSetup.'/recovery-codes'), 200, 'new recovery codes');
$expect($session->send('setup.off', 'DELETE', $twoStepSetup), 204, 'two-step turned off');
$expect($session->send('setup.off.again', 'DELETE', $twoStepSetup), 204, 'two-step turned off when it is off');
$examples['setup.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $setupEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($setupEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$expect($session->send('setup.unconfirmed.later', 'POST', $twoStepSetup), 200, 'a setup within the quarter hour');
$expect($session->send('setup.off.unconfirmed', 'DELETE', $twoStepSetup), 204, 'an unconfirmed setup discarded');

// Someone required to keep it cannot turn it off.
$strictSecret = 'KRSXG5CTMVRXEZLU';
$strict->forceFill(['two_factor_secret' => encrypt($strictSecret), 'two_factor_recovery_codes' => encrypt('[]'), 'two_factor_confirmed_at' => now()])->save();
$session = $browser();
$expect($session->signIn('setup.required.login', $strict->email), 202, 'the password step for someone required');
$expect($session->send('setup.required.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($strictSecret)]), 200, 'their second step');
$expect($session->send('setup.required.confirm-password', 'POST', $confirm, ['password' => PASSWORD]), 204, 'their password confirmed');
$expect($session->send('setup.required.off', 'DELETE', $twoStepSetup), 409, 'two-step turned off by someone required');

// Back as they were.
$strict->forceFill(['two_factor_secret' => null, 'two_factor_recovery_codes' => null, 'two_factor_confirmed_at' => null])->save();
foreach ([$strict, $setupPerson] as $who) {
    foreach (['kept_sign_ins', 'push_devices', 'sessions'] as $table) {
        DB::table($table)->where('user_id', $who->getKey())->delete();
    }
}
DB::table('activity_log')->where('event', 'like', 'person.%')->whereIn('subject_id', [$strict->getKey(), $setupPerson->getKey()])->delete();
$setupPerson->forceFill(['two_factor_secret' => null, 'two_factor_recovery_codes' => null, 'two_factor_confirmed_at' => null])->save();
$setupElsewhere();
// The security mails are queued, not sent.
DB::table('jobs')->where('queue', 'alerts')->delete();

/* ------------------------------------------- the security page and a reset */

// What a person's security page shows (spec 034), and an administrator's reset of
// someone else's two-step sign-in. Tess gets a passkey for the page, and loses it with
// the rest in the reset; she is put back afterwards.
$codesUsed = static function (): void {
    // Each code works once in its window: the earlier sections used this window's.
    DB::table('cache')->where('key', 'like', '%two_step.used_codes%')->delete();
};
$codesUsed();
DB::table('passkeys')->insert(['id' => 900, 'user_id' => $twoStep->getKey(), 'name' => 'Work laptop', 'credential_id' => 'recorded-passkey',
    'credential' => '{}', 'relying_party_id' => 'localhost', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
$security = '/api/v1/me/security';
$expect($guest->send('security.guest', 'GET', $security), 401, 'the security page for a guest');
foreach (['admin' => $admin, 'owed' => $staff, 'strict' => $strict] as $who => $user) {
    $session = $browser();
    $session->signIn("security.{$who}.login", $user->email);
    $expect($session->send("security.{$who}", 'GET', $security), 200, "the security page for {$who}");
}
$session = $browser();
$session->signIn('security.twostep.login', $twoStep->email);
$expect($session->send('security.twostep.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp('JBSWY3DPEHPK3PXP')]), 200, 'the second step for the security page');
$expect($session->send('security.twostep', 'GET', $security), 200, 'the security page with two-step on and a passkey');

$resetterSecret = 'MFRGGZDFMZTWQ2LK';
$resetter = $person('Rory Resetter', 'resetter@example.test', [
    'two_factor_secret' => encrypt($resetterSecret), 'two_factor_recovery_codes' => encrypt('[]'), 'two_factor_confirmed_at' => LONG_AGO,
]);
$resetters = PlatformRole::query()->create(['key' => 'recorded-resetters', 'display_name' => 'Recorded resetters']);
$resetters->permissions()->attach(Permission::query()->whereIn('name', [PlatformAdministrationPermission::ACCESS->value, PlatformAdministrationPermission::RESET_TWO_STEP->value])->pluck('id'));
$resetter->platformRoles()->attach($resetters->getKey());

$tessBefore = DB::table('users')->where('id', $twoStep->getKey())->first(['two_factor_secret', 'two_factor_recovery_codes', 'two_factor_confirmed_at']);
DB::table('kept_sign_ins')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $twoStep->getKey(), 'secret_hash' => hash('sha256', 'tess'), 'label' => 'tess elsewhere',
    'created_at' => LONG_AGO, 'expires_at' => now()->addDays(30)]);
DB::table('sessions')->insert(['id' => 'tess-php-session', 'user_id' => $twoStep->getKey(), 'payload' => '', 'last_activity' => now()->getTimestamp()]);
$resetEffects2 = <<<'SQL'
    select json_build_object(
        'two_step', u.two_factor_secret is not null or u.two_factor_recovery_codes is not null or u.two_factor_confirmed_at is not null,
        'passkeys', (select count(*) from public.passkeys where user_id = u.id),
        'kept', (select json_agg(json_build_object('ended', ended_at is not null, 'reason', end_reason)) from public.kept_sign_ins where user_id = u.id),
        'php_sessions', (select count(*) from public.sessions where user_id = u.id),
        'activity', (select json_agg(json_build_object('event', a.event, 'by', c.email, 'properties', a.properties, 'organization', a.organization_id) order by a.id)
            from public.activity_log a left join public.users c on c.id = a.causer_id where a.subject_id = u.id and a.event = 'person.two_step_reset')
    )::text as effects from public.users u where u.email = 'twostep@example.test'
    SQL;

$reset = "/api/v1/admin/users/{$twoStep->getKey()}/two-step/reset";
$expect($guest->send('reset-two-step.guest', 'POST', $reset, ['reason' => 'Lost phone']), 401, 'a reset by a guest');
$session = $browser();
$session->signIn('reset-two-step.owed.login', $staff->email);
$expect($session->send('reset-two-step.owed', 'POST', $reset, ['reason' => 'Lost phone']), 403, 'a reset by someone who owes a second step');
$session = $browser();
$session->signIn('reset-two-step.forbidden.login', $admin->email);
$expect($session->send('reset-two-step.forbidden', 'POST', $reset, ['reason' => 'Lost phone']), 403, 'a reset without the permission');
$expect($session->send('reset-two-step.forbidden.missing', 'POST', '/api/v1/admin/users/999999/two-step/reset', ['reason' => 'Lost phone']), 404, 'a reset of nobody without the permission');
$session = $browser();
$expect($session->signIn('reset-two-step.login', $resetter->email), 202, 'the resetter signs in');
$expect($session->send('reset-two-step.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($resetterSecret)]), 200, 'their second step');
$expect($session->send('reset-two-step.missing', 'POST', '/api/v1/admin/users/999999/two-step/reset', ['reason' => 'Lost phone']), 404, 'a reset of nobody');
foreach (['empty' => [], 'number' => ['reason' => 12], 'spaces' => ['reason' => '   '], 'long' => ['reason' => str_repeat('a', 501)]] as $case => $body) {
    $expect($session->send("reset-two-step.check.{$case}", 'POST', $reset, $body), 422, "a reset with {$case}");
}
$expect($session->send('reset-two-step.self', 'POST', "/api/v1/admin/users/{$resetter->getKey()}/two-step/reset", ['reason' => 'Mine']), 403, 'a reset of their own');
$expect($session->send('reset-two-step.super', 'POST', "/api/v1/admin/users/{$super->getKey()}/two-step/reset", ['reason' => 'Lost phone']), 403, 'a reset of a super administrator');
$expect($session->send('reset-two-step.done', 'POST', $reset, ['reason' => '  Lost phone  ']), 204, 'a reset');
$examples['reset-two-step.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $resetEffects2, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($resetEffects2)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Back as they were.
DB::table('users')->where('id', $twoStep->getKey())->update((array) $tessBefore);
DB::table('kept_sign_ins')->where('user_id', $twoStep->getKey())->delete();
DB::table('sessions')->whereIn('user_id', [$twoStep->getKey(), $resetter->getKey(), $admin->getKey(), $staff->getKey(), $strict->getKey()])->delete();
DB::table('activity_log')->where('event', 'person.two_step_reset')->delete();
DB::table('jobs')->where('queue', 'alerts')->delete();
$codesUsed();

/* ---------------------------------------------------------------- passkeys */

// Spec 034's passkeys: added behind a confirmed password, used to sign in (both steps at
// once) and to confirm the person, and removed. The passkey is the software one in
// passkey-authenticator.php, the same every run, so what is stored is compared as it is;
// options carry a random challenge, so the Go tests check those answers' shape.
require __DIR__.'/passkey-authenticator.php';
$pia = $person('Pia Passkey', 'passkey@example.test');
$optionsOf = static function (string $name) use (&$examples): array {
    return json_decode((string) json_encode($examples[$name]['response']['body']->options), true, 512, JSON_THROW_ON_ERROR);
};
$passkey = new PasskeyAuthenticator;
$addOptions = '/api/v1/me/passkeys/options';
$add = '/api/v1/me/passkeys';
$signInOptions = '/api/v1/auth/passkeys/options';
$signIn = '/api/v1/auth/passkeys';
$confirmOptions = '/api/v1/auth/confirm-passkey/options';
$confirmPasskey = '/api/v1/auth/confirm-passkey';
$passkeyEffects = <<<'SQL'
    select json_build_object(
        'passkeys', (select json_agg(json_build_object('name', p.name, 'credential_id', p.credential_id, 'credential', p.credential::json,
            'relying_party_id', p.relying_party_id, 'used', p.last_used_at is not null) order by p.id) from public.passkeys p where p.user_id = u.id),
        'activity', (select json_agg(json_build_object('event', event, 'properties', properties) order by id) from public.activity_log where subject_id = u.id and event like 'person.passkey%'),
        'mails', (select count(*) from public.jobs where queue = 'alerts')
    )::text as effects from public.users u where u.email = 'passkey@example.test'
    SQL;
$keepEffects = static function (string $name) use (&$examples, $passkeyEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $passkeyEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($passkeyEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

// Adding one.
$expect($guest->send('passkeys.add.guest', 'GET', $addOptions), 401, 'passkey options for a guest');
$session = $browser();
$session->signIn('passkeys.add.login', $pia->email);
$expect($session->send('passkeys.add.unconfirmed', 'GET', $addOptions), 423, 'passkey options without a confirmed password');
$expect($session->send('passkeys.store.unconfirmed', 'POST', $add, ['name' => 'Laptop', 'credential' => $passkey->register(['challenge' => 'AAAA'])]), 423, 'a passkey without a confirmed password');
$expect($session->send('passkeys.add.confirm-password', 'POST', $confirm, ['password' => PASSWORD]), 204, 'the password confirmed for a passkey');
$expect($session->send('passkeys.store.no-options', 'POST', $add, ['name' => 'Laptop', 'credential' => $passkey->register(['challenge' => 'AAAA'])]), 422, 'a passkey nobody asked options for');
$expect($session->send('passkeys.add.options', 'GET', $addOptions), 200, 'passkey options');
$right = $passkey->register($optionsOf('passkeys.add.options'));
foreach ([
    'empty' => [],
    'long' => ['name' => str_repeat('n', 61), 'credential' => $right],
    'blank' => ['name' => '   ', 'credential' => $right],
    'number' => ['name' => 7, 'credential' => $right],
    'shape' => ['name' => 'Laptop', 'credential' => ['id' => 'x', 'rawId' => 'x', 'type' => 'password', 'response' => 'none']],
    'format' => ['name' => 'Laptop', 'credential' => ['id' => 'x', 'rawId' => 'x', 'type' => 'public-key', 'response' => ['clientDataJSON' => 'e30']]],
] as $case => $body) {
    $expect($session->send("passkeys.store.check.{$case}", 'POST', $add, $body), 422, "a passkey with {$case}");
}
// The PHP application lets the library's refusal through as a server error.
$expect($session->send('passkeys.store.wrong-challenge', 'POST', $add, ['name' => 'Laptop', 'credential' => $passkey->register(['challenge' => PasskeyAuthenticator::base64url('another challenge')])]), 500, 'a passkey made for other options');
$expect($session->send('passkeys.add.options.again', 'GET', $addOptions), 200, 'passkey options again');
$expect($session->send('passkeys.store', 'POST', $add, ['name' => '  Work laptop  ', 'credential' => $passkey->register($optionsOf('passkeys.add.options.again'))]), 201, 'a passkey added');
$keepEffects('passkeys.store.effects');
$expect($session->send('passkeys.add.options.third', 'GET', $addOptions), 200, 'passkey options with one added');
$expect($session->send('passkeys.store.duplicate', 'POST', $add, ['name' => 'Again', 'credential' => $passkey->register($optionsOf('passkeys.add.options.third'))]), 422, 'the same passkey added twice');
$userHandle = PasskeyAuthenticator::fromBase64url($optionsOf('passkeys.add.options')['user']['id']);

// Signing in with it: both steps at once.
// Six tries a minute for each address: what is sent is checked from one, the passkey from another.
$checking = $browser();
$checking->send('passkeys.sign-in.check.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($checking->send('passkeys.sign-in.no-options', 'POST', $signIn, ['credential' => $passkey->sign(['challenge' => 'AAAA'], $userHandle)]), 422, 'a passkey sign-in nobody asked options for');
$expect($checking->send('passkeys.sign-in.check.options', 'GET', $signInOptions), 200, 'passkey sign-in options to check against');
foreach (['empty' => [], 'shape' => ['credential' => ['id' => 'x', 'type' => 'public-key']], 'remember' => ['credential' => $passkey->sign($optionsOf('passkeys.sign-in.check.options'), $userHandle), 'remember' => 'often']] as $case => $body) {
    $expect($checking->send("passkeys.sign-in.check.{$case}", 'POST', $signIn, $body), 422, "a passkey sign-in with {$case}");
}
$signing = $browser();
$signing->send('passkeys.sign-in.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($signing->send('passkeys.sign-in.options', 'GET', $signInOptions), 200, 'passkey sign-in options');
$stranger = new PasskeyAuthenticator(credentialId: 'a passkey nobody added');
$expect($signing->send('passkeys.sign-in.unknown', 'POST', $signIn, ['credential' => $stranger->sign($optionsOf('passkeys.sign-in.options'), $userHandle)]), 422, 'a passkey nobody added');
$expect($signing->send('passkeys.sign-in.options.again', 'GET', $signInOptions), 200, 'passkey sign-in options again');
// Signed by another key for the same credential.
$forged = (new PasskeyAuthenticator(phrase: 'another key'))->sign($optionsOf('passkeys.sign-in.options.again'), $userHandle);
$expect($signing->send('passkeys.sign-in.forged', 'POST', $signIn, ['credential' => $forged]), 422, 'a passkey sign-in with a forged signature');
$expect($signing->send('passkeys.sign-in.options.third', 'GET', $signInOptions), 200, 'passkey sign-in options a third time');
$passkey->counter = 1;
$expect($signing->send('passkeys.sign-in', 'POST', $signIn, ['credential' => $passkey->sign($optionsOf('passkeys.sign-in.options.third'), $userHandle), 'remember' => true]), 200, 'a passkey sign-in');
$expect($signing->send('passkeys.sign-in.me', 'GET', '/api/v1/me'), 200, 'the person a passkey signed in');
$keepEffects('passkeys.sign-in.effects');
$replaying = $browser();
$replaying->send('passkeys.replay.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($replaying->send('passkeys.replay.options', 'GET', $signInOptions), 200, 'options for a replayed counter');
$expect($replaying->send('passkeys.replay', 'POST', $signIn, ['credential' => $passkey->sign($optionsOf('passkeys.replay.options'), $userHandle)]), 422, 'a passkey whose counter did not move');
foreach (range(1, 5) as $try) {
    $replaying->send("passkeys.limit.{$try}", 'POST', $signIn, []);
}
$expect($replaying->send('passkeys.limited', 'POST', $signIn, []), 429, 'the seventh passkey sign-in in a minute');

// Confirming the person with it, instead of the password.
$expect($guest->send('passkeys.confirm.guest', 'GET', $confirmOptions), 401, 'passkey confirmation options for a guest');
$confirming = $browser();
$confirming->signIn('passkeys.confirm.login', $pia->email);
$expect($confirming->send('passkeys.confirm.unconfirmed', 'DELETE', $add.'/1'), 423, 'a removal before the confirmation');
$expect($confirming->send('passkeys.confirm.options', 'GET', $confirmOptions), 200, 'passkey confirmation options');
$passkey->counter = 2;
$expect($confirming->send('passkeys.confirm', 'POST', $confirmPasskey, ['credential' => $passkey->sign($optionsOf('passkeys.confirm.options'), $userHandle)]), 200, 'a passkey confirmation');
$notTheirs = $browser();
// Not the admin: the confirmation section used up their minute.
$notTheirs->signIn('passkeys.confirm.other.login', $nobody->email);
$expect($notTheirs->send('passkeys.confirm.other.options', 'GET', $confirmOptions), 200, 'passkey confirmation options for someone without one');
$passkey->counter = 3;
$expect($notTheirs->send('passkeys.confirm.other', 'POST', $confirmPasskey, ['credential' => $passkey->sign($optionsOf('passkeys.confirm.other.options'), $userHandle)]), 422, 'someone else\'s passkey as a confirmation');

// Removing it.
$piaPasskey = (int) DB::table('passkeys')->where('user_id', $pia->getKey())->value('id');
$expect($notTheirs->send('passkeys.destroy.other.confirm-password', 'POST', $confirm, ['password' => PASSWORD]), 204, 'a password confirmed to remove a passkey');
$expect($notTheirs->send('passkeys.destroy.other', 'DELETE', "{$add}/{$piaPasskey}"), 404, 'someone else\'s passkey removed');
$expect($confirming->send('passkeys.destroy.missing', 'DELETE', $add.'/999999'), 404, 'a passkey nobody has removed');
$expect($confirming->send('passkeys.destroy.word', 'DELETE', $add.'/laptop'), 404, 'a passkey named by a word');
$expect($confirming->send('passkeys.destroy', 'DELETE', "{$add}/{$piaPasskey}"), 204, 'a passkey removed');
$keepEffects('passkeys.destroy.effects');

// Where passkeys cannot be used: a relying party that is an address.
$unusable = static function (string $value): void {
    putenv("PASSKEYS_RP_ID={$value}");
    $_ENV['PASSKEYS_RP_ID'] = $_SERVER['PASSKEYS_RP_ID'] = $value;
};
$unusable('127.0.0.1');
$expect($guest->send('passkeys.unavailable.sign-in', 'GET', $signInOptions), 404, 'passkey sign-in options where passkeys cannot be used');
$expect($confirming->send('passkeys.unavailable.add', 'GET', $addOptions), 404, 'passkey options where passkeys cannot be used');
$expect($confirming->send('passkeys.unavailable.destroy', 'DELETE', $add.'/999999'), 404, 'a removal where passkeys cannot be used');
$unusable('');

// Back as they were.
DB::table('passkeys')->where('user_id', $pia->getKey())->delete();
foreach (['kept_sign_ins', 'sessions'] as $table) {
    DB::table($table)->whereIn('user_id', [$pia->getKey(), $nobody->getKey()])->delete();
}
DB::table('activity_log')->where('event', 'like', 'person.passkey%')->delete();
DB::table('jobs')->where('queue', 'alerts')->delete();

/* --------------------------------- an organization's context, overview and name */

// What the portal loads for an organization (its context), the administration overview,
// and a rename. Mona manages every organization from the platform, behind her second step.
$organizationPath = static fn (Organization|string $organization, string $part): string => '/api/v1/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/'.$part;
$managerSecret = 'GEZDGNBVGY3TQOJQ';
$manager = $person('Mona Manager', 'manager@example.test', [
    'two_factor_secret' => encrypt($managerSecret), 'two_factor_recovery_codes' => encrypt('[]'), 'two_factor_confirmed_at' => LONG_AGO,
]);
$managers = PlatformRole::query()->create(['key' => 'recorded-managers', 'display_name' => 'Recorded managers']);
$managers->permissions()->attach(Permission::query()->whereIn('name', [PlatformAdministrationPermission::ACCESS->value, PlatformAdministrationPermission::MANAGE_ORGANIZATIONS->value])->pluck('id'));
$manager->platformRoles()->attach($managers->getKey());
$organizationEffects = <<<'SQL'
    select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
        'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
        'properties', properties, 'changes', attribute_changes) order by id), '[]')::text as effects
    from public.activity_log where event = 'organization.updated'
    SQL;
$keepOrganizationEffects = static function (string $name) use (&$examples, $organizationEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $organizationEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($organizationEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

$expect($guest->send('organization.context.guest', 'GET', $organizationPath($acme, 'context')), 401, 'the context for a guest');
$expect($guest->send('organization.administration.guest', 'GET', $organizationPath($acme, 'administration')), 401, 'the overview for a guest');
$expect($guest->send('organization.name.guest', 'PUT', $organizationPath($acme, 'name'), ['name' => 'Acme']), 401, 'a rename by a guest');

$session = $browser();
$session->signIn('organization.login.admin', $admin->email);
$expect($session->send('organization.context', 'GET', $organizationPath($acme, 'context')), 200, 'the context');
$expect($session->send('organization.context.logo', 'GET', $organizationPath($harbour, 'context')), 200, 'the context of an organization with its own logo');
$expect($session->send('organization.context.other', 'GET', $organizationPath($beacon, 'context')), 403, 'the context of another organization');
$expect($session->send('organization.context.unknown', 'GET', $organizationPath((string) Str::uuid(), 'context')), 404, 'the context of an unknown organization');
$expect($session->send('organization.context.not-a-uuid', 'GET', $organizationPath('acme-manufacturing', 'context')), 404, 'the context by slug');
$expect($session->send('organization.administration', 'GET', $organizationPath($acme, 'administration')), 200, 'the overview');
$expect($session->send('organization.administration.moderator', 'GET', $organizationPath($harbour, 'administration')), 200, 'the overview for a moderator');
$expect($session->send('organization.administration.other', 'GET', $organizationPath($beacon, 'administration')), 403, 'the overview of another organization');
$expect($session->send('organization.administration.unknown', 'GET', $organizationPath((string) Str::uuid(), 'administration')), 404, 'the overview of an unknown organization');
$expect($session->send('organization.administration.not-a-uuid', 'GET', $organizationPath('acme-manufacturing', 'administration')), 404, 'the overview by slug');
foreach ([
    'empty' => [], 'blank' => ['name' => '   '], 'number' => ['name' => 7], 'list' => ['name' => ['Acme']], 'long' => ['name' => str_repeat('n', 256)],
] as $case => $body) {
    $expect($session->send("organization.name.check.{$case}", 'PUT', $organizationPath($acme, 'name'), $body), 422, "a rename with {$case}");
}
$expect($session->send('organization.name.same', 'PUT', $organizationPath($acme, 'name'), ['name' => 'Acme Manufacturing']), 200, 'a rename to the same name');
$expect($session->send('organization.name', 'PUT', $organizationPath($acme, 'name'), ['name' => '  Acme Works  ']), 200, 'a rename');
$expect($session->send('organization.name.other', 'PUT', $organizationPath($beacon, 'name'), ['name' => 'Beacon']), 404, 'a rename of another organization');
$expect($session->send('organization.name.moderator', 'PUT', $organizationPath($harbour, 'name'), ['name' => 'Harbour']), 403, 'a rename by a moderator');
$expect($session->send('organization.name.unknown', 'PUT', $organizationPath((string) Str::uuid(), 'name'), ['name' => 'Nobody']), 404, 'a rename of an unknown organization');
$expect($session->send('organization.name.method', 'PATCH', $organizationPath($acme, 'name'), ['name' => 'Acme']), 405, 'a PATCH of the name');

// A direct grant in another organization, and someone who owes a second step.
$session = $browser();
$session->signIn('organization.login.viewer', $viewer->email);
$expect($session->send('organization.context.viewer', 'GET', $organizationPath($beacon, 'context')), 200, 'the context with a direct grant');
$expect($session->send('organization.administration.member', 'GET', $organizationPath($acme, 'administration')), 200, 'the overview for a member');
$expect($session->send('organization.name.member', 'PUT', $organizationPath($acme, 'name'), ['name' => 'Acme']), 403, 'a rename by a member');
$session = $browser();
$session->signIn('organization.login.required', $strict->email);
$expect($session->send('organization.context.two-step-owed', 'GET', $organizationPath($vault, 'context')), 403, 'the context for someone who must set up two-step');
$expect($session->send('organization.administration.two-step-owed', 'GET', $organizationPath($vault, 'administration')), 403, 'the overview for someone who must set up two-step');

// The platform: an organization Mona does not belong to.
$session = $browser();
$expect($session->signIn('organization.login.manager', $manager->email), 202, 'the manager signs in');
$expect($session->send('organization.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($session->send('organization.context.manager', 'GET', $organizationPath($beacon, 'context')), 403, 'the context for the platform');
$expect($session->send('organization.administration.manager', 'GET', $organizationPath($beacon, 'administration')), 200, 'the overview for the platform');
$expect($session->send('organization.name.manager', 'PUT', $organizationPath($beacon, 'name'), ['name' => 'Beacon Laboratories']), 200, 'a rename by the platform');
$keepOrganizationEffects('organization.name.effects');

// Where the billing account's portal addresses are on: links open at its main address,
// a custom domain only while the account may have one.
$addresses = static function (string $on, string $domain): void {
    foreach (['PORTAL_ADDRESSES' => $on, 'PORTAL_ADDRESSES_DOMAIN' => $domain] as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$domainId = DB::table('portal_addresses')->insertGetId([
    'uuid' => (string) Str::uuid(), 'billing_account_id' => $branded->getKey(), 'kind' => 'domain', 'host' => 'monitor.example.test',
    'state' => 'active', 'created_at' => now(), 'updated_at' => now(),
]);
$addresses('on', 'portal.example.test');
$session = $browser();
$session->signIn('organization.login.addresses', $admin->email);
$expect($session->send('organization.context.address', 'GET', $organizationPath($acme, 'context')), 200, 'the context with a portal address');
DB::table('billing_allowance_overrides')->insert(['billing_account_id' => $branded->getKey(), 'kind' => 'custom_domain', 'value' => 1, 'note' => 'recorded example', 'set_by' => $super->getKey(), 'created_at' => now(), 'updated_at' => now()]);
$expect($session->send('organization.context.domain', 'GET', $organizationPath($acme, 'context')), 200, 'the context with a custom domain');
$expect($session->send('organization.context.plain', 'GET', $organizationPath($beacon, 'context'), null), 403, 'the context of an organization of another account');
$addresses('off', '');

// Back as they were.
DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', 'custom_domain')->delete();
DB::table('portal_addresses')->where('id', $domainId)->delete();
$acme->refresh()->forceFill(['name' => 'Acme Manufacturing'])->save();
$beacon->refresh()->forceFill(['name' => 'Beacon Labs'])->save();
DB::table('activity_log')->where('event', 'organization.updated')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $strict->getKey(), $manager->getKey()])->delete();

/* ------------------------------------------- an organization's members and roles */

// Who belongs, the roles to choose from, and what roles may grant. Zenith Depot gets a
// crowd, so its member list runs to enough pages for the page links to leave gaps; Vault
// Works may grant only a few permissions.
$crowd = [];
foreach (range(1, 20) as $number) {
    $crowd[] = $someone = $person(sprintf('Crowd %02d', $number), sprintf('crowd%02d@example.test', $number));
    $someone->organizations()->attach(Organization::query()->where('slug', 'zenith-depot')->value('id'));
}
$vault->forceFill(['permissions_restricted' => true])->save();
DB::table('organization_permission')->insert(Permission::query()->whereIn('name', ['Device.view', 'Dashboard.view', 'User.view-any'])
    ->pluck('id')->map(fn (int $id): array => ['organization_id' => $vault->getKey(), 'permission_id' => $id])->all());
$zenith = Organization::query()->where('slug', 'zenith-depot')->firstOrFail();

$expect($guest->send('members.guest', 'GET', $organizationPath($acme, 'members')), 401, 'the members for a guest');
$expect($guest->send('roles.guest', 'GET', $organizationPath($acme, 'roles')), 401, 'the roles for a guest');
$expect($guest->send('role-permissions.guest', 'GET', $organizationPath($acme, 'role-permissions')), 401, 'the role permissions for a guest');

$session = $browser();
$session->signIn('members.login.admin', $admin->email);
foreach ([
    'members' => '', 'members.search' => '?search=Vik', 'members.search.email' => '?search=twostep@', 'members.search.case' => '?search=vik',
    'members.search.like' => '?search='.rawurlencode('_'), 'members.search.blank' => '?search=%20%20',
    'members.page-2' => '?per_page=1&page=2', 'members.page-beyond' => '?per_page=2&page=9',
    'members.page.text' => '?page=two', 'members.page.zero' => '?page=0&per_page=2', 'members.page.padded' => '?page=%202%20&per_page=2',
    'members.per-page.text' => '?per_page=many', 'members.per-page.zero' => '?per_page=0', 'members.per-page.large' => '?per_page=500',
    'members.per-page.fraction' => '?per_page=2.7', 'members.per-page.prefix' => '?per_page=2abc', 'members.per-page.empty' => '?per_page=',
    'members.carried' => '?sort=name&search=e&per_page=1&tags[]=a&tags[]=b%20c&empty=&page=2',
] as $name => $query) {
    $expect($session->send($name, 'GET', $organizationPath($acme, 'members').$query), 200, "the members ({$name})");
}
$expect($session->send('members.moderator', 'GET', $organizationPath($harbour, 'members')), 200, 'the members for a moderator');
$expect($session->send('members.other', 'GET', $organizationPath($beacon, 'members')), 403, 'the members of another organization');
$expect($session->send('members.unknown', 'GET', $organizationPath((string) Str::uuid(), 'members')), 404, 'the members of an unknown organization');
$expect($session->send('members.not-a-uuid', 'GET', $organizationPath('acme-manufacturing', 'members')), 404, 'the members by slug');
$expect($session->send('roles', 'GET', $organizationPath($acme, 'roles')), 200, 'the roles');
$session->send('roles.moderator', 'GET', $organizationPath($harbour, 'roles'));
$expect($session->send('roles.other', 'GET', $organizationPath($beacon, 'roles')), 403, 'the roles of another organization');
$expect($session->send('roles.unknown', 'GET', $organizationPath((string) Str::uuid(), 'roles')), 404, 'the roles of an unknown organization');
$expect($session->send('role-permissions', 'GET', $organizationPath($acme, 'role-permissions')), 200, 'the role permissions');
$session->send('role-permissions.moderator', 'GET', $organizationPath($harbour, 'role-permissions'));
$expect($session->send('role-permissions.other', 'GET', $organizationPath($beacon, 'role-permissions')), 403, 'the role permissions of another organization');
$expect($session->send('role-permissions.unknown', 'GET', $organizationPath((string) Str::uuid(), 'role-permissions')), 404, 'the role permissions of an unknown organization');

// A member, and a moderator with a direct grant.
$session = $browser();
$session->signIn('members.login.viewer', $viewer->email);
$session->send('members.member', 'GET', $organizationPath($acme, 'members'));
$session->send('roles.member', 'GET', $organizationPath($acme, 'roles'));
$session->send('role-permissions.member', 'GET', $organizationPath($acme, 'role-permissions'));
$session->send('members.direct', 'GET', $organizationPath($beacon, 'members'));
$session->send('roles.direct', 'GET', $organizationPath($beacon, 'roles'));
$session = $browser();
$session->signIn('members.login.nobody', $nobody->email);
$expect($session->send('members.no-role', 'GET', $organizationPath($harbour, 'members')), 403, 'the members for someone with no role');
$expect($session->send('roles.no-role', 'GET', $organizationPath($harbour, 'roles')), 403, 'the roles for someone with no role');
$expect($session->send('role-permissions.no-role', 'GET', $organizationPath($harbour, 'role-permissions')), 403, 'the role permissions for someone with no role');

// The platform: a crowd a page at a time, and a narrowed ceiling.
$codesUsed();
$session = $browser();
$expect($session->signIn('members.login.manager', $manager->email), 202, 'the manager signs in');
$expect($session->send('members.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach ([1, 2, 7, 8, 9, 12, 13, 14, 20] as $page) {
    $expect($session->send("members.crowd.{$page}", 'GET', $organizationPath($zenith, 'members')."?per_page=1&page={$page}"), 200, "the crowd's page {$page}");
}
$expect($session->send('members.crowd.short', 'GET', $organizationPath($zenith, 'members').'?per_page=2&page=4'), 200, 'the crowd ten pages long');
$expect($session->send('roles.manager', 'GET', $organizationPath($vault, 'roles')), 200, 'the roles for the platform');
$expect($session->send('role-permissions.manager', 'GET', $organizationPath($vault, 'role-permissions')), 200, 'a narrowed ceiling for the platform');
$expect($session->send('members.manager', 'GET', $organizationPath($vault, 'members')), 200, 'the members for the platform');

// Back as they were, but for the crowd, which stays in Zenith Depot so the Go tests read the same ids.
DB::table('organization_permission')->where('organization_id', $vault->getKey())->delete();
$vault->forceFill(['permissions_restricted' => false])->save();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $manager->getKey()])->delete();

/* ------------------------------------- changing and removing an organization's members */

// Asha changes Tess's roles and removes her; Vik, given a People Lead role in Acme for
// the while, may change people but holds no device management, so he may not hand it
// out. Tess has an agent connection in Acme and one in Harbour Shop: only Acme's ends.
// Everything is put back afterwards, Tess's membership included.
$memberPath = static fn (Organization|string $organization, int|string $member): string => '/api/v1/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/members/'.$member;
$roleId = static fn (Organization $organization, string $name): int => (int) DB::table('roles')->where('organization_id', $organization->getKey())->where('name', $name)->value('id');
$peopleLead = Role::query()->create(['organization_id' => $acme->getKey(), 'name' => 'custom-people-lead', 'display_name' => 'People Lead', 'is_default' => false, 'guard_name' => 'web']);
$peopleLead->syncPermissions(['Organization.view', 'Device.view', 'User.view-any', 'User.create', 'User.update', 'User.delete', 'Role.view-any']);
DB::table('model_has_roles')->insert(['role_id' => $peopleLead->getKey(), 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $acme->getKey()]);
$memberAgents = [];
foreach (['m' => $acme, 'o' => $harbour] as $token => $where) {
    $memberAgents[] = $client = (string) Str::uuid();
    DB::table('oauth_clients')->insert(['id' => $client, 'name' => 'Member agent', 'redirect_uris' => '[]', 'grant_types' => '[]', 'revoked' => false, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('agent_connections')->insert(['uuid' => (string) Str::uuid(), 'user_id' => $twoStep->getKey(), 'organization_id' => $where->getKey(), 'oauth_client_id' => $client,
        'access_level' => 'read', 'expires_at' => '2099-01-01 00:00:00', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('oauth_access_tokens')->insert(['id' => str_repeat($token, 80), 'user_id' => $twoStep->getKey(), 'client_id' => $client, 'revoked' => false, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
    DB::table('oauth_refresh_tokens')->insert(['id' => str_repeat(strtoupper($token), 80), 'access_token_id' => str_repeat($token, 80), 'revoked' => false]);
}
app(PermissionRegistrar::class)->forgetCachedPermissions();
$memberEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties, 'changes', attribute_changes) order by id), '[]') from public.activity_log where event like 'organization.member.%'),
        'memberships', (select json_agg(json_build_object('person', u.email, 'organization', o.slug) order by u.email, o.slug)
            from public.organization_user m join public.users u on u.id = m.user_id join public.organizations o on o.id = m.organization_id
            where u.email in ('twostep@example.test', 'viewer@example.test')),
        'roles', (select json_agg(json_build_object('person', u.email, 'organization', o.slug, 'role', r.name) order by u.email, o.slug, r.name)
            from public.model_has_roles a join public.users u on u.id = a.model_id join public.roles r on r.id = a.role_id join public.organizations o on o.id = a.organization_id
            where u.email in ('twostep@example.test', 'viewer@example.test')),
        'agents', (select json_agg(json_build_object('organization', (select slug from public.organizations where id = organization_id), 'revoked', revoked_at is not null,
            'reason', revoked_reason, 'by', (select email from public.users where id = revoked_by_user_id)) order by organization_id) from public.agent_connections where oauth_client_id in (select id from public.oauth_clients where name = 'Member agent')),
        'access_tokens', (select json_agg(json_build_object('token', left(id, 1), 'revoked', revoked, 'touched', updated_at > '2026-01-10 09:00:00') order by id) from public.oauth_access_tokens where id in (repeat('m', 80), repeat('o', 80))),
        'refresh_tokens', (select json_agg(json_build_object('token', left(id, 1), 'revoked', revoked) order by id) from public.oauth_refresh_tokens where id in (repeat('M', 80), repeat('O', 80)))
    )::text as effects
    SQL;
$keepMemberEffects = static function (string $name) use (&$examples, $memberEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $memberEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($memberEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$memberRole = $roleId($acme, 'member');
$moderatorRole = $roleId($acme, 'moderator');
$adminRole = $roleId($acme, 'organization-admin');

$expect($guest->send('member.update.guest', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$memberRole]]), 401, 'a role change by a guest');
$expect($guest->send('member.destroy.guest', 'DELETE', $memberPath($acme, $twoStep->getKey())), 401, 'a removal by a guest');

$session = $browser();
$session->signIn('member.login.admin', $admin->email);
foreach ([
    'empty' => [], 'text' => ['role_ids' => 'all'], 'none' => ['role_ids' => []], 'word' => ['role_ids' => ['member']],
    'fraction' => ['role_ids' => [1.5]], 'twice' => ['role_ids' => [$memberRole, $memberRole]], 'null' => ['role_ids' => null],
    'mixed' => ['role_ids' => [$memberRole, 'x', $memberRole]],
] as $case => $body) {
    $expect($session->send("member.update.check.{$case}", 'PUT', $memberPath($acme, $twoStep->getKey()), $body), 422, "a role change with {$case}");
}
// Keys are not looked at: a map of role ids is a list of them.
$expect($session->send('member.update.keyed', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => ['first' => $memberRole]]), 200, 'role ids by key');
$expect($session->send('member.update.unknown-person', 'PUT', $memberPath($acme, 999999), ['role_ids' => [$memberRole]]), 404, 'a role change for nobody');
$expect($session->send('member.update.not-a-number', 'PUT', $memberPath($acme, 'tess'), ['role_ids' => [$memberRole]]), 404, 'a role change by name');
$expect($session->send('member.update.unknown-organization', 'PUT', $memberPath((string) Str::uuid(), $twoStep->getKey()), ['role_ids' => [$memberRole]]), 404, 'a role change in an unknown organization');
$expect($session->send('member.update.unknown-person.invalid', 'PUT', $memberPath($acme, 999999), []), 404, 'an invalid role change for nobody');
$expect($session->send('member.update.outsider', 'PUT', $memberPath($acme, $nobody->getKey()), ['role_ids' => [$memberRole]]), 404, 'a role change for someone outside');
$expect($session->send('member.update.foreign-role', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$roleId($harbour, 'member')]]), 422, 'a role of another organization');
$expect($session->send('member.update.missing-role', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$memberRole, 999999]]), 422, 'a role nobody has');
$expect($session->send('member.update.other', 'PUT', $memberPath($beacon, $viewer->getKey()), ['role_ids' => [$roleId($beacon, 'member')]]), 403, 'a role change in another organization');
$expect($session->send('member.update', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$moderatorRole, (string) $memberRole]]), 200, 'a role change');
$expect($session->send('member.update.same', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$memberRole, $moderatorRole]]), 200, 'the same roles again');
$expect($session->send('member.update.last-admin', 'PUT', $memberPath($acme, $admin->getKey()), ['role_ids' => [$memberRole]]), 422, 'the last administrator demoted');
$expect($session->send('member.update.self', 'PUT', $memberPath($acme, $admin->getKey()), ['role_ids' => [$adminRole, $memberRole]]), 200, 'the administrator keeps the role');
$keepMemberEffects('member.update.effects');

// Vik: a member everywhere in Acme but for the People Lead role.
$lead = $browser();
$lead->signIn('member.login.lead', $viewer->email);
$expect($lead->send('member.update.lead.escalate', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$adminRole]]), 422, 'a lead handing out administration');
$expect($lead->send('member.update.lead.above', 'PUT', $memberPath($acme, $admin->getKey()), ['role_ids' => [$memberRole]]), 422, 'a lead changing the administrator');
$expect($lead->send('member.destroy.lead.above', 'DELETE', $memberPath($acme, $admin->getKey())), 422, 'a lead removing the administrator');
$expect($lead->send('member.update.lead', 'PUT', $memberPath($acme, $viewer->getKey()), ['role_ids' => [$memberRole, $peopleLead->getKey()]]), 200, 'a lead keeping their own roles');
$lead->send('member.update.lead.moderator', 'PUT', $memberPath($acme, $twoStep->getKey()), ['role_ids' => [$memberRole]]);
$session2 = $browser();
$session2->signIn('member.login.nobody', $nobody->email);
$expect($session2->send('member.update.no-role', 'PUT', $memberPath($harbour, $admin->getKey()), ['role_ids' => [$roleId($harbour, 'member')]]), 403, 'a role change by someone with no role');
$expect($session2->send('member.update.no-role.invalid', 'PUT', $memberPath($harbour, $admin->getKey()), ['role_ids' => 'x']), 422, 'an invalid role change by someone with no role');
$expect($session2->send('member.destroy.no-role', 'DELETE', $memberPath($harbour, $admin->getKey())), 403, 'a removal by someone with no role');

// Removal: Tess goes, her Acme agent connection ends, and she cannot go twice.
$expect($session->send('member.destroy.last-admin', 'DELETE', $memberPath($acme, $admin->getKey())), 422, 'the last administrator removed');
$expect($session->send('member.destroy.outsider', 'DELETE', $memberPath($acme, $nobody->getKey())), 404, 'someone outside removed');
$expect($session->send('member.destroy.unknown-person', 'DELETE', $memberPath($acme, 999999)), 404, 'nobody removed');
$expect($session->send('member.destroy.other', 'DELETE', $memberPath($beacon, $viewer->getKey())), 403, 'a removal in another organization');
$expect($session->send('member.destroy', 'DELETE', $memberPath($acme, $twoStep->getKey())), 204, 'a removal');
$expect($session->send('member.destroy.again', 'DELETE', $memberPath($acme, $twoStep->getKey())), 404, 'a removal twice');
$keepMemberEffects('member.destroy.effects');

// The platform changes a member of an organization Mona does not belong to.
$codesUsed();
$platform = $browser();
$expect($platform->signIn('member.login.manager', $manager->email), 202, 'the manager signs in');
$expect($platform->send('member.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($platform->send('member.update.manager', 'PUT', $memberPath($beacon, $viewer->getKey()), ['role_ids' => [$roleId($beacon, 'member')]]), 200, 'a role change by the platform');
$keepMemberEffects('member.manager.effects');

// Back as they were.
$twoStep->organizations()->attach($acme->getKey());
DB::table('model_has_roles')->where('model_type', $twoStep->getMorphClass())->whereIn('model_id', [$twoStep->getKey(), $viewer->getKey(), $admin->getKey()])
    ->whereIn('organization_id', [$acme->getKey(), $beacon->getKey()])->delete();
DB::table('model_has_roles')->insert([
    ['role_id' => $adminRole, 'model_type' => $admin->getMorphClass(), 'model_id' => $admin->getKey(), 'organization_id' => $acme->getKey()],
    ['role_id' => $memberRole, 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $acme->getKey()],
    ['role_id' => $roleId($beacon, 'moderator'), 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $beacon->getKey()],
    ['role_id' => $memberRole, 'model_type' => $twoStep->getMorphClass(), 'model_id' => $twoStep->getKey(), 'organization_id' => $acme->getKey()],
]);
$peopleLead->delete();
DB::table('agent_connections')->whereIn('oauth_client_id', $memberAgents)->delete();
DB::table('oauth_refresh_tokens')->whereIn('id', [str_repeat('M', 80), str_repeat('O', 80)])->delete();
DB::table('oauth_access_tokens')->whereIn('id', [str_repeat('m', 80), str_repeat('o', 80)])->delete();
DB::table('oauth_clients')->whereIn('id', $memberAgents)->delete();
DB::table('activity_log')->where('event', 'like', 'organization.member.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $manager->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ------------------------------------------ creating, editing and deleting roles */

// Asha makes a role, renames it and deletes it once nobody holds it and no open
// invitation offers it; Vik, a Role Lead in Acme for the while, may make roles only of
// what he holds. Roles made here are gone afterwards. A new role's key is random, so
// the Go tests check its shape.
$rolePath = static fn (Organization|string $organization, int|string|null $role = null): string => '/api/v1/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/roles'.($role === null ? '' : '/'.$role);
$roleLead = Role::query()->create(['organization_id' => $acme->getKey(), 'name' => 'custom-role-lead', 'display_name' => 'Role Lead', 'is_default' => false, 'guard_name' => 'web']);
$roleLead->syncPermissions(['Organization.view', 'Device.view', 'Role.view-any', 'Role.create', 'Role.update', 'Role.delete']);
DB::table('model_has_roles')->insert(['role_id' => $roleLead->getKey(), 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $acme->getKey()]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$roleEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties, 'changes', attribute_changes) order by id), '[]') from public.activity_log where event like 'organization.role.%'),
        'roles', (select json_agg(json_build_object('organization', o.slug, 'display_name', r.display_name, 'custom', r.name like 'custom-%', 'default', r.is_default,
            'guard', r.guard_name, 'permissions', (select coalesce(json_agg(p.name order by p.name), '[]') from public.role_has_permissions g join public.permissions p on p.id = g.permission_id where g.role_id = r.id))
            order by o.slug, r.display_name) from public.roles r join public.organizations o on o.id = r.organization_id where o.slug in ('acme-manufacturing', 'beacon-labs'))
    )::text as effects
    SQL;
$keepRoleEffects = static function (string $name) use (&$examples, $roleEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $roleEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($roleEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

$expect($guest->send('role.store.guest', 'POST', $rolePath($acme), ['display_name' => 'Viewers', 'permission_names' => []]), 401, 'a role made by a guest');
$expect($guest->send('role.update.guest', 'PATCH', $rolePath($acme, $memberRole), ['display_name' => 'Member', 'permission_names' => []]), 401, 'a role changed by a guest');
$expect($guest->send('role.destroy.guest', 'DELETE', $rolePath($acme, $memberRole)), 401, 'a role deleted by a guest');

$session = $browser();
$session->signIn('role.login.admin', $admin->email);
foreach ([
    'empty' => [], 'types' => ['display_name' => 7, 'permission_names' => 'Device.view'], 'blank' => ['display_name' => '  ', 'permission_names' => null],
    'long' => ['display_name' => str_repeat('r', 256), 'permission_names' => [5, str_repeat('p', 256), '', ['Device.view']]],
] as $case => $body) {
    $expect($session->send("role.store.check.{$case}", 'POST', $rolePath($acme), $body), 422, "a role with {$case}");
}
$expect($session->send('role.store.unknown-permission', 'POST', $rolePath($acme), ['display_name' => 'Odd', 'permission_names' => ['Device.view', 'Device.fly']]), 422, 'a permission nobody has');
$expect($session->send('role.store.platform-permission', 'POST', $rolePath($acme), ['display_name' => 'Odd', 'permission_names' => ['PlatformAdministration.access']]), 422, 'a platform permission');
$expect($session->send('role.store.taken', 'POST', $rolePath($acme), ['display_name' => ' Member ', 'permission_names' => []]), 422, 'a name another role has');
$expect($session->send('role.store', 'POST', $rolePath($acme), ['display_name' => '  Viewers  ', 'permission_names' => ['Organization.view', 'Device.view', 'Device.view']]), 201, 'a role');
$viewers = (int) DB::table('roles')->where('organization_id', $acme->getKey())->where('display_name', 'Viewers')->value('id');
$expect($session->send('role.store.none', 'POST', $rolePath($acme), ['display_name' => 'Nothing', 'permission_names' => []]), 201, 'a role with no permissions');
$nothing = (int) DB::table('roles')->where('organization_id', $acme->getKey())->where('display_name', 'Nothing')->value('id');
$expect($session->send('role.store.other', 'POST', $rolePath($beacon), ['display_name' => 'Viewers', 'permission_names' => []]), 403, 'a role in another organization');
$expect($session->send('role.store.unknown', 'POST', $rolePath((string) Str::uuid()), ['display_name' => 'Viewers', 'permission_names' => []]), 404, 'a role in an unknown organization');
$expect($session->send('role.update', 'PATCH', $rolePath($acme, $viewers), ['display_name' => 'Watchers', 'permission_names' => ['Device.view', 'Dashboard.view']]), 200, 'a role changed');
$expect($session->send('role.update.same', 'PATCH', $rolePath($acme, $viewers), ['display_name' => 'Watchers', 'permission_names' => ['Dashboard.view', 'Device.view']]), 200, 'a role changed to what it was');
$expect($session->send('role.update.taken', 'PATCH', $rolePath($acme, $viewers), ['display_name' => 'Moderator', 'permission_names' => []]), 422, 'a role renamed to a name in use');
$expect($session->send('role.update.check', 'PATCH', $rolePath($acme, $viewers), ['display_name' => '']), 422, 'a role changed with nothing');
$expect($session->send('role.update.administrator', 'PATCH', $rolePath($acme, $adminRole), ['display_name' => 'Organization Admin', 'permission_names' => ['Device.view']]), 422, 'the administrator role narrowed');
$expect($session->send('role.update.foreign', 'PATCH', $rolePath($acme, $roleId($harbour, 'member')), ['display_name' => 'Member', 'permission_names' => []]), 404, 'a role of another organization');
$expect($session->send('role.update.unknown-role', 'PATCH', $rolePath($acme, 999999), ['display_name' => 'Gone', 'permission_names' => []]), 404, 'a role nobody has');
$expect($session->send('role.update.not-a-number', 'PATCH', $rolePath($acme, 'viewers'), ['display_name' => 'Gone', 'permission_names' => []]), 404, 'a role by name');
$expect($session->send('role.update.other', 'PATCH', $rolePath($beacon, $roleId($beacon, 'member')), ['display_name' => 'Member', 'permission_names' => []]), 403, 'a role changed in another organization');
$expect($session->send('role.destroy.default', 'DELETE', $rolePath($acme, $memberRole)), 422, 'a default role deleted');
DB::table('model_has_roles')->insert(['role_id' => $viewers, 'model_type' => $twoStep->getMorphClass(), 'model_id' => $twoStep->getKey(), 'organization_id' => $acme->getKey()]);
$expect($session->send('role.destroy.held', 'DELETE', $rolePath($acme, $viewers)), 422, 'a role someone holds deleted');
DB::table('model_has_roles')->where('role_id', $viewers)->delete();
$invitation = DB::table('organization_invitations')->insertGetId(['uuid' => (string) Str::uuid(), 'organization_id' => $acme->getKey(), 'email' => 'invited@example.test',
    'role_ids' => json_encode([$memberRole, $viewers]), 'token_hash' => hash('sha256', 'role-invitation'), 'invited_by_user_id' => $admin->getKey(),
    'expires_at' => '2099-01-01 00:00:00', 'grants_super_admin' => false, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
$expect($session->send('role.destroy.invited', 'DELETE', $rolePath($acme, $viewers)), 422, 'a role an open invitation offers deleted');
DB::table('organization_invitations')->where('id', $invitation)->update(['revoked_at' => LONG_AGO]);
$expect($session->send('role.destroy', 'DELETE', $rolePath($acme, $viewers)), 204, 'a role deleted');
$expect($session->send('role.destroy.again', 'DELETE', $rolePath($acme, $viewers)), 404, 'a role deleted twice');
$expect($session->send('role.destroy.foreign', 'DELETE', $rolePath($acme, $roleId($harbour, 'member'))), 404, 'a role of another organization deleted');
$keepRoleEffects('role.admin.effects');

// Vik: roles of what he holds, and nothing above him.
$lead = $browser();
$lead->signIn('role.login.lead', $viewer->email);
$expect($lead->send('role.store.lead.escalate', 'POST', $rolePath($acme), ['display_name' => 'Operators', 'permission_names' => ['Device.view', 'Device.manage']]), 422, 'a lead making a role above them');
$expect($lead->send('role.store.lead', 'POST', $rolePath($acme), ['display_name' => 'Lookers', 'permission_names' => ['Device.view']]), 201, 'a lead making a role');
$lookers = (int) DB::table('roles')->where('organization_id', $acme->getKey())->where('display_name', 'Lookers')->value('id');
$expect($lead->send('role.update.lead.above', 'PATCH', $rolePath($acme, $moderatorRole), ['display_name' => 'Moderator', 'permission_names' => ['Device.view']]), 422, 'a lead changing a role above them');
$expect($lead->send('role.update.lead.escalate', 'PATCH', $rolePath($acme, $lookers), ['display_name' => 'Lookers', 'permission_names' => ['Device.view', 'Device.manage']]), 422, 'a lead raising a role');
$expect($lead->send('role.destroy.lead.above', 'DELETE', $rolePath($acme, $moderatorRole)), 422, 'a lead deleting a default role');
$expect($lead->send('role.destroy.lead.empty', 'DELETE', $rolePath($acme, $nothing)), 204, 'a lead deleting a role of nothing');
$expect($lead->send('role.destroy.lead', 'DELETE', $rolePath($acme, $lookers)), 204, 'a lead deleting their role');
$nobodyBrowser = $browser();
$nobodyBrowser->signIn('role.login.nobody', $nobody->email);
$expect($nobodyBrowser->send('role.store.no-role', 'POST', $rolePath($harbour), ['display_name' => 'Mine', 'permission_names' => []]), 403, 'a role made by someone with no role');
$expect($nobodyBrowser->send('role.store.no-role.invalid', 'POST', $rolePath($harbour), []), 422, 'an invalid role by someone with no role');
$expect($nobodyBrowser->send('role.destroy.no-role', 'DELETE', $rolePath($harbour, $roleId($harbour, 'member'))), 403, 'a role deleted by someone with no role');

// The platform, in an organization Mona does not belong to.
$codesUsed();
$platform = $browser();
$expect($platform->signIn('role.login.manager', $manager->email), 202, 'the manager signs in');
$expect($platform->send('role.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($platform->send('role.store.manager', 'POST', $rolePath($beacon), ['display_name' => 'Auditors', 'permission_names' => ['Device.manage', 'Organization.view']]), 201, 'a role made by the platform');
$auditors = (int) DB::table('roles')->where('organization_id', $beacon->getKey())->where('display_name', 'Auditors')->value('id');
$expect($platform->send('role.update.manager', 'PATCH', $rolePath($beacon, $auditors), ['display_name' => 'Auditors', 'permission_names' => ['Organization.view']]), 200, 'a role changed by the platform');
$expect($platform->send('role.destroy.manager', 'DELETE', $rolePath($beacon, $auditors)), 204, 'a role deleted by the platform');
$keepRoleEffects('role.effects');

// Back as they were.
$roleLead->delete();
DB::table('organization_invitations')->where('id', $invitation)->delete();
DB::table('activity_log')->where('event', 'like', 'organization.role.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $manager->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* --------------------------------------- listing and revoking an organization's invitations */

// Acme has invitations of every kind: open ones (one from someone since deleted, one
// offering a role since deleted), an expired one, an accepted and a revoked one; Beacon
// and Harbour have one each, and there is a super-administrator invitation. They stay
// in the template, as they are now, for the Go tests. Vik, an Inviter in Acme for the
// while, may revoke only what he could have sent.
$invitationPath = static fn (Organization|string $organization, ?string $invitation = null): string => '/api/v1/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/invitations'.($invitation === null ? '' : '/'.$invitation);
$gone = $person('Gail Gone', 'gone@example.test');
$invite = static function (int $n, ?Organization $organization, string $email, array $roles, ?User $by, string $created, string $expires = FAR_AHEAD, array $more = []): string {
    $uuid = sprintf('0b0e0000-0000-4000-8000-%012d', $n);
    DB::table('organization_invitations')->insert(['uuid' => $uuid, 'organization_id' => $organization?->getKey(), 'email' => $email, 'role_ids' => json_encode($roles),
        'token_hash' => hash('sha256', 'invitation-'.$n), 'invited_by_user_id' => $by?->getKey(), 'expires_at' => $expires, 'grants_super_admin' => $organization === null,
        'created_at' => $created, 'updated_at' => $created, ...$more]);

    return $uuid;
};
$beaconModerator = $roleId($beacon, 'moderator');
$beaconAdmin = $roleId($beacon, 'organization-admin');
$ann = $invite(1, $acme, 'ann@example.test', [$memberRole], $admin, '2026-01-11 09:00:00');
$ben = $invite(2, $acme, 'ben@example.test', [$moderatorRole, $memberRole], $admin, '2026-01-12 09:00:00');
$cat = $invite(3, $acme, 'cat@example.test', [$adminRole], $gone, '2026-01-13 09:00:00');
$dan = $invite(4, $acme, 'dan@example.test', [$memberRole, 999999], $admin, '2026-01-13 09:00:00');
$eve = $invite(5, $acme, 'eve@example.test', [$memberRole], $admin, '2026-01-09 09:00:00', '2026-01-10 09:00:00');
$fay = $invite(6, $acme, 'fay@example.test', [$memberRole], $admin, '2026-01-08 09:00:00', FAR_AHEAD, ['accepted_at' => '2026-01-09 09:00:00']);
$gus = $invite(7, $acme, 'gus@example.test', [$memberRole], $admin, '2026-01-07 09:00:00', FAR_AHEAD, ['revoked_at' => '2026-01-09 09:00:00']);
$hal = $invite(8, $beacon, 'hal@example.test', [$beaconModerator], $admin, '2026-01-11 09:00:00');
$ivy = $invite(9, $beacon, 'ivy@example.test', [$beaconAdmin], $admin, '2026-01-12 09:00:00');
$jon = $invite(10, $harbour, 'jon@example.test', [$roleId($harbour, 'member')], $admin, '2026-01-11 09:00:00');
$kim = $invite(11, null, 'kim@example.test', [], $admin, '2026-01-11 09:00:00');
$gone->delete();
$inviter = Role::query()->create(['organization_id' => $acme->getKey(), 'name' => 'custom-inviter', 'display_name' => 'Inviter', 'is_default' => false, 'guard_name' => 'web']);
$inviter->syncPermissions(['Organization.view', 'Device.view', 'User.view-any', 'User.create']);
DB::table('model_has_roles')->insert(['role_id' => $inviter->getKey(), 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $acme->getKey()]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$invitationEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_uuid', subject_uuid, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties, 'changes', attribute_changes) order by id), '[]') from public.activity_log where event like 'organization.invitation.%'),
        'invitations', (select json_agg(json_build_object('email', email, 'revoked', revoked_at is not null, 'touched', updated_at > created_at) order by email)
            from public.organization_invitations where email like '%@example.test' and uuid::text like '0b0e0000-%')
    )::text as effects
    SQL;
$keepInvitationEffects = static function (string $name) use (&$examples, $invitationEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $invitationEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($invitationEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

$expect($guest->send('invitation.index.guest', 'GET', $invitationPath($acme)), 401, 'invitations listed by a guest');
$expect($guest->send('invitation.destroy.guest', 'DELETE', $invitationPath($acme, $ann)), 401, 'an invitation revoked by a guest');

$session = $browser();
$session->signIn('invitation.login.admin', $admin->email);
$expect($session->send('invitation.index', 'GET', $invitationPath($acme)), 200, 'open invitations');
$expect($session->send('invitation.index.expired', 'GET', $invitationPath($acme).'?status=expired'), 200, 'expired invitations');
$expect($session->send('invitation.index.pending', 'GET', $invitationPath($acme).'?status=pending&per_page=2&page=2'), 200, 'a page of open invitations');
$expect($session->send('invitation.index.per-page', 'GET', $invitationPath($acme).'?per_page=&search=x'), 200, 'invitations with an empty page size');
foreach (['bogus' => '?status=accepted', 'empty' => '?status=', 'list' => '?status[]=pending'] as $case => $query) {
    $expect($session->send("invitation.index.check.{$case}", 'GET', $invitationPath($acme).$query), 422, "invitations of a {$case} status");
}
$expect($session->send('invitation.index.other', 'GET', $invitationPath($beacon)), 403, 'invitations of another organization');
$expect($session->send('invitation.index.other.invalid', 'GET', $invitationPath($beacon).'?status=accepted'), 403, 'invalid invitations of another organization');
$expect($session->send('invitation.index.unknown', 'GET', $invitationPath((string) Str::uuid())), 404, 'invitations of an unknown organization');
$expect($session->send('invitation.destroy.unknown', 'DELETE', $invitationPath($acme, (string) Str::uuid())), 404, 'an unknown invitation revoked');
$expect($session->send('invitation.destroy.not-a-uuid', 'DELETE', $invitationPath($acme, 'ann')), 404, 'an invitation by name revoked');
$expect($session->send('invitation.destroy.foreign', 'DELETE', $invitationPath($acme, $jon)), 404, 'another organization\'s invitation revoked');
$expect($session->send('invitation.destroy.super', 'DELETE', $invitationPath($acme, $kim)), 404, 'a super-administrator invitation revoked');
$expect($session->send('invitation.destroy.other', 'DELETE', $invitationPath($harbour, $jon)), 403, 'an invitation revoked in another organization');
$expect($session->send('invitation.destroy.expired', 'DELETE', $invitationPath($acme, $eve)), 422, 'an expired invitation revoked');
$expect($session->send('invitation.destroy.accepted', 'DELETE', $invitationPath($acme, $fay)), 422, 'an accepted invitation revoked');
$expect($session->send('invitation.destroy.revoked', 'DELETE', $invitationPath($acme, $gus)), 422, 'a revoked invitation revoked');
$expect($session->send('invitation.destroy', 'DELETE', $invitationPath($acme, $dan)), 204, 'an invitation revoked');
$expect($session->send('invitation.destroy.again', 'DELETE', $invitationPath($acme, $dan)), 422, 'an invitation revoked twice');
$keepInvitationEffects('invitation.admin.effects');

$lead = $browser();
$lead->signIn('invitation.login.lead', $viewer->email);
$expect($lead->send('invitation.index.lead', 'GET', $invitationPath($acme)), 200, 'open invitations an inviter sees');
$expect($lead->send('invitation.index.lead.moderator', 'GET', $invitationPath($beacon)), 200, 'open invitations a moderator sees');
$expect($lead->send('invitation.destroy.lead.above', 'DELETE', $invitationPath($acme, $cat)), 422, 'an inviter revoking an invitation above them');
$expect($lead->send('invitation.destroy.lead.moderator', 'DELETE', $invitationPath($beacon, $hal)), 403, 'a moderator revoking an invitation');
$expect($lead->send('invitation.destroy.lead', 'DELETE', $invitationPath($acme, $ann)), 204, 'an inviter revoking an invitation');
$nobodyBrowser = $browser();
$nobodyBrowser->signIn('invitation.login.nobody', $nobody->email);
$expect($nobodyBrowser->send('invitation.index.no-role', 'GET', $invitationPath($harbour)), 403, 'invitations listed by someone with no role');
$expect($nobodyBrowser->send('invitation.destroy.no-role', 'DELETE', $invitationPath($harbour, $jon)), 403, 'an invitation revoked by someone with no role');

$codesUsed();
$platform = $browser();
$expect($platform->signIn('invitation.login.manager', $manager->email), 202, 'the manager signs in');
$expect($platform->send('invitation.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($platform->send('invitation.index.manager', 'GET', $invitationPath($beacon)), 200, 'invitations the platform sees');
$expect($platform->send('invitation.destroy.manager', 'DELETE', $invitationPath($beacon, $ivy)), 204, 'an invitation the platform revokes');
$keepInvitationEffects('invitation.effects');

// Back as they were, the invitations kept.
DB::table('organization_invitations')->whereIn('uuid', [$ann, $dan, $ivy])->update(['revoked_at' => null, 'updated_at' => DB::raw('created_at')]);
$inviter->delete();
DB::table('activity_log')->where('event', 'like', 'organization.invitation.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $manager->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ----------------------------------------- sending and resending an organization's invitations */

// Asha invites people, Vik as an Inviter in Acme may offer only what he holds, and Mona
// invites for the platform. The mail goes out as the request is answered; its words
// are compared by the Go tests through render-mail.php. A new invitation's UUID, its
// expiry and its token are made on the spot. Everything made here goes afterwards.
// Acme Group's brand is off here: the Go build does not write branded mail yet and
// refuses it by name (its own test), so the answers here are for the plain mail.
DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', 'branding')->update(['value' => 0]);
$inviter = Role::query()->create(['organization_id' => $acme->getKey(), 'name' => 'custom-inviter', 'display_name' => 'Inviter', 'is_default' => false, 'guard_name' => 'web']);
$inviter->syncPermissions(['Organization.view', 'Device.view', 'User.view-any', 'User.create']);
DB::table('model_has_roles')->insert(['role_id' => $inviter->getKey(), 'model_type' => $viewer->getMorphClass(), 'model_id' => $viewer->getKey(), 'organization_id' => $acme->getKey()]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$tessInvited = $invite(12, $acme, 'twostep@example.test', [$memberRole], $admin, '2026-01-10 09:00:00');
$invitationsBefore = (int) DB::table('organization_invitations')->max('id');
$sentEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties, 'changes', attribute_changes) order by id), '[]') from public.activity_log where event like 'organization.invitation.%'),
        'invitations', (select json_agg(json_build_object('email', invitation.email, 'organization', o.slug, 'roles', invitation.role_ids, 'revoked', invitation.revoked_at is not null,
            'open', invitation.expires_at > now() + interval '6 days', 'by', (select email from public.users where id = invitation.invited_by_user_id),
            'kept', invitation.uuid::text like '0b0e0000-%', 'new_token', case when invitation.uuid::text like '0b0e0000-%'
                then invitation.token_hash <> encode(sha256(('invitation-' || (right(invitation.uuid::text, 12))::int)::bytea), 'hex') end)
            order by o.slug, invitation.email, invitation.id)
            from public.organization_invitations invitation join public.organizations o on o.id = invitation.organization_id
            where invitation.uuid::text not like '0b0e0000-%' or invitation.updated_at > invitation.created_at or invitation.email = 'eve@example.test')
    )::text as effects
    SQL;
$keepSentEffects = static function (string $name) use (&$examples, $sentEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sentEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($sentEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$made = static function (string $name) use (&$examples): void {
    $examples[$name]['moments'] = ['data.expires_at'];
    $examples[$name]['generated'] = ['data.uuid'];
};
$resendPath = static fn (Organization|string $organization, string $invitation): string => '/api/v1/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/invitations/'.$invitation.'/resend';

$expect($guest->send('invitation.store.guest', 'POST', $invitationPath($acme), ['email' => 'new@example.test', 'role_ids' => [$memberRole]]), 401, 'an invitation sent by a guest');
$expect($guest->send('invitation.resend.guest', 'POST', $resendPath($acme, $eve)), 401, 'an invitation resent by a guest');

$session = $browser();
$session->signIn('invitation.send.login.admin', $admin->email);
foreach ([
    'empty' => [], 'types' => ['email' => ['a@example.test'], 'role_ids' => 'member'], 'invalid' => ['email' => 'not an address', 'role_ids' => []],
    'long' => ['email' => str_repeat('a', 250).'@example.test', 'role_ids' => [$memberRole, $memberRole, 'x']], 'number' => ['email' => 7, 'role_ids' => [1.5]],
] as $case => $body) {
    $expect($session->send("invitation.store.check.{$case}", 'POST', $invitationPath($acme), $body), 422, "an invitation with {$case}");
}
$expect($session->send('invitation.store.member', 'POST', $invitationPath($acme), ['email' => ' TwoStep@Example.TEST ', 'role_ids' => [$memberRole]]), 422, 'an invitation for a member');
$expect($session->send('invitation.store.foreign-role', 'POST', $invitationPath($acme), ['email' => 'new@example.test', 'role_ids' => [$roleId($harbour, 'member')]]), 422, 'an invitation with another organization\'s role');
$expect($session->send('invitation.store.missing-role', 'POST', $invitationPath($acme), ['email' => 'new@example.test', 'role_ids' => [$memberRole, 999999]]), 422, 'an invitation with a role nobody has');
$expect($session->send('invitation.store.other', 'POST', $invitationPath($beacon), ['email' => 'new@example.test', 'role_ids' => [$beaconModerator]]), 403, 'an invitation sent in another organization');
$expect($session->send('invitation.store.other.invalid', 'POST', $invitationPath($beacon), []), 422, 'an invalid invitation sent in another organization');
$expect($session->send('invitation.store.unknown', 'POST', $invitationPath((string) Str::uuid()), ['email' => 'new@example.test', 'role_ids' => [$memberRole]]), 404, 'an invitation sent in an unknown organization');
$expect($session->send('invitation.store', 'POST', $invitationPath($acme), ['email' => ' New.Person@Example.TEST ', 'role_ids' => [$moderatorRole, (string) $memberRole]]), 201, 'an invitation');
$made('invitation.store');
$expect($session->send('invitation.store.again', 'POST', $invitationPath($acme), ['email' => 'new.person@example.test', 'role_ids' => [$memberRole]]), 201, 'an invitation sent again to the same address');
$made('invitation.store.again');
$expect($session->send('invitation.resend.unknown', 'POST', $resendPath($acme, (string) Str::uuid())), 404, 'an unknown invitation resent');
$expect($session->send('invitation.resend.not-a-uuid', 'POST', $resendPath($acme, 'eve')), 404, 'an invitation by name resent');
$expect($session->send('invitation.resend.foreign', 'POST', $resendPath($acme, $jon)), 404, 'another organization\'s invitation resent');
$expect($session->send('invitation.resend.other', 'POST', $resendPath($harbour, $jon)), 403, 'an invitation resent in another organization');
$expect($session->send('invitation.resend.accepted', 'POST', $resendPath($acme, $fay)), 422, 'an accepted invitation resent');
$expect($session->send('invitation.resend.revoked', 'POST', $resendPath($acme, $gus)), 422, 'a revoked invitation resent');
$expect($session->send('invitation.resend.member', 'POST', $resendPath($acme, $tessInvited)), 422, 'an invitation for someone who joined since resent');
$expect($session->send('invitation.resend', 'POST', $resendPath($acme, $eve)), 200, 'an expired invitation resent');
$examples['invitation.resend']['moments'] = ['data.expires_at'];
$keepSentEffects('invitation.send.admin.effects');

$lead = $browser();
$lead->signIn('invitation.send.login.lead', $viewer->email);
$expect($lead->send('invitation.store.lead.above', 'POST', $invitationPath($acme), ['email' => 'boss@example.test', 'role_ids' => [$adminRole]]), 422, 'an inviter offering administration');
$expect($lead->send('invitation.resend.lead.above', 'POST', $resendPath($acme, $cat)), 422, 'an inviter resending an invitation above them');
$expect($lead->send('invitation.store.lead', 'POST', $invitationPath($acme), ['email' => 'helper@example.test', 'role_ids' => [$memberRole]]), 201, 'an inviter inviting');
$made('invitation.store.lead');
$nobodyBrowser = $browser();
$nobodyBrowser->signIn('invitation.send.login.nobody', $nobody->email);
$expect($nobodyBrowser->send('invitation.store.no-role', 'POST', $invitationPath($harbour), ['email' => 'new@example.test', 'role_ids' => [$roleId($harbour, 'member')]]), 403, 'an invitation sent by someone with no role');
$expect($nobodyBrowser->send('invitation.resend.no-role', 'POST', $resendPath($harbour, $jon)), 403, 'an invitation resent by someone with no role');

$codesUsed();
$platform = $browser();
$expect($platform->signIn('invitation.send.login.manager', $manager->email), 202, 'the manager signs in');
$expect($platform->send('invitation.send.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($platform->send('invitation.store.manager', 'POST', $invitationPath($beacon), ['email' => 'beacon.new@example.test', 'role_ids' => [$beaconAdmin]]), 201, 'an invitation the platform sends');
$made('invitation.store.manager');
$expect($platform->send('invitation.resend.manager', 'POST', $resendPath($beacon, $hal)), 200, 'an invitation the platform resends');
$examples['invitation.resend.manager']['moments'] = ['data.expires_at'];
$keepSentEffects('invitation.send.effects');

// Back as they were: the invitations made here go, the resent ones get their link and
// expiry back.
DB::table('organization_invitations')->where('id', '>', $invitationsBefore)->orWhere('uuid', $tessInvited)->delete();
foreach ([5 => '2026-01-10 09:00:00', 8 => FAR_AHEAD] as $n => $expires) {
    DB::table('organization_invitations')->where('uuid', sprintf('0b0e0000-0000-4000-8000-%012d', $n))
        ->update(['token_hash' => hash('sha256', 'invitation-'.$n), 'expires_at' => $expires, 'updated_at' => DB::raw('created_at')]);
}
$inviter->delete();
DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', 'branding')->update(['value' => 1]);
DB::table('activity_log')->where('event', 'like', 'organization.invitation.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $manager->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ------------------------------------------------- the page an invitation link opens */

// Anyone with the link sees who it is for and where it leads, while it is active. Sam
// invites a super administrator, and Vik, who has an account, is invited into Beacon;
// both go again afterwards.
$superInvited = $invite(13, null, 'new.super@example.test', [], $super, '2026-01-11 09:00:00');
$vikInvited = $invite(14, $beacon, $nobody->email, [$beaconModerator], $admin, '2026-01-11 09:00:00');
$shown = static fn (int|string $token): string => '/api/v1/invitations/'.(is_int($token) ? 'invitation-'.$token : $token);
foreach ([
    'invitation.show' => [1, 200, 'an invitation'], 'invitation.show.super' => [13, 200, 'a super administrator invitation'],
    'invitation.show.account' => [14, 200, 'an invitation for someone with an account'], 'invitation.show.beacon' => [8, 200, 'an invitation into Beacon'],
    'invitation.show.expired' => [5, 404, 'an expired invitation'], 'invitation.show.accepted' => [6, 404, 'an accepted invitation'],
    'invitation.show.revoked' => [7, 404, 'a revoked invitation'], 'invitation.show.orphaned' => [11, 404, 'a super administrator invitation from someone who is none'],
    'invitation.show.unknown' => ['not-a-token', 404, 'a token nobody was sent'], 'invitation.show.empty-hash' => [str_repeat('a', 64), 404, 'a long token nobody was sent'],
] as $name => [$token, $status, $what]) {
    $expect($guest->send($name, 'GET', $shown($token)), $status, $what);
}
$signedIn = $browser();
$signedIn->signIn('invitation.show.login.admin', $admin->email);
$expect($signedIn->send('invitation.show.signed-in', 'GET', $shown(2)), 200, 'an invitation seen while signed in');

// Accepting: Hal makes an account and joins Beacon, Nora joins it with hers, Kai
// becomes a super administrator, and Asha cannot join Acme twice. The welcome mails
// are compared by the Go tests through render-mail.php. Everything goes afterwards.
$ashaInvited = $invite(15, $acme, $admin->email, [$memberRole], $super, '2026-01-11 09:00:00');
$accepted = static fn (int|string $token): string => $shown($token).'/accept';
$usersBefore = (int) DB::table('users')->max('id');
$jobsBefore = (int) DB::table('jobs')->max('id');
$acceptEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties) order by id), '[]') from public.activity_log
            where event in ('organization.invitation.accepted', 'user.super_admin_granted')),
        'people', (select json_agg(json_build_object('email', email, 'name', name, 'verified', email_verified_at is not null, 'super', is_super_admin,
            'password_set', password like '$2y$%') order by email) from public.users where email in ('hal@example.test', 'new.super@example.test', 'nobody@example.test')),
        'memberships', (select coalesce(json_agg(json_build_object('email', person.email, 'organization', o.slug,
            'roles', (select json_agg(role.name order by role.name) from public.model_has_roles held join public.roles role on role.id = held.role_id
                where held.model_id = person.id and held.organization_id = o.id)) order by person.email, o.slug), '[]')
            from public.organization_user membership join public.users person on person.id = membership.user_id join public.organizations o on o.id = membership.organization_id
            where person.email in ('hal@example.test', 'new.super@example.test', 'nobody@example.test')),
        'accepted', (select json_agg(email order by email) from public.organization_invitations where accepted_at is not null)
    )::text as effects
    SQL;
$keepAcceptEffects = static function (string $name) use (&$examples, $acceptEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $acceptEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($acceptEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$account = ['name' => 'Hal Harbor', 'password' => 'a-good-password', 'password_confirmation' => 'a-good-password'];

$hal = $browser();
$hal->send('invitation.accept.hal.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
foreach ([
    'short' => ['password' => 'short', 'password_confirmation' => 'short'],
    'long' => ['name' => str_repeat('a', 256), 'password' => 'a-good-password', 'password_confirmation' => 'another-password'],
    'types' => ['name' => 5, 'password' => 12345678, 'password_confirmation' => 12345678],
    'unconfirmed' => ['name' => 'Hal', 'password' => 'a-good-password'],
] as $case => $body) {
    $expect($hal->send("invitation.accept.check.{$case}", 'POST', $accepted(8), $body), 422, "an acceptance with {$case}");
}
$expect($hal->send('invitation.accept.missing', 'POST', $accepted(8), ['name' => '  ']), 422, 'an acceptance with no name or password');
$expect($hal->send('invitation.accept.unknown', 'POST', $accepted('not-a-token'), $account), 422, 'an acceptance of a token nobody was sent');
$expect($hal->send('invitation.accept.expired', 'POST', $accepted(5), $account), 422, 'an acceptance of an expired invitation');
$expect($hal->send('invitation.accept.revoked', 'POST', $accepted(7), $account), 422, 'an acceptance of a revoked invitation');
$expect($hal->send('invitation.accept.orphaned', 'POST', $accepted(11), $account), 422, 'an acceptance of an invitation from someone no longer super');
$expect($hal->send('invitation.accept.someone-else', 'POST', $accepted(14), $account), 422, 'an acceptance for an account by a guest');
$expect($hal->send('invitation.accept', 'POST', $accepted(8), $account), 200, 'an invitation accepted with a new account');
$expect($hal->send('invitation.accept.me', 'GET', '/api/v1/me'), 200, 'who is signed in after accepting');
foreach (['invitation.accept', 'invitation.accept.me'] as $name) {
    $examples[$name]['moments'] = ['data.email_verified_at'];
}
$expect($hal->send('invitation.accept.again', 'POST', $accepted(8), $account), 422, 'an invitation accepted twice');

// Asha is still signed in from looking at the page.
$expect($signedIn->send('invitation.accept.other-account', 'POST', $accepted(14)), 422, 'an acceptance signed in as someone else');
$expect($signedIn->send('invitation.accept.new-while-signed-in', 'POST', $accepted(13), $account), 422, 'a new account made while signed in');
$expect($signedIn->send('invitation.accept.member', 'POST', $accepted(15)), 422, 'an invitation into an organization one belongs to');

$vik = $browser();
$vik->signIn('invitation.accept.login.nora', $nobody->email);
$expect($vik->send('invitation.accept.account', 'POST', $accepted(14), ['name' => 'Ignored', 'password' => 'short']), 422, 'an acceptance whose fields fail even with an account');
$expect($vik->send('invitation.accept.account.ok', 'POST', $accepted(14)), 200, 'an invitation accepted with an account');

$kai = $browser();
$kai->send('invitation.accept.kai.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$kaiStatus = $kai->send('invitation.accept.super', 'POST', $accepted(13), ['name' => 'Kai Keeper', 'password' => 'a-good-password', 'password_confirmation' => 'a-good-password']);
$expect($kaiStatus, 200, 'a super administrator invitation accepted');
$examples['invitation.accept.super']['moments'] = ['data.email_verified_at'];
$keepAcceptEffects('invitation.accept.effects');

// The welcomes PHP queued are not sent from here.
DB::table('jobs')->where('id', '>', $jobsBefore)->delete();
User::query()->where('id', '>', $usersBefore)->delete();
DB::table('organization_user')->where('user_id', $nobody->getKey())->where('organization_id', $beacon->getKey())->delete();
DB::table('model_has_roles')->where('model_id', $nobody->getKey())->where('organization_id', $beacon->getKey())->delete();
DB::table('organization_invitations')->where('uuid', sprintf('0b0e0000-0000-4000-8000-%012d', 8))->update(['accepted_at' => null, 'updated_at' => DB::raw('created_at')]);
DB::table('activity_log')->whereIn('event', ['organization.invitation.accepted', 'user.super_admin_granted'])->delete();
DB::table('organization_invitations')->whereIn('uuid', [$superInvited, $vikInvited, $ashaInvited])->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $nobody->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ------------------------------------------------- the platform's invitations */

// Mona manages organizations for the platform: she lists every invitation, sends one
// into Beacon and revokes one. Cara, a super administrator with a second step, invites
// another and revokes Kim's. Cara stays; what is made here goes afterwards.
$chiefSecret = 'KRSXG5CTMVRXEZLU';
$chief = $person('Cara Chief', 'chief@example.test', [
    'is_super_admin' => true, 'two_factor_secret' => encrypt($chiefSecret), 'two_factor_recovery_codes' => encrypt('[]'), 'two_factor_confirmed_at' => LONG_AGO,
]);
$invitationsBeforePlatform = (int) DB::table('organization_invitations')->max('id');
$platformInvitations = '/api/v1/admin/invitations';
$platformInvite = static fn (Organization|string $organization): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/invitations';
$superInvite = '/api/v1/admin/super-administrators/invitations';
$platformEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties) order by id), '[]') from public.activity_log
            where event like 'organization.invitation.%' or event = 'super_administrator.invited'),
        'invitations', (select json_agg(json_build_object('email', invitation.email, 'organization', (select slug from public.organizations where id = invitation.organization_id),
            'roles', invitation.role_ids, 'super', invitation.grants_super_admin, 'revoked', invitation.revoked_at is not null,
            'by', (select email from public.users where id = invitation.invited_by_user_id)) order by invitation.email, invitation.id)
            from public.organization_invitations invitation where invitation.uuid::text not like '0b0e0000-%' or invitation.revoked_at > invitation.created_at + interval '1 day')
    )::text as effects
    SQL;
$keepPlatformEffects = static function (string $name) use (&$examples, $platformEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $platformEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($platformEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

$expect($guest->send('platform-invitation.index.guest', 'GET', $platformInvitations), 401, 'the platform\'s invitations for a guest');
$expect($guest->send('platform-invitation.store.guest', 'POST', $platformInvite($beacon), ['email' => 'new@example.test', 'role_ids' => [$beaconModerator]]), 401, 'a platform invitation by a guest');
$expect($guest->send('platform-invitation.destroy.guest', 'DELETE', $platformInvitations.'/'.$ann), 401, 'a platform revocation by a guest');
$expect($guest->send('super-invitation.store.guest', 'POST', $superInvite, ['email' => 'new@example.test']), 401, 'a super administrator invitation by a guest');

$asha = $browser();
$asha->signIn('platform-invitation.login.admin', $admin->email);
$expect($asha->send('platform-invitation.index.admin', 'GET', $platformInvitations), 403, 'the platform\'s invitations for an organization administrator');
$expect($asha->send('platform-invitation.store.admin', 'POST', $platformInvite($beacon), ['email' => 'new@example.test', 'role_ids' => [$beaconModerator]]), 403, 'a platform invitation by an organization administrator');
$expect($asha->send('platform-invitation.store.admin.invalid', 'POST', $platformInvite($beacon), []), 403, 'an invalid platform invitation by an organization administrator');
$expect($asha->send('platform-invitation.destroy.admin', 'DELETE', $platformInvitations.'/'.$ann), 403, 'a platform revocation by an organization administrator');
$expect($asha->send('super-invitation.store.admin', 'POST', $superInvite, ['email' => 'new@example.test']), 403, 'a super administrator invitation by an organization administrator');
$expect($asha->send('super-invitation.store.admin.invalid', 'POST', $superInvite, []), 422, 'an invalid super administrator invitation by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-invitation.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-invitation.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach ([
    'platform-invitation.index' => '', 'platform-invitation.index.search' => '?search=a', 'platform-invitation.index.search.case' => '?search=EXAMPLE',
    'platform-invitation.index.search.wild' => '?search='.rawurlencode('_a'), 'platform-invitation.index.search.blank' => '?search=%20%20',
    'platform-invitation.index.page-2' => '?per_page=3&page=2&search=example', 'platform-invitation.index.per-page.big' => '?per_page=500',
    'platform-invitation.index.per-page.zero' => '?per_page=0', 'platform-invitation.index.per-page.text' => '?per_page=many',
] as $name => $query) {
    $expect($mona->send($name, 'GET', $platformInvitations.$query), 200, "the platform's invitations {$query}");
}
foreach ([
    'empty' => [], 'invalid' => ['email' => 'not an address', 'role_ids' => []], 'types' => ['email' => 5, 'role_ids' => ['x', 'x']],
] as $case => $body) {
    $expect($mona->send("platform-invitation.store.check.{$case}", 'POST', $platformInvite($beacon), $body), 422, "a platform invitation with {$case}");
}
$expect($mona->send('platform-invitation.store.unknown', 'POST', $platformInvite((string) Str::uuid()), ['email' => 'new@example.test', 'role_ids' => [$beaconModerator]]), 404, 'a platform invitation into an unknown organization');
$expect($mona->send('platform-invitation.store.not-a-uuid', 'POST', $platformInvite('beacon-labs'), ['email' => 'new@example.test', 'role_ids' => [$beaconModerator]]), 404, 'a platform invitation into an organization by name');
$expect($mona->send('platform-invitation.store.member', 'POST', $platformInvite($beacon), ['email' => $viewer->email, 'role_ids' => [$beaconModerator]]), 422, 'a platform invitation for a member');
$expect($mona->send('platform-invitation.store.foreign-role', 'POST', $platformInvite($beacon), ['email' => 'new@example.test', 'role_ids' => [$memberRole]]), 422, 'a platform invitation with another organization\'s role');
$expect($mona->send('platform-invitation.store', 'POST', $platformInvite($beacon), ['email' => ' Platform.New@Example.TEST ', 'role_ids' => [$beaconModerator]]), 201, 'a platform invitation');
$made('platform-invitation.store');
$expect($mona->send('platform-invitation.destroy.unknown', 'DELETE', $platformInvitations.'/'.Str::uuid()), 404, 'an unknown invitation revoked by the platform');
$expect($mona->send('platform-invitation.destroy.not-a-uuid', 'DELETE', $platformInvitations.'/ann'), 404, 'an invitation by name revoked by the platform');
$expect($mona->send('platform-invitation.destroy.super', 'DELETE', $platformInvitations.'/'.$kim), 403, 'a super administrator invitation revoked by a manager');
$expect($mona->send('platform-invitation.destroy.accepted', 'DELETE', $platformInvitations.'/'.$fay), 422, 'an accepted invitation revoked by the platform');
$expect($mona->send('platform-invitation.destroy.expired', 'DELETE', $platformInvitations.'/'.$eve), 422, 'an expired invitation revoked by the platform');
$expect($mona->send('platform-invitation.destroy', 'DELETE', $platformInvitations.'/'.$ann), 204, 'an invitation revoked by the platform');
$expect($mona->send('platform-invitation.destroy.again', 'DELETE', $platformInvitations.'/'.$ann), 422, 'an invitation revoked twice');
$expect($mona->send('super-invitation.store.manager.invalid', 'POST', $superInvite, ['email' => 'nope']), 422, 'an invalid super administrator invitation by a manager');
$expect($mona->send('super-invitation.store.manager', 'POST', $superInvite, ['email' => 'new@example.test']), 403, 'a super administrator invitation by a manager');

$cara = $browser();
$expect($cara->signIn('super-invitation.login.chief', $chief->email), 202, 'the super administrator signs in');
$expect($cara->send('super-invitation.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
foreach (['empty' => [], 'invalid' => ['email' => 'not an address'], 'long' => ['email' => str_repeat('a', 250).'@example.test'], 'type' => ['email' => ['a@example.test']]] as $case => $body) {
    $expect($cara->send("super-invitation.store.check.{$case}", 'POST', $superInvite, $body), 422, "a super administrator invitation with {$case}");
}
$expect($cara->send('super-invitation.store.already', 'POST', $superInvite, ['email' => ' Super@Example.test ']), 422, 'a super administrator invitation for one');
$expect($cara->send('super-invitation.store', 'POST', $superInvite, ['email' => ' New.Chief@Example.TEST ']), 201, 'a super administrator invitation');
$made('super-invitation.store');
$expect($cara->send('super-invitation.store.again', 'POST', $superInvite, ['email' => 'new.chief@example.test']), 201, 'a super administrator invitation sent again');
$made('super-invitation.store.again');
$expect($cara->send('platform-invitation.destroy.chief.super', 'DELETE', $platformInvitations.'/'.$kim), 204, 'a super administrator invitation revoked by a super administrator');
$expect($cara->send('platform-invitation.index.chief', 'GET', $platformInvitations.'?search=ben'), 200, 'the platform\'s invitations for a super administrator');
$keepPlatformEffects('platform-invitation.effects');

DB::table('organization_invitations')->where('id', '>', $invitationsBeforePlatform)->delete();
DB::table('organization_invitations')->whereIn('uuid', [$ann, $kim])->update(['revoked_at' => null, 'updated_at' => DB::raw('created_at')]);
DB::table('activity_log')->where('event', 'like', 'organization.invitation.%')->orWhere('event', 'super_administrator.invited')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey(), $chief->getKey()])->delete();

/* ------------------------------------------------- the platform's people */

// Mona, who manages organizations, reads everyone on the platform; Cara, a super
// administrator, reads the platform team, makes Vik a platform administrator and a
// super administrator, and takes both away again. Vik is put back afterwards; the
// platform administrator role stays, as the seeder leaves it.
$platformAdministrator = PlatformRole::query()->firstOrCreate(['key' => PlatformRoleName::PLATFORM_ADMINISTRATOR->value],
    ['display_name' => PlatformRoleName::PLATFORM_ADMINISTRATOR->displayName(), 'is_system' => true]);
$platformAdministrator->permissions()->sync(Permission::query()->whereIn('name', PlatformRoleName::PLATFORM_ADMINISTRATOR->permissions())->pluck('id'));
$platformUsers = '/api/v1/admin/users';
$platformTeam = '/api/v1/admin/platform-team';
$superAdministrators = '/api/v1/admin/super-administrators';
$peopleEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type,
            'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id), '[]') from public.activity_log
            where event in ('user.platform_administrator_granted', 'user.platform_administrator_revoked', 'user.super_admin_granted', 'user.super_admin_revoked')),
        'vik', (select json_build_object('super', is_super_admin, 'roles', (select coalesce(json_agg(role.key order by role.key), '[]')
            from public.platform_role_user held join public.platform_roles role on role.id = held.platform_role_id where held.user_id = person.id))
            from public.users person where email = 'viewer@example.test')
    )::text as effects
    SQL;
$keepPeopleEffects = static function (string $name) use (&$examples, $peopleEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $peopleEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($peopleEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$vik = $viewer->getKey();

$expect($guest->send('platform-users.index.guest', 'GET', $platformUsers), 401, 'the platform\'s people for a guest');
$expect($guest->send('platform-team.index.guest', 'GET', $platformTeam), 401, 'the platform team for a guest');
$expect($guest->send('platform-team.update.guest', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => true]), 401, 'a platform administrator made by a guest');
$expect($guest->send('super-administrators.update.guest', 'PUT', $superAdministrators.'/'.$vik), 401, 'a super administrator made by a guest');
$expect($guest->send('super-administrators.destroy.guest', 'DELETE', $superAdministrators.'/'.$vik), 401, 'a super administrator removed by a guest');

$asha = $browser();
$asha->signIn('platform-people.login.admin', $admin->email);
$expect($asha->send('platform-users.index.admin', 'GET', $platformUsers), 403, 'the platform\'s people for an organization administrator');
$expect($asha->send('platform-team.index.admin', 'GET', $platformTeam), 403, 'the platform team for an organization administrator');
$expect($asha->send('platform-team.update.admin', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => true]), 403, 'a platform administrator made by an organization administrator');
// The request is checked before the controller asks who is acting.
$expect($asha->send('platform-team.update.admin.invalid', 'PUT', $platformTeam.'/'.$vik, []), 422, 'an invalid platform administrator change by an organization administrator');
$expect($asha->send('platform-team.update.admin.unknown', 'PUT', $platformTeam.'/99999', []), 404, 'a change to nobody by an organization administrator');
$expect($asha->send('super-administrators.update.admin', 'PUT', $superAdministrators.'/'.$vik), 403, 'a super administrator made by an organization administrator');
$expect($asha->send('super-administrators.destroy.admin', 'DELETE', $superAdministrators.'/'.$vik), 403, 'a super administrator removed by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-people.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-people.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach ([
    'platform-users.index' => '?per_page=5', 'platform-users.index.search' => '?search=Cro&per_page=3&page=2', 'platform-users.index.search.email' => '?search=chief',
    'platform-users.index.search.case' => '?search=VIK', 'platform-users.index.search.wild' => '?search='.rawurlencode('_a'), 'platform-users.index.search.blank' => '?search=%20%20&per_page=2',
    'platform-users.index.organization' => '?organization='.$beacon->uuid, 'platform-users.index.organization.search' => '?organization='.$acme->uuid.'&search=a&per_page=4',
    'platform-users.index.organization.unknown' => '?organization='.Str::uuid(), 'platform-users.index.organization.not-a-uuid' => '?organization=acme-manufacturing',
    'platform-users.index.per-page.big' => '?per_page=500&search=e', 'platform-users.index.per-page.zero' => '?per_page=0', 'platform-users.index.per-page.text' => '?per_page=many&search=o',
] as $name => $query) {
    $expect($mona->send($name, 'GET', $platformUsers.$query), 200, "the platform's people {$query}");
}
$expect($mona->send('platform-team.index.manager', 'GET', $platformTeam), 403, 'the platform team for a manager');
$expect($mona->send('platform-team.update.manager', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => true]), 403, 'a platform administrator made by a manager');
$expect($mona->send('super-administrators.update.manager', 'PUT', $superAdministrators.'/'.$vik), 403, 'a super administrator made by a manager');
$expect($mona->send('super-administrators.destroy.manager', 'DELETE', $superAdministrators.'/'.$vik), 403, 'a super administrator removed by a manager');

$codesUsed();
$cara = $browser();
$expect($cara->signIn('platform-people.login.chief', $chief->email), 202, 'the super administrator signs in');
$expect($cara->send('platform-people.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
$expect($cara->send('platform-users.index.chief', 'GET', $platformUsers.'?search=Viewer'), 200, 'the platform\'s people for a super administrator');
foreach ([
    'platform-team.index' => '?per_page=6', 'platform-team.index.search' => '?search=Re', 'platform-team.index.search.email' => '?search=manager@',
    'platform-team.index.page-2' => '?per_page=3&page=2&search=Crowd', 'platform-team.index.per-page.big' => '?per_page=500&search=S', 'platform-team.index.per-page.zero' => '?per_page=0',
] as $name => $query) {
    $expect($cara->send($name, 'GET', $platformTeam.$query), 200, "the platform team {$query}");
}
foreach (['empty' => [], 'text' => ['is_platform_administrator' => 'yes'], 'list' => ['is_platform_administrator' => [true]], 'two' => ['is_platform_administrator' => 2], 'null' => ['is_platform_administrator' => null]] as $case => $body) {
    $expect($cara->send("platform-team.update.check.{$case}", 'PUT', $platformTeam.'/'.$vik, $body), 422, "a platform administrator change with {$case}");
}
$expect($cara->send('platform-team.update.unknown', 'PUT', $platformTeam.'/99999', ['is_platform_administrator' => true]), 404, 'a platform administrator change for nobody');
$expect($cara->send('platform-team.update.not-a-number', 'PUT', $platformTeam.'/vik', ['is_platform_administrator' => true]), 404, 'a platform administrator change by name');
$expect($cara->send('platform-team.update', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => true]), 200, 'a platform administrator made');
$expect($cara->send('platform-team.update.again', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => '1']), 200, 'a platform administrator made again');
$expect($cara->send('platform-team.update.revoke', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => '0']), 200, 'a platform administrator removed');
$expect($cara->send('platform-team.update.revoke.again', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => false]), 200, 'a platform administrator removed again');
$expect($cara->send('platform-team.update.grant.number', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => 1]), 200, 'a platform administrator made by number');
$expect($cara->send('super-administrators.update.unknown', 'PUT', $superAdministrators.'/99999'), 404, 'a super administrator made of nobody');
$expect($cara->send('super-administrators.update.not-a-number', 'PUT', $superAdministrators.'/vik'), 404, 'a super administrator made by name');
$expect($cara->send('super-administrators.update', 'PUT', $superAdministrators.'/'.$vik), 200, 'a super administrator made');
$expect($cara->send('super-administrators.update.again', 'PUT', $superAdministrators.'/'.$vik), 200, 'a super administrator made again');
$expect($cara->send('platform-team.index.after', 'GET', $platformTeam.'?search=Vik'), 200, 'the platform team with Vik in it');
$expect($cara->send('super-administrators.destroy.self', 'DELETE', $superAdministrators.'/'.$chief->getKey()), 422, 'a super administrator removing themself');
$expect($cara->send('super-administrators.destroy.unknown', 'DELETE', $superAdministrators.'/99999'), 404, 'a super administrator removed who is nobody');
$expect($cara->send('super-administrators.destroy', 'DELETE', $superAdministrators.'/'.$vik), 204, 'a super administrator removed');
$expect($cara->send('super-administrators.destroy.again', 'DELETE', $superAdministrators.'/'.$vik), 204, 'a super administrator removed again');
$expect($cara->send('platform-team.update.last', 'PUT', $platformTeam.'/'.$vik, ['is_platform_administrator' => false]), 200, 'a platform administrator removed at last');
$keepPeopleEffects('platform-people.effects');

DB::table('platform_role_user')->where('user_id', $vik)->delete();
DB::table('users')->where('id', $vik)->update(['is_super_admin' => false]);
DB::table('activity_log')->whereIn('event', ['user.platform_administrator_granted', 'user.platform_administrator_revoked', 'user.super_admin_granted', 'user.super_admin_revoked'])->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey(), $chief->getKey()])->delete();

/* ------------------------------------------------- the platform's roles */

// Mona reads every organization's roles and changes what Beacon's moderators may do,
// then puts it back; Vault's ceiling is narrowed for a while, and a role that belongs to
// no organization (id 900) is not one the platform changes. All of it goes afterwards.
$platformRoles = '/api/v1/admin/roles';
$beaconModeratorPermissions = DB::table('role_has_permissions')->join('permissions', 'permissions.id', '=', 'role_has_permissions.permission_id')
    ->where('role_id', $beaconModerator)->orderBy('permissions.name')->pluck('permissions.name')->all();
$acmeAdministrator = $roleId($acme, 'organization-admin');
$acmeAdministratorPermissions = DB::table('role_has_permissions')->join('permissions', 'permissions.id', '=', 'role_has_permissions.permission_id')
    ->where('role_id', $acmeAdministrator)->orderBy('permissions.name')->pluck('permissions.name')->all();
$vaultMember = $roleId($vault, 'member');
$vaultMemberGrants = DB::table('role_has_permissions')->where('role_id', $vaultMember)->get()->map(fn ($row): array => (array) $row)->all();
DB::table('roles')->insert(['id' => 900, 'name' => 'recorded-platform-role', 'display_name' => 'Recorded platform role', 'guard_name' => 'web', 'organization_id' => null,
    'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
$vault->forceFill(['permissions_restricted' => true])->save();
DB::table('organization_permission')->insert(Permission::query()->whereIn('name', ['Device.view', 'Dashboard.view', 'User.view-any'])
    ->pluck('id')->map(fn (int $id): array => ['organization_id' => $vault->getKey(), 'permission_id' => $id])->all());
$roleEffects = <<<'SQL'
    select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
        'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
        'properties', properties, 'changes', attribute_changes) order by id), '[]')::text as effects
    from public.activity_log where event = 'organization.role.updated'
    SQL;
$keepRoleEffects = static function (string $name) use (&$examples, $roleEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $roleEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($roleEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};

$expect($guest->send('platform-roles.index.guest', 'GET', $platformRoles), 401, 'the platform\'s roles for a guest');
$expect($guest->send('platform-roles.show.guest', 'GET', $platformRoles.'/'.$beaconModerator), 401, 'a role for a guest');
$expect($guest->send('platform-roles.update.guest', 'PUT', $platformRoles.'/'.$beaconModerator.'/permissions', ['permission_names' => []]), 401, 'a role changed by a guest');

$asha = $browser();
$asha->signIn('platform-roles.login.admin', $admin->email);
$expect($asha->send('platform-roles.index.admin', 'GET', $platformRoles), 403, 'the platform\'s roles for an organization administrator');
$expect($asha->send('platform-roles.show.admin', 'GET', $platformRoles.'/'.$memberRole), 403, 'a role for an organization administrator');
$expect($asha->send('platform-roles.show.admin.unknown', 'GET', $platformRoles.'/99999'), 404, 'a role nobody has for an organization administrator');
$expect($asha->send('platform-roles.update.admin', 'PUT', $platformRoles.'/'.$memberRole.'/permissions', ['permission_names' => []]), 403, 'a role changed by an organization administrator');
$expect($asha->send('platform-roles.update.admin.invalid', 'PUT', $platformRoles.'/'.$memberRole.'/permissions', []), 403, 'an invalid role change by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-roles.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-roles.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach ([
    'platform-roles.index' => '', 'platform-roles.index.search' => '?search=Mod', 'platform-roles.index.search.key' => '?search=organization-',
    'platform-roles.index.search.case' => '?search=MEMBER', 'platform-roles.index.search.blank' => '?search=%20&per_page=4', 'platform-roles.index.page-2' => '?per_page=4&page=2',
    'platform-roles.index.organization' => '?organization='.$beacon->uuid, 'platform-roles.index.organization.search' => '?organization='.$acme->uuid.'&search=e',
    'platform-roles.index.organization.unknown' => '?organization='.Str::uuid(), 'platform-roles.index.organization.not-a-uuid' => '?organization=beacon-labs',
    'platform-roles.index.per-page.big' => '?per_page=500', 'platform-roles.index.per-page.zero' => '?per_page=0', 'platform-roles.index.per-page.text' => '?per_page=many',
] as $name => $query) {
    $expect($mona->send($name, 'GET', $platformRoles.$query), 200, "the platform's roles {$query}");
}
foreach (['platform-roles.show' => $beaconModerator, 'platform-roles.show.administrator' => $acmeAdministrator, 'platform-roles.show.narrowed' => $vaultMember] as $name => $role) {
    $expect($mona->send($name, 'GET', $platformRoles.'/'.$role), 200, "the role {$name}");
}
$expect($mona->send('platform-roles.show.unknown', 'GET', $platformRoles.'/99999'), 404, 'a role nobody has');
$expect($mona->send('platform-roles.show.not-a-number', 'GET', $platformRoles.'/moderator'), 404, 'a role by name');
$expect($mona->send('platform-roles.show.platform', 'GET', $platformRoles.'/900'), 404, 'a role of no organization');
$update = static fn (int|string $role): string => $platformRoles.'/'.$role.'/permissions';
foreach ([
    'empty' => [], 'text' => ['permission_names' => 'Device.view'], 'null' => ['permission_names' => null],
    'items' => ['permission_names' => [5, ['Device.view'], str_repeat('p', 256)]], 'keyed' => ['permission_names' => ['b' => 7, 'a' => 'Device.view']],
] as $case => $body) {
    $expect($mona->send("platform-roles.update.check.{$case}", 'PUT', $update($beaconModerator), $body), 422, "a role change with {$case}");
}
$expect($mona->send('platform-roles.update.unknown', 'PUT', $update(99999), ['permission_names' => []]), 404, 'a change to a role nobody has');
$expect($mona->send('platform-roles.update.not-a-number', 'PUT', $update('moderator'), ['permission_names' => []]), 404, 'a change to a role by name');
$expect($mona->send('platform-roles.update.platform', 'PUT', $update(900), ['permission_names' => []]), 404, 'a change to a role of no organization');
$expect($mona->send('platform-roles.update.unavailable', 'PUT', $update($vaultMember), ['permission_names' => ['Device.view', 'Device.manage']]), 422, 'a permission beyond the ceiling');
$expect($mona->send('platform-roles.update.unknown-permission', 'PUT', $update($beaconModerator), ['permission_names' => ['Nothing.at-all']]), 422, 'a permission nobody has');
$expect($mona->send('platform-roles.update.platform-permission', 'PUT', $update($beaconModerator), ['permission_names' => [PlatformAdministrationPermission::ACCESS->value]]), 422, 'a platform permission');
$expect($mona->send('platform-roles.update.administrator', 'PUT', $update($acmeAdministrator), ['permission_names' => ['Device.view']]), 422, 'the administrator role narrowed');
$expect($mona->send('platform-roles.update.administrator.same', 'PUT', $update($acmeAdministrator), ['permission_names' => array_reverse($acmeAdministratorPermissions)]), 200, 'the administrator role as it is');
$expect($mona->send('platform-roles.update', 'PUT', $update($beaconModerator), ['permission_names' => [' Device.view ', 'Dashboard.view', 'Device.view']]), 200, 'a role changed');
$expect($mona->send('platform-roles.update.same', 'PUT', $update($beaconModerator), ['permission_names' => ['Dashboard.view', 'Device.view']]), 200, 'a role changed to what it is');
$expect($mona->send('platform-roles.update.narrowed', 'PUT', $update($vaultMember), ['permission_names' => ['Device.view']]), 200, 'a role within a narrowed ceiling');
$expect($mona->send('platform-roles.update.none', 'PUT', $update($vaultMember), ['permission_names' => []]), 200, 'a role with nothing');
$expect($mona->send('platform-roles.update.back', 'PUT', $update($beaconModerator), ['permission_names' => $beaconModeratorPermissions]), 200, 'a role put back');
$keepRoleEffects('platform-roles.effects');

$codesUsed();
$cara = $browser();
$expect($cara->signIn('platform-roles.login.chief', $chief->email), 202, 'the super administrator signs in');
$expect($cara->send('platform-roles.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
$expect($cara->send('platform-roles.index.chief', 'GET', $platformRoles.'?search=Admin'), 200, 'the platform\'s roles for a super administrator');
$expect($cara->send('platform-roles.show.chief', 'GET', $platformRoles.'/'.$memberRole), 200, 'a role for a super administrator');

DB::table('role_has_permissions')->where('role_id', $vaultMember)->delete();
DB::table('role_has_permissions')->insert($vaultMemberGrants);
app(PermissionRegistrar::class)->forgetCachedPermissions();
DB::table('organization_permission')->where('organization_id', $vault->getKey())->delete();
$vault->forceFill(['permissions_restricted' => false])->save();
DB::table('roles')->where('id', 900)->delete();
DB::table('activity_log')->where('event', 'organization.role.updated')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey(), $chief->getKey()])->delete();

/* ------------------------------------------------- the platform's organizations */

// Mona reads every organization, renames Beacon and back, reads Zenith's roles and
// narrows Zenith's ceiling, then opens it again. What the narrowing stripped from
// Zenith's roles is put back afterwards.
$platformOrganizations = '/api/v1/admin/organizations';
$zenithGrants = DB::table('role_has_permissions')->whereIn('role_id', DB::table('roles')->where('organization_id', $zenith->getKey())->pluck('id'))
    ->get()->map(fn ($row): array => (array) $row)->all();
$ceilingEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties, 'changes', attribute_changes) order by id), '[]') from public.activity_log
            where event in ('organization.updated', 'organization.permissions_updated')),
        'zenith', (select json_build_object('restricted', permissions_restricted, 'allowed', (select coalesce(json_agg(permission.name order by permission.name), '[]')
            from public.organization_permission allowed join public.permissions permission on permission.id = allowed.permission_id where allowed.organization_id = organization.id),
            'roles', (select json_object_agg(role.name, (select coalesce(json_agg(permission.name order by permission.name), '[]') from public.role_has_permissions granted
                join public.permissions permission on permission.id = granted.permission_id where granted.role_id = role.id)) from public.roles role where role.organization_id = organization.id))
            from public.organizations organization where slug = 'zenith-depot'),
        'beacon', (select json_build_object('name', name, 'slug', slug) from public.organizations where slug like 'beacon%' order by id limit 1)
    )::text as effects
    SQL;
$keepCeilingEffects = static function (string $name) use (&$examples, $ceilingEffects): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ceilingEffects, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($ceilingEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$ceilingPath = static fn (Organization|string $organization): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/permissions';
$organizationRolesPath = static fn (Organization|string $organization): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/roles';
$platformOrganization = static fn (Organization|string $organization): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization);

$expect($guest->send('platform-organizations.index.guest', 'GET', $platformOrganizations), 401, 'the platform\'s organizations for a guest');
$expect($guest->send('platform-organizations.update.guest', 'PATCH', $platformOrganization($beacon), ['name' => 'Beacon', 'slug' => 'beacon']), 401, 'an organization changed by a guest');
$expect($guest->send('platform-organizations.roles.guest', 'GET', $organizationRolesPath($zenith)), 401, 'an organization\'s roles for a guest');
$expect($guest->send('platform-organizations.permissions.guest', 'GET', $ceilingPath($zenith)), 401, 'a ceiling for a guest');
$expect($guest->send('platform-organizations.permissions.update.guest', 'PUT', $ceilingPath($zenith), ['restricted' => false]), 401, 'a ceiling changed by a guest');

$asha = $browser();
$asha->signIn('platform-organizations.login.admin', $admin->email);
$expect($asha->send('platform-organizations.index.admin', 'GET', $platformOrganizations), 403, 'the platform\'s organizations for an organization administrator');
$expect($asha->send('platform-organizations.update.admin', 'PATCH', $platformOrganization($acme), ['name' => 'Acme', 'slug' => 'acme']), 403, 'an organization changed by its administrator here');
$expect($asha->send('platform-organizations.update.admin.invalid', 'PATCH', $platformOrganization($acme), []), 403, 'an invalid change by an organization administrator');
$expect($asha->send('platform-organizations.roles.admin', 'GET', $organizationRolesPath($acme)), 403, 'an organization\'s roles for an organization administrator');
$expect($asha->send('platform-organizations.permissions.admin', 'GET', $ceilingPath($acme)), 403, 'a ceiling for an organization administrator');
$expect($asha->send('platform-organizations.permissions.update.admin', 'PUT', $ceilingPath($acme), []), 403, 'a ceiling changed by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-organizations.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-organizations.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach ([
    'platform-organizations.index' => '', 'platform-organizations.index.search' => '?search=Lab', 'platform-organizations.index.search.slug' => '?search=-depot',
    'platform-organizations.index.search.case' => '?search=ACME', 'platform-organizations.index.search.blank' => '?search=%20', 'platform-organizations.index.page-2' => '?per_page=2&page=2',
    'platform-organizations.index.per-page.big' => '?per_page=500', 'platform-organizations.index.per-page.zero' => '?per_page=0', 'platform-organizations.index.per-page.text' => '?per_page=many',
] as $name => $query) {
    $expect($mona->send($name, 'GET', $platformOrganizations.$query), 200, "the platform's organizations {$query}");
}
foreach ([
    'empty' => [], 'types' => ['name' => ['Beacon'], 'slug' => 5], 'long' => ['name' => str_repeat('n', 256), 'slug' => str_repeat('s', 256)],
    'slug' => ['name' => 'Beacon', 'slug' => 'not a slug!'], 'taken' => ['name' => 'Beacon', 'slug' => 'acme-manufacturing'], 'blank' => ['name' => '  ', 'slug' => ' '],
] as $case => $body) {
    $expect($mona->send("platform-organizations.update.check.{$case}", 'PATCH', $platformOrganization($beacon), $body), 422, "an organization change with {$case}");
}
$expect($mona->send('platform-organizations.update.unknown', 'PATCH', $platformOrganization((string) Str::uuid()), ['name' => 'Beacon', 'slug' => 'beacon']), 404, 'a change to an organization nobody has');
$expect($mona->send('platform-organizations.update.not-a-uuid', 'PATCH', $platformOrganization('beacon-labs'), ['name' => 'Beacon', 'slug' => 'beacon']), 404, 'a change to an organization by name');
$expect($mona->send('platform-organizations.update', 'PATCH', $platformOrganization($beacon), ['name' => ' Beacon Labs Two ', 'slug' => 'beacon_labs-2']), 200, 'an organization changed');
$expect($mona->send('platform-organizations.update.same', 'PATCH', $platformOrganization($beacon), ['name' => 'Beacon Labs Two', 'slug' => 'beacon_labs-2']), 200, 'an organization changed to what it is');
$expect($mona->send('platform-organizations.update.unicode', 'PATCH', $platformOrganization($beacon), ['name' => 'Beacon Labs', 'slug' => 'bëacon-läbs']), 200, 'a slug of other letters');
$expect($mona->send('platform-organizations.update.back', 'PATCH', $platformOrganization($beacon), ['name' => 'Beacon Labs', 'slug' => 'beacon-labs']), 200, 'an organization put back');
foreach (['platform-organizations.roles' => $zenith, 'platform-organizations.roles.acme' => $acme] as $name => $organization) {
    $expect($mona->send($name, 'GET', $organizationRolesPath($organization)), 200, "the roles {$name}");
}
$expect($mona->send('platform-organizations.roles.unknown', 'GET', $organizationRolesPath((string) Str::uuid())), 404, 'the roles of an organization nobody has');
$expect($mona->send('platform-organizations.permissions', 'GET', $ceilingPath($zenith)), 200, 'a ceiling');
$expect($mona->send('platform-organizations.permissions.unknown', 'GET', $ceilingPath((string) Str::uuid())), 404, 'the ceiling of an organization nobody has');
foreach ([
    'empty' => [], 'text' => ['restricted' => 'yes'], 'missing' => ['restricted' => true], 'one' => ['restricted' => '1'], 'list' => ['restricted' => true, 'permission_names' => 'Device.view'],
    'items' => ['restricted' => true, 'permission_names' => [5, 'Device.view', 'Device.view', str_repeat('p', 256)]], 'null' => ['restricted' => false, 'permission_names' => null],
    'unknown' => ['restricted' => true, 'permission_names' => ['Nothing.at-all']], 'platform' => ['restricted' => true, 'permission_names' => [PlatformAdministrationPermission::ACCESS->value]],
] as $case => $body) {
    $expect($mona->send("platform-organizations.permissions.update.check.{$case}", 'PUT', $ceilingPath($zenith), $body), 422, "a ceiling change with {$case}");
}
$expect($mona->send('platform-organizations.permissions.update', 'PUT', $ceilingPath($zenith), ['restricted' => true, 'permission_names' => ['Device.view', ' Dashboard.view ']]), 200, 'a ceiling narrowed');
$expect($mona->send('platform-organizations.permissions.update.same', 'PUT', $ceilingPath($zenith), ['restricted' => '1', 'permission_names' => ['Dashboard.view', 'Device.view']]), 200, 'a ceiling narrowed to what it is');
$expect($mona->send('platform-organizations.permissions.update.roles', 'GET', $organizationRolesPath($zenith)), 200, 'the roles under a narrowed ceiling');
$expect($mona->send('platform-organizations.permissions.update.open', 'PUT', $ceilingPath($zenith), ['restricted' => 0, 'permission_names' => ['ignored']]), 200, 'a ceiling opened');
$keepCeilingEffects('platform-organizations.effects');

$codesUsed();
$cara = $browser();
$expect($cara->signIn('platform-organizations.login.chief', $chief->email), 202, 'the super administrator signs in');
$expect($cara->send('platform-organizations.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
$expect($cara->send('platform-organizations.index.chief', 'GET', $platformOrganizations.'?search=a&per_page=3'), 200, 'the platform\'s organizations for a super administrator');

DB::table('role_has_permissions')->whereIn('role_id', DB::table('roles')->where('organization_id', $zenith->getKey())->pluck('id'))->delete();
DB::table('role_has_permissions')->insert($zenithGrants);
app(PermissionRegistrar::class)->forgetCachedPermissions();
DB::table('activity_log')->whereIn('event', ['organization.updated', 'organization.permissions_updated'])->where('created_at', '>', now()->subHour())->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey(), $chief->getKey()])->delete();

/* ---------------------------------- an organization's adapters, for the platform */

// What the platform sees of an organization's adapters: its building writes switch, the
// private ranges its adapters may reach, and its open integration streams. Zenith gets
// an adapter tenant, an application and three stream sessions (open, closed and gone
// quiet) for the reads; all of it goes afterwards.
DB::table('device_adapter_tenants')->insert(['id' => 900, 'uuid' => '0b0e0000-0000-4000-8000-000000000900', 'organization_id' => $zenith->getKey(), 'listen_port' => 41900,
    'runtime_token' => 'recorded', 'ingress_admin_password' => 'recorded', 'private_ranges' => '["10.0.0.0/8","192.0.2.0/24"]', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
DB::table('integration_applications')->insert(['id' => 900, 'uuid' => '0b0e0000-0000-4000-8000-000000000901', 'organization_id' => $zenith->getKey(), 'name' => 'Recorded stream app',
    'abilities' => '[]', 'device_uuids' => '[]', 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
foreach ([[901, '2026-01-02 08:00:00', '2099-01-01 00:00:00', null, 12, '1700000000000-0'], [902, '2026-01-01 08:00:00', '2099-01-01 00:00:00', null, 0, null],
    [903, '2026-01-01 07:00:00', '2099-01-01 00:00:00', '2026-01-03 00:00:00', 3, null], [904, '2026-01-01 06:00:00', '2026-01-01 06:30:00', null, 1, null]] as [$id, $opened, $seen, $closed, $count, $position]) {
    DB::table('integration_stream_sessions')->insert(['id' => $id, 'integration_application_id' => 900, 'organization_id' => $zenith->getKey(), 'opened_at' => $opened,
        'last_seen_at' => $seen, 'closed_at' => $closed, 'device_count' => $count, 'last_position' => $position]);
}
$adapterPath = static fn (Organization|string $organization, string $part): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/'.$part;
$switchEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties) order by id), '[]') from public.activity_log where event like 'organization.building_writes_%'),
        'zenith', (select building_writes_enabled from public.organizations where slug = 'zenith-depot')
    )::text as effects
    SQL;

foreach (['building-writes', 'adapter-private-ranges', 'integration-streams'] as $part) {
    $expect($guest->send("platform-adapters.{$part}.guest", 'GET', $adapterPath($zenith, $part)), 401, "the {$part} for a guest");
}
$expect($guest->send('platform-adapters.building-writes.update.guest', 'PUT', $adapterPath($zenith, 'building-writes'), ['enabled' => true]), 401, 'building writes turned on by a guest');

$asha = $browser();
$asha->signIn('platform-adapters.login.admin', $admin->email);
foreach (['building-writes', 'adapter-private-ranges', 'integration-streams'] as $part) {
    $expect($asha->send("platform-adapters.{$part}.admin", 'GET', $adapterPath($acme, $part)), 403, "the {$part} for an organization administrator");
}
$expect($asha->send('platform-adapters.building-writes.update.admin', 'PUT', $adapterPath($acme, 'building-writes'), ['enabled' => true]), 403, 'building writes turned on by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-adapters.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-adapters.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach (['building-writes', 'adapter-private-ranges', 'integration-streams'] as $part) {
    $expect($mona->send("platform-adapters.{$part}", 'GET', $adapterPath($zenith, $part)), 200, "the {$part}");
    $expect($mona->send("platform-adapters.{$part}.none", 'GET', $adapterPath($beacon, $part)), 200, "the {$part} of an organization with none");
    $expect($mona->send("platform-adapters.{$part}.unknown", 'GET', $adapterPath((string) Str::uuid(), $part)), 404, "the {$part} of an organization nobody has");
    $expect($mona->send("platform-adapters.{$part}.not-a-uuid", 'GET', $adapterPath('zenith-depot', $part)), 404, "the {$part} of an organization by name");
}
foreach (['empty' => [], 'text' => ['enabled' => 'yes'], 'null' => ['enabled' => null], 'list' => ['enabled' => [true]]] as $case => $body) {
    $expect($mona->send("platform-adapters.building-writes.update.check.{$case}", 'PUT', $adapterPath($zenith, 'building-writes'), $body), 422, "building writes with {$case}");
}
$expect($mona->send('platform-adapters.building-writes.update.unknown', 'PUT', $adapterPath((string) Str::uuid(), 'building-writes'), ['enabled' => true]), 404, 'building writes of an organization nobody has');
$expect($mona->send('platform-adapters.building-writes.update', 'PUT', $adapterPath($zenith, 'building-writes'), ['enabled' => true]), 200, 'building writes turned on');
$expect($mona->send('platform-adapters.building-writes.update.again', 'PUT', $adapterPath($zenith, 'building-writes'), ['enabled' => '1']), 200, 'building writes turned on again');
$expect($mona->send('platform-adapters.building-writes.update.off', 'PUT', $adapterPath($zenith, 'building-writes'), ['enabled' => 0]), 200, 'building writes turned off');
$examples['platform-adapters.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $switchEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($switchEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// The private ranges an organization's connections may reach: checked, then stored on
// its adapter tenant, which the first ranges make.
$rangesPath = static fn (Organization|string $organization): string => $adapterPath($organization, 'adapter-private-ranges');
$expect($guest->send('platform-adapters.ranges.update.guest', 'PUT', $rangesPath($zenith), ['private_ranges' => []]), 401, 'ranges set by a guest');
$expect($asha->send('platform-adapters.ranges.update.admin', 'PUT', $rangesPath($acme), ['private_ranges' => []]), 403, 'ranges set by an organization administrator');
foreach ([
    'empty' => [], 'null' => ['private_ranges' => null], 'text' => ['private_ranges' => '10.0.0.0/8'],
    'items' => ['private_ranges' => [null, 5, '   ', str_repeat('1', 65), ['10.0.0.0/8']]],
    'keyed' => ['private_ranges' => ['b' => 7, 'a' => '10.0.0.0/8']],
    'too-many' => ['private_ranges' => array_map(static fn (int $i): string => "10.{$i}.0.0/16", range(1, 65))],
    'not-a-range' => ['private_ranges' => ['10.0.0.0/8', 'the office']], 'wide' => ['private_ranges' => ['10.0.0.0/33']],
    'prefix-text' => ['private_ranges' => ['10.0.0.0/eight']], 'two-prefixes' => ['private_ranges' => ['10.0.0.0/8/8']],
    'loopback' => ['private_ranges' => ['127.0.0.1']], 'everything' => ['private_ranges' => ['0.0.0.0/0']],
    'metadata' => ['private_ranges' => ['100.64.0.0/10']], 'link-local-v6' => ['private_ranges' => ['fe80::/16']],
    'zone' => ['private_ranges' => ['fe80::1%eth0']], 'leading-zero' => ['private_ranges' => ['010.0.0.0/8']],
    'mapped-zero' => ['private_ranges' => ['::ffff:010.0.0.1']], 'mapped' => ['private_ranges' => ['::ffff:127.0.0.1/128']],
    'mapped-hex' => ['private_ranges' => ['::ffff:7f00:1/128']],
] as $case => $body) {
    $expect($mona->send("platform-adapters.ranges.update.check.{$case}", 'PUT', $rangesPath($zenith), $body), 422, "ranges with {$case}");
}
$expect($mona->send('platform-adapters.ranges.update.unknown', 'PUT', $rangesPath((string) Str::uuid()), ['private_ranges' => []]), 404, 'ranges of an organization nobody has');
$expect($mona->send('platform-adapters.ranges.update.not-a-uuid', 'PUT', $rangesPath('zenith-depot'), ['private_ranges' => []]), 404, 'ranges of an organization by name');
$expect($mona->send('platform-adapters.ranges.update', 'PUT', $rangesPath($zenith), ['private_ranges' => ['10.20.0.0/16', ' 10.20.0.0/16 ', '2001:db8::/32', '198.51.100.7']]), 200, 'ranges set');
$expect($mona->send('platform-adapters.ranges.update.same', 'PUT', $rangesPath($zenith), ['private_ranges' => ['10.20.0.0/16', '2001:db8::/32', '198.51.100.7']]), 200, 'the same ranges again');
$expect($mona->send('platform-adapters.ranges.update.none', 'PUT', $rangesPath($zenith), ['private_ranges' => []]), 200, 'ranges taken away');
$expect($mona->send('platform-adapters.ranges.update.none-without-tenant', 'PUT', $rangesPath($beacon), ['private_ranges' => []]), 200, 'no ranges for an organization with no tenant');
// The recorded tenant listens above the port limit, so no port is left for another.
$expect($mona->send('platform-adapters.ranges.update.full', 'PUT', $rangesPath($beacon), ['private_ranges' => ['192.0.2.0/24']]), 503, 'no port left for a tenant');
DB::table('device_adapter_tenants')->where('id', 900)->update(['listen_port' => 19500]);
$expect($mona->send('platform-adapters.ranges.update.first', 'PUT', $rangesPath($beacon), ['private_ranges' => ['192.0.2.0/24']]), 200, 'the first ranges make the tenant');
$rangeEffects = <<<'SQL'
    select json_build_object(
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject_name', subject_name,
            'subject', (select slug from public.organizations where id = (select organization_id from public.device_adapter_tenants where uuid = subject_uuid::uuid)),
            'causer', (select email from public.users where id = causer_id), 'organization', (select slug from public.organizations where id = organization_id),
            'properties', properties) order by id), '[]') from public.activity_log where event = 'device.adapter_tenant.private_ranges_changed'),
        'tenants', (select json_agg(json_build_object('organization', (select slug from public.organizations where id = organization_id),
            'listen_port', listen_port, 'status', status, 'private_ranges', private_ranges::text,
            'secrets', length(runtime_token) > 64 and length(ingress_admin_password) > 64 and runtime_token <> ingress_admin_password,
            'dated', created_at is not null and updated_at >= created_at) order by listen_port) from public.device_adapter_tenants)
    )::text as effects
    SQL;
$examples['platform-adapters.ranges.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $rangeEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($rangeEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$beaconTenant = DB::table('device_adapter_tenants')->where('organization_id', $beacon->getKey())->value('runtime_token');
if (strlen(Crypt::decryptString((string) $beaconTenant)) !== 64) {
    throw new RuntimeException('The tenant the first ranges made should keep a 64-character token.');
}
DB::table('device_adapter_tenants')->where('organization_id', $beacon->getKey())->delete();
DB::table('activity_log')->where('event', 'device.adapter_tenant.private_ranges_changed')->delete();

DB::table('integration_stream_sessions')->whereIn('id', [901, 902, 903, 904])->delete();
DB::table('integration_applications')->where('id', 900)->delete();
DB::table('device_adapter_tenants')->where('id', 900)->delete();
DB::table('activity_log')->where('event', 'like', 'organization.building_writes_%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey()])->delete();

/* ------------------------------------------------- an organization's devices */

$devices = "/api/v1/organizations/{$acme->uuid}/devices";
$expect($guest->send('devices.guest', 'GET', $devices), 401, 'the device list for a guest');

$session = $browser();
$session->signIn('devices.login.admin', $admin->email);
$expect($session->send('devices.index', 'GET', $devices), 200, 'the device list');
$expect($session->send('devices.page-2', 'GET', $devices.'?per_page=3&page=2'), 200, 'the second page');
$expect($session->send('devices.page-beyond', 'GET', $devices.'?per_page=3&page=9'), 200, 'a page past the last');
foreach (['name', '-name', 'code', '-code', 'last_seen', '-last_seen', 'created', '-created'] as $sort) {
    $expect($session->send("devices.sort.{$sort}", 'GET', $devices.'?per_page=100&sort='.$sort), 200, "the list sorted by {$sort}");
}
foreach (['registered', 'active', 'deactivated', 'archived', 'current'] as $lifecycle) {
    $expect($session->send("devices.lifecycle.{$lifecycle}", 'GET', $devices.'?lifecycle='.$lifecycle), 200, "the {$lifecycle} devices");
}
foreach (['online', 'offline', 'unseen', 'unknown', 'unconfigured', 'updating', 'failed', 'deactivated', 'archived', 'offline_alert'] as $status) {
    $expect($session->send("devices.status.{$status}", 'GET', $devices.'?status[]='.$status), 200, "the {$status} devices");
}
$expect($session->send('devices.status.two', 'GET', $devices.'?status[]=failed&status[]=updating&sort=-code'), 200, 'two statuses');
$expect($session->send('devices.search', 'GET', $devices.'?search=PUMP'), 200, 'a search by name');
$expect($session->send('devices.search.code', 'GET', $devices.'?search=er-0'), 200, 'a search by code');
$expect($session->send('devices.search.like', 'GET', $devices.'?search='.rawurlencode('%_')), 200, 'a search with wildcards');
$expect($session->send('devices.search.empty', 'GET', $devices.'?search=&lifecycle=&sort='), 200, 'empty filters');
$expect($session->send('devices.tag', 'GET', $devices.'?tag=line-a'), 200, 'a tag');
$expect($session->send('devices.tag.none', 'GET', $devices.'?tag=line'), 200, 'part of a tag');
$expect($session->send('devices.site', 'GET', $devices.'?site_uuid='.$hall->uuid), 200, 'a site');
$expect($session->send('devices.entity', 'GET', $devices.'?entity_uuid='.$annex->uuid), 200, 'a place');
$expect($session->send('devices.entity.unknown', 'GET', $devices.'?entity_uuid='.Str::uuid()), 200, 'a place nobody has');
$expect($session->send('devices.gateway', 'GET', $devices.'?gateway_uuid='.$plant->uuid), 200, 'a gateway');
$expect($session->send('devices.profile', 'GET', $devices.'?profile_uuid='.$sensor->uuid), 200, 'a profile');
$expect($session->send('devices.combined', 'GET', $devices.'?lifecycle=active&tag=line-a&site_uuid='.$hall->uuid.'&search=pump&sort=-code&per_page=1'), 200, 'filters together');
$expect($session->send('devices.invalid', 'GET', $devices.'?lifecycle=gone&status=online&profile_uuid=abc&site_uuid=abc&entity_uuid=abc&gateway_uuid=abc&sort=size&page=0&per_page=101&tag='.str_repeat('t', 33).'&search='.str_repeat('s', 256)), 422, 'invalid filters');
$expect($session->send('devices.invalid.empty', 'GET', $devices.'?page=&per_page=&status=&tag=&profile_uuid='), 422, 'filters left empty');
$expect($session->send('devices.invalid.shapes', 'GET', $devices.'?page=1.5&per_page=%2B5&status[a]=online&page[]=1&lifecycle[]=active&sort[]=name&site_uuid[]=x'), 422, 'filters of other shapes');
$expect($session->send('devices.per-page.signed', 'GET', $devices.'?per_page=%2B5&page=01'), 422, 'numbers written another way');
$expect($session->send('devices.gateway.other', 'GET', $devices.'?gateway_uuid='.$buildingPublisher->uuid.'&sort=code'), 200, 'a data source\'s gateway');
$expect($session->send('devices.invalid.types', 'GET', $devices.'?status[]=gone&status[]=online&page=two&per_page=0&search[]=a&tag[]=a'), 422, 'filters of the wrong kind');
// Harbour Shop's own list, with a device on Acme's gateway.
$expect($session->send('devices.hosted', 'GET', "/api/v1/organizations/{$harbour->uuid}/devices"), 200, 'a list with a hosted device');
// An organization the person is no member of, one that does not exist, and no organization at all.
$expect($session->send('devices.other-organization', 'GET', "/api/v1/organizations/{$beacon->uuid}/devices"), 403, 'another organization');
$expect($session->send('devices.unknown-organization', 'GET', '/api/v1/organizations/'.Str::uuid().'/devices'), 404, 'an unknown organization');
$expect($session->send('devices.not-a-uuid', 'GET', '/api/v1/organizations/acme-manufacturing/devices'), 404, 'a slug where the uuid goes');

// A member who may only look, a member with no role, a super administrator, and someone who owes a second step.
$session = $browser();
$session->signIn('devices.login.viewer', $viewer->email);
$expect($session->send('devices.viewer', 'GET', $devices.'?per_page=2'), 200, 'the list for a member');
$session = $browser();
$session->signIn('devices.login.nobody', $nobody->email);
$expect($session->send('devices.no-permission', 'GET', "/api/v1/organizations/{$harbour->uuid}/devices"), 403, 'the list without the permission');
$session = $browser();
$session->signIn('devices.login.super', $super->email);
// A super administrator owes a second step too, so on a password alone they reach nothing.
$expect($session->send('devices.super', 'GET', "/api/v1/organizations/{$beacon->uuid}/devices"), 403, 'the list for a super administrator without two-step');
$session = $browser();
$session->signIn('devices.login.required', $strict->email);
$expect($session->send('devices.two-step-owed', 'GET', "/api/v1/organizations/{$vault->uuid}/devices"), 403, 'the list for someone who must set up two-step');

/* ------------------------------------------------- a device's latest readings */

$latest = static fn (Organization $organization, string $device): string => "/api/v1/organizations/{$organization->uuid}/devices/{$device}/measurements/latest";
$reading = static fn (array $more = []): array => ['installation_uuid' => '7f0f1a52-0000-4000-8000-000000000001', 'adapter_revision_uuid' => '7f0f1a52-0000-4000-8000-000000000002',
    'manufacturer_serial' => 'SN-0001', 'parameter_uuid' => '7f0f1a52-0000-4000-8000-000000000003', 'key' => 'temperature', 'label' => 'Temperature', 'data_type' => 'float',
    'unit' => '°C', 'value' => 21.5, 'quality' => 'good', 'observed_at' => '2026-01-10T09:00:00.123456Z', 'timestamp_source' => 'device',
    'received_at' => '2026-01-10T09:00:00.2Z', 'historical' => false, ...$more];
$answer = static fn (mixed $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)];
$valve = Device::where('organization_id', $acme->getKey())->where('code', 'valve-05')->firstOrFail();
$elsewhere = Device::where('organization_id', $beacon->getKey())->firstOrFail();

$guest = $browser();
$expect($guest->send('latest.guest', 'GET', $latest($acme, $pump->uuid)), 401, 'the latest readings for a guest');

$session = $browser();
$session->signIn('latest.login.admin', $admin->email);
// Readings as the runtime gives them: kept as they are, apart from what PHP's JSON changes (an empty object is an empty list).
$session->runtime = $answer(['data' => [$reading(), $reading(['key' => 'state', 'label' => 'State', 'data_type' => 'string', 'unit' => null, 'value' => 'running', 'extra' => (object) [], 'tags' => []])],
    'presence' => 'online', 'processing' => 'active', 'counts' => (object) ['0' => 'first', '1' => 'second'], 'sparse' => (object) ['1' => 'one', '2' => 'two'], 'big' => 12345678901234567890, 'whole' => 2.0]);
$expect($session->send('latest', 'GET', $latest($acme, $pump->uuid)), 200, 'the latest readings');
$session->runtime = $answer(['data' => [$reading(['adapter_revision_uuid' => null])], 'presence' => 'unknown', 'processing' => 'inactive']);
$expect($session->send('latest.last-applied', 'GET', $latest($acme, $resting->uuid)), 200, 'the readings of a device that is not running its configuration');
$session->runtime = $answer(['data' => [], 'presence' => 'unknown']);
$expect($session->send('latest.unconfigured', 'GET', $latest($acme, $valve->uuid)), 200, 'the readings of a device never configured');
// What the runtime says when it cannot answer.
foreach ([
    'runtime-422' => [$answer(['message' => 'The configuration does not compile.'], 422), 422],
    'runtime-422.no-message' => [$answer('{}', 422), 422],
    'runtime-504' => [$answer(['message' => 'The range took too long.'], 504), 504],
    'runtime-504.no-message' => [$answer('gateway timeout', 504), 504],
    'runtime-500' => [$answer(['message' => 'measurement storage unavailable'], 500), 503],
    'runtime-404' => [$answer(['message' => 'device not found'], 404), 503],
    'runtime-401' => [$answer(['message' => 'unauthorized'], 401), 503],
    'runtime-refused' => [['refuse' => true], 503],
    'runtime-null' => [$answer('null'), 200],
    'runtime-text' => [$answer('not json at all'), 200],
    'runtime-number' => [$answer('42'), 500],
    'runtime-empty' => [$answer(''), 200],
] as $name => [$given, $status]) {
    $session->runtime = $given;
    $expect($session->send("latest.{$name}", 'GET', $latest($acme, $pump->uuid)), $status, "the latest readings when the runtime answers {$name}");
}
$session->runtime = null;
$expect($session->send('latest.not-configured', 'GET', $latest($acme, $pump->uuid)), 503, 'the latest readings with no runtime configured');
$session->runtime = $answer(['data' => []]);
// A device of another organization through this one's path, one that does not exist, and no UUID.
$expect($session->send('latest.device-elsewhere', 'GET', $latest($acme, $elsewhere->uuid)), 404, 'a device of another organization');
$expect($session->send('latest.unknown-device', 'GET', $latest($acme, (string) Str::uuid())), 404, 'a device nobody has');
$expect($session->send('latest.not-a-uuid', 'GET', $latest($acme, 'pump-01')), 404, 'a code where the uuid goes');
$expect($session->send('latest.unknown-organization', 'GET', '/api/v1/organizations/'.Str::uuid()."/devices/{$pump->uuid}/measurements/latest"), 404, 'an organization nobody has');
// An organization the person is no member of: its device, and one that does not exist.
$expect($session->send('latest.other-organization', 'GET', $latest($beacon, $elsewhere->uuid)), 403, 'another organization');
$expect($session->send('latest.other-organization.unknown-device', 'GET', $latest($beacon, (string) Str::uuid())), 404, 'another organization, a device nobody has');
// Harbour Shop's device on Acme's gateway: the adapter revision is Acme's, and stays there.
$session->runtime = $answer(['data' => [$reading(), ['nested' => [$reading(['key' => 'deep'])]]], 'adapter_revision_uuid' => 'top', 'presence' => 'online']);
$expect($session->send('latest.hosted', 'GET', $latest($harbour, $till->uuid)), 200, 'the readings of a hosted device');

$session = $browser();
$session->signIn('latest.login.viewer', $viewer->email);
$session->runtime = $answer(['data' => [$reading()], 'presence' => 'online']);
$expect($session->send('latest.viewer', 'GET', $latest($acme, $pump->uuid)), 200, 'the latest readings for a member');
$session = $browser();
$session->signIn('latest.login.nobody', $nobody->email);
$expect($session->send('latest.no-permission', 'GET', $latest($harbour, $till->uuid)), 403, 'the latest readings without the permission');
$expect($session->send('latest.no-permission.device-elsewhere', 'GET', $latest($harbour, $pump->uuid)), 404, 'without the permission, a device of another organization');
$session = $browser();
$session->signIn('latest.login.super', $super->email);
$expect($session->send('latest.super', 'GET', $latest($beacon, $elsewhere->uuid)), 403, 'the latest readings for a super administrator without two-step');

/* -------------------------------------------------------------- a dashboard */

// Stored as the database holds it: the JSON text goes in as written, so the cast
// carries what PHP's decoding changes (an empty object, keys "0" and "1", a key
// written twice in the plain-JSON `defaults` column).
$board = static function (Organization $organization, string $name, array $more = []): string {
    $uuid = (string) Str::uuid();
    DB::table('dashboards')->insert(['uuid' => $uuid, 'organization_id' => $organization->getKey(), 'name' => $name, 'widgets' => '[]', 'layouts' => '{}',
        'created_at' => LONG_AGO, 'updated_at' => LONG_AGO, ...$more]);

    return $uuid;
};
$share = static function (string $dashboard, array $target, string $level): void {
    DB::table('dashboard_shares')->insert(['dashboard_id' => DB::table('dashboards')->where('uuid', $dashboard)->value('id'), ...$target, 'level' => $level, 'created_at' => LONG_AGO, 'updated_at' => LONG_AGO]);
};
$role = static fn (Organization $organization, OrganizationRoleName $name): int => (int) DB::table('roles')->where('organization_id', $organization->getKey())->where('name', $name->value)->value('id');
$oldSeven = Device::where('code', 'old-07')->value('uuid');
// Panels of each kind the read keeps or fills in: a current one, a legacy one with its
// thresholds still beside the sources, one with no title, and devices named in each
// place a panel names them (Old 07 moved to Harbour Shop; Pump 01 did not).
$widgets = json_encode([
    ['id' => 'w-current', 'schema_version' => 2, 'type' => 'stat', 'title' => 'Flow', 'description' => null, 'config' => [
        'sources' => [['device_uuid' => $pump->uuid, 'parameter_key' => 'flow', 'label' => 'Flow', 'color' => '#0f766e', 'thresholds' => [['value' => 10, 'color' => '#dc2626', 'label' => 'High']]],
            ['device_uuid' => $oldSeven, 'parameter_key' => 'flow', 'extra' => (object) []]],
        'devices' => [['device_uuid' => $pump->uuid], ['device_uuid' => 7]],
        'location_device_uuids' => [$oldSeven, $pump->uuid, null],
        'options' => (object) [], 'counts' => (object) ['0' => 'a', '1' => 'b'],
    ]],
    ['id' => 'w-legacy', 'type' => 'status', 'config' => ['thresholds' => [['value' => 1, 'color' => '#16a34a']], 'sources' => [['device_uuid' => $oldSeven, 'parameter_key' => 'state']]]],
    ['id' => 'w-old', 'schema_version' => 1, 'type' => 'status', 'title' => 'Kept', 'config' => ['sources' => []]],
    ['id' => 'w-bare', 'schema_version' => 2, 'type' => 'text'],
], JSON_UNESCAPED_SLASHES);
$overview = $board($acme, 'Line overview', ['widgets' => $widgets, 'layouts' => '{"lg":[{"i":"w-current","x":0,"y":0,"w":4,"h":3}],"sm":{}}', 'revision' => 7,
    'defaults' => '{"range":{"mode":"relative","preset":"24h"},"refresh":10,"refresh":30}', 'tags' => '["line-a","ops"]', 'folder' => 'Plant',
    'created_by' => $admin->getKey(), 'updated_by' => $viewer->getKey()]);
// The admin starred it and looked at it long ago.
DB::table('dashboard_user')->insert(['dashboard_id' => DB::table('dashboards')->where('uuid', $overview)->value('id'), 'user_id' => $admin->getKey(), 'starred' => true, 'last_viewed_at' => LONG_AGO]);
$private = $board($acme, 'Admin only', ['access' => 'restricted', 'created_by' => $admin->getKey(), 'updated_by' => $admin->getKey()]);
$sharedView = $board($acme, 'Shared with Vik', ['access' => 'restricted', 'created_by' => $admin->getKey(), 'defaults' => 'null', 'tags' => '[]']);
$share($sharedView, ['user_id' => $viewer->getKey()], 'view');
$sharedEdit = $board($acme, 'Members edit', ['access' => 'restricted', 'created_by' => $admin->getKey()]);
$share($sharedEdit, ['role_id' => $role($acme, OrganizationRoleName::MEMBER)], 'edit');
$share($sharedEdit, ['user_id' => $viewer->getKey()], 'view');
$shelved = $board($acme, 'Shelved', ['created_by' => $viewer->getKey(), 'archived_at' => LONG_AGO, 'archived_by' => $admin->getKey()]);
$orphan = $board($acme, 'Nobody made it', ['archived_at' => LONG_AGO, 'archived_by' => null]);
// Harbour Shop, where the admin is a moderator: what they own, what a role shares, what nobody shares.
$theirs = $board($harbour, 'Till board', ['access' => 'restricted', 'created_by' => $admin->getKey()]);
$byRole = $board($harbour, 'Moderators edit', ['access' => 'restricted', 'created_by' => $nobody->getKey()]);
$share($byRole, ['role_id' => $role($harbour, OrganizationRoleName::MODERATOR)], 'edit');
$closed = $board($harbour, 'Closed', ['access' => 'restricted', 'created_by' => $nobody->getKey()]);
$open = $board($harbour, 'Open to all', ['created_by' => $nobody->getKey()]);
$beaconBoard = $board($beacon, 'Beacon board');

$dashboard = static fn (Organization $organization, string $uuid): string => "/api/v1/organizations/{$organization->uuid}/dashboards/{$uuid}";
// A show records when the person last opened it: a moment the replay checks is recent.
$opened = static function (string $name) use (&$examples): void {
    $examples[$name]['moments'] = ['data.last_viewed_at'];
};

$guest = $browser();
$expect($guest->send('dashboard.guest', 'GET', $dashboard($acme, $overview)), 401, 'a dashboard for a guest');

$session = $browser();
$session->signIn('dashboard.login.admin', $admin->email);
foreach (['dashboard' => [$acme, $overview], 'dashboard.restricted' => [$acme, $private], 'dashboard.shared' => [$acme, $sharedView], 'dashboard.archived' => [$acme, $shelved],
    'dashboard.orphan' => [$acme, $orphan], 'dashboard.owned' => [$harbour, $theirs], 'dashboard.role-share' => [$harbour, $byRole], 'dashboard.open' => [$harbour, $open]] as $name => [$organization, $uuid]) {
    $expect($session->send($name, 'GET', $dashboard($organization, $uuid)), 200, "the dashboard {$name}");
    $opened($name);
}
// Opened again: the star stays and the moment moves.
$expect($session->send('dashboard.again', 'GET', $dashboard($acme, $overview)), 200, 'a dashboard opened again');
$opened('dashboard.again');
$expect($session->send('dashboard.closed', 'GET', $dashboard($harbour, $closed)), 403, 'a restricted dashboard nobody shared');
$expect($session->send('dashboard.elsewhere', 'GET', $dashboard($acme, $beaconBoard)), 404, 'a dashboard of another organization');
$expect($session->send('dashboard.unknown', 'GET', $dashboard($acme, (string) Str::uuid())), 404, 'a dashboard nobody has');
$expect($session->send('dashboard.not-a-uuid', 'GET', $dashboard($acme, 'line-overview')), 404, 'a name where the uuid goes');
$expect($session->send('dashboard.unknown-organization', 'GET', '/api/v1/organizations/'.Str::uuid()."/dashboards/{$overview}"), 404, 'an organization nobody has');
$expect($session->send('dashboard.other-organization', 'GET', $dashboard($beacon, $beaconBoard)), 403, 'another organization');
$expect($session->send('dashboard.other-organization.unknown', 'GET', $dashboard($beacon, (string) Str::uuid())), 404, 'another organization, a dashboard nobody has');

$session = $browser();
$session->signIn('dashboard.login.viewer', $viewer->email);
foreach (['dashboard.viewer' => $overview, 'dashboard.viewer.shared' => $sharedView, 'dashboard.viewer.role-share' => $sharedEdit, 'dashboard.viewer.owned-archived' => $shelved] as $name => $uuid) {
    $expect($session->send($name, 'GET', $dashboard($acme, $uuid)), 200, "the dashboard {$name}");
    $opened($name);
}
$expect($session->send('dashboard.viewer.restricted', 'GET', $dashboard($acme, $private)), 403, 'a restricted dashboard for a member');
$session = $browser();
$session->signIn('dashboard.login.nobody', $nobody->email);
$expect($session->send('dashboard.no-permission', 'GET', $dashboard($harbour, $open)), 403, 'a dashboard without the permission');
$expect($session->send('dashboard.no-permission.own', 'GET', $dashboard($harbour, $closed)), 403, 'their own dashboard without the permission');
$expect($session->send('dashboard.no-permission.elsewhere', 'GET', $dashboard($harbour, $overview)), 404, 'without the permission, a dashboard of another organization');
$session = $browser();
$session->signIn('dashboard.login.super', $super->email);
$expect($session->send('dashboard.super', 'GET', $dashboard($beacon, $beaconBoard)), 403, 'a dashboard for a super administrator without two-step');

/* ------------------------------------------- deleting an organization, for the platform */

// An organization with nothing that blocks deletion but something of most kinds that
// goes with it. Both builds load the same rows, so the recorded paths match.
$doomedSetup = <<<'SQL'
    do $$
    declare
        account bigint := (select id from public.billing_accounts where name = 'Beacon Holdings');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
    begin
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at)
            values (950, '0d0e0000-0000-4000-8000-000000000950', 'Doomed Works', 'doomed-works', account, '2026-01-01 00:00:00', '2026-01-01 00:00:00');
        insert into public.roles (id, organization_id, name, guard_name, display_name, is_default, created_at, updated_at)
            values (950, 950, 'member', 'web', 'Member', true, '2026-01-01 00:00:00', '2026-01-01 00:00:00');
        insert into public.organization_user (organization_id, user_id, created_at, updated_at) values (950, vik, '2026-01-01 00:00:00', '2026-01-01 00:00:00');
        insert into public.dashboards (uuid, organization_id, name, created_at, updated_at)
            values ('0d0e0000-0000-4000-8000-000000000951', 950, 'Doomed floor', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
        insert into public.billing_account_assignments (billing_account_id, organization_id, organization_uuid, organization_name, started_at)
            values (account, 950, '0d0e0000-0000-4000-8000-000000000950', 'Doomed Works', '2026-01-01 00:00:00');
        insert into public.activity_log (log_name, description, event, organization_id, properties, created_at, updated_at)
            values ('default', 'organization.updated', 'organization.updated', 950, '{}', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
        insert into public.notifications (id, type, notifiable_type, notifiable_id, data, created_at, updated_at)
            values ('0d0e0000-0000-4000-8000-000000000952', 'alert', 'App\Domain\Shared\Models\User', vik,
                '{"organization_uuid": "0d0e0000-0000-4000-8000-000000000950"}', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
    end
    $$
    SQL;
DB::unprepared($doomedSetup);
$examples['platform-deletion.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $doomedSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$doomed = Organization::query()->findOrFail(950);
$deletionPath = static fn (Organization|string $organization): string => '/api/v1/admin/organizations/'.($organization instanceof Organization ? $organization->uuid : $organization);

$expect($guest->send('platform-deletion.show.guest', 'GET', $deletionPath($doomed).'/deletion'), 401, 'what deleting means, for a guest');
$expect($guest->send('platform-deletion.destroy.guest', 'DELETE', $deletionPath($doomed), ['slug' => 'doomed-works']), 401, 'a deletion by a guest');
$asha = $browser();
$asha->signIn('platform-deletion.login.admin', $admin->email);
$expect($asha->send('platform-deletion.show.admin', 'GET', $deletionPath($acme).'/deletion'), 403, 'what deleting means, for an organization administrator');
$expect($asha->send('platform-deletion.destroy.admin', 'DELETE', $deletionPath($acme), ['slug' => 'acme-manufacturing']), 403, 'a deletion by an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('platform-deletion.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('platform-deletion.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
$expect($mona->send('platform-deletion.show.unknown', 'GET', $deletionPath((string) Str::uuid()).'/deletion'), 404, 'what deleting an organization nobody has means');
$expect($mona->send('platform-deletion.show.not-a-uuid', 'GET', $deletionPath('doomed-works').'/deletion'), 404, 'what deleting an organization by name means');
foreach (['acme' => $acme, 'harbour' => $harbour, 'beacon' => $beacon, 'doomed' => $doomed] as $case => $target) {
    $expect($mona->send("platform-deletion.show.{$case}", 'GET', $deletionPath($target).'/deletion'), 200, "what deleting {$case} means");
}
$expect($mona->send('platform-deletion.destroy.unknown', 'DELETE', $deletionPath((string) Str::uuid()), ['slug' => 'doomed-works']), 404, 'deleting an organization nobody has');
foreach (['empty' => [], 'null' => ['slug' => null], 'blank' => ['slug' => '  '], 'number' => ['slug' => 5], 'list' => ['slug' => ['doomed-works']],
    'other' => ['slug' => 'acme-manufacturing'], 'case' => ['slug' => 'Doomed-Works']] as $case => $body) {
    $expect($mona->send("platform-deletion.destroy.check.{$case}", 'DELETE', $deletionPath($doomed), $body), 422, "a deletion confirmed with {$case}");
}
$expect($mona->send('platform-deletion.destroy.blocked', 'DELETE', $deletionPath($acme), ['slug' => 'acme-manufacturing']), 409, 'deleting an organization that holds devices');
$expect($mona->send('platform-deletion.destroy', 'DELETE', $deletionPath($doomed), ['slug' => ' doomed-works ']), 204, 'an organization deleted');
$expect($mona->send('platform-deletion.destroy.again', 'DELETE', $deletionPath($doomed), ['slug' => 'doomed-works']), 404, 'an organization deleted twice');
$deletionEffects = <<<'SQL'
    select json_build_object(
        'organization', (select count(*) from public.organizations where id = 950),
        'roles', (select count(*) from public.roles where organization_id = 950),
        'members', (select count(*) from public.organization_user where organization_id = 950),
        'dashboards', (select count(*) from public.dashboards where uuid = '0d0e0000-0000-4000-8000-000000000951'),
        'notifications', (select count(*) from public.notifications where id = '0d0e0000-0000-4000-8000-000000000952'),
        'assignments', (select json_agg(json_build_object('organization', organization_id, 'ended', ended_at is not null,
            'ended_by', (select email from public.users where id = ended_by))) from public.billing_account_assignments where organization_uuid = '0d0e0000-0000-4000-8000-000000000950'),
        'activity', (select json_agg(json_build_object('event', event, 'organization', organization_id, 'subject_type', subject_type, 'subject_uuid', subject_uuid,
            'subject_name', subject_name, 'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id)
            from public.activity_log where event = 'organization.deleted' or organization_id = 950)
    )::text as effects
    SQL;
$examples['platform-deletion.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deletionEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($deletionEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

DB::table('billing_account_assignments')->where('organization_uuid', '0d0e0000-0000-4000-8000-000000000950')->delete();
DB::table('activity_log')->where('event', 'organization.deleted')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey()])->delete();

/* ---------------------------------------------- telemetry retention, for the platform */

// Mona's role may manage retention for this section only. Beacon's billing account
// keeps 90 days, Harbour has a grace floor running from an earlier billing change, and
// Acme's last cleanup failed. All of it is undone afterwards.
$retentionSetup = <<<'SQL'
    do $$
    declare
        managers bigint := (select id from public.platform_roles where key = 'recorded-managers');
        beacon_account bigint := (select billing_account_id from public.organizations where slug = 'beacon-labs');
    begin
        insert into public.platform_role_permission (platform_role_id, permission_id)
            select managers, id from public.permissions where name = 'PlatformAdministration.manage-retention';
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at, updated_at)
            values (beacon_account, 'retention_days', 90, 'recorded', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
        insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
            select id, 700, '2099-01-01 00:00:00+00', 'billing_change', '2026-01-01 00:00:00+00' from public.organizations where slug = 'harbour-shop';
        insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
            select id, 500, '2098-01-01 00:00:00+00', 'billing_change', '2026-01-01 00:00:00+00' from public.organizations where slug = 'harbour-shop';
        insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
            select id, 450, '2000-01-01 00:00:00+00', 'billing_change', '2000-01-01 00:00:00+00' from public.organizations where slug = 'harbour-shop';
        insert into public.activity_log (log_name, description, event, organization_id, properties, created_at, updated_at)
            select 'default', 'retention.cleanup', 'retention.cleanup', id, '{"status": "succeeded", "deleted": 12}', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'
              from public.organizations where slug = 'acme-manufacturing';
        insert into public.activity_log (log_name, description, event, organization_id, properties, created_at, updated_at)
            select 'default', 'retention.cleanup', 'retention.cleanup', id, '{"status": "failed", "error": "timeout"}', '2026-01-02 00:00:00+00', '2026-01-02 00:00:00+00'
              from public.organizations where slug = 'acme-manufacturing';
    end
    $$
    SQL;
DB::unprepared($retentionSetup);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$examples['retention.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $retentionSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$retentionPath = static fn (Organization|string|null $organization = null): string => '/api/v1/admin/'
    .($organization === null ? '' : 'organizations/'.($organization instanceof Organization ? $organization->uuid : $organization).'/').'settings/telemetry-retention';
$retentionMoments = static function (string $name) use (&$examples): void {
    $examples[$name]['moments'] = ['data.cutoff'];
};

$expect($guest->send('retention.show.guest', 'GET', $retentionPath()), 401, 'retention for a guest');
$expect($guest->send('retention.update.guest', 'PUT', $retentionPath(), ['days' => 30, 'revision' => 0]), 401, 'a retention change by a guest');
$expect($guest->send('retention.organizations.guest', 'GET', $retentionPath().'/organizations'), 401, 'the retention picker for a guest');
$asha = $browser();
$asha->signIn('retention.login.admin', $admin->email);
$expect($asha->send('retention.show.admin', 'GET', $retentionPath()), 403, 'retention for an organization administrator');
$expect($asha->send('retention.show.admin.organization', 'GET', $retentionPath($acme)), 403, 'an organization\'s retention for its administrator');
$expect($asha->send('retention.show.admin.unknown', 'GET', $retentionPath((string) Str::uuid())), 404, 'an unknown organization\'s retention for an administrator');
$expect($asha->send('retention.update.admin', 'PUT', $retentionPath($acme), ['days' => 30, 'revision' => 0]), 403, 'a retention change by an organization administrator');
$expect($asha->send('retention.organizations.admin', 'GET', $retentionPath().'/organizations'), 403, 'the retention picker for an organization administrator');

$codesUsed();
$mona = $browser();
$expect($mona->signIn('retention.login.manager', $manager->email), 202, 'the manager signs in');
$expect($mona->send('retention.login.manager.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)]), 200, 'her second step');
foreach (['platform' => null, 'acme' => $acme, 'harbour' => $harbour, 'beacon' => $beacon] as $case => $target) {
    $expect($mona->send("retention.show.{$case}", 'GET', $retentionPath($target)), 200, "the retention of {$case}");
    $retentionMoments("retention.show.{$case}");
}
$expect($mona->send('retention.show.unknown', 'GET', $retentionPath((string) Str::uuid())), 404, 'the retention of an organization nobody has');
$expect($mona->send('retention.show.not-a-uuid', 'GET', $retentionPath('acme-manufacturing')), 404, 'the retention of an organization by its slug');
foreach (['all' => '', 'search' => '?search=%20harb%20', 'slug' => '?search=BEACON-la', 'nothing' => '?search=nobody-here', 'page' => '?per_page=1&page=2',
    'large' => '?per_page=500', 'small' => '?per_page=0', 'words' => '?per_page=many&page=lots'] as $case => $query) {
    $expect($mona->send("retention.organizations.{$case}", 'GET', $retentionPath().'/organizations'.$query), 200, "the retention picker, {$case}");
}
foreach (['empty' => [], 'no-days' => ['revision' => 0], 'no-revision' => ['days' => 30], 'text' => ['days' => 'many', 'revision' => 'first'],
    'zero' => ['days' => 0, 'revision' => -1], 'long' => ['days' => 36501, 'revision' => 0], 'fraction' => ['days' => 1.5, 'revision' => 0],
    'confirm' => ['days' => 30, 'revision' => 0, 'confirmed_reduction' => 'maybe'], 'list' => ['days' => [30], 'revision' => [0]]] as $case => $body) {
    $expect($mona->send("retention.update.check.{$case}", 'PUT', $retentionPath(), $body), 422, "a retention change with {$case}");
}
$expect($mona->send('retention.update.unknown', 'PUT', $retentionPath((string) Str::uuid()), ['days' => 30, 'revision' => 0]), 404, 'a retention change for an organization nobody has');
$expect($mona->send('retention.update.stale', 'PUT', $retentionPath(), ['days' => 500, 'revision' => 3]), 409, 'a retention change from a stale page');
$expect($mona->send('retention.update.platform.longer', 'PUT', $retentionPath(), ['days' => '500', 'revision' => '0']), 200, 'a longer platform default');
$retentionMoments('retention.update.platform.longer');
$expect($mona->send('retention.update.platform.shorter', 'PUT', $retentionPath(), ['days' => 200, 'revision' => 1]), 422, 'a shorter platform default, unconfirmed');
$expect($mona->send('retention.update.platform.confirmed', 'PUT', $retentionPath(), ['days' => 200, 'revision' => 1, 'confirmed_reduction' => true]), 200, 'a shorter platform default, confirmed');
$retentionMoments('retention.update.platform.confirmed');
$expect($mona->send('retention.update.acme', 'PUT', $retentionPath($acme), ['days' => 800, 'revision' => 0]), 200, 'a longer override for Acme');
$retentionMoments('retention.update.acme');
$expect($mona->send('retention.update.harbour.shorter', 'PUT', $retentionPath($harbour), ['days' => 30, 'revision' => 0, 'confirmed_reduction' => '1']), 200, 'a confirmed shorter override for Harbour');
$retentionMoments('retention.update.harbour.shorter');
$expect($mona->send('retention.update.acme.cleared', 'PUT', $retentionPath($acme), ['days' => null, 'revision' => 1, 'confirmed_reduction' => true]), 200, 'Acme back on the platform default');
$retentionMoments('retention.update.acme.cleared');
$expect($mona->send('retention.update.beacon.same', 'PUT', $retentionPath($beacon), ['days' => 90, 'revision' => 0]), 200, 'Beacon given what its billing account keeps');
$retentionMoments('retention.update.beacon.same');
$expect($mona->send('retention.update.platform.cleared', 'PUT', $retentionPath(), ['days' => null, 'revision' => 2]), 200, 'the platform back on the default');
$retentionMoments('retention.update.platform.cleared');
$retentionEffects = <<<'SQL'
    select json_build_object(
        'settings', (select json_agg(json_build_object('scope', scope_key, 'organization', (select slug from public.organizations where id = organization_id),
            'days', days, 'revision', revision, 'by', (select email from public.users where id = updated_by), 'stamped', created_at is not null and updated_at is not null) order by scope_key)
            from public.telemetry_retention_settings),
        'floors', (select json_agg(json_build_object('organization', (select slug from public.organizations where id = organization_id), 'days', days) order by days)
            from public.telemetry_retention_floors),
        'activity', (select json_agg(json_build_object('event', event, 'organization', (select slug from public.organizations where id = organization_id),
            'subject_type', subject_type, 'subject_uuid', subject_uuid, 'subject_name', subject_name, 'causer', (select email from public.users where id = causer_id),
            'properties', properties) order by id) from public.activity_log where event = 'telemetry.retention.updated'),
        'outbox', (select json_agg(json_build_object('type', type, 'payload', payload, 'stamped', created_at is not null) order by id)
            from public.device_outbox where type = 'settings.retention.changed.v1')
    )::text as effects
    SQL;
$examples['retention.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $retentionEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($retentionEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

DB::table('platform_role_permission')->where('platform_role_id', $managers->getKey())
    ->whereIn('permission_id', Permission::query()->where('name', PlatformAdministrationPermission::MANAGE_RETENTION->value)->pluck('id'))->delete();
DB::table('billing_allowance_overrides')->where('kind', 'retention_days')->where('note', 'recorded')->delete();
DB::table('telemetry_retention_floors')->delete();
DB::table('telemetry_retention_settings')->delete();
DB::table('device_outbox')->where('type', 'settings.retention.changed.v1')->delete();
DB::table('activity_log')->whereIn('event', ['retention.cleanup', 'telemetry.retention.updated'])->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ---------------------------------------- the billing catalog, for the platform */

// Tax rates, the operator's billing settings and plans (spec 041, T078, Part 13a):
// Mona manages organizations, so she runs billing. Three groups, each replayed in
// order from the template on its own: what one group changes is undone before the
// next. Growth is Acme Group's plan, Basic is Beacon Holdings' (an account nobody
// owns), Legacy was Beacon's once and is archived, Spare was never assigned.
$billingOrders = [];
$billingSince = \Carbon\CarbonImmutable::now()->subSecond();
// The places in a body that hold a time made while recording: Laravel's dates, a
// resource's ISO 8601 text, or PostgreSQL's own text.
$billingMoments = static function (mixed $body, string $at = '') use (&$billingMoments, $billingSince): array {
    $found = [];
    if (is_object($body) || is_array($body)) {
        foreach ((array) $body as $key => $value) {
            $found = [...$found, ...$billingMoments($value, $at === '' ? (string) $key : $at.'.'.$key)];
        }

        return $found;
    }
    if (is_string($body) && preg_match('/^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}/', $body) === 1) {
        try {
            if (\Carbon\CarbonImmutable::parse($body)->greaterThanOrEqualTo($billingSince)) {
                $found[] = $at;
            }
        } catch (Throwable) {
        }
    }

    return $found;
};
$billingStep = static function (string $group, string $name, object $session, string $method, string $path, ?array $body, int $status) use (&$billingOrders, &$examples, $expect, $billingMoments): void {
    $expect($session->send($name, $method, $path, $body), $status, $name);
    $billingOrders[$group][] = $name;
    $moments = $billingMoments($examples[$name]['response']['body']);
    if ($moments !== []) {
        $examples[$name]['moments'] = $moments;
    }
    // A new row's UUID is made while answering; PHP lists a shortening's organizations
    // in no order (RetentionGuard reads them without one).
    $answer = $examples[$name]['response']['body'];
    if ($status === 201 && is_object($answer) && isset($answer->data->uuid)) {
        $examples[$name]['generated'] = ['data.uuid'];
    }
    if ($status === 409 && is_object($answer) && isset($answer->retention->organizations)) {
        $examples[$name]['unordered'] = ['retention.organizations'];
    }
};
$billingSQL = static function (string $name, string $sql) use (&$examples): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
};
$billingEffects = static function (string $name, string $sql) use (&$examples): void {
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($sql)->effects, false, 512, JSON_THROW_ON_ERROR)]];
};
$billingKeepOrder = static function (string $group) use (&$examples, &$billingOrders): void {
    $examples[$group.'.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $billingOrders[$group], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
};
$billingPeople = static function (string $group) use ($browser, $admin, $manager, $managerSecret, $authenticator, $codesUsed, $billingStep, $twoStepPath): array {
    $guest = $browser();
    $asha = $browser();
    $asha->signIn($group.'.login.admin', $admin->email);
    $codesUsed();
    $mona = $browser();
    $mona->signIn($group.'.login.manager', $manager->email);
    $billingStep($group, $group.'.login.manager.two-step', $mona, 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($managerSecret)], 200);

    return [$guest, $asha, $mona];
};
const BILLING_NOBODY = '0b1a0000-0000-4000-8000-00000000dead';

/* tax rates */

$billingSQL('billing-tax.setup', <<<'SQL'
    insert into public.billing_tax_rates (id, uuid, name, basis_points, archived_at, created_at, updated_at) values
        (9201, '0b1a0000-0000-4000-8000-000000009201', 'GST', 500, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
        (9202, '0b1a0000-0000-4000-8000-000000009202', 'Old VAT', 2000, '2026-02-01 09:00:00+00', '2026-01-02 09:00:00+00', '2026-02-01 09:00:00+00'),
        (9203, '0b1a0000-0000-4000-8000-000000009203', 'Exempt', 0, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
    SQL);
$taxRates = '/api/v1/admin/billing/tax-rates';
$taxRate = static fn (string $uuid, string $more = ''): string => '/api/v1/admin/billing/tax-rates/'.$uuid.$more;
[$guest, $asha, $mona] = $billingPeople('billing-tax');
$billingStep('billing-tax', 'billing-tax.index.guest', $guest, 'GET', $taxRates, null, 401);
$billingStep('billing-tax', 'billing-tax.store.guest', $guest, 'POST', $taxRates, ['name' => 'VAT', 'basis_points' => 2000], 401);
$billingStep('billing-tax', 'billing-tax.index.admin', $asha, 'GET', $taxRates, null, 403);
$billingStep('billing-tax', 'billing-tax.store.admin', $asha, 'POST', $taxRates, ['name' => 'VAT', 'basis_points' => 2000], 403);
$billingStep('billing-tax', 'billing-tax.update.admin', $asha, 'PATCH', $taxRate('0b1a0000-0000-4000-8000-000000009201'), ['basis_points' => 1], 403);
$billingStep('billing-tax', 'billing-tax.update.admin.unknown', $asha, 'PATCH', $taxRate(BILLING_NOBODY), ['basis_points' => 1], 404);
$billingStep('billing-tax', 'billing-tax.archive.admin', $asha, 'POST', $taxRate('0b1a0000-0000-4000-8000-000000009201', '/archive'), null, 403);
$billingStep('billing-tax', 'billing-tax.index', $mona, 'GET', $taxRates, null, 200);
foreach (['empty' => [], 'blank' => ['name' => '  ', 'basis_points' => ''], 'long' => ['name' => str_repeat('n', 101), 'basis_points' => 10001],
    'negative' => ['name' => 'Negative', 'basis_points' => -1], 'text' => ['name' => 'Text', 'basis_points' => 'many'], 'fraction' => ['name' => 'Fraction', 'basis_points' => 12.5],
    'list' => ['name' => ['VAT'], 'basis_points' => [1]], 'taken' => ['name' => 'GST', 'basis_points' => 700], 'taken-archived' => ['name' => 'Old VAT', 'basis_points' => 700]] as $case => $body) {
    $billingStep('billing-tax', "billing-tax.store.check.{$case}", $mona, 'POST', $taxRates, $body, 422);
}
$billingStep('billing-tax', 'billing-tax.store', $mona, 'POST', $taxRates, ['name' => 'Reduced rate', 'basis_points' => 1250], 201);
$billingStep('billing-tax', 'billing-tax.store.text-number', $mona, 'POST', $taxRates, ['name' => 'Text number', 'basis_points' => '300'], 201);
$reduced = (string) DB::table('billing_tax_rates')->where('name', 'Reduced rate')->value('uuid');
$billingStep('billing-tax', 'billing-tax.update.unknown', $mona, 'PATCH', $taxRate(BILLING_NOBODY), ['basis_points' => 1], 404);
$billingStep('billing-tax', 'billing-tax.update.not-a-uuid', $mona, 'PATCH', $taxRate('gst'), ['basis_points' => 1], 404);
foreach (['blank' => ['name' => ''], 'text' => ['basis_points' => 'x'], 'large' => ['name' => str_repeat('n', 101), 'basis_points' => 10001], 'taken' => ['name' => 'GST']] as $case => $body) {
    $billingStep('billing-tax', "billing-tax.update.check.{$case}", $mona, 'PATCH', $taxRate($reduced), $body, 422);
}
$billingStep('billing-tax', 'billing-tax.update.own-name', $mona, 'PATCH', $taxRate($reduced), ['name' => 'Reduced rate', 'basis_points' => 1300], 200);
$billingStep('billing-tax', 'billing-tax.update.rename', $mona, 'PATCH', $taxRate($reduced), ['name' => 'Lower rate'], 200);
$billingStep('billing-tax', 'billing-tax.update.nothing', $mona, 'PATCH', $taxRate($reduced), [], 200);
$billingStep('billing-tax', 'billing-tax.update.archived', $mona, 'PATCH', $taxRate('0b1a0000-0000-4000-8000-000000009202'), ['basis_points' => 1900], 200);
$billingStep('billing-tax', 'billing-tax.archive', $mona, 'POST', $taxRate($reduced, '/archive'), null, 200);
$billingStep('billing-tax', 'billing-tax.archive.again', $mona, 'POST', $taxRate($reduced, '/archive'), null, 200);
$billingStep('billing-tax', 'billing-tax.archive.unknown', $mona, 'POST', $taxRate(BILLING_NOBODY, '/archive'), null, 404);
$billingStep('billing-tax', 'billing-tax.index.after', $mona, 'GET', $taxRates, null, 200);
$billingEffects('billing-tax.effects', <<<'SQL'
    select json_build_object(
        'rates', (select json_agg(json_build_object('name', name, 'basis_points', basis_points, 'archived', archived_at is not null,
            'stamped', created_at is not null and updated_at is not null) order by name) from public.billing_tax_rates),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'organization', organization_id, 'subject_type', subject_type,
            'subject_name', subject_name, 'subject', (select name from public.billing_tax_rates where uuid = subject_uuid),
            'causer', (select email from public.users where id = causer_id), 'properties', properties, 'changes', attribute_changes) order by id), '[]')
            from public.activity_log where event like 'billing_tax_rate.%')
    )::text as effects
    SQL);
$billingKeepOrder('billing-tax');
DB::table('billing_tax_rates')->delete();
DB::table('activity_log')->where('event', 'like', 'billing_tax_rate.%')->delete();

/* billing settings */

$billingSettings = '/api/v1/admin/billing/settings';
$billingFilled = ['revision' => 0, 'legal_name' => 'Example Operator Ltd', 'address' => "1 Example Street\nExample City", 'tax_registration_number' => 'TAX-123',
    'invoice_footer' => 'Thank you.', 'invoice_prefix' => 'EX-', 'credit_note_prefix' => 'EXC-'];
[$guest, $asha, $mona] = $billingPeople('billing-settings');
$billingStep('billing-settings', 'billing-settings.show.guest', $guest, 'GET', $billingSettings, null, 401);
$billingStep('billing-settings', 'billing-settings.update.guest', $guest, 'PUT', $billingSettings, $billingFilled, 401);
$billingStep('billing-settings', 'billing-settings.show.admin', $asha, 'GET', $billingSettings, null, 403);
$billingStep('billing-settings', 'billing-settings.update.admin', $asha, 'PUT', $billingSettings, $billingFilled, 403);
$billingStep('billing-settings', 'billing-settings.show', $mona, 'GET', $billingSettings, null, 200);
foreach (['empty' => [], 'text' => ['revision' => 'first', 'legal_name' => null, 'address' => null, 'tax_registration_number' => null, 'invoice_footer' => null,
    'invoice_prefix' => 'INV 1', 'credit_note_prefix' => 'CN#'], 'long' => ['revision' => -1, 'legal_name' => str_repeat('l', 256), 'address' => str_repeat('a', 2001),
    'tax_registration_number' => str_repeat('t', 65), 'invoice_footer' => str_repeat('f', 2001), 'invoice_prefix' => str_repeat('I', 17), 'credit_note_prefix' => ''],
    'lists' => ['revision' => [0], 'legal_name' => ['x'], 'address' => 5, 'tax_registration_number' => true, 'invoice_footer' => null, 'invoice_prefix' => ['INV-'], 'credit_note_prefix' => 7]] as $case => $body) {
    $billingStep('billing-settings', "billing-settings.update.check.{$case}", $mona, 'PUT', $billingSettings, $body, 422);
}
$billingStep('billing-settings', 'billing-settings.update.stale', $mona, 'PUT', $billingSettings, [...$billingFilled, 'revision' => 4], 409);
$billingStep('billing-settings', 'billing-settings.update', $mona, 'PUT', $billingSettings, [...$billingFilled, 'currency' => 'EUR'], 200);
$billingStep('billing-settings', 'billing-settings.update.same', $mona, 'PUT', $billingSettings, [...$billingFilled, 'revision' => '1'], 200);
$billingStep('billing-settings', 'billing-settings.update.cleared', $mona, 'PUT', $billingSettings, ['revision' => 2, 'legal_name' => null, 'address' => '', 'tax_registration_number' => ' TAX-9 ',
    'invoice_footer' => null, 'invoice_prefix' => 'A/B_c-1', 'credit_note_prefix' => 'CN-'], 200);
$billingStep('billing-settings', 'billing-settings.show.after', $mona, 'GET', $billingSettings, null, 200);
$billingEffects('billing-settings.effects', <<<'SQL'
    select json_build_object(
        'settings', (select json_build_object('legal_name', legal_name, 'address', address, 'tax_registration_number', tax_registration_number,
            'invoice_footer', invoice_footer, 'invoice_prefix', invoice_prefix, 'credit_note_prefix', credit_note_prefix, 'revision', revision,
            'by', (select email from public.users where id = updated_by), 'stamped', updated_at is not null) from public.billing_settings where id = 1),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'organization', organization_id, 'subject_type', subject_type,
            'subject_uuid', subject_uuid, 'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id), '[]')
            from public.activity_log where event = 'billing_settings.updated')
    )::text as effects
    SQL);
$billingKeepOrder('billing-settings');
DB::table('billing_settings')->where('id', 1)->update(['legal_name' => null, 'address' => null, 'tax_registration_number' => null, 'invoice_footer' => null,
    'invoice_prefix' => 'INV-', 'credit_note_prefix' => 'CN-', 'revision' => 0, 'updated_by' => null, 'updated_at' => null]);
DB::table('activity_log')->where('event', 'billing_settings.updated')->delete();

/* plans */

$billingSQL('billing-plans.setup', <<<'SQL'
    do $$
    declare
        acme_group bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
        beacon_holdings bigint := (select billing_account_id from public.organizations where slug = 'beacon-labs');
        this_month date := date_trunc('month', now() at time zone 'UTC')::date;
    begin
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9301, '0b1a0000-0000-4000-8000-000000009301', 'Growth', 'For growing fleets', null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            (9302, '0b1a0000-0000-4000-8000-000000009302', 'Basic', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            (9303, '0b1a0000-0000-4000-8000-000000009303', 'Legacy', 'Before 2026', '2026-02-01 00:00:00+00', '2025-06-01 10:00:00+00', '2026-02-01 00:00:00+00'),
            (9304, '0b1a0000-0000-4000-8000-000000009304', 'Spare', null, null, '2026-01-04 10:00:00+00', '2026-01-04 10:00:00+00');
        insert into public.billing_plan_allowances (billing_plan_id, kind, value) values
            (9301, 'devices', 10), (9301, 'alerts', 500), (9301, 'retention_days', 400), (9301, 'branding', 1), (9301, 'data_points', null),
            (9302, 'devices', 3), (9302, 'retention_days', 400), (9302, 'sms', 0),
            (9303, 'organizations', 2);
        insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at) values
            (9301, '2026-01-01', 3900, 5, 150, 1000000, '2026-01-03 10:00:00+00'),
            (9301, this_month, 4900, 5, 200, 1000000, '2026-01-03 10:00:00+00'),
            (9301, (this_month + interval '1 month')::date, 5900, 7, 200, 500000, '2026-01-03 10:00:00+00'),
            (9303, '2025-06-01', 1000, 0, 0, 1000000, '2025-06-01 10:00:00+00');
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at, end_reason) values
            ('0b1a0000-0000-4000-8000-000000009311', acme_group, 9301, 'paid', '2026-01-05 08:00:00+00', null, null),
            ('0b1a0000-0000-4000-8000-000000009312', beacon_holdings, 9303, 'paid', '2025-07-01 08:00:00+00', '2026-01-06 08:00:00+00', 'plan_changed'),
            ('0b1a0000-0000-4000-8000-000000009313', beacon_holdings, 9302, 'paid', '2026-01-06 08:00:00+00', null, null);
        insert into public.activity_log (log_name, description, event, subject_type, subject_id, subject_uuid, subject_name, causer_type, causer_id, properties, created_at, updated_at)
            select 'default', 'billing_plan.created', 'billing_plan.created', 'App\Domain\Billing\Models\BillingPlan', 9301, '0b1a0000-0000-4000-8000-000000009301', 'Growth',
                'App\Domain\Shared\Models\User', id, '{"name": "Growth", "allowances": {"alerts": 500, "devices": 10, "branding": 1, "data_points": null, "retention_days": 400}}',
                '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00' from public.users where email = 'super@example.test';
        insert into public.activity_log (log_name, description, event, subject_type, subject_id, subject_uuid, subject_name, properties, created_at, updated_at) values
            ('default', 'billing_plan.prices_set', 'billing_plan.prices_set', 'App\Domain\Billing\Models\BillingPlan', 9301, '0b1a0000-0000-4000-8000-000000009301', 'Growth',
                '{"effective_from": "2026-02-01", "from": {"base_price": 3900, "alert_overage_price": 5, "data_point_overage_price": 150, "data_point_block_size": 1000000},
                  "to": {"base_price": 490050, "alert_overage_price": 5, "data_point_overage_price": 200, "data_point_block_size": 2500000}}',
                '2026-01-04 10:00:00+00', '2026-01-04 10:00:00+00'),
            ('default', 'billing_plan.updated', 'billing_plan.updated', 'App\Domain\Billing\Models\BillingPlan', 9301, '0b1a0000-0000-4000-8000-000000009301', 'Growth',
                '{"changes": {"description": {"from": null, "to": "For growing fleets"}}, "allowances": {"sms": {"from": 5}, "branding": {"from": 0, "to": 1}, "devices": {"from": null, "to": 10}}}',
                '2026-01-04 10:00:00+00', '2026-01-04 10:00:00+00');
    end
    $$
    SQL);
$billingPlans = '/api/v1/admin/billing-plans';
$billingPlan = static fn (string $uuid, string $more = ''): string => '/api/v1/admin/billing-plans/'.$uuid.$more;
$growth = '0b1a0000-0000-4000-8000-000000009301';
$basic = '0b1a0000-0000-4000-8000-000000009302';
$legacy = '0b1a0000-0000-4000-8000-000000009303';
$spare = '0b1a0000-0000-4000-8000-000000009304';
[$guest, $asha, $mona] = $billingPeople('billing-plans');
$billingStep('billing-plans', 'billing-plans.index.guest', $guest, 'GET', $billingPlans, null, 401);
$billingStep('billing-plans', 'billing-plans.store.guest', $guest, 'POST', $billingPlans, ['name' => 'Guest plan'], 401);
$billingStep('billing-plans', 'billing-plans.index.admin', $asha, 'GET', $billingPlans, null, 403);
$billingStep('billing-plans', 'billing-plans.show.admin', $asha, 'GET', $billingPlan($growth), null, 403);
$billingStep('billing-plans', 'billing-plans.show.admin.unknown', $asha, 'GET', $billingPlan(BILLING_NOBODY), null, 404);
$billingStep('billing-plans', 'billing-plans.update.admin', $asha, 'PATCH', $billingPlan($growth), ['name' => 'Mine'], 403);
$billingStep('billing-plans', 'billing-plans.destroy.admin', $asha, 'DELETE', $billingPlan($spare), null, 403);
$billingStep('billing-plans', 'billing-plans.prices.admin', $asha, 'PUT', $billingPlan($growth, '/prices'), ['base_price' => 1, 'alert_overage_price' => 1, 'data_point_overage_price' => 1, 'data_point_block_size' => 1], 403);
$billingStep('billing-plans', 'billing-plans.archive.admin', $asha, 'POST', $billingPlan($growth, '/archive'), null, 403);
$billingStep('billing-plans', 'billing-plans.restore.admin', $asha, 'POST', $billingPlan($legacy, '/restore'), null, 403);
foreach (['all' => '', 'search' => '?search=%20GRO%20', 'current' => '?archived=0', 'archived' => '?archived=1', 'page' => '?per_page=1&page=2', 'large' => '?per_page=500',
    'small' => '?per_page=0&search=', 'nothing' => '?search=nobody'] as $case => $query) {
    $billingStep('billing-plans', "billing-plans.index.{$case}", $mona, 'GET', $billingPlans.$query, null, 200);
}
foreach (['archived' => '?archived=2', 'per-page' => '?per_page=many', 'search' => '?search[]=a', 'long' => '?search='.str_repeat('s', 256)] as $case => $query) {
    $billingStep('billing-plans', "billing-plans.index.check.{$case}", $mona, 'GET', $billingPlans.$query, null, 422);
}
foreach (['growth' => $growth, 'basic' => $basic, 'legacy' => $legacy, 'spare' => $spare] as $case => $uuid) {
    $billingStep('billing-plans', "billing-plans.show.{$case}", $mona, 'GET', $billingPlan($uuid), null, 200);
}
$billingStep('billing-plans', 'billing-plans.show.unknown', $mona, 'GET', $billingPlan(BILLING_NOBODY), null, 404);
$billingStep('billing-plans', 'billing-plans.show.not-a-uuid', $mona, 'GET', $billingPlan('growth'), null, 404);
foreach (['empty' => [], 'long' => ['name' => str_repeat('p', 121), 'description' => str_repeat('d', 2001)], 'blank' => ['name' => '   ', 'description' => 5],
    'allowances-text' => ['name' => 'Text', 'allowances' => 'many'], 'allowances-unknown' => ['name' => 'Unknown', 'allowances' => ['alerts' => 1, 'seats' => 4]],
    'allowances-list' => ['name' => 'List', 'allowances' => [1, 2]],
    'allowances-values' => ['name' => 'Values', 'allowances' => ['alerts' => 'x', 'sms' => -1, 'devices' => 1.5, 'data_points' => 1000000000001, 'retention_days' => null,
        'organizations' => 100001, 'branding' => 2, 'custom_domain' => null, 'hide_powered_by' => '1']],
    'retention-zero' => ['name' => 'Zero', 'allowances' => ['retention_days' => 0, 'organizations' => '0']],
    'taken' => ['name' => ' growth ', 'allowances' => ['alerts' => 'x']], 'taken-archived' => ['name' => 'LEGACY']] as $case => $body) {
    $billingStep('billing-plans', "billing-plans.store.check.{$case}", $mona, 'POST', $billingPlans, $body, 422);
}
$billingStep('billing-plans', 'billing-plans.store', $mona, 'POST', $billingPlans, ['name' => 'Pilot', 'description' => 'Trial customers',
    'allowances' => ['retention_days' => 30, 'devices' => '5', 'alerts' => null, 'custom_domain' => 1, 'hide_powered_by' => 0]], 201);
$pilot = (string) DB::table('billing_plans')->where('name', 'Pilot')->value('uuid');
$billingStep('billing-plans', 'billing-plans.store.bare', $mona, 'POST', $billingPlans, ['name' => 'Bare', 'description' => null], 201);
$bare = (string) DB::table('billing_plans')->where('name', 'Bare')->value('uuid');
$billingStep('billing-plans', 'billing-plans.store.empty-allowances', $mona, 'POST', $billingPlans, ['name' => 'Empty', 'allowances' => []], 201);
$billingStep('billing-plans', 'billing-plans.show.pilot', $mona, 'GET', $billingPlan($pilot), null, 200);
$billingStep('billing-plans', 'billing-plans.update.unknown', $mona, 'PATCH', $billingPlan(BILLING_NOBODY), ['name' => 'Nobody'], 404);
foreach (['blank' => ['name' => ''], 'confirm' => ['confirm_affected' => -1, 'confirm_retention' => 'maybe'], 'confirm-text' => ['confirm_affected' => 'one'],
    'allowances' => ['allowances' => ['devices' => 'x', 'retention_days' => null]], 'taken' => ['name' => 'GROWTH'], 'null-name' => ['name' => null]] as $case => $body) {
    $billingStep('billing-plans', "billing-plans.update.check.{$case}", $mona, 'PATCH', $billingPlan($pilot), $body, 422);
}
$billingStep('billing-plans', 'billing-plans.update.rename', $mona, 'PATCH', $billingPlan($pilot), ['name' => 'Pilot plus', 'description' => null], 200);
$billingStep('billing-plans', 'billing-plans.update.own-name', $mona, 'PATCH', $billingPlan($pilot), ['name' => 'pilot PLUS'], 200);
$billingStep('billing-plans', 'billing-plans.update.same', $mona, 'PATCH', $billingPlan($pilot), ['name' => 'pilot PLUS', 'description' => null,
    'allowances' => ['retention_days' => 30, 'devices' => 5, 'alerts' => null, 'custom_domain' => 1, 'hide_powered_by' => 0]], 200);
$billingStep('billing-plans', 'billing-plans.update.defaults', $mona, 'PATCH', $billingPlan($pilot), ['allowances' => []], 200);
$growthAllowances = ['devices' => 20, 'alerts' => 500, 'retention_days' => 400, 'branding' => 1, 'data_points' => null];
$billingStep('billing-plans', 'billing-plans.update.affected', $mona, 'PATCH', $billingPlan($growth), ['allowances' => $growthAllowances], 409);
$billingStep('billing-plans', 'billing-plans.update.affected.wrong', $mona, 'PATCH', $billingPlan($growth), ['name' => 'Growth 2', 'allowances' => $growthAllowances, 'confirm_affected' => 2], 409);
$billingStep('billing-plans', 'billing-plans.update.affected.unchanged', $mona, 'PATCH', $billingPlan($growth), ['allowances' => [...$growthAllowances, 'devices' => 10]], 200);
$billingStep('billing-plans', 'billing-plans.update.affected.confirmed', $mona, 'PATCH', $billingPlan($growth), ['allowances' => $growthAllowances, 'confirm_affected' => '1'], 200);
$billingStep('billing-plans', 'billing-plans.update.retention', $mona, 'PATCH', $billingPlan($basic), ['allowances' => ['devices' => 3, 'retention_days' => 100, 'sms' => 0], 'confirm_affected' => 1], 409);
$examples['billing-plans.update.retention']['moments'] = ['retention.deletion_from'];
$billingStep('billing-plans', 'billing-plans.update.retention.longer', $mona, 'PATCH', $billingPlan($basic), ['allowances' => ['devices' => 3, 'retention_days' => 500, 'sms' => 0], 'confirm_affected' => 1], 200);
$billingStep('billing-plans', 'billing-plans.update.retention.confirmed', $mona, 'PATCH', $billingPlan($basic),
    ['allowances' => ['devices' => 3, 'retention_days' => 100, 'sms' => 0], 'confirm_affected' => 1, 'confirm_retention' => true], 200);
foreach (['empty' => [], 'text' => ['base_price' => 'x', 'alert_overage_price' => 1.5, 'data_point_overage_price' => [1], 'data_point_block_size' => 'many'],
    'range' => ['base_price' => -1, 'alert_overage_price' => 1000000000001, 'data_point_overage_price' => 0, 'data_point_block_size' => 0],
    'block' => ['base_price' => 0, 'alert_overage_price' => 0, 'data_point_overage_price' => 0, 'data_point_block_size' => 1000000001]] as $case => $body) {
    $billingStep('billing-plans', "billing-plans.prices.check.{$case}", $mona, 'PUT', $billingPlan($growth, '/prices'), $body, 422);
}
$billingStep('billing-plans', 'billing-plans.prices.unknown', $mona, 'PUT', $billingPlan(BILLING_NOBODY, '/prices'), ['base_price' => 1, 'alert_overage_price' => 1, 'data_point_overage_price' => 1, 'data_point_block_size' => 1], 404);
$billingStep('billing-plans', 'billing-plans.prices.growth', $mona, 'PUT', $billingPlan($growth, '/prices'), ['base_price' => 6900, 'alert_overage_price' => '7', 'data_point_overage_price' => 250, 'data_point_block_size' => 500000], 200);
$billingStep('billing-plans', 'billing-plans.prices.pilot', $mona, 'PUT', $billingPlan($pilot, '/prices'), ['base_price' => 123456789, 'alert_overage_price' => 0, 'data_point_overage_price' => 1, 'data_point_block_size' => 1234567], 200);
$billingStep('billing-plans', 'billing-plans.prices.back', $mona, 'PUT', $billingPlan($pilot, '/prices'), ['base_price' => 0, 'alert_overage_price' => 0, 'data_point_overage_price' => 0, 'data_point_block_size' => 1000000], 200);
$billingStep('billing-plans', 'billing-plans.show.growth.after', $mona, 'GET', $billingPlan($growth), null, 200);
$billingStep('billing-plans', 'billing-plans.show.basic.after', $mona, 'GET', $billingPlan($basic), null, 200);
$billingStep('billing-plans', 'billing-plans.archive', $mona, 'POST', $billingPlan($pilot, '/archive'), null, 200);
$billingStep('billing-plans', 'billing-plans.archive.again', $mona, 'POST', $billingPlan($pilot, '/archive'), null, 200);
$billingStep('billing-plans', 'billing-plans.restore', $mona, 'POST', $billingPlan($pilot, '/restore'), null, 200);
$billingStep('billing-plans', 'billing-plans.restore.again', $mona, 'POST', $billingPlan($pilot, '/restore'), null, 200);
$billingStep('billing-plans', 'billing-plans.archive.unknown', $mona, 'POST', $billingPlan(BILLING_NOBODY, '/archive'), null, 404);
$billingStep('billing-plans', 'billing-plans.restore.unknown', $mona, 'POST', $billingPlan(BILLING_NOBODY, '/restore'), null, 404);
$billingStep('billing-plans', 'billing-plans.destroy.assigned', $mona, 'DELETE', $billingPlan($legacy), null, 409);
$billingStep('billing-plans', 'billing-plans.destroy', $mona, 'DELETE', $billingPlan($bare), null, 204);
$billingStep('billing-plans', 'billing-plans.destroy.again', $mona, 'DELETE', $billingPlan($bare), null, 404);
$billingStep('billing-plans', 'billing-plans.show.pilot.after', $mona, 'GET', $billingPlan($pilot), null, 200);
$billingStep('billing-plans', 'billing-plans.index.after', $mona, 'GET', $billingPlans, null, 200);
$billingEffects('billing-plans.effects', <<<'SQL'
    select json_build_object(
        'plans', (select json_agg(json_build_object('name', name, 'description', description, 'archived', archived_at is not null,
            'stamped', created_at is not null and updated_at is not null,
            'allowances', (select coalesce(json_object_agg(kind, value order by kind), '{}') from public.billing_plan_allowances where billing_plan_id = plan.id),
            'prices', (select coalesce(json_agg(json_build_object('from', effective_from - date_trunc('month', now() at time zone 'UTC')::date, 'base', base_price,
                'alert', alert_overage_price, 'data_points', data_point_overage_price, 'block', data_point_block_size,
                'by', (select email from public.users where id = set_by)) order by effective_from), '[]') from public.billing_plan_prices where billing_plan_id = plan.id),
            'accounts', (select count(*) from public.billing_plan_assignments where billing_plan_id = plan.id)) order by name) from public.billing_plans plan),
        'floors', (select coalesce(json_agg(json_build_object('organization', (select slug from public.organizations where id = organization_id), 'days', days,
            'reason', reason, 'until', until::date - current_date) order by organization_id), '[]') from public.telemetry_retention_floors),
        'peaks', (select coalesce(json_agg(json_build_object('account', (select name from public.billing_accounts where id = billing_account_id),
            'this_month', month = date_trunc('month', now() at time zone 'UTC')::date, 'peak', peak) order by billing_account_id), '[]') from public.billing_device_peaks),
        'notices', (select count(*) from public.billing_notices),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'organization', organization_id, 'subject_type', subject_type,
            'subject_name', subject_name, 'subject', (select name from public.billing_plans where uuid = subject_uuid), 'kept_uuid', subject_uuid is not null,
            'causer', (select email from public.users where id = causer_id), 'properties', properties, 'changes', attribute_changes) order by id), '[]')
            from public.activity_log where event like 'billing_plan.%' and created_at > '2026-06-01')
    )::text as effects
    SQL);
$billingKeepOrder('billing-plans');
DB::table('billing_plan_assignments')->whereIn('billing_plan_id', [9301, 9302, 9303])->delete();
DB::table('billing_plans')->delete();
DB::table('telemetry_retention_floors')->delete();
DB::table('billing_device_peaks')->delete();
DB::table('activity_log')->where('event', 'like', 'billing_plan.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $manager->getKey()])->delete();

/* ------------------------------------------- what the device runtime asks and collects */

// The runtime's own routes (spec 041, T062, T063): the snapshot it reconciles against and
// the outbox it claims and acknowledges. VAV 11 waits for an activation that keeps its
// source's last readings, Harbour Shop has a grace floor running, and the outbox holds
// one row of each kind. All of it is undone afterwards.
const RUNTIME = ['Authorization' => 'Bearer recorded-runtime-token-0123456789'];
const OUTBOX_FREE = '00000000-0000-4000-8000-0000000000a1';
const OUTBOX_LAPSED = '00000000-0000-4000-8000-0000000000a2';
const OUTBOX_HELD = '00000000-0000-4000-8000-0000000000a3';
const OUTBOX_PUBLISHED = '00000000-0000-4000-8000-0000000000a4';
const OUTBOX_HELD_TOO = '00000000-0000-4000-8000-0000000000a5';
const LEASE_HELD = '00000000-0000-4000-8000-0000000000b3';
const LEASE_OTHER = '00000000-0000-4000-8000-0000000000bf';
$runtimeSetup = <<<'SQL'
    do $$
    declare
        vav bigint := (select id from public.devices where code = 'vav-11');
        configuration uuid := '00000000-0000-4000-8000-0000000000c1';
        installation uuid := (select uuid from public.device_installations where device_id = (select id from public.devices where code = 'vav-11'));
    begin
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
            select configuration, vav, device_profile_artifact_id, 2, repeat('c', 64),
                jsonb_build_object('device_uuid', (select uuid from public.devices where id = vav), 'adapter', jsonb_build_object('installation_uuid', installation),
                    'metrics', '{}'::jsonb, 'rules', '[]'::jsonb, 'scale', 2.0),
                '2026-01-10 09:00:00+00'
              from public.device_adapters where name = 'Building server';
        update public.devices set deployment_status = 'pending', desired_configuration_uuid = configuration, deployment_generation = 2 where id = vav;
        insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, configuration_uuid, status, created_at)
            values ('00000000-0000-4000-8000-0000000000d1', vav, 'active', 'activate', 1, 2, configuration, 'pending', '2026-01-10 09:00:00+00');
        update public.device_installations set keeps_last_readings = true where device_id = vav;
        update public.device_discovery_candidates set metrics = '[
            {"name": "temperature", "datatype": "Double", "value": 21.5, "timestamp": "2098-06-01T00:00:00Z"},
            {"name": "humidity", "datatype": "Double"},
            {"name": "old", "datatype": "Int32", "value": 1, "timestamp": "2001-01-01T00:00:00Z"},
            {"name": "setpoint", "datatype": "Double", "value": 20, "timestamp": "2097-01-01T00:00:00.000Z", "timestamp_source": "receipt"}]'
          where id = (select device_discovery_candidate_id from public.devices where id = vav);
        update public.device_adapter_candidates set preview = '{"observedAt": "2098-01-01T10:30:00+05:30", "metrics": [
            {"name": "temperature", "datatype": "Double", "value": 19},
            {"name": "setpoint", "datatype": "Double", "value": 22.0},
            {"name": "pressure", "datatype": "Float", "value": 1.25},
            {"name": "unread", "datatype": "Double"}]}'
          where id = (select device_adapter_candidate_id from public.device_installations where device_id = vav);
        insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
            select id, 700, '2099-01-01 00:00:00+00', 'billing_change', '2026-01-01 00:00:00+00' from public.organizations where slug = 'harbour-shop';
        insert into public.device_outbox (uuid, type, payload, lease_token, leased_until, published_at, created_at) values
            ('00000000-0000-4000-8000-0000000000a1', 'device.activate.v1', '{"device_uuid": "00000000-0000-4000-8000-0000000000e1", "definition": {"metrics": {}, "rules": []}, "scale": 1.0}', null, null, null, '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000000a2', 'device.deactivate.v1', '{}', '00000000-0000-4000-8000-0000000000b2', '2000-01-01 00:00:00+00', null, '2026-01-10 09:00:01+00'),
            ('00000000-0000-4000-8000-0000000000a3', 'device.command.v1', '{"value": true}', '00000000-0000-4000-8000-0000000000b3', '2099-01-01 00:00:00+00', null, '2026-01-10 09:00:02+00'),
            ('00000000-0000-4000-8000-0000000000a4', 'device.command.v1', '{"value": 1}', '00000000-0000-4000-8000-0000000000b4', null, '2026-01-10 09:00:03+00', '2026-01-10 09:00:03+00'),
            ('00000000-0000-4000-8000-0000000000a5', 'device.command.v1', '{"value": null}', '00000000-0000-4000-8000-0000000000b5', '2099-01-01 00:00:00+00', null, '2026-01-10 09:00:04+00');
    end
    $$
    SQL;
DB::unprepared($runtimeSetup);
$examples['runtime.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $runtimeSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$runtime = $browser();
$asked = '/api/internal/devices';

$expect($runtime->send('runtime.state.guest', 'GET', $asked.'/state', null, []), 401, 'the snapshot without a token');
$expect($runtime->send('runtime.state.wrong', 'GET', $asked.'/state', null, ['Authorization' => 'Bearer recorded-runtime-token-012345678X']), 401, 'the snapshot with another token');
$expect($runtime->send('runtime.state', 'GET', $asked.'/state', null, RUNTIME), 200, 'the snapshot');
$examples['runtime.state']['moments'] = ['retention.*.cutoff'];
// The snapshot's lists come in no order: they are compared as sets.
$examples['runtime.state']['unordered'] = ['connections', 'devices', 'retention'];

$expect($runtime->send('runtime.claim.guest', 'POST', $asked.'/outbox/claim', [], []), 401, 'a claim without a token');
$expect($runtime->send('runtime.claim', 'POST', $asked.'/outbox/claim', [], RUNTIME), 200, 'a claim');
$examples['runtime.claim']['generated'] = ['data.*.lease_token'];
$leases = array_column($examples['runtime.claim']['response']['body']->data, 'lease_token', 'uuid');
$expect(count($leases), 2, 'the rows a claim takes');
$expect($runtime->send('runtime.claim.again', 'POST', $asked.'/outbox/claim', null, RUNTIME), 200, 'a claim with nothing left');

$one = static fn (string $uuid): string => "/api/internal/devices/outbox/{$uuid}/ack";
$expect($runtime->send('runtime.ack.guest', 'POST', $one(OUTBOX_FREE), ['lease_token' => LEASE_OTHER], []), 401, 'an acknowledgement without a token');
foreach (['empty' => [], 'text' => ['lease_token' => 'held'], 'list' => ['lease_token' => [LEASE_OTHER]]] as $case => $body) {
    $expect($runtime->send("runtime.ack.check.{$case}", 'POST', $one(OUTBOX_FREE), $body, RUNTIME), 422, "an acknowledgement, {$case}");
}
$expect($runtime->send('runtime.ack.unknown', 'POST', $one('00000000-0000-4000-8000-0000000000af'), ['lease_token' => LEASE_OTHER], RUNTIME), 404, 'an acknowledgement of no row');
$expect($runtime->send('runtime.ack.not-a-uuid', 'POST', $one('first'), ['lease_token' => LEASE_OTHER], RUNTIME), 404, 'an acknowledgement of something that is no UUID');
// The row is looked for before the token is: a row that is not there is 404 for anyone.
$expect($runtime->send('runtime.ack.unknown.guest', 'POST', $one('00000000-0000-4000-8000-0000000000af'), ['lease_token' => LEASE_OTHER], []), 404, 'an acknowledgement of no row without a token');
$expect($runtime->send('runtime.ack.unknown.empty', 'POST', $one('00000000-0000-4000-8000-0000000000af'), [], RUNTIME), 404, 'an acknowledgement of no row with nothing sent');
$expect($runtime->send('runtime.ack.stale', 'POST', $one(OUTBOX_FREE), ['lease_token' => LEASE_OTHER], RUNTIME), 409, 'an acknowledgement with a lease that is not current');
$expect($runtime->send('runtime.ack.held', 'POST', $one(OUTBOX_HELD), ['lease_token' => LEASE_HELD], RUNTIME), 200, 'an acknowledgement of a held row');
$expect($runtime->send('runtime.ack.published', 'POST', $one(OUTBOX_PUBLISHED), ['lease_token' => LEASE_OTHER], RUNTIME), 200, 'an acknowledgement of a published row');
// With the lease the claim gave: a test sends the one its own claim gave.
$expect($runtime->send('runtime.ack', 'POST', $one(OUTBOX_FREE), ['lease_token' => $leases[OUTBOX_FREE]], RUNTIME), 200, 'an acknowledgement');
$expect($runtime->send('runtime.ack.again', 'POST', $one(OUTBOX_FREE), ['lease_token' => LEASE_OTHER], RUNTIME), 200, 'an acknowledgement once more');

$expect($runtime->send('runtime.acknowledge.guest', 'POST', $asked.'/outbox/ack', ['rows' => []], []), 401, 'acknowledgements without a token');
$row = ['uuid' => OUTBOX_HELD_TOO, 'lease_token' => LEASE_OTHER];
foreach ([
    'empty' => [], 'none' => ['rows' => []], 'text' => ['rows' => 'all'], 'keyed' => ['rows' => ['first' => $row]], 'many' => ['rows' => array_fill(0, 101, $row)],
    'row' => ['rows' => [[]]], 'row.text' => ['rows' => ['held']], 'row.uuid' => ['rows' => [['uuid' => 'first', 'lease_token' => LEASE_OTHER]]],
    'row.lease' => ['rows' => [$row, ['uuid' => OUTBOX_HELD_TOO, 'lease_token' => 7]]],
] as $case => $body) {
    $expect($runtime->send("runtime.acknowledge.check.{$case}", 'POST', $asked.'/outbox/ack', $body, RUNTIME), 422, "acknowledgements, {$case}");
}
// The lapsed row with the lease the claim gave it, twice; a published row whatever the
// lease; a held row with another lease; and no row at all.
$expect($runtime->send('runtime.acknowledge', 'POST', $asked.'/outbox/ack', ['rows' => [
    ['uuid' => OUTBOX_LAPSED, 'lease_token' => $leases[OUTBOX_LAPSED]], ['uuid' => OUTBOX_LAPSED, 'lease_token' => $leases[OUTBOX_LAPSED]],
    ['uuid' => OUTBOX_PUBLISHED, 'lease_token' => LEASE_OTHER], $row, ['uuid' => '00000000-0000-4000-8000-0000000000af', 'lease_token' => LEASE_OTHER, 'more' => true],
]], RUNTIME), 200, 'acknowledgements');

$runtimeEffects = <<<'SQL'
    select json_agg(json_build_object('uuid', uuid, 'type', type, 'published', published_at is not null, 'leased', leased_until is not null,
        'lease', case when lease_token::text like '00000000-0000-4000-8000-%' then lease_token::text else 'given by a claim' end) order by id)::text as effects
      from public.device_outbox where uuid::text like '00000000-0000-4000-8000-0000000000a%'
    SQL;
$examples['runtime.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $runtimeEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($runtimeEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

DB::table('device_outbox')->where('uuid', 'like', '00000000-0000-4000-8000-0000000000a%')->delete();
DB::table('telemetry_retention_floors')->delete();
$vav = Device::where('code', 'vav-11')->firstOrFail();
DB::table('device_adapter_candidates')->where('id', DB::table('device_installations')->where('device_id', $vav->getKey())->value('device_adapter_candidate_id'))->update(['preview' => '{}']);
DB::table('device_discovery_candidates')->where('id', $vav->device_discovery_candidate_id)->update(['metrics' => json_encode([['name' => 'temperature', 'datatype' => 'Double']])]);
DB::table('device_installations')->where('device_id', $vav->getKey())->update(['keeps_last_readings' => false]);
DB::table('device_operations')->where('uuid', '00000000-0000-4000-8000-0000000000d1')->delete();
DB::table('devices')->where('id', $vav->getKey())->update(['deployment_status' => 'applied', 'desired_configuration_uuid' => null, 'deployment_generation' => 1]);
DB::table('device_configurations')->where('uuid', '00000000-0000-4000-8000-0000000000c1')->delete();

/* --------------------------------------------------- what the device runtime reports */

// The runtime's reports (spec 041, T062): one event, or a batch in stream order. They
// change devices, gateways, sources, commands and the audit trail, so the tables they
// touch are copied first and put back afterwards; the fixtures are made by SQL a test
// runs again.
$eventTables = ['device_commands' => 'id', 'device_operations' => 'id', 'device_configurations' => 'id', 'devices' => 'id', 'device_discovery_candidates' => 'id', 'sparkplug_gateways' => 'id',
    'sparkplug_connections' => 'id', 'activity_log' => 'id', 'device_inbox' => 'uuid', 'integration_events' => 'id', 'integration_streams' => 'organization_id'];
DB::statement('create schema if not exists recorded_before');
foreach (array_keys($eventTables) as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
DB::statement('create table recorded_before.billing_device_peaks as table public.billing_device_peaks');
// Usage and connectivity reports write these; they are put back whole.
$eventWhole = ['automation_alert_devices', 'billing_usage_shares', 'billing_usage', 'billing_overage', 'billing_data_point_buckets', 'billing_usage_watermarks', 'billing_notices',
    'billing_plan_assignments', 'billing_plans', 'billing_allowance_overrides'];
foreach ([...$eventWhole, 'automation_alerts', 'notification_events'] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}

$eventSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        configuration bigint := nextval('public.device_configurations_id_seq');
        connection bigint := nextval('public.sparkplug_connections_id_seq');
        gateway bigint := nextval('public.sparkplug_gateways_id_seq');
        source bigint := nextval('public.device_discovery_candidates_id_seq');
        live bigint := nextval('public.devices_id_seq');
        starting bigint := nextval('public.devices_id_seq');
        stopping bigint := nextval('public.devices_id_seq');
        failing bigint := nextval('public.devices_id_seq');
        keeping bigint := nextval('public.devices_id_seq');
    begin
        insert into public.sparkplug_connections select made.* from public.sparkplug_connections c, lateral jsonb_populate_record(c, jsonb_build_object(
            'id', connection, 'uuid', '00000000-0000-4000-8000-0000000e00c1', 'name', 'Events', 'group_id', 'events', 'host_id', 'events-host', 'username', 'events-user')) made
          where c.group_id = 'plant';
        insert into public.sparkplug_gateways select made.* from (select g from public.sparkplug_gateways g order by g.id limit 1) first, lateral jsonb_populate_record(first.g, jsonb_build_object(
            'id', gateway, 'uuid', '00000000-0000-4000-8000-0000000e00a1', 'sparkplug_connection_id', connection, 'edge_node_id', 'evt-edge', 'name', 'Events gateway',
            'username', null, 'presence', 'offline', 'session_id', 'session-1')) made;
        insert into public.device_discovery_candidates select made.* from (select s from public.device_discovery_candidates s order by s.id limit 1) first, lateral jsonb_populate_record(first.s, jsonb_build_object(
            'id', source, 'uuid', '00000000-0000-4000-8000-0000000e00b1', 'sparkplug_gateway_id', gateway, 'source_device_id', 'evt-src', 'status', 'assigned', 'presence', 'offline',
            'session_id', 'session-1', 'birth_revision', 1, 'metrics', '[{"name": "temperature", "datatype": "Double"}]'::jsonb)) made;

        -- Running, on the source above.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', live, 'uuid', '00000000-0000-4000-8000-0000000e00d1', 'code', 'evt-live',
            'name', 'Events live', 'presence', 'unknown', 'device_discovery_candidate_id', source, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1)) made;
        -- What its commands were made for: a configuration that names its parameters.
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
            select configuration, '00000000-0000-4000-8000-0000000e0061', live, c.device_profile_artifact_id, 9, repeat('e', 64), jsonb_build_object('profile_canonical_json',
                '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000e0091","key":"setpoint"},{"uuid":"00000000-0000-4000-8000-0000000e0092","key":"enabled"}]}'), '2026-01-10 09:00:00+00'
              from public.device_configurations c where c.uuid = pump.applied_configuration_uuid;
        -- Waiting for its first activation.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', starting, 'uuid', '00000000-0000-4000-8000-0000000e00d2', 'code', 'evt-start',
            'name', 'Events start', 'lifecycle', 'registered', 'deployment_status', 'pending', 'deployment_generation', 2, 'applied_configuration_uuid', null, 'applied_generation', null,
            'last_applied_configuration_uuid', null, 'presence', 'unseen', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1)) made;
        insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, configuration_uuid, status, outstanding_key, created_at)
            values ('00000000-0000-4000-8000-0000000e00f2', starting, 'active', 'activate', 1, 2, pump.desired_configuration_uuid, 'pending', 'evt-start', '2026-01-10 09:00:00+00');
        -- Waiting to stop, with commands outstanding.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', stopping, 'uuid', '00000000-0000-4000-8000-0000000e00d3', 'code', 'evt-stop',
            'name', 'Events stop', 'deployment_status', 'pending', 'deployment_generation', 2, 'desired_configuration_uuid', null, 'device_discovery_candidate_id', null,
            'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1)) made;
        insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, configuration_uuid, status, outstanding_key, created_at)
            values ('00000000-0000-4000-8000-0000000e00f3', stopping, 'inactive', 'deactivate', 1, 2, null, 'pending', 'evt-stop', '2026-01-10 09:00:00+00');
        -- Its first activation is about to fail: it gives its place back.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', failing, 'uuid', '00000000-0000-4000-8000-0000000e00d4', 'code', 'evt-fail',
            'name', 'Events fail', 'lifecycle', 'registered', 'deployment_status', 'pending', 'deployment_generation', 2, 'applied_configuration_uuid', null, 'applied_generation', null,
            'last_applied_configuration_uuid', null, 'presence', 'unseen', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null,
            'limit_place_at', '2026-01-10 09:00:00+00', 'state_revision', 1)) made;
        insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, configuration_uuid, status, outstanding_key, created_at)
            values ('00000000-0000-4000-8000-0000000e00f4', failing, 'active', 'activate', 1, 2, pump.desired_configuration_uuid, 'pending', 'evt-fail', '2026-01-10 09:00:00+00');
        -- Its deactivation is about to fail: it stays running and takes its place back.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', keeping, 'uuid', '00000000-0000-4000-8000-0000000e00d5', 'code', 'evt-keep',
            'name', 'Events keep', 'deployment_status', 'pending', 'deployment_generation', 2, 'desired_configuration_uuid', null, 'device_discovery_candidate_id', null,
            'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1)) made;
        insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, configuration_uuid, status, outstanding_key, created_at)
            values ('00000000-0000-4000-8000-0000000e00f5', keeping, 'inactive', 'deactivate', 1, 2, null, 'pending', 'evt-keep', '2026-01-10 09:00:00+00');

        insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, outstanding_key, created_by, confirmed_at, expires_at, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000e00e1', live, configuration, '00000000-0000-4000-8000-0000000e0091', '00000000-0000-4000-8000-0000000e0071', '21.5', 'pending', 'evt-live-1', pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e2', live, configuration, '00000000-0000-4000-8000-0000000e0092', '00000000-0000-4000-8000-0000000e0072', 'true', 'sent', 'evt-live-2', pump.created_by, null, '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e3', live, configuration, '00000000-0000-4000-8000-0000000e0093', '00000000-0000-4000-8000-0000000e0073', '"auto"', 'observed', null, pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e8', live, configuration, '00000000-0000-4000-8000-0000000e0092', '00000000-0000-4000-8000-0000000e0078', 'false', 'sent', 'evt-live-8', pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e4', stopping, configuration, '00000000-0000-4000-8000-0000000e0091', '00000000-0000-4000-8000-0000000e0074', '1', 'prepared', 'evt-stop-1', pump.created_by, null, '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e5', stopping, configuration, '00000000-0000-4000-8000-0000000e0091', '00000000-0000-4000-8000-0000000e0075', '2', 'pending', 'evt-stop-2', pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e6', stopping, configuration, '00000000-0000-4000-8000-0000000e0091', '00000000-0000-4000-8000-0000000e0076', '3', 'pending', 'evt-stop-3', pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000e00e7', stopping, configuration, '00000000-0000-4000-8000-0000000e0091', '00000000-0000-4000-8000-0000000e0077', '4', 'sent', 'evt-stop-4', pump.created_by, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');

        -- Usage (spec 029): Beacon Holdings may store 1,000 data points a month, on a paid plan.
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at, updated_at)
            select id, 'data_points', 1000, 'Recorded.', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00' from public.billing_accounts where name = 'Beacon Holdings';
        insert into public.billing_plans (uuid, name, created_at, updated_at) values ('00000000-0000-4000-8000-0000000e0b01', 'Recorded plan', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at)
            select '00000000-0000-4000-8000-0000000e0b02', a.id, p.id, 'paid', '2025-12-01 00:00:00+00'
              from public.billing_accounts a, public.billing_plans p where a.name = 'Beacon Holdings' and p.uuid = '00000000-0000-4000-8000-0000000e0b01';
    end
    $$
    SQL;
DB::unprepared($eventSetup);
$examples['events.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $eventSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$reporter = $browser();
$acmeUuid = $acme->uuid;
$pumpConfiguration = Device::where('code', 'pump-01')->where('organization_id', $acme->getKey())->value('desired_configuration_uuid');
$adaptersConnection = SparkplugConnection::where('group_id', 'adapters-acme')->value('uuid');
const EVENTS_CONNECTION = '00000000-0000-4000-8000-0000000e00c1';
const NO_SUCH = '00000000-0000-4000-8000-0000000e0fff';
$eventOrder = [];
$eventNumber = 0;
// One report, under a UUID of its own unless one is given: what it answers is checked.
$report = static function (string $name, int $status, string $type, mixed $payload, ?string $uuid = null) use ($reporter, $expect, &$eventOrder, &$eventNumber): string {
    $uuid ??= sprintf('00000000-0000-4000-8000-eeee%08d', ++$eventNumber);
    $got = $reporter->send("events.{$name}", 'POST', '/api/internal/devices/events', ['uuid' => $uuid, 'type' => $type, 'payload' => $payload], RUNTIME);
    if ($got !== $status) {
        fwrite(STDERR, "NOTE the report {$name} answered {$got}, not {$status}\n");
    }
    $eventOrder[] = "events.{$name}";

    return $uuid;
};
$device = static fn (string $letter, array $more = []): array => ['organization_uuid' => $acmeUuid, 'device_uuid' => "00000000-0000-4000-8000-0000000e00d{$letter}", ...$more];

$expect($reporter->send('events.guest', 'POST', '/api/internal/devices/events', ['uuid' => NO_SUCH, 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => 'now']], []), 401, 'a report without a token');
$eventOrder[] = 'events.guest';
foreach ([
    'empty' => [], 'uuid' => ['uuid' => 'first', 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => 'now']],
    'type' => ['uuid' => NO_SUCH, 'type' => 'runtime.unknown.v1', 'payload' => ['at' => 'now']], 'type.list' => ['uuid' => NO_SUCH, 'type' => ['runtime.heartbeat.v1'], 'payload' => ['at' => 'now']],
    'payload.text' => ['uuid' => NO_SUCH, 'type' => 'runtime.heartbeat.v1', 'payload' => 'now'], 'payload.empty' => ['uuid' => NO_SUCH, 'type' => 'runtime.heartbeat.v1', 'payload' => []],
    'payload.list' => ['uuid' => NO_SUCH, 'type' => 'runtime.heartbeat.v1', 'payload' => ['now']],
] as $case => $body) {
    $reporter->send("events.check.{$case}", 'POST', '/api/internal/devices/events', $body, RUNTIME);
    $eventOrder[] = "events.check.{$case}";
}

$beat = $report('heartbeat', 200, 'runtime.heartbeat.v1', ['at' => '2026-01-10T09:00:00Z']);
$report('heartbeat.again', 200, 'runtime.heartbeat.v1', ['at' => '2026-01-10T09:00:00Z'], $beat);

$report('connection.online', 200, 'connection.presence.v1', ['connection_uuid' => EVENTS_CONNECTION, 'presence' => 'online']);
$report('connection.unknown', 200, 'connection.presence.v1', ['connection_uuid' => NO_SUCH, 'presence' => 'online']);
$report('connection.unnamed', 422, 'connection.presence.v1', ['presence' => 'online']);
$report('connection.not-a-uuid', 422, 'connection.presence.v1', ['connection_uuid' => 'first', 'presence' => 'online']);
$report('connection.no-presence', 422, 'connection.presence.v1', ['connection_uuid' => EVENTS_CONNECTION]);

$seen = ['connection_uuid' => EVENTS_CONNECTION, 'edge_node_id' => 'evt-edge', 'device_id' => 'evt-src', 'received_at' => '2026-02-01T10:00:00Z'];
$report('source.other-session', 200, 'discovery.presence.v1', [...$seen, 'session_id' => 'session-0', 'presence' => 'online']);
$report('source.online', 200, 'discovery.presence.v1', [...$seen, 'session_id' => 'session-1', 'presence' => 'online']);
$report('source.no-gateway', 200, 'discovery.presence.v1', [...$seen, 'edge_node_id' => 'evt-none', 'session_id' => 'session-1', 'presence' => 'online']);
$report('source.unknown', 200, 'discovery.presence.v1', [...$seen, 'connection_uuid' => NO_SUCH, 'session_id' => 'session-1', 'presence' => 'online']);

$report('cleanup', 200, 'retention.cleanup.v1', ['organization_uuid' => $acmeUuid, 'status' => 'succeeded', 'deleted_rows' => '12', 'diagnostic' => str_repeat('é', 2100)]);
$report('cleanup.bare', 200, 'retention.cleanup.v1', ['organization_uuid' => $acmeUuid]);
$report('cleanup.unknown', 200, 'retention.cleanup.v1', ['organization_uuid' => NO_SUCH, 'status' => 'succeeded']);
$report('cleanup.unnamed', 422, 'retention.cleanup.v1', ['status' => 'succeeded']);

$edge = ['connection_uuid' => EVENTS_CONNECTION, 'edge_node_id' => 'evt-edge'];
$report('gateway.other-session', 200, 'gateway.presence.v1', [...$edge, 'presence' => 'offline', 'session_id' => 'session-9']);
$report('gateway.online', 200, 'gateway.presence.v1', [...$edge, 'presence' => 'online', 'session_id' => 'session-2', 'last_seen_at' => '2026-02-01T10:05:00Z']);
$report('gateway.offline', 200, 'gateway.presence.v1', [...$edge, 'presence' => 'offline', 'session_id' => 'session-2']);
$report('gateway.new', 200, 'gateway.presence.v1', ['connection_uuid' => EVENTS_CONNECTION, 'edge_node_id' => 'evt-new', 'presence' => 'online', 'session_id' => 'session-a', 'last_seen_at' => '2026-02-01T10:06:00Z']);
$report('gateway.sessionless', 200, 'gateway.presence.v1', ['connection_uuid' => EVENTS_CONNECTION, 'edge_node_id' => 'evt-new', 'presence' => 'offline']);
$report('gateway.adapter-gone', 200, 'gateway.presence.v1', ['connection_uuid' => $adaptersConnection, 'edge_node_id' => 'evt-gone', 'presence' => 'offline', 'session_id' => 'session-a']);
$report('gateway.unknown', 200, 'gateway.presence.v1', ['connection_uuid' => NO_SUCH, 'edge_node_id' => 'evt-edge', 'presence' => 'online']);
$report('gateway.unnamed', 422, 'gateway.presence.v1', ['edge_node_id' => 'evt-edge', 'presence' => 'online']);
$report('gateway.no-edge', 422, 'gateway.presence.v1', ['connection_uuid' => EVENTS_CONNECTION, 'presence' => 'online']);

$born = [...$edge, 'device_id' => 'evt-src', 'session_id' => 'session-3', 'received_at' => '2026-02-01T10:10:00Z'];
$report('birth.same', 200, 'discovery.birth.v1', [...$born, 'metrics' => [['name' => 'temperature', 'datatype' => 'Double', 'value' => 20.5, 'timestamp' => '2026-02-01T10:10:00Z']]]);
$report('birth.changed', 200, 'discovery.birth.v1', [...$born, 'session_id' => 'session-4', 'metrics' => [['name' => 'temperature', 'datatype' => 'Float'], ['name' => 'humidity', 'datatype' => 'Double']]]);
$report('birth.reordered', 200, 'discovery.birth.v1', [...$born, 'session_id' => 'session-4', 'metrics' => [['name' => 'humidity', 'datatype' => 'Double'], ['name' => 'temperature', 'datatype' => 'Float']]]);
$report('birth.new', 200, 'discovery.birth.v1', [...$born, 'device_id' => 'evt-src-2', 'metrics' => []]);
$report('birth.new-gateway', 200, 'discovery.birth.v1', [...$born, 'edge_node_id' => 'evt-born', 'metrics' => [['name' => 'level', 'datatype' => 'Int32']]]);
$report('birth.collected', 200, 'discovery.birth.v1', ['connection_uuid' => $adaptersConnection, 'edge_node_id' => 'building-1', 'device_id' => 'vav-a', 'session_id' => 'session-b',
    'received_at' => '2026-02-01T10:11:00Z', 'metrics' => [['name' => 'temperature', 'datatype' => 'Double']]]);
$report('birth.adapter-gone', 200, 'discovery.birth.v1', ['connection_uuid' => $adaptersConnection, 'edge_node_id' => 'evt-gone', 'device_id' => 'vav-a', 'session_id' => 'session-b',
    'received_at' => '2026-02-01T10:11:00Z', 'metrics' => []]);
$report('birth.no-metrics', 422, 'discovery.birth.v1', $born);
$report('birth.unknown', 200, 'discovery.birth.v1', [...$born, 'connection_uuid' => NO_SUCH, 'metrics' => []]);

$present = $device('1', ['generation' => 1, 'configuration_uuid' => $pumpConfiguration]);
$report('presence.online', 200, 'device.presence.v1', [...$present, 'presence' => 'online', 'last_seen_at' => '2026-02-01T10:20:00Z', 'diagnostic' => '']);
$report('presence.lost', 200, 'device.presence.v1', [...$present, 'presence' => 'unknown', 'diagnostic' => 'Connection lost; waiting for it to reconnect.']);
$report('presence.old-generation', 200, 'device.presence.v1', [...$present, 'generation' => 7, 'presence' => 'offline']);
$report('presence.old-configuration', 200, 'device.presence.v1', [...$device('1'), 'presence' => 'offline']);
$report('presence.unknown', 200, 'device.presence.v1', [...$present, 'device_uuid' => NO_SUCH, 'presence' => 'offline']);
$report('presence.elsewhere', 200, 'device.presence.v1', [...$present, 'organization_uuid' => $harbour->uuid, 'presence' => 'offline']);
$report('presence.unnamed', 422, 'device.presence.v1', ['presence' => 'offline']);
$report('presence.none', 422, 'device.presence.v1', $present);

$command = static fn (string $letter, array $more = []): array => [...$device('1'), 'command_uuid' => "00000000-0000-4000-8000-0000000e00e{$letter}", ...$more];
$report('command.sent', 200, 'command.status.v1', $command('1', ['status' => 'sent', 'sent_at' => '2026-02-01T10:30:00Z']));
$report('command.observed', 200, 'command.status.v1', $command('1', ['status' => 'observed', 'diagnostic' => 'Seen at the device.']));
$report('command.settled', 200, 'command.status.v1', $command('1', ['status' => 'failed']));
$report('command.refused', 200, 'command.status.v1', $command('2', ['status' => 'failed', 'reason' => 'the_server_refused_the_write_as_out_of_range', 'diagnostic' => 'Out of range.']));
$report('command.done-before', 200, 'command.status.v1', $command('3', ['status' => 'weird']));
$report('command.unknown', 200, 'command.status.v1', $command('9', ['status' => 'sent']));
$report('command.unnamed', 422, 'command.status.v1', [...$device('1'), 'status' => 'sent']);

$starting = $device('2', ['generation' => 2, 'operation_uuid' => '00000000-0000-4000-8000-0000000e00f2', 'configuration_uuid' => $pumpConfiguration, 'presence' => 'online']);
$report('applied.old-generation', 200, 'device.applied.v1', [...$starting, 'generation' => 1]);
$report('applied.other-operation', 200, 'device.applied.v1', [...$starting, 'operation_uuid' => NO_SUCH]);
$report('applied.other-configuration', 200, 'device.applied.v1', [...$starting, 'configuration_uuid' => NO_SUCH]);
$report('applied.as-stopped', 200, 'device.deactivated.v1', $device('2', ['generation' => 2]));
$report('applied', 200, 'device.applied.v1', $starting);
$report('applied.settled', 200, 'device.applied.v1', $starting);

$stopping = $device('3', ['generation' => 2, 'operation_uuid' => '00000000-0000-4000-8000-0000000e00f3']);
$report('stopped.as-applied', 200, 'device.applied.v1', [...$stopping, 'configuration_uuid' => null]);
$report('stopped', 200, 'device.deactivated.v1', [...$stopping, 'uncertain_command_uuids' => ['00000000-0000-4000-8000-0000000e00e6']]);

$report('failed', 200, 'device.failed.v1', $device('4', ['generation' => 2, 'diagnostic' => 'The profile names a metric the source does not report.']));
$report('failed.unknown', 200, 'device.failed.v1', [...$device('4'), 'device_uuid' => NO_SUCH, 'generation' => 2]);
$report('command.bad-status', 422, 'command.status.v1', $command('8', ['status' => 'weird']));

// A batch, in stream order: each report gets its own answer.
$batch = static function (string $name, int $status, mixed $events) use ($reporter, $expect, &$eventOrder): void {
    $expect($reporter->send("events.batch.{$name}", 'POST', '/api/internal/devices/events/batch', $events, RUNTIME), $status, "the batch {$name}");
    $eventOrder[] = "events.batch.{$name}";
};
$expect($reporter->send('events.batch.guest', 'POST', '/api/internal/devices/events/batch', ['events' => []], []), 401, 'a batch without a token');
$eventOrder[] = 'events.batch.guest';
$batch('check.empty', 422, []);
$batch('check.none', 422, ['events' => []]);
$batch('check.text', 422, ['events' => 'all']);
$batch('check.keyed', 422, ['events' => ['first' => ['uuid' => NO_SUCH, 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => 'now']]]]);
$batch('check.many', 422, ['events' => array_fill(0, 501, 'one')]);
$batch('mixed', 200, ['events' => [
    ['uuid' => '00000000-0000-4000-8000-eeee90000001', 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => '2026-01-10T09:01:00Z']],
    'not a report',
    ['uuid' => 'first', 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => 'now']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000002', 'type' => 'runtime.unknown.v1', 'payload' => ['at' => 'now']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000001', 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => '2026-01-10T09:01:00Z']],
    ['uuid' => $beat, 'type' => 'runtime.heartbeat.v1', 'payload' => ['at' => '2026-01-10T09:00:00Z']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000003', 'type' => 'command.status.v1', 'payload' => $command('8', ['status' => 'weird'])],
    ['uuid' => '00000000-0000-4000-8000-eeee90000004', 'type' => 'connection.presence.v1', 'payload' => ['connection_uuid' => 'first', 'presence' => 'online']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000005', 'type' => 'connection.presence.v1', 'payload' => ['connection_uuid' => NO_SUCH, 'presence' => 'online']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000006', 'type' => 'gateway.presence.v1', 'payload' => [...$edge, 'presence' => 'online', 'session_id' => 'session-5', 'last_seen_at' => '2026-02-01T11:00:00Z']],
    ['uuid' => '00000000-0000-4000-8000-eeee90000007', 'type' => 'device.presence.v1', 'payload' => [...$present, 'presence' => 'online', 'last_seen_at' => '2026-02-01T11:00:00Z']],
]]);

// Usage counts (spec 029 US3): cumulative per organization and hour, so only an increase
// counts. Beacon Holdings has an allowance and no owner to write to; Acme Group has no limit.
$beaconUuid = $beacon->uuid;
$vaultUuid = Organization::where('slug', 'vault-works')->value('uuid');
$counts = static fn (array $buckets, mixed $generated = '2026-01-10T10:05:00Z', string $through = '2026-01-10T09:00:00Z'): array => [
    'schema_version' => 1, 'generated_at' => $generated, 'final_through' => $through, 'buckets' => $buckets];
$bucket = static fn (string $organization, string $hour, mixed $count, mixed $final = true): array => ['organization_uuid' => $organization, 'hour' => $hour, 'count' => $count, 'final' => $final];
$report('usage.version', 422, 'usage.data_points.v1', [...$counts([]), 'schema_version' => 2]);
$report('usage.no-version', 422, 'usage.data_points.v1', ['generated_at' => '2026-01-10T10:05:00Z', 'final_through' => '2026-01-10T09:00:00Z', 'buckets' => []]);
$report('usage.no-time', 422, 'usage.data_points.v1', ['schema_version' => 1, 'final_through' => '2026-01-10T09:00:00Z', 'buckets' => []]);
$report('usage.bad-time', 422, 'usage.data_points.v1', $counts([], ['2026-01-10T10:05:00Z']));
$report('usage.no-buckets', 422, 'usage.data_points.v1', ['schema_version' => 1, 'generated_at' => '2026-01-10T10:05:00Z', 'final_through' => '2026-01-10T09:00:00Z']);
$report('usage.buckets.keyed', 422, 'usage.data_points.v1', $counts(['first' => $bucket($acmeUuid, '2026-01-10T09:00:00Z', 1)]));
$report('usage.bucket.not-a-uuid', 422, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 1), $bucket('first', '2026-01-10T09:00:00Z', 1)]));
$report('usage.bucket.no-hour', 422, 'usage.data_points.v1', $counts([['organization_uuid' => $acmeUuid, 'count' => 1, 'final' => true]]));
$report('usage.bucket.negative', 422, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', -1)]));
$report('usage.bucket.fraction', 422, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 1.5)]));
$report('usage.bucket.final', 422, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 1, 'yes')]));
$first = $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 40), $bucket($beaconUuid, '2026-01-10T09:00:00Z', 900), $bucket(NO_SUCH, '2026-01-10T09:00:00Z', 5), $bucket($acmeUuid, '2026-01-10T10:00:00Z', '7', 0)]);
$report('usage', 200, 'usage.data_points.v1', $first);
$report('usage.again', 200, 'usage.data_points.v1', $first);
$report('usage.more', 200, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 55), $bucket($beaconUuid, '2026-01-10T10:00:00+00:00', 300), $bucket($vaultUuid, '2026-01-10T10:00:00Z', 50),
    $bucket($beaconUuid, '2026-02-01T00:00:00Z', 10)], '2026-01-10T11:05:00Z', '2026-01-10T10:00:00Z'));
$report('usage.lower', 200, 'usage.data_points.v1', $counts([$bucket($beaconUuid, '2026-01-10T09:00:00Z', 100)], '2026-01-10T09:05:00Z', '2026-01-10T08:00:00Z'));
$report('usage.empty', 200, 'usage.data_points.v1', $counts([], '2026-01-10T12:05:00.250Z', '2026-01-10T11:00:00Z'));

// Connectivity episodes (spec 018): one alert per episode of a device, gateway or source.
$adapterUuid = DB::table('device_adapters')->where('organization_id', $acme->getKey())->orderBy('id')->value('uuid');
$episode = static fn (string $transition, array $subject, int $number, array $more = []): array => ['organization_uuid' => $acmeUuid, 'transition' => $transition, 'at' => '2026-01-10T09:10:00Z',
    'episode' => $number, 'subject' => $subject, 'affected_device_uuids' => ['00000000-0000-4000-8000-0000000e00d1'], ...$more];
$deviceSubject = ['kind' => 'device', 'device_uuid' => '00000000-0000-4000-8000-0000000e00d1'];
$gatewaySubject = ['kind' => 'gateway', 'connection_uuid' => EVENTS_CONNECTION, 'edge_node_id' => 'evt-edge'];
$sourceSubject = ['kind' => 'source', 'adapter_uuid' => $adapterUuid];
$opening = ['cause' => 'missed_check_in', 'offline_since' => '2026-01-10T09:05:00Z', 'last_heard_at' => '2026-01-10T08:55:00Z', 'last_observed_at' => '2026-01-10T08:54:00Z', 'offline_after_seconds' => 600,
    'offline_after_automatic' => true, 'reporting_interval_seconds' => 60, 'grace_seconds' => 120];
$report('episode.bad-transition', 422, 'device.connectivity.v1', $episode('paused', $deviceSubject, 1));
$report('episode.no-transition', 422, 'device.connectivity.v1', array_diff_key($episode('opened', $deviceSubject, 1), ['transition' => true]));
$report('episode.no-time', 422, 'device.connectivity.v1', array_diff_key($episode('opened', $deviceSubject, 1), ['at' => true]));
$report('episode.bad-kind', 422, 'device.connectivity.v1', $episode('opened', ['kind' => 'site'], 1));
$report('episode.no-subject', 422, 'device.connectivity.v1', array_diff_key($episode('opened', $deviceSubject, 1), ['subject' => true]));
$report('episode.no-number', 422, 'device.connectivity.v1', array_diff_key($episode('opened', $deviceSubject, 1), ['episode' => true]));
$report('episode.no-devices', 422, 'device.connectivity.v1', array_diff_key($episode('opened', $deviceSubject, 9), ['affected_device_uuids' => true]));
$report('episode.not-a-uuid', 422, 'device.connectivity.v1', $episode('opened', ['kind' => 'device', 'device_uuid' => 'first'], 1));
$report('episode.unknown-organization', 200, 'device.connectivity.v1', [...$episode('opened', $deviceSubject, 1), 'organization_uuid' => NO_SUCH]);
$report('episode.unknown-device', 200, 'device.connectivity.v1', $episode('opened', ['kind' => 'device', 'device_uuid' => NO_SUCH], 1));
$report('episode.other-organization', 200, 'device.connectivity.v1', [...$episode('opened', $deviceSubject, 1), 'organization_uuid' => $beaconUuid]);
$report('episode.opened', 200, 'device.connectivity.v1', $episode('opened', $deviceSubject, 1, $opening));
$report('episode.opened.again', 200, 'device.connectivity.v1', $episode('opened', $deviceSubject, 1, [...$opening, 'cause' => 'death_certificate']));
$report('episode.cleared', 200, 'device.connectivity.v1', $episode('cleared', $deviceSubject, 1, ['at' => '2026-01-10T09:20:00Z']));
$report('episode.cleared.again', 200, 'device.connectivity.v1', $episode('cleared', $deviceSubject, 1, ['at' => '2026-01-10T09:25:00Z']));
// A clear that arrives before its opening is history: the opening brings the true time.
$report('episode.gateway.cleared', 200, 'device.connectivity.v1', $episode('cleared', $gatewaySubject, 2, ['at' => '2026-01-10T09:30:00Z', 'offline_since' => '2026-01-10T09:12:00Z', 'cause' => 'gateway_offline']));
$report('episode.gateway.opened', 200, 'device.connectivity.v1', $episode('opened', $gatewaySubject, 2, ['at' => '2026-01-10T09:13:00Z', 'offline_after_seconds' => '300', 'offline_after_automatic' => 0]));
$report('episode.gateway.bare', 200, 'device.connectivity.v1', $episode('cleared', $gatewaySubject, 3, ['affected_device_uuids' => []]));
$report('episode.source.opened', 200, 'device.connectivity.v1', $episode('opened', $sourceSubject, 1, ['cause' => 'source_disconnected', 'poll_interval_seconds' => 30, 'affected_device_uuids' => [NO_SUCH]]));
$report('episode.source.stopped', 200, 'device.connectivity.v1', $episode('stopped', $sourceSubject, 1, ['at' => '2026-01-10T09:40:00Z', 'stop_reason' => 'monitoring_disabled']));
$report('episode.stopped.no-reason', 422, 'device.connectivity.v1', $episode('stopped', $sourceSubject, 2));
$report('episode.unknown-cause', 200, 'device.connectivity.v1', $episode('opened', $deviceSubject, 2, ['cause' => 'weather']));

$eventEffects = <<<'SQL'
    select json_build_object(
        'devices', (select json_agg(json_build_object('code', code, 'lifecycle', lifecycle, 'presence', presence, 'deployment_status', deployment_status, 'generation', deployment_generation,
            'applied_generation', applied_generation, 'desired', desired_configuration_uuid is not null, 'applied', applied_configuration_uuid is not null,
            'last_applied', last_applied_configuration_uuid is not null, 'diagnostic', diagnostic, 'last_seen_at', last_seen_at, 'seen_by_runtime', runtime_seen_at < '2090-01-01',
            'place', limit_place_at is not null, 'state_revision', state_revision) order by code) from public.devices where code like 'evt-%' and code <> 'evt-keep'),
        'heartbeat', (select json_build_object('devices', count(*) filter (where runtime_seen_at < '2090-01-01'), 'unseen', count(*) filter (where runtime_seen_at is null or runtime_seen_at >= '2090-01-01'))
            from public.devices where applied_configuration_uuid is not null and code not like 'evt-%'),
        'gateways', (select json_agg(json_build_object('edge', g.edge_node_id, 'name', g.name, 'organization', (select slug from public.organizations where id = g.organization_id),
            'presence', g.presence, 'session', g.session_id, 'last_seen_at', case when g.last_seen_at > now() - interval '1 day' then 'now' else g.last_seen_at::text end,
            'seen_by_runtime', g.runtime_seen_at < '2090-01-01') order by g.edge_node_id)
            from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where c.group_id in ('events', 'adapters-acme')),
        'sources', (select json_agg(json_build_object('edge', g.edge_node_id, 'source', s.source_device_id, 'organization', (select slug from public.organizations where id = s.organization_id),
            'status', s.status, 'presence', s.presence, 'session', s.session_id, 'birth_revision', s.birth_revision, 'metrics', s.metrics, 'last_seen_at', s.last_seen_at)
            order by g.edge_node_id, s.source_device_id)
            from public.device_discovery_candidates s join public.sparkplug_gateways g on g.id = s.sparkplug_gateway_id
            join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where c.group_id in ('events', 'adapters-acme')),
        'commands', (select json_agg(json_build_object('uuid', uuid, 'status', status, 'outstanding_key', outstanding_key, 'sent_at', sent_at, 'completed', completed_at is not null,
            'diagnostic', diagnostic, 'reason', reason) order by uuid) from public.device_commands where uuid::text like '00000000-0000-4000-8000-0000000e00e%'),
        'operations', (select json_agg(json_build_object('uuid', uuid, 'status', status, 'outstanding_key', outstanding_key, 'completed', completed_at is not null, 'diagnostic', diagnostic) order by uuid)
            from public.device_operations where uuid::text like '00000000-0000-4000-8000-0000000e00f%' and uuid <> '00000000-0000-4000-8000-0000000e00f5'),
        'activity', (select json_agg(json_build_object('log', log_name, 'description', description, 'event', event, 'organization', (select slug from public.organizations where id = organization_id),
            'subject_type', subject_type, 'subject_uuid', case when exists (select 1 from public.automation_alerts x where x.uuid::text = subject_uuid::text) then 'an alert' else subject_uuid::text end, 'subject_name', subject_name, 'causer_type', causer_type,
            'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id)
            from public.activity_log where id > :activity),
        'inbox', (select json_agg(json_build_object('uuid', uuid, 'type', type) order by uuid) from public.device_inbox),
        'journal', (select json_agg(json_build_object('type', e.type, 'device_uuid', e.device_uuid, 'resource_uuid', e.resource_uuid, 'snapshot', e.snapshot::jsonb,
            'occurred_at', case when e.occurred_at > now() - interval '1 day' then 'now' else e.occurred_at::text end,
            'sequence', e.sequence - coalesce((select b.sequence from (:streams) b where b.organization_id = e.organization_id), 0)) order by e.id)
            from public.integration_events e where e.id > :events),
        'usage', (select json_agg(json_build_object('account', a.name, 'kind', u.kind, 'month', u.month, 'count', u.count, 'overage', u.overage) order by a.name, u.kind, u.month)
            from public.billing_usage u join public.billing_accounts a on a.id = u.billing_account_id),
        'shares', (select json_agg(json_build_object('account', a.name, 'organization', s.organization_name, 'known', s.organization_id is not null, 'same', s.organization_id = (select id from public.organizations o where o.uuid = s.organization_uuid),
            'kind', s.kind, 'month', s.month, 'count', s.count) order by a.name, s.organization_name, s.kind, s.month)
            from public.billing_usage_shares s join public.billing_accounts a on a.id = s.billing_account_id),
        'overage', (select json_agg(json_build_object('account', a.name, 'kind', v.kind, 'month', v.month, 'plan', (select p.uuid from public.billing_plan_assignments p where p.id = v.plan_assignment_id), 'quantity', v.quantity)
            order by a.name, v.kind, v.month) from public.billing_overage v join public.billing_accounts a on a.id = v.billing_account_id),
        'buckets', (select json_agg(json_build_object('organization', coalesce((select slug from public.organizations o where o.uuid = b.organization_uuid), b.organization_uuid::text), 'hour', b.hour, 'count', b.count,
            'account', (select name from public.billing_accounts a where a.id = b.billing_account_id)) order by b.hour, b.organization_uuid) from public.billing_data_point_buckets b),
        'watermarks', (select json_agg(json_build_object('source', source, 'final_through', final_through, 'reported_at', reported_at) order by source) from public.billing_usage_watermarks),
        'notices', (select count(*) from public.billing_notices),
        'alerts', (select json_agg(json_build_object('kind', kind, 'severity', severity, 'episode', episode, 'key', episode_key, 'organization', (select slug from public.organizations where id = organization_id),
            'device', (select code from public.devices where id = subject_device_id), 'gateway', (select edge_node_id from public.sparkplug_gateways where id = subject_gateway_id),
            'adapter', (select name from public.device_adapters where id = subject_adapter_id), 'activated_at', activated_at, 'cleared_at', cleared_at,
            'activation', activation_transition_id, 'clear', clear_transition_id, 'cause', cause, 'offline_since', offline_since, 'last_seen_at', last_seen_at, 'last_observed_at', last_observed_at,
            'threshold_seconds', threshold_seconds, 'threshold_automatic', threshold_automatic, 'reporting_interval_seconds', reporting_interval_seconds, 'poll_interval_seconds', poll_interval_seconds,
            'grace_seconds', grace_seconds, 'stopped_reason', stopped_reason, 'held', held, 'workflow', automation_workflow_id,
            'devices', (select json_agg(d.code order by d.code) from public.automation_alert_devices l join public.devices d on d.id = l.device_id where l.automation_alert_id = x.id)) order by episode_key)
            from public.automation_alerts x where id > :alerts),
        'notifications', (select json_agg(json_build_object('alert', x.episode_key, 'source', n.source, 'organization', (select slug from public.organizations where id = n.organization_id),
            'keyed', n.event_key = encode(sha256(('connectivity:' || x.uuid || ':' || case when n.status = 'firing' then 'opened' when n.summary like 'Back online%' then 'cleared' else 'stopped' end)::bytea), 'hex'),
            'severity', n.severity, 'status', n.status, 'active', n.active, 'title', n.title, 'summary', n.summary,
            'linked', n.link = '/organizations/' || (select uuid from public.organizations where id = n.organization_id) || '/alerts/' || x.uuid, 'service', n.service, 'labels', n.labels,
            'occurred_at', n.occurred_at, 'occurrences', n.occurrences, 'seen', n.last_seen_at > now() at time zone 'UTC' - interval '1 day') order by x.episode_key, n.status)
            from public.notification_events n join public.automation_alerts x on n.incident_key = encode(sha256(('connectivity:' || x.uuid)::bytea), 'hex') where n.id > :notifications),
        'peaks', (select json_agg(json_build_object('peak', peak, 'this_month', month = date_trunc('month', now() at time zone 'UTC')::date) order by billing_account_id, month) from public.billing_device_peaks)
    )::text as effects
    SQL;
// Counted from the logs and streams as they were: the same numbers in a database made
// from this one, where the copies are gone.
$streamsBefore = collect(DB::select('select organization_id, sequence from recorded_before.integration_streams order by organization_id'))
    ->map(fn (object $stream) => "select {$stream->organization_id}::bigint as organization_id, {$stream->sequence}::bigint as sequence")->implode(' union all ');
$eventEffects = strtr($eventEffects, [
    ':activity' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.activity_log'),
    ':alerts' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.automation_alerts'),
    ':notifications' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.notification_events'),
    ':events' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.integration_events'),
    ':streams' => $streamsBefore !== '' ? $streamsBefore : 'select null::bigint as organization_id, 0::bigint as sequence where false',
]);
$examples['events.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $eventEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($eventEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// A failed deactivation takes the device's place back, which this recording keeps for the
// PHP application's answer only: a test of the Go build expects its refusal.
$report('failed.kept', 200, 'device.failed.v1', $device('5', ['generation' => 2, 'diagnostic' => 'The runtime could not stop it.']));
array_pop($eventOrder);
// An account with an owner that reaches 80% of its allowance is written to, which this
// recording keeps for the PHP application's answer only: the Go build refuses it.
DB::table('billing_allowance_overrides')->insert(['billing_account_id' => $acme->billing_account_id, 'kind' => 'data_points', 'value' => 100, 'note' => 'Recorded.']);
$jobsBefore = (int) DB::table('jobs')->max('id');
$report('usage.threshold', 200, 'usage.data_points.v1', $counts([$bucket($acmeUuid, '2026-01-10T09:00:00Z', 90)]));
array_pop($eventOrder);
// The email it queued is the recording's, not a test's.
DB::table('jobs')->where('id', '>', $jobsBefore)->delete();
$examples['events.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $eventOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Everything is put back as it was copied.
foreach ($eventWhole as $table) {
    DB::statement("delete from public.{$table}");
}
foreach (array_reverse($eventWhole) as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
foreach (['automation_alerts', 'notification_events'] as $table) {
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.id = now.id)");
}
foreach ($eventTables as $table => $key) {
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key})");
}
foreach ($eventTables as $table => $key) {
    $columns = collect(DB::select('select column_name from information_schema.columns where table_schema = ? and table_name = ? order by ordinal_position', ['public', $table]))
        ->pluck('column_name')->reject(fn (string $column) => $column === $key)->map(fn (string $column) => '"'.$column.'"');
    DB::statement("update public.{$table} now set (".$columns->implode(', ').') = (select '.$columns->map(fn (string $column) => "was.{$column}")->implode(', ')
        ." from recorded_before.{$table} was where was.{$key} = now.{$key}) where exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key} and was::text is distinct from now::text)");
}
DB::statement('delete from public.billing_device_peaks');
DB::statement('insert into public.billing_device_peaks select * from recorded_before.billing_device_peaks');
DB::statement('drop schema recorded_before cascade');

/* ------------------------------------------- what an adapter runtime reports */

// An organization's adapter runtime reports what its adapters see (spec 008, 020, 038):
// previews of new sources, health, poll runs, failures, outcome counts, and for an OPC UA
// source its connection's state, refused points and a changed server certificate. It
// signs with its tenant's token. The tables it writes are copied and put back; the
// fixtures are made by SQL a test runs again.
$adapterTables = ['device_adapter_candidates', 'device_adapter_poll_runs', 'device_adapter_deliveries', 'device_adapters', 'adapter_connections', 'device_adapter_tenants', 'activity_log', 'device_adapter_webhook_secrets'];
DB::statement('create schema if not exists recorded_before');
foreach ([...$adapterTables, 'device_adapter_reports', 'device_adapter_outcome_counts'] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
const ADAPTER_TOKEN = 'recorded-adapter-token-0123456789';
const ADAPTER_CONNECTION = '00000000-0000-4000-8000-0000000a00c1';
const ADAPTER_APPLIED = '00000000-0000-4000-8000-0000000a00f1';
const ADAPTER_DESIRED = '00000000-0000-4000-8000-0000000a00f2';
$adapterSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        connection bigint := nextval('public.adapter_connections_id_seq');
    begin
        insert into public.device_adapter_tenants (uuid, organization_id, listen_port, runtime_token, ingress_admin_password, status, created_at, updated_at)
            values ('00000000-0000-4000-8000-0000000a00e1', acme, 41977, ':token', 'recorded', 'running', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.adapter_connections (id, uuid, organization_id, name, endpoint_url, secrets, client_certificate, client_certificate_expires_at, state, created_at, updated_at)
            values (connection, '00000000-0000-4000-8000-0000000a00c1', acme, 'Recorded server', 'opc.tcp://server.example.test:4840', 'recorded', 'recorded', '2030-01-01 00:00:00', 'connected',
                '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        update public.device_adapters set adapter_connection_id = connection, applied_revision_uuid = '00000000-0000-4000-8000-0000000a00f1',
            desired_revision_uuid = '00000000-0000-4000-8000-0000000a00f2' where organization_id = acme and name = 'Building server';
    end
    $$
    SQL, [':token' => Crypt::encryptString(ADAPTER_TOKEN)]);
DB::unprepared($adapterSetup);
$examples['adapters.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $adapterSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// A connection's status reports are counted by the minute they arrive in. A test sends
// them all within one, so the recording does too: near a minute's end it waits for the next.
if ((int) gmdate('s') > 40) {
    sleep(61 - (int) gmdate('s'));
}
$tenantUuid = '00000000-0000-4000-8000-0000000a00e1';
$serverUuid = DB::table('device_adapters')->where('organization_id', $acme->getKey())->where('name', 'Building server')->value('uuid');
$feedUuid = DB::table('device_adapters')->where('organization_id', $acme->getKey())->where('name', 'Vendor feed')->value('uuid');
$asTenant = ['Authorization' => 'Bearer '.ADAPTER_TOKEN, 'X-Adapter-Tenant' => $tenantUuid];
$adapterReporter = $browser();
$adapterOrder = [];
$told = static function (string $name, int $status, array $body, ?array $headers = null) use ($adapterReporter, $asTenant, &$adapterOrder): void {
    $got = $adapterReporter->send("adapters.event.{$name}", 'POST', '/api/internal/adapters/events', $body, $headers ?? $asTenant);
    if ($got !== $status) {
        fwrite(STDERR, "NOTE the adapter report {$name} answered {$got}, not {$status}\n");
    }
    $adapterOrder[] = "adapters.event.{$name}";
};
$adaptersOn = static function (string $on): void {
    putenv("IOT_ADAPTERS_ENABLED={$on}");
    $_ENV['IOT_ADAPTERS_ENABLED'] = $_SERVER['IOT_ADAPTERS_ENABLED'] = $on;
};
$feed = static fn (string $kind, array $more = []): array => ['adapter_uuid' => $feedUuid, 'kind' => $kind, ...$more];
$server = static fn (string $kind, array $more = []): array => ['adapter_uuid' => $serverUuid, 'kind' => $kind, ...$more];

// Where adapters are off there is no such route.
$told('off', 404, $feed('health', ['source_connected' => true]));
array_pop($adapterOrder);
$adaptersOn('true');

$told('guest', 401, $feed('health'), []);
$told('no-tenant', 401, $feed('health'), ['Authorization' => 'Bearer '.ADAPTER_TOKEN]);
$told('unknown-tenant', 401, $feed('health'), [...$asTenant, 'X-Adapter-Tenant' => NO_SUCH]);
$told('wrong-token', 401, $feed('health'), [...$asTenant, 'Authorization' => 'Bearer recorded-adapter-token-012345678']);
$told('tenant-by-name', 500, $feed('health'), [...$asTenant, 'X-Adapter-Tenant' => 'acme']);
$told('runtime-token', 401, $feed('health'), [...$asTenant, 'Authorization' => 'Bearer recorded-runtime-token-0123456789']);

$sourceId = 'meter/7';
$sparkplugId = 'src-'.substr(hash('sha256', $sourceId), 0, 32);
$sample = ['source_device_id' => $sourceId, 'sparkplug_device_id' => $sparkplugId, 'preview' => ['metrics' => [['name' => 'energy', 'value' => 12.5]], 'topic' => 'meters/7']];
$run = ['run_id' => 'run-1', 'started_at' => '2026-01-10T09:00:00Z', 'outcome' => 'ok', 'state' => 'polling'];
$status = ['connection_uuid' => ADAPTER_CONNECTION, 'state' => 'connected', 'since' => '2026-01-10T09:00:00Z', 'points_read' => 12, 'points_bad' => 1, 'values_last_minute' => 40];
$point = static fn (string $key, string $reason = 'BadNodeIdUnknown'): array => ['source_id' => "ns=2;s={$key}", 'key' => $key, 'reason' => $reason];
$certificate = ['fingerprint' => str_repeat('ab', 32), 'subject' => 'CN=server.example.test', 'valid_from' => '2026-01-01T00:00:00Z', 'valid_to' => '2027-01-01T00:00:00Z',
    'application_uri' => 'urn:server.example.test', 'der' => base64_encode('a certificate')];
foreach ([
    'empty' => [], 'kind' => $feed('reading'), 'kind.list' => $feed('health', ['kind' => ['health']]), 'adapter' => ['adapter_uuid' => 'first', 'kind' => 'health'],
    'revision' => $feed('health', ['revision_uuid' => 'first']), 'health.types' => $feed('health', ['source_connected' => 'yes', 'upstream_connected' => 2, 'source_state' => 'waiting', 'retained' => []]),
    'health.null' => $feed('health', ['source_device_id' => null, 'preview' => null, 'reason' => null, 'input' => null, 'source' => null]),
    'sample.bare' => $feed('sample'), 'sample.types' => $feed('sample', ['source_device_id' => ['meter'], 'sparkplug_device_id' => 7, 'preview' => 'text']),
    'sample.long' => $feed('sample', [...$sample, 'source_device_id' => str_repeat('m', 129), 'sparkplug_device_id' => str_repeat('s', 81)]),
    'run.bare' => $feed('poll_run'), 'run.values' => $feed('poll_run', [...$run, 'run_id' => str_repeat('r', 65), 'started_at' => 'soon', 'outcome' => 'fine', 'state' => 'connected']),
    'failure.bare' => $feed('failure'), 'failure.long' => $feed('failure', ['report_id' => 'f-1', 'reason' => str_repeat('r', 301), 'error' => str_repeat('e', 301), 'input' => 'text', 'source' => 'ftp']),
    'outcomes.bare' => $feed('outcomes'), 'outcomes.types' => $feed('outcomes', ['report_id' => 'o-1', 'bucket' => 'then', 'counts' => 5]),
    'status.bare' => $server('connection_status'), 'status.values' => $server('connection_status', [...$status, 'connection_uuid' => 'first', 'state' => 'polling', 'since' => [], 'points_read' => -1, 'points_bad' => 1.5,
        'values_last_minute' => 'many', 'clock_difference_ms' => 'late', 'message' => str_repeat('m', 301), 'fix' => ['x'], 'security' => 'none', 'limits' => 3]),
    'refused.bare' => $server('refused_points'), 'refused.types' => $server('refused_points', ['connection_uuid' => ADAPTER_CONNECTION, 'points' => 'none', 'polled' => [['source_id' => 'a'], 'text', $point(str_repeat('k', 65))]]),
    'refused.rows' => $server('refused_points', ['connection_uuid' => ADAPTER_CONNECTION, 'points' => [['source_id' => str_repeat('s', 1025), 'key' => 7, 'reason' => str_repeat('r', 301)]], 'polled' => []]),
    'certificate.bare' => $server('server_certificate'), 'certificate.empty' => $server('server_certificate', ['connection_uuid' => ADAPTER_CONNECTION, 'presented' => ['subject' => 'CN=x']]),
    'certificate.values' => $server('server_certificate', ['connection_uuid' => ADAPTER_CONNECTION, 'presented' => [...$certificate, 'fingerprint' => 'AB', 'valid_from' => 'then', 'valid_to' => 7, 'der' => str_repeat('d', 16385), 'subject' => ['x']]]),
    'certificate.text' => $server('server_certificate', ['connection_uuid' => ADAPTER_CONNECTION, 'presented' => 'a certificate']),
] as $case => $body) {
    $told("check.{$case}", 422, $body);
}

$told('unknown-adapter', 404, ['adapter_uuid' => NO_SUCH, 'kind' => 'health']);
$told('other-organization', 404, ['adapter_uuid' => DB::table('device_adapters')->where('organization_id', '<>', $acme->getKey())->value('uuid') ?? NO_SUCH, 'kind' => 'health']);
$told('stale-revision', 204, $server('health', ['revision_uuid' => NO_SUCH, 'source_connected' => true]));

$told('health', 204, $feed('health', ['source_connected' => true, 'upstream_connected' => false, 'source_state' => 'retrying', 'more' => 'ignored']));
$told('health.part', 204, $feed('health', ['upstream_connected' => '1']));
$told('health.revision', 204, $server('health', ['revision_uuid' => ADAPTER_DESIRED, 'source_connected' => 0]));

$told('sample.other-id', 422, $feed('sample', [...$sample, 'sparkplug_device_id' => 'src-'.str_repeat('0', 32)]));
$told('sample', 204, $feed('sample', $sample));
$told('sample.again', 204, $feed('sample', [...$sample, 'preview' => ['metrics' => [], 'retained' => 'theirs'], 'retained' => true]));
$told('sample.second', 204, $feed('sample', ['source_device_id' => 'meter/8', 'sparkplug_device_id' => 'src-'.substr(hash('sha256', 'meter/8'), 0, 32), 'preview' => ['first']]));

$told('diagnostic', 204, $feed('diagnostic', ['message' => 'Theirs.']));
$told('diagnostic.server', 204, $server('diagnostic', ['message' => 'The server closed the session.']));

$told('run', 204, $feed('poll_run', $run));
$told('run.finished', 204, $feed('poll_run', [...$run, 'finished_at' => '2026-01-10T09:00:05Z', 'http_status' => 200, 'pages' => 2, 'records' => 30, 'published' => 28, 'failed' => 1, 'duplicates' => 1,
    'cursor_before' => 'a', 'cursor_after' => 'b', 'committed_at' => '2026-01-10T09:00:05Z', 'revision_uuid' => null]));
$told('run.retrying', 204, $feed('poll_run', ['run_id' => 'run-2', 'started_at' => '2026-01-10T09:05:00Z', 'outcome' => 'retrying', 'state' => 'retrying', 'reason' => 'http_error', 'error' => str_repeat('é', 300),
    'http_status' => 503, 'next_attempt_at' => '2026-01-10T09:06:00Z']));

$told('failure.reason', 422, $feed('failure', ['report_id' => 'fail-0', 'reason' => 'timeout']));
$told('failure', 204, $feed('failure', ['report_id' => 'fail-1', 'reason' => 'decode_failed', 'error' => 'Unexpected token.', 'source' => 'webhook', 'received_at' => '2026-01-10T09:10:00Z', 'delivery_id' => 'd-1',
    'input' => ['topic' => 'hook', 'payload_base64' => base64_encode('{"a":1'), 'http' => ['path' => '/hooks/a/b', 'contentType' => 'application/json']]]));
$told('failure.again', 204, $feed('failure', ['report_id' => 'fail-1', 'reason' => 'validation_failed']));
$told('failure.bare', 204, $feed('failure', ['report_id' => 'fail-2', 'reason' => 'validation_failed', 'input' => ['topic' => 'meters/7', 'payload_base64' => 'not base64!']]));

$counted = ['decoded' => 5, 'decode_failed' => '3', 'duplicate' => 0, 'historical' => -2, 'weather' => 4, 'accepted' => 2000000, 'validation_failed' => 'some', 'paused' => 1.5];
$told('outcomes', 204, $feed('outcomes', ['report_id' => 'count-1', 'bucket' => '2026-01-10T09:40:00Z', 'counts' => $counted]));
$told('outcomes.again', 204, $feed('outcomes', ['report_id' => 'count-1', 'bucket' => '2026-01-10T09:40:00Z', 'counts' => $counted]));
$told('outcomes.more', 204, $feed('outcomes', ['report_id' => 'count-2', 'bucket' => '2026-01-10T09:59:59Z', 'counts' => ['decoded' => 2, 'rate_limited' => 1]]));
$told('outcomes.list', 204, $feed('outcomes', ['report_id' => 'count-3', 'bucket' => '2026-01-10T10:00:00Z', 'counts' => [4, 5]]));

$told('status.no-connection', 204, $feed('connection_status', $status));
$told('status.other-connection', 204, $server('connection_status', [...$status, 'connection_uuid' => NO_SUCH]));
$told('status', 204, $server('connection_status', [...$status, 'security' => ['policy' => 'Basic256Sha256', 'mode' => 'SignAndEncrypt'], 'limits' => ['max_nodes_per_read' => 1000], 'clock_difference_ms' => '-250']));
$told('status.unreachable', 204, $server('connection_status', [...$status, 'state' => 'unreachable', 'since' => '2026-01-10T09:30:00Z', 'reason' => 'timeout', 'message' => 'No answer.', 'fix' => 'Check the address.',
    'points_read' => '0', 'points_bad' => 0, 'values_last_minute' => 0]));
$told('status.unreachable.again', 204, $server('connection_status', [...$status, 'state' => 'unreachable', 'since' => '2026-01-10T09:30:00Z', 'reason' => 'timeout']));

$told('refused', 204, $server('refused_points', ['connection_uuid' => ADAPTER_CONNECTION, 'points' => [[...$point('flow'), 'extra' => 'kept?'], $point('level', 'BadNotReadable')], 'polled' => [$point('speed', 'BadMonitoredItemFilterUnsupported')]]));
$told('refused.again', 204, $server('refused_points', ['connection_uuid' => ADAPTER_CONNECTION, 'points' => [$point('flow', 'BadUserAccessDenied')], 'polled' => []]));

$told('certificate', 204, $server('server_certificate', ['connection_uuid' => ADAPTER_CONNECTION, 'presented' => $certificate]));
$told('certificate.again', 204, $server('server_certificate', ['connection_uuid' => ADAPTER_CONNECTION, 'presented' => $certificate]));
// A certificate that changed stays stopped until a person accepts the new one.
$told('status.held', 204, $server('connection_status', $status));
$told('status.stopped', 204, $server('connection_status', [...$status, 'state' => 'stopped', 'reason' => 'stopped_by_runtime']));

$stamp = "~ '^\\d{4}-\\d\\d-\\d\\dT\\d\\d:\\d\\d:\\d\\d\\+00:00$'";
$adapterEffects = strtr(<<<'SQL'
    select json_build_object(
        'adapters', (select json_agg(json_build_object('name', name, 'status', status, 'diagnostic', diagnostic, 'health', health::jsonb - 'checked_at' - 'last_message_at',
            'checked', health->>'checked_at' :stamp, 'messaged', health->>'last_message_at' :stamp, 'poll_state', poll_state::jsonb) order by name) from public.device_adapters),
        'candidates', (select json_agg(json_build_object('adapter', (select name from public.device_adapters a where a.id = c.device_adapter_id), 'organization', (select slug from public.organizations o where o.id = c.organization_id),
            'source', c.source_device_id, 'sparkplug', c.sparkplug_device_id, 'preview', c.preview::jsonb, 'status', c.status, 'seen', c.last_seen_at > now() at time zone 'UTC' - interval '1 day',
            'made', c.created_at is not null and c.updated_at is not null) order by c.source_device_id) from public.device_adapter_candidates c where c.id > :candidates),
        'runs', (select json_agg(json_build_object('run', run_id, 'organization', (select slug from public.organizations o where o.id = r.organization_id), 'revision', revision_uuid, 'started_at', started_at, 'finished_at', finished_at,
            'outcome', outcome, 'http_status', http_status, 'pages', pages, 'records', records, 'published', published, 'failed', failed, 'duplicates', duplicates, 'cursor_before', cursor_before,
            'cursor_after', cursor_after, 'error', error, 'next_attempt_at', next_attempt_at, 'made', created_at is not null and updated_at is not null) order by run_id) from public.device_adapter_poll_runs r),
        'deliveries', (select json_agg(json_build_object('report', report_id, 'kind', kind, 'reason', reason, 'source', source, 'received_at', case when received_at > now() at time zone 'UTC' - interval '1 day' then 'now' else received_at::text end,
            'address', source_address, 'path', path, 'content_type', content_type, 'size', size, 'delivery_id', delivery_id, 'error', error, 'input', input::jsonb) order by report_id)
            from public.device_adapter_deliveries where id > :deliveries),
        'reports', (select json_agg(report_id order by report_id) from public.device_adapter_reports),
        'counts', (select json_agg(json_build_object('bucket', bucket, 'outcome', outcome, 'count', count, 'adapter', (select name from public.device_adapters a where a.id = n.device_adapter_id)) order by bucket, outcome)
            from public.device_adapter_outcome_counts n),
        'connection', (select json_build_object('state', state, 'status', status::jsonb - 'checked_at' - 'sources' - 'problems', 'checked', status->>'checked_at' :stamp,
            'problems', (select json_agg(json_build_object('reason', p.value->>'reason', 'at', case when p.value->>'at' :stamp then 'now' else p.value->>'at' end) order by p.ordinality)
                from jsonb_array_elements(status::jsonb->'problems') with ordinality p),
            'sources', (select json_agg(json_build_object('ours', s.key = (select uuid::text from public.device_adapters where name = 'Building server'), 'read', s.value->'points_read', 'bad', s.value->'points_bad',
                'last_minute', s.value->'values_last_minute', 'checked', s.value->>'checked_at' :stamp,
                'minutes', (select json_agg(json_build_object('stamped', m.key :stamp and m.key like '%:00+00:00', 'values', m.value)) from jsonb_each(s.value->'minutes') m))) from jsonb_each(status::jsonb->'sources') s),
            'refused', (select json_agg((p.value - 'first_seen' - 'last_seen' - 'adapter_uuid') || jsonb_build_object('ours', p.value->>'adapter_uuid' = (select uuid::text from public.device_adapters where name = 'Building server'),
                'first', p.value->>'first_seen' :stamp, 'last', p.value->>'last_seen' :stamp, 'ordered', p.value->>'first_seen' <= p.value->>'last_seen') order by p.ordinality)
                from jsonb_array_elements(refused_points::jsonb) with ordinality p),
            'pending', pending_server_certificate::jsonb, 'certificate', server_certificate::jsonb)
            from public.adapter_connections where uuid = '00000000-0000-4000-8000-0000000a00c1'),
        'activity', (select json_agg(json_build_object('event', event, 'organization', (select slug from public.organizations where id = organization_id), 'subject_uuid', subject_uuid, 'causer', causer_id, 'properties', properties) order by id)
            from public.activity_log where id > :activity)
    )::text as effects
    SQL, [':stamp' => $stamp,
    ':candidates' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.device_adapter_candidates'),
    ':deliveries' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.device_adapter_deliveries'),
    ':activity' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.activity_log')]);
$examples['adapters.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $adapterEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($adapterEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapters.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $adapterOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('false');

/* ------------------------------------------ what the webhook receiver reports */

// The webhook receiver (spec 020, ADR-022) reports every ten seconds what it took and
// turned away for each webhook source: outcome counts, the secrets that were used, and
// a few rejections and samples. It signs with the receiver's token and keeps a report
// that failed, to send it again.
const RECEIVER_TOKEN = 'recorded-receiver-token-0123456789';
const RECEIVER_SECRET = '00000000-0000-4000-8000-0000000b00a1';
$receiverSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        feed bigint := (select id from public.device_adapters where organization_id = acme and name = 'Vendor feed');
    begin
        update public.device_adapters set ingest_id = 'recorded-ingest-0001' where id = feed;
        insert into public.device_adapter_webhook_secrets (uuid, organization_id, device_adapter_id, label, origin, secret, last_used_at, created_at, updated_at)
            values ('00000000-0000-4000-8000-0000000b00a1', acme, feed, 'Recorded', 'generated', 'recorded', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
                   ('00000000-0000-4000-8000-0000000b00a2', acme, feed, 'Used later', 'generated', 'recorded', '2026-06-01 00:00:00', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    end
    $$
    SQL;
DB::unprepared($receiverSetup);
$examples['receiver.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $receiverSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$asReceiver = ['Authorization' => 'Bearer '.RECEIVER_TOKEN];
$receiverOrder = [];
$reported = static function (string $name, int $status, array $body, ?array $headers = null) use ($adapterReporter, $asReceiver, &$receiverOrder): void {
    $got = $adapterReporter->send("receiver.report.{$name}", 'POST', '/api/internal/adapters/receiver-reports', $body, $headers ?? $asReceiver);
    if ($got !== $status) {
        fwrite(STDERR, "NOTE the receiver report {$name} answered {$got}, not {$status}\n");
    }
    $receiverOrder[] = "receiver.report.{$name}";
};
$receiverToken = static function (string $token): void {
    putenv("IOT_WEBHOOK_RECEIVER_TOKEN={$token}");
    $_ENV['IOT_WEBHOOK_RECEIVER_TOKEN'] = $_SERVER['IOT_WEBHOOK_RECEIVER_TOKEN'] = $token;
};
$report = static fn (string $id, array $reports): array => ['schema_version' => 'receiver-report.v1', 'report_id' => $id, 'reports' => $reports];
$entry = static fn (string $adapter, array $more = []): array => ['adapter_uuid' => $adapter, 'outcomes' => [], 'secrets_used' => [], 'rejections' => [], 'samples' => [], ...$more];

// Where adapters are off, or the receiver has no token, there is no such route.
$receiverToken(RECEIVER_TOKEN);
$reported('off', 404, $report('rcv-0', []));
array_pop($receiverOrder);
$adaptersOn('true');
$receiverToken('');
$reported('no-token', 404, $report('rcv-0', []));
array_pop($receiverOrder);
$receiverToken('recorded-receiver-token-short');
$reported('short-token', 404, $report('rcv-0', []), ['Authorization' => 'Bearer recorded-receiver-token-short']);
array_pop($receiverOrder);
$receiverToken(RECEIVER_TOKEN);

$reported('guest', 401, $report('rcv-0', []), []);
$reported('wrong-token', 401, $report('rcv-0', []), ['Authorization' => 'Bearer recorded-receiver-token-012345678']);
$reported('tenant-token', 401, $report('rcv-0', []), $asTenant);

$rejection = ['at' => '2026-01-10T09:19:58.420Z', 'reason' => 'unauthenticated', 'address' => '203.0.113.7', 'path' => '', 'size' => 512, 'content_type' => 'application/json'];
$delivered = ['at' => '2026-01-10T09:19:57.100Z', 'delivery_id' => '00000000-0000-4000-8000-0000000b00d1', 'path' => '/uplink', 'query' => ['kind' => 'env'], 'content_type' => 'application/json',
    'headers' => ['user-agent' => 'vendor-cloud/2.4', 'x-vendor-event' => 'uplink'], 'size' => 46, 'body_base64' => base64_encode('[{"deviceId":"SNS-2001","temperature_c":21.5}]')];
foreach ([
    'empty' => [], 'version' => [...$report('rcv-0', []), 'schema_version' => 'receiver-report.v2'], 'id' => $report(str_repeat('r', 65), []), 'id.list' => [...$report('rcv-0', []), 'report_id' => ['rcv']],
    'reports.missing' => ['schema_version' => 'receiver-report.v1', 'report_id' => 'rcv-0'], 'reports.null' => [...$report('rcv-0', []), 'reports' => null], 'reports.text' => [...$report('rcv-0', []), 'reports' => 'none'],
    'reports.many' => $report('rcv-0', array_fill(0, 1001, $entry($feedUuid))),
    'entry.text' => $report('rcv-0', ['none', 7]), 'entry.bare' => $report('rcv-0', [[], ['adapter_uuid' => 'first']]),
    'entry.types' => $report('rcv-0', [$entry($feedUuid, ['outcomes' => 'many', 'secrets_used' => 3, 'rejections' => 'none', 'samples' => null])]),
    'entry.many' => $report('rcv-0', [$entry($feedUuid, ['rejections' => array_fill(0, 101, $rejection), 'samples' => array_fill(0, 101, $delivered)])]),
    'rows' => $report('rcv-0', [$entry($feedUuid, ['rejections' => [[], 'text', ['at' => 'then', 'reason' => 'refused'], ['at' => null, 'reason' => ['paused']]],
        'samples' => [[], 7, ['at' => 'then', 'body_base64' => str_repeat('a', 90001)], ['at' => '2026-01-10T09:00:00Z', 'body_base64' => ['a']]]]),
        $entry($serverUuid, ['samples' => [['at' => '2026-01-10T09:00:00Z']]])]),
] as $case => $body) {
    $reported("check.{$case}", 422, $body);
}

$reported('nothing', 204, $report('rcv-1', []));
// An adapter nobody has, and one that takes no webhooks, are passed over.
$reported('others', 204, $report('rcv-2', [$entry(NO_SUCH, ['outcomes' => ['accepted' => 5], 'samples' => [$delivered]]), $entry($serverUuid, ['outcomes' => ['accepted' => 5], 'rejections' => [$rejection]])]));
$full = $report('rcv-3', [$entry(NO_SUCH), $entry($feedUuid, [
    'outcomes' => ['accepted' => 12, 'unauthenticated' => 1, 'weather' => 3, 'decoded' => '2', 'paused' => 1.5, 'duplicate' => [1], 'too_large' => 0, 'rate_limited' => 2000000],
    'secrets_used' => [RECEIVER_SECRET => '2026-01-10T09:19:57.100Z', '00000000-0000-4000-8000-0000000b00a2' => '2026-01-10T09:19:57Z', NO_SUCH => '2026-01-10T09:19:57Z'],
    'rejections' => [$rejection, ['at' => '2026-01-10T09:20:00+05:30', 'reason' => 'too_large', 'more' => 'ignored']],
    'samples' => [$delivered, ['at' => '2026-01-10T09:21:00Z', 'body_base64' => 'e30='], [...$delivered, 'query' => [], 'headers' => [], 'size' => '70000', 'path' => '/a/é']],
])]);
$reported('full', 204, $full);
$reported('full.again', 204, $full);
// Twenty rejections and twenty samples of one adapter are kept from one report.
$reported('many', 204, $report('rcv-4', [$entry($feedUuid, ['outcomes' => ['unauthenticated' => 30, 'accepted' => 0], 'secrets_used' => [RECEIVER_SECRET => '2026-01-10T09:00:00Z'],
    'rejections' => array_map(static fn (int $n): array => [...$rejection, 'size' => $n], range(1, 25)), 'samples' => array_fill(0, 22, ['at' => '2026-01-10T09:22:00Z', 'body_base64' => 'e30='])])]));

$receiverEffects = strtr(<<<'SQL'
    select json_build_object(
        'delivered', (select health->>'last_delivery_at' :stamp from public.device_adapters where name = 'Vendor feed'),
        'untouched', (select health->>'last_delivery_at' is null from public.device_adapters where name = 'Building server'),
        'reports', (select json_agg(report_id order by report_id) from public.device_adapter_reports where report_id like 'rcv-%'),
        'counts', (select json_agg(json_build_object('outcome', outcome, 'count', count, 'adapter', (select name from public.device_adapters a where a.id = n.device_adapter_id),
            'organization', (select slug from public.organizations o where o.id = n.organization_id), 'hour', bucket = date_trunc('hour', bucket)) order by outcome)
            from public.device_adapter_outcome_counts n where bucket > now() at time zone 'UTC' - interval '2 hours'),
        'deliveries', (select json_agg(json_build_object('report', report_id, 'kind', kind, 'reason', reason, 'source', source, 'received_at', received_at, 'address', source_address, 'path', path,
            'content_type', content_type, 'size', size, 'delivery_id', delivery_id, 'error', error, 'input', input::jsonb, 'adapter', (select name from public.device_adapters a where a.id = d.device_adapter_id),
            'organization', (select slug from public.organizations o where o.id = d.organization_id), 'made', created_at is not null) order by report_id)
            from public.device_adapter_deliveries d where report_id like 'rcv-%'),
        'secrets', (select json_agg(json_build_object('label', label, 'last_used_at', last_used_at) order by label) from public.device_adapter_webhook_secrets
            where uuid in ('00000000-0000-4000-8000-0000000b00a1', '00000000-0000-4000-8000-0000000b00a2'))
    )::text as effects
    SQL, [':stamp' => $stamp]);
$examples['receiver.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $receiverEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($receiverEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['receiver.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $receiverOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('false');
$receiverToken('');

foreach (['device_adapter_reports', 'device_adapter_outcome_counts'] as $table) {
    DB::statement("delete from public.{$table}");
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
foreach ($adapterTables as $table) {
    $columns = collect(DB::select('select column_name from information_schema.columns where table_schema = ? and table_name = ? order by ordinal_position', ['public', $table]))
        ->pluck('column_name')->reject(fn (string $column) => $column === 'id')->map(fn (string $column) => '"'.$column.'"');
    DB::statement("update public.{$table} now set (".$columns->implode(', ').') = (select '.$columns->map(fn (string $column) => "was.{$column}")->implode(', ')
        ." from recorded_before.{$table} was where was.id = now.id) where exists (select 1 from recorded_before.{$table} was where was.id = now.id and was::text is distinct from now::text)");
}
foreach ($adapterTables as $table) {
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.id = now.id)");
}
DB::statement('drop schema recorded_before cascade');

/* ------------------------------------------ what the runtime reports of automations */

// The runtime reports what its automations do (ADR-031): an intent to act, the answer
// to a deployment, an execution it suspended, and a condition's transitions and a
// geofence's memberships. The tables they write are copied and put back; the fixtures
// are made by SQL a test runs again.
$workflowTables = ['automation_alert_devices' => null, 'automation_alerts' => 'id', 'automation_transitions' => 'id', 'automation_actions' => 'id', 'geofence_events' => 'id',
    'geofence_assignments' => 'id', 'device_location_bindings' => 'id', 'geofences' => 'id', 'automation_deployments' => 'id', 'automation_workflows' => 'id',
    'integration_events' => 'id', 'notification_events' => 'id', 'activity_log' => 'id', 'device_inbox' => 'uuid'];
$workflowWhole = ['integration_streams', 'billing_usage', 'billing_usage_shares', 'billing_overage'];
DB::statement('create schema if not exists recorded_before');
foreach ([...array_keys($workflowTables), ...$workflowWhole] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$workflowSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        admin bigint := (select min(id) from public.users);
        watch bigint := nextval('public.automation_workflows_id_seq');
        cold bigint := nextval('public.automation_workflows_id_seq');
        failing bigint := nextval('public.automation_workflows_id_seq');
        stopping bigint := nextval('public.automation_workflows_id_seq');
        review bigint := nextval('public.automation_workflows_id_seq');
        fence bigint := nextval('public.geofences_id_seq');
        located bigint := nextval('public.device_location_bindings_id_seq');
        single json := json_build_object('binding', json_build_object('device_uuid', pump.uuid));
        graph json := json_build_object('nodes', json_build_array(
                json_build_object('id', 'n-src', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'meter', 'parameter', 'temperature')),
                json_build_object('id', 'n-cmd', 'type', 'action.command.v1', 'config', json_build_object('settings', json_build_object('setpoint', 21.5, 'enabled', true), 'cooldown_seconds', 60)),
                json_build_object('id', 'n-alert', 'type', 'action.alert.v1', 'config', json_build_object('name', 'High', 'severity', 'warning')),
                json_build_object('id', 'n-event', 'type', 'action.event.v1', 'config', json_build_object('name', 'Door', 'limit', 5)),
                json_build_object('id', 'n-bad', 'type', 'action.command.v1', 'config', json_build_object('settings', json_build_array())),
                json_build_object('id', 'n-old', 'type', 'action.command.v1', 'config', json_build_object('binding', 'valve', 'value', 1))),
            'bindings', json_build_array(json_build_object('role', 'meter', 'device_uuid', pump.uuid, 'configuration_uuid', pump.applied_configuration_uuid, 'generation', 1)));
    begin
        insert into public.automation_workflows (id, uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at, deployment_generation, deployment_status,
                desired_deployment_uuid, applied_deployment_uuid, pending_operation_uuid, notification_settings) values
            (watch, '00000000-0000-4000-8000-0000000f0001', acme, 'Wander watch', '{"schema_version":"automation-workflow.v1"}', single, repeat('a', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 2, 'pending',
                '00000000-0000-4000-8000-0000000f0012', '00000000-0000-4000-8000-0000000f0011', '00000000-0000-4000-8000-0000000f0012', '{"enabled":true,"notify_on_clear":true,"recipient_ids":[]}'),
            (cold, '00000000-0000-4000-8000-0000000f0002', acme, 'Cold room', '{"schema_version":"automation-workflow.v2"}', graph, repeat('b', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 1, 'applied',
                '00000000-0000-4000-8000-0000000f0021', '00000000-0000-4000-8000-0000000f0021', null, null),
            (failing, '00000000-0000-4000-8000-0000000f0003', acme, 'Failing', '{"schema_version":"automation-workflow.v1"}', single, repeat('c', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 1, 'pending',
                '00000000-0000-4000-8000-0000000f0031', null, '00000000-0000-4000-8000-0000000f0031', null),
            (stopping, '00000000-0000-4000-8000-0000000f0004', acme, 'Stopping', '{"schema_version":"automation-workflow.v1"}', single, repeat('d', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 2, 'pending',
                null, '00000000-0000-4000-8000-0000000f0041', '00000000-0000-4000-8000-0000000f0042', null),
            (review, '00000000-0000-4000-8000-0000000f0005', acme, 'Review', '{"schema_version":"automation-workflow.v2"}', graph, repeat('e', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 1, 'applied',
                '00000000-0000-4000-8000-0000000f0051', '00000000-0000-4000-8000-0000000f0051', null, null);
        insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at) values
            ('00000000-0000-4000-8000-0000000f0011', watch, 1, 1, 'active', single, repeat('a', 64), 'succeeded', admin, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000f0012', watch, 2, 1, 'active', single, repeat('a', 64), 'pending', admin, '2026-01-10 09:00:00+00', null),
            ('00000000-0000-4000-8000-0000000f0021', cold, 1, 1, 'active', graph, repeat('b', 64), 'succeeded', admin, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000f0031', failing, 1, 1, 'active', single, repeat('c', 64), 'pending', admin, '2026-01-10 09:00:00+00', null),
            ('00000000-0000-4000-8000-0000000f0041', stopping, 1, 1, 'active', single, repeat('d', 64), 'succeeded', admin, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000f0042', stopping, 2, 1, 'inactive', null, null, 'pending', admin, '2026-01-10 09:00:00+00', null),
            ('00000000-0000-4000-8000-0000000f0051', review, 1, 1, 'active', graph, repeat('e', 64), 'succeeded', admin, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.geofences (id, uuid, organization_id, name, geometry, revision, created_at, updated_at)
            values (fence, '00000000-0000-4000-8000-0000000f0061', acme, 'Yard', '{"type":"Polygon","coordinates":[]}', 1, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_location_bindings (id, uuid, organization_id, device_id, configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid, max_age_seconds,
                max_future_skew_seconds, allow_unknown_accuracy, revision, updated_by, created_at, updated_at)
            values (located, '00000000-0000-4000-8000-0000000f0062', acme, pump.id, pump.applied_configuration_uuid, 1, '00000000-0000-4000-8000-0000000f0063', '00000000-0000-4000-8000-0000000f0064',
                300, 60, true, 1, admin, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.geofence_assignments (uuid, organization_id, geofence_id, device_location_binding_id, automation_workflow_id, policy, desired_geofence_revision, status, created_at, updated_at)
            values ('00000000-0000-4000-8000-0000000f0065', acme, fence, located, watch, '{}', 1, 'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
    end
    $$
    SQL;
DB::unprepared($workflowSetup);
$examples['workflows.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$pumpUuid = Device::where('code', 'pump-01')->where('organization_id', $acme->getKey())->value('uuid');
$eventOrder = [];
$eventNumber = 500;
// The runtime's reports again, as the events section sends them: the receiver's section named its own.
$report = static function (string $name, int $status, string $type, mixed $payload, ?string $uuid = null) use ($reporter, &$eventOrder, &$eventNumber): string {
    $uuid ??= sprintf('00000000-0000-4000-8000-eeee%08d', ++$eventNumber);
    $got = $reporter->send("events.{$name}", 'POST', '/api/internal/devices/events', ['uuid' => $uuid, 'type' => $type, 'payload' => $payload], RUNTIME);
    if ($got !== $status) {
        fwrite(STDERR, "NOTE the report {$name} answered {$got}, not {$status}\n");
    }
    $eventOrder[] = "events.{$name}";

    return $uuid;
};
const WATCH = '00000000-0000-4000-8000-0000000f0001';
const COLD = '00000000-0000-4000-8000-0000000f0002';
$intent = static fn (string $id, string $node, string $kind, array $config, array $more = []): array => ['id' => str_pad($id, 64, '0', STR_PAD_LEFT), 'operation_uuid' => '00000000-0000-4000-8000-0000000f0021',
    'organization_uuid' => $acmeUuid, 'workflow_uuid' => COLD, 'node_id' => $node, 'kind' => $kind, 'expires_at' => '2026-01-10T10:00:00Z', 'occurred_at' => '2026-01-10T09:00:00Z', 'config' => $config, ...$more];
$report('intent.check', 422, 'automation.intent.v1', ['id' => 'short', 'operation_uuid' => 'first', 'node_id' => str_repeat('n', 65), 'kind' => 'action.other.v1', 'expires_at' => 'then', 'config' => 'text']);
$report('intent.check.types', 422, 'automation.intent.v1', $intent('1', 'n-alert', 'action.alert.v1', ['name' => 'High'], ['id' => 123, 'node_id' => ['n-alert'], 'occurred_at' => ['now']]));
$report('intent.organization', 200, 'automation.intent.v1', $intent('2', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning'], ['organization_uuid' => NO_SUCH]));
$report('intent.workflow', 200, 'automation.intent.v1', $intent('3', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning'], ['workflow_uuid' => WATCH]));
$report('intent.operation', 200, 'automation.intent.v1', $intent('4', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning'], ['operation_uuid' => NO_SUCH]));
$report('intent.node', 422, 'automation.intent.v1', $intent('5', 'n-none', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning']));
$report('intent.kind', 422, 'automation.intent.v1', $intent('6', 'n-alert', 'action.event.v1', ['name' => 'High', 'severity' => 'warning']));
$report('intent.config', 422, 'automation.intent.v1', $intent('7', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'critical']));
$report('intent.config.more', 422, 'automation.intent.v1', $intent('8', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning', 'extra' => null]));
$report('intent.settings', 422, 'automation.intent.v1', $intent('9', 'n-bad', 'action.command.v1', ['binding' => 'x', 'value' => 1]));
$report('intent.alert', 200, 'automation.intent.v1', $intent('a1', 'n-alert', 'action.alert.v1', ['severity' => 'warning', 'name' => 'High']));
$report('intent.alert.again', 200, 'automation.intent.v1', $intent('a1', 'n-alert', 'action.alert.v1', ['severity' => 'warning', 'name' => 'High'], ['expires_at' => '2026-01-11T10:00:00Z']));
$report('intent.loose', 200, 'automation.intent.v1', $intent('a2', 'n-event', 'action.event.v1', ['name' => 'Door', 'limit' => '5.0']));
$report('intent.command', 200, 'automation.intent.v1', $intent('a3', 'n-cmd', 'action.command.v1', ['binding' => 'setpoint', 'value' => 21.5, 'cooldown_seconds' => 60, 'ttl_seconds' => null],
    ['note' => 'é/ü', 'expires_at' => '2026-01-10T10:00:00+05:30']));
$report('intent.command.other', 200, 'automation.intent.v1', $intent('a4', 'n-cmd', 'action.command.v1', ['ttl_seconds' => null, 'value' => true, 'binding' => 'enabled', 'cooldown_seconds' => 60]));
$report('intent.command.wrong', 422, 'automation.intent.v1', $intent('a5', 'n-cmd', 'action.command.v1', ['binding' => 'enabled', 'value' => true, 'cooldown_seconds' => 60]));
$report('intent.legacy', 200, 'automation.intent.v1', $intent('a6', 'n-old', 'action.command.v1', ['value' => true, 'binding' => 'valve']));

$outcome = static fn (string $workflow, string $operation, array $more = []): array => ['rule_uuid' => "00000000-0000-4000-8000-0000000f000{$workflow}",
    'organization_uuid' => $acmeUuid, 'operation_uuid' => "00000000-0000-4000-8000-0000000f00{$operation}", ...$more];
$report('deployment.check', 422, 'workflow.deployment.v1', ['rule_uuid' => 'first', 'organization_uuid' => $acmeUuid]);
$report('deployment.check.outcome', 422, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => 0, 'target' => 'paused', 'status' => 'done', 'diagnostic' => ['x']]));
$report('deployment.organization', 200, 'workflow.deployment.v1', $outcome('3', '31', ['organization_uuid' => NO_SUCH, 'generation' => 1, 'target' => 'active', 'status' => 'failed']));
$report('deployment.elsewhere', 200, 'workflow.deployment.v1', $outcome('3', '11', ['generation' => 1, 'target' => 'active', 'status' => 'failed']));
$report('deployment.generation', 422, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => 2, 'target' => 'active', 'status' => 'failed']));
$report('deployment.generation.text', 422, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => '1', 'target' => 'active', 'status' => 'failed']));
$report('deployment.target', 422, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => 1, 'target' => 'inactive', 'status' => 'failed']));
$report('deployment.failed', 200, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => 1, 'target' => 'active', 'status' => 'failed', 'diagnostic' => 'No room.']));
$report('deployment.failed.again', 200, 'workflow.deployment.v1', $outcome('3', '31', ['generation' => 1, 'target' => 'active', 'status' => 'succeeded']));
$report('deployment.stopped', 200, 'workflow.deployment.v1', $outcome('4', '42', ['generation' => 2, 'target' => 'inactive', 'status' => 'succeeded', 'diagnostic' => '  ']));

$transition = static fn (string $id, string $type, int $episode, array $more = []): array => ['rule_uuid' => WATCH, 'organization_uuid' => $acmeUuid,
    'operation_uuid' => '00000000-0000-4000-8000-0000000f0011', 'transition' => ['id' => str_pad($id, 64, '0', STR_PAD_LEFT), 'type' => $type, 'episode' => $episode,
        'rule_uuid' => WATCH, 'version_uuid' => '00000000-0000-4000-8000-0000000f0011', 'organization_uuid' => $acmeUuid, 'device_uuid' => $pumpUuid,
        'definition_hash' => str_repeat('a', 64), 'occurred_at' => '2026-01-10T09:00:00Z', 'event_id' => '00000000-0000-4000-8000-0000000f00e1', ...$more]];
$report('transition.check', 422, 'workflow.transition.v1', ['rule_uuid' => WATCH, 'organization_uuid' => $acmeUuid, 'operation_uuid' => '00000000-0000-4000-8000-0000000f0011', 'transition' => 'text']);
$report('transition.check.fields', 422, 'workflow.transition.v1', $transition('1', 'entered', 0, ['id' => 'short', 'definition_hash' => 7, 'occurred_at' => 'then']));
$report('transition.device', 422, 'workflow.transition.v1', $transition('2', 'activated', 1, ['device_uuid' => NO_SUCH]));
$report('transition.hash', 422, 'workflow.transition.v1', $transition('3', 'activated', 1, ['definition_hash' => str_repeat('f', 64)]));
$report('transition.version', 422, 'workflow.transition.v1', $transition('4', 'activated', 1, ['version_uuid' => null]));
$report('transition.graph', 422, 'workflow.transition.v1', ['rule_uuid' => COLD, 'organization_uuid' => $acmeUuid, 'operation_uuid' => '00000000-0000-4000-8000-0000000f0021',
    'transition' => [...$transition('5', 'activated', 1)['transition'], 'rule_uuid' => COLD, 'version_uuid' => '00000000-0000-4000-8000-0000000f0021']]);
$report('transition.activated', 200, 'workflow.transition.v1', $transition('t1', 'activated', 1, ['value' => 31.5]));
$report('transition.activated.again', 200, 'workflow.transition.v1', $transition('t1', 'activated', 1));
$report('transition.activated.other', 200, 'workflow.transition.v1', $transition('t2', 'activated', 1, ['occurred_at' => '2026-01-10T09:01:00Z']));
$report('transition.cleared', 200, 'workflow.transition.v1', $transition('t3', 'cleared', 1, ['occurred_at' => '2026-01-10T09:05:00Z', 'event_id' => null]));
$report('transition.cleared.first', 200, 'workflow.transition.v1', $transition('t4', 'cleared', 2, ['occurred_at' => '2026-01-10T09:20:00Z']));
$report('transition.activated.late', 200, 'workflow.transition.v1', $transition('t5', 'activated', 2, ['occurred_at' => '2026-01-10T09:10:00Z']));
$report('membership.check', 422, 'workflow.membership.v1', $transition('m0', 'activated', -1));
$report('membership.entered', 200, 'workflow.membership.v1', $transition('m1', 'entered', 0, ['occurred_at' => '2026-01-10T09:30:00Z', 'event_id' => '']));
$report('membership.entered.again', 200, 'workflow.membership.v1', $transition('m1', 'entered', 0));
$report('membership.exited', 200, 'workflow.membership.v1', $transition('m2', 'exited', 1, ['occurred_at' => '2026-01-10T09:40:00Z']));
$report('membership.device', 422, 'workflow.membership.v1', $transition('m3', 'exited', 1, ['device_uuid' => null]));

$report('suspended.check', 422, 'workflow.suspended.v1', ['rule_uuid' => WATCH]);
$report('suspended.pending', 200, 'workflow.suspended.v1', ['rule_uuid' => WATCH, 'organization_uuid' => $acmeUuid, 'operation_uuid' => '00000000-0000-4000-8000-0000000f0011']);
$report('suspended.review', 200, 'workflow.suspended.v1', ['rule_uuid' => '00000000-0000-4000-8000-0000000f0005', 'organization_uuid' => $acmeUuid,
    'operation_uuid' => '00000000-0000-4000-8000-0000000f0051', 'reason' => 'device_review_required: meter']);
// The pending deployment is carried out: the one applied before it is superseded.
$report('deployment.succeeded', 200, 'workflow.deployment.v1', $outcome('1', '12', ['generation' => 2, 'target' => 'active', 'status' => 'succeeded']));

$batch('workflows', 200, ['events' => [
    ['uuid' => '00000000-0000-4000-8000-eeee90000601', 'type' => 'automation.intent.v1', 'payload' => $intent('b1', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning'])],
    ['uuid' => '00000000-0000-4000-8000-eeee90000602', 'type' => 'automation.intent.v1', 'payload' => $intent('b2', 'n-alert', 'action.alert.v1', ['name' => 'Low', 'severity' => 'warning'])],
    ['uuid' => '00000000-0000-4000-8000-eeee90000603', 'type' => 'workflow.transition.v1', 'payload' => $transition('b3', 'activated', 3, ['occurred_at' => '2026-01-10T10:00:00Z'])],
    ['uuid' => '00000000-0000-4000-8000-eeee90000604', 'type' => 'workflow.suspended.v1', 'payload' => ['rule_uuid' => WATCH, 'organization_uuid' => NO_SUCH, 'operation_uuid' => NO_SUCH]],
]]);
$batch('workflows.invalid', 422, ['events' => [
    ['uuid' => '00000000-0000-4000-8000-eeee90000611', 'type' => 'automation.intent.v1', 'payload' => $intent('b4', 'n-alert', 'action.alert.v1', ['name' => 'High', 'severity' => 'warning'])],
    ['uuid' => '00000000-0000-4000-8000-eeee90000612', 'type' => 'workflow.deployment.v1', 'payload' => ['rule_uuid' => WATCH]],
]]);

$workflowEffects = strtr(<<<'SQL'
    select json_build_object(
        'workflows', (select json_agg(json_build_object('name', name, 'status', deployment_status, 'generation', deployment_generation, 'desired', desired_deployment_uuid,
            'applied', applied_deployment_uuid, 'pending', pending_operation_uuid, 'touched', updated_at > '2026-01-10 09:00:00') order by uuid)
            from public.automation_workflows where uuid::text like '00000000-0000-4000-8000-0000000f000%'),
        'deployments', (select json_agg(json_build_object('uuid', uuid, 'status', status, 'diagnostic', diagnostic, 'stopped_reason', stopped_reason,
            'completed', case when completed_at is null then null when completed_at = '2026-01-10 09:00:00+00' then 'before' else 'now' end) order by uuid)
            from public.automation_deployments where uuid::text like '00000000-0000-4000-8000-0000000f00%'),
        'actions', (select json_agg(json_build_object('id', a.id, 'deployment', (select uuid from public.automation_deployments d where d.id = a.automation_deployment_id),
            'organization', (select slug from public.organizations o where o.id = a.organization_id), 'node', a.node_id, 'kind', a.kind, 'status', a.status, 'intent', a.intent::jsonb,
            'command', a.command_uuid, 'diagnostic', a.diagnostic, 'expires_at', a.expires_at, 'made', a.created_at > now() - interval '1 day' and a.updated_at = a.created_at) order by a.id)
            from public.automation_actions a),
        'transitions', (select json_agg(json_build_object('id', t.id, 'deployment', (select uuid from public.automation_deployments d where d.id = t.automation_deployment_id),
            'transition', t.transition::jsonb, 'received', t.received_at > now() - interval '1 day') order by t.id) from public.automation_transitions t),
        'alerts', (select json_agg(json_build_object('episode', x.episode, 'kind', x.kind, 'severity', x.severity, 'organization', (select slug from public.organizations o where o.id = x.organization_id),
            'workflow', (select name from public.automation_workflows w where w.id = x.automation_workflow_id), 'deployment', (select uuid from public.automation_deployments d where d.id = x.automation_deployment_id),
            'activated_at', x.activated_at, 'cleared_at', x.cleared_at, 'activation', x.activation_transition_id, 'clear', x.clear_transition_id, 'stopped_reason', x.stopped_reason,
            'made', x.created_at > now() - interval '1 day', 'devices', (select json_agg(d.code order by d.code) from public.automation_alert_devices l join public.devices d on d.id = l.device_id where l.automation_alert_id = x.id))
            order by x.episode) from public.automation_alerts x where x.automation_workflow_id is not null),
        'notifications', (select json_agg(json_build_object('episode', x.episode, 'source', n.source, 'organization', (select slug from public.organizations where id = n.organization_id),
            'keyed', n.event_key = encode(sha256(('workflow:' || x.uuid || ':' || case when n.status = 'firing' then 'activated' else 'cleared' end)::bytea), 'hex'),
            'severity', n.severity, 'status', n.status, 'active', n.active, 'title', n.title, 'summary', n.summary,
            'linked', n.link = '/organizations/' || (select uuid from public.organizations where id = n.organization_id) || '/alerts/' || x.uuid,
            'occurred_at', n.occurred_at, 'occurrences', n.occurrences, 'seen', n.last_seen_at > now() at time zone 'UTC' - interval '1 day') order by x.episode, n.status)
            from public.notification_events n join public.automation_alerts x on n.incident_key = encode(sha256(('workflow:' || x.uuid)::bytea), 'hex')),
        'fences', (select json_agg(json_build_object('type', g.type, 'transition', g.transition_id, 'source_event_uuid', g.source_event_uuid, 'occurred_at', g.occurred_at,
            'organization', (select slug from public.organizations o where o.id = g.organization_id), 'fence', (select name from public.geofences f where f.id = g.geofence_id),
            'assignment', (select uuid from public.geofence_assignments a where a.id = g.geofence_assignment_id),
            'snapshot', (g.snapshot::jsonb - 'uuid') || jsonb_build_object('uuid_is_row', g.snapshot::jsonb->>'uuid' = g.uuid::text), 'recorded', g.recorded_at > now() - interval '1 day') order by g.id)
            from public.geofence_events g),
        'journal', (select json_agg(json_build_object('type', e.type, 'device_uuid', e.device_uuid, 'organization', (select slug from public.organizations o where o.id = e.organization_id),
            'resource', case when e.type like 'alert.%' then (select 'alert ' || x.episode from public.automation_alerts x where x.uuid = e.resource_uuid)
                when e.type like 'geofence.%' then (select 'fence ' || g.transition_id from public.geofence_events g where g.uuid = e.resource_uuid) else e.resource_uuid::text end,
            'snapshot', case when e.type like 'alert.%' then (e.snapshot::jsonb - 'uuid') when e.type like 'geofence.%' then (e.snapshot::jsonb - 'uuid') else e.snapshot::jsonb end,
            'occurred_at', e.occurred_at, 'sequence', e.sequence - coalesce((select b.sequence from (:streams) b where b.organization_id = e.organization_id), 0)) order by e.id)
            from public.integration_events e where e.id > :events),
        'activity', (select json_agg(json_build_object('log', log_name, 'description', description, 'event', event, 'organization', (select slug from public.organizations where id = organization_id),
            'subject_type', subject_type, 'subject_uuid', case when exists (select 1 from public.automation_alerts x where x.uuid::text = subject_uuid::text) then 'an alert' else subject_uuid::text end,
            'subject_name', subject_name, 'causer_type', causer_type, 'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id)
            from public.activity_log where id > :activity),
        'inbox', (select json_agg(json_build_object('uuid', uuid, 'type', type) order by uuid) from public.device_inbox where uuid::text like '00000000-0000-4000-8000-eeee%'),
        'usage', (select json_agg(json_build_object('account', a.name, 'kind', u.kind, 'count', u.count, 'overage', u.overage, 'this_month', u.month = date_trunc('month', now() at time zone 'UTC')::date)
            order by a.name, u.kind) from public.billing_usage u join public.billing_accounts a on a.id = u.billing_account_id where u.kind = 'alerts')
    )::text as effects
    SQL, [
        ':activity' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.activity_log'),
        ':events' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.integration_events'),
        ':streams' => ($streams = collect(DB::select('select organization_id, sequence from recorded_before.integration_streams order by organization_id'))
            ->map(fn (object $stream) => "select {$stream->organization_id}::bigint as organization_id, {$stream->sequence}::bigint as sequence")->implode(' union all ')) !== ''
            ? $streams : 'select null::bigint as organization_id, 0::bigint as sequence where false',
    ]);
$examples['workflows.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($workflowEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['workflows.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $eventOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Everything is put back as it was copied.
foreach ($workflowWhole as $table) {
    DB::statement("delete from public.{$table}");
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('delete from public.automation_alert_devices now where not exists (select 1 from recorded_before.automation_alert_devices was where was.automation_alert_id = now.automation_alert_id and was.device_id = now.device_id)');
foreach (array_filter($workflowTables) as $table => $key) {
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key})");
}
DB::statement('drop schema recorded_before cascade');

/* --------------------------------------------- what the automation worker does */

// The automation worker carries out the intents the runtime reported (DagActions::tick):
// an alert or an event, after checking that the automation still runs and its
// approver may still run it. The runtime asks before it sends a command an automation
// requested (automation-command-check). The fixtures are the workflows section's, with
// more workflows whose approvers differ, and actions made by SQL a test runs again.
$workerTables = [...$workflowTables, 'automation_settings' => 'organization_id'];
DB::statement('create schema if not exists recorded_before');
foreach ([...array_keys($workerTables), ...$workflowWhole] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$workerSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        admin bigint := (select id from public.users where email = 'admin@example.test');
        graph json := (select definition from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000f0002');
        made bigint;
        name text;
        n int := 0;
    begin
        insert into public.automation_settings (organization_id, enabled, stopped, revision) values (acme, true, false, 1)
            on conflict (organization_id) do update set enabled = true, stopped = false;
        update public.automation_deployments set command_grants = json_build_array(
                json_build_object('node_id', 'n-cmd', 'binding', 'meter', 'value', 21.5, 'cooldown_seconds', 60, 'max_per_minute', 2, 'expires_at', null),
                json_build_object('node_id', 'n-cmd', 'binding', 'meter', 'value', true, 'cooldown_seconds', 60, 'max_per_minute', 2, 'expires_at', '2026-01-01T00:00:00Z'),
                json_build_object('node_id', 'n-cmd', 'binding', 'meter', 'value', 7, 'cooldown_seconds', 60, 'max_per_minute', 2, 'expires_at', '2099-01-01T00:00:00Z')),
            definition = json_build_object('nodes', graph->'nodes', 'bindings', json_build_array(json_build_object('role', 'meter', 'device_uuid', pump.uuid,
                'configuration_uuid', pump.applied_configuration_uuid, 'generation', pump.applied_generation)))
          where uuid = '00000000-0000-4000-8000-0000000f0021';
        -- The same automation, approved by nobody who is left, by a member who may not run it, by a super administrator, and with a device that moved on.
        foreach name in array array['Unapproved', 'Viewer', 'Staff', 'Moved on'] loop
            n := n + 1;
            insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at, deployment_generation, deployment_status,
                    desired_deployment_uuid, applied_deployment_uuid)
                values (('00000000-0000-4000-8000-0000000f00' || (5 + n) || '0')::uuid, acme, name, '{"schema_version":"automation-workflow.v2"}', graph, repeat('b', 64),
                    '2026-01-10 09:00:00', '2026-01-10 09:00:00', 1, 'applied', ('00000000-0000-4000-8000-0000000f00' || (5 + n) || '1')::uuid, ('00000000-0000-4000-8000-0000000f00' || (5 + n) || '1')::uuid)
                returning id into made;
            insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at, command_grants)
                select ('00000000-0000-4000-8000-0000000f00' || (5 + n) || '1')::uuid, made, 1, 1, 'active',
                    case when name = 'Moved on' then json_build_object('nodes', graph->'nodes', 'bindings', json_build_array(json_build_object('role', 'meter', 'device_uuid', pump.uuid,
                        'configuration_uuid', pump.applied_configuration_uuid, 'generation', 99))) else d.definition end,
                    repeat('b', 64), 'succeeded', case name when 'Unapproved' then null when 'Viewer' then (select id from public.users where email = 'viewer@example.test')
                        when 'Staff' then (select id from public.users where email = 'super@example.test') else admin end, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', d.command_grants
                  from public.automation_deployments d where d.uuid = '00000000-0000-4000-8000-0000000f0021';
        end loop;
        insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, command_uuid, expires_at, created_at, updated_at)
            select rpad(a.id, 64, '0'), acme, (select id from public.automation_deployments where uuid = a.deployment::uuid), a.node, a.kind, a.status,
                json_build_object('id', rpad(a.id, 64, '0'), 'kind', a.kind, 'node_id', a.node, 'occurred_at', '2026-01-10T09:00:00Z', 'config', a.config::json,
                    'workflow_uuid', (select w.uuid from public.automation_workflows w join public.automation_deployments d on d.automation_workflow_id = w.id where d.uuid = a.deployment::uuid)) :: jsonb || a.more::jsonb,
                a.command::uuid, a.expires::timestamptz, '2026-01-10 09:00:00+00', ('2026-01-10 09:00:00+00'::timestamptz + make_interval(secs => a.place))
              from (values
                (1, 'a1', '00000000-0000-4000-8000-0000000f0021', 'n-alert', 'action.alert.v1', 'accepted', '{"name":"High","severity":"warning"}', '{"transition":"activated","episode":1}', null, '2099-01-01 00:00:00+00'),
                (2, 'a2', '00000000-0000-4000-8000-0000000f0021', 'n-alert', 'action.alert.v1', 'accepted', '{"name":"High","severity":"warning"}', '{"transition":"cleared","episode":1,"occurred_at":"2026-01-10T09:05:00Z"}', null, '2099-01-01 00:00:00+00'),
                (3, 'a3', '00000000-0000-4000-8000-0000000f0021', 'n-event', 'action.event.v1', 'accepted', '{"name":"Door","limit":5}', '{"occurred_at":"2026-01-10T09:02:00+05:30"}', null, '2099-01-01 00:00:00+00'),
                (4, 'a4', '00000000-0000-4000-8000-0000000f0011', 'n-alert', 'action.alert.v1', 'accepted', '{"name":"High","severity":"warning"}', '{"transition":"activated","episode":1}', null, '2099-01-01 00:00:00+00'),
                (5, 'a5', '00000000-0000-4000-8000-0000000f0021', 'n-event', 'action.event.v1', 'accepted', '{"name":"Door","limit":5}', '{}', null, '2026-01-10 10:00:00+00'),
                (6, 'a6', '00000000-0000-4000-8000-0000000f0061', 'n-event', 'action.event.v1', 'accepted', '{"name":"Door","limit":5}', '{}', null, '2099-01-01 00:00:00+00'),
                (7, 'a7', '00000000-0000-4000-8000-0000000f0071', 'n-event', 'action.event.v1', 'accepted', '{"name":"Door","limit":5}', '{}', null, '2099-01-01 00:00:00+00'),
                (8, 'a8', '00000000-0000-4000-8000-0000000f0081', 'n-event', 'action.event.v1', 'accepted', '{"name":"Door","limit":5}', '{}', null, '2099-01-01 00:00:00+00'),
                (9, 'a9', '00000000-0000-4000-8000-0000000f0081', 'n-alert', 'action.alert.v1', 'accepted', '{"name":"High","severity":"warning"}', '{"transition":"activated","episode":4}', null, '2099-01-01 00:00:00+00'),
                (10, 'c1', '00000000-0000-4000-8000-0000000f0021', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c01', '2099-01-01 00:00:00+00'),
                (11, 'c2', '00000000-0000-4000-8000-0000000f0021', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":22}', '{}', '00000000-0000-4000-8000-0000000f0c02', '2099-01-01 00:00:00+00'),
                (12, 'c3', '00000000-0000-4000-8000-0000000f0021', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c03', '2026-01-10 10:00:00+00'),
                (13, 'c4', '00000000-0000-4000-8000-0000000f0021', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":true}', '{}', '00000000-0000-4000-8000-0000000f0c04', '2099-01-01 00:00:00+00'),
                (14, 'c5', '00000000-0000-4000-8000-0000000f0071', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c05', '2099-01-01 00:00:00+00'),
                (15, 'c6', '00000000-0000-4000-8000-0000000f0091', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c06', '2099-01-01 00:00:00+00'),
                (16, 'c7', '00000000-0000-4000-8000-0000000f0081', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":7}', '{}', '00000000-0000-4000-8000-0000000f0c07', '2099-01-01 00:00:00+00'),
                (17, 'c8', '00000000-0000-4000-8000-0000000f0021', 'n-cmd', 'action.command.v1', 'failed', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c08', '2099-01-01 00:00:00+00'),
                (18, 'c9', '00000000-0000-4000-8000-0000000f0061', 'n-cmd', 'action.command.v1', 'accepted', '{"binding":"meter","value":21.5}', '{}', '00000000-0000-4000-8000-0000000f0c09', '2099-01-01 00:00:00+00')
              ) as a(place, id, deployment, node, kind, status, config, more, command, expires);
    end
    $$
    SQL;
DB::unprepared($workflowSetup);
DB::unprepared($workerSetup);
$examples['worker.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowSetup.";\n".$workerSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// The worker's ticks, in the order its queue gives them.
$ticked = DB::table('automation_actions')->whereIn('status', ['accepted', 'dispatched'])->where('kind', '!=', 'action.command.v1')->orderBy('updated_at')->pluck('id')->all();
foreach ($ticked as $id) {
    app(DagActions::class)->tick($id);
}
$examples['worker.ticks'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $ticked, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$checker = $browser();
$checks = [];
$check = static function (string $name, int $status, mixed $body, array $headers = RUNTIME) use ($checker, &$checks): void {
    $got = $checker->send("command-check.{$name}", 'POST', '/api/internal/devices/automation-command-check', $body, $headers);
    if ($got !== $status) {
        fwrite(STDERR, "NOTE the command check {$name} answered {$got}, not {$status}\n");
    }
    $checks[] = "command-check.{$name}";
};
$action = static fn (string $id): string => str_pad($id, 64, '0', STR_PAD_RIGHT);
$check('guest', 401, ['action_id' => $action('c1'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c01'], []);
$check('check', 422, ['action_id' => 'short', 'command_uuid' => 'first']);
$check('check.empty', 422, []);
$check('check.types', 422, ['action_id' => 123, 'command_uuid' => ['00000000-0000-4000-8000-0000000f0c01']]);
$check('unknown', 200, ['action_id' => $action('ff'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c01']);
$check('allowed', 200, ['action_id' => $action('c1'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c01']);
$check('allowed.again', 200, ['action_id' => $action('c1'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c01']);
$check('other-command', 200, ['action_id' => $action('c1'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c02']);
$check('ungranted', 200, ['action_id' => $action('c2'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c02']);
$check('expired', 200, ['action_id' => $action('c3'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c03']);
$check('grant-expired', 200, ['action_id' => $action('c4'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c04']);
$check('viewer', 200, ['action_id' => $action('c5'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c05']);
$check('moved-on', 200, ['action_id' => $action('c6'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c06']);
$check('super', 200, ['action_id' => $action('c7'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c07']);
$check('finished', 200, ['action_id' => $action('c8'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c08']);
$check('unapproved', 200, ['action_id' => $action('c9'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c09']);
DB::table('automation_settings')->where('organization_id', $acme->getKey())->update(['stopped' => true]);
$check('stopped', 200, ['action_id' => $action('c7'), 'command_uuid' => '00000000-0000-4000-8000-0000000f0c07']);
DB::table('automation_settings')->where('organization_id', $acme->getKey())->update(['stopped' => false]);
$examples['command-check.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $checks, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$workerEffects = strtr(<<<'SQL'
    select json_build_object(
        'actions', (select json_agg(json_build_object('id', a.id, 'status', a.status, 'diagnostic', a.diagnostic, 'command', a.command_uuid,
            'authorized', a.dispatch_authorized_at is not null and a.dispatch_authorized_at > now() - interval '1 day', 'touched', a.updated_at > now() - interval '1 day') order by a.id)
            from public.automation_actions a),
        'alerts', (select json_agg(json_build_object('episode', x.episode, 'workflow', (select name from public.automation_workflows w where w.id = x.automation_workflow_id),
            'deployment', (select uuid from public.automation_deployments d where d.id = x.automation_deployment_id), 'activated_at', x.activated_at, 'cleared_at', x.cleared_at,
            'activation', x.activation_transition_id, 'clear', x.clear_transition_id,
            'devices', (select json_agg(d.code order by d.code) from public.automation_alert_devices l join public.devices d on d.id = l.device_id where l.automation_alert_id = x.id))
            order by x.episode, x.automation_workflow_id) from public.automation_alerts x where x.automation_workflow_id is not null),
        'notifications', (select json_agg(json_build_object('episode', x.episode, 'status', n.status, 'active', n.active, 'title', n.title, 'summary', n.summary, 'occurred_at', n.occurred_at,
            'keyed', n.event_key = encode(sha256(('workflow:' || x.uuid || ':' || case when n.status = 'firing' then 'activated' else 'cleared' end)::bytea), 'hex'))
            order by x.episode, x.automation_workflow_id, n.status)
            from public.notification_events n join public.automation_alerts x on n.incident_key = encode(sha256(('workflow:' || x.uuid)::bytea), 'hex')),
        'journal', (select json_agg(json_build_object('type', e.type, 'device_uuid', e.device_uuid, 'organization', (select slug from public.organizations o where o.id = e.organization_id),
            'resource', case when e.type like 'alert.%' then (select 'alert ' || x.episode from public.automation_alerts x where x.uuid = e.resource_uuid) else e.resource_uuid::text end,
            'snapshot', case when e.type like 'alert.%' then (e.snapshot::jsonb - 'uuid') else e.snapshot::jsonb end,
            'occurred_at', e.occurred_at, 'sequence', e.sequence - coalesce((select b.sequence from (:streams) b where b.organization_id = e.organization_id), 0)) order by e.id)
            from public.integration_events e where e.id > :events),
        'activity', (select json_agg(json_build_object('description', description, 'organization', (select slug from public.organizations where id = organization_id),
            'subject_uuid', case when exists (select 1 from public.automation_alerts x where x.uuid::text = subject_uuid::text) then 'an alert' else subject_uuid::text end,
            'causer', (select email from public.users where id = causer_id), 'properties', properties) order by id)
            from public.activity_log where id > :activity),
        'usage', (select json_agg(json_build_object('account', a.name, 'kind', u.kind, 'count', u.count) order by a.name, u.kind)
            from public.billing_usage u join public.billing_accounts a on a.id = u.billing_account_id where u.kind = 'alerts')
    )::text as effects
    SQL, [
        ':activity' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.activity_log'),
        ':events' => (string) (int) DB::scalar('select coalesce(max(id), 0) from recorded_before.integration_events'),
        ':streams' => ($streams = collect(DB::select('select organization_id, sequence from recorded_before.integration_streams order by organization_id'))
            ->map(fn (object $stream) => "select {$stream->organization_id}::bigint as organization_id, {$stream->sequence}::bigint as sequence")->implode(' union all ')) !== ''
            ? $streams : 'select null::bigint as organization_id, 0::bigint as sequence where false',
    ]);
$examples['worker.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workerEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($workerEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

foreach ($workflowWhole as $table) {
    DB::statement("delete from public.{$table}");
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('delete from public.automation_alert_devices now where not exists (select 1 from recorded_before.automation_alert_devices was where was.automation_alert_id = now.automation_alert_id and was.device_id = now.device_id)');
foreach (array_filter($workerTables) as $table => $key) {
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key})");
}
DB::statement('insert into public.automation_settings select * from recorded_before.automation_settings on conflict (organization_id) do nothing');
DB::statement('drop schema recorded_before cascade');

/* ------------------------------------------------ what the alerts worker sends */

// An automation alert's transition writes, for each recipient the automation names, an
// email delivery and the bell's copy, and queues the email on the alerts queue
// (AlertProjector). The alerts worker sends each one after checking the recipient may
// still have it (DeliverAlertEmail, AlertRecipientCheck). The fixtures are the automation
// worker's; the Cold room automation now notifies five people, of whom one may have
// every email, one only recovery emails and three none at all.
$alertTables = [...$workerTables, 'automation_alert_deliveries' => 'id', 'automation_alert_delivery_attempts' => 'id', 'notifications' => 'id',
    'notification_preferences' => 'id', 'jobs' => 'id', 'billing_allowance_overrides' => null];
DB::statement('create schema if not exists recorded_before');
foreach ([...array_keys($alertTables), ...$workflowWhole] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
// Every binding names its configuration: one that names none makes PHP's AlertTrigger
// compare a uuid column with '' and answer 500.
$alertSetup = <<<'SQL'
    update public.automation_workflows set notification_settings = json_build_object('enabled', true, 'notify_on_clear', true, 'recipient_ids', json_build_array(
            (select id from public.users where email = 'admin@example.test'), (select id from public.users where email = 'twostep@example.test'),
            (select id from public.users where email = 'viewer@example.test'), (select id from public.users where email = 'nobody@example.test'),
            (select id from public.users where email = 'super@example.test')))
      where uuid = '00000000-0000-4000-8000-0000000f0002';
    insert into public.notification_preferences (user_id, email_enabled, revision, grid, created_at, updated_at)
      select id, true, 1, '{"workflow":{"critical":true,"warning":false,"info":true,"recovery":true},"service":{"critical":false,"warning":false,"info":false,"recovery":false},"watchdog":{"critical":false,"warning":false,"info":false,"recovery":false}}',
        '2026-01-10 08:00:00', '2026-01-10 08:00:00'
      from public.users where email = 'twostep@example.test';
    delete from public.jobs
    SQL;
DB::unprepared($workflowSetup);
DB::unprepared($workerSetup);
DB::unprepared($alertSetup);
$examples['alerts.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowSetup.";\n".$workerSetup.";\n".$alertSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
// The alerts worker's turn: each job queued so far, in order.
$deliver = static function (): void {
    foreach (DB::table('jobs')->where('queue', 'alerts')->orderBy('id')->get() as $row) {
        DB::table('jobs')->where('id', $row->id)->delete();
        app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
    }
};
// The alert opens: the brand is in effect, so its name signs the email.
app(DagActions::class)->tick(str_pad('a1', 64, '0', STR_PAD_RIGHT));
$deliver();
// The brand lapses before the alert clears: the platform's name signs it.
DB::table('billing_allowance_overrides')->where('billing_account_id', $acme->billing_account_id)->where('kind', 'branding')->update(['value' => 0]);
app(DagActions::class)->tick(str_pad('a2', 64, '0', STR_PAD_RIGHT));
$deliver();
$examples['alerts.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => app('mail.manager')->mailer('array')->getSymfonyTransport()->messages()
        ->map(function ($sent): array {
            $email = $sent->getOriginalMessage();

            return [
                'from' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getFrom()),
                'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getTo()),
                'subject' => $email->getSubject(),
                'text' => $email->getTextBody(),
                'html' => $email->getHtmlBody(),
                'message_id' => $email->getHeaders()->get('Message-ID')?->getBodyAsString(),
            ];
        })->values()->all()]];
config(['mail.default' => 'log']);
app('mail.manager')->forgetMailers();

$alertEffects = strtr(<<<'SQL'
    select json_build_object(
        'deliveries', (select json_agg(json_build_object('episode', x.episode, 'recipient', u.email, 'type', d.type, 'channel', d.channel, 'status', d.status,
            'attempts', d.attempts, 'cycle_attempts', d.cycle_attempts, 'retry_generation', d.retry_generation, 'diagnostic', d.diagnostic, 'sent', d.sent_at is not null,
            'history', (select json_agg(json_build_object('attempt', h.attempt, 'status', h.status) order by h.id) from public.automation_alert_delivery_attempts h where h.automation_alert_delivery_id = d.id))
            order by x.episode, d.type, u.email, d.channel)
            from public.automation_alert_deliveries d join public.automation_alerts x on x.id = d.automation_alert_id join public.users u on u.id = d.recipient_id),
        'bell', (select json_agg(json_build_object('recipient', u.email, 'type', n.type, 'notifiable_type', n.notifiable_type, 'read', n.read_at is not null,
            'data', (n.data - 'alert_uuid') || jsonb_build_object('alert', (select 'alert ' || x.episode from public.automation_alerts x where x.uuid::text = n.data->>'alert_uuid')))
            order by n.data->>'transition', u.email)
            from public.notifications n join public.users u on u.id = n.notifiable_id where n.type = 'alert'),
        'queued', (select count(*) from public.jobs),
        'alerts', (select json_agg(json_build_object('episode', x.episode, 'activated_at', x.activated_at, 'cleared_at', x.cleared_at) order by x.episode)
            from public.automation_alerts x where x.automation_workflow_id is not null)
    )::text as effects
    SQL, []);
$examples['alerts.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $alertEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($alertEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

foreach ($workflowWhole as $table) {
    DB::statement("delete from public.{$table}");
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('delete from public.automation_alert_devices now where not exists (select 1 from recorded_before.automation_alert_devices was where was.automation_alert_id = now.automation_alert_id and was.device_id = now.device_id)');
// Children first: the deliveries' attempts, then the deliveries, then their alerts.
foreach (['automation_alert_delivery_attempts', 'automation_alert_deliveries', 'notifications', 'notification_preferences', 'jobs', ...array_keys(array_filter($workerTables))] as $table) {
    $key = $alertTables[$table];
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key})");
}
DB::statement('update public.billing_allowance_overrides now set value = was.value from recorded_before.billing_allowance_overrides was where was.billing_account_id = now.billing_account_id and was.kind = now.kind');
DB::statement('insert into public.automation_settings select * from recorded_before.automation_settings on conflict (organization_id) do nothing');
DB::statement('drop schema recorded_before cascade');

/* ------------------------------------------------------ what alert pushes send */

// An alert transition also pushes to the phones of the people its automation names who
// have push on (DeliverAlertPush, spec 033): an encrypted body to every device's push
// service, what each answered, and from the fourth activation in a minute a summary
// instead (DeliverPushSummary). The fixtures are the alerts section's, with push on for
// two people, devices whose push services answer in every way, and four more episodes.
$app = $boot();
$pushTables = [...$alertTables, 'push_devices' => 'id', 'push_summaries' => 'id'];
DB::statement('create schema if not exists recorded_before');
foreach ([...array_keys($pushTables), ...$workflowWhole] as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
// The deployment's VAPID pair and each device's keys are made for the recording; the
// test decrypts what was sent with the devices' private keys.
$vapid = \Minishlink\WebPush\VAPID::createVapidKeys();
config(['webpush.vapid.public_key' => $vapid['publicKey'], 'webpush.vapid.private_key' => $vapid['privateKey'], 'webpush.vapid.subject' => null]);
$subscriber = static function (): array {
    $key = openssl_pkey_new(['curve_name' => 'prime256v1', 'private_key_type' => OPENSSL_KEYTYPE_EC]);
    $ec = openssl_pkey_get_details($key)['ec'];
    $pad = static fn (string $bytes): string => str_pad($bytes, 32, "\0", STR_PAD_LEFT);
    $b64 = static fn (string $bytes): string => rtrim(strtr(base64_encode($bytes), '+/', '-_'), '=');

    return ['public' => $b64("\x04".$pad($ec['x']).$pad($ec['y'])), 'private' => $b64($pad($ec['d'])), 'auth' => $b64(random_bytes(16))];
};
$pushSetup = <<<'SQL'
    insert into public.notification_preferences (user_id, email_enabled, revision, grid, push_enabled, push_levels, push_revision, created_at, updated_at)
      select id, true, 1, '{"workflow":{"critical":true,"warning":true,"info":true,"recovery":true},"service":{"critical":false,"warning":false,"info":false,"recovery":false},"watchdog":{"critical":false,"warning":false,"info":false,"recovery":false}}',
        true, '{"critical":true,"warning":true,"info":true,"recovery":true}', 1, '2026-01-10 08:00:00', '2026-01-10 08:00:00'
      from public.users where email = 'admin@example.test';
    update public.notification_preferences set push_enabled = true, push_levels = '{"critical":true,"warning":true,"info":true,"recovery":false}', push_revision = 1
      where user_id = (select id from public.users where email = 'twostep@example.test');
    insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, command_uuid, expires_at, created_at, updated_at)
      select rpad('b' || n, 64, '0'), organization_id, automation_deployment_id, node_id, kind, status,
          (intent::jsonb || jsonb_build_object('id', rpad('b' || n, 64, '0'), 'episode', n))::json, command_uuid, expires_at, created_at, updated_at
        from public.automation_actions, generate_series(2, 5) as n where id = rpad('a1', 64, '0')
    SQL;
DB::unprepared($workflowSetup);
DB::unprepared($workerSetup);
DB::unprepared($alertSetup);
DB::unprepared($pushSetup);
$keys = [];
$devices = [['admin@example.test', 'Phone', 'accept'], ['admin@example.test', 'Old tablet', 'gone'], ['admin@example.test', 'Laptop', 'refused'],
    ['admin@example.test', 'Work phone', 'mismatch'], ['twostep@example.test', 'Phone', 'busy']];
foreach ($devices as $i => [$email, $label, $answer]) {
    $keys[$answer] = $subscriber();
    \App\Domain\Notifications\Models\PushDevice::query()->create([
        'uuid' => '00000000-0000-4000-8000-0000000e000'.($i + 1), 'user_id' => User::query()->where('email', $email)->value('id'),
        'endpoint' => "https://push.example.test/{$answer}", 'endpoint_hash' => hash('sha256', "https://push.example.test/{$answer}"),
        'public_key' => $keys[$answer]['public'], 'auth_token' => $keys[$answer]['auth'], 'content_encoding' => 'aes128gcm',
        'label' => $label, 'created_at' => '2026-01-10 08:00:00', 'last_synced_at' => '2026-01-10 08:00:00',
    ]);
}
// The devices as the database keeps them, encrypted with the recording's key, for the test to insert again.
$deviceRows = collect(DB::select("select * from public.push_devices where uuid::text like '00000000-0000-4000-8000-0000000e000%' order by id"))
    ->map(fn (object $row): string => 'insert into public.push_devices (uuid, user_id, endpoint, endpoint_hash, public_key, auth_token, content_encoding, label, created_at, last_synced_at) values ('
        .implode(', ', array_map(fn ($value) => DB::getPdo()->quote((string) $value), [$row->uuid, $row->user_id, $row->endpoint, $row->endpoint_hash, $row->public_key, $row->auth_token, $row->content_encoding, $row->label, $row->created_at, $row->last_synced_at])).')')
    ->implode(";\n");
$examples['push.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowSetup.";\n".$workerSetup.";\n".$alertSetup.";\n".$pushSetup.";\n".$deviceRows, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => ['vapid' => $vapid, 'devices' => $keys]]];

Http::fake([
    'push.example.test/accept' => Http::response('', 201),
    'push.example.test/gone' => Http::response('', 410),
    'push.example.test/refused' => Http::response('bad request', 400),
    'push.example.test/mismatch' => Http::response('VapidPkHashMismatch', 403),
    'push.example.test/busy' => Http::response('', 500),
]);
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
$pushOrder = [];
$work = static function (string $step) use (&$pushOrder): void {
    // Only what is due: the summary waits on the queue until its window ends.
    foreach (DB::table('jobs')->where('queue', 'alerts')->where('available_at', '<=', now()->getTimestamp())->orderBy('id')->get() as $row) {
        DB::table('jobs')->where('id', $row->id)->delete();
        $job = unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command);
        try {
            app()->call([$job, 'handle']);
            $outcome = 'done';
        } catch (Throwable $error) {
            $outcome = $error->getMessage();
        }
        $pushOrder[] = ['step' => $step, 'job' => class_basename($job), 'outcome' => $outcome];
    }
};
$tick = static fn (string $id) => app(DagActions::class)->tick(str_pad($id, 64, '0', STR_PAD_RIGHT));
$tick('a1');
$work('a1');
foreach (['b2', 'b3', 'b4', 'b5'] as $id) {
    $tick($id);
    $work($id);
}
// The burst's window ends.
\Illuminate\Support\Carbon::setTestNow(now()->addSeconds(61));
$work('window');
\Illuminate\Support\Carbon::setTestNow();
$tick('a2');
$work('a2');
config(['mail.default' => 'log', 'webpush.vapid.public_key' => null, 'webpush.vapid.private_key' => null]);
app('mail.manager')->forgetMailers();

$examples['push.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $pushOrder]];
$examples['push.requests'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => collect(Http::recorded())
        ->filter(fn (array $pair): bool => str_starts_with($pair[0]->url(), 'https://push.example.test/'))
        ->map(fn (array $pair): array => [
            'url' => $pair[0]->url(),
            'headers' => collect(['TTL', 'Urgency', 'Topic', 'Content-Type', 'Content-Encoding', 'Content-Length', 'Authorization'])
                ->mapWithKeys(fn (string $name): array => [$name => $pair[0]->header($name)[0] ?? null])->all(),
            'body' => base64_encode($pair[0]->body()),
        ])->values()->all()]];

$pushEffects = <<<'SQL'
    select json_build_object(
        'deliveries', (select json_agg(json_build_object('episode', x.episode, 'recipient', u.email, 'type', d.type, 'channel', d.channel, 'status', d.status,
            'attempts', d.attempts, 'cycle_attempts', d.cycle_attempts, 'diagnostic', d.diagnostic, 'sent', d.sent_at is not null,
            'devices_total', d.devices_total, 'devices_reached', d.devices_reached, 'summarised', d.push_summary_id is not null,
            'history', (select json_agg(json_build_object('attempt', h.attempt, 'status', h.status, 'device', h.device_label, 'response', h.response_status) order by h.id)
                from public.automation_alert_delivery_attempts h where h.automation_alert_delivery_id = d.id))
            order by x.episode, d.type, d.channel, u.email)
            from public.automation_alert_deliveries d join public.automation_alerts x on x.id = d.automation_alert_id join public.users u on u.id = d.recipient_id),
        'summaries', (select json_agg(json_build_object('recipient', u.email, 'status', s.status, 'alert_count', s.alert_count, 'attempts', s.attempts,
            'cycle_attempts', s.cycle_attempts, 'devices_total', s.devices_total, 'devices_reached', s.devices_reached, 'diagnostic', s.diagnostic,
            'sent', s.sent_at is not null, 'window', extract(epoch from s.window_ends_at - s.window_started_at)) order by s.id)
            from public.push_summaries s join public.users u on u.id = s.user_id),
        'devices', (select json_agg(json_build_object('label', p.label, 'owner', u.email, 'reached', p.last_reached_at is not null,
            'failed', p.last_failed_at is not null, 'failure', p.last_failure) order by p.uuid)
            from public.push_devices p join public.users u on u.id = p.user_id),
        'bell', (select count(*) from public.notifications where type = 'alert')
    )::text as effects
    SQL;
$examples['push.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pushEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($pushEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

foreach ($workflowWhole as $table) {
    DB::statement("delete from public.{$table}");
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('delete from public.automation_alert_devices now where not exists (select 1 from recorded_before.automation_alert_devices was where was.automation_alert_id = now.automation_alert_id and was.device_id = now.device_id)');
foreach (['automation_alert_delivery_attempts', 'automation_alert_deliveries', 'push_summaries', 'push_devices', 'notifications', 'notification_preferences', 'jobs', ...array_keys(array_filter($workerTables))] as $table) {
    $key = $pushTables[$table];
    DB::statement("delete from public.{$table} now where not exists (select 1 from recorded_before.{$table} was where was.{$key} = now.{$key})");
}
DB::statement('update public.billing_allowance_overrides now set value = was.value from recorded_before.billing_allowance_overrides was where was.billing_account_id = now.billing_account_id and was.kind = now.kind');
DB::statement('insert into public.automation_settings select * from recorded_before.automation_settings on conflict (organization_id) do nothing');
DB::statement('drop schema recorded_before cascade');

/* ------------------------------------------- what the bell's nightly prune keeps */

// alerts:prune-notifications keeps the bell's notifications 90 days, read or unread,
// and other notifications for good; push summaries go after 90 days too.
$pruneSetup = <<<'SQL'
    insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000d00' || n)::uuid, kind, 'App\Domain\Shared\Models\User', (select id from public.users where email = 'admin@example.test'),
        '{"v":1}', read, (now() at time zone 'utc') - age, (now() at time zone 'utc') - age
      from (values ('01', 'alert', interval '91 days', null::timestamp), ('02', 'alert', interval '89 days', null), ('03', 'alert', interval '200 days', now() at time zone 'utc'),
        ('04', 'other', interval '200 days', null), ('05', 'alert', interval '90 days 1 minute', null)) as v(n, kind, age, read);
    insert into public.push_summaries (uuid, user_id, organization_id, window_started_at, window_ends_at, alert_count, status, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000d010' || n)::uuid, (select id from public.users where email = 'admin@example.test'),
        (select id from public.organizations where slug = 'acme-manufacturing'), now() - age, now() - age + interval '5 minutes', 2, 'sent', now() - age, now() - age
      from (values ('1', interval '91 days'), ('2', interval '89 days')) as v(n, age)
    SQL;
$pruneLeft = <<<'SQL'
    select json_build_object(
        'notifications', (select json_agg(right(id::text, 2) order by id) from public.notifications where id::text like '00000000-0000-4000-8000-0000000d00%'),
        'summaries', (select json_agg(right(uuid::text, 1) order by uuid) from public.push_summaries where uuid::text like '00000000-0000-4000-8000-0000000d010%')
    )::text as left
    SQL;
DB::unprepared($pruneSetup);
$examples['prune-notifications.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pruneSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
Artisan::call('alerts:prune-notifications');
$examples['prune-notifications.output'] = ['request' => ['method' => 'COMMAND', 'path' => 'alerts:prune-notifications', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => Artisan::output()]];
$examples['prune-notifications.left'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pruneLeft, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($pruneLeft)->left, false, 512, JSON_THROW_ON_ERROR)]];
DB::statement("delete from public.notifications where id::text like '00000000-0000-4000-8000-0000000d00%'");
DB::statement("delete from public.push_summaries where uuid::text like '00000000-0000-4000-8000-0000000d010%'");

/* ------------------------------------------------------- commanding devices */

// A person commands a device (spec 040): a command is prepared, checked with the runtime,
// confirmed and put on the outbox, or cancelled; one to an override point of a device
// collected from a building's server takes it out of automatic for a while. Writing to a
// building is turned on for this section only. The tables the commands write are copied
// and put back; the fixtures are made by SQL a test runs again.
putenv('IOT_BUILDING_WRITES_ENABLED=true');
$_ENV['IOT_BUILDING_WRITES_ENABLED'] = $_SERVER['IOT_BUILDING_WRITES_ENABLED'] = 'true';
$commandTables = ['device_commands', 'device_inbox', 'device_outbox', 'activity_log', 'overrides', 'integration_streams', 'integration_events', 'automation_alerts', 'automation_alert_devices', 'notifications'];
DB::statement('create schema if not exists recorded_before');
foreach ($commandTables as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$acmeWrites = (bool) $acme->fresh()->building_writes_enabled;
$acmeDuration = (string) $acme->fresh()->override_default_duration;

$commandSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        plain bigint := nextval('public.devices_id_seq');
        expiring bigint := nextval('public.devices_id_seq');
        collected bigint := nextval('public.devices_id_seq');
        closed bigint := nextval('public.devices_id_seq');
        plain_configuration bigint := nextval('public.device_configurations_id_seq');
        expiring_configuration bigint := nextval('public.device_configurations_id_seq');
        collected_configuration bigint := nextval('public.device_configurations_id_seq');
        closed_configuration bigint := nextval('public.device_configurations_id_seq');
        open_connection bigint := nextval('public.adapter_connections_id_seq');
        shut_connection bigint := nextval('public.adapter_connections_id_seq');
        open_adapter bigint := nextval('public.device_adapters_id_seq');
        shut_adapter bigint := nextval('public.device_adapters_id_seq');
        open_unit bigint := nextval('public.device_adapter_candidates_id_seq');
        shut_unit bigint := nextval('public.device_adapter_candidates_id_seq');
        commander bigint := nextval('public.roles_id_seq');
        -- What a device that is commanded directly takes: a number with a rule, a switch, a
        -- colour, a count and a reading that takes no command.
        plain_profile text := '{"parameters":['
            '{"uuid":"00000000-0000-4000-8000-0000000c0a01","key":"setpoint","label":"Setpoint","data_type":"number","accepts_command":true,"reports_state":true,"validation":{"rule":{"<=":[{"var":"value"},100]}}},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a02","key":"enabled","label":"Enabled","data_type":"boolean","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a03","key":"colour","label":"Colour","data_type":"string","format":"hex_color","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a04","key":"count","label":"Count","data_type":"integer","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a05","key":"reading","label":"Reading","data_type":"number","accepts_command":false,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a06","key":"stamp","label":"Stamp","data_type":"timestamp","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0a07","key":"blob","label":"Blob","data_type":"bytes","accepts_command":true,"reports_state":true}]}';
        plain_mappings jsonb := '[{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a01","command_metric":"setpoint/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a02","command_metric":"enabled/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a03","command_metric":"colour/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a04","command_metric":"count/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a05","metric":"reading"},{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a06","command_metric":"stamp/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000c0a07","command_metric":"blob/set"}]';
        -- What a device collected from a building's server takes: a mode with an automatic
        -- value, the state it reads back, a damper with limits and a point the map does not
        -- mark as a command.
        collected_profile text := '{"parameters":['
            '{"uuid":"00000000-0000-4000-8000-0000000c0b01","key":"mode","label":"Mode","data_type":"integer","accepts_command":true,"reports_state":true,"display":{"states":[{"value":0,"label":"Auto"},{"value":1,"label":"Manual"}]}},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0b02","key":"mode_state","label":"Mode state","data_type":"integer","accepts_command":false,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0b03","key":"damper","label":"Damper","data_type":"number","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000c0b04","key":"fan","label":"Fan","data_type":"boolean","accepts_command":true,"reports_state":true}]}';
        collected_mappings jsonb := '[{"parameter_uuid":"00000000-0000-4000-8000-0000000c0b01","command_metric":"mode/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000c0b03","command_metric":"damper/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000c0b04","command_metric":"fan/set"}]';
        point_map jsonb := '{"type":"opcua","point_map":{"rhythm_seconds":60,"readings":['
            '{"key":"mode","command":{"states":[0,1,2],"override":{"automatic":0},"state_key":"mode_state"}},'
            '{"key":"mode_state"},{"key":"damper","command":{"limits":[0,100]}},{"key":"fan"}]}}';
    begin
        -- Writing to a building is on for Acme; the person who set things up gets a role that commands devices.
        update public.organizations set building_writes_enabled = true where id = acme;

        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', plain, 'uuid', '00000000-0000-4000-8000-0000000c0d01', 'code', 'cmd-31',
            'name', 'Command 31', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c01', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000c0c01',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c01')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', expiring, 'uuid', '00000000-0000-4000-8000-0000000c0d02', 'code', 'cmd-32',
            'name', 'Command 32', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c02', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000c0c02',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c02')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', collected, 'uuid', '00000000-0000-4000-8000-0000000c0d03', 'code', 'vav-33',
            'name', 'VAV 33', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c03', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000c0c03',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c03')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', closed, 'uuid', '00000000-0000-4000-8000-0000000c0d04', 'code', 'vav-34',
            'name', 'VAV 34', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c04', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000c0c04',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000c0c04')) made;
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (plain_configuration, '00000000-0000-4000-8000-0000000c0c01', plain, artifact, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', plain_profile, 'mappings', plain_mappings), '2026-01-10 09:00:00+00'),
            (expiring_configuration, '00000000-0000-4000-8000-0000000c0c02', expiring, artifact, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', plain_profile, 'mappings', plain_mappings), '2026-01-10 09:00:00+00'),
            (collected_configuration, '00000000-0000-4000-8000-0000000c0c03', collected, artifact, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', collected_profile, 'mappings', collected_mappings), '2026-01-10 09:00:00+00'),
            (closed_configuration, '00000000-0000-4000-8000-0000000c0c04', closed, artifact, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', collected_profile, 'mappings', collected_mappings), '2026-01-10 09:00:00+00');

        -- Two connections to the building's server: one that writes, one that has writing off.
        insert into public.adapter_connections (id, uuid, organization_id, name, endpoint_url, secrets, client_certificate, client_certificate_expires_at, state, write_enabled, write_identity, created_at, updated_at) values
            (open_connection, '00000000-0000-4000-8000-0000000c0e01', acme, 'Tower server', 'opc.tcp://opcua.example.test:4840', 'recorded', 'recorded', '2099-01-01 00:00:00', 'active', true, 'username', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_connection, '00000000-0000-4000-8000-0000000c0e02', acme, 'Annex server', 'opc.tcp://annex.example.test:4840', 'recorded', 'recorded', '2099-01-01 00:00:00', 'active', false, 'username', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, applied_revision_uuid, adapter_connection_id, created_by, created_at, updated_at) values
            (open_adapter, '00000000-0000-4000-8000-0000000c0f01', acme, artifact, 'Tower points', '', '[]', point_map::json, 'running', '00000000-0000-4000-8000-0000000c1001', open_connection, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_adapter, '00000000-0000-4000-8000-0000000c0f02', acme, artifact, 'Annex points', '', '[]', point_map::json, 'running', '00000000-0000-4000-8000-0000000c1002', shut_connection, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000c1001', open_adapter, 1, repeat('f', 64), jsonb_build_object('source', point_map)::json, 'recorded', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            ('00000000-0000-4000-8000-0000000c1002', shut_adapter, 1, repeat('f', 64), jsonb_build_object('source', point_map)::json, 'recorded', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (open_unit, '00000000-0000-4000-8000-0000000c1101', acme, open_adapter, 'L05/VAV-33', 'vav-33', '{}', '2026-01-10 09:00:00', 'installed', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_unit, '00000000-0000-4000-8000-0000000c1102', acme, shut_adapter, 'A01/VAV-34', 'vav-34', '{}', '2026-01-10 09:00:00', 'installed', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000c1201', acme, collected, open_unit, '00000000-0000-4000-8000-0000000c1001', 'serial', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            ('00000000-0000-4000-8000-0000000c1202', acme, closed, shut_unit, '00000000-0000-4000-8000-0000000c1002', 'serial', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');

        -- Commands waiting: two whose time ran out, one of Asha's and one of a person who left.
        insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, outstanding_key, created_by, confirmed_at, expires_at, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000c1301', expiring, expiring_configuration, '00000000-0000-4000-8000-0000000c0a01', '00000000-0000-4000-8000-0000000c1401', '12', 'prepared', 'cmd-32:setpoint', asha, null, '2026-01-10 09:00:00+00', '2026-01-10 08:55:00+00', '2026-01-10 08:55:00+00'),
            ('00000000-0000-4000-8000-0000000c1302', expiring, expiring_configuration, '00000000-0000-4000-8000-0000000c0a02', '00000000-0000-4000-8000-0000000c1402', 'true', 'pending', 'cmd-32:enabled', asha, '2026-01-10 08:59:30+00', '2026-01-10 09:00:00+00', '2026-01-10 08:59:00+00', '2026-01-10 08:59:30+00'),
            ('00000000-0000-4000-8000-0000000c1303', expiring, expiring_configuration, '00000000-0000-4000-8000-0000000c0a04', '00000000-0000-4000-8000-0000000c1403', '3', 'observed', null, null, '2026-01-10 08:50:30+00', '2026-01-10 08:51:00+00', '2026-01-10 08:50:00+00', '2026-01-10 08:50:40+00'),
            ('00000000-0000-4000-8000-0000000c1304', plain, plain_configuration, '00000000-0000-4000-8000-0000000c0a02', '00000000-0000-4000-8000-0000000c1404', 'false', 'pending', 'cmd-31:enabled', asha, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000c1305', plain, plain_configuration, '00000000-0000-4000-8000-0000000c0a03', '00000000-0000-4000-8000-0000000c1405', '"#00ff00"', 'sent', 'cmd-31:colour', null, '2026-01-10 09:00:00+00', '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');

        -- A role that commands devices but may not release other people's overrides.
        insert into public.roles (id, organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
            values (commander, acme, 'custom-commander', 'Commander', false, 'web', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.role_has_permissions (role_id, permission_id)
            select commander, p.id from public.permissions p where p.guard_name = 'web' and p.name in ('Organization.view', 'Device.view', 'Device.command');
    end
    $$
    SQL;
// Vik gets the role once the refusals without it are recorded.
$commandGrant = <<<'SQL'
    insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
        select r.id, 'App\Domain\Shared\Models\User', u.id, r.organization_id from public.roles r, public.users u
         where r.name = 'custom-commander' and u.email = 'viewer@example.test'
    SQL;
DB::unprepared($commandSetup);
$examples['commands.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $commandSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$examples['commands.grant'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $commandGrant, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
app(PermissionRegistrar::class)->forgetCachedPermissions();

$commandsOf = static fn (string $device): string => "/api/v1/organizations/{$acme->uuid}/devices/{$device}/commands";
const COMMAND_PLAIN = '00000000-0000-4000-8000-0000000c0d01';
const COMMAND_EXPIRING = '00000000-0000-4000-8000-0000000c0d02';
const COMMAND_COLLECTED = '00000000-0000-4000-8000-0000000c0d03';
const COMMAND_CLOSED = '00000000-0000-4000-8000-0000000c0d04';
$commandOrder = [];
$runtimeSays = static fn (mixed $body, int $status = 200): array => ['status' => $status, 'body' => json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)];
// One command request, with what the runtime answers its checks, and the places of its answer that hold now or a new UUID.
$commandSend = static function (object $session, string $name, string $method, string $path, ?array $body, int $status, ?array $runtime = null, array $moments = [], array $generated = [])
    use (&$examples, $expect, &$commandOrder, $runtimeSays): array {
    $session->runtime = $runtime ?? $runtimeSays(['ok' => true]);
    $expect($session->send($name, $method, $path, $body), $status, $name);
    if ($moments !== []) {
        $examples[$name]['moments'] = $moments;
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    $commandOrder[] = $name;

    return (array) ($examples[$name]['response']['body']->data ?? []);
};
$made = ['data.uuid'];
$preparedAt = ['data.created_at', 'data.expires_at'];
$confirmedAt = ['data.created_at', 'data.expires_at', 'data.confirmed_at'];
$key = static fn (int $n): string => sprintf('00000000-0000-4000-8000-0000000c15%02d', $n);
$setpoint = '00000000-0000-4000-8000-0000000c0a01';
$plainBody = static fn (array $more = []): array => ['configuration_uuid' => '00000000-0000-4000-8000-0000000c0c01', 'parameter_uuid' => $setpoint, ...$more];

$guest = $browser();
$guest->send('commands.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$commandSend($guest, 'commands.index.guest', 'GET', $commandsOf(COMMAND_PLAIN), null, 401);
$commandSend($guest, 'commands.prepare.guest', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(1), 'value' => 20]), 401);

$asha = $browser();
$asha->signIn('commands.login.admin', $admin->email);
// The listing settles what ran out of time: an unconfirmed request is cancelled, a sent one uncertain.
$commandSend($asha, 'commands.index.expired', 'GET', $commandsOf(COMMAND_EXPIRING), null, 200, null, ['data.1.completed_at', 'data.2.completed_at']);
$commandSend($asha, 'commands.index.again', 'GET', $commandsOf(COMMAND_EXPIRING), null, 200, null, ['data.1.completed_at', 'data.2.completed_at']);
$commandSend($asha, 'commands.index.unknown-device', 'GET', $commandsOf(NO_SUCH), null, 404);
$commandSend($asha, 'commands.index.not-a-uuid', 'GET', $commandsOf('cmd-31'), null, 404);
$commandSend($asha, 'commands.index.elsewhere', 'GET', "/api/v1/organizations/{$acme->uuid}/devices/".Device::where('organization_id', $beacon->getKey())->value('uuid').'/commands', null, 404);

// What a command must say.
foreach ([
    'empty' => [],
    'types' => ['configuration_uuid' => 'first', 'parameter_uuid' => 7, 'idempotency_key' => ['x'], 'override' => 'one_hour'],
    'blank' => ['configuration_uuid' => ' ', 'parameter_uuid' => '', 'idempotency_key' => null, 'value' => null],
    'override.both' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['duration' => 'one_hour', 'release_at' => '2099-01-01T00:00:00Z']]),
    'override.other-key' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['until' => 'later']]),
    'override.empty' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => []]),
    'override.list' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['one_hour']]),
    'override.unknown-duration' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['duration' => 'forever']]),
    'override.past' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['release_at' => '2020-01-01T00:00:00Z']]),
    'override.far' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['release_at' => '2099-01-01T00:00:00Z']]),
    'override.not-a-date' => $plainBody(['idempotency_key' => $key(2), 'value' => 20, 'override' => ['release_at' => 'soon']]),
] as $case => $body) {
    $commandSend($asha, "commands.prepare.check.{$case}", 'POST', $commandsOf(COMMAND_PLAIN), $body, 422);
}
// What the profile allows.
foreach ([
    'unknown-configuration' => [$plainBody(['configuration_uuid' => NO_SUCH, 'idempotency_key' => $key(3), 'value' => 20]), 409],
    'reading' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a05', 'idempotency_key' => $key(3), 'value' => 20]), 422],
    'unknown-parameter' => [$plainBody(['parameter_uuid' => NO_SUCH, 'idempotency_key' => $key(3), 'value' => 20]), 422],
    'text-for-number' => [$plainBody(['idempotency_key' => $key(3), 'value' => '20']), 422],
    'over-the-rule' => [$plainBody(['idempotency_key' => $key(3), 'value' => 150]), 422],
    'number-for-switch' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a02', 'idempotency_key' => $key(3), 'value' => 1]), 422],
    'bad-colour' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a03', 'idempotency_key' => $key(3), 'value' => 'green']), 422],
    'fraction-for-count' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a04', 'idempotency_key' => $key(3), 'value' => 2.5]), 422],
    'not-a-time' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a06', 'idempotency_key' => $key(3), 'value' => 'whenever']), 422],
    'not-base64' => [$plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a07', 'idempotency_key' => $key(3), 'value' => '***']), 422],
    'duration-for-plain' => [$plainBody(['idempotency_key' => $key(3), 'value' => 20, 'override' => ['duration' => 'one_hour']]), 422],
] as $case => [$body, $status]) {
    $commandSend($asha, "commands.prepare.refused.{$case}", 'POST', $commandsOf(COMMAND_PLAIN), $body, $status);
}
// What is outstanding already: by Asha, and by somebody who left.
$commandSend($asha, 'commands.prepare.held', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a02', 'idempotency_key' => $key(4), 'value' => true]), 409);
$commandSend($asha, 'commands.prepare.held.former', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a03', 'idempotency_key' => $key(4), 'value' => '#0000ff']), 409);
// What the runtime refuses.
foreach ([
    'runtime-422' => [$runtimeSays(['message' => 'The device is not connected.'], 422), 422],
    'runtime-500' => [$runtimeSays(['message' => 'down'], 500), 503],
    'runtime-refused' => [['refuse' => true], 503],
] as $case => [$given, $status]) {
    $commandSend($asha, "commands.prepare.{$case}", 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(5), 'value' => 20]), $status, $given);
}
$asha->runtime = null;
$expect($asha->send('commands.prepare.not-configured', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(5), 'value' => 20])), 503, 'a command with no runtime');
$commandOrder[] = 'commands.prepare.not-configured';

// Prepared, the same request again, and the key for something else.
$prepared = $commandSend($asha, 'commands.prepare', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(6), 'value' => 21.5]), 201, null, $preparedAt, $made);
$commandSend($asha, 'commands.prepare.repeated', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(6), 'value' => 21.5]), 201, null, $preparedAt, $made);
$commandSend($asha, 'commands.prepare.repeated.other-value', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(6), 'value' => 22]), 409);
$commandSend($asha, 'commands.prepare.repeated.whole', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(6), 'value' => 21.5]), 201, null, $preparedAt, $made);
$commandSend($asha, 'commands.prepare.second', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(7), 'value' => 30]), 409);

// Vik may see the device and command nothing, then may command it.
$vik = $browser();
$vik->signIn('commands.login.viewer', $viewer->email);
$commandSend($vik, 'commands.index.viewer', 'GET', $commandsOf(COMMAND_PLAIN), null, 200, null, ['data.0.created_at', 'data.0.expires_at'], ['data.0.uuid']);
$commandSend($vik, 'commands.prepare.viewer', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['idempotency_key' => $key(8), 'value' => 20]), 403);
$commandSend($vik, 'commands.confirm.viewer', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/confirm", ['confirmed' => true], 403);
DB::unprepared($commandGrant);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$commandOrder[] = 'commands.grant';
$commandSend($vik, 'commands.confirm.not-theirs', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/confirm", ['confirmed' => true], 403);
$commandSend($vik, 'commands.cancel.not-theirs', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/cancel", null, 404);

// Confirmed: what the parameter read before goes with it.
$commandSend($asha, 'commands.confirm.check', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/confirm", ['confirmed' => false], 422);
$commandSend($asha, 'commands.confirm.unknown', 'POST', $commandsOf(COMMAND_PLAIN).'/'.NO_SUCH.'/confirm', ['confirmed' => true], 404);
$commandSend($asha, 'commands.confirm.other-device', 'POST', $commandsOf(COMMAND_EXPIRING)."/{$prepared['uuid']}/confirm", ['confirmed' => true], 404);
$commandSend($asha, 'commands.confirm', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/confirm", ['confirmed' => 'yes'], 200,
    $runtimeSays(['ok' => true, 'session_id' => 'session-31', 'current_value' => 20]), $confirmedAt);
$commandSend($asha, 'commands.confirm.again', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/confirm", ['confirmed' => 1], 200, null, $confirmedAt);
$commandSend($asha, 'commands.cancel.confirmed', 'POST', $commandsOf(COMMAND_PLAIN)."/{$prepared['uuid']}/cancel", null, 409);

// Prepared and cancelled.
$cancelled = $commandSend($asha, 'commands.prepare.to-cancel', 'POST', $commandsOf(COMMAND_PLAIN), $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a04', 'idempotency_key' => $key(9), 'value' => 7]), 201, null, $preparedAt, $made);
$commandSend($asha, 'commands.cancel', 'POST', $commandsOf(COMMAND_PLAIN)."/{$cancelled['uuid']}/cancel", null, 200, null, ['data.created_at', 'data.expires_at', 'data.completed_at']);
$commandSend($asha, 'commands.cancel.again', 'POST', $commandsOf(COMMAND_PLAIN)."/{$cancelled['uuid']}/cancel", null, 409);
$commandSend($asha, 'commands.confirm.cancelled', 'POST', $commandsOf(COMMAND_PLAIN)."/{$cancelled['uuid']}/confirm", ['confirmed' => true], 409);

// Sent in one step, and already where it was asked to be.
$commandSend($asha, 'commands.send.check', 'POST', $commandsOf(COMMAND_PLAIN).'/send', ['value' => 1], 422);
$commandSend($asha, 'commands.send.already', 'POST', $commandsOf(COMMAND_PLAIN).'/send', $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a04', 'idempotency_key' => $key(10), 'value' => 5]), 201,
    $runtimeSays(['ok' => true, 'already_at_target' => true, 'current_value' => 5]), [...$confirmedAt, 'data.completed_at'], $made);
$commandSend($asha, 'commands.send.stamp', 'POST', $commandsOf(COMMAND_PLAIN).'/send', $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a06', 'idempotency_key' => $key(11), 'value' => '2026-03-01T10:00:00Z']), 201,
    $runtimeSays(['ok' => true]), $confirmedAt, $made);
$commandSend($asha, 'commands.send.runtime-refused', 'POST', $commandsOf(COMMAND_PLAIN).'/send', $plainBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0a07', 'idempotency_key' => $key(12), 'value' => 'AAEC']), 503, ['refuse' => true]);
$commandSend($asha, 'commands.index', 'GET', $commandsOf(COMMAND_PLAIN), null, 200, null,
    ['data.0.created_at', 'data.0.expires_at', 'data.0.confirmed_at', 'data.1.created_at', 'data.1.expires_at', 'data.1.confirmed_at', 'data.1.completed_at',
        'data.2.created_at', 'data.2.expires_at', 'data.2.completed_at', 'data.3.created_at', 'data.3.expires_at', 'data.3.confirmed_at'],
    ['data.0.uuid', 'data.1.uuid', 'data.2.uuid', 'data.3.uuid']);

// A building's server: writing off on a connection, limits and states, a point the map does
// not mark, and an override point taken out of automatic until a time.
$collected = static fn (array $more): array => ['configuration_uuid' => '00000000-0000-4000-8000-0000000c0c03', ...$more];
$commandSend($asha, 'commands.building.writing-off', 'POST', $commandsOf(COMMAND_CLOSED).'/send',
    ['configuration_uuid' => '00000000-0000-4000-8000-0000000c0c04', 'parameter_uuid' => '00000000-0000-4000-8000-0000000c0b03', 'idempotency_key' => $key(20), 'value' => 50], 409);
$commandSend($asha, 'commands.building.over-limit', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b03', 'idempotency_key' => $key(21), 'value' => 150]), 422);
$commandSend($asha, 'commands.building.unknown-state', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01', 'idempotency_key' => $key(21), 'value' => 5]), 422);
$commandSend($asha, 'commands.building.not-a-point', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b04', 'idempotency_key' => $key(21), 'value' => true]), 409);
$commandSend($asha, 'commands.building.duration-for-damper', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b03', 'idempotency_key' => $key(21), 'value' => 40, 'override' => ['duration' => 'one_hour']]), 422);
$commandSend($asha, 'commands.building.damper', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b03', 'idempotency_key' => $key(22), 'value' => 40]), 201,
    $runtimeSays(['ok' => true, 'session_id' => 'session-33']), $confirmedAt, $made);
$manual = $commandSend($asha, 'commands.building.manual', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01', 'idempotency_key' => $key(23), 'value' => 1, 'override' => ['duration' => 'one_hour']]), 201,
    $runtimeSays(['ok' => true, 'session_id' => 'session-33', 'current_value' => 0]), [...$confirmedAt, 'data.override_release_at'], $made);
// The runtime saw it: the mode is out of automatic, Asha's override.
$expect($reporter->send('commands.building.observed', 'POST', '/api/internal/devices/events', ['uuid' => '00000000-0000-4000-8000-0000000c1601', 'type' => 'command.status.v1',
    'payload' => ['organization_uuid' => $acme->uuid, 'device_uuid' => COMMAND_COLLECTED, 'command_uuid' => $manual['uuid'], 'status' => 'observed']], RUNTIME), 200, 'the override observed');
$commandOrder[] = 'commands.building.observed';
// Putting it back is somebody else's to do only with the permission; a new duration of Asha's moves it.
$commandSend($vik, 'commands.building.release-not-theirs', 'POST', $commandsOf(COMMAND_COLLECTED).'/send', $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01', 'idempotency_key' => $key(24), 'value' => 0]), 403);
$vikManual = $commandSend($vik, 'commands.building.vik-manual', 'POST', $commandsOf(COMMAND_COLLECTED), $collected(['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01', 'idempotency_key' => $key(25), 'value' => 2]), 201,
    null, [...$preparedAt, 'data.override_release_at'], $made);

// What is out of automatic (spec 040 FR-018): Asha's override, read back by the runtime,
// and the Annex's mode a person changed at the building.
$overridesOf = "/api/v1/organizations/{$acme->uuid}/overrides";
$devicesOf = "/api/v1/organizations/{$acme->uuid}/devices";
$reads = $runtimeSays(['data' => [
    COMMAND_COLLECTED => ['data' => [['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b02', 'value' => 1, 'quality' => 'good', 'observed_at' => '2026-01-10T09:20:00.000000Z', 'received_at' => '2026-01-10T09:20:01.000000Z']]],
    COMMAND_CLOSED => ['data' => [['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b02', 'value' => 1, 'quality' => 'good', 'observed_at' => '2026-01-10T09:30:00.000000Z']]],
]]);
$openAt = ['data.0.started_at', 'data.0.release_at'];
$commandSend($asha, 'overrides.index', 'GET', $overridesOf, null, 200, $reads, $openAt, ['data.0.uuid']);
$commandSend($vik, 'overrides.index.viewer', 'GET', $overridesOf, null, 200, $reads, $openAt, ['data.0.uuid']);
$commandSend($asha, 'overrides.index.invalid', 'GET', $overridesOf.'?state=closed', null, 422);
$commandSend($asha, 'overrides.index.unreadable', 'GET', $overridesOf, null, 200, ['refuse' => true], $openAt, ['data.0.uuid']);
$commandSend($asha, 'overrides.device', 'GET', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides', null, 200, $reads, $openAt, ['data.0.uuid']);
$commandSend($asha, 'overrides.device.none', 'GET', $devicesOf.'/'.COMMAND_PLAIN.'/overrides', null, 200, $reads);
// Putting one back: a point that is none, somebody else's, a server that takes no writes.
$commandSend($asha, 'overrides.release.invalid', 'POST', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides/release', ['parameter_uuid' => 'mode'], 422);
$commandSend($asha, 'overrides.release.not-a-point', 'POST', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides/release', ['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b03'], 422);
$commandSend($vik, 'overrides.release.not-theirs', 'POST', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides/release', ['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01'], 403);
$commandSend($asha, 'overrides.release.writing-off', 'POST', $devicesOf.'/'.COMMAND_CLOSED.'/overrides/release', ['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01'], 409);
$commandSend($asha, 'overrides.release.held', 'POST', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides/release', ['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01'], 409);
$commandSend($vik, 'commands.building.vik-cancel', 'POST', $commandsOf(COMMAND_COLLECTED)."/{$vikManual['uuid']}/cancel", null, 200, null, [...$preparedAt, 'data.completed_at', 'data.override_release_at']);
$released = $commandSend($asha, 'overrides.release', 'POST', $devicesOf.'/'.COMMAND_COLLECTED.'/overrides/release', ['parameter_uuid' => '00000000-0000-4000-8000-0000000c0b01'], 201,
    $runtimeSays(['ok' => true, 'session_id' => 'session-33', 'current_value' => 1]), $confirmedAt, $made);
// The release's idempotency key is made while answering.
foreach ($examples['overrides.release']['runtimes'] as $at => $exchange) {
    if (isset($exchange['request']['body']->idempotency_key)) {
        $examples['overrides.release']['runtimes'][$at]['request']['generated'] = ['idempotency_key'];
    }
}
$expect($reporter->send('overrides.release.observed', 'POST', '/api/internal/devices/events', ['uuid' => '00000000-0000-4000-8000-0000000c1602', 'type' => 'command.status.v1',
    'payload' => ['organization_uuid' => $acme->uuid, 'device_uuid' => COMMAND_COLLECTED, 'command_uuid' => $released['uuid'], 'status' => 'observed']], RUNTIME), 200, 'the release observed');
$commandOrder[] = 'overrides.release.observed';
$commandSend($asha, 'overrides.index.ended', 'GET', $overridesOf.'?state=ended', null, 200, $reads, [...$openAt, 'data.0.released_at'], ['data.0.uuid']);
// The duration offered first.
$commandSend($asha, 'overrides.default', 'PUT', "/api/v1/organizations/{$acme->uuid}/settings/override-duration", ['default_duration' => 'one_hour'], 200);
$commandSend($asha, 'overrides.default.invalid', 'PUT', "/api/v1/organizations/{$acme->uuid}/settings/override-duration", ['default_duration' => 'forever'], 422);
$commandSend($vik, 'overrides.default.viewer', 'PUT', "/api/v1/organizations/{$acme->uuid}/settings/override-duration", ['default_duration' => 'next_morning'], 403);

// An override whose time ran out is put back by the platform, once (FR-019, FR-020): one
// on the Tower's mode, and one whose release the server refuses (writing is off).
$dueSetup = <<<'SQL'
    insert into public.overrides (uuid, organization_id, device_id, parameter_uuid, parameter_key, made_by, value, automatic, started_at, release_at, created_at, updated_at)
    select v.uuid::uuid, d.organization_id, d.id, '00000000-0000-4000-8000-0000000c0b01', 'mode', (select id from public.users where email = 'admin@example.test'), '1', '0',
           '2026-01-10 09:00:00+00', '2026-01-10 10:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
      from (values ('00000000-0000-4000-8000-0000000c1701', 'vav-33'), ('00000000-0000-4000-8000-0000000c1702', 'vav-34')) as v(uuid, code)
      join public.devices d on d.code = v.code and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')
    SQL;
DB::unprepared($dueSetup);
$examples['overrides.due.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $dueSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$dueAsked = [];
$dueAnswer = $runtimeSays(['ok' => true, 'session_id' => 'session-33', 'current_value' => 1]);
// A client of its own: the fakes the requests above set answer first otherwise.
Http::swap(new HttpFactory);
Http::preventStrayRequests();
Http::fake(static function (RuntimeRequest $runtime) use (&$dueAsked, $dueAnswer) {
    $url = parse_url($runtime->url());
    $dueAsked[] = ['method' => $runtime->method(), 'path' => $url['path'] ?? '/', 'query' => new stdClass,
        'headers' => ['Authorization' => $runtime->header('Authorization')[0] ?? null, 'Accept' => $runtime->header('Accept')[0] ?? null],
        'body' => json_decode($runtime->body(), false, 512, JSON_THROW_ON_ERROR)];

    return Http::response($dueAnswer['body'], $dueAnswer['status'], ['Content-Type' => 'application/json']);
});
Artisan::call('overrides:release');
$examples['overrides.due.run'] = ['request' => ['method' => 'COMMAND', 'path' => 'overrides:release', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => Artisan::output()],
    'runtimes' => array_map(static fn (array $one) => ['request' => $one, 'response' => $dueAnswer], $dueAsked)];
// Run again, nothing more is sent.
Artisan::call('overrides:release');
$examples['overrides.due.again'] = ['request' => ['method' => 'COMMAND', 'path' => 'overrides:release', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => Artisan::output()]];
$commandEffects = <<<'SQL'
    select json_build_object(
        'commands', (select json_agg(json_build_object('device', d.code, 'parameter', c.parameter_uuid, 'value', c.value, 'status', c.status, 'by', u.name,
            'outstanding', c.outstanding_key, 'confirmed', c.confirmed_at is not null, 'completed', c.completed_at is not null, 'diagnostic', c.diagnostic, 'previous', c.previous_value,
            'override', c.override_duration, 'release_at', c.override_release_at is not null, 'origin', c.origin, 'expires_in_seconds', case when c.confirmed_at is not null then round(extract(epoch from c.expires_at - c.confirmed_at)) end)
            order by d.code, c.id) from public.device_commands c join public.devices d on d.id = c.device_id left join public.users u on u.id = c.created_by
            where d.code in ('cmd-31', 'cmd-32', 'vav-33', 'vav-34')),
        'outbox', (select json_agg(o.payload - 'command_uuid' - 'confirmed_at' - 'expires_at' order by o.payload->>'parameter_uuid', o.payload->>'value')
            from public.device_outbox o where o.type = 'device.command.v1' and o.payload->>'device_uuid' like '00000000-0000-4000-8000-0000000c0d0%'),
        'activity', (select json_agg(json_build_object('event', a.event, 'by', u.name, 'properties', a.properties::jsonb - 'device_uuid' - 'command_uuid' - 'release_at' - 'alert_uuid') order by a.id)
            from public.activity_log a left join public.users u on u.id = a.causer_id
            where a.event like 'command.%' or a.event like 'override.%' or a.event = 'organization.override_duration.updated'),
        'overrides', (select json_agg(json_build_object('device', d.code, 'key', o.parameter_key, 'value', o.value, 'automatic', o.automatic, 'by', u.name, 'release_at', o.release_at is not null,
            'released', o.released_at is not null, 'ended', o.ended) order by o.id) from public.overrides o join public.devices d on d.id = o.device_id left join public.users u on u.id = o.made_by),
        'default_duration', (select override_default_duration from public.organizations where slug = 'acme-manufacturing'),
        'alerts', (select json_agg(json_build_object('kind', a.kind, 'severity', a.severity, 'cause', a.cause, 'cleared', a.cleared_at is not null, 'devices', (select count(*) from public.automation_alert_devices ad where ad.automation_alert_id = a.id)) order by a.id)
            from public.automation_alerts a where a.kind = 'override_unreleased'),
        'bell', (select count(*) from public.notifications n where n.data::jsonb->>'kind' = 'override_unreleased'),
        'events', (select json_agg(e.snapshot::jsonb - 'command_uuid' order by e.sequence) from public.integration_events e where e.type = 'command.status.v1' and e.device_uuid::text like '00000000-0000-4000-8000-0000000c0d0%')
    )::text as effects
    SQL;
$examples['commands.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $commandEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($commandEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['commands.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $commandOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back.
// Children first out, parents first in.
foreach (array_reverse($commandTables) as $table) {
    DB::statement("delete from public.{$table}");
}
foreach ($commandTables as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('drop schema recorded_before cascade');
DB::statement("delete from public.model_has_roles where role_id in (select id from public.roles where name = 'custom-commander')");
DB::statement("delete from public.role_has_permissions where role_id in (select id from public.roles where name = 'custom-commander')");
DB::statement("delete from public.roles where name = 'custom-commander'");
DB::statement("delete from public.device_installations where uuid::text like '00000000-0000-4000-8000-0000000c12%'");
DB::statement("delete from public.device_adapter_candidates where uuid::text like '00000000-0000-4000-8000-0000000c11%'");
DB::statement("delete from public.device_adapter_revisions where uuid::text like '00000000-0000-4000-8000-0000000c10%'");
DB::statement("delete from public.device_adapters where uuid::text like '00000000-0000-4000-8000-0000000c0f%'");
DB::statement("delete from public.adapter_connections where uuid::text like '00000000-0000-4000-8000-0000000c0e%'");
DB::statement("delete from public.device_configurations where uuid::text like '00000000-0000-4000-8000-0000000c0c%'");
DB::statement("delete from public.devices where uuid::text like '00000000-0000-4000-8000-0000000c0d%'");
DB::table('organizations')->where('id', $acme->getKey())->update(['building_writes_enabled' => $acmeWrites, 'override_default_duration' => $acmeDuration]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
putenv('IOT_BUILDING_WRITES_ENABLED');
unset($_ENV['IOT_BUILDING_WRITES_ENABLED'], $_SERVER['IOT_BUILDING_WRITES_ENABLED']);

/* --------------------------------------------- what automations send to devices */

// The automation worker sends a device command an automation asked for (DagActions::tick):
// within the grant its deployment was approved with, the target's cooldown and rate, the
// approver's permissions and a building's write switches. A command already sent is
// followed to its outcome. The devices are the commands section's again, made by the
// same SQL; three deployments of one automation, approved by Asha, by Vik and by
// nobody left. Each tick is recorded with what it asked the runtime. Undone afterwards.
putenv('IOT_BUILDING_WRITES_ENABLED=true');
$_ENV['IOT_BUILDING_WRITES_ENABLED'] = $_SERVER['IOT_BUILDING_WRITES_ENABLED'] = 'true';
$sentTables = ['automation_settings', 'automation_workflows', 'automation_deployments', ...$commandTables, 'automation_actions', 'automation_command_targets'];
DB::statement('create schema if not exists recorded_before');
foreach ($sentTables as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$acmeWrites = (bool) $acme->fresh()->building_writes_enabled;
$sentSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        plain public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000c0d01');
        other public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000c0d02');
        collected public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000c0d03');
        closed public.devices := (select d from public.devices d where d.uuid = '00000000-0000-4000-8000-0000000c0d04');
        bindings json;
        grants json;
        made bigint;
        n int := 0;
        approver text;
    begin
        insert into public.automation_settings (organization_id, enabled, stopped, revision) values (acme, true, false, 1)
            on conflict (organization_id) do update set enabled = true, stopped = false;
        select json_agg(json_build_object('role', b.role, 'device_uuid', d.uuid, 'configuration_uuid', d.applied_configuration_uuid, 'generation', coalesce(b.generation, d.applied_generation),
                'parameter_uuid', b.parameter) order by b.place)
          into bindings
          from (values (1, 'set', plain.uuid, '00000000-0000-4000-8000-0000000c0a01', null::int), (2, 'count', plain.uuid, '00000000-0000-4000-8000-0000000c0a04', null),
                (3, 'enabled', plain.uuid, '00000000-0000-4000-8000-0000000c0a02', null), (4, 'stamp', plain.uuid, '00000000-0000-4000-8000-0000000c0a06', null),
                (5, 'colour', plain.uuid, '00000000-0000-4000-8000-0000000c0a03', null), (6, 'stale', plain.uuid, '00000000-0000-4000-8000-0000000c0a01', 99),
                (7, 'mode', collected.uuid, '00000000-0000-4000-8000-0000000c0b01', null), (8, 'damper', collected.uuid, '00000000-0000-4000-8000-0000000c0b03', null),
                (9, 'shut', closed.uuid, '00000000-0000-4000-8000-0000000c0b01', null), (10, 'other', other.uuid, '00000000-0000-4000-8000-0000000c0a01', null))
            as b(place, role, device, parameter, generation)
          join public.devices d on d.uuid = b.device;
        grants := '[{"node_id":"n-set","binding":"set","value":20,"cooldown_seconds":60,"max_per_minute":2,"expires_at":null},'
            '{"node_id":"n-count","binding":"count","value":5,"cooldown_seconds":1,"max_per_minute":1,"expires_at":null},'
            '{"node_id":"n-enabled","binding":"enabled","value":true,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null},'
            '{"node_id":"n-expired","binding":"set","value":30,"cooldown_seconds":1,"max_per_minute":5,"expires_at":"2020-01-01T00:00:00Z"},'
            '{"node_id":"n-stale","binding":"stale","value":20,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null},'
            '{"node_id":"n-stamp","binding":"stamp","value":"soon","cooldown_seconds":1,"max_per_minute":5,"expires_at":null},'
            '{"node_id":"n-colour","binding":"colour","value":"#ff0000","cooldown_seconds":1,"max_per_minute":5,"expires_at":"2099-01-01T00:00:00Z"},'
            '{"node_id":"n-mode","binding":"mode","value":1,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null,"override_duration":"one_hour"},'
            '{"node_id":"n-shut","binding":"shut","value":1,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null},'
            '{"node_id":"n-damper","binding":"damper","value":50,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null},'
            '{"node_id":"n-other","binding":"other","value":15,"cooldown_seconds":1,"max_per_minute":5,"expires_at":null}]';
        foreach approver in array array['admin@example.test', 'viewer@example.test', 'gone'] loop
            n := n + 1;
            insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at, deployment_generation, deployment_status,
                    desired_deployment_uuid, applied_deployment_uuid)
                values (('00000000-0000-4000-8000-0000000d1f0' || n)::uuid, acme, (array['Setpoint guard', 'Viewer guard', 'Orphan guard'])[n], '{"schema_version":"automation-workflow.v2"}',
                    '{}', repeat('d', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 1, 'applied',
                    ('00000000-0000-4000-8000-0000000d1d0' || n)::uuid, ('00000000-0000-4000-8000-0000000d1d0' || n)::uuid)
                returning id into made;
            insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at, command_grants)
                values (('00000000-0000-4000-8000-0000000d1d0' || n)::uuid, made, 1, 1, 'active', json_build_object('nodes', '[]'::json, 'bindings', bindings), repeat('d', 64), 'succeeded',
                    (select id from public.users where email = approver), '2026-01-10 09:00:00+00', '2026-01-10 09:00:01+00', grants);
        end loop;
        -- A target that sent its one command this minute, and one whose last command may have reached it.
        insert into public.automation_command_targets (device_id, parameter_uuid, last_sent_at, minute_start, minute_count, uncertain_command_uuid) values
            (plain.id, '00000000-0000-4000-8000-0000000c0a04', now() - interval '10 seconds', now() - interval '10 seconds', 1, null),
            (plain.id, '00000000-0000-4000-8000-0000000c0a02', null, null, 0, '00000000-0000-4000-8000-0000000c1304'),
            (other.id, '00000000-0000-4000-8000-0000000c0a06', null, null, 0, null);
        -- Commands an automation already sent, each at another point of its way.
        insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, outstanding_key, created_by, confirmed_at, expires_at,
                completed_at, diagnostic, automation_workflow_id, created_at, updated_at)
            select ('00000000-0000-4000-8000-0000000d18' || f.n)::uuid, other.id, (select id from public.device_configurations where uuid = other.applied_configuration_uuid), f.parameter::uuid,
                ('00000000-0000-4000-8000-0000000d19' || f.n)::uuid, f.value::jsonb, f.status, f.outstanding, (select id from public.users where email = 'admin@example.test'),
                '2026-01-10 09:00:00+00', f.expires::timestamptz, f.completed::timestamptz, f.diagnostic,
                (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000d1f01'), '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from (values
                ('01', '00000000-0000-4000-8000-0000000c0a03', '"#000001"', 'pending', null, '2099-01-01 00:00:00+00', null, null),
                ('02', '00000000-0000-4000-8000-0000000c0a03', '"#000002"', 'sent', null, '2099-01-01 00:00:00+00', null, null),
                ('03', '00000000-0000-4000-8000-0000000c0a03', '"#000003"', 'observed', null, '2026-01-10 09:00:30+00', '2026-01-10 09:00:05+00', null),
                ('04', '00000000-0000-4000-8000-0000000c0a06', '"2026-01-10T09:00:00Z"', 'timed_out', null, '2026-01-10 09:00:30+00', '2026-01-10 09:00:30+00', 'No answer.'),
                ('05', '00000000-0000-4000-8000-0000000c0a03', '"#000005"', 'failed', null, '2026-01-10 09:00:30+00', '2026-01-10 09:00:06+00', 'Device refused.'),
                ('06', '00000000-0000-4000-8000-0000000c0a07', '"AAEC"', 'sent', 'cmd-32:blob', '2026-01-10 09:00:30+00', null, null),
                ('07', '00000000-0000-4000-8000-0000000c0a03', '"#000007"', 'pending', null, '2099-01-01 00:00:00+00', null, null)
              ) as f(n, parameter, value, status, outstanding, expires, completed, diagnostic);
        insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, command_uuid, expires_at, created_at, updated_at, dispatch_authorized_at)
            select rpad(a.id, 64, '0'), acme, (select id from public.automation_deployments where uuid = a.deployment::uuid), a.node, 'action.command.v1', a.status,
                json_build_object('id', rpad(a.id, 64, '0'), 'kind', 'action.command.v1', 'node_id', a.node, 'occurred_at', '2026-01-10T09:00:00Z', 'expires_at', '2099-01-01T00:00:00Z',
                    'config', a.config::json, 'workflow_uuid', (select w.uuid from public.automation_workflows w join public.automation_deployments d on d.automation_workflow_id = w.id where d.uuid = a.deployment::uuid)),
                a.command::uuid, '2099-01-01 00:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', a.authorized::timestamptz
              from (values
                ('d01', '00000000-0000-4000-8000-0000000d1d01', 'n-set', 'accepted', '{"binding":"set","value":20}', null, null),
                ('d02', '00000000-0000-4000-8000-0000000d1d01', 'n-set', 'accepted', '{"binding":"set","value":20}', null, null),
                ('d03', '00000000-0000-4000-8000-0000000d1d01', 'n-count', 'accepted', '{"binding":"count","value":5}', null, null),
                ('d04', '00000000-0000-4000-8000-0000000d1d01', 'n-enabled', 'accepted', '{"binding":"enabled","value":true}', null, null),
                ('d05', '00000000-0000-4000-8000-0000000d1d01', 'n-expired', 'accepted', '{"binding":"set","value":30}', null, null),
                ('d06', '00000000-0000-4000-8000-0000000d1d01', 'n-stale', 'accepted', '{"binding":"stale","value":20}', null, null),
                ('d07', '00000000-0000-4000-8000-0000000d1d01', 'n-stamp', 'accepted', '{"binding":"stamp","value":"soon"}', null, null),
                ('d08', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'accepted', '{"binding":"colour","value":"#ff0000"}', null, null),
                ('d09', '00000000-0000-4000-8000-0000000d1d01', 'n-mode', 'accepted', '{"binding":"mode","value":1}', null, null),
                ('d10', '00000000-0000-4000-8000-0000000d1d01', 'n-shut', 'accepted', '{"binding":"shut","value":1}', null, null),
                ('d11', '00000000-0000-4000-8000-0000000d1d01', 'n-damper', 'accepted', '{"binding":"damper","value":50}', null, null),
                ('d12', '00000000-0000-4000-8000-0000000d1d01', 'n-other', 'accepted', '{"binding":"other","value":15}', null, null),
                ('d13', '00000000-0000-4000-8000-0000000d1d02', 'n-set', 'accepted', '{"binding":"set","value":20}', null, null),
                ('d14', '00000000-0000-4000-8000-0000000d1d03', 'n-set', 'accepted', '{"binding":"set","value":20}', null, null),
                ('d15', '00000000-0000-4000-8000-0000000d1d01', 'n-other', 'accepted', '{"binding":"other","value":15}', null, null),
                ('e01', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'accepted', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1801', null),
                ('e02', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'dispatched', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1802', '2026-01-10 09:00:01+00'),
                ('e03', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'dispatched', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1803', '2026-01-10 09:00:01+00'),
                ('e04', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'dispatched', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1804', '2026-01-10 09:00:01+00'),
                ('e05', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'dispatched', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1805', '2026-01-10 09:00:01+00'),
                ('e06', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'dispatched', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1806', '2026-01-10 09:00:01+00'),
                ('e07', '00000000-0000-4000-8000-0000000d1d01', 'n-colour', 'accepted', '{"binding":"colour","value":"#ff0000"}', '00000000-0000-4000-8000-0000000d1807', '2026-01-10 09:00:01+00')
              ) as a(id, deployment, node, status, config, command, authorized);
    end
    $$
    SQL;
DB::unprepared($commandSetup);
DB::unprepared($sentSetup);
$examples['automation-commands.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $commandSetup.";\n".$sentSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
app(PermissionRegistrar::class)->forgetCachedPermissions();
$sentAsked = [];
$sentAnswer = $runtimeSays(['ok' => true, 'session_id' => 'session-31', 'current_value' => 10]);
Http::swap(new HttpFactory);
Http::preventStrayRequests();
Http::fake(static function (RuntimeRequest $runtime) use (&$sentAsked, &$sentAnswer) {
    $url = parse_url($runtime->url());
    $sentAsked[] = ['method' => $runtime->method(), 'path' => $url['path'] ?? '/', 'query' => new stdClass,
        'headers' => ['Authorization' => $runtime->header('Authorization')[0] ?? null, 'Accept' => $runtime->header('Accept')[0] ?? null],
        'body' => json_decode($runtime->body(), false, 512, JSON_THROW_ON_ERROR)];

    return Http::response($sentAnswer['body'], $sentAnswer['status'], ['Content-Type' => 'application/json']);
});
$sentTicks = [];
$sentTick = static function (string $case, ?array $answer = null) use (&$examples, &$sentTicks, &$sentAsked, &$sentAnswer, $runtimeSays): void {
    $sentAsked = [];
    $sentAnswer = $answer ?? $runtimeSays(['ok' => true, 'session_id' => 'session-31', 'current_value' => 10]);
    $id = str_pad($case, 64, '0', STR_PAD_RIGHT);
    $status = 200;
    try {
        app(DagActions::class)->tick($id);
    } catch (Throwable $e) {
        $status = 500;
    }
    $name = "automation-commands.tick.{$case}";
    $examples[$name] = ['request' => ['method' => 'TICK', 'path' => $id, 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => $status, 'headers' => new stdClass, 'cookies' => [], 'body' => null],
        'runtimes' => array_map(static fn (array $one) => ['request' => $one, 'response' => $sentAnswer], $sentAsked)];
    $sentTicks[] = $name;
};
foreach (['d01', 'd02', 'd03', 'd04', 'd05', 'd06', 'd07', 'd08', 'd09', 'd10'] as $case) {
    $sentTick($case);
}
$sentTick('d11', $runtimeSays(['ok' => true, 'already_at_target' => true, 'current_value' => 50]));
$sentTick('d12', $runtimeSays(['message' => 'The device is not connected.'], 422));
$sentTick('d13');
$sentTick('d14');
$sentTick('d15', $runtimeSays(['message' => 'The runtime is restarting.'], 503));
foreach (['e01', 'e02', 'e03', 'e04', 'e05', 'e06', 'e07'] as $case) {
    $sentTick($case);
}
$examples['automation-commands.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $sentTicks, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$sentEffects = <<<'SQL'
    select json_build_object(
        'actions', (select json_agg(json_build_object('id', left(a.id, 3), 'status', a.status, 'diagnostic', a.diagnostic, 'commanded', a.command_uuid is not null,
            'touched', a.updated_at > '2026-01-12') order by a.id) from public.automation_actions a where a.id ~ '^[de][0-9]{2}0+$'),
        'commands', (select json_agg(json_build_object('device', d.code, 'parameter', c.parameter_uuid, 'value', c.value, 'status', c.status, 'by', u.email, 'key', c.idempotency_key,
            'outstanding', c.outstanding_key, 'diagnostic', c.diagnostic, 'previous', c.previous_value, 'override', c.override_duration, 'release_at', c.override_release_at is not null,
            'origin', c.origin, 'automation', (select w.name from public.automation_workflows w where w.id = c.automation_workflow_id),
            'expires_in_seconds', case when c.confirmed_at > '2026-01-12' then round(extract(epoch from c.expires_at - c.confirmed_at)) end) order by d.code, c.idempotency_key)
            from public.device_commands c join public.devices d on d.id = c.device_id left join public.users u on u.id = c.created_by
            where c.automation_workflow_id is not null),
        'targets', (select json_agg(json_build_object('device', d.code, 'parameter', t.parameter_uuid, 'sent', t.last_sent_at > now() - interval '5 minutes', 'minute_count', t.minute_count,
            'uncertain', t.uncertain_command_uuid) order by d.code, t.parameter_uuid) from public.automation_command_targets t join public.devices d on d.id = t.device_id),
        'held', (select json_agg(json_build_object('deployment', d.uuid, 'reason', d.commands_held::jsonb->'reason', 'message', d.commands_held::jsonb->'message',
            'at', jsonb_exists(d.commands_held::jsonb, 'at')) order by d.uuid) from public.automation_deployments d where d.uuid::text like '00000000-0000-4000-8000-0000000d1d0%'),
        'outbox', (select json_agg(o.payload::jsonb - 'command_uuid' - 'confirmed_at' - 'expires_at' order by o.payload->>'device_uuid', o.payload->>'parameter_uuid')
            from public.device_outbox o where o.type = 'device.command.v1' and o.payload->>'automation_action_id' is not null),
        'activity', (select json_agg(json_build_object('event', a.event, 'by', u.email, 'properties', a.properties::jsonb - 'device_uuid' - 'command_uuid') order by a.id)
            from public.activity_log a left join public.users u on u.id = a.causer_id
            where a.event = 'automation.command_requested' or (a.event like 'command.%' and a.created_at > '2026-01-12'))
    )::text as effects
    SQL;
$examples['automation-commands.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sentEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($sentEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Put back, children first out and parents first in.
foreach (array_reverse($sentTables) as $table) {
    DB::statement("delete from public.{$table}");
}
foreach ($sentTables as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('drop schema recorded_before cascade');
DB::statement("delete from public.model_has_roles where role_id in (select id from public.roles where name = 'custom-commander')");
DB::statement("delete from public.role_has_permissions where role_id in (select id from public.roles where name = 'custom-commander')");
DB::statement("delete from public.roles where name = 'custom-commander'");
DB::statement("delete from public.device_installations where uuid::text like '00000000-0000-4000-8000-0000000c12%'");
DB::statement("delete from public.device_adapter_candidates where uuid::text like '00000000-0000-4000-8000-0000000c11%'");
DB::statement("delete from public.device_adapter_revisions where uuid::text like '00000000-0000-4000-8000-0000000c10%'");
DB::statement("delete from public.device_adapters where uuid::text like '00000000-0000-4000-8000-0000000c0f%'");
DB::statement("delete from public.adapter_connections where uuid::text like '00000000-0000-4000-8000-0000000c0e%'");
DB::statement("delete from public.device_configurations where uuid::text like '00000000-0000-4000-8000-0000000c0c%'");
DB::statement("delete from public.devices where uuid::text like '00000000-0000-4000-8000-0000000c0d%'");
DB::table('organizations')->where('id', $acme->getKey())->update(['building_writes_enabled' => $acmeWrites]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
putenv('IOT_BUILDING_WRITES_ENABLED');
unset($_ENV['IOT_BUILDING_WRITES_ENABLED'], $_SERVER['IOT_BUILDING_WRITES_ENABLED']);

/* --------------------------------------------- a person's notification settings */

// The email grid, the events list and push settings (spec 033), personal and across
// organizations. Events for Acme (a page and more), Harbour, Beacon and Zenith, and
// the platform's own; push is available with a made-up key pair. Undone afterwards.
$app = $boot();
$notificationTables = ['notification_preferences', 'push_organization_mutes', 'notification_events'];
DB::statement('create schema if not exists recorded_before');
foreach ($notificationTables as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
foreach (['WEBPUSH_VAPID_PUBLIC_KEY' => 'BRecordedPublicKey', 'WEBPUSH_VAPID_PRIVATE_KEY' => 'recorded-private-key'] as $name => $value) {
    putenv("{$name}={$value}");
    $_ENV[$name] = $_SERVER[$name] = $value;
}
$notificationSetup = <<<'SQL'
    insert into public.notification_events (id, uuid, source, event_key, incident_key, organization_id, severity, status, active, title, summary, service, environment, link, labels, occurred_at, last_seen_at, occurrences, created_at, updated_at)
      select 900000 + n, ('00000000-0000-4000-8000-0000000d01' || lpad(n::text, 2, '0'))::uuid, 'workflow', 'acme-' || n, 'acme-incident-' || n,
          (select id from public.organizations where slug = 'acme-manufacturing'),
          (array['critical', 'warning', 'info'])[1 + n % 3], case when n % 4 = 0 then 'resolved' else 'firing' end, n % 4 <> 0,
          'Pump ' || n || ' pressure', 'Pressure on pump ' || n || ' left its band', null, null, null,
          case when n % 5 = 0 then '{"site": "north", "tags": {}}' end::json,
          '2026-01-10 08:00:00'::timestamp + n * interval '1 minute', '2026-01-10 09:00:00', n, '2026-01-10 08:00:00', '2026-01-10 09:00:00'
        from generate_series(1, 27) as n;
    insert into public.notification_events (id, uuid, source, event_key, incident_key, organization_id, severity, status, active, title, summary, service, environment, link, labels, occurred_at, last_seen_at, occurrences, created_at, updated_at) values
      (900101, '00000000-0000-4000-8000-0000000d0201', 'connectivity', 'harbour-1', 'harbour-incident-1', (select id from public.organizations where slug = 'harbour-shop'),
          'warning', 'firing', true, 'Gateway offline', 'The shop gateway stopped reporting', null, null, null, null, '2026-01-10 10:00:00', '2026-01-10 10:00:00', 1, '2026-01-10 10:00:00', '2026-01-10 10:00:00'),
      (900102, '00000000-0000-4000-8000-0000000d0202', 'workflow', 'beacon-1', 'beacon-incident-1', (select id from public.organizations where slug = 'beacon-labs'),
          'critical', 'firing', true, 'Freezer warm', 'The lab freezer is above its limit', null, null, null, null, '2026-01-10 10:05:00', '2026-01-10 10:05:00', 2, '2026-01-10 10:05:00', '2026-01-10 10:05:00'),
      (900103, '00000000-0000-4000-8000-0000000d0203', 'workflow', 'zenith-1', 'zenith-incident-1', (select id from public.organizations where slug = 'zenith-depot'),
          'info', 'firing', true, 'Door open', 'The depot door is open', null, null, null, null, '2026-01-10 10:10:00', '2026-01-10 10:10:00', 1, '2026-01-10 10:10:00', '2026-01-10 10:10:00'),
      (900104, '00000000-0000-4000-8000-0000000d0204', 'service', 'api-latency', 'service-incident-1', null,
          'info', 'firing', true, 'API slow', 'Responses take longer than usual', 'api', 'production', 'https://status.example.test/api', '{"team": "platform"}', '2026-01-10 10:15:00', '2026-01-10 10:20:00', 3, '2026-01-10 10:15:00', '2026-01-10 10:20:00'),
      (900105, '00000000-0000-4000-8000-0000000d0205', 'watchdog', 'watchdog', 'watchdog-incident-1', null,
          'critical', 'resolved', false, 'Watchdog missing', 'The monitoring watchdog stopped', 'monitoring', null, null, null, '2026-01-10 07:00:00', '2026-01-10 07:30:00', 1, '2026-01-10 07:00:00', '2026-01-10 07:30:00')
    SQL;
DB::unprepared($notificationSetup);
$examples['notifications.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $notificationSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$grid = static fn (array $workflow, array $service = [], array $watchdog = []): array => [
    'workflow' => [...['critical' => true, 'warning' => true, 'info' => true, 'recovery' => true], ...$workflow],
    'service' => [...['critical' => false, 'warning' => false, 'info' => false, 'recovery' => false], ...$service],
    'watchdog' => [...['critical' => false, 'warning' => false, 'info' => false, 'recovery' => false], ...$watchdog],
];
foreach (['preferences' => ['GET', '/api/v1/notifications/preferences'], 'preferences.update' => ['PUT', '/api/v1/notifications/preferences'],
    'events' => ['GET', '/api/v1/notifications/events'], 'push' => ['GET', '/api/v1/notifications/push'], 'push.update' => ['PUT', '/api/v1/notifications/push'],
    'push.organization' => ['PUT', '/api/v1/notifications/push/organizations/'.$acme->uuid]] as $case => [$method, $path]) {
    $expect($guest->send("notifications.{$case}.guest", $method, $path, $method === 'PUT' ? [] : null), 401, "{$case} for a guest");
}

$asha = $browser();
$asha->signIn('notifications.login.admin', $admin->email);
$preferences = '/api/v1/notifications/preferences';
$expect($asha->send('notifications.preferences.admin', 'GET', $preferences), 200, 'her preferences, never saved');
foreach (['empty' => [], 'text' => ['revision' => 'first', 'email_enabled' => 'yes', 'ticket_email' => 'maybe', 'grid' => 'all'],
    'missing' => ['revision' => -1, 'email_enabled' => true, 'grid' => ['workflow' => ['critical' => true], 'service' => [], 'watchdog' => 'none']],
    'extra' => ['revision' => 0, 'email_enabled' => true, 'grid' => [...$grid([]), 'connectivity' => ['critical' => true]]],
    'level' => ['revision' => 0, 'email_enabled' => true, 'grid' => $grid(['urgent' => true, 'info' => 'often'])]] as $case => $body) {
    $expect($asha->send("notifications.preferences.check.{$case}", 'PUT', $preferences, $body), 422, "preferences with {$case}");
}
$expect($asha->send('notifications.preferences.stale', 'PUT', $preferences, ['revision' => 4, 'email_enabled' => true, 'grid' => $grid([])]), 409, 'preferences from a stale page');
$expect($asha->send('notifications.preferences.service', 'PUT', $preferences, ['revision' => 0, 'email_enabled' => true, 'grid' => $grid([], ['critical' => true])]), 403, 'the service row, not hers to change');
$reordered = $grid([]);
$reordered['watchdog'] = ['recovery' => false, 'info' => false, 'warning' => false, 'critical' => false];
$expect($asha->send('notifications.preferences.reordered', 'PUT', $preferences, ['revision' => 0, 'email_enabled' => true, 'grid' => $reordered]), 403, 'the watchdog row the same, in another order');
$expect($asha->send('notifications.preferences.save', 'PUT', $preferences, ['revision' => 0, 'email_enabled' => '0', 'grid' => $grid(['warning' => false, 'info' => '1', 'recovery' => 0])]), 200, 'her first save');
// The revision is compared as it came: written as text it is never the saved one.
$expect($asha->send('notifications.preferences.save.text', 'PUT', $preferences, ['revision' => '1', 'email_enabled' => true, 'grid' => $grid([])]), 409, 'a save with the revision as text');
$expect($asha->send('notifications.preferences.save.again', 'PUT', $preferences.'?ticket_email=0', ['revision' => 1, 'email_enabled' => true, 'grid' => $grid(['critical' => false])]), 200, 'a second save, ticket email from the query');
$expect($asha->send('notifications.preferences.after', 'GET', $preferences), 200, 'her preferences after');

$events = '/api/v1/notifications/events';
foreach (['all' => '', 'page' => '?page=2', 'far' => '?page=9', 'source' => '?source=connectivity', 'severity' => '?severity=critical',
    'active' => '?status=active', 'cleared' => '?status=cleared', 'resolved' => '?status=resolved', 'organization' => '?organization='.$acme->uuid,
    'other' => '?organization='.$beacon->uuid, 'search' => '?search=%20pump%201%20', 'search.case' => '?search=Pump%202', 'combined' => '?source=workflow&severity=warning&status=active&page=1',
    'invalid' => '?source=email&severity=low&status=open&organization=acme&page=0', 'long' => '?search='.str_repeat('a', 101), 'list' => '?source[]=workflow'] as $case => $query) {
    $expect($asha->send("notifications.events.admin.{$case}", 'GET', $events.$query), $case === 'invalid' || $case === 'long' || $case === 'list' ? 422 : 200, "her events, {$case}");
}

$push = '/api/v1/notifications/push';
$expect($asha->send('notifications.push.admin', 'GET', $push), 200, 'her push settings');
foreach (['empty' => [], 'text' => ['revision' => 'x', 'enabled' => 'yes', 'levels' => 'all'],
    'missing' => ['revision' => 0, 'enabled' => true, 'levels' => ['critical' => true, 'warning' => 'often']],
    'extra' => ['revision' => 0, 'enabled' => true, 'levels' => ['critical' => true, 'warning' => true, 'info' => true, 'recovery' => true, 'urgent' => true]]] as $case => $body) {
    $expect($asha->send("notifications.push.check.{$case}", 'PUT', $push, $body), 422, "push settings with {$case}");
}
$expect($asha->send('notifications.push.stale', 'PUT', $push, ['revision' => 3, 'enabled' => true, 'levels' => ['critical' => true, 'warning' => true, 'info' => true, 'recovery' => true]]), 409, 'push settings from a stale page');
$expect($asha->send('notifications.push.save', 'PUT', $push, ['revision' => 0, 'enabled' => '1', 'levels' => ['recovery' => 0, 'info' => true, 'warning' => '0', 'critical' => 1]]), 200, 'push on, levels in another order');
$organizationPush = static fn (string $organization): string => '/api/v1/notifications/push/organizations/'.$organization;
$expect($asha->send('notifications.push.organization.off', 'PUT', $organizationPush($harbour->uuid), ['enabled' => false]), 200, 'push off for Harbour');
$expect($asha->send('notifications.push.organization.off.again', 'PUT', $organizationPush($harbour->uuid), ['enabled' => '0']), 200, 'push off for Harbour again');
$expect($asha->send('notifications.push.organization.invalid', 'PUT', $organizationPush($acme->uuid), ['enabled' => 'maybe']), 422, 'push for Acme, unreadable');
$expect($asha->send('notifications.push.organization.not-hers', 'PUT', $organizationPush($beacon->uuid), ['enabled' => 'maybe']), 404, 'push for an organization she is not in');
$expect($asha->send('notifications.push.organization.unknown', 'PUT', $organizationPush('00000000-0000-4000-8000-0000000d0999'), ['enabled' => true]), 404, 'push for an organization nobody has');
$expect($asha->send('notifications.push.organization.on', 'PUT', $organizationPush($acme->uuid), ['enabled' => true]), 200, 'push on for Acme, never off');
$expect($asha->send('notifications.push.admin.after', 'GET', $push), 200, 'her push settings after');

$vik = $browser();
$vik->signIn('notifications.login.viewer', $viewer->email);
$expect($vik->send('notifications.events.viewer', 'GET', $events), 200, 'his events');
$expect($vik->send('notifications.push.viewer', 'GET', $push), 200, 'his push settings');
$expect($vik->send('notifications.push.organization.viewer', 'PUT', $organizationPush($beacon->uuid), ['enabled' => false]), 200, 'push off for Beacon');

$nora = $browser();
$nora->signIn('notifications.login.nobody', $nobody->email);
$expect($nora->send('notifications.events.nobody', 'GET', $events), 200, 'events for somebody in no organization');
$expect($nora->send('notifications.push.nobody', 'GET', $push), 200, 'push settings for somebody in no organization');

$sam = $browser();
$sam->signIn('notifications.login.super', $super->email);
$expect($sam->send('notifications.preferences.owed', 'GET', $preferences), 403, 'an operator without his second step');
$codesUsed();
$sam = $browser();
$expect($sam->signIn('notifications.login.chief', $chief->email), 202, 'an operator signs in');
$expect($sam->send('notifications.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
$expect($sam->send('notifications.preferences.super', 'GET', $preferences), 200, 'an operator\'s preferences');
$expect($sam->send('notifications.preferences.super.save', 'PUT', $preferences, ['revision' => 0, 'email_enabled' => true, 'ticket_email' => false,
    'grid' => $grid([], ['critical' => true, 'warning' => true], ['critical' => true])]), 200, 'an operator watches the platform');
foreach (['all' => '', 'organization' => '?organization='.$acme->uuid, 'page' => '?page=2', 'unknown' => '?organization=00000000-0000-4000-8000-0000000d0999'] as $case => $query) {
    $expect($sam->send("notifications.events.super.{$case}", 'GET', $events.$query), 200, "an operator's events, {$case}");
}
$expect($sam->send('notifications.push.super', 'GET', $push), 200, 'an operator\'s push settings');
$expect($sam->send('notifications.push.organization.super', 'PUT', $organizationPush($beacon->uuid), ['enabled' => false]), 404, 'an operator, push for an organization she is not in');

$notificationEffects = <<<'SQL'
    select json_build_object(
        'preferences', (select json_agg(json_build_object('user', u.email, 'email_enabled', p.email_enabled, 'grid', p.grid, 'ticket_email', p.ticket_email,
            'revision', p.revision, 'push_enabled', p.push_enabled, 'push_levels', p.push_levels, 'push_revision', p.push_revision,
            'stamped', p.created_at is not null and p.updated_at is not null) order by u.email)
            from public.notification_preferences p join public.users u on u.id = p.user_id),
        'mutes', (select json_agg(json_build_object('user', u.email, 'organization', o.slug, 'stamped', m.created_at is not null) order by u.email, o.slug)
            from public.push_organization_mutes m join public.users u on u.id = m.user_id join public.organizations o on o.id = m.organization_id)
    )::text as effects
    SQL;
$examples['notifications.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $notificationEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($notificationEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

foreach (array_reverse($notificationTables) as $table) {
    DB::statement("delete from public.{$table}");
}
foreach ($notificationTables as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('drop schema recorded_before cascade');
foreach (['WEBPUSH_VAPID_PUBLIC_KEY', 'WEBPUSH_VAPID_PRIVATE_KEY'] as $name) {
    putenv($name);
    unset($_ENV[$name], $_SERVER[$name]);
}
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $super->getKey(), $chief->getKey()])->delete();

/* -------------------------------------------------------- a person's browsers */

// The browsers a person turned push on in (spec 033): adding one, again, past the
// limit and one another person held; finding it again; a test push each way the push
// service answers; and removing one, which signs a kept browser out. Push is off for
// the first requests, then on with a key pair made for the recording. Undone afterwards.
$app = $boot();
$browserTables = ['push_devices', 'notification_preferences', 'kept_sign_ins'];
DB::statement('create schema if not exists recorded_before');
foreach ($browserTables as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$browserKeys = [];
foreach (['accept', 'gone', 'refused', 'kept', 'vik'] as $name) {
    $browserKeys[$name] = $subscriber();
}
$subscription = static fn (string $endpoint, string $keys, array $more = []): array => ['endpoint' => "https://push.example.test/{$endpoint}",
    'keys' => ['p256dh' => $browserKeys[$keys]['public'], 'auth' => $browserKeys[$keys]['auth']], ...$more];
$devicesPath = '/api/v1/notifications/push/devices';
$devicePath = static fn (string $device, string $more = ''): string => "/api/v1/notifications/push/devices/{$device}{$more}";
// Vik has as many browsers as he may: the oldest goes when he adds another.
$browserSetup = <<<'SQL'
    insert into public.push_devices (uuid, user_id, endpoint, endpoint_hash, public_key, auth_token, content_encoding, label, created_at, last_reached_at, last_synced_at)
      select ('00000000-0000-4000-8000-0000000f00' || lpad(n::text, 2, '0'))::uuid, (select id from public.users where email = 'viewer@example.test'),
          'sealed', repeat(n::text, 64 / length(n::text)), 'sealed', 'sealed', 'aes128gcm', 'Browser ' || n,
          '2026-01-10 08:00:00'::timestamp + n * interval '1 minute', case when n = 4 then '2026-01-10 07:00:00'::timestamp end, '2026-01-10 08:00:00'
        from generate_series(1, 10) as n
    SQL;
DB::unprepared($browserSetup);
$examples['browsers.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $browserSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => ['devices' => $browserKeys]]];
$GLOBALS['pushesSent'] = [];

$guest = $browser();
$guest->send('browsers.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
foreach (['store' => ['POST', $devicesPath], 'sync' => ['POST', $devicesPath.'/sync'], 'destroy' => ['DELETE', $devicePath('00000000-0000-4000-8000-0000000f0001')],
    'test' => ['POST', $devicePath('00000000-0000-4000-8000-0000000f0001', '/test')]] as $case => [$method, $path]) {
    $expect($guest->send("browsers.{$case}.guest", $method, $path, $method === 'DELETE' ? null : []), 401, "{$case} for a guest");
}

// While push is off, Nora: a refused test push still counts against the person's minute.
$nora = $browser();
$nora->signIn('browsers.login.nobody', $nobody->email);
$expect($nora->send('browsers.store.unavailable', 'POST', $devicesPath, $subscription('accept', 'accept')), 409, 'a browser while push is off');
$expect($nora->send('browsers.test.unavailable', 'POST', $devicePath('00000000-0000-4000-8000-0000000f0001', '/test')), 409, 'a test push while push is off');
$browserVapid = \Minishlink\WebPush\VAPID::createVapidKeys();
foreach (['WEBPUSH_VAPID_PUBLIC_KEY' => $browserVapid['publicKey'], 'WEBPUSH_VAPID_PRIVATE_KEY' => $browserVapid['privateKey']] as $name => $value) {
    putenv("{$name}={$value}");
    $_ENV[$name] = $_SERVER[$name] = $value;
}
$examples['browsers.setup']['response']['body']['vapid'] = $browserVapid;
$asha = $browser();
$asha->signIn('browsers.login.admin', $admin->email);

$wrongKey = rtrim(strtr(base64_encode("\x05".random_bytes(64)), '+/', '-_'), '=');
foreach (['empty' => [], 'text' => ['endpoint' => 12, 'keys' => 'both', 'content_encoding' => 'gzip', 'label' => ['Phone']],
    'insecure' => $subscription('accept', 'accept', ['endpoint' => 'http://push.example.test/accept']),
    'not-a-url' => $subscription('accept', 'accept', ['endpoint' => 'https://push example test']),
    'long' => $subscription('accept', 'accept', ['endpoint' => 'https://push.example.test/'.str_repeat('a', 2030), 'label' => str_repeat('b', 61)]),
    'keys' => $subscription('accept', 'accept', ['keys' => ['p256dh' => $wrongKey, 'auth' => 'c2hvcnQ']]),
    'keys.text' => $subscription('accept', 'accept', ['keys' => ['p256dh' => 'not base64!', 'auth' => str_repeat('a', 256)]]),
    'keys.missing' => $subscription('accept', 'accept', ['keys' => ['p256dh' => null]])] as $case => $body) {
    $expect($asha->send("browsers.store.check.{$case}", 'POST', $devicesPath, $body), 422, "a browser with {$case}");
}
$expect($asha->send('browsers.store.first', 'POST', $devicesPath, $subscription('accept', 'accept', ['label' => 'Phone'])), 201, 'her first browser');
$examples['browsers.store.first']['generated'] = ['data.uuid'];
$accepting = $examples['browsers.store.first']['response']['body']->data->uuid;
$expect($asha->send('browsers.store.again', 'POST', $devicesPath, $subscription('accept', 'accept', ['label' => '0', 'content_encoding' => null])), 200, 'the same browser again');
$expect($asha->send('browsers.store.gone', 'POST', $devicesPath, $subscription('gone', 'gone', ['label' => 'Old tablet', 'content_encoding' => 'aesgcm'])), 201, 'a browser whose service forgot it');
$examples['browsers.store.gone']['generated'] = ['data.uuid'];
$going = $examples['browsers.store.gone']['response']['body']->data->uuid;
$expect($asha->send('browsers.store.refused', 'POST', $devicesPath, $subscription('refused', 'refused', ['label' => ''])), 201, 'a browser whose service refuses');
$examples['browsers.store.refused']['generated'] = ['data.uuid'];
$refusing = $examples['browsers.store.refused']['response']['body']->data->uuid;

foreach (['unknown' => ['endpoint' => 'https://push.example.test/nobody'], 'mine' => ['endpoint' => 'https://push.example.test/accept'], 'empty' => []] as $case => $body) {
    $expect($asha->send("browsers.sync.{$case}", 'POST', $devicesPath.'/sync', $body), $case === 'empty' ? 422 : 200, "finding a browser, {$case}");
}
foreach (['accept' => $accepting, 'gone' => $going, 'refused' => $refusing] as $case => $device) {
    $expect($asha->send("browsers.test.{$case}", 'POST', $devicePath($device, '/test')), 200, "a test push, {$case}");
}
$expect($asha->send('browsers.test.not-a-uuid', 'POST', $devicePath('first', '/test')), 404, 'a test push to no device');
$expect($asha->send('browsers.test.not-hers', 'POST', $devicePath('00000000-0000-4000-8000-0000000f0001', '/test')), 404, 'a test push to his device');
$expect($asha->send('browsers.test.again', 'POST', $devicePath($accepting, '/test')), 200, 'a sixth test push in a minute');
$expect($asha->send('browsers.test.limited', 'POST', $devicePath($accepting, '/test')), 429, 'a seventh test push in a minute');

// Vik adds one past his limit, then takes over the browser Asha's refusing device was.
$vik = $browser();
$vik->signIn('browsers.login.viewer', $viewer->email);
$expect($vik->send('browsers.store.limit', 'POST', $devicesPath, $subscription('vik', 'vik', ['label' => 'New phone'])), 201, 'his eleventh browser');
$examples['browsers.store.limit']['generated'] = ['data.uuid'];
$expect($vik->send('browsers.store.taken', 'POST', $devicesPath, $subscription('refused', 'refused', ['label' => 'Shared laptop'])), 201, 'a browser Asha had');
$examples['browsers.store.taken']['generated'] = ['data.uuid'];
$expect($vik->send('browsers.destroy.not-his', 'DELETE', $devicePath($accepting)), 404, 'removing her browser');
$expect($asha->send('browsers.sync.released', 'POST', $devicesPath.'/sync', ['endpoint' => 'https://push.example.test/refused']), 200, 'the browser Vik took, back');

// A browser Asha keeps signed in, removed from another: it is signed out.
$kept = $browser();
$kept->signIn('browsers.login.kept', $admin->email, ['remember' => true]);
$expect($kept->send('browsers.store.kept', 'POST', $devicesPath, $subscription('kept', 'kept', ['label' => 'Kitchen tablet'])), 201, 'a kept browser');
$examples['browsers.store.kept']['generated'] = ['data.uuid'];
$keptDevice = $examples['browsers.store.kept']['response']['body']->data->uuid;
$expect($asha->send('browsers.destroy.kept', 'DELETE', $devicePath($keptDevice)), 204, 'removing the kept browser');
$expect($kept->send('browsers.kept.after', 'GET', '/api/v1/me'), 401, 'the kept browser after');
$expect($asha->send('browsers.destroy.gone', 'DELETE', $devicePath($going)), 404, 'removing a browser its service forgot');
$expect($asha->send('browsers.destroy.not-a-uuid', 'DELETE', $devicePath('first')), 404, 'removing no browser');
$expect($asha->send('browsers.destroy.accept', 'DELETE', $devicePath($accepting)), 204, 'removing her phone');

$examples['browsers.pushes'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $GLOBALS['pushesSent']]];
unset($GLOBALS['pushesSent']);
$browserEffects = <<<'SQL'
    select json_build_object(
        'devices', (select json_agg(json_build_object('user', u.email, 'label', d.label, 'encoding', d.content_encoding, 'session', d.session_id is not null,
            'kept', d.kept_sign_in_id is not null, 'synced', d.last_synced_at is not null, 'reached', d.last_reached_at is not null, 'failed', d.last_failed_at is not null, 'failure', d.last_failure) order by u.email, d.label)
            from public.push_devices d join public.users u on u.id = d.user_id),
        'preferences', (select json_agg(json_build_object('user', u.email, 'push_enabled', p.push_enabled, 'push_levels', p.push_levels, 'push_revision', p.push_revision) order by u.email)
            from public.notification_preferences p join public.users u on u.id = p.user_id),
        'kept', (select json_agg(json_build_object('user', u.email, 'ended', k.end_reason) order by u.email, k.end_reason)
            from public.kept_sign_ins k join public.users u on u.id = k.user_id where k.end_reason is not null)
    )::text as effects
    SQL;
$examples['browsers.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $browserEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($browserEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

foreach (array_reverse($browserTables) as $table) {
    DB::statement("delete from public.{$table}");
}
foreach ($browserTables as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('drop schema recorded_before cascade');
foreach (['WEBPUSH_VAPID_PUBLIC_KEY', 'WEBPUSH_VAPID_PRIVATE_KEY'] as $name) {
    putenv($name);
    unset($_ENV[$name], $_SERVER[$name]);
}
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();

/* ----------------------------------------------------------------- the bell */

// A person's alert notifications in one organization (spec 022): a page and more, the
// unread count, and marking them read by id, up to one shown, or by alert. Asha's in
// Acme are every kind a notification can be; she has one in Harbour, Vik has his own in
// Acme, and Cara, a super administrator who belongs to none, has one too. Undone afterwards.
$app = $boot();
$bellSetup = <<<'SQL'
    insert into public.automation_alerts (uuid, organization_id, episode, kind, severity, activated_at, cleared_at, created_at, updated_at) values
      ('00000000-0000-4000-8000-0000000e0001', (select id from public.organizations where slug = 'acme-manufacturing'), 3, 'device_offline', 'critical', '2026-01-10 08:00:00', null, '2026-01-10 08:00:00', '2026-01-10 08:00:00'),
      ('00000000-0000-4000-8000-0000000e0002', (select id from public.organizations where slug = 'acme-manufacturing'), 1, 'device_offline', 'warning', '2026-01-10 08:00:00', '2026-01-10 09:00:00', '2026-01-10 08:00:00', '2026-01-10 09:00:00'),
      ('00000000-0000-4000-8000-0000000e0003', (select id from public.organizations where slug = 'harbour-shop'), 1, 'gateway_offline', 'warning', '2026-01-10 08:00:00', null, '2026-01-10 08:00:00', '2026-01-10 08:00:00');
    insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
      select ('00000000-0000-4000-8000-0000000e10' || lpad(n::text, 2, '0'))::uuid, 'alert', 'App\Domain\Shared\Models\User', (select id from public.users where email = 'admin@example.test'),
          (jsonb_build_object('v', 1, 'source', 'workflow', 'organization_uuid', (select uuid::text from public.organizations where slug = 'acme-manufacturing'),
              'transition', case when n % 2 = 0 then 'activated' else 'cleared' end, 'occurred_at', '2026-01-10T08:' || lpad(n::text, 2, '0') || ':00Z')
            || case n % 6
              when 0 then jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0001', 'episode', 3, 'workflow_uuid', '00000000-0000-4000-8000-0000000e0101',
                  'workflow_name', 'Pump pressure', 'device_uuid', '00000000-0000-4000-8000-0000000e0201', 'device_name', 'Pump ' || n)
              when 1 then jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0002', 'episode', '1', 'kind', 'device_offline',
                  'subject', jsonb_build_object('type', 'device', 'uuid', '00000000-0000-4000-8000-0000000e0201', 'name', 'Pump ' || n), 'workflow_uuid', null)
              when 2 then jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0002', 'episode', 1, 'kind', 'gateway_offline',
                  'subject', jsonb_build_object('type', 'gateway', 'uuid', '00000000-0000-4000-8000-0000000e0202', 'name', 'Yard gateway'))
              when 3 then jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0001', 'episode', 3, 'kind', 'connection_lost',
                  'subject', jsonb_build_object('type', 'connection', 'uuid', '00000000-0000-4000-8000-0000000e0203', 'name', 'Broker'))
              when 4 then jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0999', 'episode', 2, 'kind', case when n = 4 then 'override_unreleased' else 'mystery' end,
                  'subject', jsonb_build_object('type', 'adapter', 'uuid', '00000000-0000-4000-8000-0000000e0204', 'name', 'Weather feed'))
              else jsonb_build_object('alert_uuid', '00000000-0000-4000-8000-0000000e0001', 'episode', 2, 'workflow_uuid', '00000000-0000-4000-8000-0000000e0101',
                  'workflow_name', 'Pump pressure', 'device_uuid', '00000000-0000-4000-8000-0000000e0201', 'device_name', null)
            end),
          case when n % 4 = 0 then '2026-01-09 10:00:00'::timestamp end,
          '2026-01-10 08:00:00'::timestamp + n * interval '1 minute', '2026-01-10 08:00:00'::timestamp + n * interval '1 minute'
        from generate_series(1, 23) as n;
    insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
      select id::uuid, 'alert', 'App\Domain\Shared\Models\User', (select id from public.users where email = who),
          jsonb_build_object('v', 1, 'source', 'workflow', 'organization_uuid', (select uuid::text from public.organizations where slug = organization),
            'alert_uuid', alert, 'episode', 1, 'transition', 'activated', 'occurred_at', '2026-01-10T09:00:00Z', 'workflow_uuid', '00000000-0000-4000-8000-0000000e0101', 'workflow_name', 'Pump pressure'),
          null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
        from (values ('00000000-0000-4000-8000-0000000e2001', 'admin@example.test', 'harbour-shop', '00000000-0000-4000-8000-0000000e0003'),
          ('00000000-0000-4000-8000-0000000e3001', 'viewer@example.test', 'acme-manufacturing', '00000000-0000-4000-8000-0000000e0001'),
          ('00000000-0000-4000-8000-0000000e3002', 'viewer@example.test', 'acme-manufacturing', '00000000-0000-4000-8000-0000000e0002'),
          ('00000000-0000-4000-8000-0000000e4001', 'chief@example.test', 'acme-manufacturing', '00000000-0000-4000-8000-0000000e0001')) as given (id, who, organization, alert);
    insert into public.notifications (id, type, notifiable_type, notifiable_id, data, read_at, created_at, updated_at)
      select '00000000-0000-4000-8000-0000000e5001', 'other', 'App\Domain\Shared\Models\User', id, jsonb_build_object('organization_uuid', (select uuid::text from public.organizations where slug = 'acme-manufacturing'), 'transition', 'activated'),
          null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
        from public.users where email = 'admin@example.test'
    SQL;
DB::unprepared($bellSetup);
$examples['bell.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $bellSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$bellPath = static fn (Organization $organization, string $more = ''): string => "/api/v1/organizations/{$organization->uuid}/alert-notifications{$more}";

$guest = $browser();
$guest->send('bell.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
foreach (['index' => ['GET', ''], 'summary' => ['GET', '/summary'], 'read' => ['POST', '/read']] as $case => [$method, $more]) {
    $expect($guest->send("bell.{$case}.guest", $method, $bellPath($acme, $more), $method === 'POST' ? [] : null), 401, "the bell's {$case} for a guest");
}
$nora = $browser();
$nora->signIn('bell.login.nobody', $nobody->email);
$expect($nora->send('bell.index.nobody', 'GET', $bellPath($acme)), 403, 'the bell of an organization she is not in');

$asha = $browser();
$asha->signIn('bell.login.admin', $admin->email);
$expect($asha->send('bell.index.admin', 'GET', $bellPath($acme)), 200, 'her bell');
$expect($asha->send('bell.index.page', 'GET', $bellPath($acme, '?page=2&kind=all')), 200, 'her bell, the second page');
$expect($asha->send('bell.index.beyond', 'GET', $bellPath($acme, '?page=3')), 200, 'past her last page');
foreach (['zero' => '?page=0', 'text' => '?page=first', 'list' => '?page[]=2'] as $case => $query) {
    $expect($asha->send("bell.index.check.{$case}", 'GET', $bellPath($acme, $query)), 422, "a page of {$case}");
}
$expect($asha->send('bell.index.harbour', 'GET', $bellPath($harbour)), 200, 'her bell in Harbour');
$expect($asha->send('bell.summary.admin', 'GET', $bellPath($acme, '/summary')), 200, 'what her bell polls');
$someIds = static fn (int ...$n): array => array_map(static fn (int $one): string => '00000000-0000-4000-8000-0000000e10'.str_pad((string) $one, 2, '0', STR_PAD_LEFT), $n);
foreach (['empty' => [], 'two' => ['ids' => $someIds(1), 'up_to' => $someIds(2)[0]], 'all' => ['ids' => $someIds(1), 'up_to' => $someIds(2)[0], 'alert_uuid' => 'x'],
    'none' => ['ids' => []], 'text' => ['ids' => 'all', 'up_to' => 12], 'rows' => ['ids' => [$someIds(1)[0], 'first', $someIds(1)[0], 7, null]],
    'numbers' => ['ids' => ['10', '1e1', '010']], 'many' => ['ids' => array_map(static fn (int $n): string => sprintf('00000000-0000-4000-8000-%012d', $n), range(1, 101))],
    'up-to' => ['up_to' => 'newest'], 'alert' => ['alert_uuid' => ['00000000-0000-4000-8000-0000000e0001']], 'blank' => ['up_to' => '  ', 'alert_uuid' => '']] as $case => $body) {
    $expect($asha->send("bell.read.check.{$case}", 'POST', $bellPath($acme, '/read'), $body), 422, "marking read with {$case}");
}
// Hers unread and read, Vik's, her Harbour one, and one that is not an alert: only hers in Acme change.
$expect($asha->send('bell.read.ids', 'POST', $bellPath($acme, '/read'), ['ids' => [...$someIds(1, 4), '00000000-0000-4000-8000-0000000e3001', '00000000-0000-4000-8000-0000000e2001',
    '00000000-0000-4000-8000-0000000e5001', strtoupper($someIds(3)[0])]]), 200, 'marking some read');
$expect($asha->send('bell.read.alert', 'POST', $bellPath($acme, '/read'), ['alert_uuid' => '00000000-0000-4000-8000-0000000e0002']), 200, 'marking an alert read');
$expect($asha->send('bell.read.up-to', 'POST', $bellPath($acme, '/read'), ['up_to' => $someIds(17)[0]]), 200, 'marking read up to one shown');
$expect($asha->send('bell.index.after', 'GET', $bellPath($acme)), 200, 'her bell after');
// What she marked read just now carries the time she did.
$examples['bell.index.after']['moments'] = array_map(static fn (int $i): string => "data.{$i}.read_at", [4, 6, 8, 9, 10, 12, 13, 14, 16, 17, 18]);

$vik = $browser();
$vik->signIn('bell.login.viewer', $viewer->email);
$expect($vik->send('bell.summary.viewer', 'GET', $bellPath($acme, '/summary')), 200, 'what his bell polls');
$expect($vik->send('bell.read.viewer', 'POST', $bellPath($acme, '/read'), ['alert_uuid' => '00000000-0000-4000-8000-0000000e0002']), 200, 'his marked read by alert');

$cara = $browser();
$expect($cara->signIn('bell.login.chief', $chief->email), 202, 'a super administrator signs in');
// The notifications section used this step's code a moment ago: the next step's is newer.
$expect($cara->send('bell.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->oathTotp($chiefSecret, $authenticator->getTimestamp() + 1)]), 200, 'her second step');
$expect($cara->send('bell.index.super', 'GET', $bellPath($acme)), 200, 'the bell of an organization she only browses');
$expect($cara->send('bell.summary.super', 'GET', $bellPath($acme, '/summary')), 200, 'what that bell polls');
$expect($cara->send('bell.read.super', 'POST', $bellPath($acme, '/read'), ['up_to' => 'ffffffff-ffff-4fff-8fff-ffffffffffff']), 200, 'marking that bell read');

$bellEffects = <<<'SQL'
    select json_build_object(
        'notifications', (select json_agg(json_build_object('id', right(n.id::text, 4), 'user', u.email, 'read', n.read_at is not null,
            'kept', n.read_at = '2026-01-09 10:00:00', 'touched', n.updated_at > '2026-01-11') order by n.id)
            from public.notifications n join public.users u on u.id = n.notifiable_id where n.id::text like '00000000-0000-4000-8000-0000000e%')
    )::text as effects
    SQL;
$examples['bell.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $bellEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($bellEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

DB::statement("delete from public.notifications where id::text like '00000000-0000-4000-8000-0000000e%'");
DB::statement("delete from public.automation_alerts where uuid::text like '00000000-0000-4000-8000-0000000e%'");
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey(), $chief->getKey()])->delete();

/* --------------------------------------------------------------- the alerts */

// An organization's alerts (spec 018, 022, 037): the inbox with each filter and by source,
// one alert with what its automation watches, acknowledging one and many, assigning,
// comments, and an alert's notifications with a retry. Three automations in Acme, every
// kind of connectivity alert, and one alert in Harbour. Undone afterwards.
// Acknowledging writes integration events, which count on in each organization's stream.
$alertStreams = DB::table('integration_streams')->pluck('sequence', 'organization_id')->all();
$app = $boot();
$alertApiSetup = <<<'SQL'
    insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
      select '00000000-0000-4000-8000-0000000a0c01', c.device_id, c.device_profile_artifact_id, 99, 'recorded',
          jsonb_build_object('profile_canonical_json', '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000a0p01","key":"pressure","label":"Pressure"},{"uuid":"00000000-0000-4000-8000-0000000a0p02","key":"flow"}]}'),
          '2026-01-10 08:00:00+00'
        from public.device_configurations c join public.devices d on d.id = c.device_id where d.name = 'Pump 01' limit 1;
    insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash)
      select ('00000000-0000-4000-8000-0000000a0f0' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'),
          (array['Pump pressure', 'Two readings', 'Yard fence'])[n], '{}', '{}', 'recorded'
        from generate_series(1, 3) as n;
    insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, created_at, definition, stopped_reason)
      select ('00000000-0000-4000-8000-0000000a0d0' || n)::uuid, (select id from public.automation_workflows where uuid = ('00000000-0000-4000-8000-0000000a0f0' || n)::uuid),
          1, 1, 'runtime', 'applied', '2026-01-10 08:00:00+00',
          case n
            when 1 then json_build_object(
              'nodes', json_build_array(json_build_object('id', 'src', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'pump')),
                json_build_object('id', 'cmp', 'type', 'compare.v1', 'config', json_build_object('operator', '>', 'value', '7.5')),
                json_build_object('id', 'sus', 'type', 'sustained.v1', 'config', json_build_object('seconds', '30')),
                json_build_object('id', 'alert', 'type', 'action.alert.v1', 'config', json_build_object()),
                json_build_object('type', 'note.v1')),
              'edges', json_build_array(json_build_object('source', 'src', 'target', 'cmp'), json_build_object('source', 'cmp', 'target', 'sus'),
                json_build_object('source', 'sus', 'target', 'alert'), json_build_object('source', 'alert', 'target', 'src')),
              'bindings', json_build_array(json_build_object('role', 'pump', 'device_uuid', (select uuid::text from public.devices where name = 'Pump 01'),
                'parameter_uuid', '00000000-0000-4000-8000-0000000a0p01', 'configuration_uuid', '00000000-0000-4000-8000-0000000a0c01', 'unit', 'bar')))
            when 2 then json_build_object(
              'nodes', json_build_array(json_build_object('id', 'a', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'first')),
                json_build_object('id', 'b', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'second')),
                json_build_object('id', 'avg', 'type', 'window.v1', 'config', json_build_object('aggregate', 'avg', 'duration_seconds', 300)),
                json_build_object('id', 'hy', 'type', 'hysteresis.v1', 'config', json_build_object('activate_above', 80, 'clear_below', '70.5')),
                json_build_object('id', 'alert-a', 'type', 'action.alert.v1'), json_build_object('id', 'alert-b', 'type', 'action.alert.v1')),
              'edges', json_build_array(json_build_object('source', 'a', 'target', 'avg'), json_build_object('source', 'b', 'target', 'avg'),
                json_build_object('source', 'avg', 'target', 'hy'), json_build_object('source', 'hy', 'target', 'alert-b'), json_build_object('source', 'a', 'target', 'alert-a')),
              'bindings', json_build_array(json_build_object('role', 'first', 'device_uuid', (select uuid::text from public.devices where name = 'Pump 02'),
                  'parameter_uuid', '00000000-0000-4000-8000-0000000a0p03', 'configuration_uuid', '00000000-0000-4000-8000-0000000a0c01', 'unit', ''),
                json_build_object('role', 'second', 'device_uuid', (select uuid::text from public.devices where name = 'Meter 03'), 'parameter_uuid', '00000000-0000-4000-8000-0000000a0p04',
                  'configuration_uuid', (select applied_configuration_uuid::text from public.devices where name = 'Meter 03'))))
            else json_build_object('binding', json_build_object('device_uuid', (select uuid::text from public.devices where name = 'Meter 04')))
          end,
          case when n = 3 then 'device_moved' end
        from generate_series(1, 3) as n;
    insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, expires_at)
      values ('recorded-act-1', (select id from public.organizations where slug = 'acme-manufacturing'),
        (select id from public.automation_deployments where uuid = '00000000-0000-4000-8000-0000000a0d02'), 'alert-b', 'alert', 'accepted', '{}', '2026-01-11 08:00:00+00');
    insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, kind, severity, activated_at, cleared_at,
        activation_transition_id, acknowledged_by, acknowledged_at, assigned_to, assigned_at, subject_device_id, subject_gateway_id, subject_adapter_id, cause,
        offline_since, last_seen_at, last_observed_at, suppressed_at, threshold_seconds, grace_seconds, reporting_interval_seconds, poll_interval_seconds,
        threshold_automatic, stopped_reason, held, held_count, created_at, updated_at)
      select ('00000000-0000-4000-8000-0000000a00' || lpad(n::text, 2, '0'))::uuid,
          (select id from public.organizations where slug = case when n = 9 then 'harbour-shop' else 'acme-manufacturing' end),
          case when n in (1, 2, 11, 12) then (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a0f01')
               when n = 3 then (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a0f02')
               when n = 4 then (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a0f03') end,
          case when n in (1, 2, 11, 12) then (select id from public.automation_deployments where uuid = '00000000-0000-4000-8000-0000000a0d01')
               when n = 3 then (select id from public.automation_deployments where uuid = '00000000-0000-4000-8000-0000000a0d02')
               when n = 4 then (select id from public.automation_deployments where uuid = '00000000-0000-4000-8000-0000000a0d03') end,
          n,
          case when n in (1, 2, 3, 4, 11, 12) then 'workflow' when n in (5, 9, 10) then 'device_offline' when n = 6 then 'gateway_offline' when n = 7 then 'connection_lost' else 'override_unreleased' end,
          case when n % 3 = 0 then 'critical' else 'warning' end,
          '2026-01-10 08:00:00+00'::timestamptz + n * interval '1 minute' + interval '0.25 second' * (n % 2),
          case when n in (2, 7, 12) then '2026-01-10 09:00:00+00'::timestamptz end,
          case when n = 3 then 'recorded-act-1' end,
          case when n = 2 then (select id from public.users where email = 'admin@example.test') end,
          case when n = 2 then '2026-01-10 08:30:00+00'::timestamptz end,
          case when n = 2 then (select id from public.users where email = 'viewer@example.test') end,
          case when n = 2 then '2026-01-10 08:31:00+00'::timestamptz end,
          case when n in (5, 10) then (select id from public.devices where name = 'Pump 01') when n = 8 then (select id from public.devices where name = 'Meter 04') end,
          case when n = 6 then (select id from public.sparkplug_gateways where name = 'Line gateway') end,
          case when n = 7 then (select id from public.device_adapters where name = 'Building server') end,
          case when n in (5, 6, 10) then 'no_data' end,
          case when n in (5, 6) then '2026-01-10 07:55:00+00'::timestamptz end,
          case when n = 5 then '2026-01-10 07:54:30.5+00'::timestamptz end,
          case when n = 6 then '2026-01-10 07:59:00+00'::timestamptz end,
          case when n in (4, 10) then '2026-01-10 08:00:00+00'::timestamptz end,
          case when n in (5, 6) then 300 end, case when n = 5 then 60 end, case when n = 5 then 120 end, case when n = 7 then 30 end,
          case when n = 5 then true when n = 6 then false end,
          case when n = 10 then 'device_moved' end,
          n = 8, case when n = 8 then 2 else 0 end,
          '2026-01-10 08:00:00+00', '2026-01-10 08:00:00+00'
        from generate_series(1, 12) as n;
    insert into public.automation_alert_devices (automation_alert_id, device_id)
      select a.id, d.id from public.automation_alerts a join public.devices d on d.name = any(case a.uuid::text
          when '00000000-0000-4000-8000-0000000a0003' then array['Pump 02', 'Meter 03']
          when '00000000-0000-4000-8000-0000000a0005' then array['Pump 01']
          when '00000000-0000-4000-8000-0000000a0006' then array['Pump 01', 'Pump 02']
          when '00000000-0000-4000-8000-0000000a0011' then array['Fan 06']
          else array[]::text[] end)
        where a.uuid::text like '00000000-0000-4000-8000-0000000a00%';
    insert into public.automation_alert_comments (uuid, automation_alert_id, created_by, body, created_at)
      select ('00000000-0000-4000-8000-0000000a0e0' || n)::uuid, (select id from public.automation_alerts where uuid = '00000000-0000-4000-8000-0000000a0001'),
          (select id from public.users where email = case when n = 1 then 'admin@example.test' else 'viewer@example.test' end),
          case when n = 1 then 'Looking at the pump now.' else 'It was the inlet valve.' end, '2026-01-10 08:10:00+00'::timestamptz + n * interval '1 minute' + interval '0.5 second' * (n - 1)
        from generate_series(1, 2) as n;
    insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, channel, status, attempts, diagnostic, sent_at, retry_generation, cycle_attempts,
        devices_total, devices_reached, created_at, updated_at)
      select ('00000000-0000-4000-8000-0000000a0b0' || n)::uuid, (select id from public.automation_alerts where uuid = '00000000-0000-4000-8000-0000000a0001'),
          (select id from public.users where email = (array['admin@example.test', 'viewer@example.test', 'viewer@example.test', 'twostep@example.test'])[n]),
          'activated', (array['email', 'push', 'email', 'email'])[n], (array['failed', 'sent', 'failed', 'pending'])[n], (array[3, 1, 2, 0])[n],
          (array['Mailbox unavailable', null, 'Mailbox full', null])[n], case when n = 2 then '2026-01-10 08:02:00.123+00'::timestamptz end,
          (array[0, 0, 1, 0])[n], (array[3, 1, 2, 0])[n], case when n = 2 then 2 end, case when n = 2 then 1 end, '2026-01-10 08:01:00+00', '2026-01-10 08:01:00+00'
        from generate_series(1, 4) as n;
    insert into public.automation_alert_delivery_attempts (automation_alert_delivery_id, attempt, status, created_at, device_label, response_status)
      select (select id from public.automation_alert_deliveries where uuid = ('00000000-0000-4000-8000-0000000a0b0' || d)::uuid), a, s, '2026-01-10 08:01:00+00'::timestamptz + a * interval '1 minute', l, r
        from (values (1, 1, 'failed', null, null), (1, 2, 'failed', null, null), (2, 1, 'sent', 'Phone', 201), (2, 1, 'failed', 'Old tablet', 410)) as attempts (d, a, s, l, r)
    SQL;
DB::unprepared($alertApiSetup);
$examples['alerts.api.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $alertApiSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$alertsPath = static fn (Organization $organization, string $more = ''): string => "/api/v1/organizations/{$organization->uuid}/alerts{$more}";
$alertUuid = static fn (int $n): string => '00000000-0000-4000-8000-0000000a00'.str_pad((string) $n, 2, '0', STR_PAD_LEFT);
$deviceUuid = static fn (string $name): string => (string) DB::table('devices')->where('name', $name)->value('uuid');
$packaging = (string) DB::table('entities')->where('name', 'Packaging hall')->value('uuid');

$guest = $browser();
$guest->send('alerts.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('alerts.index.guest', 'GET', $alertsPath($acme)), 401, 'the alerts for a guest');
$nora = $browser();
$nora->signIn('alerts.login.nobody', $nobody->email);
$expect($nora->send('alerts.index.nobody', 'GET', $alertsPath($acme)), 403, 'the alerts of an organization she is not in');

$vik = $browser();
$vik->signIn('alerts.login.viewer', $viewer->email);
$expect($vik->send('alerts.index.viewer', 'GET', $alertsPath($acme, '?per_page=5')), 200, 'the alerts he may see');
$expect($vik->send('alerts.show.viewer', 'GET', $alertsPath($acme, '/'.$alertUuid(2))), 200, 'an alert he may see');
$expect($vik->send('alerts.comments.viewer', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/comments')), 200, 'the comments he may read');
$expect($vik->send('alerts.acknowledge.viewer', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/acknowledge')), 403, 'acknowledging without the permission');
$expect($vik->send('alerts.deliveries.viewer', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/deliveries')), 403, 'the notifications without the permission');

$asha = $browser();
$asha->signIn('alerts.login.admin', $admin->email);
foreach (['all' => '', 'page' => '?per_page=3&page=2', 'far' => '?page=40', 'active' => '?condition=active', 'cleared' => '?condition=cleared&acknowledged=1',
    'unacknowledged' => '?acknowledged=0', 'device' => '?device='.$deviceUuid('Pump 01'), 'device.listed' => '?device='.$deviceUuid('Meter 03'),
    'device.bound' => '?device='.$deviceUuid('Pump 02'), 'entity' => '?entity_uuid='.$packaging, 'entity.unknown' => '?entity_uuid=00000000-0000-4000-8000-000000000000',
    'workflow' => '?workflow=00000000-0000-4000-8000-0000000a0f01', 'assignee' => '?assignee='.$viewer->getKey(),
    'kinds' => '?kind[]=device_offline&kind[]=gateway_offline', 'muted' => '?muted=1', 'unmuted' => '?muted=0',
    'sources' => '?group=source', 'sources.page' => '?group=source&per_page=2&page=2', 'sources.connectivity' => '?group=source&kind[]=device_offline&muted=1'] as $case => $query) {
    $expect($asha->send("alerts.index.{$case}", 'GET', $alertsPath($acme, $query)), 200, "the alerts, {$case}");
}
foreach (['condition' => '?condition=open', 'acknowledged' => '?acknowledged=yes', 'kind' => '?kind=workflow', 'kinds' => '?kind[]=workflow&kind[]=other',
    'per-page' => '?per_page=101', 'page' => '?page=0', 'device' => '?device=pump', 'assignee' => '?assignee=0', 'group' => '?group=workflow&muted=true'] as $case => $query) {
    $expect($asha->send("alerts.index.check.{$case}", 'GET', $alertsPath($acme, $query)), 422, "the alerts with {$case}");
}
$expect($asha->send('alerts.index.harbour', 'GET', $alertsPath($harbour)), 200, 'the alerts in Harbour');
foreach ([1, 2, 3, 4, 5, 6, 7, 8, 10] as $n) {
    $expect($asha->send("alerts.show.{$n}", 'GET', $alertsPath($acme, '/'.$alertUuid($n))), 200, "alert {$n}");
}
$expect($asha->send('alerts.show.elsewhere', 'GET', $alertsPath($acme, '/'.$alertUuid(9))), 404, 'an alert of Harbour from Acme');
$expect($asha->send('alerts.show.unknown', 'GET', $alertsPath($acme, '/00000000-0000-4000-8000-0000000a0099')), 404, 'no alert');
$expect($asha->send('alerts.show.not-a-uuid', 'GET', $alertsPath($acme, '/first')), 404, 'no alert at all');

$expect($asha->send('alerts.comments.admin', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/comments')), 200, 'the comments');
$expect($asha->send('alerts.comments.far', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/comments?page=2')), 200, 'past the last page of comments');
$expect($asha->send('alerts.comments.check', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/comments?page=none')), 422, 'comments of no page');
foreach (['empty' => [], 'text' => ['uuid' => 'mine', 'body' => ['Hello']], 'long' => ['uuid' => '00000000-0000-4000-8000-0000000a0e09', 'body' => str_repeat('a', 5001)]] as $case => $body) {
    $expect($asha->send("alerts.comment.check.{$case}", 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/comments'), $body), 422, "a comment with {$case}");
}
$expect($asha->send('alerts.comment.new', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/comments'), ['uuid' => '00000000-0000-4000-8000-0000000a0e03', 'body' => '  Valve replaced.  ']), 201, 'her comment');
$expect($asha->send('alerts.comment.again', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/comments'), ['uuid' => '00000000-0000-4000-8000-0000000a0e03', 'body' => 'Valve replaced.']), 201, 'her comment again');
$expect($asha->send('alerts.comment.changed', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/comments'), ['uuid' => '00000000-0000-4000-8000-0000000a0e03', 'body' => 'Valve cleaned.']), 409, 'another comment by the same identity');
$expect($asha->send('alerts.comment.theirs', 'POST', $alertsPath($acme, '/'.$alertUuid(2).'/comments'), ['uuid' => '00000000-0000-4000-8000-0000000a0e02', 'body' => 'It was the inlet valve.']), 409, 'his comment on another alert');

$expect($asha->send('alerts.deliveries.admin', 'GET', $alertsPath($acme, '/'.$alertUuid(1).'/deliveries')), 200, 'the notifications of an alert');
$expect($asha->send('alerts.deliveries.none', 'GET', $alertsPath($acme, '/'.$alertUuid(5).'/deliveries')), 200, 'an alert that sent nothing');
$retry = static fn (string $delivery): string => '/'.$alertUuid(1).'/deliveries/'.$delivery.'/retry';
foreach (['empty' => [], 'negative' => ['retry_generation' => -1], 'text' => ['retry_generation' => 'first']] as $case => $body) {
    $expect($asha->send("alerts.retry.check.{$case}", 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b01')), $body), 422, "a retry with {$case}");
}
$expect($asha->send('alerts.retry.failed', 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b01')), ['retry_generation' => 0]), 202, 'retrying a failed email');
$expect($asha->send('alerts.retry.again', 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b01')), ['retry_generation' => 0]), 409, 'retrying it again');
$expect($asha->send('alerts.retry.stale', 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b03')), ['retry_generation' => '0']), 409, 'retrying from a stale page');
$expect($asha->send('alerts.retry.sent', 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b02')), ['retry_generation' => 0]), 409, 'retrying a sent push');
$expect($asha->send('alerts.retry.unknown', 'POST', $alertsPath($acme, $retry('00000000-0000-4000-8000-0000000a0b09')), ['retry_generation' => 0]), 404, 'retrying no notification');
$expect($asha->send('alerts.retry.not-a-uuid', 'POST', $alertsPath($acme, $retry('first')), ['retry_generation' => 0]), 404, 'retrying no notification at all');

foreach (['missing' => [], 'text' => ['user_id' => 'vik'], 'stranger' => ['user_id' => $nobody->getKey()]] as $case => $body) {
    $expect($asha->send("alerts.assign.check.{$case}", 'PUT', $alertsPath($acme, '/'.$alertUuid(1).'/assignee'), $body), 422, "assigning {$case}");
}
$expect($asha->send('alerts.assign.viewer', 'PUT', $alertsPath($acme, '/'.$alertUuid(1).'/assignee'), ['user_id' => $viewer->getKey()]), 200, 'assigning Vik');
$examples['alerts.assign.viewer']['moments'] = ['data.assigned_at'];
$expect($asha->send('alerts.assign.nobody', 'PUT', $alertsPath($acme, '/'.$alertUuid(2).'/assignee'), ['user_id' => null]), 200, 'assigning nobody');
$expect($asha->send('alerts.assign.again', 'PUT', $alertsPath($acme, '/'.$alertUuid(2).'/assignee'), ['user_id' => null]), 200, 'assigning nobody again');

$expect($asha->send('alerts.acknowledge.one', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/acknowledge')), 200, 'acknowledging an automation alert');
$examples['alerts.acknowledge.one']['moments'] = ['data.acknowledged_at', 'data.assigned_at'];
$expect($asha->send('alerts.acknowledge.again', 'POST', $alertsPath($acme, '/'.$alertUuid(1).'/acknowledge')), 200, 'acknowledging it again');
$examples['alerts.acknowledge.again']['moments'] = ['data.acknowledged_at', 'data.assigned_at'];
$expect($asha->send('alerts.acknowledge.offline', 'POST', $alertsPath($acme, '/'.$alertUuid(5).'/acknowledge')), 200, 'acknowledging a connectivity alert');
$examples['alerts.acknowledge.offline']['moments'] = ['data.acknowledged_at'];
$expect($asha->send('alerts.acknowledge.elsewhere', 'POST', $alertsPath($acme, '/'.$alertUuid(9).'/acknowledge')), 404, 'acknowledging an alert of Harbour');

$many = $alertsPath($acme, '/acknowledge');
foreach (['empty' => [], 'both' => ['alert_uuids' => [$alertUuid(3)], 'workflow_uuid' => '00000000-0000-4000-8000-0000000a0f02', 'condition' => 'active'],
    'no-device' => ['workflow_uuid' => '00000000-0000-4000-8000-0000000a0f02'], 'rows' => ['alert_uuids' => [$alertUuid(3), $alertUuid(3), 'x']],
    'none' => ['alert_uuids' => []], 'text' => ['workflow_uuid' => 'flow', 'device_uuid' => 7, 'condition' => 'gone', 'assignee' => 'me']] as $case => $body) {
    $expect($asha->send("alerts.acknowledge-many.check.{$case}", 'POST', $many, $body), 422, "acknowledging many with {$case}");
}
$expect($asha->send('alerts.acknowledge-many.elsewhere', 'POST', $many, ['alert_uuids' => [$alertUuid(3), $alertUuid(9)]]), 404, 'acknowledging one of Harbour with one of Acme');
$expect($asha->send('alerts.acknowledge-many.listed', 'POST', $many, ['alert_uuids' => [$alertUuid(3), $alertUuid(6), $alertUuid(2)]]), 200, 'acknowledging listed alerts');
$expect($asha->send('alerts.acknowledge-many.source', 'POST', $many, ['workflow_uuid' => '00000000-0000-4000-8000-0000000a0f01', 'device_uuid' => $deviceUuid('Pump 01'), 'condition' => 'cleared']), 200, 'acknowledging a source');
$expect($asha->send('alerts.acknowledge-many.listed-source', 'POST', $many, ['workflow_uuid' => '00000000-0000-4000-8000-0000000a0f01', 'device_uuid' => $deviceUuid('Fan 06')]), 200, 'acknowledging a source by a listed device');
$expect($asha->send('alerts.index.after', 'GET', $alertsPath($acme, '?per_page=12')), 200, 'the alerts after');
// The times this run acknowledged or assigned an alert are the times it ran; the set-up ones are fixed.
$examples['alerts.index.after']['moments'] = [];
foreach ($examples['alerts.index.after']['response']['body']->data as $i => $alert) {
    foreach (['acknowledged_at', 'assigned_at'] as $key) {
        if ($alert->{$key} !== null && $alert->{$key} > '2026-01-12') {
            $examples['alerts.index.after']['moments'][] = "data.{$i}.{$key}";
        }
    }
}

$alertApiEffects = <<<'SQL'
    select json_build_object(
        'alerts', (select json_agg(json_build_object('alert', right(a.uuid::text, 2), 'acknowledged_by', ack.email, 'acknowledged', a.acknowledged_at is not null,
            'assigned_to', asg.email, 'assigned', a.assigned_at is not null, 'touched', a.updated_at > '2026-01-11') order by a.uuid)
            from public.automation_alerts a left join public.users ack on ack.id = a.acknowledged_by left join public.users asg on asg.id = a.assigned_to
            where a.uuid::text like '00000000-0000-4000-8000-0000000a00%'),
        'comments', (select json_agg(json_build_object('comment', right(c.uuid::text, 2), 'alert', right(a.uuid::text, 2), 'by', u.email, 'body', c.body) order by c.uuid)
            from public.automation_alert_comments c join public.automation_alerts a on a.id = c.automation_alert_id join public.users u on u.id = c.created_by
            where a.uuid::text like '00000000-0000-4000-8000-0000000a00%'),
        'deliveries', (select json_agg(json_build_object('delivery', right(d.uuid::text, 2), 'status', d.status, 'diagnostic', d.diagnostic, 'retry_generation', d.retry_generation,
            'cycle_attempts', d.cycle_attempts, 'touched', d.updated_at > '2026-01-11') order by d.uuid)
            from public.automation_alert_deliveries d where d.uuid::text like '00000000-0000-4000-8000-0000000a0b%'),
        'activity', (select json_agg(json_build_object('action', l.event, 'by', u.email, 'alert', right(l.subject_uuid::text, 2), 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id where l.subject_uuid::text like '00000000-0000-4000-8000-0000000a00%'),
        'events', (select json_agg(json_build_object('type', e.type, 'alert', right(e.resource_uuid::text, 2), 'device', e.device_uuid,
            'snapshot', (e.snapshot::jsonb - 'acknowledged_at')) order by e.sequence)
            from public.integration_events e where e.resource_uuid::text like '00000000-0000-4000-8000-0000000a00%')
    )::text as effects
    SQL;
$examples['alerts.api.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $alertApiEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($alertApiEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

$alertIds = DB::table('automation_alerts')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a00%'")->pluck('id');
DB::table('integration_events')->whereRaw("resource_uuid::text like '00000000-0000-4000-8000-0000000a00%'")->delete();
DB::table('integration_streams')->whereNotIn('organization_id', array_keys($alertStreams))->delete();
foreach ($alertStreams as $organization => $sequence) {
    DB::table('integration_streams')->where('organization_id', $organization)->update(['sequence' => $sequence]);
}
DB::table('activity_log')->whereRaw("subject_uuid::text like '00000000-0000-4000-8000-0000000a00%'")->delete();
DB::table('automation_alert_delivery_attempts')->whereIn('automation_alert_delivery_id', DB::table('automation_alert_deliveries')->whereIn('automation_alert_id', $alertIds)->select('id'))->delete();
DB::table('automation_alert_deliveries')->whereIn('automation_alert_id', $alertIds)->delete();
DB::table('automation_alert_comments')->whereIn('automation_alert_id', $alertIds)->delete();
DB::table('automation_alert_devices')->whereIn('automation_alert_id', $alertIds)->delete();
DB::table('automation_alerts')->whereIn('id', $alertIds)->delete();
DB::table('automation_actions')->where('id', 'recorded-act-1')->delete();
DB::table('automation_deployments')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a0d%'")->delete();
DB::table('automation_workflows')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a0f%'")->delete();
DB::table('device_configurations')->where('uuid', '00000000-0000-4000-8000-0000000a0c01')->delete();
DB::table('jobs')->where('payload', 'like', '%00000000-0000-4000-8000-0000000a0b%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();

/* ------------------------------------------------------------ the automations */

// An organization's automations (spec 008, 011, 031, 040), Part 10a: the settings that
// turn them on and stop them, one automation as its editor reads it, its canvas layout,
// what its deployments asked for, one deployment, and the runtime's health. A running
// automation bound to a device that moved away, an archived one, one that moved to
// another organization, a geofence workflow and one of Harbour's. Undone afterwards.
$settingsBefore = DB::table('automation_settings')->get()->map(fn ($row) => (array) $row)->all();
$app = $boot();
$workflowSetup = <<<'SQL'
    insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
        layout, layout_revision, archived_at, archived_by)
      select ('00000000-0000-4000-8000-0000000a1f0' || n)::uuid,
          (select id from public.organizations where slug = case when n = 5 then 'harbour-shop' else 'acme-manufacturing' end),
          (array['Pump watch', 'Retired watch', 'Yard geofence', 'Moved watch', 'Harbour watch'])[n],
          case n when 1 then 3 else 1 end,
          replace(replace(case n
            when 3 then '{"schema_version":"automation-workflow.v1","uuid":"00000000-0000-4000-8000-0000000a1f03","version_uuid":"00000000-0000-4000-8000-0000000a1f13","nodes":[{"id":"loc","type":"location.source.v1","config":{"binding":{"device_uuid":"{pump}"}}},{"id":"fence","type":"geofence.v1","config":{}},{"id":"alert","type":"action.alert.v1","config":[]},{"id":"done","type":"sink.v1","config":{"note":"é/1"}}],"edges":[{"source":"loc","target":"fence"}]}'
            else '{"schema_version":"automation-workflow.v2","uuid":"00000000-0000-4000-8000-0000000a1f0' || n || '","nodes":[{"id":"src","type":"source.parameter.v1","config":{"binding":"pump"}},{"id":"cmp","type":"compare.v1","config":{"operator":">","value":7.5,"big":1e2}},{"id":"alert","type":"action.alert.v1","config":{}}],"edges":[{"source":"src","target":"cmp"},{"source":"cmp","target":"alert"}],"bindings":[{"role":"pump","device_uuid":"{pump}","parameter_uuid":"00000000-0000-4000-8000-0000000a1e01","unit":"bar"},{"role":"old","device_uuid":"{old}"},{"role":"again","device_uuid":"{pump}"},{"role":"odd","device_uuid":7}]}'
          end, '{pump}', (select uuid::text from public.devices where code = 'pump-01' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))),
            '{old}', (select uuid::text from public.devices where code = 'old-07'))::json,
          '{}', 'recorded-hash-' || n, case n when 1 then 2 when 3 then 1 else 0 end,
          case n when 1 then 'applied' when 3 then 'failed' when 4 then 'suspended' else 'inactive' end,
          case when n = 1 then '{"positions":{"src":{"x":10.5,"y":-20}},"viewport":{"x":0,"y":0,"zoom":1}}'::json end,
          case n when 1 then 2 else 0 end,
          case when n in (2, 4) then '2026-01-12 09:30:00+00'::timestamptz end,
          case when n = 2 then (select id from public.users where email = 'viewer@example.test') end
        from generate_series(1, 5) as n;
    -- Fixed ids: the actions list names its deployment by id, and a sequence moves on after the recording.
    insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, status, stopped_reason, diagnostic, created_at, completed_at, commands_held)
      values
        (910001, '00000000-0000-4000-8000-0000000a1d01', (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f01'), 1, 1, 'active', 'succeeded', 'superseded', null,
          '2026-01-11 08:00:00+00', '2026-01-11 08:00:01.25+00', null),
        (910002, '00000000-0000-4000-8000-0000000a1d02', (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f01'), 2, 3, 'active', 'succeeded', null,
          'device_review_required: pump', '2026-01-11 09:00:00+00', '2026-01-11 09:00:02+00', '{"reason":"writes_off","since":"2026-01-11T09:00:00Z"}'),
        (910003, '00000000-0000-4000-8000-0000000a1d03', (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f02'), 1, 1, 'inactive', 'pending', null,
          'device_review_required: ghost', '2026-01-11 10:00:00.5+00', null, null),
        (910004, '00000000-0000-4000-8000-0000000a1d04', (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f03'), 1, 1, 'active', 'refused', null,
          'Refused by the runtime.', '2026-01-11 11:00:00+00', '2026-01-11 11:00:03+00', null),
        (910005, '00000000-0000-4000-8000-0000000a1d05', (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f05'), 1, 1, 'active', 'succeeded', null,
          null, '2026-01-11 12:00:00+00', null, null);
    update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a1d02', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a1d02'
      where uuid = '00000000-0000-4000-8000-0000000a1f01';
    update public.automation_workflows set pending_operation_uuid = '00000000-0000-4000-8000-0000000a1d03' where uuid = '00000000-0000-4000-8000-0000000a1f02';
    insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, command_uuid, diagnostic, expires_at, created_at, updated_at, dispatch_authorized_at)
      select 'recorded-wf-' || n, (select id from public.organizations where slug = case when n = 5 then 'harbour-shop' else 'acme-manufacturing' end),
          (select id from public.automation_deployments where uuid = case when n = 5 then '00000000-0000-4000-8000-0000000a1d05' when n = 1 then '00000000-0000-4000-8000-0000000a1d01'
            else '00000000-0000-4000-8000-0000000a1d02' end::uuid),
          case when n = 1 then 'alert' else 'stop' end, case when n = 1 then 'action.alert.v1' else 'action.command.v1' end,
          (array['succeeded', 'accepted', 'observed_at_target', 'accepted', 'succeeded'])[n],
          case when n <> 4 then ('{"value":' || n || ',"note":"a/b"}') else '{}' end::json,
          case when n = 3 then '00000000-0000-4000-8000-0000000a1c03'::uuid end,
          case when n = 3 then 'Seen at the target.' end,
          case when n = 2 then '2026-01-11 09:05:00.123+00' else '2026-01-11 10:00:00+00' end::timestamptz,
          '2026-01-11 09:00:00+00'::timestamptz + n * interval '1 minute', case when n <> 4 then '2026-01-11 09:30:00+00'::timestamptz end,
          case when n = 3 then '2026-01-11 09:03:30+00'::timestamptz end
        from generate_series(1, 5) as n;
    insert into public.device_moves (uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review, confirmed_at)
      select '00000000-0000-4000-8000-0000000a1b01', '00000000-0000-4000-8000-0000000a1b02', 'recorded', acme.id, harbour.id, acme.billing_account_id,
          (select id from public.users where email = 'admin@example.test'), 'devices', 'completed', '{}', '2026-01-12 09:30:00+00'
        from public.organizations acme, public.organizations harbour where acme.slug = 'acme-manufacturing' and harbour.slug = 'harbour-shop';
    insert into public.device_move_items (device_move_id, kind, source_item_id, uses_only_moving, action, omitted)
      select (select id from public.device_moves where uuid = '00000000-0000-4000-8000-0000000a1b01'), 'automation',
          (select id from public.automation_workflows where uuid = '00000000-0000-4000-8000-0000000a1f04'), true, 'move', '[]';
    update public.automation_workflows set archived_by_move_id = (select id from public.device_moves where uuid = '00000000-0000-4000-8000-0000000a1b01')
      where uuid = '00000000-0000-4000-8000-0000000a1f04';
    SQL;
DB::unprepared($workflowSetup);
$examples['automations.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$workflowsPath = static fn (Organization $organization, string $more = ''): string => "/api/v1/organizations/{$organization->uuid}/workflows{$more}";
$workflowUuid = static fn (int $n): string => '00000000-0000-4000-8000-0000000a1f0'.$n;
$runtimeHealth = ['status' => 200, 'body' => '{"organization_uuid":"'.$acme->uuid.'","consumer_healthy":true,"actions":"replaced","lag_seconds":1.5,"partitions":{}}'];

$guest = $browser();
$guest->send('automations.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('automations.show.guest', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1))), 401, 'an automation for a guest');
$nora = $browser();
$nora->signIn('automations.login.nobody', $nobody->email);
$expect($nora->send('automations.show.nobody', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1))), 403, 'an automation of an organization she is not in');

$vik = $browser();
$vik->signIn('automations.login.viewer', $viewer->email);
$expect($vik->send('automations.show.viewer', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1))), 200, 'an automation he may see');
$expect($vik->send('automations.actions.viewer', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1).'/actions')), 200, 'what it asked for');
$expect($vik->send('automations.settings.viewer', 'GET', $workflowsPath($acme, '/dag/settings')), 200, 'the settings he may read');
$expect($vik->send('automations.settings.update.viewer', 'PUT', $workflowsPath($acme, '/dag/settings'), ['revision' => 0, 'enabled' => true, 'stopped' => false]), 403, 'changing them without the permission');
$expect($vik->send('automations.layout.viewer', 'PUT', $workflowsPath($acme, '/'.$workflowUuid(1).'/layout'), ['layout_revision' => 2, 'layout' => ['positions' => []]]), 403, 'moving nodes without the permission');
$vik->runtime = $runtimeHealth;
$expect($vik->send('automations.health.viewer', 'GET', $workflowsPath($acme, '/dag/health')), 200, 'the health he may read');

$asha = $browser();
$asha->signIn('automations.login.admin', $admin->email);
foreach (['running' => 1, 'archived' => 2, 'geofence' => 3, 'moved' => 4] as $case => $n) {
    $expect($asha->send("automations.show.{$case}", 'GET', $workflowsPath($acme, '/'.$workflowUuid($n))), 200, "the {$case} automation");
}
$expect($asha->send('automations.show.elsewhere', 'GET', $workflowsPath($acme, '/'.$workflowUuid(5))), 404, "Harbour's automation");
$expect($asha->send('automations.show.unknown', 'GET', $workflowsPath($acme, '/00000000-0000-4000-8000-0000000a1f09')), 404, 'no automation');
$expect($asha->send('automations.show.not-a-uuid', 'GET', $workflowsPath($acme, '/watch')), 404, 'a path that names none');
$expect($asha->send('automations.actions.page', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1).'/actions?page=2')), 200, 'a page past the actions');
$expect($asha->send('automations.actions.none', 'GET', $workflowsPath($acme, '/'.$workflowUuid(2).'/actions')), 200, 'an automation that asked for nothing');
$expect($asha->send('automations.actions.elsewhere', 'GET', $workflowsPath($acme, '/'.$workflowUuid(5).'/actions')), 404, "Harbour's actions");
$expect($asha->send('automations.deployment.running', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1).'/deployments/00000000-0000-4000-8000-0000000a1d02')), 200, 'its running deployment');
$expect($asha->send('automations.deployment.first', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1).'/deployments/00000000-0000-4000-8000-0000000a1d01')), 200, 'its first deployment');
$expect($asha->send('automations.deployment.geofence', 'GET', $workflowsPath($acme, '/'.$workflowUuid(3).'/deployments/00000000-0000-4000-8000-0000000a1d04')), 200, "the geofence's deployment");
$expect($asha->send('automations.deployment.other', 'GET', $workflowsPath($acme, '/'.$workflowUuid(1).'/deployments/00000000-0000-4000-8000-0000000a1d03')), 404, "another automation's deployment");
$expect($asha->send('automations.deployment.elsewhere', 'GET', $workflowsPath($acme, '/'.$workflowUuid(5).'/deployments/00000000-0000-4000-8000-0000000a1d05')), 404, "Harbour's deployment");
$asha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$expect($asha->send('automations.health.down', 'GET', $workflowsPath($acme, '/dag/health')), 503, 'the health while the runtime is down');
$asha->runtime = $runtimeHealth;
$expect($asha->send('automations.health.admin', 'GET', $workflowsPath($acme, '/dag/health')), 200, 'the health with every count');

$settings = $workflowsPath($acme, '/dag/settings');
$expect($asha->send('automations.settings.admin', 'GET', $settings), 200, 'the settings');
$revision = (int) DB::table('automation_settings')->where('organization_id', $acme->getKey())->value('revision');
foreach (['empty' => [], 'text' => ['revision' => 'x', 'enabled' => 'yes', 'stopped' => 2], 'negative' => ['revision' => -1, 'enabled' => true, 'stopped' => false]] as $case => $body) {
    $expect($asha->send("automations.settings.check.{$case}", 'PUT', $settings, $body), 422, "changing the settings with {$case}");
}
$expect($asha->send('automations.settings.stale', 'PUT', $settings, ['revision' => $revision + 5, 'enabled' => true, 'stopped' => false]), 409, 'changing them from an old revision');
$expect($asha->send('automations.settings.on', 'PUT', $settings, ['revision' => $revision, 'enabled' => true, 'stopped' => false]), 200, 'turning automations on');
$expect($asha->send('automations.settings.text-revision', 'PUT', $settings, ['revision' => (string) ($revision + 1), 'enabled' => true, 'stopped' => false]), 409, 'a revision written as text');
$expect($asha->send('automations.settings.stop', 'PUT', $settings, ['revision' => $revision + 1, 'enabled' => '1', 'stopped' => 1]), 200, 'stopping every automation');

$layout = $workflowsPath($acme, '/'.$workflowUuid(1).'/layout');
foreach (['empty' => [], 'shape' => ['layout_revision' => 'two', 'layout' => ['positions' => ['src' => ['x' => 'left', 'y' => 200001, 'z' => 1]], 'extra' => true]],
    'viewport' => ['layout_revision' => 2, 'layout' => ['positions' => [], 'viewport' => ['x' => 1, 'zoom' => 9], 'labels' => ['src' => str_repeat('n', 81), 'cmp' => 4]]],
    'missing' => ['layout_revision' => 2, 'layout' => ['viewport' => ['x' => 'a', 'y' => 0, 'zoom' => 0.05]]]] as $case => $body) {
    $expect($asha->send("automations.layout.check.{$case}", 'PUT', $layout, $body), 422, "a layout with {$case}");
}
$expect($asha->send('automations.layout.stale', 'PUT', $layout, ['layout_revision' => 1, 'layout' => ['positions' => []]]), 409, 'a layout from an old revision');
$expect($asha->send('automations.layout.archived', 'PUT', $workflowsPath($acme, '/'.$workflowUuid(2).'/layout'), ['layout_revision' => 9, 'layout' => ['positions' => []]]), 409, 'a layout of an archived automation');
$expect($asha->send('automations.layout.elsewhere', 'PUT', $workflowsPath($acme, '/'.$workflowUuid(5).'/layout'), ['layout_revision' => 0, 'layout' => ['positions' => []]]), 404, "a layout of Harbour's");
$expect($asha->send('automations.layout.moved', 'PUT', $layout, ['layout_revision' => 2,
    'layout' => ['positions' => ['src' => ['x' => 1e2, 'y' => '-3.5'], 'cmp' => ['x' => 0, 'y' => 7]], 'viewport' => ['x' => -10.25, 'y' => 4, 'zoom' => '1.5'], 'labels' => ['src' => 'Pump pressure/é']]]), 200, 'moving the nodes');
$expect($asha->send('automations.layout.text-revision', 'PUT', $layout, ['layout_revision' => '3', 'layout' => ['positions' => []]]), 409, 'a layout revision written as text');
$expect($asha->send('automations.layout.cleared', 'PUT', $layout, ['layout_revision' => 3, 'layout' => ['positions' => []]]), 200, 'clearing the positions');

$workflowEffects = <<<'SQL'
    select json_build_object(
        'workflows', (select json_agg(json_build_object('workflow', right(w.uuid::text, 2), 'layout', w.layout::text, 'layout_revision', w.layout_revision,
            'touched', w.updated_at is not null) order by w.uuid)
            from public.automation_workflows w where w.uuid::text like '00000000-0000-4000-8000-0000000a1f%'),
        'settings', (select json_agg(json_build_object('enabled', s.enabled, 'stopped', s.stopped, 'revision', s.revision))
            from public.automation_settings s where s.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')),
        'actions', (select json_agg(json_build_object('action', a.id, 'status', a.status, 'diagnostic', a.diagnostic, 'touched', a.updated_at > '2026-01-12') order by a.id)
            from public.automation_actions a where a.id like 'recorded-wf-%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'subject', l.subject_uuid, 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id
            where l.event = 'automation.settings_changed' and l.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))
    )::text as effects
    SQL;
$examples['automations.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($workflowEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Part 10b: writing them. A draft checked by the runtime without keeping it, a new
// automation and a new geofence workflow, each saved again over its last revision, and
// a simulation of each. A device whose level takes commands and whose reading does
// not. Undone with the rest.
$draftSetup = <<<'SQL'
    do $$
    declare
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        tank bigint := nextval('public.devices_id_seq');
    begin
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', tank, 'uuid', '00000000-0000-4000-8000-0000000a1a01', 'code', 'tank-41',
            'name', 'Tank 41', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000a1a11', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000a1a11',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000a1a11')) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000a1a11', tank, artifact, 1, repeat('a', 64), jsonb_build_object(
                'profile_canonical_json', '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000a1a21","key":"level","label":"Level","data_type":"number","accepts_command":true,"reports_state":true,"validation":{"rule":{"<=":[{"var":"value"},100]}}},'
                    || '{"uuid":"00000000-0000-4000-8000-0000000a1a22","key":"reading","label":"Reading","data_type":"number","accepts_command":false,"reports_state":true}]}',
                'mappings', '[{"parameter_uuid":"00000000-0000-4000-8000-0000000a1a21","command_metric":"level/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000a1a22","metric":"reading"}]'::jsonb),
            '2026-01-10 09:00:00+00');
    end
    $$
    SQL;
DB::unprepared($draftSetup);
$examples['automations.drafts.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $draftSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$tank = '00000000-0000-4000-8000-0000000a1a01';
$tankConfiguration = '00000000-0000-4000-8000-0000000a1a11';
$level = '00000000-0000-4000-8000-0000000a1a21';
$reading = '00000000-0000-4000-8000-0000000a1a22';
// An automation that sets the tank's level from its reading, changed one part at a time.
$draft = static function (?callable $change = null) use ($tank, $tankConfiguration, $level, $reading): array {
    $graph = ['schema_version' => 'automation-workflow.v2',
        'bindings' => [['role' => 'level', 'device_uuid' => $tank, 'configuration_uuid' => $tankConfiguration, 'parameter_uuid' => $level, 'data_type' => 'number', 'unit' => '%', 'fresh_seconds' => 60],
            ['role' => 'reading', 'device_uuid' => $tank, 'configuration_uuid' => $tankConfiguration, 'parameter_uuid' => $reading]],
        'nodes' => [['id' => 'src', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'reading']],
            ['id' => 'set', 'type' => 'action.command.v1', 'config' => ['settings' => ['level' => 40], 'cooldown_seconds' => 30]],
            ['id' => 'note', 'type' => 'sink.v1', 'config' => []]],
        'edges' => [['source' => 'src', 'target' => 'set']]];

    return $change === null ? $graph : $change($graph);
};
$compiled = static fn (string $uuid, string $hash): array => ['status' => 200, 'body' => json_encode(['valid' => true, 'definition' => [
    'schema_version' => 'automation-workflow.v2', 'uuid' => $uuid, 'version_uuid' => '00000000-0000-4000-8000-0000000a1a31', 'organization_uuid' => $acme->uuid,
    'bindings' => [['role' => 'level', 'device_uuid' => $tank, 'configuration_uuid' => $tankConfiguration, 'parameter_uuid' => $level, 'data_type' => 'number', 'unit' => '%', 'fresh_seconds' => 60]],
    'nodes' => [['id' => 'src', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'level']], ['id' => 'note', 'type' => 'sink.v1', 'config' => (object) [], 'label' => 'Tank/é']],
    'edges' => [['source' => 'src', 'target' => 'note']]], 'definition_hash' => $hash, 'diagnostics' => []])];
$diagnosed = ['status' => 200, 'body' => '{"valid":false,"diagnostics":[{"node_id":"set","message":"Needs an input."},{"message":"No trigger."}],"extra":{}}'];
$madeFor = static function (string $name, array $places) use (&$examples): void {
    $examples[$name]['runtime']['request']['generated'] = $places;
};

$validate = $workflowsPath($acme, '/dag/validate');
$expect($vik->send('automations.validate.viewer', 'POST', $validate, ['workflow' => $draft()]), 403, 'checking a draft without the permission');
$expect($asha->send('automations.validate.empty', 'POST', $validate, []), 422, 'checking nothing');
$expect($asha->send('automations.validate.shape', 'POST', $validate, ['workflow' => ['schema_version' => 'v9', 'bindings' => [['device_uuid' => 'x', 'colour' => 1]], 'nodes' => [['id' => 'a']], 'edges' => 'none', 'extra' => 1]]), 422, 'a draft of the wrong shape');
$expect($asha->send('automations.validate.too-large', 'POST', $validate, ['workflow' => $draft(static function (array $graph): array {
    $graph['nodes'][2]['config'] = ['blob' => str_repeat('x', 262200)];

    return $graph;
})]), 422, 'a draft too large to compile');
$cases = [
    'no-device' => [404, static function (array $graph): array { $graph['bindings'][0]['device_uuid'] = '00000000-0000-4000-8000-0000000a1a09'; return $graph; }],
    'no-configuration' => [404, static function (array $graph): array { $graph['bindings'][0]['configuration_uuid'] = '00000000-0000-4000-8000-0000000a1a19'; return $graph; }],
    'no-parameter' => [422, static function (array $graph): array { $graph['bindings'][1]['parameter_uuid'] = '00000000-0000-4000-8000-0000000a1a29'; return $graph; }],
    'no-mapping' => [422, static function (array $graph): array { $graph['nodes'][1]['config']['settings'] = ['reading' => 1]; return $graph; }],
    'bad-value' => [422, static function (array $graph): array { $graph['nodes'][1]['config']['settings'] = ['level' => 150]; return $graph; }],
    'settings-refused' => [422, static function (array $graph): array { $graph['nodes'][1]['config']['settings'] = []; return $graph; }],
];
foreach ($cases as $case => [$status, $change]) {
    $expect($asha->send("automations.validate.{$case}", 'POST', $validate, ['workflow' => $draft($change)]), $status, "a draft with {$case}");
}
$asha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$expect($asha->send('automations.validate.down', 'POST', $validate, ['workflow' => $draft()]), 503, 'checking a draft while the runtime is down');
$madeFor('automations.validate.down', ['workflow.uuid', 'workflow.version_uuid']);
$asha->runtime = $diagnosed;
$expect($asha->send('automations.validate.diagnosed', 'POST', $validate, ['workflow' => $draft()]), 200, 'what the runtime finds wrong with a draft');
$madeFor('automations.validate.diagnosed', ['workflow.uuid', 'workflow.version_uuid']);

// Keeping an automation: a new one, then saved again over its last revision.
$all = $workflowsPath($acme);
$expect($vik->send('automations.store.viewer', 'POST', $all, ['name' => 'Tank fill', 'workflow' => $draft()]), 403, 'a new automation without the permission');
$expect($asha->send('automations.store.check', 'POST', $all, ['workflow' => $draft()]), 422, 'a new automation without a name');
$expect($asha->send('automations.store.diagnosed', 'POST', $all, ['name' => 'Tank fill', 'workflow' => $draft()]), 422, 'a new automation the runtime refuses');
$madeFor('automations.store.diagnosed', ['workflow.uuid', 'workflow.version_uuid']);
$asha->runtime = $compiled('00000000-0000-4000-8000-0000000a1f07', 'compiled-hash-7');
$expect($asha->send('automations.store.created', 'POST', $all, ['name' => 'Tank fill', 'workflow' => $draft()]), 201, 'a new automation');
$madeFor('automations.store.created', ['workflow.uuid', 'workflow.version_uuid']);
$expect($asha->send('automations.update.archived', 'PUT', $workflowsPath($acme, '/'.$workflowUuid(2)), []), 409, 'saving an archived automation');
$expect($asha->send('automations.update.elsewhere', 'PUT', $workflowsPath($acme, '/'.$workflowUuid(5)), ['name' => 'x', 'workflow' => $draft(), 'draft_revision' => 1]), 404, "saving Harbour's");
$pumpWatch = $workflowsPath($acme, '/'.$workflowUuid(1));
$expect($asha->send('automations.update.check', 'PUT', $pumpWatch, ['name' => 'Pump watch']), 422, 'saving without a draft or its revision');
$asha->runtime = $compiled($workflowUuid(1), 'compiled-hash-1');
$expect($asha->send('automations.update.stale', 'PUT', $pumpWatch, ['name' => 'Pump watch', 'workflow' => $draft(), 'draft_revision' => 2]), 409, 'saving over an old revision');
$madeFor('automations.update.stale', ['workflow.version_uuid']);
$expect($asha->send('automations.update.text-revision', 'PUT', $pumpWatch, ['name' => 'Pump watch', 'workflow' => $draft(), 'draft_revision' => '3']), 409, 'a revision written as text');
$madeFor('automations.update.text-revision', ['workflow.version_uuid']);
$expect($asha->send('automations.update.saved', 'PUT', $pumpWatch, ['name' => 'Pump watch 2', 'workflow' => $draft(), 'draft_revision' => 3]), 200, 'saving the next revision');
$madeFor('automations.update.saved', ['workflow.version_uuid']);

// Keeping a geofence workflow, bound to the tank's location.
$here = ['organization_uuid' => $acme->uuid, 'device_uuid' => $tank, 'configuration_uuid' => $tankConfiguration];
$fence = static fn (mixed $binding, string $name = 'Recorded fence'): array => ['name' => $name, 'workflow' => ['schema_version' => 'automation-workflow.v1', 'nodes' => [
    ['id' => 'loc', 'type' => 'location.source.v1', 'config' => ['binding' => $binding]], ['id' => 'fence', 'type' => 'geofence.v1', 'config' => ['zone' => 'yard/é']],
    ['id' => 'alert', 'type' => 'action.alert.v1', 'config' => []], ['id' => 'done', 'type' => 'sink.v1', 'config' => (object) []]],
    'edges' => [['source' => 'loc', 'target' => 'fence'], ['source' => 'fence', 'target' => 'alert'], ['source' => 'alert', 'target' => 'done']]]];
$expect($vik->send('automations.fence.store.viewer', 'POST', $all, $fence($here)), 403, 'a new geofence without the permission');
$expect($asha->send('automations.fence.store.check', 'POST', $all, ['name' => '', 'workflow' => ['schema_version' => 'automation-workflow.v1',
    'nodes' => [['id' => 'a', 'type' => 'x'], ['id' => 'a', 'type' => 'x', 'config' => 'none']], 'edges' => []]]), 422, 'a geofence of the wrong shape');
foreach (['binding-text' => [422, 'yard'], 'binding-fields' => [422, ['device_uuid' => 'nope']], 'elsewhere' => [422, [...$here, 'organization_uuid' => $harbour->uuid]],
    'no-device' => [404, [...$here, 'device_uuid' => '00000000-0000-4000-8000-0000000a1a09']], 'wrong-configuration' => [422, [...$here, 'configuration_uuid' => '00000000-0000-4000-8000-0000000a1a19']]] as $case => [$status, $binding]) {
    $expect($asha->send("automations.fence.store.{$case}", 'POST', $all, $fence($binding)), $status, "a geofence with {$case}");
}
$asha->runtime = ['status' => 200, 'body' => '{"valid":true,"definition":null}'];
$expect($asha->send('automations.fence.store.uncompiled', 'POST', $all, $fence($here)), 503, 'a geofence the runtime did not compile');
$madeFor('automations.fence.store.uncompiled', ['workflow.uuid', 'workflow.version_uuid']);
$asha->runtime = ['status' => 200, 'body' => '{"valid":true,"definition":{"binding":{"device_uuid":"'.$tank.'"},"zone":{}},"definition_hash":"fence-hash-1"}'];
$expect($asha->send('automations.fence.store.created', 'POST', $all, $fence($here)), 201, 'a new geofence');
$madeFor('automations.fence.store.created', ['workflow.uuid', 'workflow.version_uuid']);
$examples['automations.fence.store.created']['generated'] = ['data.uuid', 'data.workflow.uuid', 'data.workflow.version_uuid'];
$yard = $workflowsPath($acme, '/'.$workflowUuid(3));
$expect($asha->send('automations.fence.update.check', 'PUT', $yard, []), 422, 'saving a geofence without its revision');
$expect($asha->send('automations.fence.update.stale', 'PUT', $yard, [...$fence($here, 'Yard geofence'), 'draft_revision' => 2]), 409, 'saving a geofence over an old revision');
$asha->runtime = ['status' => 200, 'body' => '{"valid":true,"definition":{"binding":{"device_uuid":"'.$tank.'"}},"definition_hash":"fence-hash-2"}'];
$expect($asha->send('automations.fence.update.saved', 'PUT', $yard, [...$fence($here, 'Yard geofence 2'), 'draft_revision' => 1]), 200, 'saving the next geofence revision');
$madeFor('automations.fence.update.saved', ['workflow.version_uuid']);
$examples['automations.fence.update.saved']['generated'] = ['data.workflow.version_uuid'];

// Simulating them: the draft as stored, never the one being edited.
$event = static fn (string $organization, string $device): array => ['organization_uuid' => $organization, 'device_uuid' => $device, 'parameter_uuid' => $reading, 'value' => 12.5];
$simulate = $pumpWatch.'/simulate';
$expect($vik->send('automations.simulate.viewer', 'POST', $simulate, ['draft_revision' => 4, 'steps' => [['at' => '2026-01-12T10:00:00Z']]]), 403, 'simulating without the permission');
$expect($asha->send('automations.simulate.check', 'POST', $simulate, ['steps' => [['at' => 'soon', 'event' => 'x', 'extra' => 1]]]), 422, 'a simulation of the wrong shape');
$expect($asha->send('automations.simulate.stale', 'POST', $simulate, ['draft_revision' => 3, 'steps' => [['at' => '2026-01-12T10:00:00Z']]]), 409, 'simulating an old revision');
$expect($asha->send('automations.simulate.outside', 'POST', $simulate, ['draft_revision' => 4, 'steps' => [['at' => '2026-01-12T10:00:00Z', 'event' => $event($acme->uuid, '00000000-0000-4000-8000-0000000a1a09')]]]), 422, 'an event of another device');
$asha->runtime = ['status' => 200, 'body' => '{"steps":[{"at":"2026-01-12T10:00:00Z","outputs":{},"actions":[{"node_id":"set","value":40}]}],"draft_revision":99,"note":"a/b"}'];
$expect($asha->send('automations.simulate.ran', 'POST', $simulate, ['draft_revision' => 4, 'steps' => [['at' => '2026-01-12T10:00:00Z', 'event' => $event($acme->uuid, $tank)],
    ['at' => '2026-01-12T10:01:00Z', 'event' => null], ['event' => [], 'at' => '2026-01-12T10:02:00Z']]]), 200, 'a simulation');
$simulateYard = $yard.'/simulate';
$expect($asha->send('automations.fence.simulate.stale', 'POST', $simulateYard, ['draft_revision' => 1, 'steps' => [['at' => '2026-01-12T10:00:00Z']]]), 409, 'simulating an old geofence revision');
$expect($asha->send('automations.fence.simulate.outside', 'POST', $simulateYard, ['draft_revision' => 2, 'steps' => [['at' => '2026-01-12T10:00:00Z', 'event' => $event($harbour->uuid, $tank)]]]), 422, "an event of Harbour's");
$expect($asha->send('automations.fence.simulate.empty-event', 'POST', $simulateYard, ['draft_revision' => 2, 'steps' => [['at' => '2026-01-12T10:00:00Z', 'event' => []]]]), 422, 'an empty event');
$asha->runtime = ['status' => 200, 'body' => '{"steps":[],"mode":"live","checked":{}}'];
$expect($asha->send('automations.fence.simulate.ran', 'POST', $simulateYard, ['draft_revision' => 2, 'steps' => [['at' => '2026-01-12T10:00:00Z', 'event' => $event($acme->uuid, $tank)],
    ['at' => '2026-01-12T10:01:00Z']]]), 200, 'a geofence simulation');

$draftEffects = <<<'SQL'
    select json_build_object(
        'workflows', (select json_agg(json_build_object('name', w.name, 'uuid', case when w.uuid::text like '00000000-0000-4000-8000-0000000a1f%' then w.uuid::text else 'made' end,
            'draft_revision', w.draft_revision, 'workflow', regexp_replace(replace(w.workflow::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g'),
            'definition', w.definition::text, 'definition_hash', w.definition_hash, 'by', u.email, 'deployment_status', w.deployment_status, 'touched', w.updated_at > '2026-01-12') order by w.name)
            from public.automation_workflows w left join public.users u on u.id = w.updated_by
            where w.organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and w.uuid::text not like '00000000-0000-4000-8000-0000000a1f02'),
        'revisions', (select json_agg(json_build_object('workflow', w.name, 'revision', r.revision, 'by', u.email,
            'snapshot', regexp_replace(regexp_replace(regexp_replace(replace(r.snapshot::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g'),
                '^\{"id":[0-9]+,', '{"id":"id",'), '"(created_at|updated_at)":"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.000000Z"', '"\1":"stamp"', 'g'),
            'touched', r.created_at > '2026-01-12') order by w.name, r.revision)
            from public.automation_workflow_revisions r join public.automation_workflows w on w.id = r.automation_workflow_id left join public.users u on u.id = r.created_by),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'workflow', w.name, 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id left join public.automation_workflows w on w.uuid::text = l.subject_uuid::text
            where l.event = 'workflow.draft_saved')
    )::text as effects
    SQL;
$examples['automations.drafts.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $draftEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($draftEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// Part 10c: turning them on and off. An automation that sets the tank's level, one
// bound to a device that moved away, and two geofence workflows, one bound to a
// generation the tank no longer runs. Fixed ids, as an answer names its automation's.
$deploySetup = <<<'SQL'
    update public.devices set applied_generation = 3 where uuid = '00000000-0000-4000-8000-0000000a1a01';
    insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status, updated_by, created_at, updated_at)
      select 910010 + n, ('00000000-0000-4000-8000-0000000a1f' || n + 17)::uuid, acme.id, (array['Tank guard', 'Old guard', 'Tank fence', 'Old fence'])[n], 1,
          replace(replace(replace(case when n <= 2 then
              '{"schema_version":"automation-workflow.v2","uuid":"00000000-0000-4000-8000-0000000a1f' || n + 17 || '","version_uuid":"00000000-0000-4000-8000-0000000a1a32","organization_uuid":"{acme}",'
              || '"bindings":[{"role":"level","device_uuid":"' || case n when 1 then '{tank}' else '{old}' end || '","configuration_uuid":"00000000-0000-4000-8000-0000000a1a11","generation":3,'
              || '"parameter_uuid":"00000000-0000-4000-8000-0000000a1a21","data_type":"number","unit":"%","fresh_seconds":60}],'
              || '"nodes":[{"id":"src","type":"source.parameter.v1","config":{"binding":"level"}},{"id":"set","type":"action.command.v1","config":{"settings":{"level":40},"cooldown_seconds":30}}],'
              || '"edges":[{"source":"src","target":"set"}]}'
            else '{"schema_version":"automation-workflow.v1","uuid":"00000000-0000-4000-8000-0000000a1f' || n + 17 || '","version_uuid":"00000000-0000-4000-8000-0000000a1a33",'
              || '"nodes":[{"id":"loc","type":"location.source.v1","config":{"binding":{"organization_uuid":"{acme}","device_uuid":"{tank}","configuration_uuid":"00000000-0000-4000-8000-0000000a1a11"}}},'
              || '{"id":"fence","type":"geofence.v1","config":[]},{"id":"alert","type":"action.alert.v1","config":{}},{"id":"done","type":"sink.v1","config":{"note":"a/b"}}],'
              || '"edges":[{"source":"loc","target":"fence"},{"source":"fence","target":"alert"},{"source":"alert","target":"done"}]}'
          end, '{acme}', acme.uuid::text), '{tank}', '00000000-0000-4000-8000-0000000a1a01'), '{old}', (select uuid::text from public.devices where code = 'old-07'))::json,
          case when n <= 2 then '{}' else '{"binding":{"device_uuid":"00000000-0000-4000-8000-0000000a1a01","configuration_uuid":"00000000-0000-4000-8000-0000000a1a11","generation":'
            || case n when 3 then 3 else 9 end || '}}' end::json,
          'recorded-hash-' || n + 17, 0, 'inactive', (select id from public.users where email = 'admin@example.test'), '2026-01-10 09:00:00', '2026-01-10 09:00:00'
        from generate_series(1, 4) as n, public.organizations acme where acme.slug = 'acme-manufacturing';
    SQL;
DB::unprepared($deploySetup);
$examples['automations.deploys.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deploySetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$deploysOf = static fn (string $uuid): string => $workflowsPath($acme, "/{$uuid}/deployments");
$guard = $deploysOf('00000000-0000-4000-8000-0000000a1f18');
$operation = static fn (string $n): string => '00000000-0000-4000-8000-0000000a1d'.$n;
$deployBody = static fn (string $n, array $more = []): array => ['operation_uuid' => $operation($n), 'target_state' => 'active', 'draft_revision' => 1, 'expected_generation' => 0, ...$more];
$grant = static fn (array $more = []): array => ['node_id' => 'set', 'binding' => 'level', 'value' => 40, 'cooldown_seconds' => 30, 'max_per_minute' => 6, 'expires_at' => null, ...$more];
$deployCompiled = static fn (int $generation): array => ['status' => 200, 'body' => json_encode(['valid' => true, 'definition' => [
    'schema_version' => 'automation-workflow.v2', 'uuid' => '00000000-0000-4000-8000-0000000a1f18', 'version_uuid' => $operation('11'), 'organization_uuid' => $acme->uuid,
    'bindings' => [['role' => 'level', 'device_uuid' => $tank, 'configuration_uuid' => $tankConfiguration, 'generation' => $generation, 'parameter_uuid' => $level, 'data_type' => 'number', 'unit' => '%', 'fresh_seconds' => 60]],
    'nodes' => [['id' => 'src', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'level']], ['id' => 'set', 'type' => 'action.command.v1', 'config' => ['settings' => ['level' => 40], 'cooldown_seconds' => 30]]],
    'edges' => [['source' => 'src', 'target' => 'set']], 'limits' => (object) []], 'definition_hash' => 'deployed-hash-18', 'diagnostics' => []])];
$made = static function (string $name) use (&$examples): void {
    $examples[$name]['moments'] = ['deployment.created_at'];
    $examples[$name]['numbered'] = ['deployment.id'];
};
$expect($vik->send('automations.deploy.viewer', 'POST', $guard, $deployBody('11')), 403, 'turning an automation on without the permission');
$expect($asha->send('automations.deploy.check', 'POST', $guard, []), 422, 'turning one on with nothing');
$expect($asha->send('automations.deploy.stale', 'POST', $guard, $deployBody('11', ['draft_revision' => 2])), 409, 'turning on an old revision');
$expect($asha->send('automations.deploy.stopped', 'POST', $guard, $deployBody('11')), 409, 'turning one on while they are all stopped');
$deployResume = "update public.automation_settings set stopped = false where organization_id = (select id from public.organizations where slug = 'acme-manufacturing')";
DB::unprepared($deployResume);
$examples['automations.deploys.resume'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deployResume, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$asha->runtime = ['status' => 200, 'body' => '{"valid":false,"diagnostics":[{"message":"No trigger."}]}'];
$expect($asha->send('automations.deploy.uncompiled', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant()]])), 422, 'one that no longer compiles');
$asha->runtime = $deployCompiled(3);
$expect($asha->send('automations.deploy.no-grants', 'POST', $guard, $deployBody('11')), 422, 'one with no grant for its setting');
$expect($asha->send('automations.deploy.grants-shape', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['cooldown_seconds' => 0, 'max_per_minute' => 99, 'expires_at' => '2020-01-01T00:00:00Z', 'extra' => 1])]])), 422, 'a grant of the wrong shape');
$expect($asha->send('automations.deploy.grant-mismatch', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['value' => 41])]])), 422, 'a grant for another value');
$expect($asha->send('automations.deploy.grant-twice', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['node_id' => 'other'])]])), 422, 'a grant for another node');
$expect($asha->send('automations.deploy.duration', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['override_duration' => 'one_hour'])]])), 422, 'a duration on a setting with no automatic');
$asha->runtime = $deployCompiled(4);
$expect($asha->send('automations.deploy.binding-stale', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant()]])), 422, 'a binding to a generation the tank does not run');
$asha->runtime = $deployCompiled(3);
$expect($asha->send('automations.deploy.activated', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['max_per_minute' => '6'])]])), 202, 'turning it on');
$made('automations.deploy.activated');
$expect($asha->send('automations.deploy.again', 'POST', $guard, $deployBody('11', ['command_grants' => [$grant(['max_per_minute' => '6'])]])), 202, 'asking again');
$made('automations.deploy.again');
$expect($asha->send('automations.deploy.reused', 'POST', $guard, $deployBody('11', ['target_state' => 'inactive'])), 409, 'its operation for another request');
$expect($asha->send('automations.deploy.pending', 'POST', $guard, $deployBody('12', ['expected_generation' => 1])), 409, 'another while it is pending');
$oldGuard = $deploysOf('00000000-0000-4000-8000-0000000a1f19');
$expect($asha->send('automations.deploy.moved', 'POST', $oldGuard, $deployBody('13')), 409, 'one bound to a device that moved');
$expect($asha->send('automations.deploy.archived', 'POST', $deploysOf($workflowUuid(4)), $deployBody('14')), 409, 'an archived one');
$expect($asha->send('automations.deploy.disable-grants', 'POST', $oldGuard, $deployBody('15', ['target_state' => 'inactive', 'command_grants' => [$grant()]])), 422, 'turning one off with grants');
$expect($asha->send('automations.deploy.disabled', 'POST', $oldGuard, $deployBody('15', ['target_state' => 'inactive'])), 202, 'turning one off');
$made('automations.deploy.disabled');

$tankFence = $deploysOf('00000000-0000-4000-8000-0000000a1f20');
$expect($vik->send('automations.fence.deploy.viewer', 'POST', $tankFence, $deployBody('16')), 403, 'turning a geofence on without the permission');
$expect($asha->send('automations.fence.deploy.check', 'POST', $tankFence, ['operation_uuid' => 'x', 'target_state' => 'on', 'draft_revision' => 0]), 422, 'turning a geofence on with the wrong fields');
$expect($asha->send('automations.fence.deploy.stale', 'POST', $tankFence, $deployBody('16', ['draft_revision' => 2])), 409, 'an old geofence revision');
$expect($asha->send('automations.fence.deploy.binding', 'POST', $deploysOf('00000000-0000-4000-8000-0000000a1f21'), $deployBody('17')), 422, 'a geofence bound to an old generation');
$asha->runtime = ['status' => 200, 'body' => '{"valid":true}'];
$expect($asha->send('automations.fence.deploy.uncompiled', 'POST', $tankFence, $deployBody('16')), 503, 'a geofence the runtime did not compile');
$asha->runtime = ['status' => 200, 'body' => '{"valid":true,"definition":{"binding":{"device_uuid":"'.$tank.'"},"zones":{}},"definition_hash":"fence-deployed-hash"}'];
$expect($asha->send('automations.fence.deploy.activated', 'POST', $tankFence, $deployBody('16')), 202, 'turning a geofence on');
$made('automations.fence.deploy.activated');
unset($examples['automations.fence.deploy.activated']['numbered']);
$expect($asha->send('automations.fence.deploy.again', 'POST', $tankFence, $deployBody('16')), 202, 'asking again for the geofence');
$examples['automations.fence.deploy.again']['moments'] = ['deployment.created_at'];
$expect($asha->send('automations.fence.deploy.reused', 'POST', $tankFence, $deployBody('16', ['target_state' => 'inactive'])), 409, "the geofence's operation for another request");
$expect($asha->send('automations.fence.deploy.pending', 'POST', $tankFence, $deployBody('18', ['expected_generation' => 1])), 409, 'another while the geofence is pending');

$deployEffects = <<<'SQL'
    select json_build_object(
        'deployments', (select json_agg(json_build_object('workflow', w.name, 'uuid', d.uuid, 'generation', d.generation, 'draft_revision', d.draft_revision, 'target', d.target,
            'definition', d.definition::text, 'definition_hash', d.definition_hash, 'command_grants', d.command_grants::text, 'status', d.status, 'stopped_reason', d.stopped_reason,
            'by', u.email, 'recent', d.created_at > '2026-01-12') order by d.uuid)
            from public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id left join public.users u on u.id = d.created_by
            where d.automation_workflow_id between 910011 and 910014),
        'workflows', (select json_agg(json_build_object('workflow', w.name, 'generation', w.deployment_generation, 'status', w.deployment_status,
            'desired', w.desired_deployment_uuid, 'applied', w.applied_deployment_uuid, 'pending', w.pending_operation_uuid, 'touched', w.updated_at > '2026-01-12') order by w.id)
            from public.automation_workflows w where w.id between 910011 and 910014),
        'outbox', (select json_agg(json_build_object('type', o.type, 'payload', o.payload, 'recent', o.created_at > '2026-01-12') order by o.id)
            from public.device_outbox o where o.type like 'workflow.deploy.%' and o.payload->>'rule_uuid' like '00000000-0000-4000-8000-0000000a1f%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'workflow', w.name, 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id left join public.automation_workflows w on w.uuid::text = l.subject_uuid::text
            where l.event = 'workflow.deployment_requested'),
        'settings', (select json_agg(json_build_object('enabled', s.enabled, 'stopped', s.stopped))
            from public.automation_settings s where s.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))
    )::text as effects
    SQL;
$examples['automations.deploys.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deployEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($deployEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::table('activity_log')->where('event', 'workflow.deployment_requested')->delete();
DB::table('device_outbox')->where('type', 'like', 'workflow.deploy.%')->whereRaw("payload->>'rule_uuid' like '00000000-0000-4000-8000-0000000a1f%'")->delete();
DB::table('automation_workflows')->whereBetween('id', [910011, 910014])->update(['desired_deployment_uuid' => null, 'applied_deployment_uuid' => null, 'pending_operation_uuid' => null]);
DB::table('automation_deployments')->whereBetween('automation_workflow_id', [910011, 910014])->delete();
DB::table('automation_workflows')->whereBetween('id', [910011, 910014])->delete();


// Part 10e: who an automation's alerts reach. Settings shown and saved by someone who
// manages devices, refused to a member who does not, checked, saved over a stale
// revision, and the picker of verified members who may view devices.
$notifications = static fn (int $n, string $more = '/notifications'): string => $workflowsPath($acme, '/'.$workflowUuid($n).$more);
$expect($vik->send('automations.notifications.show.viewer', 'GET', $notifications(1)), 403, 'the alert recipients without the permission');
$expect($vik->send('automations.notifications.update.viewer', 'PUT', $notifications(1), ['revision' => 0, 'enabled' => false, 'notify_on_clear' => false, 'recipient_ids' => []]), 403, 'saving them without the permission');
$expect($vik->send('automations.notifications.recipients.viewer', 'GET', $notifications(1, '/notification-recipients')), 403, 'the picker without the permission');
$expect($asha->send('automations.notifications.show.elsewhere', 'GET', $notifications(5)), 404, "Harbour's alert recipients");
$expect($asha->send('automations.notifications.update.elsewhere', 'PUT', $notifications(5), ['revision' => 0, 'enabled' => false, 'notify_on_clear' => false, 'recipient_ids' => []]), 404, "saving Harbour's");
$expect($asha->send('automations.notifications.recipients.elsewhere', 'GET', $notifications(5, '/notification-recipients')), 404, "Harbour's picker");
$expect($asha->send('automations.notifications.show.automation', 'GET', $notifications(1)), 200, 'an automation nobody hears from');
$expect($asha->send('automations.notifications.show.geofence', 'GET', $notifications(3)), 200, 'a geofence workflow nobody hears from');
$valid = ['revision' => 0, 'enabled' => true, 'notify_on_clear' => false, 'recipient_ids' => [$admin->getKey()]];
foreach ([
    'nothing' => [],
    'no-revision' => array_diff_key($valid, ['revision' => 1]),
    'negative-revision' => ['revision' => -1] + $valid,
    'text-enabled' => ['enabled' => 'yes'] + $valid,
    'no-clear' => array_diff_key($valid, ['notify_on_clear' => 1]),
    'no-recipients' => array_diff_key($valid, ['recipient_ids' => 1]),
    'recipients-text' => ['recipient_ids' => 'everyone'] + $valid,
    'too-many' => ['recipient_ids' => range(1, 21)] + $valid,
    'twice' => ['recipient_ids' => [$admin->getKey(), $admin->getKey()]] + $valid,
    'zero' => ['recipient_ids' => [0]] + $valid,
    'named' => ['recipient_ids' => ['asha']] + $valid,
] as $case => $body) {
    $expect($asha->send("automations.notifications.update.check.{$case}", 'PUT', $notifications(1), $body), 422, "alert recipients with {$case}");
}
$expect($asha->send('automations.notifications.update.none', 'PUT', $notifications(1), ['recipient_ids' => []] + $valid), 422, 'alerts on for nobody');
$expect($asha->send('automations.notifications.update.unverified', 'PUT', $notifications(1), ['recipient_ids' => [$viewer->getKey()]] + $valid), 422, 'a member who has not verified her address');
$expect($asha->send('automations.notifications.update.outsider', 'PUT', $notifications(1), ['recipient_ids' => [$nobody->getKey()]] + $valid), 422, 'someone outside the organization');
$expect($asha->send('automations.notifications.update.unknown', 'PUT', $notifications(1), ['recipient_ids' => [999999]] + $valid), 422, 'nobody at all');
$expect($asha->send('automations.notifications.update.stale', 'PUT', $notifications(1), ['revision' => 4] + $valid), 409, 'over a revision that moved on');
$expect($asha->send('automations.notifications.update.saved', 'PUT', $notifications(1), ['recipient_ids' => [$twoStep->getKey(), $admin->getKey()]] + $valid), 200, 'two people hear from it');
$expect($asha->send('automations.notifications.update.text', 'PUT', $notifications(1), ['revision' => '1', 'enabled' => '0', 'notify_on_clear' => 1, 'recipient_ids' => [(string) $twoStep->getKey()]]), 200, 'written as text');
$expect($asha->send('automations.notifications.update.off', 'PUT', $notifications(3), ['revision' => 0, 'enabled' => false, 'notify_on_clear' => false, 'recipient_ids' => []]), 200, 'a geofence workflow turned off for nobody');
$expect($asha->send('automations.notifications.show.saved', 'GET', $notifications(1)), 200, 'what was saved');
foreach ([
    'all' => [],
    'search' => ['search' => 'Tess'],
    'lower' => ['search' => 'tess'],
    'wildcard' => ['search' => 'A_ha'],
    'zero' => ['search' => '0'],
    'empty' => ['search' => ''],
    'page' => ['page' => '2'],
] as $case => $query) {
    $expect($asha->send("automations.notifications.recipients.{$case}", 'GET', $notifications(1, '/notification-recipients').($query ? '?'.http_build_query($query) : '')), 200, "the picker, {$case}");
}
foreach (['page-zero' => ['page' => '0'], 'page-text' => ['page' => 'two'], 'long' => ['search' => str_repeat('a', 256)], 'list' => ['search' => ['a']]] as $case => $query) {
    $expect($asha->send("automations.notifications.recipients.check.{$case}", 'GET', $notifications(1, '/notification-recipients').'?'.http_build_query($query)), 422, "the picker with {$case}");
}
$notificationEffects = <<<'SQL'
    select json_build_object(
        'workflows', (select json_agg(json_build_object('workflow', right(w.uuid::text, 2), 'settings', w.notification_settings::text, 'revision', w.notification_revision) order by w.uuid)
            from public.automation_workflows w where w.uuid::text like '00000000-0000-4000-8000-0000000a1f0%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'subject', l.subject_uuid, 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id where l.event = 'workflow.notifications_updated')
    )::text as effects
    SQL;
$examples['automations.notifications.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $notificationEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($notificationEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::table('activity_log')->where('event', 'workflow.notifications_updated')->delete();

// Part 11a: an organization's dashboards beyond the show (spec 041, T072). The list
// with its archive filter, starring, archiving and restoring, deleting, the versions
// kept, who a dashboard is open to and the Share dialog's people and roles. Each
// person meets each refusal their abilities give them.
$dashboardSetup = <<<'SQL'
    with acme as (select id from public.organizations where slug = 'acme-manufacturing'),
         harbour as (select id from public.organizations where slug = 'harbour-shop'),
         asha as (select id from public.users where email = 'admin@example.test'),
         vik as (select id from public.users where email = 'viewer@example.test'),
         nora as (select id from public.users where email = 'nobody@example.test')
    insert into public.dashboards (uuid, organization_id, name, widgets, layouts, created_by, updated_by, created_at, updated_at, revision, defaults, tags, folder, access, archived_at, archived_by)
    values
        ('00000000-0000-4000-8000-0000000db001', (select id from acme), 'Floor board',
         '[{"id":"w-1","schema_version":2,"type":"stat","title":"Flow","config":{"sources":[{"device_uuid":"00000000-0000-4000-8000-0000000db0ff","parameter_key":"flow"}]}},{"id":"w-2","type":"text"}]',
         '{"lg":[{"i":"w-1","x":0,"y":0,"w":4,"h":3}]}', (select id from vik), (select id from asha), '2026-01-11 08:00:00+00', '2026-01-12 08:30:00+00', 3,
         '{"range":{"mode":"relative","preset":"1h"},"timezone":"site","refresh":15}', '["ops","floor"]', 'Floor', 'organization', null, null),
        ('00000000-0000-4000-8000-0000000db002', (select id from acme), 'Restricted plan', '[]', '{}', (select id from asha), (select id from asha),
         '2026-01-11 09:00:00+00', '2026-01-11 09:00:00+00', 1, null, '[]', null, 'restricted', null, null),
        ('00000000-0000-4000-8000-0000000db003', (select id from acme), 'archived board', '[]', '{}', (select id from asha), null,
         '2026-01-11 10:00:00+00', '2026-01-11 10:00:00+00', 1, null, '[]', 'Old', 'organization', '2026-01-13 07:00:00+00', (select id from asha)),
        ('00000000-0000-4000-8000-0000000db004', (select id from acme), 'To delete', '[]', '{}', (select id from asha), (select id from asha),
         '2026-01-11 11:00:00+00', '2026-01-11 11:00:00+00', 1, null, '[]', null, 'organization', null, null),
        ('00000000-0000-4000-8000-0000000db005', (select id from acme), 'Hidden', '[]', '{}', (select id from asha), (select id from asha),
         '2026-01-11 12:00:00+00', '2026-01-11 12:00:00+00', 1, null, '[]', null, 'restricted', null, null),
        ('00000000-0000-4000-8000-0000000db006', (select id from harbour), 'Harbour mine', '[]', '{}', (select id from asha), (select id from asha),
         '2026-01-11 13:00:00+00', '2026-01-11 13:00:00+00', 1, null, '[]', null, 'restricted', null, null),
        ('00000000-0000-4000-8000-0000000db007', (select id from harbour), 'Harbour open', '[]', '{}', (select id from nora), (select id from nora),
         '2026-01-11 14:00:00+00', '2026-01-11 14:00:00+00', 1, null, '[]', null, 'organization', null, null);
    insert into public.dashboard_revisions (dashboard_id, revision, name, widgets, layouts, defaults, tags, folder, created_by, created_at, updated_at, origin)
    select d.id, v.revision, v.name, v.widgets::jsonb, '{}', v.defaults::json, v.tags::jsonb, v.folder, (select id from public.users where email = v.by), v.at::timestamptz, v.at::timestamptz, v.origin
      from public.dashboards d,
           (values (1, 'Floor', '[]', null, '[]', null, 'viewer@example.test', '2026-01-11 08:00:00+00', null),
                   (2, 'Floor board', '[{"id":"w-1","type":"status","config":{"thresholds":[{"value":1,"color":"#16a34a"}],"sources":[{"device_uuid":"x","parameter_key":"state"}]}}]',
                    '{"range":{"mode":"relative","preset":"24h"},"refresh":10}', '["ops"]', 'Floor', null, '2026-01-12 08:00:00+00', 'assistant'),
                   (3, 'Floor board', '[{"id":"w-1","type":"stat"},{"id":"w-2","type":"text"}]', null, '["ops","floor"]', 'Floor', 'admin@example.test', '2026-01-12 08:30:00+00', 'agent'))
           as v (revision, name, widgets, defaults, tags, folder, by, at, origin)
     where d.uuid = '00000000-0000-4000-8000-0000000db001';
    insert into public.dashboard_shares (dashboard_id, role_id, user_id, level, created_at, updated_at)
    select d.id, s.role_id, s.user_id, s.level, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
      from public.dashboards d,
           (values ((select id from public.roles where organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and name = 'member'), null::bigint, 'view'),
                   (null, (select id from public.users where email = 'viewer@example.test'), 'edit'))
           as s (role_id, user_id, level)
     where d.uuid = '00000000-0000-4000-8000-0000000db002';
    insert into public.dashboard_user (dashboard_id, user_id, starred, last_viewed_at)
    select d.id, (select id from public.users where email = 'viewer@example.test'), true, '2026-01-12 09:00:00+00'
      from public.dashboards d where d.uuid = '00000000-0000-4000-8000-0000000db001';
    SQL;
DB::unprepared($dashboardSetup);
$examples['dashboards.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $dashboardSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$boards = static fn (Organization $organization, string $more = ''): string => "/api/v1/organizations/{$organization->uuid}/dashboards{$more}";
$board11 = static fn (int $n, string $more = '', ?Organization $organization = null): string => $boards($organization ?? $acme, '/00000000-0000-4000-8000-0000000db00'.$n.$more);
$targets = static fn (Organization $organization, string $query = ''): string => "/api/v1/organizations/{$organization->uuid}/dashboard-share-targets{$query}";
$memberRole = (int) DB::table('roles')->where('organization_id', $acme->getKey())->where('name', 'member')->value('id');
$harbourRole = (int) DB::table('roles')->where('organization_id', $harbour->getKey())->where('name', 'moderator')->value('id');

$guest = $browser();
$guest->send('dashboards.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('dashboards.index.guest', 'GET', $boards($acme)), 401, 'the dashboards for a guest');
$expect($guest->send('dashboards.targets.guest', 'GET', $targets($acme)), 401, 'the share targets for a guest');

$nora = $browser();
$nora->signIn('dashboards.login.nobody', $nobody->email);
$expect($nora->send('dashboards.index.outsider', 'GET', $boards($acme)), 403, 'the dashboards of an organization she is not in');
$expect($nora->send('dashboards.index.no-permission', 'GET', $boards($harbour)), 403, 'the dashboards without the permission');
$expect($nora->send('dashboards.targets.no-permission', 'GET', $targets($harbour)), 403, 'the share targets without the permission');
$expect($nora->send('dashboards.star.no-permission', 'PUT', $board11(7, '/star', $harbour), ['starred' => true]), 403, 'a star without the permission');

$vik = $browser();
$vik->signIn('dashboards.login.viewer', $viewer->email);
$expect($vik->send('dashboards.index.viewer', 'GET', $boards($acme)), 200, 'the dashboards a member can open');
$expect($vik->send('dashboards.index.viewer.archived', 'GET', $boards($acme, '?archived=only')), 200, 'the archived dashboards a member can open');
$expect($vik->send('dashboards.star.viewer.off', 'PUT', $board11(1, '/star'), ['starred' => false]), 200, 'a member unstars a dashboard');
$expect($vik->send('dashboards.star.viewer.on', 'PUT', $board11(2, '/star'), ['starred' => '1']), 200, 'a member stars a shared dashboard');
$expect($vik->send('dashboards.star.viewer.hidden', 'PUT', $board11(5, '/star'), ['starred' => true]), 403, 'a star on a dashboard she cannot open');
$expect($vik->send('dashboards.archive.viewer', 'POST', $board11(2, '/archive')), 403, 'a member archives a dashboard shared with her');
$expect($vik->send('dashboards.destroy.viewer', 'DELETE', $board11(2)), 403, 'a member deletes a dashboard shared with her');
$expect($vik->send('dashboards.access.viewer.owned', 'GET', $board11(1, '/access')), 200, 'who her own dashboard is open to');
$expect($vik->send('dashboards.access.viewer', 'GET', $board11(2, '/access')), 403, 'who a dashboard shared with her is open to');
$expect($vik->send('dashboards.targets.viewer', 'GET', $targets($acme)), 403, 'the share targets for a member');
$expect($vik->send('dashboards.revisions.viewer', 'GET', $board11(1, '/revisions')), 200, 'the versions for a member');
$expect($vik->send('dashboards.revisions.viewer.hidden', 'GET', $board11(5, '/revisions')), 403, 'the versions of a dashboard she cannot open');

$asha = $browser();
$asha->signIn('dashboards.login.admin', $admin->email);
foreach (['all' => '', 'only' => '?archived=only', 'include' => '?archived=include', 'empty' => '?archived='] as $case => $query) {
    $expect($asha->send("dashboards.index.{$case}", 'GET', $boards($acme, $query)), 200, "the dashboards, {$case}");
}
$expect($asha->send('dashboards.index.check.unknown', 'GET', $boards($acme, '?archived=all')), 422, 'an archive filter nobody knows');
$expect($asha->send('dashboards.index.check.list', 'GET', $boards($acme, '?archived[]=only')), 422, 'an archive filter as a list');
$expect($asha->send('dashboards.index.harbour', 'GET', $boards($harbour)), 200, 'the dashboards a moderator can open');
foreach (['missing' => [], 'text' => ['starred' => 'yes'], 'null' => ['starred' => null]] as $case => $body) {
    $expect($asha->send("dashboards.star.check.{$case}", 'PUT', $board11(1, '/star'), $body), 422, "a star with {$case}");
}
$expect($asha->send('dashboards.star.on', 'PUT', $board11(1, '/star'), ['starred' => true]), 200, 'a star');
$expect($asha->send('dashboards.star.off', 'PUT', $board11(1, '/star'), ['starred' => '0']), 200, 'a star taken back, as text');
$expect($asha->send('dashboards.star.archived', 'PUT', $board11(3, '/star'), ['starred' => 1]), 200, 'a star on an archived dashboard');
$expect($asha->send('dashboards.star.elsewhere', 'PUT', $board11(6, '/star'), ['starred' => true]), 404, "a star on Harbour's dashboard through Acme");
$expect($asha->send('dashboards.star.unknown', 'PUT', $boards($acme, '/'.Str::uuid().'/star'), ['starred' => true]), 404, 'a star on a dashboard nobody has');
$expect($asha->send('dashboards.revisions', 'GET', $board11(1, '/revisions')), 200, 'the versions kept');
$expect($asha->send('dashboards.revisions.none', 'GET', $board11(2, '/revisions')), 200, 'a dashboard without versions');
foreach (['1' => 200, '2' => 200, '3' => 200, '9' => 404, '0' => 404] as $number => $status) {
    $expect($asha->send("dashboards.revision.{$number}", 'GET', $board11(1, "/revisions/{$number}")), $status, "version {$number}");
}
$expect($asha->send('dashboards.access', 'GET', $board11(2, '/access')), 200, 'who a restricted dashboard is open to');
$expect($asha->send('dashboards.access.open', 'GET', $board11(1, '/access')), 200, 'who an organization dashboard is open to');
$valid = ['access' => 'restricted', 'shares' => [['type' => 'role', 'id' => $memberRole, 'level' => 'view']]];
foreach ([
    'nothing' => [],
    'access' => ['access' => 'everyone'] + $valid,
    'no-shares' => ['access' => 'organization'],
    'shares-text' => ['shares' => 'all'] + $valid,
    'too-many' => ['shares' => array_fill(0, 101, ['type' => 'role', 'id' => $memberRole, 'level' => 'view'])] + $valid,
    'rows' => ['shares' => [['type' => 'team', 'id' => 'x', 'level' => 'own'], ['level' => 'edit'], 'role']] + $valid,
] as $case => $body) {
    $expect($asha->send("dashboards.access.check.{$case}", 'PUT', $board11(2, '/access'), $body), 422, "access with {$case}");
}
$expect($asha->send('dashboards.access.foreign-role', 'PUT', $board11(2, '/access'), ['shares' => [['type' => 'role', 'id' => $harbourRole, 'level' => 'view']]] + $valid), 422, "a share with Harbour's role");
$expect($asha->send('dashboards.access.foreign-user', 'PUT', $board11(2, '/access'), ['shares' => [['type' => 'user', 'id' => $nobody->getKey(), 'level' => 'view']]] + $valid), 422, 'a share with someone outside');
$expect($asha->send('dashboards.access.archived', 'PUT', $board11(3, '/access'), $valid), 409, 'access to an archived dashboard');
$expect($asha->send('dashboards.access.saved', 'PUT', $board11(2, '/access'), ['access' => 'restricted', 'shares' => [
    ['type' => 'user', 'id' => $viewer->getKey(), 'level' => 'view'],
    ['type' => 'role', 'id' => $memberRole, 'level' => 'edit'],
    ['type' => 'user', 'id' => $viewer->getKey(), 'level' => 'edit'],
    ['type' => 'user', 'id' => $admin->getKey(), 'level' => 'view'],
    ['type' => 'user', 'id' => (string) $twoStep->getKey(), 'level' => 'view'],
]]), 200, 'shares saved, the owner and a repeat left out');
$expect($asha->send('dashboards.access.same', 'PUT', $board11(2, '/access'), ['access' => 'restricted', 'shares' => [
    ['type' => 'role', 'id' => $memberRole, 'level' => 'edit'],
    ['type' => 'user', 'id' => $viewer->getKey(), 'level' => 'view'],
    ['type' => 'user', 'id' => $twoStep->getKey(), 'level' => 'view'],
]]), 200, 'the same shares again');
$expect($asha->send('dashboards.access.opened', 'PUT', $board11(1, '/access'), ['access' => 'restricted', 'shares' => []]), 200, 'an organization dashboard made restricted');
$expect($asha->send('dashboards.access.after', 'GET', $board11(2, '/access')), 200, 'who it is open to now');
foreach (['all' => '', 'search' => '?search=vik', 'email' => '?search=TWOSTEP@', 'role' => '?search=member', 'none' => '?search=zzz', 'empty' => '?search=', 'wildcard' => '?search=%25'] as $case => $query) {
    $expect($asha->send("dashboards.targets.{$case}", 'GET', $targets($acme, $query)), 200, "the share targets, {$case}");
}
$expect($asha->send('dashboards.targets.check.long', 'GET', $targets($acme, '?search='.str_repeat('a', 121))), 422, 'a search too long');
$expect($asha->send('dashboards.targets.check.list', 'GET', $targets($acme, '?search[]=a')), 422, 'a search as a list');
$expect($asha->send('dashboards.targets.harbour', 'GET', $targets($harbour)), 200, 'the share targets for a moderator');
$expect($asha->send('dashboards.archive', 'POST', $board11(1, '/archive')), 200, 'a dashboard archived');
$examples['dashboards.archive']['moments'] = ['data.archived_at'];
$expect($asha->send('dashboards.archive.again', 'POST', $board11(1, '/archive')), 200, 'a dashboard archived again');
$examples['dashboards.archive.again']['moments'] = ['data.archived_at'];
$expect($asha->send('dashboards.archive.already', 'POST', $board11(3, '/archive')), 200, 'a dashboard archived long ago');
$expect($asha->send('dashboards.unarchive', 'POST', $board11(1, '/restore')), 200, 'a dashboard restored');
$expect($asha->send('dashboards.unarchive.again', 'POST', $board11(1, '/restore')), 200, 'a dashboard restored again');
$expect($asha->send('dashboards.archive.elsewhere', 'POST', $board11(6, '/archive')), 404, "Harbour's dashboard through Acme");
$expect($asha->send('dashboards.destroy', 'DELETE', $board11(4)), 204, 'a dashboard deleted');
$expect($asha->send('dashboards.destroy.again', 'DELETE', $board11(4)), 404, 'a dashboard deleted twice');
$expect($asha->send('dashboards.destroy.elsewhere', 'DELETE', $board11(6)), 404, "deleting Harbour's dashboard through Acme");
$expect($asha->send('dashboards.access.harbour.owned', 'GET', $board11(6, '/access', $harbour)), 200, 'who a moderator\'s own dashboard is open to');
$expect($asha->send('dashboards.access.harbour', 'GET', $board11(7, '/access', $harbour)), 403, 'who someone else\'s dashboard is open to');
$expect($asha->send('dashboards.archive.harbour', 'POST', $board11(7, '/archive', $harbour)), 403, 'a moderator archives someone else\'s dashboard');
$expect($asha->send('dashboards.destroy.harbour', 'DELETE', $board11(7, '', $harbour)), 403, 'a moderator deletes someone else\'s dashboard');
$expect($asha->send('dashboards.unarchive.harbour.owned', 'POST', $board11(6, '/restore', $harbour)), 200, 'a moderator restores her own dashboard that was not archived');

$dashboardEffects = <<<'SQL'
    select json_build_object(
        'dashboards', (select json_agg(json_build_object('dashboard', right(d.uuid::text, 2), 'name', d.name, 'access', d.access, 'archived', d.archived_at is not null,
                'archived_by', a.email, 'revision', d.revision, 'touched', d.updated_at > '2026-02-01') order by d.uuid)
            from public.dashboards d left join public.users a on a.id = d.archived_by where d.uuid::text like '00000000-0000-4000-8000-0000000db0%'),
        'shares', (select json_agg(json_build_object('dashboard', right(d.uuid::text, 2), 'role', r.name, 'user', u.email, 'level', s.level) order by d.uuid, r.name, u.email)
            from public.dashboard_shares s join public.dashboards d on d.id = s.dashboard_id left join public.roles r on r.id = s.role_id left join public.users u on u.id = s.user_id
            where d.uuid::text like '00000000-0000-4000-8000-0000000db0%'),
        'preferences', (select json_agg(json_build_object('dashboard', right(d.uuid::text, 2), 'user', u.email, 'starred', p.starred, 'viewed', p.last_viewed_at) order by d.uuid, u.email)
            from public.dashboard_user p join public.dashboards d on d.id = p.dashboard_id join public.users u on u.id = p.user_id
            where d.uuid::text like '00000000-0000-4000-8000-0000000db0%'),
        'revisions', (select count(*) from public.dashboard_revisions r join public.dashboards d on d.id = r.dashboard_id where d.uuid::text like '00000000-0000-4000-8000-0000000db0%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'organization', o.slug, 'subject', l.subject_uuid, 'subject_type', l.subject_type, 'name', l.subject_name,
                'properties', l.properties, 'changes', l.attribute_changes) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id left join public.organizations o on o.id = l.organization_id
            where l.event like 'dashboard.%' and l.subject_uuid::text like '00000000-0000-4000-8000-0000000db0%')
    )::text as effects
    SQL;
$examples['dashboards.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $dashboardEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($dashboardEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::table('activity_log')->where('event', 'like', 'dashboard.%')->whereRaw("subject_uuid::text like '00000000-0000-4000-8000-0000000db0%'")->delete();
DB::table('dashboards')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000db0%'")->delete();

// Part 11b: saving dashboards (spec 041, T072). A new dashboard, saving over one, a copy
// and bringing back a kept version, with every check of the dashboard document: the
// validator's rules, then the panel checks one at a time against the organization's
// devices, their applied profiles, workflows and geofences.
$boardSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        board bigint := nextval('public.devices_id_seq');
        spare bigint := nextval('public.devices_id_seq');
        foreign_meter bigint := nextval('public.devices_id_seq');
        second bigint := nextval('public.devices_id_seq');
        profile text := '{"parameters":['
            '{"uuid":"00000000-0000-4000-8000-0000000db1a1","key":"temperature","label":"Temperature","data_type":"number","unit":"°C","kind":"measurement"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a2","key":"pressure","label":"Pressure","data_type":"number","unit":"kPa"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a3","key":"running","label":"Running","data_type":"boolean"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a4","key":"mode","label":"Mode","data_type":"enum"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a5","key":"colour","label":"Colour","data_type":"string","format":"hex_color","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a6","key":"energy","label":"Energy","data_type":"number","unit":"kWh","kind":"counter"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a7","key":"setpoint","label":"Setpoint","data_type":"number","unit":"°C","accepts_command":true,"reports_state":true,"display":{"widget":"slider"}},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a8","key":"derived","label":"Derived","data_type":"number","kind":"derived","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1a9","key":"note","label":"Note","data_type":"string"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1aa","key":"pulses","label":"Pulses","data_type":"integer","unit":"kWh","kind":"counter"},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1ab","key":"hue","label":"Hue","data_type":"string","display":{"widget":"color"}},'
            '{"uuid":"00000000-0000-4000-8000-0000000db1ac","key":"lamp","label":"Lamp","data_type":"boolean","accepts_command":true,"reports_state":true}]}';
        mappings jsonb := '[{"parameter_uuid":"00000000-0000-4000-8000-0000000db1a5","command_metric":"colour/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000db1a7","command_metric":"setpoint/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000db1a8","command_metric":"derived/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000db1ac","metric":"lamp"}]';
        first_panel text := '[{"id":"p-1","schema_version":2,"type":"status","title":"First","description":"","config":{"sources":[{"device_uuid":"00000000-0000-4000-8000-0000000db1d1",'
            '"parameter_uuid":"00000000-0000-4000-8000-0000000db1a2","device_name":"Board meter","label":"Pressure","unit":"kPa","data_type":"number","format":null,"display_widget":null,'
            '"precision":null,"color":"#2563eb","base":{"label":"Current","color":"#64748b"},"thresholds":[]}]}}]';
    begin
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', board, 'uuid', '00000000-0000-4000-8000-0000000db1d1', 'code', 'board-41',
            'name', 'Board meter', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', null, 'entity_id', null,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c1', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000db1c1',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c1')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', spare, 'uuid', '00000000-0000-4000-8000-0000000db1d2', 'code', 'board-42',
            'name', 'Spare meter', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', null, 'entity_id', null,
            'lifecycle', 'deactivated', 'applied_configuration_uuid', null, 'desired_configuration_uuid', null,
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c2')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', foreign_meter, 'uuid', '00000000-0000-4000-8000-0000000db1d3', 'code', 'board-43',
            'organization_id', harbour, 'name', 'Harbour meter', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', null, 'entity_id', null,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c3', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000db1c3',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c3')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', second, 'uuid', '00000000-0000-4000-8000-0000000db1d4', 'code', 'board-44',
            'name', 'Second meter', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', null, 'entity_id', null,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c4', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000db1c4',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000db1c4')) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000db1c1', board, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000db1c2', spare, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000db1c3', foreign_meter, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000db1c4', second, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00');
        insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at, deployment_generation, deployment_status) values
            ('00000000-0000-4000-8000-0000000db1f1', acme, 'Board alerts', '{"schema_version":"automation-workflow.v2"}', '{}', repeat('b', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 0, 'draft'),
            ('00000000-0000-4000-8000-0000000db1f2', harbour, 'Harbour alerts', '{"schema_version":"automation-workflow.v2"}', '{}', repeat('b', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00', 0, 'draft');
        insert into public.geofences (uuid, organization_id, name, geometry, revision, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000db1e1', acme, 'Board yard', '{"type":"Polygon","coordinates":[]}', 1, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000db1e2', harbour, 'Harbour yard', '{"type":"Polygon","coordinates":[]}', 1, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');

        insert into public.dashboards (uuid, organization_id, name, widgets, layouts, created_by, updated_by, created_at, updated_at, revision, defaults, tags, folder, access) values
            ('00000000-0000-4000-8000-0000000db1b1', acme, 'B11 board', first_panel::jsonb, '{"lg":[{"i":"p-1","x":0,"y":0,"w":4,"h":8}]}', asha, asha,
             '2026-01-11 08:00:00+00', '2026-01-12 08:00:00+00', 3, '{"range":{"mode":"relative","preset":"6h"},"timezone":"browser","refresh":5}', '["ops"]', 'Plant', 'organization'),
            ('00000000-0000-4000-8000-0000000db1b2', acme, 'B11 restricted', '[]', '{}', asha, asha, '2026-01-11 09:00:00+00', '2026-01-11 09:00:00+00', 1, null, '["night"]', 'Night', 'restricted'),
            ('00000000-0000-4000-8000-0000000db1b3', acme, 'B11 archived', '[]', '{}', asha, asha, '2026-01-11 10:00:00+00', '2026-01-11 10:00:00+00', 1, null, '[]', null, 'organization'),
            ('00000000-0000-4000-8000-0000000db1b4', acme, 'B11 many', '[]', '{}', asha, asha, '2026-01-11 11:00:00+00', '2026-01-11 11:00:00+00', 50, null, '[]', null, 'organization'),
            ('00000000-0000-4000-8000-0000000db1b5', harbour, 'B11 harbour', '[]', '{}', asha, asha, '2026-01-11 12:00:00+00', '2026-01-11 12:00:00+00', 1, null, '[]', null, 'organization');
        update public.dashboards set archived_at = '2026-01-13 07:00:00+00', archived_by = asha where uuid = '00000000-0000-4000-8000-0000000db1b3';
        insert into public.dashboard_revisions (dashboard_id, revision, name, widgets, layouts, defaults, tags, folder, created_by, created_at, updated_at, origin)
        select d.id, v.revision, v.name, v.widgets::jsonb, v.layouts::jsonb, v.defaults::json, v.tags::jsonb, v.folder, asha, v.at::timestamptz, v.at::timestamptz, null
          from public.dashboards d,
               (values (1, 'B11 first', first_panel, '{"lg":[{"i":"p-1","x":0,"y":0,"w":4,"h":8}]}', null, '[]', null, '2026-01-11 08:00:00+00'),
                       (2, 'B11 broken', replace(first_panel, '0000000db1a2', '0000000db1ff'), '{"lg":[{"i":"p-1","x":0,"y":0,"w":4,"h":8}]}',
                        '{"range":{"mode":"relative","preset":"1h"},"timezone":"utc","refresh":10}', '["ops"]', 'Plant', '2026-01-11 09:00:00+00'),
                       (3, 'B11 board', first_panel, '{"lg":[{"i":"p-1","x":0,"y":0,"w":4,"h":8}]}',
                        '{"range":{"mode":"relative","preset":"6h"},"timezone":"browser","refresh":5}', '["ops"]', 'Plant', '2026-01-12 08:00:00+00'))
               as v (revision, name, widgets, layouts, defaults, tags, folder, at)
         where d.uuid = '00000000-0000-4000-8000-0000000db1b1';
        insert into public.dashboard_revisions (dashboard_id, revision, name, widgets, layouts, defaults, tags, folder, created_by, created_at, updated_at, origin)
        select d.id, n, 'B11 many', '[]', '{}', null, '[]', null, asha, '2026-01-11 11:00:00+00', '2026-01-11 11:00:00+00', null
          from public.dashboards d, generate_series(1, 50) n where d.uuid = '00000000-0000-4000-8000-0000000db1b4';
        insert into public.dashboard_shares (dashboard_id, role_id, user_id, level, created_at, updated_at)
        select d.id, s.role_id, s.user_id, s.level, '2026-01-11 09:00:00', '2026-01-11 09:00:00'
          from public.dashboards d,
               (values ((select id from public.roles where organization_id = acme and name = 'member'), null::bigint, 'view'), (null, vik, 'edit')) as s (role_id, user_id, level)
         where d.uuid = '00000000-0000-4000-8000-0000000db1b2';
    end $$;
    SQL;
DB::unprepared($boardSetup);
$examples['boards.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $boardSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$board = static fn (string $n, string $more = '', ?Organization $organization = null): string => $boards($organization ?? $acme, '/00000000-0000-4000-8000-0000000db1b'.$n.$more);
$meter = '00000000-0000-4000-8000-0000000db1d1';
$spareMeter = '00000000-0000-4000-8000-0000000db1d2';
$harbourMeter = '00000000-0000-4000-8000-0000000db1d3';
$secondMeter = '00000000-0000-4000-8000-0000000db1d4';
$parameter = static fn (string $n): string => '00000000-0000-4000-8000-0000000db1a'.$n;
$source = static fn (string $device, string $n, array $more = []): array => ['device_uuid' => $device, 'parameter_uuid' => $parameter($n), 'label' => '', 'unit' => null,
    'data_type' => 'number', 'color' => '#2563eb', 'base' => ['label' => 'Current', 'color' => '#64748b'], 'thresholds' => [], ...$more];
$panel = static fn (string $id, string $type, array $config, array $more = []): array => ['id' => $id, 'schema_version' => 2, 'type' => $type, 'title' => 'Panel '.$id, 'config' => $config, ...$more];
$relative = ['range' => ['mode' => 'relative', 'preset' => '6h'], 'timezone' => 'browser', 'refresh' => 5];
// A document of the given panels, each in the large layout one under the other.
$document = static function (array $widgets, array $more = []) use ($relative): array {
    $layout = [];
    foreach ($widgets as $at => $widget) {
        if (is_string($widget['id'] ?? null)) {
            $layout[] = ['i' => $widget['id'], 'x' => 0, 'y' => $at * 8, 'w' => 6, 'h' => 8];
        }
    }

    return ['name' => 'B11 check', 'widgets' => $widgets, 'layouts' => ['lg' => $layout], 'defaults' => $relative, ...$more];
};
$status = static fn (array $sources, array $more = []): array => $document([$panel('s-1', 'status', ['sources' => $sources])], $more);

$guest = $browser();
$guest->send('boards.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('boards.store.guest', 'POST', $boards($acme), $status([$source($meter, '2')])), 401, 'a guest saves a dashboard');

$vik = $browser();
$vik->signIn('boards.login.viewer', $viewer->email);
$expect($vik->send('boards.store.viewer', 'POST', $boards($acme), $status([$source($meter, '2')])), 403, 'a member without Dashboard.create saves a dashboard');
$expect($vik->send('boards.update.viewer', 'PUT', $board('1'), $status([$source($meter, '2')], ['revision' => 3])), 403, 'a member saves over a dashboard she may only view');
$expect($vik->send('boards.update.shared', 'PUT', $board('2'), $status([$source($meter, '2')], ['revision' => 1, 'name' => 'B11 restricted'])), 200, 'a member saves over a dashboard shared with her to edit');
$examples['boards.update.shared']['moments'] = ['data.updated_at'];
$expect($vik->send('boards.duplicate.viewer', 'POST', $board('1', '/duplicate'), ['name' => 'Mine']), 403, 'a member without Dashboard.create copies a dashboard');
$expect($vik->send('boards.restore.viewer', 'POST', $board('1', '/revisions/1/restore'), ['revision' => 3]), 403, 'a member brings back a version of a dashboard she may only view');

$asha = $browser();
$asha->signIn('boards.login.admin', $admin->email);
$checks = [
    'empty' => [],
    'types' => ['name' => 5, 'revision' => 'x', 'widgets' => 'x', 'layouts' => 'x', 'tags' => 'x', 'folder' => 5, 'defaults' => 'x'],
    'defaults' => $document([], ['defaults' => ['range' => ['mode' => 'absolute', 'from' => 'not a date', 'to' => '2099-01-01'], 'timezone' => 'site', 'refresh' => 7, 'extra' => 1]]),
    'range-order' => $document([], ['defaults' => ['range' => ['mode' => 'absolute', 'from' => '2026-02-01T00:00:00Z', 'to' => '2026-01-01T00:00:00Z'], 'timezone' => 'utc', 'refresh' => 0]]),
    'range-long' => $document([], ['defaults' => ['range' => ['mode' => 'absolute', 'from' => '2024-01-01T00:00:00Z', 'to' => '2026-01-01T00:00:00Z'], 'timezone' => 'utc', 'refresh' => 0]]),
    'range-relative' => $document([], ['defaults' => ['range' => ['mode' => 'relative'], 'timezone' => 'browser', 'refresh' => 5]]),
    'range-preset' => $document([], ['defaults' => ['range' => ['mode' => 'relative', 'preset' => '2h'], 'timezone' => 'browser', 'refresh' => '5']]),
    'range-mode' => $document([], ['defaults' => ['range' => ['mode' => 'sliding', 'preset' => '1h', 'from' => '2026-01-01'], 'timezone' => 'browser', 'refresh' => 5]]),
    'widget-shape' => $document([
        ['id' => 'a', 'schema_version' => 1, 'type' => 'pie', 'title' => '', 'description' => 5, 'config' => ['sources' => 'x', 'bogus' => 1], 'extra' => 1],
        $panel('a', 'status', ['sources' => [$source($meter, '2')]]),
        'a panel',
        ['id' => str_repeat('i', 101), 'schema_version' => '2', 'type' => 'status', 'title' => str_repeat('t', 121), 'description' => str_repeat('d', 1001), 'config' => 'x'],
    ]),
    'widget-needs' => $document([$panel('g', 'gauge', ['sources' => []]), $panel('t', 'text', ['sources' => []]), $panel('h', 'device_health', ['sources' => []]),
        $panel('n', 'timeseries', ['sources' => [], 'min' => 'low', 'text' => 5, 'devices' => [], 'columns' => 5, 'bucket' => '2h', 'period' => 'week', 'trail_window' => '2d',
            'show_trails' => 'yes', 'show_labels' => 2, 'alert_limits' => 'on', 'workflow_uuid' => 'x', 'geofence_uuid' => 'y', 'location_device_uuids' => ['z', null]])]),
    'widget-config' => $document([$panel('c', 'device_health', ['sources' => [], 'devices' => [['device_uuid' => 'x', 'device_name' => 5, 'extra' => 1], 'b', []]]),
        $panel('d', 'text', ['sources' => [], 'text' => str_repeat('x', 4001)]), $panel('e', 'gauge', ['sources' => [], 'min' => 0, 'max' => 'high'])]),
    'sources' => $document([$panel('s', 'status', ['sources' => [
        ['device_uuid' => 'x', 'parameter_uuid' => 5, 'device_name' => 5, 'label' => 5, 'unit' => str_repeat('u', 101), 'data_type' => 5, 'format' => 5, 'display_widget' => 5,
            'precision' => 11, 'color' => 'red', 'base' => ['label' => '', 'color' => '#12345', 'extra' => 1], 'thresholds' => [['value' => 'a', 'label' => '', 'color' => '#zzzzzz', 'extra' => 1], 'x'],
            'state_colors' => [['value' => '', 'color' => '#000000'], ['value' => 5, 'color' => '#000000'], ['value' => str_repeat('v', 121), 'color' => 'black'], ['value' => false, 'color' => '#ffffff', 'x' => 1]], 'extra' => 1],
        ['device_uuid' => $meter, 'parameter_uuid' => $parameter('2'), 'data_type' => 'number', 'color' => '#2563eb', 'base' => 'x', 'thresholds' => 'x', 'precision' => '2.5', 'state_colors' => 'x'],
        ['device_uuid' => $meter],
    ]])]),
    'layouts' => $document([$panel('a', 'status', ['sources' => [$source($meter, '2')]])], ['layouts' => ['xl' => [], 'lg' => [['i' => 'a', 'x' => 13, 'y' => -1, 'w' => 0, 'h' => 201, 'z' => 1], ['i' => 5], 'x']]]),
    'layouts-list' => $document([], ['layouts' => [[]]]),
    'tags' => $document([], ['tags' => [...array_map(fn (int $n) => 'tag '.$n, range(1, 10)), str_repeat('t', 33)], 'folder' => str_repeat('f', 61), 'name' => str_repeat('n', 121)]),
    'tags-blank' => $document([], ['tags' => ['ops', '   ', null, 5]]),
    'settings' => $document([$panel('s', 'status', ['sources' => [$source($meter, '2')], 'min' => 1])]),
    'text-sources' => $document([$panel('t', 'text', ['sources' => [$source($meter, '2')], 'text' => 'Hello'])]),
    'health-foreign' => $document([$panel('h', 'device_health', ['sources' => [], 'devices' => [['device_uuid' => $meter], ['device_uuid' => $harbourMeter]]])]),
    'health-twice' => $document([$panel('h', 'device_health', ['sources' => [], 'devices' => [['device_uuid' => $meter], ['device_uuid' => $meter]]])]),
    'health-sources' => $document([$panel('h', 'device_health', ['sources' => [$source($meter, '2')], 'devices' => [['device_uuid' => $meter]]])]),
    'gauge-range' => $document([$panel('g', 'gauge', ['sources' => [$source($meter, '2')], 'min' => 10, 'max' => '5'])]),
    'gauge-many' => $document([$panel('g', 'gauge', ['sources' => [$source($meter, '1'), $source($meter, '2'), $source($meter, '6'), $source($meter, '7'), $source($secondMeter, '1')], 'min' => 0, 'max' => 100])]),
    'gauge-boolean' => $document([$panel('g', 'gauge', ['sources' => [$source($meter, '3')], 'min' => 0, 'max' => 1])]),
    'location-sources' => $document([$panel('l', 'location', ['sources' => [$source($meter, '2')], 'location_device_uuids' => [$meter]])]),
    'location-none' => $document([$panel('l', 'location', ['sources' => []])]),
    'location-twice' => $document([$panel('l', 'location', ['sources' => [], 'location_device_uuids' => [$meter, $meter]])]),
    'location-foreign' => $document([$panel('l', 'location', ['sources' => [], 'location_device_uuids' => [$meter, $harbourMeter]])]),
    'location-fence' => $document([$panel('l', 'location', ['sources' => [], 'location_device_uuids' => [$meter], 'geofence_uuid' => '00000000-0000-4000-8000-0000000db1e2'])]),
    'location-workflow' => $document([$panel('l', 'location', ['sources' => [], 'workflow_uuid' => '00000000-0000-4000-8000-0000000db1f2'])]),
    'alerts-none' => $document([$panel('a', 'alerts', ['sources' => []])]),
    'alerts-foreign' => $document([$panel('a', 'alerts', ['sources' => [], 'workflow_uuid' => '00000000-0000-4000-8000-0000000db1f2'])]),
    'alerts-sources' => $document([$panel('a', 'alerts', ['sources' => [$source($meter, '2')], 'workflow_uuid' => '00000000-0000-4000-8000-0000000db1f1'])]),
    'parameter-none' => $document([$panel('s', 'status', ['sources' => []])]),
    'parameter-workflow' => $document([$panel('s', 'timeseries', ['sources' => [$source($meter, '2')], 'workflow_uuid' => '00000000-0000-4000-8000-0000000db1f1'])]),
    'columns' => $document([$panel('s', 'timeseries', ['sources' => [$source($meter, '2')], 'columns' => 2])]),
    'source-twice' => $status([$source($meter, '2'), $source($meter, '2', ['label' => 'Again'])]),
    'source-unknown' => $status([$source($meter, 'f')]),
    'source-foreign' => $status([$source($harbourMeter, '2')]),
    'source-case' => $status([$source(strtoupper($meter), '2')]),
    'controls-unapplied' => $document([$panel('c', 'controls', ['sources' => [$source($spareMeter, '7')]])]),
    'controls-derived' => $document([$panel('c', 'controls', ['sources' => [$source($meter, '8')]])]),
    'controls-unmapped' => $document([$panel('c', 'controls', ['sources' => [$source($meter, 'c')]])]),
    'controls-reading' => $document([$panel('c', 'controls', ['sources' => [$source($meter, '2')]])]),
    'consumption-reading' => $document([$panel('c', 'consumption', ['sources' => [$source($meter, '1')]])]),
    'consumption-many' => $document([$panel('c', 'consumption', ['sources' => [$source($meter, '6'), $source($meter, 'a'), $source($secondMeter, '6'), $source($secondMeter, 'a'), $source($spareMeter, '6')]])]),
    'consumption-bucket' => $document([$panel('c', 'consumption', ['sources' => [$source($meter, '6')], 'period' => 'month', 'bucket' => '1h'])]),
    'consumption-units' => $document([$panel('c', 'consumption', ['sources' => [$source($meter, '6'), $source($meter, 'a')]]), $panel('t', 'timeseries', ['sources' => [$source($meter, '1'), $source($meter, '2')]])]),
    'state-number' => $document([$panel('h', 'state_history', ['sources' => [$source($meter, '2')]])]),
    'colour-plain' => $document([$panel('h', 'color_history', ['sources' => [$source($meter, '9')]])]),
    'thresholds-text' => $status([$source($meter, '9', ['thresholds' => [['value' => 1, 'label' => 'High', 'color' => '#dc2626']]])]),
    'timeseries-boolean' => $document([$panel('t', 'timeseries', ['sources' => [$source($meter, '3')]])]),
    'state-colours' => $document([$panel('h', 'state_history', ['sources' => [$source($meter, '3', ['state_colors' => [['value' => true, 'color' => '#16a34a'], ['value' => 'on', 'color' => '#dc2626']]])]])]),
    'state-text' => $document([$panel('h', 'state_history', ['sources' => [$source($meter, '4', ['state_colors' => [['value' => 'auto', 'color' => '#16a34a'], ['value' => false, 'color' => '#dc2626']]])]])]),
    'state-twice' => $document([$panel('h', 'state_history', ['sources' => [$source($meter, '4', ['state_colors' => [['value' => 'auto', 'color' => '#16a34a'], ['value' => 'auto', 'color' => '#dc2626']]])]])]),
    'thresholds-twice' => $status([$source($meter, '2', ['thresholds' => [['value' => 5, 'label' => 'High', 'color' => '#dc2626'], ['value' => '5.0', 'label' => 'Higher', 'color' => '#7f1d1d']]])]),
    'thresholds-infinite' => $status([$source($meter, '2', ['thresholds' => [['value' => '1e400', 'label' => 'Far', 'color' => '#dc2626']]])]),
    'layout-missing' => $document([$panel('a', 'status', ['sources' => [$source($meter, '2')]]), $panel('b', 'status', ['sources' => [$source($meter, '1')]])], ['layouts' => ['lg' => [['i' => 'a', 'x' => 0, 'y' => 0, 'w' => 4, 'h' => 8]]]]),
    'layout-outside' => $document([$panel('a', 'status', ['sources' => [$source($meter, '2')]])], ['layouts' => ['lg' => [['i' => 'a', 'x' => 0, 'y' => 0, 'w' => 4, 'h' => 8]], 'sm' => [['i' => 'a', 'x' => 4, 'y' => 0, 'w' => 4, 'h' => 8]]]]),
    'layout-extra' => $document([$panel('a', 'status', ['sources' => [$source($meter, '2')]])], ['layouts' => ['lg' => [['i' => 'a', 'x' => 0, 'y' => 0, 'w' => 4, 'h' => 8], ['i' => 'z', 'x' => 4, 'y' => 0, 'w' => 4, 'h' => 8]]]]),
    'layout-twice' => $document([$panel('a', 'status', ['sources' => [$source($meter, '2')]])], ['layouts' => ['lg' => [['i' => 'a', 'x' => 0, 'y' => 0, 'w' => 4, 'h' => 8], ['i' => 'a', 'x' => 4, 'y' => 0, 'w' => 4, 'h' => 8]]]]),
];
foreach ($checks as $check => $body) {
    $expect($asha->send('boards.store.check.'.$check, 'POST', $boards($acme), $body), 422, 'a dashboard that fails the check '.$check);
}

// Everything a saved document gains or loses: parameter metadata from the applied profile,
// thresholds in order, tags without repeats, a blank folder, settings only the panel uses.
$full = $document([
    $panel('status', 'status', ['sources' => [$source($meter, '1', ['label' => '  ', 'unit' => 'F', 'data_type' => 'string', 'device_name' => 'Old name', 'precision' => 1,
        'thresholds' => [['value' => '30', 'label' => 'Hot', 'color' => '#dc2626'], ['value' => 10.5, 'label' => 'Warm', 'color' => '#f59e0b']]])]], ['description' => 'Line A']),
    $panel('chart', 'timeseries', ['sources' => [$source($meter, '1', ['label' => 'Inlet']), $source($secondMeter, '1', ['label' => '0'])], 'alert_limits' => false]),
    $panel('chart-2', 'timeseries', ['sources' => [$source($meter, '2', ['state_colors' => [['value' => true, 'color' => '#16a34a']]])], 'alert_limits' => '1']),
    $panel('controls', 'controls', ['sources' => [$source($meter, '7', ['thresholds' => [['value' => 1, 'label' => 'Gone', 'color' => '#dc2626']]]), $source($meter, '5')], 'columns' => '2']),
    $panel('controls-2', 'controls', ['sources' => [$source($meter, '7')], 'columns' => 'auto']),
    $panel('states', 'state_history', ['sources' => [$source($meter, '3', ['state_colors' => [['value' => true, 'color' => '#16a34a'], ['value' => false, 'color' => '#64748b']]]),
        $source($meter, '4', ['state_colors' => [['value' => 'auto', 'color' => '#2563eb']], 'thresholds' => [['value' => 1, 'label' => 'x', 'color' => '#000000']]])]]),
    $panel('colours', 'color_history', ['sources' => [$source($meter, '5'), $source($meter, 'b')]]),
    $panel('gauge', 'gauge', ['sources' => [$source($meter, '2')], 'min' => '0', 'max' => 250]),
    $panel('energy', 'consumption', ['sources' => [$source($meter, '6'), $source($secondMeter, 'a')], 'period' => 'month', 'bucket' => 'auto']),
    $panel('notes', 'text', ['sources' => [], 'text' => 'Shift handover at 06:00.']),
    $panel('health', 'device_health', ['sources' => [], 'devices' => [['device_uuid' => $meter, 'device_name' => 'Old'], ['device_uuid' => $secondMeter]]]),
    $panel('map', 'location', ['sources' => [], 'location_device_uuids' => [$meter, $secondMeter], 'geofence_uuid' => '00000000-0000-4000-8000-0000000db1e1', 'show_trails' => true,
        'show_labels' => '0', 'trail_window' => '24h']),
    $panel('alerts', 'alerts', ['sources' => [], 'workflow_uuid' => '00000000-0000-4000-8000-0000000db1f1'], ['description' => null]),
    $panel('table', 'table', ['sources' => [$source($meter, '2'), $source($meter, '9'), $source($spareMeter, '1')]]),
], ['name' => '  B11 made  ', 'tags' => ['Ops', 'ops', ' Floor ', 'OPS'], 'folder' => '   ', 'uuid' => '00000000-0000-4000-8000-0000000db1b1', 'access' => 'restricted', 'revision' => 7,
    'layouts' => ['lg' => [], 'xs' => []], 'defaults' => ['range' => ['mode' => 'absolute', 'from' => '2026-01-01T00:00:00Z', 'to' => '2026-01-31T00:00:00+05:30'], 'timezone' => 'utc', 'refresh' => 60]]);
foreach ($full['widgets'] as $at => $widget) {
    $full['layouts']['lg'][] = ['i' => $widget['id'], 'x' => ($at % 2) * 6, 'y' => intdiv($at, 2) * 8, 'w' => 6, 'h' => 8];
    $full['layouts']['xs'][] = ['i' => $widget['id'], 'x' => 0, 'y' => $at * 8, 'w' => 1, 'h' => 8];
}
$expect($asha->send('boards.store', 'POST', $boards($acme), $full), 200, 'a dashboard saved with every kind of panel');
$examples['boards.store']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['boards.store']['generated'] = ['data.uuid'];
$made = $examples['boards.store']['response']['body']->data->uuid;
$expect($asha->send('boards.store.harbour', 'POST', $boards($harbour), $document([], ['name' => 'B11 harbour made'])), 200, 'a moderator saves a dashboard');
$examples['boards.store.harbour']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['boards.store.harbour']['generated'] = ['data.uuid'];

$changed = $status([$source($meter, '2', ['thresholds' => [['value' => 50, 'label' => 'High', 'color' => '#dc2626']]])], ['revision' => 3, 'name' => 'B11 board renamed', 'tags' => ['ops', 'night'], 'folder' => 'Plant']);
$expect($asha->send('boards.update.check.revision', 'PUT', $board('1'), $status([$source($meter, '2')])), 422, 'saving over a dashboard without the version it was read at');
$expect($asha->send('boards.update.check.revision-text', 'PUT', $board('1'), $status([$source($meter, '2')], ['revision' => 'three'])), 422, 'a version that is no number');
$expect($asha->send('boards.update.check.invalid', 'PUT', $board('3'), $status([$source($meter, 'f')], ['revision' => 1])), 422, 'an archived dashboard saved with a broken document');
$expect($asha->send('boards.update.stale', 'PUT', $board('1'), [...$changed, 'revision' => 2]), 409, 'saving over a dashboard that changed since');
$expect($asha->send('boards.update.archived', 'PUT', $board('3'), $status([$source($meter, '2')], ['revision' => 1])), 409, 'saving over an archived dashboard');
$expect($asha->send('boards.update.elsewhere', 'PUT', $board('5'), $status([$source($meter, '2')], ['revision' => 1])), 404, "saving over Harbour's dashboard through Acme");
$expect($asha->send('boards.update.missing', 'PUT', $boards($acme, '/00000000-0000-4000-8000-0000000db1bf'), $status([$source($meter, '2')], ['revision' => 1])), 404, 'saving over no dashboard');
$expect($asha->send('boards.update', 'PUT', $board('1'), $changed), 200, 'a dashboard saved over');
$examples['boards.update']['moments'] = ['data.updated_at'];
$expect($asha->send('boards.update.same', 'PUT', $board('1'), [...$changed, 'revision' => 4]), 200, 'a dashboard saved again as it is');
$examples['boards.update.same']['moments'] = ['data.updated_at'];
$expect($asha->send('boards.update.prune', 'PUT', $board('4'), $document([], ['name' => 'B11 many', 'revision' => 50])), 200, 'the fifty-first version of a dashboard');
$examples['boards.update.prune']['moments'] = ['data.updated_at'];
$expect($asha->send('boards.update.made', 'PUT', $boards($acme, '/'.$made), [...$full, 'revision' => 1, 'name' => 'B11 made again']), 200, 'the new dashboard saved over');
$examples['boards.update.made']['moments'] = ['data.created_at', 'data.updated_at'];

$expect($asha->send('boards.duplicate.check', 'POST', $board('2', '/duplicate'), []), 422, 'a copy without a name');
$expect($asha->send('boards.duplicate.check.long', 'POST', $board('2', '/duplicate'), ['name' => str_repeat('n', 121)]), 422, 'a copy with a long name');
$expect($asha->send('boards.duplicate.check.blank', 'POST', $board('2', '/duplicate'), ['name' => '   ']), 422, 'a copy with a blank name');
$expect($asha->send('boards.duplicate.check.list', 'POST', $board('2', '/duplicate'), ['name' => ['x']]), 422, 'a copy named with a list');
$expect($asha->send('boards.duplicate', 'POST', $board('2', '/duplicate'), ['name' => '  B11 copy  ']), 200, 'a restricted dashboard copied with its shares');
$examples['boards.duplicate']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['boards.duplicate']['generated'] = ['data.uuid'];
$expect($asha->send('boards.duplicate.archived', 'POST', $board('3', '/duplicate'), ['name' => 'B11 archived copy']), 200, 'an archived dashboard copied');
$examples['boards.duplicate.archived']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['boards.duplicate.archived']['generated'] = ['data.uuid'];
$expect($asha->send('boards.duplicate.saved', 'POST', $board('1', '/duplicate'), ['name' => 'B11 board copy']), 200, 'a saved dashboard copied');
$examples['boards.duplicate.saved']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['boards.duplicate.saved']['generated'] = ['data.uuid'];
$expect($asha->send('boards.duplicate.elsewhere', 'POST', $board('5', '/duplicate'), ['name' => 'x']), 404, "copying Harbour's dashboard through Acme");

$expect($asha->send('boards.restore.check', 'POST', $board('1', '/revisions/1/restore'), []), 422, 'bringing back a version without the version the dashboard was read at');
$expect($asha->send('boards.restore.check.zero', 'POST', $board('1', '/revisions/1/restore'), ['revision' => 0]), 422, 'a dashboard version of zero');
$expect($asha->send('boards.restore.stale', 'POST', $board('1', '/revisions/1/restore'), ['revision' => 3]), 409, 'bringing back a version of a dashboard that changed since');
$expect($asha->send('boards.restore.missing', 'POST', $board('1', '/revisions/99/restore'), ['revision' => 5]), 404, 'bringing back a version that is not kept');
$expect($asha->send('boards.restore.invalid', 'POST', $board('1', '/revisions/2/restore'), ['revision' => 5]), 422, 'bringing back a version that no longer validates');
$expect($asha->send('boards.restore.archived', 'POST', $board('3', '/revisions/1/restore'), ['revision' => 1]), 409, 'bringing back a version of an archived dashboard');
$expect($asha->send('boards.restore', 'POST', $board('1', '/revisions/1/restore'), ['revision' => 5]), 200, 'a version brought back');
$examples['boards.restore']['moments'] = ['data.updated_at'];
$expect($asha->send('boards.restore.latest', 'POST', $board('1', '/revisions/6/restore'), ['revision' => 6]), 200, 'the latest version brought back');
$examples['boards.restore.latest']['moments'] = ['data.updated_at'];
$expect($asha->send('boards.revisions', 'GET', $board('1', '/revisions')), 200, 'the versions after saves and restores');
$examples['boards.revisions']['moments'] = ['data.0.created_at', 'data.1.created_at', 'data.2.created_at', 'data.3.created_at'];

$boardEffects = <<<'SQL'
    with kept as (select d.*, case when d.uuid::text like '00000000-0000-4000-8000-0000000db1%' then right(d.uuid::text, 2) else 'made' end as label
                    from public.dashboards d where d.name like 'B11%')
    select json_build_object(
        'dashboards', (select json_agg(json_build_object('dashboard', k.label, 'organization', o.slug, 'name', k.name, 'access', k.access, 'revision', k.revision, 'folder', k.folder,
                'tags', k.tags, 'defaults', k.defaults, 'widgets', k.widgets, 'layouts', k.layouts, 'created_by', c.email, 'updated_by', u.email, 'archived', k.archived_at is not null,
                'touched', k.updated_at > '2026-02-01', 'created', k.created_at > '2026-02-01') order by k.label, k.name)
            from kept k join public.organizations o on o.id = k.organization_id left join public.users c on c.id = k.created_by left join public.users u on u.id = k.updated_by),
        'shares', (select json_agg(json_build_object('dashboard', k.label, 'name', k.name, 'role', r.name, 'user', u.email, 'level', s.level) order by k.label, k.name, r.name, u.email)
            from public.dashboard_shares s join kept k on k.id = s.dashboard_id left join public.roles r on r.id = s.role_id left join public.users u on u.id = s.user_id),
        'revisions', (select json_agg(json_build_object('dashboard', k.label, 'name', k.name, 'revision', r.revision, 'as', r.name, 'by', u.email, 'origin', r.origin, 'widgets', r.widgets,
                'layouts', r.layouts, 'defaults', r.defaults, 'tags', r.tags, 'folder', r.folder, 'new', r.created_at > '2026-02-01') order by k.label, k.name, r.revision)
            from public.dashboard_revisions r join kept k on k.id = r.dashboard_id left join public.users u on u.id = r.created_by where k.uuid::text <> '00000000-0000-4000-8000-0000000db1b4' or r.revision < 3 or r.revision > 49),
        'many', (select json_build_object('count', count(*), 'first', min(r.revision), 'last', max(r.revision)) from public.dashboard_revisions r join kept k on k.id = r.dashboard_id
            where k.uuid::text = '00000000-0000-4000-8000-0000000db1b4'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'organization', o.slug, 'subject', coalesce(k.label, 'gone'), 'subject_type', l.subject_type,
                'name', l.subject_name, 'properties', l.properties, 'changes', l.attribute_changes) order by l.id)
            from public.activity_log l left join kept k on k.uuid = l.subject_uuid left join public.users u on u.id = l.causer_id left join public.organizations o on o.id = l.organization_id
            where l.event like 'dashboard.%' and l.subject_name like 'B11%')
    )::text as effects
    SQL;
$examples['boards.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $boardEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($boardEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::table('activity_log')->where('event', 'like', 'dashboard.%')->where('subject_name', 'like', 'B11%')->delete();
DB::table('dashboards')->where('name', 'like', 'B11%')->delete();
DB::table('geofences')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000db1e%'")->delete();
DB::table('automation_workflows')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000db1f%'")->delete();
DB::table('device_configurations')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000db1c%'")->delete();
DB::table('devices')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000db1d%'")->delete();

DB::table('activity_log')->where('event', 'workflow.draft_saved')->delete();
DB::table('automation_workflow_revisions')->whereIn('automation_workflow_id', DB::table('automation_workflows')
    ->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a1f%'")->orWhere('name', 'Recorded fence')->select('id'))->delete();
DB::table('automation_workflows')->where('name', 'Recorded fence')->delete();
DB::table('device_configurations')->where('uuid', $tankConfiguration)->delete();
DB::table('devices')->where('uuid', $tank)->delete();

DB::table('activity_log')->where('event', 'automation.settings_changed')->where('organization_id', $acme->getKey())->delete();
DB::table('automation_actions')->where('id', 'like', 'recorded-wf-%')->delete();
DB::table('automation_workflows')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a1f%'")->update(['desired_deployment_uuid' => null, 'applied_deployment_uuid' => null, 'pending_operation_uuid' => null, 'archived_by_move_id' => null]);
DB::table('device_move_items')->whereIn('device_move_id', DB::table('device_moves')->where('uuid', '00000000-0000-4000-8000-0000000a1b01')->select('id'))->delete();
DB::table('device_moves')->where('uuid', '00000000-0000-4000-8000-0000000a1b01')->delete();
DB::table('automation_deployments')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a1d%'")->delete();
DB::table('automation_workflows')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000a1f%'")->delete();
DB::table('automation_settings')->delete();
if ($settingsBefore !== []) {
    DB::table('automation_settings')->insert($settingsBefore);
}
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();

/* ------------------------------------------------------------- reading with an application token */

// What an integration application reads with its token (spec 030, T032): the token
// guard (missing, malformed, unknown, expired, revoked, another organization, an
// ability the application or the token lacks, the 60 a minute per application), and
// the devices, alerts, sites and entities its grant covers, by device list and by
// entity scope. Undone afterwards.
$app = $boot();
$applicationSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        pump2 text := (select uuid::text from public.devices where code = 'pump-02' and organization_id = acme);
        meter3 text := (select uuid::text from public.devices where code = 'meter-03' and organization_id = acme);
        meter4 text := (select uuid::text from public.devices where code = 'meter-04' and organization_id = acme);
        fan6 text := (select uuid::text from public.devices where code = 'fan-06' and organization_id = acme);
        till1 text := (select uuid::text from public.devices where code = 'till-01' and organization_id = harbour);
    begin
        insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash)
          select ('00000000-0000-4000-8000-0000000ab1f' || n)::uuid, case when n = 4 then harbour else acme end,
              (array['Pump watch', 'Two pumps', 'Meter watch', 'Till watch'])[n], '{}', '{}', 'recorded'
            from generate_series(1, 4) as n;
        insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, created_at, definition, stopped_reason)
          select ('00000000-0000-4000-8000-0000000ab1d' || n)::uuid, (select id from public.automation_workflows where uuid = ('00000000-0000-4000-8000-0000000ab1f' || n)::uuid),
              1, 1, 'runtime', 'applied', '2026-01-10 08:00:00+00',
              case n
                when 2 then json_build_object(
                  'nodes', json_build_array(json_build_object('id', 'a', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'command')),
                    json_build_object('id', 'b', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'second')),
                    json_build_object('id', 'c', 'type', 'source.parameter.v1', 'config', json_build_object('binding', 'first')),
                    json_build_object('id', 'alert', 'type', 'action.alert.v1')),
                  'edges', json_build_array(json_build_object('source', 'b', 'target', 'alert'), json_build_object('source', 'c', 'target', 'alert')),
                  'bindings', json_build_array(
                    json_build_object('role', 'command', 'device_uuid', fan6),
                    json_build_object('role', 'first', 'device_uuid', pump2),
                    json_build_object('role', 'second', 'device_uuid', meter3)))
                when 1 then json_build_object('binding', json_build_object('device_uuid', pump1))
                when 3 then json_build_object('binding', json_build_object('device_uuid', meter4))
                else json_build_object('binding', json_build_object('device_uuid', till1))
              end,
              case when n = 3 then 'device_moved' end
            from generate_series(1, 4) as n;
        -- 1 and 2 by the pump, 3 and 4 by both pumps' rule (4 lists a device the scope lacks),
        -- 5 by the meter, 6 a connectivity alert, 7 lists no device, 8 in Harbour.
        insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, kind, severity, activated_at, cleared_at,
            acknowledged_at, created_at, updated_at, subject_device_id)
          select ('00000000-0000-4000-8000-0000000ab0a' || n)::uuid, case when n = 8 then harbour else acme end,
              (select id from public.automation_workflows where uuid = ('00000000-0000-4000-8000-0000000ab1f' || (case when n in (1, 2) then 1 when n in (3, 4, 7) then 2 when n = 5 then 3 when n = 8 then 4 end))::uuid),
              (select id from public.automation_deployments where uuid = ('00000000-0000-4000-8000-0000000ab1d' || (case when n in (1, 2) then 1 when n in (3, 4, 7) then 2 when n = 5 then 3 when n = 8 then 4 end))::uuid),
              n, case when n = 6 then 'device_offline' else 'workflow' end, 'warning',
              '2026-01-10 08:00:00+00'::timestamptz + n * interval '1 minute' + interval '0.5 second' * (n % 2),
              case when n in (2, 4) then '2026-01-10 09:00:00+00'::timestamptz end,
              case when n = 2 then '2026-01-10 08:30:00+00'::timestamptz end,
              '2026-01-10 08:00:00+00', '2026-01-10 08:00:00+00',
              case when n = 6 then (select id from public.devices where uuid = pump1::uuid) end
            from generate_series(1, 8) as n;
        insert into public.automation_alert_devices (automation_alert_id, device_id)
          select a.id, d.id from public.automation_alerts a join public.devices d on d.organization_id = acme and d.code = any(case a.uuid::text
              when '00000000-0000-4000-8000-0000000ab0a3' then array['pump-02', 'meter-03']
              when '00000000-0000-4000-8000-0000000ab0a4' then array['pump-02', 'fan-06']
              when '00000000-0000-4000-8000-0000000ab0a1' then array['pump-01']
              else array[]::text[] end);
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revoked_at, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab0e' || n)::uuid, case when n = 4 then harbour else acme end,
              (array['Line reader', 'Hall scope', 'Retired', 'Harbour reader', 'Devices only', 'Nothing yet', 'Busy reader'])[n],
              case n when 5 then '["devices:read"]'::json else '["devices:read","alerts:read","entities:read"]'::json end,
              case n
                when 1 then json_build_array(fan6, meter3, meter4, pump1, pump2)
                when 4 then json_build_array(till1)
                when 5 then json_build_array(pump1)
                when 7 then json_build_array(pump1)
                else '[]'::json end,
              case n when 2 then (select json_agg(uuid::text) from public.entities where path = 'PackagingHall' and organization_id = acme) when 6 then '[]'::json end,
              case when n = 3 then '2026-01-09 08:00:00+00'::timestamptz end,
              '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from generate_series(1, 7) as n;
        -- Each token's secret is its name; it is sent as `id|secret`, or as the bare secret.
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, case when n = 9 then 'App\Domain\Shared\Models\User' else 'App\Domain\Integrations\Models\IntegrationApplication' end,
              case when n = 9 then (select id from public.users where email = 'admin@example.test')
                   else (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0e' || (array[1, 1, 1, 3, 4, 5, 2, 1, 0, 6, 7, 5])[n])::uuid) end,
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'),
              case when n in (8, 12) then '["devices:read"]' when n = 6 then '["devices:read","alerts:read"]' else '["devices:read","alerts:read","entities:read"]' end,
              case when n = 2 then timestamp '2026-01-01 00:00:00' when n = 3 then null else timestamp '2099-01-01 00:00:00' end,
              '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(1, 12) as n;
    end $$;
    SQL;
DB::unprepared($applicationSetup);
$examples['apps.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $applicationSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$integration = static fn (Organization $organization, string $more): string => "/api/integration/v1/organizations/{$organization->uuid}/{$more}";
$bearer = static fn (int $n): array => ['Authorization' => 'Bearer '.(990000 + $n).'|recorded-token-'.$n];
$reader = $browser();
$read = static function (string $name, string $path, array $headers, int $status, string $what) use ($reader, $expect): void {
    $expect($reader->send('apps.'.$name, 'GET', $path, null, $headers), $status, $what);
};
$read('no-token', $integration($acme, 'devices'), [], 401, 'a read without a token');
$read('not-bearer', $integration($acme, 'devices'), ['Authorization' => 'Basic '.base64_encode('990001:recorded-token-1')], 401, 'a read with another scheme');
$read('long', $integration($acme, 'devices'), ['Authorization' => 'Bearer 990001|'.str_repeat('x', 250)], 401, 'a token over 256 characters');
$read('wrong', $integration($acme, 'devices'), ['Authorization' => 'Bearer 990001|recorded-token-2'], 401, 'a token whose secret is another');
$read('unknown', $integration($acme, 'devices'), ['Authorization' => 'Bearer 999999|recorded-token-1'], 401, 'a token that is not there');
$read('bare', $integration($acme, 'devices?per_page=1'), ['Authorization' => 'Bearer recorded-token-1'], 200, 'a token sent as its bare secret');
$read('bare-unknown', $integration($acme, 'devices'), ['Authorization' => 'Bearer recorded-token-x'], 401, 'a bare secret that is no token');
$read('expired', $integration($acme, 'devices'), $bearer(2), 401, 'an expired token');
$read('no-expiry', $integration($acme, 'devices'), $bearer(3), 401, 'a token without an expiry');
$read('revoked', $integration($acme, 'devices'), $bearer(4), 401, 'the token of a revoked application');
$read('person', $integration($acme, 'devices'), $bearer(9), 401, "a person's own token");
$read('elsewhere', $integration($harbour, 'devices'), $bearer(1), 404, "another organization's devices");
$read('harbour', $integration($acme, 'devices'), $bearer(5), 404, "a Harbour application on Acme's devices");
$read('no-organization', '/api/integration/v1/organizations/00000000-0000-4000-8000-0000000ab0ff/devices', $bearer(1), 404, 'an organization that is not there');
$read('no-organization.no-token', '/api/integration/v1/organizations/00000000-0000-4000-8000-0000000ab0ff/devices', [], 404, 'an organization that is not there, without a token');
$read('malformed', $integration($acme, 'devices'), ['Authorization' => 'Bearer abc|recorded-token-1'], 401, 'a token whose id is no number');
$read('lower-case', $integration($acme, 'devices?per_page=1'), ['Authorization' => 'bearer 990001|recorded-token-1'], 200, 'a scheme in lower case');
$read('two', $integration($acme, 'devices?per_page=1'), ['Authorization' => 'Bearer 990001|recorded-token-1, Bearer x'], 401, 'a header with two tokens');
$read('application-lacks', $integration($acme, 'alerts'), $bearer(6), 403, 'alerts for an application without the ability');
$read('token-lacks', $integration($acme, 'alerts'), $bearer(8), 403, 'alerts with a token without the ability');
$read('application-lacks.entities', $integration($acme, 'sites'), $bearer(6), 403, 'sites for an application without the ability');
foreach (['' => 200, '?per_page=2' => 200, '?per_page=2&page=2' => 200, '?page=9' => 200, '?per_page=0' => 422, '?per_page=101' => 422, '?page=abc' => 422,
    '?page=100001' => 422, '?per_page=2.5' => 422] as $query => $status) {
    $read('devices'.str_replace(['?', '&', '='], ['.', '.', '-'], $query), $integration($acme, 'devices'.$query), $bearer(1), $status, 'the devices '.$query);
}
$read('devices.scope', $integration($acme, 'devices'), $bearer(7), 200, 'the devices of a scope');
$read('devices.nothing', $integration($acme, 'devices'), $bearer(10), 200, 'the devices of an empty scope');
$read('devices.harbour', $integration($harbour, 'devices'), $bearer(5), 200, "a Harbour application's devices");
foreach (['' => 200, '?condition=active' => 200, '?condition=cleared' => 200, '?condition=open' => 422, '?condition=active&per_page=1&page=2' => 200, '?per_page=x' => 422] as $query => $status) {
    $read('alerts'.str_replace(['?', '&', '='], ['.', '.', '-'], $query), $integration($acme, 'alerts'.$query), $bearer(1), $status, 'the alerts '.$query);
}
$read('alerts.scope', $integration($acme, 'alerts'), $bearer(7), 200, 'the alerts of a scope');
$read('alerts.harbour', $integration($harbour, 'alerts'), $bearer(5), 200, "a Harbour application's alerts");
foreach (['1' => 200, '2' => 200, '3' => 200, '4' => 200, '5' => 200, '6' => 404, '7' => 404, '8' => 404, 'f' => 404] as $n => $status) {
    $read('alert.'.$n, $integration($acme, 'alerts/00000000-0000-4000-8000-0000000ab0a'.$n), $bearer(1), $status, 'alert '.$n);
}
$read('alert.scope.1', $integration($acme, 'alerts/00000000-0000-4000-8000-0000000ab0a1'), $bearer(7), 200, 'a scope sees an alert of its devices');
$read('alert.scope.3', $integration($acme, 'alerts/00000000-0000-4000-8000-0000000ab0a3'), $bearer(7), 404, 'a scope does not see one that lists a device beyond it');
$read('alert.not-a-uuid', $integration($acme, 'alerts/nope'), $bearer(1), 404, 'an alert that is no UUID');
$read('sites', $integration($acme, 'sites'), $bearer(1), 200, 'the sites');
$read('sites.scope', $integration($acme, 'sites'), $bearer(7), 200, 'the sites of a scope');
$read('entities', $integration($acme, 'entities'), $bearer(1), 200, 'the entities of a device list');
$read('entities.scope', $integration($acme, 'entities'), $bearer(7), 200, 'the entities of a scope');
$read('entities.nothing', $integration($acme, 'entities'), $bearer(10), 200, 'the entities of an empty scope');
$cursor = rtrim(strtr(base64_encode((string) json_encode(['Annex', 2])), '+/', '-_'), '=');
$read('entities.after', $integration($acme, 'entities?cursor='.$cursor), $bearer(1), 200, 'the entities after a cursor');
$read('entities.bad-cursor', $integration($acme, 'entities?cursor=nope'), $bearer(1), 422, 'a cursor that is not one');
$read('entities.long-cursor', $integration($acme, 'entities?cursor='.str_repeat('a', 2049)), $bearer(1), 422, 'a cursor over 2048 characters');
$read('entities.wrong-cursor', $integration($acme, 'entities?cursor='.rtrim(base64_encode('["Annex","2"]'), '=')), $bearer(1), 422, 'a cursor whose id is text');

// One device, with its profile, site and parameters, and where its points are for an
// application that reads the hierarchy (spec 030 FR-014, spec 009 FR-026). Sensor 51
// is placed in the Packaging hall, naming its flow `Flow`; its pressure is placed on its
// own in the Annex, its valve on its own in the hall as `FLOW`, before the configuration
// that defines `Flow`, so the flow clashes; a parameter the configuration lacks and a
// placement that ended are left out.
$deviceSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
        hall bigint := (select id from public.entities where organization_id = acme and path = 'PackagingHall');
        annex bigint := (select id from public.entities where organization_id = acme and path = 'Annex');
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        sensor bigint := nextval('public.devices_id_seq');
        meter bigint := (select id from public.devices where code = 'meter-03' and organization_id = acme);
    begin
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', sensor, 'uuid', '00000000-0000-4000-8000-0000000ab4d1', 'code', 'sensor-51',
            'name', 'Sensor 51', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', hall, 'entity_id', hall,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000ab4f1', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000ab4f1',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000ab4f1')) made;
        -- The profile as an object here; other configurations keep it as a JSON string.
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000ab4f1', sensor, artifact, 1, repeat('b', 64), jsonb_build_object('profile_canonical_json', '{"parameters":['
                '{"uuid":"00000000-0000-4000-8000-0000000ab4a1","key":"flow","label":"Flow rate","unit":"L/min","data_type":"number","display":{"precision":1},"accepts_command":false,"reports_state":true},'
                '{"uuid":"00000000-0000-4000-8000-0000000ab4a2","key":"pressure","unit":"kPa","data_type":"number","display":{"precision":"2"},"reports_state":true},'
                '{"uuid":"00000000-0000-4000-8000-0000000ab4a3","key":"valve","label":"Valve","data_type":"boolean","accepts_command":true,"reports_state":true},'
                '{"uuid":"00000000-0000-4000-8000-0000000ab4a4","key":"note","label":"Note","data_type":"string"}]}'::jsonb, 'mappings', '[]'::jsonb), '2026-01-10 09:00:00+00');
        insert into public.entity_placements (uuid, organization_id, device_id, entity_id, leaf_names, started_at) values
            ('00000000-0000-4000-8000-0000000ab4b1', acme, sensor, hall, '{"00000000-0000-4000-8000-0000000ab4a1":"Flow"}', '2026-01-10 08:00:00'),
            ('00000000-0000-4000-8000-0000000ab4b2', acme, meter, annex, null, '2026-01-10 08:00:00');
        insert into public.parameter_placements (uuid, organization_id, device_id, parameter_uuid, parameter_key, entity_id, leaf_name, started_at, ended_at) values
            ('00000000-0000-4000-8000-0000000ab4c1', acme, sensor, '00000000-0000-4000-8000-0000000ab4a2', 'pressure', annex, 'Pressure', '2026-01-10 08:30:00', null),
            ('00000000-0000-4000-8000-0000000ab4c2', acme, sensor, '00000000-0000-4000-8000-0000000ab4a3', 'valve', hall, 'FLOW', '2026-01-10 08:40:00', null),
            ('00000000-0000-4000-8000-0000000ab4c3', acme, sensor, '00000000-0000-4000-8000-0000000ab4a9', 'ghost', annex, 'Ghost', '2026-01-10 08:45:00', null),
            ('00000000-0000-4000-8000-0000000ab4c4', acme, sensor, '00000000-0000-4000-8000-0000000ab4a4', 'note', annex, 'Old note', '2026-01-10 07:00:00', '2026-01-10 07:30:00');
        update public.integration_applications set device_uuids = (device_uuids::jsonb || '["00000000-0000-4000-8000-0000000ab4d1"]'::jsonb)::json
            where uuid = '00000000-0000-4000-8000-0000000ab0e1';
    end $$;
    SQL;
DB::unprepared($deviceSetup);
$examples['apps.device-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deviceSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$sensor = static fn (): string => 'devices/00000000-0000-4000-8000-0000000ab4d1';
$deviceOf = static fn (string $code): string => 'devices/'.Device::where('organization_id', $acme->getKey())->where('code', $code)->value('uuid');
$read('device', $integration($acme, $sensor()), $bearer(1), 200, 'a device with its place');
$read('device.token-lacks', $integration($acme, $sensor()), $bearer(8), 200, 'a device, with a token that does not read the hierarchy');
$read('device.scope', $integration($acme, $sensor()), $bearer(7), 200, 'a device in a scope');
$read('device.devices-only', $integration($acme, $deviceOf('pump-01')), $bearer(6), 200, 'a device for an application that only reads devices');
$read('device.pump', $integration($acme, $deviceOf('pump-01')), $bearer(1), 200, 'a seeded device');
$read('device.last-applied', $integration($acme, $deviceOf('fan-06')), $bearer(1), 200, 'a device with only a configuration it had');
$read('device.outside', $integration($acme, $deviceOf('valve-05')), $bearer(1), 404, 'a device outside the grant');
$read('device.scope-outside', $integration($acme, $deviceOf('meter-03')), $bearer(7), 404, 'a device outside the scope');
$read('device.unknown', $integration($acme, 'devices/'.NO_SUCH), $bearer(1), 404, 'a device that is not there');
$read('device.not-a-uuid', $integration($acme, 'devices/nope'), $bearer(1), 404, 'a device that is no UUID');
$read('device.no-token', $integration($acme, $sensor()), [], 401, 'a device without a token');
$read('device.harbour', $integration($acme, $sensor()), $bearer(5), 404, "a Harbour application on an Acme device");
$read('device.person-token', $integration($acme, $sensor()), ['Authorization' => 'Bearer a.b.c'], 404, "a person's token where partner applications are off");
// The event feed (spec 030, ADR-032; spec 041 Part 11f): a checkpoint at the head, the
// events after a cursor the grant covers now (an alert event only when the grant may see
// its alert), a page at a time, and the cursors the feed refuses: unreadable, another
// application's, from before the grant changed, or past the head. A cursor is sealed with
// the application key; the examples say where one is, and the tests compare what it holds.
$eventSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        pump2 text := (select uuid::text from public.devices where code = 'pump-02' and organization_id = acme);
        meter3 text := (select uuid::text from public.devices where code = 'meter-03' and organization_id = acme);
        fan6 text := (select uuid::text from public.devices where code = 'fan-06' and organization_id = acme);
        valve5 text := (select uuid::text from public.devices where code = 'valve-05' and organization_id = acme);
    begin
        if exists (select 1 from public.integration_streams where organization_id in (acme, harbour)) then
            raise exception 'an earlier section left integration events behind';
        end if;
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, grant_revision, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab0e8', acme, 'Event reader', '["events:read","alerts:read"]', json_build_array(pump1, pump2, meter3), null, 3, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0e9', acme, 'Event scope', '["events:read","alerts:read"]', '[]',
                (select json_agg(uuid::text) from public.entities where path = 'PackagingHall' and organization_id = acme), 1, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0ea', acme, 'Events alone', '["events:read"]', json_build_array(pump1), null, 1, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0e' || (array['8', '9', 'a'])[n - 12])::uuid),
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'),
              case when n = 15 then '["events:read"]' else '["events:read","alerts:read"]' end, timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(13, 15) as n;
        -- 1 an alert of the pump's rule, 2 one of both pumps' rule (it lists pump 2 and meter 3),
        -- 3 one that lists the fan too, 4 the fan's command, 5 the valve's, 6 a command told
        -- under a connectivity alert's UUID, with a snapshot PHP reshapes, 7 an alert of meter
        -- 4's rule told on meter 3, 8 the first one cleared; 9 is past the head, and Harbour
        -- has its own journal.
        insert into public.integration_streams (organization_id, sequence) values (acme, 8), (harbour, 1);
        insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
          select ('00000000-0000-4000-8000-0000000ab5e' || e.n)::uuid, acme, e.n::int, e.device::uuid, a.uuid, e.type,
              json_build_object('uuid', a.uuid, 'episode', a.episode,
                  'activated_at', to_char(a.activated_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
                  'cleared_at', to_char(a.cleared_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
                  'acknowledged_at', to_char(a.acknowledged_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
                  'condition', case when e.type = 'alert.cleared.v1' then 'cleared' else 'active' end, 'workflow_uuid', w.uuid, 'workflow_name', w.name,
                  'device_uuid', e.device, 'execution_stopped_reason', dep.stopped_reason),
              '2026-01-10 08:00:00+00'::timestamptz + e.n::int * interval '1 minute', '2026-01-10 08:00:02+00'::timestamptz + e.n::int * interval '1 minute'
            from (values ('1', pump1, '00000000-0000-4000-8000-0000000ab0a1', 'alert.activated.v1'), ('2', pump2, '00000000-0000-4000-8000-0000000ab0a3', 'alert.activated.v1'),
                  ('3', pump2, '00000000-0000-4000-8000-0000000ab0a4', 'alert.activated.v1'), ('7', meter3, '00000000-0000-4000-8000-0000000ab0a5', 'alert.activated.v1'),
                  ('8', pump1, '00000000-0000-4000-8000-0000000ab0a1', 'alert.cleared.v1')) as e (n, device, alert, type)
            join public.automation_alerts a on a.uuid = e.alert::uuid
            join public.automation_workflows w on w.id = a.automation_workflow_id
            join public.automation_deployments dep on dep.id = a.automation_deployment_id;
        insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
          select ('00000000-0000-4000-8000-0000000ab5e' || e.n)::uuid, case when e.n = 'a' then harbour else acme end, case when e.n = 'a' then 1 else e.n::int end,
              e.device::uuid, e.resource::uuid, 'command.status.v1',
              coalesce(e.snapshot, json_build_object('command_uuid', '00000000-0000-4000-8000-0000000ab5c' || e.n, 'device_uuid', e.device, 'parameter_uuid', '00000000-0000-4000-8000-0000000ab5b1',
                  'value', 21.5, 'status', 'observed', 'diagnostic', null, 'reason', null, 'application_uuid', null)::text)::json,
              '2026-01-10 08:00:00+00'::timestamptz + (case when e.n = 'a' then 10 else e.n::int end) * interval '1 minute',
              '2026-01-10 08:00:02+00'::timestamptz + (case when e.n = 'a' then 10 else e.n::int end) * interval '1 minute'
            from (values ('4', fan6, '00000000-0000-4000-8000-0000000ab5f4', null), ('5', valve5, '00000000-0000-4000-8000-0000000ab5f5', null),
                  ('6', pump1, '00000000-0000-4000-8000-0000000ab0a6', '{"command_uuid":"00000000-0000-4000-8000-0000000ab5c6","device_uuid":"' || pump1 || '",'
                      '"parameter_uuid":"00000000-0000-4000-8000-0000000ab5b1","value":1.0,"status":"sent","status":"observed","diagnostic":"a/b é \u2028 <b>",'
                      '"reason":null,"application_uuid":null}'),
                  ('9', pump1, '00000000-0000-4000-8000-0000000ab5f9', null), ('a', pump1, '00000000-0000-4000-8000-0000000ab5fa', null)) as e (n, device, resource, snapshot);
    end $$;
    SQL;
DB::unprepared($eventSetup);
$examples['apps.events-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $eventSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$sealed = static fn (array|string $value): string => Crypt::encryptString(is_string($value) ? $value : (string) json_encode($value));
$position = static fn (int $after, array $more = []): array => array_merge(['version' => 1, 'application' => '00000000-0000-4000-8000-0000000ab0e8',
    'organization' => $acme->getKey(), 'grant_revision' => 3, 'after' => $after], $more);
$events = static function (string $name, string $query, int $status, string $what, int $token = 13, string $path = 'events') use ($read, $integration, $acme, $bearer, &$examples): void {
    $read($name, $integration($acme, $path.$query), $token === 0 ? [] : $bearer($token), $status, $what);
    if ($status === 200) {
        $examples['apps.'.$name]['sealed'] = [$path === 'events' ? 'next_cursor' : 'cursor'];
    }
};
$events('events.checkpoint', '', 200, 'a checkpoint at the head', 13, 'events/checkpoint');
$events('events.checkpoint.scope', '', 200, "a scope's checkpoint", 14, 'events/checkpoint');
$events('events', '', 200, 'the events from the start');
$events('events.limit-2', '?limit=2', 200, 'the first two events');
$events('events.limit-2.after-2', '?limit=2&cursor='.urlencode($sealed($position(2))), 200, 'two events after the second');
$events('events.limit-1.after-6', '?limit=1&cursor='.urlencode($sealed($position(6))), 200, 'the last event');
$events('events.after-head', '?cursor='.urlencode($sealed($position(8))), 200, 'nothing after the head');
$events('events.cursor-empty', '?cursor=', 200, 'an empty cursor reads from the start');
$events('events.scope', '', 200, "a scope's events", 14);
foreach (['limit-0' => '?limit=0', 'limit-101' => '?limit=101', 'limit-x' => '?limit=x', 'limit-2.5' => '?limit=2.5', 'cursor-long' => '?cursor='.str_repeat('a', 4097),
    'cursor-list' => '?cursor[]=a', 'cursor-nope' => '?cursor=nope', 'cursor-version-2' => '?cursor='.urlencode($sealed($position(2, ['version' => 2]))),
    'cursor-after-text' => '?cursor='.urlencode($sealed($position(2, ['after' => '2']))),
    'cursor-after-float' => '?cursor='.urlencode($sealed(str_replace('"after":2', '"after":2.0', (string) json_encode($position(2))))),
    'cursor-negative' => '?cursor='.urlencode($sealed($position(-1))), 'cursor-json-list' => '?cursor='.urlencode($sealed('[1]')),
    'cursor-not-json' => '?cursor='.urlencode($sealed('x')), 'cursor-serialized' => '?cursor='.urlencode(Crypt::encrypt((string) json_encode($position(2)))),
    'cursor-other' => '?cursor='.urlencode($sealed($position(2, ['application' => '00000000-0000-4000-8000-0000000ab0e9']))),
    'cursor-organization-text' => '?cursor='.urlencode($sealed($position(2, ['organization' => (string) $acme->getKey()]))),
    'cursor-revision' => '?cursor='.urlencode($sealed($position(2, ['grant_revision' => 2]))),
    'cursor-revision-text' => '?cursor='.urlencode($sealed($position(2, ['grant_revision' => '3']))),
    'beyond-head' => '?cursor='.urlencode($sealed($position(9)))] as $case => $query) {
    $events('events.'.$case, $query, str_contains($case, 'revision') || $case === 'beyond-head' ? 409 : 422, 'the events with '.$case);
}
$events('events.without-alerts', '', 403, 'the events for an application that reads no alerts or geofences', 15);
$events('events.lacks', '', 403, 'the events for an application without the ability', 1);
$events('events.no-token', '', 401, 'the events without a token', 0);
// An application's webhook (spec 030; spec 041 Part 11j): configuring it, with the
// destinations refused, its deliveries a page at a time, retrying a failed one and
// disabling it; then the worker delivering the events Event reader may see, with the
// receiver faked: a 503 and a retry, a 400, no answer, a lapsed deadline and a
// destination no longer allowed. The local sink stands in for a receiver.
$hookEnv = static function (bool $on): void {
    foreach (['IOT_WEBHOOK_LOCAL_SINK_ENABLED' => 'true', 'IOT_WEBHOOK_ALLOWED_HOSTS' => 'hooks.example.test,hooks.example.invalid'] as $variable => $value) {
        putenv($on ? "{$variable}={$value}" : $variable);
        if ($on) {
            $_ENV[$variable] = $_SERVER[$variable] = $value;
        } else {
            unset($_ENV[$variable], $_SERVER[$variable]);
        }
    }
};
$hookEnv(true);
$hookSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        scope bigint := (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0e9');
    begin
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, grant_revision, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab0eb', acme, 'Hookless', '["events:read"]', json_build_array(pump1), null, 1, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.integration_webhooks (uuid, integration_application_id, url, secret, revision, grant_revision, enabled, cursor, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab8f5', scope, 'https://hooks.example.test/in', 'whsec_recorded', 1, 1, true, 3, '2026-01-10 08:00:00+00', '2026-01-10 08:00:00+00');
        insert into public.integration_webhook_deliveries (uuid, integration_webhook_id, integration_event_id, webhook_revision, body, status, attempts, attempt_limit,
            retry_revision, next_attempt_at, expires_at, delivered_at, diagnostic, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab9d' || d.n)::uuid, (select id from public.integration_webhooks where uuid = '00000000-0000-4000-8000-0000000ab8f5'),
              (select id from public.integration_events where uuid = ('00000000-0000-4000-8000-0000000ab5e' || d.event)::uuid), 1, '{"recorded":true}', d.status, d.attempts, 5, 0,
              d.next::timestamptz, '2026-01-11 08:00:00+00', d.delivered::timestamptz, d.diagnostic, '2026-01-10 08:00:00+00', '2026-01-10 08:00:00+00'
            from (values ('5', '1', 'failed', 5, '2026-01-10 08:20:00+00', null, 'Receiver did not confirm delivery; outcome may be uncertain.'),
                ('6', '2', 'delivered', 1, '2026-01-10 08:00:10+00', '2026-01-10 08:00:01+00', null),
                ('7', '8', 'pending', 0, '2026-01-10 08:30:00+00', null, null)) as d (n, event, status, attempts, next, delivered, diagnostic);
        insert into public.integration_webhook_attempts (integration_webhook_delivery_id, attempt, http_status, outcome, created_at)
          select (select id from public.integration_webhook_deliveries where uuid = '00000000-0000-4000-8000-0000000ab9d5'), n, case when n = 3 then null else 503 end, 'unconfirmed',
              '2026-01-10 08:00:00+00'::timestamptz + n * interval '1 minute'
            from generate_series(1, 5) as n
          union all select (select id from public.integration_webhook_deliveries where uuid = '00000000-0000-4000-8000-0000000ab9d6'), 1, 204, 'accepted', '2026-01-10 08:00:01+00';
    end $$;
    SQL;
DB::unprepared($hookSetup);
$examples['apps.webhooks-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $hookSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$hookPath = static fn (string $application, string $more = ''): string => "/api/v1/organizations/{$acme->uuid}/applications/{$application}/webhook{$more}";
$reader = '00000000-0000-4000-8000-0000000ab0e8';
$scoped = '00000000-0000-4000-8000-0000000ab0e9';
$hookless = '00000000-0000-4000-8000-0000000ab0eb';
$sink = 'http://webhook-sink:8080/events';
$hooker = $browser();
$expect($hooker->signIn('apps.webhooks.login', $admin->email), 200, 'sign-in for the webhooks');
DB::table('cache')->where('key', 'like', '%'.sha1((string) $admin->getKey()).'%')->delete();
$hook = static function (string $name, string $method, string $path, ?array $body, int $status, string $what, array $marks = []) use ($hooker, $expect, &$examples): void {
    $expect($hooker->send('apps.webhooks.'.$name, $method, $path, $body), $status, $what);
    foreach ($marks as $kind => $places) {
        $examples['apps.webhooks.'.$name][$kind] = $places;
    }
};
$hook('show.none', 'GET', $hookPath($reader), null, 200, 'an application without a webhook');
$hook('configure.invalid', 'PUT', $hookPath($reader), ['revision' => -1, 'url' => str_repeat('u', 2049)], 422, 'a webhook asked for wrongly');
$hook('configure.empty', 'PUT', $hookPath($reader), [], 422, 'a webhook with nothing');
$hook('configure.host', 'PUT', $hookPath($reader), ['revision' => 0, 'url' => 'https://elsewhere.example.com/in'], 422, 'a host the operator has not approved');
$hook('configure.port', 'PUT', $hookPath($reader), ['revision' => 0, 'url' => 'https://hooks.example.test:8443/in'], 422, 'an approved host on another port');
$hook('configure.query', 'PUT', $hookPath($reader), ['revision' => 0, 'url' => 'https://hooks.example.test/in?key=1'], 422, 'an approved host with a query');
$hook('configure.unresolved', 'PUT', $hookPath($reader), ['revision' => 0, 'url' => 'https://hooks.example.invalid/in'], 422, 'an approved host that does not resolve');
$hook('configure.abilities', 'PUT', $hookPath($hookless), ['revision' => 0, 'url' => $sink], 409, 'an application that reads no alerts');
$hook('configure.stale', 'PUT', $hookPath($reader), ['revision' => 1, 'url' => $sink], 409, 'a webhook from a revision that is not there');
$hook('configure', 'PUT', $hookPath($reader), ['revision' => 0, 'url' => $sink], 200, 'a webhook to the local sink',
    ['generated' => ['data.uuid'], 'patterned' => ['data.signing_secret' => '^whsec_[0-9a-f]{64}$']]);
$hook('show', 'GET', $hookPath($reader), null, 200, 'the webhook, without its secret', ['generated' => ['data.uuid']]);
$hook('configure.again', 'PUT', $hookPath($reader), ['revision' => 1, 'url' => $sink], 200, 'the webhook given a new secret',
    ['generated' => ['data.uuid'], 'patterned' => ['data.signing_secret' => '^whsec_[0-9a-f]{64}$']]);
$hook('deliveries', 'GET', $hookPath($scoped, '/deliveries'), null, 200, "a webhook's deliveries, newest first");
$hook('deliveries.page-2', 'GET', $hookPath($scoped, '/deliveries?page=2'), null, 200, 'the page after the last');
$hook('deliveries.invalid', 'GET', $hookPath($scoped, '/deliveries?page=0'), null, 422, 'page 0');
$hook('deliveries.none', 'GET', $hookPath($hookless, '/deliveries'), null, 404, 'the deliveries of an application without a webhook');
$hook('retry.delivered', 'POST', $hookPath($scoped, '/deliveries/00000000-0000-4000-8000-0000000ab9d6/retry'), ['retry_revision' => 0], 409, 'retrying a delivered delivery');
$hook('retry.stale', 'POST', $hookPath($scoped, '/deliveries/00000000-0000-4000-8000-0000000ab9d5/retry'), ['retry_revision' => 1], 409, 'retrying from a revision before');
$hook('retry.invalid', 'POST', $hookPath($scoped, '/deliveries/00000000-0000-4000-8000-0000000ab9d5/retry'), ['retry_revision' => 'one'], 422, 'a retry asked for wrongly');
$hook('retry.unknown', 'POST', $hookPath($scoped, '/deliveries/'.NO_SUCH.'/retry'), ['retry_revision' => 0], 404, 'retrying a delivery that is not there');
$hook('retry', 'POST', $hookPath($scoped, '/deliveries/00000000-0000-4000-8000-0000000ab9d5/retry'), ['retry_revision' => 0], 202, 'a failed delivery retried');
$hook('deliveries.after', 'GET', $hookPath($scoped, '/deliveries'), null, 200, 'the deliveries after the retry',
    ['moments' => ['data.2.next_attempt_at', 'data.2.expires_at']]);
$hook('disable.stale', 'POST', $hookPath($scoped, '/disable'), ['revision' => 5], 409, 'disabling from a revision that is not there');
$hook('disable', 'POST', $hookPath($scoped, '/disable'), ['revision' => 1], 200, 'the webhook disabled');
$hook('retry.inactive', 'POST', $hookPath($scoped, '/deliveries/00000000-0000-4000-8000-0000000ab9d5/retry'), ['retry_revision' => 1], 409, 'retrying under a disabled webhook');
$hook('disable.none', 'POST', $hookPath($hookless, '/disable'), ['revision' => 1], 404, 'disabling a webhook that is not there');
$hookEffects = <<<'SQL'
    select json_build_object(
        'webhooks', (select json_agg(json_build_object('application', a.name, 'url', w.url, 'revision', w.revision, 'grant_revision', w.grant_revision, 'enabled', w.enabled,
            'cursor', w.cursor, 'diagnostic', w.diagnostic, 'secret', case when w.secret = 'whsec_recorded' then 'recorded' when w.secret like 'eyJ%' then 'sealed' else w.secret end, 'next_dispatch', w.next_dispatch_at is not null) order by a.name)
            from public.integration_webhooks w join public.integration_applications a on a.id = w.integration_application_id where a.uuid::text like '00000000-0000-4000-8000-0000000ab0e%'),
        'deliveries', (select json_agg(json_build_object('uuid', d.uuid, 'status', d.status, 'attempts', d.attempts, 'attempt_limit', d.attempt_limit, 'retry_revision', d.retry_revision,
            'diagnostic', d.diagnostic, 'due', d.next_attempt_at <= clock_timestamp(), 'hours', round(extract(epoch from d.expires_at - d.next_attempt_at) / 3600)) order by d.uuid)
            from public.integration_webhook_deliveries d where d.uuid::text like '00000000-0000-4000-8000-0000000ab9d%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000ab%' then l.subject_uuid::text else 'made' end,
            'causer', (select email from public.users u where u.id = l.causer_id), 'properties', l.properties) order by l.id)
            from public.activity_log l where l.event like 'webhook.%')
    )::text as effects
    SQL;
$examples['apps.webhooks-effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $hookEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($hookEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// The worker, from the start of Event reader's journal, with the receiver faked.
$app = $boot();
$hookAnswers = [];
$hookSent = [];
$app->instance(WebhookTransport::class, new class($hookAnswers, $hookSent) extends WebhookTransport
{
    /** @param list<int|null> $answers @param list<array<string, mixed>> $sent */
    public function __construct(private array &$answers, private array &$sent) {}

    public function send(string $url, array $target, string $body, string $id, string $secret): ?int
    {
        $this->sent[] = ['url' => $url, 'body' => $body, 'delivery' => $id];

        return array_shift($this->answers);
    }
});
$hookStep = static function (string $name, string $sql) use (&$examples): void {
    DB::unprepared($sql);
    $examples['apps.webhooks-'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
};
$readerHook = static fn (): int => (int) DB::table('integration_webhooks')->where('integration_application_id', DB::table('integration_applications')->where('uuid', '00000000-0000-4000-8000-0000000ab0e8')->value('id'))->value('id');
$later = "update public.integration_webhooks set next_dispatch_at = now() - interval '1 second' where next_dispatch_at is not null;
    update public.integration_webhook_deliveries set next_attempt_at = now() - interval '1 second' where status = 'pending'";
$hookStep('rewind', "update public.integration_webhooks set cursor = 0 where integration_application_id = (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0e8')");
$order = [];
foreach ([[503], [], 'later', [204], 'later', [400], 'later', [null], 'lapse', [], 'later', 'elsewhere', [204]] as $step) {
    if (is_string($step)) {
        $hookStep($step, match ($step) {
            'later' => $later,
            'lapse' => $later.";\n    update public.integration_webhook_deliveries set expires_at = now() - interval '1 second' where status = 'pending'",
            'elsewhere' => "update public.integration_webhooks set url = 'https://elsewhere.example.com/in' where integration_application_id = (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0e8')",
        });
        $order[] = 'apps.webhooks-'.$step;

        continue;
    }
    array_push($hookAnswers, ...$step);
    app(WebhookDispatch::class)->tick($readerHook());
    $order[] = 'tick:'.json_encode($step);
}
$examples['apps.webhooks.order'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $order, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$examples['apps.webhooks.sent'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => array_map(static fn (array $sent): array => [
        'url' => $sent['url'], 'body' => $sent['body'],
        'event' => (int) DB::table('integration_webhook_deliveries')->join('integration_events', 'integration_events.id', '=', 'integration_webhook_deliveries.integration_event_id')
            ->where('integration_webhook_deliveries.uuid', $sent['delivery'])->value('integration_events.sequence'),
    ], $hookSent)]];
$hookWorked = <<<'SQL'
    select json_build_object(
        'webhook', (select json_build_object('cursor', w.cursor, 'enabled', w.enabled, 'diagnostic', w.diagnostic, 'url', w.url, 'next_dispatch', w.next_dispatch_at is not null)
            from public.integration_webhooks w join public.integration_applications a on a.id = w.integration_application_id where a.uuid = '00000000-0000-4000-8000-0000000ab0e8'),
        'deliveries', (select json_agg(json_build_object('event', e.sequence, 'revision', d.webhook_revision, 'status', d.status, 'attempts', d.attempts, 'attempt_limit', d.attempt_limit,
            'diagnostic', d.diagnostic, 'delivered', d.delivered_at is not null, 'delay', case when d.attempts > 0 and d.diagnostic is distinct from 'Retry deadline expired.' then round(extract(epoch from d.next_attempt_at - d.updated_at)) end,
            'attempts_made', (select json_agg(json_build_object('attempt', t.attempt, 'http_status', t.http_status, 'outcome', t.outcome) order by t.attempt)
                from public.integration_webhook_attempts t where t.integration_webhook_delivery_id = d.id)) order by e.sequence)
            from public.integration_webhook_deliveries d join public.integration_events e on e.id = d.integration_event_id
            join public.integration_webhooks w on w.id = d.integration_webhook_id join public.integration_applications a on a.id = w.integration_application_id
            where a.uuid = '00000000-0000-4000-8000-0000000ab0e8')
    )::text as effects
    SQL;
$examples['apps.webhooks-worked'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $hookWorked, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($hookWorked)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$hookEnv(false);
$app = $boot();
DB::statement("delete from public.activity_log where event like 'webhook.%'");
DB::statement('delete from public.integration_webhook_attempts');
DB::statement('delete from public.integration_webhook_deliveries');
DB::statement('delete from public.integration_webhooks');
DB::statement("delete from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0eb'");
DB::table('cache')->where('key', 'like', '%'.sha1((string) $admin->getKey()).'%')->delete();
DB::statement("delete from public.integration_events where uuid::text like '00000000-0000-4000-8000-0000000ab5e%'");
DB::statement('delete from public.integration_streams where organization_id in (?, ?)', [$acme->getKey(), $harbour->getKey()]);
// The latest telemetry an application reads (spec 030; spec 041 Part 11g): one device's
// readings and up to 100 devices' at once, from the runtime, with the fields the contract
// names. A browser of its own, so the route's count for its address starts afresh.
$telemetrySetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        pump2 text := (select uuid::text from public.devices where code = 'pump-02' and organization_id = acme);
        fan6 text := (select uuid::text from public.devices where code = 'fan-06' and organization_id = acme);
    begin
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab0eb', acme, 'Telemetry reader', '["devices:read","telemetry:read"]', json_build_array(pump1, pump2, fan6), null, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0ec', acme, 'Telemetry scope', '["telemetry:read"]', '[]',
                (select json_agg(uuid::text) from public.entities where path = 'PackagingHall' and organization_id = acme), '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0ed', acme, 'Devices only', '["devices:read"]', json_build_array(pump1), null, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0e' || (array['b', 'c', 'd'])[n - 15])::uuid),
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'),
              '["devices:read","telemetry:read"]', timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(16, 18) as n;
    end $$;
    SQL;
DB::unprepared($telemetrySetup);
$examples['apps.telemetry-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $telemetrySetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$tele = $browser();
$teleAnswer = static fn (mixed $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)];
$teleReading = static fn (array $more = []): array => ['installation_uuid' => '7f0f1a52-0000-4000-8000-000000000001', 'adapter_revision_uuid' => '7f0f1a52-0000-4000-8000-000000000002',
    'manufacturer_serial' => 'SN-0001', 'parameter_uuid' => '7f0f1a52-0000-4000-8000-000000000003', 'key' => 'temperature', 'label' => 'Temperature', 'data_type' => 'float',
    'unit' => '°C', 'value' => 21.5, 'quality' => 'good', 'observed_at' => '2026-01-10T09:00:00.123456Z', 'timestamp_source' => 'device',
    'received_at' => '2026-01-10T09:00:00.2Z', 'historical' => false, ...$more];
$uuidOf = static fn (string $code): string => (string) Device::where('organization_id', $acme->getKey())->where('code', $code)->value('uuid');
$teleRead = static function (string $name, string $path, ?array $runtime, int $status, string $what, int $token = 16, string $method = 'GET', ?array $body = null) use ($tele, $expect, $integration, $acme, $bearer): void {
    $asking = $tele;
    $asking->runtime = $runtime;
    $expect($asking->send('apps.telemetry.'.$name, $method, $integration($acme, $path), $body, $token === 0 ? [] : $bearer($token)), $status, $what);
};
$latestOf = static fn (string $code): string => 'devices/'.$code.'/telemetry/latest';
$teleRead('latest', $latestOf($uuidOf('pump-01')), $teleAnswer(['configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'presence' => 'online', 'processing' => 'active',
    'data' => [$teleReading(['last_valid_received_at' => '2026-01-10T09:00:00Z', 'extra' => (object) []]),
        ['value' => true, 'key' => 'running', 'historical' => true, 'tags' => [], ...array_diff_key($teleReading(), ['value' => 0, 'key' => 0, 'historical' => 0])]]]), 200, 'the latest telemetry, each reading with the fields the contract names in the order the runtime gave them');
$teleRead('latest.last-applied', $latestOf($uuidOf('fan-06')), $teleAnswer(['data' => []]), 200, 'a device that only ran a configuration, with what the runtime leaves out');
$teleRead('latest.nulls', $latestOf($uuidOf('pump-01')), $teleAnswer(['configuration_uuid' => null, 'presence' => null, 'data' => [$teleReading()]]), 200, 'a runtime that names no configuration or presence');
$teleRead('latest.runtime-null', $latestOf($uuidOf('pump-01')), $teleAnswer('null'), 200, 'a runtime that answers null');
$teleRead('latest.runtime-list', $latestOf($uuidOf('pump-01')), $teleAnswer('[1, 2]'), 200, 'a runtime that answers a list');
$teleRead('latest.runtime-422', $latestOf($uuidOf('pump-01')), $teleAnswer(['message' => 'The configuration does not compile.'], 422), 422, 'a runtime that refuses');
$teleRead('latest.runtime-500', $latestOf($uuidOf('pump-01')), $teleAnswer(['message' => 'storage unavailable'], 500), 503, 'a runtime that fails');
$teleRead('latest.runtime-refused', $latestOf($uuidOf('pump-01')), ['refuse' => true], 503, 'a runtime out of reach');
$teleRead('latest.outside', $latestOf($uuidOf('valve-05')), null, 404, 'a device outside the grant');
$teleRead('latest.unknown', $latestOf(NO_SUCH), null, 404, 'a device that is not there');
$teleRead('latest.not-a-uuid', $latestOf('pump-01'), null, 404, 'a code where the UUID goes');
$teleRead('latest.scope', $latestOf($uuidOf('pump-01')), $teleAnswer(['data' => []]), 200, 'a device of a scope', 17);
$teleRead('latest.lacks', $latestOf($uuidOf('pump-01')), null, 403, 'an application that reads no telemetry', 18);
$teleRead('latest.no-token', $latestOf($uuidOf('pump-01')), null, 401, 'no token', 0);
$teleBatch = static fn (string $name, mixed $uuids, ?array $runtime, int $status, string $what, int $token = 16) => $teleRead('batch.'.$name, 'telemetry/latest/query', $runtime, $status, $what, $token, 'POST',
    $uuids === null ? [] : ['device_uuids' => $uuids]);
$teleBatch('two', [$uuidOf('pump-02'), $uuidOf('pump-01')], $teleAnswer(['data' => [$uuidOf('pump-01') => ['configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'presence' => 'offline',
    'data' => [$teleReading(), [...$teleReading(['key' => 'running', 'value' => false]), 'note' => 'left out']]], 'elsewhere' => ['data' => []]]]), 200, 'two devices at once, one the runtime has nothing for');
$teleBatch('keyed', ['first' => $uuidOf('fan-06')], $teleAnswer(['data' => (object) []]), 200, 'device UUIDs under keys');
$teleBatch('runtime-list', [$uuidOf('pump-01')], $teleAnswer('[]'), 200, 'a runtime that answers an empty list');
$teleBatch('outside', [$uuidOf('pump-01'), $uuidOf('valve-05')], null, 404, 'a device outside the grant refuses the request');
$teleBatch('unknown', [NO_SUCH], null, 404, 'a device that is not there');
$teleBatch('duplicate', [$uuidOf('pump-01'), $uuidOf('pump-01')], null, 422, 'a device twice');
$teleBatch('empty', [], null, 422, 'no devices');
$teleBatch('missing', null, null, 422, 'no list');
$teleBatch('text', 'pump-01', null, 422, 'a list that is text');
$teleBatch('not-a-uuid', ['pump-01'], null, 422, 'a code where a UUID goes');
$teleBatch('too-many', array_map(static fn (int $n): string => sprintf('00000000-0000-4000-8000-%012d', $n), range(1, 101)), null, 422, 'over 100 devices');
$teleBatch('runtime-504', [$uuidOf('pump-01')], $teleAnswer(['message' => 'The range took too long.'], 504), 504, 'a runtime that ran out of time');
$teleBatch('scope', [$uuidOf('pump-01')], $teleAnswer(['data' => []]), 200, 'a device of a scope', 17);
$teleBatch('lacks', [$uuidOf('pump-01')], null, 403, 'an application that reads no telemetry', 18);
// Without a runtime configured, from a browser of its own.
$bare = $browser();
$bare->runtime = null;
$expect($bare->send('apps.telemetry.latest.not-configured', 'GET', $integration($acme, $latestOf($uuidOf('pump-01'))), null, $bearer(16)), 503, 'no runtime configured');
// Stored readings and history an application reads (spec 030; spec 041 Part 11h): a
// window of one parameter, a page at a time or bucketed. Relay 30 (Harbour) came from
// Relay 29 (Acme), which came from Relay 28 (Harbour): the move to Harbour shared its
// history, so both earlier parts are read, under the parameter each profile copy
// mapped. Long retentions keep the January windows whole. A browser of its own, and an
// application of Harbour's. All of it is undone afterwards.
$movesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        meter bigint := (select id from public.device_profiles where name = 'Meter' and organization_id = acme);
        sensor bigint := (select id from public.device_profiles where name = 'Sensor' and organization_id = acme);
        meter_artifact bigint := (select min(id) from public.device_profile_artifacts where device_profile_id = meter);
        sensor_artifact bigint := (select min(id) from public.device_profile_artifacts where device_profile_id = sensor);
    begin
        if exists (select 1 from public.device_profile_copies) then
            raise exception 'the recording expects no profile copies yet';
        end if;
        insert into public.devices
          select (jsonb_populate_record(null::public.devices, to_jsonb(d) || jsonb_build_object('id', nextval('public.devices_id_seq'),
              'uuid', v.uuid, 'code', v.code, 'name', v.name, 'organization_id', v.organization, 'site_id', null, 'entity_id', null, 'draft', v.draft,
              'applied_configuration_uuid', null, 'last_applied_configuration_uuid', null, 'reserved_source_uuid', null, 'device_discovery_candidate_id', null))).*
            from public.devices d, (values
                ('00000000-0000-4000-8000-0000000ab6d8', 'relay-28', 'Relay 28', harbour,
                    jsonb_build_object('artifact_uuid', (select uuid::text from public.device_profile_artifacts where id = sensor_artifact))),
                ('00000000-0000-4000-8000-0000000ab6d9', 'relay-29', 'Relay 29', acme, 'null'::jsonb),
                ('00000000-0000-4000-8000-0000000ab6da', 'relay-30', 'Relay 30', harbour, 'null'::jsonb)) as v(uuid, code, name, organization, draft)
           where d.code = 'pump-01' and d.organization_id = acme
           order by v.code;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
          select '00000000-0000-4000-8000-0000000ab6f9', id, meter_artifact, 1, 'recorded',
              jsonb_build_object('profile_artifact_uuid', (select uuid::text from public.device_profile_artifacts where id = meter_artifact), 'mappings', '[]'::jsonb),
              '2026-01-02 00:00:00+00'
            from public.devices where uuid = '00000000-0000-4000-8000-0000000ab6d9';
        update public.devices set last_applied_configuration_uuid = '00000000-0000-4000-8000-0000000ab6f9' where uuid = '00000000-0000-4000-8000-0000000ab6d9';
        insert into public.device_links (uuid, predecessor_device_id, successor_device_id, source_organization_id, target_organization_id, cutover_at, history_included, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab6e1', (select id from public.devices where uuid = '00000000-0000-4000-8000-0000000ab6d8'),
                (select id from public.devices where uuid = '00000000-0000-4000-8000-0000000ab6d9'), harbour, acme, '2026-01-05 00:00:00+00', false, '2026-01-05 00:00:00+00', '2026-01-05 00:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab6e2', (select id from public.devices where uuid = '00000000-0000-4000-8000-0000000ab6d9'),
                (select id from public.devices where uuid = '00000000-0000-4000-8000-0000000ab6da'), acme, harbour, '2026-01-08 00:00:00+00', true, '2026-01-08 00:00:00+00', '2026-01-08 00:00:00+00');
        -- The newest copy to Harbour maps the parameter under a key PHP holds as an integer: passed over.
        insert into public.device_profile_copies (source_profile_id, source_artifact_id, target_organization_id, target_profile_id, target_artifact_id, parameter_map, created_at, updated_at) values
            (meter, meter_artifact, harbour, sensor, sensor_artifact, '{"00000000-0000-4000-8000-0000000ab6f1": "00000000-0000-4000-8000-0000000ab6f0"}', '2026-01-08 00:00:00+00', '2026-01-08 00:00:00+00'),
            (sensor, sensor_artifact, acme, meter, meter_artifact, '{"00000000-0000-4000-8000-0000000ab6f2": "00000000-0000-4000-8000-0000000ab6f1"}', '2026-01-05 00:00:00+00', '2026-01-05 00:00:00+00'),
            (meter, sensor_artifact, harbour, meter, meter_artifact, '{"7": "00000000-0000-4000-8000-0000000ab6f0", "other": "00000000-0000-4000-8000-0000000ab6f3"}', '2026-01-09 00:00:00+00', '2026-01-09 00:00:00+00');
        insert into public.telemetry_retention_settings (scope_key, organization_id, days, revision, created_at, updated_at)
          select 'organization:' || uuid::text, id, case when id = harbour then 3000 else 3650 end, 1, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'
            from public.organizations where id in (acme, harbour);
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab0ee', harbour, 'Harbour history', '["telemetry:read"]',
                json_build_array('00000000-0000-4000-8000-0000000ab6da', (select uuid::text from public.devices where code = 'till-02' and organization_id = harbour)), null,
                '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990019, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0ee'),
              'application', encode(sha256(convert_to('recorded-token-19', 'UTF8')), 'hex'),
              '["telemetry:read"]', timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00';
    end $$;
    SQL;
DB::unprepared($movesSetup);
$examples['apps.telemetry-moves-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $movesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$moves = $browser();
$relay30 = '00000000-0000-4000-8000-0000000ab6da';
$till02 = (string) Device::where('organization_id', $harbour->getKey())->where('code', 'till-02')->value('uuid');
$movedParameter = '00000000-0000-4000-8000-0000000ab6f0';
$movesRead = static function (string $name, string $device, string $read, array $query, ?array $runtime, int $status, string $what) use ($moves, $expect, $integration, $harbour, $bearer): void {
    $asking = $moves;
    $asking->runtime = $runtime;
    $expect($asking->send('apps.telemetry.'.$name, 'GET', $integration($harbour, 'devices/'.$device.'/telemetry/'.$read.'?'.http_build_query($query)), null, $bearer(19)), $status, $what);
};
$window = static fn (array $more = []): array => ['parameter_uuid' => $movedParameter, 'from' => '2026-01-01T00:00:00Z', 'to' => '2026-01-20T00:00:00Z', ...$more];
// The runtime gives every part the same answer; its parameter is not the one asked for,
// so the earlier parts' records show the device's own parameter in its place.
$record = static fn (int $n, array $more = []): array => ['event_uuid' => sprintf('00000000-0000-4000-8000-0000000ab7%02d', $n),
    'installation_uuid' => '7f0f1a52-0000-4000-8000-000000000001', 'adapter_revision_uuid' => '7f0f1a52-0000-4000-8000-000000000002',
    'configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'parameter_uuid' => '00000000-0000-4000-8000-0000000ab6f1',
    'received_at' => sprintf('2026-01-%02dT09:00:00.000000Z', 20 - $n), 'observed_at' => sprintf('2026-01-%02dT08:59:59.500000Z', 20 - $n),
    'data_type' => 'number', 'unit' => '°C', 'value' => 20 + $n / 4, 'quality' => 'good', 'timestamp_source' => 'device', 'historical' => $n === 2, 'tags' => [], ...$more];
$records = static fn (array $meta, int $count = 2): array => $teleAnswer(['data' => array_map($record, range(1, $count)),
    'meta' => ['from' => '2026-01-01T00:00:00.000000Z', 'to' => '2026-01-20T00:00:00.000000Z', 'limit' => 500, 'page_size' => 5,
        'returned' => $count, 'consumed' => $count, 'next_cursor' => null, 'has_more' => false, 'limit_reached' => false, 'scanned' => 9, ...$meta]]);
$movesRead('records.moved', $relay30, 'records', $window(['page_size' => 5]), $records([]), 200, "a moved device's records, then each earlier part's");
$movesRead('records.moved.full-page', $relay30, 'records', $window(['page_size' => 2]), $records(['from' => '2026-01-03T00:00:00.000000Z']), 200, 'a full page of its own, the earlier parts on the next');
$movesRead('records.moved.earlier-page', $relay30, 'records', $window(['page_size' => 2, 'cursor' => 'earlier.2.1.']), $records(['next_cursor' => 'rt-1', 'has_more' => true]), 200, 'the first earlier part, which goes on');
$movesRead('records.moved.earlier-cursor', $relay30, 'records', $window(['page_size' => 2, 'cursor' => 'earlier.4.1.rt-1']), $records([]), 200, 'the rest of the first earlier part, the older one next');
$movesRead('records.moved.older-part', $relay30, 'records', $window(['page_size' => 2, 'cursor' => 'earlier.6.2.']), $records(['limit_reached' => true]), 200, 'the oldest part');
$movesRead('records.moved.past-parts', $relay30, 'records', $window(['page_size' => 2, 'cursor' => 'earlier.6.3.rt-9']), $records([]), 200, 'a cursor past every part');
$movesRead('records.moved.limit', $relay30, 'records', $window(['limit' => 3]), $records([]), 200, 'the limit reached in the first earlier part');
$movesRead('records.moved.own-cursor', $relay30, 'records', $window(['page_size' => 2]), $records(['next_cursor' => 'own-2', 'has_more' => true]), 200, 'its own records go on');
$movesRead('records.moved.other-parameter', $relay30, 'records', $window(['parameter_uuid' => '00000000-0000-4000-8000-0000000ab6f3']), $records([]), 200, 'a parameter only the newest copy maps, under a key that is no UUID');
$movesRead('records.stopped', $till02, 'records', $window(), $records([]), 200, 'a device whose move stopped sharing');
foreach (['earlier.500.1.' => 'consumed the whole limit', 'earlier.x.1.' => 'a count that is no number', 'earlier.2.y.' => 'hops that are no number', 'earlier.' => 'nothing after the prefix'] as $cursor => $why) {
    $movesRead('records.moved.cursor.'.$why, $relay30, 'records', $window(['cursor' => $cursor]), null, 422, 'an earlier cursor: '.$why);
}
$movesRead('records.runtime-500', $relay30, 'records', $window(), $teleAnswer(['message' => 'storage unavailable'], 500), 503, 'a runtime that fails');
$movesRead('records.runtime-422', $relay30, 'records', $window(), $teleAnswer(['message' => 'The cursor does not match the query.'], 422), 422, 'a runtime that refuses');
$movesRead('records.outside', $uuidOf('pump-01'), 'records', $window(), null, 404, 'a device outside the grant');
foreach (['no-parameter' => ['parameter_uuid' => null], 'date-only' => ['from' => '2026-01-01'], 'backwards' => ['to' => '2025-12-31T00:00:00Z'],
    'long' => ['to' => '2026-02-01T00:00:01Z'], 'offset' => ['from' => '2026-01-01T02:00:00+02:00', 'to' => '2026-02-01T01:59:59+02:00', 'page_size' => 1000],
    'limit-zero' => ['limit' => 0], 'limit-text' => ['limit' => 'many'], 'page-size' => ['page_size' => 101], 'cursor-long' => ['cursor' => str_repeat('c', 513)]] as $case => $more) {
    $movesRead('records.invalid.'.$case, $relay30, 'records', array_filter($window($more), static fn (mixed $value): bool => $value !== null), null, 422, 'records with '.$case);
}
// History: each answer's series in turn, the earlier parts' first, at one bucket width.
$series = static fn (int $points, array $more = []): array => ['configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'unit' => '°C', 'data_type' => 'number',
    'configurations' => [['configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'from' => '2026-01-01T00:00:00.000000Z']],
    'points' => array_map(static fn (int $n): array => ['at' => gmdate('Y-m-d\TH:i:s.000000\Z', strtotime('2026-01-02T00:00:00Z') + $n * 6567), 'value' => 20 + $n / 8,
        'min' => 19.5, 'max' => 22, 'count' => $n % 5, 'extra' => 'left out'], range(0, $points - 1)), ...$more];
$history = static fn (array $data, array $more = []): array => $teleAnswer(['from' => '2026-01-01T00:00:00.000000Z', 'to' => '2026-01-20T00:00:00.000000Z',
    'bucket_seconds' => 6567, 'data' => $data, ...$more]);
$movesRead('history.moved', $relay30, 'history', $window(), $history([$series(3), $series(1, ['unit' => null, 'data_type' => 'boolean'])]), 200, "a moved device's history, the earlier parts' series first");
$movesRead('history.moved.max-points', $relay30, 'history', $window(['max_points' => 1000]), $history([$series(2)], ['from' => null, 'to' => null]), 200, 'more points, and a runtime that names no window');
$movesRead('history.moved.too-many', $relay30, 'history', $window(), $history([$series(700)]), 422, 'more than 2000 points over every answer');
$movesRead('history.other-parameter', $relay30, 'history', $window(['parameter_uuid' => '00000000-0000-4000-8000-0000000ab6f3', 'max_points' => 10]), $history([$series(2)]), 200, 'a parameter only the newest copy maps, under a key that is no UUID');
$movesRead('history.stopped', $till02, 'history', $window(), $history([]), 200, 'a device whose move stopped sharing');
$movesRead('history.runtime-504', $relay30, 'history', $window(), $teleAnswer(['message' => 'The range took too long.'], 504), 504, 'a runtime that ran out of time');
$movesRead('history.runtime-422', $relay30, 'history', $window(), $teleAnswer(['message' => 'The configuration does not compile.'], 422), 422, 'a runtime that refuses');
$movesRead('history.outside', $uuidOf('pump-01'), 'history', $window(), null, 404, 'a device outside the grant');
foreach (['max-points-low' => ['max_points' => 9], 'max-points-high' => ['max_points' => 1001], 'long' => ['to' => '2026-02-01T00:00:01Z'], 'no-to' => ['to' => null]] as $case => $more) {
    $movesRead('history.invalid.'.$case, $relay30, 'history', array_filter($window($more), static fn (mixed $value): bool => $value !== null), null, 422, 'history with '.$case);
}
DB::table('personal_access_tokens')->where('id', 990019)->delete();
DB::statement("delete from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0ee'");
DB::statement('delete from public.telemetry_retention_settings where organization_id in (?, ?)', [$acme->getKey(), $harbour->getKey()]);
DB::statement('delete from public.device_profile_copies');
DB::statement("delete from public.device_links where uuid::text like '00000000-0000-4000-8000-0000000ab6e%'");
DB::statement("update public.devices set last_applied_configuration_uuid = null where uuid = '00000000-0000-4000-8000-0000000ab6d9'");
DB::statement("delete from public.device_configurations where uuid = '00000000-0000-4000-8000-0000000ab6f9'");
DB::statement("delete from public.devices where uuid::text like '00000000-0000-4000-8000-0000000ab6d%'");
// The location bindings an application reads, and one location event under a version of
// one (spec 039; spec 041 Part 11k): every applied version of a device's binding, from
// the automations of the organization. Versions that failed, ran elsewhere, bind another
// schema, another organization's or another device are left out. Each binding keeps the
// order and the extra keys it was stored with. A browser of its own.
$locationSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        acme_uuid text := (select uuid::text from public.organizations where id = acme);
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        pump2 text := (select uuid::text from public.devices where code = 'pump-02' and organization_id = acme);
    begin
        insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab8f1', acme, 'Yard fence', '{}', '{}', 'recorded', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab8f2', harbour, 'Harbour fence', '{}', '{}', 'recorded', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, created_at, definition)
          select v.uuid::uuid, (select id from public.automation_workflows where uuid = v.workflow::uuid), v.generation, 1, v.target, v.status, '2026-01-09 08:00:00+00',
              json_build_object('nodes', '[]'::json, 'binding', json_build_object(
                  'uuid', '00000000-0000-4000-8000-0000000ab8b1', 'device_uuid', v.device, 'schema_version', v.schema, 'revision', v.generation,
                  'organization_uuid', v.organization, 'configuration_uuid', '00000000-0000-4000-8000-0000000ab6c1', 'generation', v.generation,
                  'latitude_parameter_uuid', '00000000-0000-4000-8000-0000000ab8a1', 'longitude_parameter_uuid', '00000000-0000-4000-8000-0000000ab8a2',
                  'accuracy_parameter_uuid', null, 'pairing', 'same_event', 'max_age_seconds', 3600,
                  'max_future_skew_seconds', 120, 'allow_unknown_accuracy', v.generation = 1, 'device_name', 'left out', 'accuracy', 2.50))
            from (values
                ('00000000-0000-4000-8000-0000000ab8d1', '00000000-0000-4000-8000-0000000ab8f1', 1, 'active', 'succeeded', pump1, 'location-binding.v1', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d2', '00000000-0000-4000-8000-0000000ab8f1', 2, 'active', 'succeeded', pump1, 'location-binding.v1', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d3', '00000000-0000-4000-8000-0000000ab8f1', 3, 'active', 'failed', pump1, 'location-binding.v1', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d4', '00000000-0000-4000-8000-0000000ab8f1', 4, 'runtime', 'succeeded', pump1, 'location-binding.v1', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d5', '00000000-0000-4000-8000-0000000ab8f1', 5, 'active', 'succeeded', pump1, 'location-binding.v2', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d6', '00000000-0000-4000-8000-0000000ab8f1', 6, 'active', 'succeeded', pump1, 'location-binding.v1', '00000000-0000-4000-8000-0000000ab0ff'),
                ('00000000-0000-4000-8000-0000000ab8d7', '00000000-0000-4000-8000-0000000ab8f2', 1, 'active', 'succeeded', pump1, 'location-binding.v1', acme_uuid),
                ('00000000-0000-4000-8000-0000000ab8d8', '00000000-0000-4000-8000-0000000ab8f1', 8, 'active', 'succeeded', pump2, 'location-binding.v1', acme_uuid))
              as v(uuid, workflow, generation, target, status, device, schema, organization);
    end $$;
    SQL;
DB::unprepared($locationSetup);
$examples['apps.locations-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $locationSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$locate = $browser();
$locateRead = static function (string $name, string $path, ?array $runtime, int $status, string $what, int $token = 16) use ($locate, $expect, $integration, $acme, $bearer): void {
    $asking = $locate;
    $asking->runtime = $runtime;
    $expect($asking->send('apps.locations.'.$name, 'GET', $integration($acme, $path), null, $token === 0 ? [] : $bearer($token)), $status, $what);
};
$pump1 = $uuidOf('pump-01');
$bindingsOf = static fn (string $device, string $query = ''): string => 'devices/'.$device.'/location-bindings'.$query;
$locateRead('bindings', $bindingsOf($pump1), null, 200, "every applied version of a device's binding, oldest first");
$locateRead('bindings.page', $bindingsOf($pump1, '?per_page=1&page=2'), null, 200, 'the second page of one');
$locateRead('bindings.past', $bindingsOf($pump1, '?page=9'), null, 200, 'a page past the last');
$locateRead('bindings.other-device', $bindingsOf($uuidOf('pump-02')), null, 200, "another device's binding");
$locateRead('bindings.none', $bindingsOf($uuidOf('fan-06')), null, 200, 'a device with no binding');
$locateRead('bindings.upper-case', $bindingsOf(strtoupper($pump1)), null, 200, 'a device UUID in upper case finds the device, but no binding');
$locateRead('bindings.scope', $bindingsOf($pump1), null, 200, 'a device of a scope', 17);
foreach (['per-page-zero' => '?per_page=0', 'per-page-high' => '?per_page=101', 'page-text' => '?page=abc', 'page-zero' => '?page=0'] as $case => $query) {
    $locateRead('bindings.invalid.'.$case, $bindingsOf($pump1, $query), null, 422, 'bindings with '.$case);
}
$locateRead('bindings.outside', $bindingsOf($uuidOf('valve-05')), null, 404, 'a device outside the grant');
$locateRead('bindings.unknown', $bindingsOf(NO_SUCH), null, 404, 'a device that is not there');
$locateRead('bindings.not-a-uuid', $bindingsOf('pump-01'), null, 404, 'a code where the UUID goes');
$locateRead('bindings.lacks', $bindingsOf($pump1), null, 403, 'an application that reads no telemetry', 18);
$locateRead('bindings.no-token', $bindingsOf($pump1), null, 401, 'no token', 0);
$event = '00000000-0000-4000-8000-0000000ab8e1';
$locationOf = static fn (string $device, ?string $version, string $event = '00000000-0000-4000-8000-0000000ab8e1'): string => 'devices/'.$device.'/locations/'.$event
    .($version === null ? '' : '?version_uuid='.$version);
// The fix as the contract's fixture has it, under this event; the runtime's numbers are
// passed on as PHP reads them (51.0 stays a float).
$fix = ['event_id' => $event, ...array_diff_key(json_decode((string) file_get_contents(__DIR__.'/../../contracts/location/v1/fix.fixture.json'), true), ['event_id' => 0])];
$located = $teleAnswer(['found' => true, 'data' => $fix]);
$locateRead('show', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $located, 200, 'a location event under a version of the binding, the binding sent to the runtime as it was stored');
$locateRead('show.newer', $locationOf($pump1, '00000000-0000-4000-8000-0000000AB8D2'), $located, 200, 'under the newer version, named in upper case');
$locateRead('show.scope', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $located, 200, 'a device of a scope', 17);
$locateRead('show.not-found', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer(['found' => false]), 404, 'an event the runtime does not have');
$locateRead('show.found-text', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer(['found' => 'yes', 'data' => $fix]), 200, 'a runtime that answers found as text');
$locateRead('show.runtime-null', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer('null'), 404, 'a runtime that answers null');
$locateRead('show.runtime-list', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer('[1, 2]'), 404, 'a runtime that answers a list');
$locateRead('show.runtime-422', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer(['message' => 'The binding does not compile.'], 422), 422, 'a runtime that refuses');
$locateRead('show.runtime-500', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), $teleAnswer(['message' => 'storage unavailable'], 500), 503, 'a runtime that fails');
$locateRead('show.runtime-refused', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), ['refuse' => true], 503, 'a runtime out of reach');
$locateRead('show.no-version', $locationOf($pump1, null), null, 422, 'no version');
$locateRead('show.bad-version', $locationOf($pump1, 'v1'), null, 422, 'a version that is no UUID');
$locateRead('show.failed-version', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d3'), null, 404, 'a version that failed');
$locateRead('show.elsewhere-version', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d7'), null, 404, "a version of another organization's automation");
$locateRead('show.other-device-version', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d8'), null, 404, "a version of another device's binding");
$locateRead('show.outside', $locationOf($uuidOf('valve-05'), '00000000-0000-4000-8000-0000000ab8d1'), null, 404, 'a device outside the grant');
$locateRead('show.outside.no-version', $locationOf($uuidOf('valve-05'), null), null, 422, 'a device outside the grant, without a version');
$locateRead('show.not-an-event', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1', 'event-1'), null, 404, 'an event that is no UUID');
$locateRead('show.lacks', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), null, 403, 'an application that reads no telemetry', 18);
$locateRead('show.no-token', $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1'), null, 401, 'no token', 0);
$bareLocate = $browser();
$bareLocate->runtime = null;
$expect($bareLocate->send('apps.locations.show.not-configured', 'GET', $integration($acme, $locationOf($pump1, '00000000-0000-4000-8000-0000000ab8d1')), null, $bearer(16)), 503, 'no runtime configured');
DB::statement("delete from public.automation_deployments where uuid::text like '00000000-0000-4000-8000-0000000ab8d%'");
DB::statement("delete from public.automation_workflows where uuid::text like '00000000-0000-4000-8000-0000000ab8f%'");
// Geofences an application keeps (spec 039; spec 041 Part 11l): a fence over the
// devices of its grant, each device's location bound, saved and turned on in one
// request under the caller's operation UUID; a workflow per device, compiled by the
// runtime, then deployed. Pump 01 and Meter 03 run the configuration their bindings
// name; Pump 02 does not, so its activation fails until retried. Dock is a fence of
// Meter 03's from before. Three applications: one over the fleet, one over Pump 01
// only, one that only reads. The activation items' ids start at a known number, as
// their path names them (set by the database's owner). All of it is undone afterwards.
$geofenceSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        meter3 bigint := (select id from public.devices where code = 'meter-03' and organization_id = acme);
        dock_workflow bigint;
        dock bigint;
    begin
        insert into public.device_location_bindings (uuid, organization_id, device_id, configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid,
            accuracy_parameter_uuid, max_age_seconds, max_future_skew_seconds, allow_unknown_accuracy, revision, updated_by, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000abab' || v.n)::uuid, acme, d.id, coalesce(d.applied_configuration_uuid, '00000000-0000-4000-8000-0000000ab6c1'), 1,
              '00000000-0000-4000-8000-0000000abaa1', '00000000-0000-4000-8000-0000000abaa2', case when v.n = 1 then '00000000-0000-4000-8000-0000000abaa3'::uuid end,
              600, 30, v.n <> 1, v.n, admin, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from (values (1, 'pump-01'), (2, 'pump-02'), (3, 'meter-03')) as v(n, code)
            join public.devices d on d.code = v.code and d.organization_id = acme;
        insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, updated_by, created_at, updated_at,
            deployment_generation, deployment_status)
          values ('00000000-0000-4000-8000-0000000abaf1', acme, 'Dock — Meter 03', 1, '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '{}', 'dock-hash',
              admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00', 1, 'applied')
          returning id into dock_workflow;
        insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000abac1', acme, 'Dock', '{"type":"Polygon","coordinates":[[[79.8,6.9],[79.9,6.9],[79.9,7],[79.8,6.9]]]}', 2, admin, admin,
              '2026-01-09 08:00:00+00', '2026-01-09 09:00:00+00')
          returning id into dock;
        insert into public.geofence_assignments (uuid, organization_id, geofence_id, device_location_binding_id, automation_workflow_id, policy, desired_geofence_revision,
            applied_geofence_revision, status, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000abad1', acme, dock, (select id from public.device_location_bindings where device_id = meter3), dock_workflow,
              '{"outside_for_seconds":60,"max_gap_seconds":300,"minimum_samples":2,"uncertainty_metres":25.5}', 2, 2, 'active', '2026-01-09 08:00:00+00', '2026-01-09 09:00:00+00');
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab0c' || (array['4', '5', '6'])[n])::uuid, acme, (array['Fleet fences', 'Pump fences', 'Fence viewer'])[n],
              case n when 3 then '["geofences:read"]'::json else '["devices:read","geofences:read","geofences:manage","geofences:activate","locations:read"]'::json end,
              (select json_agg(uuid::text order by code) from public.devices where organization_id = acme
                and code in (select unnest(case n when 2 then array['pump-01'] else array['pump-01', 'pump-02', 'meter-03', 'fan-06'] end))),
              null, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from generate_series(1, 3) as n;
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0c' || (array['4', '5', '6'])[n - 19])::uuid),
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'),
              '["devices:read","geofences:read","geofences:manage","geofences:activate","locations:read"]', timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(20, 22) as n;
    end $$;
    SQL;
// The application's role may not move a sequence, so the test does this as the owner.
$geofenceSequence = "select setval('public.geofence_activation_items_id_seq', 990000)";
DB::statement($geofenceSequence);
$examples['apps.geofences-sequence'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $geofenceSequence, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
DB::unprepared($geofenceSetup);
$examples['apps.geofences-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $geofenceSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$fencer = $browser();
$fenceSend = static function (string $name, string $method, string $path, ?array $body, int $status, string $what, int $token = 20, array $answers = []) use ($fencer, $expect, $integration, $acme, $bearer): void {
    $asking = $fencer;
    $asking->runtimeAnswers = $answers;
    $expect($asking->send('apps.geofences.'.$name, $method, $integration($acme, $path), $body, $token === 0 ? [] : $bearer($token)), $status, $what);
    $asking->runtimeAnswers = [];
};
// Each workflow the runtime compiled, under the UUIDs this request made.
$compiledFor = static function (string $name) use (&$examples): void {
    foreach (isset($examples[$name]['runtime']) ? ['runtime'] : array_keys($examples[$name]['runtimes'] ?? []) as $one) {
        $exchange = $one === 'runtime' ? $examples[$name]['runtime'] : $examples[$name]['runtimes'][$one];
        if ($exchange['request']['path'] === '/internal/workflows/compile') {
            if ($one === 'runtime') {
                $examples[$name]['runtime']['request']['generated'] = ['workflow.uuid', 'workflow.version_uuid'];
            } else {
                $examples[$name]['runtimes'][$one]['request']['generated'] = ['workflow.uuid', 'workflow.version_uuid'];
            }
        }
    }
};
$fenceDevice = static fn (string $code): Device => Device::where('organization_id', $acme->getKey())->where('code', $code)->firstOrFail();
$compiled = static function (string $code, string $hash) use ($fenceDevice): array {
    $device = $fenceDevice($code);

    return ['status' => 200, 'body' => json_encode(['valid' => true, 'definition' => ['binding' => ['device_uuid' => $device->uuid,
        'configuration_uuid' => $device->applied_configuration_uuid ?? '00000000-0000-4000-8000-0000000ab6c1', 'generation' => 1], 'zone' => 'yard/é'],
        'definition_hash' => $hash], JSON_UNESCAPED_SLASHES)];
};
$snapshot = static fn (string $hash): array => ['status' => 200, 'body' => '{"valid":true,"definition":{"snapshot":"'.$hash.'"},"definition_hash":"'.$hash.'"}'];
$policy = ['outside_for_seconds' => 120, 'max_gap_seconds' => 600, 'minimum_samples' => 3, 'uncertainty_metres' => 2.5];
$ring = [[79.85, 6.92], [79.86, 6.92], [79.86, 6.93], [79.85, 6.92]];
$fenceBody = static fn (array $more = []): array => ['operation_uuid' => '00000000-0000-4000-8000-0000000abae1', 'name' => 'Yard / é',
    'geometry' => ['coordinates' => [[['79.85', '6.92'], [79.86, 6.92], [79.86, 6.93], ['79.85', 6.92]]], 'type' => 'Polygon'],
    'assignments' => [['note' => 'left out', 'policy' => ['uncertainty_metres' => '2.50', 'minimum_samples' => '3', 'max_gap_seconds' => 600, 'outside_for_seconds' => '120', 'extra' => 1],
        'device_uuid' => $fenceDevice('pump-01')->uuid], ['device_uuid' => $fenceDevice('pump-02')->uuid, 'policy' => $policy]], ...$more];
$fenceSend('store.invalid', 'POST', 'geofences', [], 422, 'a geofence without anything');
$fenceSend('store.invalid.shape', 'POST', 'geofences', ['operation_uuid' => 'op', 'expected_revision' => -1, 'name' => str_repeat('n', 256),
    'geometry' => ['type' => 'Point', 'coordinates' => [[[200, 80], [1]], []], 'crs' => 'x'],
    'assignments' => [['device_uuid' => 'pump-01', 'policy' => ['outside_for_seconds' => 90000, 'max_gap_seconds' => 0, 'minimum_samples' => 'many', 'uncertainty_metres' => -1]],
        ['device_uuid' => 'pump-01']]], 422, 'a geofence of the wrong shape');
$fenceSend('store.outside', 'POST', 'geofences', $fenceBody(['assignments' => [['device_uuid' => $fenceDevice('valve-05')->uuid, 'policy' => $policy]]]), 403, 'a device outside the grant');
$fenceSend('store.no-binding', 'POST', 'geofences', $fenceBody(['assignments' => [['device_uuid' => $fenceDevice('fan-06')->uuid, 'policy' => $policy]]]), 404, 'a device whose location is not bound');
$fenceSend('store.rejected', 'POST', 'geofences', $fenceBody(), 422, 'a geofence the runtime rejects', 20, [['status' => 200, 'body' => '{"valid":false,"diagnostics":[]}']]);
$compiledFor('apps.geofences.store.rejected');
$fenceSend('store.revision', 'POST', 'geofences', $fenceBody(['expected_revision' => 3]), 409, 'a new geofence that does not start at revision zero', 20,
    [$compiled('pump-01', 'yard-pump-1'), $compiled('pump-02', 'yard-pump-2')]);
$compiledFor('apps.geofences.store.revision');
$fenceSend('store.lacks', 'POST', 'geofences', $fenceBody(), 403, 'an application that only reads geofences', 22);
$fenceSend('store', 'POST', 'geofences', $fenceBody(), 202, 'a geofence saved and turned on: Pump 01 asked of the runtime, Pump 02 refused', 20,
    [$compiled('pump-01', 'yard-pump-1'), $compiled('pump-02', 'yard-pump-2'), $snapshot('yard-snapshot-1')]);
$compiledFor('apps.geofences.store');
$madeInStore = ['data.uuid', 'data.assignments.0.uuid', 'data.assignments.0.workflow_uuid', 'data.assignments.1.uuid', 'data.assignments.1.workflow_uuid',
    'activation.items.0.assignment_uuid', 'activation.items.0.operation_uuid', 'activation.items.1.assignment_uuid', 'activation.items.1.operation_uuid'];
$examples['apps.geofences.store']['generated'] = $madeInStore;
$examples['apps.geofences.store']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
// PHP lists a geofence's assignments as the table holds them, in no order it names.
$examples['apps.geofences.store']['unordered'] = ['data.assignments'];
$yard = (string) DB::table('geofences')->where('name', 'Yard / é')->value('uuid');
$yardBatch = '00000000-0000-4000-8000-0000000abae1';
$fenceSend('store.again', 'POST', 'geofences', $fenceBody(), 202, 'the same request again answers what it made');
$examples['apps.geofences.store.again']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
$examples['apps.geofences.store.again']['unordered'] = ['data.assignments'];
$fenceSend('store.reused', 'POST', 'geofences', $fenceBody(['name' => 'Another yard']), 409, 'the operation UUID again for another geofence', 20,
    [$compiled('pump-01', 'yard-pump-1'), $compiled('pump-02', 'yard-pump-2')]);
$compiledFor('apps.geofences.store.reused');
$fenceSend('store.reused.other-application', 'POST', 'geofences', $fenceBody(['assignments' => [['device_uuid' => $fenceDevice('pump-01')->uuid, 'policy' => $policy]]]),
    409, "the operation UUID of another application's activation", 21);
$activation = static fn (string $fence, string $batch, string $more = ''): string => 'geofences/'.$fence.'/activations/'.$batch.$more;
$fenceSend('activation.pending', 'GET', $activation($yard, $yardBatch), null, 200, "an activation the runtime has not answered, Pump 02's failed");
$examples['apps.geofences.activation.pending']['moments'] = ['data.created_at', 'data.updated_at'];
// The runtime confirms Pump 01's workflow.
$fenceApplied = <<<'SQL'
    update public.automation_deployments set status = 'succeeded', completed_at = '2026-01-10 08:00:00+00'
     where uuid in (select operation_uuid from public.geofence_activation_items where status = 'pending' and target = 'active');
    update public.automation_workflows set pending_operation_uuid = null, applied_deployment_uuid = desired_deployment_uuid, deployment_status = 'applied'
     where pending_operation_uuid in (select uuid from public.automation_deployments where status = 'succeeded');
    SQL;
DB::unprepared($fenceApplied);
$examples['apps.geofences-applied'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $fenceApplied, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$fenceSend('activation', 'GET', $activation($yard, $yardBatch), null, 200, 'the activation once the runtime applied Pump 01');
$examples['apps.geofences.activation']['moments'] = ['data.created_at', 'data.updated_at'];
$fenceSend('activation.narrow', 'GET', $activation($yard, $yardBatch), null, 403, 'an activation over a device outside the grant', 21);
$fenceSend('activation.unknown', 'GET', $activation($yard, '00000000-0000-4000-8000-0000000abaef'), null, 404, 'an activation that is not there');
$fenceSend('activation.unknown-fence', 'GET', $activation('00000000-0000-4000-8000-0000000abacf', $yardBatch), null, 404, 'a geofence that is not there');
$fenceSend('retry.succeeded', 'POST', $activation($yard, $yardBatch, '/items/990001/retry'), null, 409, 'retrying an activation that succeeded');
$fenceSend('retry', 'POST', $activation($yard, $yardBatch, '/items/990002/retry'), null, 200, 'retrying the failed one, which fails again');
$examples['apps.geofences.retry']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['apps.geofences.retry']['generated'] = ['data.items.1.operation_uuid'];
$fenceSend('retry.unknown', 'POST', $activation($yard, $yardBatch, '/items/990999/retry'), null, 404, 'an item that is not there');
$fenceSend('retry.not-a-number', 'POST', $activation($yard, $yardBatch, '/items/two/retry'), null, 404, 'an item that is no number');
$fenceSend('retry.narrow', 'POST', $activation($yard, $yardBatch, '/items/990002/retry'), null, 403, 'retrying over a device outside the grant', 21);
$fenceSend('retry.lacks', 'POST', $activation($yard, $yardBatch, '/items/990002/retry'), null, 403, 'an application that only reads geofences', 22);
// Saving it again: Pump 02 dropped, Meter 03 added, Pump 01 kept.
$update = static fn (array $more = []): array => ['operation_uuid' => '00000000-0000-4000-8000-0000000abae2', 'expected_revision' => 1, 'name' => 'Yard 2',
    'geometry' => ['type' => 'Polygon', 'coordinates' => [$ring]],
    'assignments' => [['device_uuid' => $fenceDevice('pump-01')->uuid, 'policy' => $policy], ['device_uuid' => $fenceDevice('meter-03')->uuid, 'policy' => [...$policy, 'uncertainty_metres' => 10]]], ...$more];
$fenceSend('update.narrow', 'PUT', 'geofences/'.$yard, $update(), 403, 'a geofence with a device outside the grant', 21);
$fenceSend('update.outside', 'PUT', 'geofences/'.$yard, $update(['assignments' => [['device_uuid' => $fenceDevice('valve-05')->uuid, 'policy' => $policy]]]), 403, 'adding a device outside the grant');
$fenceSend('update.unknown', 'PUT', 'geofences/00000000-0000-4000-8000-0000000abacf', $update(), 404, 'a geofence that is not there');
$fenceSend('update.invalid', 'PUT', 'geofences/'.$yard, ['expected_revision' => 'one'], 422, 'a geofence saved without anything');
$fenceSend('update.stale', 'PUT', 'geofences/'.$yard, $update(['operation_uuid' => '00000000-0000-4000-8000-0000000abae3', 'expected_revision' => 0,
    'assignments' => [['device_uuid' => $fenceDevice('pump-01')->uuid, 'policy' => $policy]]]), 409, 'saving over an old revision', 20, [$compiled('pump-01', 'yard-pump-1b')]);
$compiledFor('apps.geofences.update.stale');
$fenceSend('update', 'PUT', 'geofences/'.$yard, $update(), 202, 'saved again: Pump 01 and Meter 03 turned on, Pump 02 turned off', 20,
    [$compiled('pump-01', 'yard-pump-1c'), $compiled('meter-03', 'yard-meter-3'), $snapshot('yard-snapshot-2'), $snapshot('yard-snapshot-3')]);
$compiledFor('apps.geofences.update');
$examples['apps.geofences.update']['generated'] = ['data.assignments.0.uuid', 'data.assignments.0.workflow_uuid', 'data.assignments.1.uuid', 'data.assignments.1.workflow_uuid',
    'data.assignments.2.uuid', 'data.assignments.2.workflow_uuid', 'activation.items.0.assignment_uuid', 'activation.items.0.operation_uuid', 'activation.items.1.assignment_uuid',
    'activation.items.1.operation_uuid', 'activation.items.2.assignment_uuid', 'activation.items.2.operation_uuid'];
$examples['apps.geofences.update']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
$examples['apps.geofences.update']['unordered'] = ['data.assignments'];
// Reading them.
$fenceSend('index', 'GET', 'geofences', null, 200, 'the geofences over the devices of the grant, by name');
$examples['apps.geofences.index']['moments'] = ['data.1.created_at', 'data.1.updated_at'];
$examples['apps.geofences.index']['unordered'] = ['data.1.assignments'];
$examples['apps.geofences.index']['generated'] = ['data.1.assignments.0.uuid', 'data.1.assignments.0.workflow_uuid', 'data.1.assignments.1.uuid', 'data.1.assignments.1.workflow_uuid',
    'data.1.assignments.2.uuid', 'data.1.assignments.2.workflow_uuid'];
$fenceSend('index.narrow', 'GET', 'geofences', null, 200, "only Pump 01's assignment", 21);
$examples['apps.geofences.index.narrow']['moments'] = ['data.0.created_at', 'data.0.updated_at'];
$examples['apps.geofences.index.narrow']['generated'] = ['data.0.assignments.0.uuid', 'data.0.assignments.0.workflow_uuid'];
$fenceSend('index.reader', 'GET', 'geofences', null, 200, 'an application that only reads geofences', 22);
$examples['apps.geofences.index.reader']['moments'] = ['data.1.created_at', 'data.1.updated_at'];
$examples['apps.geofences.index.reader']['unordered'] = ['data.1.assignments'];
$examples['apps.geofences.index.reader']['generated'] = $examples['apps.geofences.index']['generated'];
$fenceSend('show', 'GET', 'geofences/'.$yard, null, 200, 'one geofence');
$examples['apps.geofences.show']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['apps.geofences.show']['unordered'] = ['data.assignments'];
$examples['apps.geofences.show']['generated'] = ['data.assignments.0.uuid', 'data.assignments.0.workflow_uuid', 'data.assignments.1.uuid', 'data.assignments.1.workflow_uuid',
    'data.assignments.2.uuid', 'data.assignments.2.workflow_uuid'];
$fenceSend('show.dock', 'GET', 'geofences/00000000-0000-4000-8000-0000000abac1', null, 200, 'a geofence from before');
$fenceSend('show.dock.narrow', 'GET', 'geofences/00000000-0000-4000-8000-0000000abac1', null, 404, 'a geofence over no device of the grant', 21);
$fenceSend('show.unknown', 'GET', 'geofences/00000000-0000-4000-8000-0000000abacf', null, 404, 'a geofence that is not there');
$fenceSend('show.not-a-uuid', 'GET', 'geofences/yard', null, 404, 'a name where the UUID goes');
$fenceSend('show.no-token', 'GET', 'geofences/'.$yard, null, 401, 'no token', 0);
// The map of where devices are (Part 11m): each requested device's location binding,
// its geofence assignment (of the geofence named, if one is) and the workflow's applied
// deployment sent to the runtime, which answers each device's latest fix and trail;
// the control plane adds whether the device's geofence workflow has an alert open.
// Each request names devices with one assignment at most, as PHP takes the first
// assignment the table holds.
$fenceAlert = <<<'SQL'
    insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, kind, severity, activated_at, cleared_at,
        created_at, updated_at)
      select '00000000-0000-4000-8000-0000000abaa9', a.organization_id, a.automation_workflow_id, p.id, 1, 'workflow', 'warning', '2026-01-10 08:30:00+00', null,
          '2026-01-10 08:30:00+00', '2026-01-10 08:30:00+00'
        from public.geofence_assignments a join public.device_location_bindings b on b.id = a.device_location_binding_id
        join public.automation_workflows w on w.id = a.automation_workflow_id join public.automation_deployments p on p.uuid = w.applied_deployment_uuid
        where b.uuid = '00000000-0000-4000-8000-0000000abab1';
    SQL;
DB::unprepared($fenceAlert);
$examples['apps.geofences-alert'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $fenceAlert, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$fix = json_decode((string) file_get_contents(base_path('../../contracts/location/v1/fix.fixture.json')), true, 512, JSON_THROW_ON_ERROR);
$mapped = static function (string $binding, string $code, array $more = []) use ($fix, $fenceDevice, $acme): array {
    $device = $fenceDevice($code);

    return ['device_uuid' => $device->uuid, 'device_name' => $device->name, 'binding_uuid' => $binding,
        'latest' => [...$fix, 'binding_uuid' => $binding, 'organization_uuid' => $acme->uuid, 'device_uuid' => $device->uuid],
        'condition' => 'outside', 'active' => true, 'geometry' => ['type' => 'Polygon', 'coordinates' => [[[79.85, 6.92], [79.86, 6.92], [79.86, 6.93], [79.85, 6.92]]]],
        'trail' => ['segments' => [[['event_id' => $fix['event_id'], 'observed_at' => $fix['observed_at'], 'received_at' => $fix['received_at'], 'historical' => false,
            'point' => $fix['point']]]], 'sampled' => false], ...$more];
};
$mapAnswer = static fn (array $devices): array => ['status' => 200, 'body' => json_encode(['devices' => $devices], JSON_UNESCAPED_SLASHES)];
$mapTimes = static function (string $name) use (&$examples): void {
    $examples[$name]['runtime']['request']['moments'] = ['from', 'to'];
};
$fenceSend('map.invalid', 'POST', 'location-map/query', [], 422, 'a map without anything');
$fenceSend('map.invalid.shape', 'POST', 'location-map/query', ['device_uuids' => ['pump-01', 'pump-01'], 'trail_window' => '2h', 'include_trails' => 'maybe',
    'geofence_uuid' => 'yard'], 422, 'a map of the wrong shape');
$fenceSend('map.outside', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('valve-05')->uuid], 'trail_window' => '1h', 'include_trails' => false],
    403, 'a device outside the grant');
$fenceSend('map.narrow', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-02')->uuid], 'trail_window' => '1h', 'include_trails' => false],
    403, 'a device outside a narrower grant', 21);
$fenceSend('map.lacks', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-01')->uuid], 'trail_window' => '1h', 'include_trails' => false],
    403, 'an application that reads no locations', 22);
$fenceSend('map', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-01')->uuid, $fenceDevice('fan-06')->uuid], 'trail_window' => '24h', 'include_trails' => true],
    200, "Pump 01 wandering out of the yard, and a device the runtime knows nothing more of", 20,
    [$mapAnswer([$mapped('00000000-0000-4000-8000-0000000abab1', 'pump-01'), $mapped('00000000-0000-4000-8000-0000000ababf', 'fan-06', ['latest' => null, 'condition' => 'unknown',
        'active' => false, 'geometry' => null, 'trail' => ['segments' => [], 'sampled' => false]])])]);
$mapTimes('apps.geofences.map');
$examples['apps.geofences.map']['runtime']['request']['generated'] = ['items.0.operation_uuid'];
$fenceSend('map.fence', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('meter-03')->uuid], 'trail_window' => '1h', 'include_trails' => '0',
    'geofence_uuid' => '00000000-0000-4000-8000-0000000abac1'], 200, "Meter 03 under the Dock geofence, its workflow never deployed", 20,
    [$mapAnswer([$mapped('00000000-0000-4000-8000-0000000abab3', 'meter-03', ['condition' => 'inside', 'active' => false])])]);
$mapTimes('apps.geofences.map.fence');
$fenceSend('map.removing', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-02')->uuid], 'trail_window' => '7d', 'include_trails' => 1], 200,
    'Pump 02 being taken out of the yard, and a runtime that lists no devices', 20, [['status' => 200, 'body' => '{"devices":null}']]);
$mapTimes('apps.geofences.map.removing');
$fenceSend('map.unknown-fence', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-01')->uuid], 'trail_window' => '6h', 'include_trails' => false,
    'geofence_uuid' => '00000000-0000-4000-8000-0000000abacf'], 200, 'a geofence that is not there', 20, [['status' => 200, 'body' => '{}']]);
$mapTimes('apps.geofences.map.unknown-fence');
$fenceSend('map.runtime-500', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('fan-06')->uuid], 'trail_window' => '6h', 'include_trails' => false], 503,
    'a runtime that fails', 20, [['status' => 500, 'body' => '{"message":"boom"}']]);
$mapTimes('apps.geofences.map.runtime-500');
DB::table('automation_alerts')->where('uuid', '00000000-0000-4000-8000-0000000abaa9')->delete();
$fenceEffects = <<<'SQL'
    with made as (
        select uuid::text as uuid from public.geofences where uuid::text not like '00000000-0000-4000-8000-0000000aba%'
        union all select uuid::text from public.geofence_assignments where uuid::text not like '00000000-0000-4000-8000-0000000aba%'
        union all select uuid::text from public.automation_workflows where name like 'Yard%'
        union all select operation_uuid::text from public.geofence_activation_items)
    -- PHP asks for an activation's items in the order the table holds them, so the
    -- requests they make are listed by what they are.
    select json_build_object(
        'fences', (select json_agg(json_build_object('uuid', case when f.uuid::text like '00000000-0000-4000-8000-0000000aba%' then f.uuid::text else 'made' end,
            'name', f.name, 'geometry', f.geometry::text, 'revision', f.revision, 'created_by', f.created_by, 'updated_by', f.updated_by) order by f.name)
            from public.geofences f),
        'assignments', (select json_agg(json_build_object('fence', f.name, 'device', d.code, 'workflow', w.name, 'policy', a.policy::text,
            'desired', a.desired_geofence_revision, 'applied', a.applied_geofence_revision, 'status', a.status, 'diagnostic', a.diagnostic) order by f.name, d.code)
            from public.geofence_assignments a join public.geofences f on f.id = a.geofence_id join public.device_location_bindings b on b.id = a.device_location_binding_id
            join public.devices d on d.id = b.device_id join public.automation_workflows w on w.id = a.automation_workflow_id),
        'batches', (select json_agg(json_build_object('uuid', b.uuid, 'fence', f.name, 'revision', b.geofence_revision, 'request_hash', b.request_hash, 'status', b.status,
            'created_by', b.created_by, 'application', b.application_uuid) order by b.uuid)
            from public.geofence_activation_batches b join public.geofences f on f.id = b.geofence_id),
        'items', (select json_agg(json_build_object('id', i.id, 'batch', b.uuid, 'device', (select code from public.devices d where d.uuid = i.device_uuid),
            'assignment', i.geofence_assignment_id is not null, 'target', i.target, 'status', i.status, 'diagnostic', i.diagnostic) order by i.id)
            from public.geofence_activation_items i join public.geofence_activation_batches b on b.id = i.geofence_activation_batch_id),
        'workflows', (select json_agg(json_build_object('name', w.name, 'draft_revision', w.draft_revision,
            'workflow', regexp_replace(replace(w.workflow::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g'),
            'definition', w.definition::text, 'definition_hash', w.definition_hash, 'updated_by', w.updated_by, 'generation', w.deployment_generation,
            'status', w.deployment_status, 'pending', w.pending_operation_uuid is not null, 'desired', w.desired_deployment_uuid is not null,
            'applied', w.applied_deployment_uuid is not null, 'touched', w.updated_at > '2026-01-10') order by w.name)
            from public.automation_workflows w where w.name like 'Yard%' or w.name like 'Dock%'),
        'revisions', (select json_agg(json_build_object('workflow', w.name, 'revision', r.revision, 'by', r.created_by,
            'snapshot', regexp_replace(replace(r.snapshot::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g')) order by w.name, r.revision)
            from public.automation_workflow_revisions r join public.automation_workflows w on w.id = r.automation_workflow_id where w.name like 'Yard%'),
        'deployments', (select json_agg(json_build_object('workflow', w.name, 'generation', p.generation, 'draft_revision', p.draft_revision, 'target', p.target,
            'definition', p.definition::text, 'definition_hash', p.definition_hash, 'status', p.status, 'created_by', p.created_by,
            'item', exists (select 1 from public.geofence_activation_items i where i.operation_uuid = p.uuid)) order by w.name, p.generation)
            from public.automation_deployments p join public.automation_workflows w on w.id = p.automation_workflow_id where w.name like 'Yard%'),
        'outbox', (select json_agg(json_build_object('type', o.type, 'payload', (o.payload - 'operation_uuid' - 'rule_uuid'),
            'ours', o.payload->>'rule_uuid' in (select uuid from made), 'operation', o.payload->>'operation_uuid' in (select uuid from made))
            order by (o.payload - 'operation_uuid' - 'rule_uuid')::text)
            from public.device_outbox o where o.type = 'workflow.deploy.v1' and o.payload->>'rule_uuid' in (select uuid::text from public.automation_workflows where name like 'Yard%')),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000ab%' then l.subject_uuid::text
                when l.subject_uuid::text in (select uuid from made) then 'made' else 'other' end, 'causer', l.causer_id,
            'properties', (l.properties::jsonb - 'operation_uuid'), 'operation', coalesce(l.properties->>'operation_uuid' in (select uuid from made), l.properties->>'operation_uuid' like '00000000%'))
            order by l.event, (l.properties::jsonb - 'operation_uuid')::text)
            from public.activity_log l where l.event = 'geofence.saved_and_activated'
               or (l.event = 'workflow.deployment_requested' and l.subject_uuid::text in (select uuid::text from public.automation_workflows where name like 'Yard%')))
    )::text as effects
    SQL;
$examples['apps.geofences-effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $fenceEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($fenceEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$yardWorkflows = DB::table('automation_workflows')->where('name', 'like', 'Yard%')->orWhere('name', 'like', 'Dock%')->pluck('id');
DB::table('geofence_activation_items')->delete();
DB::table('geofence_activation_batches')->delete();
DB::table('geofence_assignments')->delete();
DB::table('geofences')->delete();
DB::table('device_location_bindings')->delete();
DB::table('activity_log')->whereIn('event', ['geofence.saved_and_activated'])->delete();
DB::table('activity_log')->where('event', 'workflow.deployment_requested')->whereIn('subject_uuid', DB::table('automation_workflows')->whereIn('id', $yardWorkflows)->select('uuid'))->delete();
DB::table('device_outbox')->where('type', 'workflow.deploy.v1')->whereIn(DB::raw("payload->>'rule_uuid'"), DB::table('automation_workflows')->whereIn('id', $yardWorkflows)->selectRaw('uuid::text'))->delete();
DB::table('automation_workflow_revisions')->whereIn('automation_workflow_id', $yardWorkflows)->delete();
DB::table('automation_deployments')->whereIn('automation_workflow_id', $yardWorkflows)->delete();
DB::table('automation_workflows')->whereIn('id', $yardWorkflows)->delete();
DB::table('personal_access_tokens')->whereBetween('id', [990020, 990022])->delete();
// The live telemetry stream an application reads (spec 030; spec 041 Part 11n): the
// runtime's frames relayed as they come, the first `open` only, and a `closed` frame
// with the reason and the last position when the stream ends; here the runtime's
// answer ends, so every stream that opens closes as `runtime_unavailable`, or ends at a
// `reset` with nothing after it. A session row is kept for each stream, open ones
// counted against the limits. Three applications: one over Pump 01 and Pump 02, one
// whose grant names no device, one that may stream but not read telemetry.
$streamSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
    begin
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab0c' || (array['7', '8', '9'])[n])::uuid, acme, (array['Live pumps', 'Live nothing', 'Live without reads'])[n],
              case n when 3 then '["telemetry:stream"]'::json else '["telemetry:read","telemetry:stream"]'::json end,
              case n when 1 then (select json_agg(uuid::text order by code) from public.devices where organization_id = acme and code in ('pump-01', 'pump-02')) else '[]'::json end,
              case n when 2 then '[]'::json end, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from generate_series(1, 3) as n;
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0c' || (array['7', '8', '9'])[n - 22])::uuid),
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'),
              '["telemetry:read","telemetry:stream"]', timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(23, 25) as n;
    end $$;
    SQL;
DB::unprepared($streamSetup);
$examples['apps.stream-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $streamSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$streamer = $browser();
$streamOf = static function (string $name, string $query, int $status, string $what, array $answers = [], int $token = 23, array $headers = ['Accept' => 'text/event-stream'])
    use ($streamer, $expect, $integration, $acme, $bearer): void {
    $streamer->runtimeAnswers = $answers;
    $expect($streamer->send('apps.stream.'.$name, 'GET', $integration($acme, 'telemetry/stream'.$query), null, [...$bearer($token), ...$headers]), $status, $what);
    $streamer->runtimeAnswers = [];
};
$frame = static fn (string $event, array $data, ?string $id = null): string => "event: {$event}\n".($id === null ? '' : "id: {$id}\n").'data: '.json_encode($data, JSON_UNESCAPED_SLASHES)."\n\n";
$pumps = [$fenceDevice('pump-01')->uuid, $fenceDevice('pump-02')->uuid];
$opened = static fn (string $position, int $devices): string => $GLOBALS['streamFrame']('open', ['schema_version' => 'telemetry-stream-open.v1', 'position' => $position,
    'devices' => $devices, 'opened_at' => '2026-11-07T09:41:58Z']);
$GLOBALS['streamFrame'] = $frame;
$reading = static fn (string $position, string $device): string => $GLOBALS['streamFrame']('reading', ['schema_version' => 'telemetry-stream.v1', 'position' => $position,
    'event_id' => '7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e'.str_pad($position, 2, '0', STR_PAD_LEFT), 'device_uuid' => $device,
    'configuration_uuid' => '8e7d6c5b-4a39-4281-9f0e-1d2c3b4a5968', 'generation' => 3, 'readings' => [['parameter_uuid' => '6d2e3f4a-5b6c-4d7e-8f9a-0b1c2d3e4f5a',
        'key' => 'vibration', 'data_type' => 'number', 'unit' => 'mm/s', 'value' => 1.8, 'quality' => 'good', 'observed_at' => '2026-11-07T09:41:57Z',
        'received_at' => '2026-11-07T09:41:58Z', 'historical' => false]]], $position);
$sse = static fn (string $body): array => ['status' => 200, 'body' => $body];
$streamOf('invalid', '?devices[]=pump-01&after=01', 422, 'devices that are no UUIDs, and a position this platform never issued');
$streamOf('invalid.comma', '?devices='.$pumps[0].',pump-02,'.$pumps[0], 422, 'devices named in one variable, one twice and one no UUID');
$streamOf('invalid.last-event-id', '', 422, 'a Last-Event-ID this platform never issued', [], 23, ['Accept' => 'text/event-stream', 'Last-Event-ID' => 'abc']);
$streamOf('not-acceptable', '', 406, 'a client that does not accept an event stream', [], 23, ['Accept' => 'application/json']);
$streamOf('outside', '?devices[]='.$fenceDevice('valve-05')->uuid, 404, 'a device outside the grant');
$streamOf('nothing', '', 404, 'a grant that names no device', [], 24);
$streamOf('lacks', '', 403, 'an application that may stream but not read telemetry', [], 25);
$streamOf('whole', '', 200, 'the whole grant: open, two readings, then the runtime goes', [$sse($opened('9031', 2).$reading('9032', $pumps[0]).": keepalive\n\n".$reading('9033', $pumps[1]))]);
$streamOf('resumed', '?devices='.$pumps[1], 200, 'one device resumed after a position, a second open dropped and a partial frame left out', [$sse($opened('9033', 1)
    .$reading('9034', $pumps[1]).$opened('9034', 1)."event: reading\nid: 9035\ndata: {")], 23, ['Accept' => 'text/event-stream', 'Last-Event-ID' => '9033']);
$streamOf('after', '?devices[]='.$pumps[0].'&after=9031', 200, 'resumed by the query, the runtime answering nothing', [$sse('')]);
$streamOf('reset', '?devices[]='.$pumps[0], 200, 'a position the runtime no longer keeps', [$sse($opened('9040', 1).$frame('reset', ['schema_version' => 'telemetry-stream-reset.v1', 'position' => '9040']))]);
$streamOf('fresh-empty', '?devices[]='.$pumps[0], 200, 'a fresh stream whose runtime answers nothing', [$sse('')]);
$streamOf('runtime-422', '', 422, 'a runtime that refuses the request', [['status' => 422, 'body' => '{"message":"too many devices"}']]);
$streamOf('runtime-down', '', 503, 'a runtime out of reach', [['refuse' => true]]);
// Two streams of the application still open: a third is refused.
$streamBusy = <<<'SQL'
    insert into public.integration_stream_sessions (integration_application_id, organization_id, opened_at, last_seen_at, device_count)
      select a.id, a.organization_id, clock_timestamp(), clock_timestamp(), 2 from public.integration_applications a, generate_series(1, 2)
      where a.uuid = '00000000-0000-4000-8000-0000000ab0c7';
    SQL;
DB::unprepared($streamBusy);
$examples['apps.stream-busy'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $streamBusy, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$streamOf('busy', '', 429, 'a third open stream of one application');
$streamEffects = <<<'SQL'
    select json_agg(json_build_object('application', a.name, 'devices', s.device_count, 'position', s.last_position, 'reason', s.close_reason,
        'closed', s.closed_at is not null, 'seen', s.last_seen_at >= s.opened_at) order by s.id)::text as effects
      from public.integration_stream_sessions s join public.integration_applications a on a.id = s.integration_application_id
      where a.uuid::text like '00000000-0000-4000-8000-0000000ab0c%'
    SQL;
$examples['apps.stream-effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $streamEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($streamEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::statement("delete from public.integration_stream_sessions where integration_application_id in (select id from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ab0c%')");
DB::table('personal_access_tokens')->whereBetween('id', [990023, 990025])->delete();
DB::statement("delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ab0c%'");
// Sixty a minute for each application: the sixty-first is refused, whoever's address.
$busy = $browser();
for ($i = 1; $i <= 60; $i++) {
    $expect($busy->send('apps.busy.'.$i, 'GET', $integration($acme, 'devices?per_page=1'), null, $bearer(11)), 200, 'busy read '.$i);
}
$expect($busy->send('apps.busy.61', 'GET', $integration($acme, 'devices?per_page=1'), null, $bearer(11)), 429, 'the sixty-first read in a minute');
$other = $browser();
$expect($other->send('apps.busy.elsewhere', 'GET', $integration($acme, 'devices?per_page=1'), null, $bearer(11)), 429, 'the same application from another address');
$expect($other->send('apps.busy.other', 'GET', $integration($acme, 'devices?per_page=1'), null, $bearer(12)), 200, "another application's token is counted apart");
$readerEffects = <<<'SQL'
    select json_build_object(
        'tokens', (select json_agg(json_build_object('id', t.id, 'used', t.last_used_at is not null) order by t.id) from public.personal_access_tokens t where t.id between 990001 and 990012)
    )::text as effects
    SQL;
$examples['apps.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $readerEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($readerEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
DB::table('personal_access_tokens')->whereBetween('id', [990001, 990019])->delete();
DB::statement("delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ab0e%'");
DB::statement("delete from public.parameter_placements where uuid::text like '00000000-0000-4000-8000-0000000ab4c%'");
DB::statement("delete from public.entity_placements where uuid::text like '00000000-0000-4000-8000-0000000ab4b%'");
DB::statement("delete from public.device_configurations where uuid = '00000000-0000-4000-8000-0000000ab4f1'");
DB::statement("delete from public.devices where uuid = '00000000-0000-4000-8000-0000000ab4d1'");
DB::statement("delete from public.automation_alert_devices where automation_alert_id in (select id from public.automation_alerts where uuid::text like '00000000-0000-4000-8000-0000000ab0a%')");
DB::statement("delete from public.automation_alerts where uuid::text like '00000000-0000-4000-8000-0000000ab0a%'");
DB::statement("delete from public.automation_deployments where uuid::text like '00000000-0000-4000-8000-0000000ab1d%'");
DB::statement("delete from public.automation_workflows where uuid::text like '00000000-0000-4000-8000-0000000ab1f%'");

/* ----------------------------------------------------- managing applications */

// An organization's managers make integration applications, change their grants, issue
// and revoke their tokens and make them partner applications (spec 030, ADR-033; spec
// 041 Part 11i). Each person's thirty a minute starts afresh where a test's browser
// does. All of it is undone afterwards.
$manageSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        viewer bigint := (select id from public.users where email = 'viewer@example.test');
        hall bigint := (select id from public.entities where path = 'PackagingHall' and organization_id = acme);
        annex bigint := (select id from public.entities where path = 'Annex' and organization_id = acme);
        pump1 text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = acme);
        pump2 text := (select uuid::text from public.devices where code = 'pump-02' and organization_id = acme);
        fan6 text := (select uuid::text from public.devices where code = 'fan-06' and organization_id = acme);
        till2 text := (select uuid::text from public.devices where code = 'till-02' and organization_id = harbour);
    begin
        -- A second manager, signed in as the admin is, so each keeps a thirty a minute of their own.
        insert into public.users (id, name, email, password, email_verified_at, created_at, updated_at)
          select 990031, 'Pat Partner', 'partners@example.test', password, email_verified_at, '2026-01-09 08:00:00', '2026-01-09 08:00:00' from public.users where id = admin;
        insert into public.organization_user (organization_id, user_id)
          select acme, id from public.users where email = 'partners@example.test';
        insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
          select r.role_id, r.model_type, (select id from public.users where email = 'partners@example.test'), acme
            from public.model_has_roles r where r.model_id = admin and r.organization_id = acme;
        insert into public.entity_types
          select (jsonb_populate_record(null::public.entity_types, to_jsonb(t) || jsonb_build_object('id', nextval('public.entity_types_id_seq'),
              'uuid', '00000000-0000-4000-8000-0000000ab8a1', 'key', 'area', 'name', 'Area', 'top_level', false))).*
            from public.entity_types t where t.key = 'site' and t.organization_id = acme;
        insert into public.entities
          select (jsonb_populate_record(null::public.entities, to_jsonb(e) || jsonb_build_object('id', nextval('public.entities_id_seq'), 'uuid', v.uuid,
              'entity_type_id', coalesce(v.type, e.entity_type_id), 'parent_id', v.parent, 'name', v.name, 'path_name', v.path_name, 'path', v.path,
              'depth', v.depth, 'archived_at', v.archived))).*
            from public.entities e, (values
                ('00000000-0000-4000-8000-0000000ab8b1', (select id from public.entity_types where uuid = '00000000-0000-4000-8000-0000000ab8a1'), hall, 'Line A', 'LineA', 'PackagingHall.LineA', 1, null::timestamptz),
                ('00000000-0000-4000-8000-0000000ab8b2', null::bigint, null::bigint, 'Old store', 'OldStore', 'OldStore', 0, '2026-01-01 00:00:00+00'::timestamptz)) as v(uuid, type, parent, name, path_name, path, depth, archived)
           where e.id = annex;
        insert into public.entity_closure (ancestor_id, descendant_id, depth)
          select hall, id, 1 from public.entities where uuid = '00000000-0000-4000-8000-0000000ab8b1'
          union all select id, id, 0 from public.entities where uuid::text like '00000000-0000-4000-8000-0000000ab8b%';
        insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab8c1', 'Hall scope', 'recorded', null, '["https:\/\/partner.example.com\/back"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00');
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revision, grant_revision, revoked_at, oauth_client_id, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab0f1', acme, 'Plant reader', '["devices:read","events:read","telemetry:read"]', json_build_array(pump2, pump1), null, 1, 1, null, null, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0f2', acme, 'Hall scope', '["devices:read","alerts:read"]', '[]',
                json_build_array((select uuid::text from public.entities where id = hall), '00000000-0000-4000-8000-0000000ab8b1'), 3, 2, null, '00000000-0000-4000-8000-0000000ab8c1', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0f3', acme, 'Retired', '["devices:read"]', json_build_array(fan6), null, 2, 1, '2026-01-08 00:00:00+00', null, '2026-01-07 08:00:00+00', '2026-01-08 00:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab0f4', harbour, 'Harbour reader', '["devices:read"]', json_build_array(till2), null, 1, 1, null, null, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.personal_access_tokens (id, tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
          select 990000 + n, 'App\Domain\Integrations\Models\IntegrationApplication',
              (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0f' || n - 19)::uuid),
              'application', encode(sha256(convert_to('recorded-token-' || n, 'UTF8')), 'hex'), '["devices:read"]', timestamp '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(20, 21) as n;
        insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, integration_application_id, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ab8d1', admin, acme, '00000000-0000-4000-8000-0000000ab8c1', 'operate', '2099-01-01 00:00:00+00',
                (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0f2'), '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ab8d2', viewer, acme, '00000000-0000-4000-8000-0000000ab8c1', 'operate', '2020-01-01 00:00:00+00',
                (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0f2'), '2019-12-01 08:00:00+00', '2019-12-01 08:00:00+00');
        insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values
            ('recorded-partner-access-token', admin, '00000000-0000-4000-8000-0000000ab8c1', null, '["operate"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00');
        insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at) values
            ('00000000-0000-4000-8000-0000000ab8e3', acme, 1, pump1::uuid, '00000000-0000-4000-8000-0000000ab8e4', 'command.status.v1', '{}', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.integration_webhooks (uuid, integration_application_id, url, secret, revision, grant_revision, enabled, cursor, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab8f' || n)::uuid, (select id from public.integration_applications where uuid = ('00000000-0000-4000-8000-0000000ab0f' || n)::uuid),
              'https://hooks.example.com/' || n, 'recorded', 1, 1, true, 1, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from generate_series(1, 2) as n;
        insert into public.integration_webhook_deliveries (uuid, integration_webhook_id, integration_event_id, webhook_revision, body, status, next_attempt_at, expires_at, delivered_at, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ab9d' || n)::uuid, (select id from public.integration_webhooks where uuid = ('00000000-0000-4000-8000-0000000ab8f' || n)::uuid),
              (select id from public.integration_events where uuid = '00000000-0000-4000-8000-0000000ab8e3'), 1, '{}', case when n = 1 then 'pending' else 'delivered' end,
              '2026-01-09 08:00:00+00', '2099-01-01 00:00:00+00', case when n = 2 then '2026-01-09 08:00:01+00'::timestamptz end, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from generate_series(1, 2) as n;
    end $$;
    SQL;
DB::unprepared($manageSetup);
$examples['apps.manage-setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $manageSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// Each person's count of `throttle:30,1` starts again here, as a test's browser does.
$freshCount = static function (User ...$people): void {
    foreach ($people as $person) {
        DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
    }
};
$appsPath = static fn (?string $application = null, string $more = ''): string => "/api/v1/organizations/{$acme->uuid}/applications".($application === null ? '' : '/'.$application).$more;
$plantReader = '00000000-0000-4000-8000-0000000ab0f1';
$hallScope = '00000000-0000-4000-8000-0000000ab0f2';
$acmeUuid = static fn (string $code): string => (string) Device::where('organization_id', $acme->getKey())->where('code', $code)->value('uuid');
$entityUuid = static fn (string $path): string => (string) DB::table('entities')->where('organization_id', $acme->getKey())->where('path', $path)->value('uuid');
// Partner applications on throughout, as a Go test's build has them from its start.
foreach (['IOT_PARTNER_CONNECTIONS_ENABLED' => 'true'] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$manager = $browser();
$expect($manager->signIn('apps.manage.login', $admin->email), 200, 'sign-in for the applications');
$freshCount($admin);
$manage = static function (string $name, string $method, string $path, ?array $body, int $status, string $what, array $marks = []) use (&$manager, $expect, &$examples): void {
    $expect($manager->send('apps.manage.'.$name, $method, $path, $body), $status, $what);
    foreach ($marks as $kind => $places) {
        $examples['apps.manage.'.$name][$kind] = $places;
    }
};
$manage('index', 'GET', $appsPath(), null, 200, "the organization's applications");
$manage('store.devices', 'POST', $appsPath(), ['name' => 'Line reader', 'abilities' => ['devices:read', 'telemetry:read'],
    'device_uuids' => [strtoupper($acmeUuid('pump-01')), $acmeUuid('fan-06')]], 201, 'an application granted two devices, one written in capitals', ['generated' => ['data.uuid']]);
$manage('store.scope', 'POST', $appsPath(), ['name' => 'Line scope', 'abilities' => ['alerts:read'], 'entity_uuids' => ['00000000-0000-4000-8000-0000000ab8b1', $entityUuid('PackagingHall')]],
    201, 'an application granted a scope that is not all sites', ['generated' => ['data.uuid']]);
$manage('store.sites', 'POST', $appsPath(), ['name' => 'Sites', 'abilities' => ['devices:read', 'locations:read'], 'site_uuids' => [$entityUuid('PackagingHall'), $entityUuid('Annex')]],
    201, 'an application granted sites', ['generated' => ['data.uuid']]);
$manage('store.invalid.empty', 'POST', $appsPath(), [], 422, 'an application with nothing');
$manage('store.invalid.fields', 'POST', $appsPath(), ['name' => str_repeat('n', 256), 'abilities' => ['devices:read', 'devices:read', 'telemetry:write'], 'device_uuids' => ['pump-01', 7],
    'entity_uuids' => 'hall', 'site_uuids' => array_map(static fn (int $n): string => sprintf('00000000-0000-4000-8000-%012d', $n), range(1, 51))], 422, 'every field wrong');
$manage('store.invalid.both', 'POST', $appsPath(), ['name' => 'Both', 'abilities' => ['devices:read'], 'device_uuids' => [$acmeUuid('pump-01')], 'entity_uuids' => [$entityUuid('Annex')]], 422, 'devices and a scope');
$manage('store.invalid.neither', 'POST', $appsPath(), ['name' => 'Neither', 'abilities' => ['devices:read'], 'device_uuids' => []], 422, 'neither devices nor a scope');
$manage('store.invalid.entities-and-sites', 'POST', $appsPath(), ['name' => 'Two scopes', 'abilities' => ['devices:read'], 'entity_uuids' => [$entityUuid('Annex')], 'site_uuids' => [$entityUuid('Annex')]], 422, 'entities and sites');
$manage('store.invalid.foreign-device', 'POST', $appsPath(), ['name' => 'Foreign', 'abilities' => ['devices:read'],
    'device_uuids' => [(string) Device::where('organization_id', $harbour->getKey())->where('code', 'till-02')->value('uuid')]], 422, "another organization's device");
$manage('store.invalid.device-twice', 'POST', $appsPath(), ['name' => 'Twice', 'abilities' => ['devices:read'], 'device_uuids' => [$acmeUuid('pump-01'), strtoupper($acmeUuid('pump-01'))]], 422, 'a device twice in two cases');
$manage('store.invalid.archived', 'POST', $appsPath(), ['name' => 'Archived', 'abilities' => ['devices:read'], 'entity_uuids' => ['00000000-0000-4000-8000-0000000ab8b2']], 422, 'an archived entity');
$manage('store.invalid.not-a-site', 'POST', $appsPath(), ['name' => 'Not a site', 'abilities' => ['devices:read'], 'site_uuids' => ['00000000-0000-4000-8000-0000000ab8b1']], 422, 'an entity that is no site');
$manageFill = <<<'SQL'
    insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
      select ('00000000-0000-4000-8000-00000000c' || lpad(n::text, 3, '0'))::uuid, (select id from public.organizations where slug = 'acme-manufacturing'),
          'Filler ' || n, '["devices:read"]', '[]', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
        from generate_series(1, 50 - (select count(*) from public.integration_applications where organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))) as n
    SQL;
DB::statement($manageFill);
$examples['apps.manage-fill'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $manageFill, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$manage('store.limit', 'POST', $appsPath(), ['name' => 'One too many', 'abilities' => ['devices:read'], 'device_uuids' => [$acmeUuid('pump-01')]], 422, 'the fifty-first application');
$manageEmpty = "delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-00000000c%'";
DB::statement($manageEmpty);
$examples['apps.manage-empty'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $manageEmpty, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$plantGrant = ['name' => 'Plant reader', 'abilities' => ['devices:read', 'events:read'], 'device_uuids' => [$acmeUuid('pump-01')]];
$manage('update', 'PUT', $appsPath($plantReader), [...$plantGrant, 'revision' => 1], 200, "an application's grant changed");
$manage('update.stale', 'PUT', $appsPath($plantReader), [...$plantGrant, 'revision' => 1], 409, 'a grant changed from a revision before');
$manage('update.revoked', 'PUT', $appsPath('00000000-0000-4000-8000-0000000ab0f3'), [...$plantGrant, 'revision' => 2], 409, 'a revoked application');
$manage('update.elsewhere', 'PUT', $appsPath('00000000-0000-4000-8000-0000000ab0f4'), [...$plantGrant, 'revision' => 1], 404, "another organization's application");
$manage('update.unknown', 'PUT', $appsPath(NO_SUCH), [...$plantGrant, 'revision' => 1], 404, 'an application that is not there');
$manage('update.no-revision', 'PUT', $appsPath($plantReader), $plantGrant, 422, 'a grant without its revision');
$manage('rotate', 'POST', $appsPath($plantReader, '/token'), ['revision' => 2, 'abilities' => ['devices:read'], 'expires_in_days' => 30], 201, 'a token issued',
    ['moments' => ['data.expires_at', 'data.application.credential.expires_at'], 'patterned' => ['data.token' => '^[0-9]+\|iot_app_[A-Za-z0-9]{64}$']]);
$manage('rotate.exceeds', 'POST', $appsPath($plantReader, '/token'), ['revision' => 3, 'abilities' => ['telemetry:read'], 'expires_in_days' => 1], 422, 'a token with more than the grant');
$manage('rotate.invalid', 'POST', $appsPath($plantReader, '/token'), ['revision' => 'three', 'abilities' => ['devices:read', 'fly'], 'expires_in_days' => 91], 422, 'a token asked for wrongly');
$manage('revoke', 'POST', $appsPath($hallScope, '/revoke'), ['revision' => 3], 200, 'an application revoked, with its partner client', ['moments' => ['data.revoked_at']]);
$manage('revoke.again', 'POST', $appsPath($hallScope, '/revoke'), ['revision' => 4], 409, 'an application revoked twice');
$manage('index.after', 'GET', $appsPath(), null, 200, 'the applications afterwards', ['moments' => ['data.1.revoked_at', 'data.0.credential.expires_at'], 'generated' => ['data.3.uuid', 'data.4.uuid', 'data.5.uuid']]);
$onlooker = $browser();
$expect($onlooker->signIn('apps.manage.viewer.login', $viewer->email), 200, 'sign-in for a viewer');
$freshCount($viewer);
$expect($onlooker->send('apps.manage.viewer.index', 'GET', $appsPath()), 403, 'the applications for someone who may not manage devices');
$partnerManager = User::where('email', 'partners@example.test')->firstOrFail();
$manager = $browser();
$expect($manager->signIn('apps.manage.partner.login', $partnerManager->email), 200, 'sign-in for the partner applications');
$returns = ['https://partner.example.com/back', 'http://localhost:3000/callback'];
$manage('partner-client', 'POST', $appsPath($plantReader, '/partner-client'), ['revision' => 3, 'redirect_uris' => $returns], 201, 'a partner client made',
    ['generated' => ['data.client_id'], 'patterned' => ['data.client_secret' => '^[A-Za-z0-9]{40}$']]);
$manage('partner-client.again', 'POST', $appsPath($plantReader, '/partner-client'), ['revision' => 4, 'redirect_uris' => ['http://[::1]:8080/back']], 201, 'a partner client made again',
    ['generated' => ['data.client_id'], 'patterned' => ['data.client_secret' => '^[A-Za-z0-9]{40}$']]);
$manage('partner-client.invalid', 'POST', $appsPath($plantReader, '/partner-client'), ['revision' => 6, 'redirect_uris' => ['http://partner.example.com/back', 'https://partner.example.com/#top',
    'ftp://partner.example.com', 'not an address', 'https://partner.example.com/a', 'https://partner.example.com/a', 7]], 422, 'return addresses that will not do');
$manage('partner-client.index', 'GET', $appsPath(), null, 200, 'the applications with a partner client', ['moments' => ['data.1.revoked_at', 'data.0.credential.expires_at'], 'generated' => ['data.0.partner.client_id', 'data.3.uuid', 'data.4.uuid', 'data.5.uuid']]);
$manage('partner-client.remove', 'DELETE', $appsPath($plantReader, '/partner-client'), ['revision' => 6], 200, 'a partner client removed');
$manage('partner-client.remove.stale', 'DELETE', $appsPath($plantReader, '/partner-client'), ['revision' => 6], 409, 'a partner client removed from a revision before');
$manage('partner-client.remove.none', 'DELETE', $appsPath($plantReader, '/partner-client'), ['revision' => 7], 200, 'no partner client to remove');
$manage('partner-client.revoked', 'POST', $appsPath($hallScope, '/partner-client'), ['revision' => 4, 'redirect_uris' => $returns], 409, 'a partner client for a revoked application');
foreach (['IOT_PARTNER_CONNECTIONS_ENABLED' => 'false'] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$manageEffects = <<<'SQL'
    with apps as (select * from public.integration_applications
        where organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))
    select json_build_object(
        'applications', (select json_agg(json_build_object('name', a.name, 'abilities', a.abilities, 'device_uuids', a.device_uuids, 'entity_uuids', a.entity_uuids,
            'revision', a.revision, 'grant_revision', a.grant_revision, 'revoked', a.revoked_at is not null, 'client', c.name, 'client_revoked', c.revoked) order by a.name)
            from apps a left join public.oauth_clients c on c.id = a.oauth_client_id),
        'tokens', (select json_agg(json_build_object('application', a.name, 'id', t.id < 990000, 'name', t.name, 'abilities', t.abilities,
            'days', round(extract(epoch from t.expires_at - t.created_at) / 86400)) order by a.name, t.id)
            from public.personal_access_tokens t join apps a on a.id = t.tokenable_id and t.tokenable_type = 'App\Domain\Integrations\Models\IntegrationApplication'),
        'clients', (select json_agg(json_build_object('name', c.name, 'revoked', c.revoked, 'redirect_uris', c.redirect_uris, 'grant_types', c.grant_types,
            'provider', c.provider, 'secret', left(c.secret, 4), 'secret_length', length(c.secret), 'owner', c.owner_id) order by c.name, c.redirect_uris, c.revoked)
            from public.oauth_clients c where c.name in (select name from apps)),
        'connections', (select json_agg(json_build_object('uuid', c.uuid, 'revoked', c.revoked_at is not null, 'reason', c.revoked_reason,
            'by', (select email from public.users u where u.id = c.revoked_by_user_id)) order by c.uuid) from public.agent_connections c where c.uuid::text like '00000000-0000-4000-8000-0000000ab8d%'),
        'access_tokens', (select json_agg(json_build_object('id', t.id, 'revoked', t.revoked)) from public.oauth_access_tokens t where t.id = 'recorded-partner-access-token'),
        'webhooks', (select json_agg(json_build_object('uuid', w.uuid, 'enabled', w.enabled, 'diagnostic', w.diagnostic) order by w.uuid) from public.integration_webhooks w where w.uuid::text like '00000000-0000-4000-8000-0000000ab8f%'),
        'deliveries', (select json_agg(json_build_object('uuid', d.uuid, 'status', d.status, 'diagnostic', d.diagnostic) order by d.uuid) from public.integration_webhook_deliveries d where d.uuid::text like '00000000-0000-4000-8000-0000000ab9d%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000ab0f%' then l.subject_uuid::text else 'made' end,
            'causer', (select email from public.users u where u.id = l.causer_id), 'causer_type', l.causer_type, 'organization', l.organization_id is not null,
            'properties', l.properties - 'expires_at', 'expires', jsonb_exists(l.properties, 'expires_at')) order by l.id)
            from public.activity_log l where l.event like 'application.%')
    )::text as effects
    SQL;
$examples['apps.manage-effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $manageEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($manageEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// Where the platform has no partner applications, from a browser of its own (a Go test's
// build has the switch from its start).
$freshCount($admin);
$withoutPartners = $browser();
$expect($withoutPartners->signIn('apps.manage.off.login', $admin->email), 200, 'sign-in without partner applications');
$expect($withoutPartners->send('apps.manage.partner-client.off', 'POST', $appsPath($plantReader, '/partner-client'), ['revision' => 3, 'redirect_uris' => ['https://partner.example.com/back']]),
    404, 'a partner client where the platform has none');
$freshCount($admin, $viewer);
DB::statement("delete from public.activity_log where event like 'application.%'");
DB::statement("delete from public.integration_webhook_deliveries where uuid::text like '00000000-0000-4000-8000-0000000ab9d%'");
DB::statement("delete from public.integration_webhooks where uuid::text like '00000000-0000-4000-8000-0000000ab8f%'");
DB::statement("delete from public.integration_events where uuid = '00000000-0000-4000-8000-0000000ab8e3'");
DB::statement("delete from public.oauth_access_tokens where id = 'recorded-partner-access-token'");
DB::statement("delete from public.agent_connections where uuid::text like '00000000-0000-4000-8000-0000000ab8d%'");
$manageApps = DB::table('integration_applications')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000ab0f%'")
    ->orWhere(fn ($query) => $query->where('organization_id', $acme->getKey())->whereIn('name', ['Line reader', 'Line scope', 'Sites']))->get(['id', 'oauth_client_id']);
DB::table('personal_access_tokens')->where('tokenable_type', 'App\\Domain\\Integrations\\Models\\IntegrationApplication')->whereIn('tokenable_id', $manageApps->pluck('id'))->delete();
$manageClients = $manageApps->pluck('oauth_client_id')->filter();
DB::statement("delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ab0f%' or (organization_id = ? and name in ('Line reader', 'Line scope', 'Sites'))", [$acme->getKey()]);
DB::table('oauth_clients')->where('id', '00000000-0000-4000-8000-0000000ab8c1')->orWhereIn('name', ['Plant reader'])->orWhereIn('id', $manageClients)->delete();
DB::statement("delete from public.entity_closure where descendant_id in (select id from public.entities where uuid::text like '00000000-0000-4000-8000-0000000ab8b%')");
DB::statement("delete from public.model_has_roles where model_id = ? and model_type = ?", [$partnerManager->getKey(), $partnerManager->getMorphClass()]);
DB::statement('delete from public.organization_user where user_id = ?', [$partnerManager->getKey()]);
DB::statement('delete from public.sessions where user_id = ?', [$partnerManager->getKey()]);
$partnerManager->delete();
DB::statement("delete from public.entities where uuid::text like '00000000-0000-4000-8000-0000000ab8b%'");
DB::statement("delete from public.entity_types where uuid = '00000000-0000-4000-8000-0000000ab8a1'");

/* ------------------------------------------- a partner application acting for a person */

// A partner application acting for the person who connected it (ADR-033, spec 041 Part
// 11d): Passport's check of the person's token, the connection's (level, expiry, revoked,
// its application, the organization, both switches, membership, 120 a minute), then
// sending a command, reading one and acknowledging an alert as that person, within the
// application's grant. The tokens are signed with a key pair made here; its public half
// is kept with the examples. Undone afterwards.
$partnerTables = ['oauth_clients', 'integration_applications', 'agent_connections', 'oauth_access_tokens', 'oauth_refresh_tokens',
    'automation_alerts', 'automation_alert_devices', 'device_commands', 'device_inbox', 'device_outbox', 'activity_log', 'integration_streams', 'integration_events', 'notifications'];
$app = $boot();
DB::statement('create schema if not exists recorded_before');
foreach ($partnerTables as $table) {
    DB::statement("create table recorded_before.{$table} as table public.{$table}");
}
$partnerKey = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($partnerKey, $partnerPrivate);
$partnerPublic = openssl_pkey_get_details($partnerKey)['key'];
$partners = static function (string $on) use ($partnerPrivate, $partnerPublic): void {
    foreach (['IOT_PARTNER_CONNECTIONS_ENABLED' => $on, 'PASSPORT_PRIVATE_KEY' => $partnerPrivate, 'PASSPORT_PUBLIC_KEY' => $partnerPublic] as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$partners('true');
$examples['partners.key'] = ['request' => ['method' => 'KEY', 'path' => '', 'body' => $partnerPublic, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$acmePartners = (bool) $acme->fresh()->partner_connections_enabled;

$partnerSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        nora bigint := (select id from public.users where email = 'nobody@example.test');
        busy bigint := (select id from public.users where email = 'twostep@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        pump2 bigint := (select id from public.devices where code = 'pump-02' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        device bigint := nextval('public.devices_id_seq');
        configuration bigint := nextval('public.device_configurations_id_seq');
        workflow bigint;
        deployment bigint;
        other_workflow bigint;
        other_deployment bigint;
        profile text := '{"parameters":['
            '{"uuid":"00000000-0000-4000-8000-0000000ad401","key":"setpoint","label":"Setpoint","data_type":"number","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000ad402","key":"enabled","label":"Enabled","data_type":"boolean","accepts_command":true,"reports_state":true}]}';
        mappings jsonb := '[{"parameter_uuid":"00000000-0000-4000-8000-0000000ad401","command_metric":"setpoint/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000ad402","command_metric":"enabled/set"}]';
    begin
        update public.organizations set partner_connections_enabled = true where id = acme;

        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', device, 'uuid', '00000000-0000-4000-8000-0000000ad1d1', 'code', 'cmd-41',
            'name', 'Command 41', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f1', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f1',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f1')) made;
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (configuration, '00000000-0000-4000-8000-0000000ad1f1', device, artifact, 1, repeat('a', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00');

        -- Clients: 1 the partner's, 2 revoked, 3 to 7 each with one connection that fails.
        insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ad1c' || n)::uuid, 'Partner client ' || n, null, null, '["https://partner.example.test/callback"]',
              '["authorization_code","refresh_token"]', n = 2, '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(1, 7) as n;
        -- Applications: 1 the partner's, granted the commanded device and pump 1; 2 revoked.
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revoked_at, oauth_client_id, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ad1e1', acme, 'Partner line', '["devices:read","alerts:read"]', json_build_array('00000000-0000-4000-8000-0000000ad1d1', pump.uuid), null, null,
                '00000000-0000-4000-8000-0000000ad1c1', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000ad1e2', acme, 'Partner retired', '["devices:read","alerts:read"]', json_build_array('00000000-0000-4000-8000-0000000ad1d1'), null,
                '2026-01-09 09:00:00+00', '00000000-0000-4000-8000-0000000ad1c6', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        -- Connections: Asha, Vik, Nora (no member of Acme) and a busy person on client 1;
        -- Asha on 3 only reading, on 4 expired, on 5 revoked, on 6 through the retired
        -- application, on 7 through an application of another client.
        insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, last_used_at, expires_at, revoked_at, revoked_reason, integration_application_id, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ad1a' || n)::uuid, (array[asha, vik, nora, busy, asha, asha, asha, asha, asha])[n], acme,
              ('00000000-0000-4000-8000-0000000ad1c' || (array[1, 1, 1, 1, 3, 4, 5, 6, 7])[n])::uuid,
              case when n = 5 then 'read' else 'operate' end,
              case when n = 2 then timestamp '2099-01-01 00:00:00' end,
              case when n = 6 then timestamp '2026-01-01 00:00:00' else timestamp '2099-01-01 00:00:00' end,
              case when n = 7 then timestamp '2026-01-09 09:00:00' end,
              case when n = 7 then 'person' end,
              case when n = 5 then null else (select id from public.integration_applications where uuid = (case when n = 8 then '00000000-0000-4000-8000-0000000ad1e2' else '00000000-0000-4000-8000-0000000ad1e1' end)::uuid) end,
              '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from generate_series(1, 9) as n;

        -- A command waiting on the commanded device, and one on pump 2, outside the grant.
        insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, outstanding_key, created_by, confirmed_at, expires_at, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ad1b1', device, configuration, '00000000-0000-4000-8000-0000000ad402', '00000000-0000-4000-8000-0000000ad301', 'true', 'observed', null, asha,
                '2026-01-10 09:00:00+00', '2026-01-10 09:01:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:30+00'),
            ('00000000-0000-4000-8000-0000000ad1b2', pump2, configuration,
                '00000000-0000-4000-8000-0000000ad402', '00000000-0000-4000-8000-0000000ad302', 'true', 'observed', null, asha,
                '2026-01-10 09:00:00+00', '2026-01-10 09:01:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:30+00');

        -- Alerts: 1 of the commanded device, 2 of pump 2's automation, 3 a connectivity alert.
        insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash)
            values ('00000000-0000-4000-8000-0000000ad2f1', acme, 'Partner watch', '{}', '{}', 'recorded') returning id into workflow;
        insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, created_at, definition)
            values ('00000000-0000-4000-8000-0000000ad2d1', workflow, 1, 1, 'runtime', 'applied', '2026-01-10 08:00:00+00',
                json_build_object('binding', json_build_object('device_uuid', '00000000-0000-4000-8000-0000000ad1d1'))) returning id into deployment;
        insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash)
            values ('00000000-0000-4000-8000-0000000ad2f2', acme, 'Pump 2 watch', '{}', '{}', 'recorded') returning id into other_workflow;
        insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, status, created_at, definition)
            values ('00000000-0000-4000-8000-0000000ad2d2', other_workflow, 1, 1, 'runtime', 'applied', '2026-01-10 08:00:00+00',
                json_build_object('binding', json_build_object('device_uuid', (select uuid from public.devices where id = pump2)))) returning id into other_deployment;
        insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, kind, severity, activated_at, created_at, updated_at, subject_device_id)
          select ('00000000-0000-4000-8000-0000000ad2a' || n)::uuid, acme, case n when 1 then workflow when 2 then other_workflow end, case n when 1 then deployment when 2 then other_deployment end, n, case when n = 3 then 'device_offline' else 'workflow' end, 'warning',
              '2026-01-10 08:00:00+00'::timestamptz + n * interval '1 minute', '2026-01-10 08:00:00+00', '2026-01-10 08:00:00+00', case when n = 3 then device end
            from generate_series(1, 3) as n;
        insert into public.automation_alert_devices (automation_alert_id, device_id)
          select a.id, d from public.automation_alerts a, unnest(case a.uuid::text
              when '00000000-0000-4000-8000-0000000ad2a1' then array[device]
              when '00000000-0000-4000-8000-0000000ad2a2' then array[device, pump2]
              else array[]::bigint[] end) as d
           where a.uuid::text like '00000000-0000-4000-8000-0000000ad2a%';
    end $$;
    SQL;
DB::unprepared($partnerSetup);
$examples['partners.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $partnerSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// The person's tokens, as Passport signs them. Each has a row of its own unless noted.
$partnerTokens = [];
$partnerSign = static function (int $n, string $email, int $client, string $expires) use ($partnerPrivate): array {
    $user = (string) User::query()->where('email', $email)->value('id');
    $id = str_pad('partner'.$n, 80, '0', STR_PAD_LEFT);
    $token = new \Laravel\Passport\Bridge\AccessToken($user, [], new \Laravel\Passport\Bridge\Client('00000000-0000-4000-8000-0000000ad1c'.$client));
    $token->setIdentifier($id);
    $token->setExpiryDateTime(new DateTimeImmutable($expires));
    $token->setPrivateKey(new \League\OAuth2\Server\CryptKey($partnerPrivate, null, false));

    return [$id, (int) $user, $token->toString()];
};
foreach ([
    1 => ['admin@example.test', 1, ''], 2 => ['viewer@example.test', 1, ''], 3 => ['nobody@example.test', 1, ''], 4 => ['admin@example.test', 2, ''],
    5 => ['admin@example.test', 3, ''], 6 => ['admin@example.test', 4, ''], 7 => ['admin@example.test', 5, ''], 8 => ['admin@example.test', 6, ''],
    9 => ['admin@example.test', 7, ''], 10 => ['admin@example.test', 1, 'revoked'], 11 => ['admin@example.test', 1, 'expired'],
    12 => ['admin@example.test', 1, 'no row'], 13 => ['twostep@example.test', 1, ''],
] as $n => [$email, $client, $how]) {
    [$id, $user, $jwt] = $partnerSign($n, $email, $client, $how === 'expired' ? '2026-01-01 00:00:00' : '2099-01-01 00:00:00');
    $partnerTokens[$n] = $jwt;
    if ($how !== 'no row') {
        DB::table('oauth_access_tokens')->insert(['id' => $id, 'user_id' => $user, 'client_id' => '00000000-0000-4000-8000-0000000ad1c'.$client, 'name' => null,
            'scopes' => '[]', 'revoked' => $how === 'revoked', 'created_at' => '2026-01-09 08:00:00', 'updated_at' => '2026-01-09 08:00:00', 'expires_at' => '2099-01-01 00:00:00']);
    }
}
$partnerRows = 'insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values '.implode(', ', array_map(
    static fn (object $row): string => sprintf("('%s', (select id from public.users where email = '%s'), '%s', null, '[]', %s, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00')",
        trim($row->id), User::query()->whereKey($row->user_id)->value('email'), $row->client_id, $row->revoked ? 'true' : 'false'),
    DB::table('oauth_access_tokens')->where('client_id', 'like', '00000000-0000-4000-8000-0000000ad1c%')->orderBy('id')->get()->all()));
$examples['partners.tokens'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $partnerRows, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$partnerOrder = [];
$partner = $browser();
$partner->address = '198.51.100.141';
$as = static fn (int $n): array => ['Authorization' => 'Bearer '.$partnerTokens[$n]];
$ask = static function (string $name, string $method, string $path, ?array $body, array $headers, int $status, array $moments = [], array $generated = [], ?object $session = null)
    use (&$examples, &$partnerOrder, $expect, $partner, $runtimeSays): void {
    $session ??= $partner;
    $session->runtime = $runtimeSays(['ok' => true]);
    $expect($session->send('partners.'.$name, $method, $path, $body, $headers), $status, 'partners.'.$name);
    if ($moments !== []) {
        $examples['partners.'.$name]['moments'] = $moments;
    }
    if ($generated !== []) {
        $examples['partners.'.$name]['generated'] = $generated;
    }
    $partnerOrder[] = 'partners.'.$name;
};
$step = static function (string $name, string $sql) use (&$examples, &$partnerOrder): void {
    DB::unprepared($sql);
    $examples['partners.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $partnerOrder[] = 'partners.'.$name;
};
$waiting = $integration($acme, 'commands/00000000-0000-4000-8000-0000000ad1b1');
$send = $integration($acme, 'devices/00000000-0000-4000-8000-0000000ad1d1/commands/send');
$setpoint = '00000000-0000-4000-8000-0000000ad401';
$tampered = $partnerTokens[1];
$tampered[strlen($tampered) - 2] = $tampered[strlen($tampered) - 2] === 'A' ? 'B' : 'A';

// Nothing earlier sections counted carries into this one: the route's limit counts a
// person, whom they may have counted too.
DB::table('cache')->delete();
// With the deployment's switch off, nothing acts for a person. Answered by a build of
// its own, so what it counted is forgotten again.
$partners('false');
$ask('deployment-off', 'GET', $waiting, null, $as(13), 404);
$ask('read.deployment-off', 'GET', $integration($acme, 'devices/00000000-0000-4000-8000-0000000ad1d1'), null, $as(13), 404);
$partners('true');
DB::table('cache')->delete();

// Passport's check, then the connection's.
$ask('no-token', 'GET', $waiting, null, [], 401);
$ask('application-token', 'GET', $waiting, null, ['Authorization' => 'Bearer 990001|recorded-token-1'], 401);
$ask('not-a-token', 'GET', $waiting, null, ['Authorization' => 'Bearer a.b.c'], 401);
$ask('tampered', 'GET', $waiting, null, ['Authorization' => 'Bearer '.$tampered], 401);
foreach ([4 => 'client-revoked', 10 => 'token-revoked', 11 => 'token-expired', 12 => 'token-unknown'] as $n => $case) {
    $ask($case, 'GET', $waiting, null, $as($n), 401);
}
$ask('no-organization', 'GET', '/api/integration/v1/organizations/00000000-0000-4000-8000-0000000ad0ff/commands/00000000-0000-4000-8000-0000000ad1b1', null, $as(1), 404);
$ask('no-organization.no-token', 'GET', '/api/integration/v1/organizations/00000000-0000-4000-8000-0000000ad0ff/commands/00000000-0000-4000-8000-0000000ad1b1', null, [], 401);
foreach ([5 => 'only-reading', 6 => 'connection-expired', 7 => 'connection-revoked', 8 => 'application-revoked', 9 => 'application-elsewhere'] as $n => $case) {
    $ask($case, 'GET', $waiting, null, $as($n), 401);
}
$ask('elsewhere', 'GET', $integration($harbour, 'commands/00000000-0000-4000-8000-0000000ad1b1'), null, $as(1), 404);
$ask('not-a-member', 'GET', $waiting, null, $as(3), 403);
$step('switch-off', "update public.organizations set partner_connections_enabled = false where slug = 'acme-manufacturing'");
$ask('switched-off', 'GET', $waiting, null, $as(1), 403);
$step('switch-on', "update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing'");

// Reading a command.
$ask('show', 'GET', $waiting, null, $as(1), 200);
$ask('show.viewer', 'GET', $waiting, null, $as(2), 200);
$ask('show.outside', 'GET', $integration($acme, 'commands/00000000-0000-4000-8000-0000000ad1b2'), null, $as(1), 404);
$ask('show.unknown', 'GET', $integration($acme, 'commands/'.NO_SUCH), null, $as(1), 404);
$ask('show.not-a-uuid', 'GET', $integration($acme, 'commands/nope'), null, $as(1), 404);

// Sending one.
$ask('send.viewer', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 20], $as(2), 403);
$ask('send.outside', 'POST', $integration($acme, 'devices/'.Device::where('organization_id', $acme->getKey())->where('code', 'pump-02')->value('uuid').'/commands/send'), ['parameter_uuid' => $setpoint, 'value' => 20], $as(1), 404);
$ask('send.empty', 'POST', $send, [], $as(1), 422);
$ask('send.types', 'POST', $send, ['parameter_uuid' => 'first', 'idempotency_key' => 'x', 'configuration_uuid' => 7, 'override' => 'one_hour'], $as(1), 422);
$ask('send.unknown-configuration', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 20, 'configuration_uuid' => NO_SUCH], $as(1), 409);
$ask('send.unknown-parameter', 'POST', $send, ['parameter_uuid' => NO_SUCH, 'value' => 20], $as(1), 422);
$ask('send.override-for-plain', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 20, 'override' => ['duration' => 'one_hour']], $as(1), 422);
$partner->runtime = $runtimeSays(['message' => 'The device is not connected.'], 422);
$expect($partner->send('partners.send.runtime-422', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 20], $as(1)), 422, 'a command the runtime refuses');
$partnerOrder[] = 'partners.send.runtime-422';
$sent = ['data.created_at', 'data.confirmed_at', 'data.expires_at'];
$ask('send', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 21.5, 'idempotency_key' => '00000000-0000-4000-8000-0000000ad303'], $as(1), 201, $sent, ['data.uuid']);
$ask('send.again', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 21.5, 'idempotency_key' => '00000000-0000-4000-8000-0000000ad303'], $as(1), 201, $sent, ['data.uuid']);
$ask('send.held', 'POST', $send, ['parameter_uuid' => $setpoint, 'value' => 22], $as(1), 409);
$ask('send.no-key', 'POST', $send, ['parameter_uuid' => '00000000-0000-4000-8000-0000000ad402', 'value' => false, 'configuration_uuid' => '00000000-0000-4000-8000-0000000ad1f1'], $as(1), 201, $sent, ['data.uuid']);
// Without a key the platform makes one, and asks the runtime with it.
foreach (['partners.send.override-for-plain', 'partners.send.runtime-422', 'partners.send.no-key'] as $keyless) {
    if (isset($examples[$keyless]['runtime'])) {
        $examples[$keyless]['runtime']['request']['generated'] = ['idempotency_key'];
    }
    // Only the check before a command is made sends its key; the one that confirms it does not.
    if (isset($examples[$keyless]['runtimes'])) {
        $examples[$keyless]['runtimes'][0]['request']['generated'] = ['idempotency_key'];
    }
}
$made = (string) DB::table('device_commands')->where('idempotency_key', '00000000-0000-4000-8000-0000000ad303')->value('uuid');
$examples['partners.send']['made'] = $made;
$ask('show.sent', 'GET', $integration($acme, 'commands/'.$made), null, $as(1), 200, $sent, ['data.uuid']);

// Acknowledging an alert.
$ack = static fn (string $n): string => $integration($acme, "alerts/00000000-0000-4000-8000-0000000ad2a{$n}/acknowledge");
$ask('acknowledge.viewer', 'POST', $ack('1'), null, $as(2), 403);
$ask('acknowledge.outside', 'POST', $ack('2'), null, $as(1), 404);
$ask('acknowledge.connectivity', 'POST', $ack('3'), null, $as(1), 404);
$ask('acknowledge.unknown', 'POST', $ack('f'), null, $as(1), 404);
$ask('acknowledge', 'POST', $ack('1'), null, $as(1), 200, ['data.acknowledged_at']);
$ask('acknowledge.again', 'POST', $ack('1'), null, $as(1), 200, ['data.acknowledged_at']);

// Reading a device with a person's token: the application's grant and abilities, and
// what the person could command on it now. Two devices collected from a building's
// server join the grant, one whose connection writes and one whose does not.
putenv('IOT_BUILDING_WRITES_ENABLED=true');
$_ENV['IOT_BUILDING_WRITES_ENABLED'] = $_SERVER['IOT_BUILDING_WRITES_ENABLED'] = 'true';
$acmeBuildingWrites = (bool) $acme->fresh()->building_writes_enabled;
$step('read-setup', <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        open_device bigint := nextval('public.devices_id_seq');
        shut_device bigint := nextval('public.devices_id_seq');
        open_connection bigint := nextval('public.adapter_connections_id_seq');
        shut_connection bigint := nextval('public.adapter_connections_id_seq');
        open_adapter bigint := nextval('public.device_adapters_id_seq');
        shut_adapter bigint := nextval('public.device_adapters_id_seq');
        open_unit bigint := nextval('public.device_adapter_candidates_id_seq');
        shut_unit bigint := nextval('public.device_adapter_candidates_id_seq');
        -- A mode with states, the state it reads back, a damper with limits, a fan the map
        -- does not mark as a command and a reading that takes none.
        profile text := '{"parameters":['
            '{"uuid":"00000000-0000-4000-8000-0000000ad501","key":"mode","label":"Mode","data_type":"integer","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000ad502","key":"mode_state","label":"Mode state","data_type":"integer","accepts_command":false,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000ad503","key":"damper","label":"Damper","unit":"%","data_type":"number","display":{"precision":0},"accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000ad504","key":"fan","label":"Fan","data_type":"boolean","accepts_command":true,"reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000ad505","key":"speed","label":"Speed","data_type":"number","accepts_command":true,"reports_state":true}]}';
        mappings jsonb := '[{"parameter_uuid":"00000000-0000-4000-8000-0000000ad501","command_metric":"mode/set"},{"parameter_uuid":"00000000-0000-4000-8000-0000000ad503","command_metric":"damper/set"},'
            '{"parameter_uuid":"00000000-0000-4000-8000-0000000ad504","command_metric":"fan/set"}]';
        point_map jsonb := '{"type":"opcua","point_map":{"rhythm_seconds":60,"readings":['
            '{"key":"mode","command":{"states":[0,1,2],"override":{"automatic":0},"state_key":"mode_state"}},'
            '{"key":"mode_state"},{"key":"damper","command":{"limits":[0,100]}},{"key":"fan"},{"key":"speed","command":{}}]}}';
    begin
        update public.organizations set building_writes_enabled = true where id = acme;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', open_device, 'uuid', '00000000-0000-4000-8000-0000000ad1d3', 'code', 'vav-43',
            'name', 'VAV 43', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f3', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f3',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f3')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', shut_device, 'uuid', '00000000-0000-4000-8000-0000000ad1d4', 'code', 'vav-44',
            'name', 'VAV 44', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f4', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f4',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000ad1f4')) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000ad1f3', open_device, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000ad1f4', shut_device, artifact, 1, repeat('d', 64), jsonb_build_object('profile_canonical_json', profile, 'mappings', mappings), '2026-01-10 09:00:00+00');
        insert into public.adapter_connections (id, uuid, organization_id, name, endpoint_url, secrets, client_certificate, client_certificate_expires_at, state, write_enabled, write_identity, created_at, updated_at) values
            (open_connection, '00000000-0000-4000-8000-0000000ad5e1', acme, 'Partner tower', 'opc.tcp://opcua.example.test:4840', 'recorded', 'recorded', '2099-01-01 00:00:00', 'active', true, 'username', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_connection, '00000000-0000-4000-8000-0000000ad5e2', acme, 'Partner annex', 'opc.tcp://annex.example.test:4840', 'recorded', 'recorded', '2099-01-01 00:00:00', 'active', false, 'username', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, applied_revision_uuid, adapter_connection_id, created_by, created_at, updated_at) values
            (open_adapter, '00000000-0000-4000-8000-0000000ad5f1', acme, artifact, 'Partner tower points', '', '[]', point_map::json, 'running', '00000000-0000-4000-8000-0000000ad5a1', open_connection, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_adapter, '00000000-0000-4000-8000-0000000ad5f2', acme, artifact, 'Partner annex points', '', '[]', point_map::json, 'running', '00000000-0000-4000-8000-0000000ad5a2', shut_connection, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ad5a1', open_adapter, 1, repeat('f', 64), jsonb_build_object('source', point_map)::json, 'recorded', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            ('00000000-0000-4000-8000-0000000ad5a2', shut_adapter, 1, repeat('f', 64), jsonb_build_object('source', point_map)::json, 'recorded', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (open_unit, '00000000-0000-4000-8000-0000000ad5b1', acme, open_adapter, 'L05/VAV-43', 'vav-43', '{}', '2026-01-10 09:00:00', 'installed', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shut_unit, '00000000-0000-4000-8000-0000000ad5b2', acme, shut_adapter, 'A01/VAV-44', 'vav-44', '{}', '2026-01-10 09:00:00', 'installed', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ad5c1', acme, open_device, open_unit, '00000000-0000-4000-8000-0000000ad5a1', 'serial', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            ('00000000-0000-4000-8000-0000000ad5c2', acme, shut_device, shut_unit, '00000000-0000-4000-8000-0000000ad5a2', 'serial', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        -- The commanded device is placed in the Packaging hall, so the place shows.
        insert into public.entity_placements (uuid, organization_id, device_id, entity_id, leaf_names, started_at)
            select '00000000-0000-4000-8000-0000000ad5d1', acme, d.id, e.id, null, '2026-01-10 08:00:00'
              from public.devices d, public.entities e where d.uuid = '00000000-0000-4000-8000-0000000ad1d1' and e.organization_id = acme and e.path = 'PackagingHall';
        update public.integration_applications set abilities = '["devices:read","alerts:read","entities:read"]',
            device_uuids = (device_uuids::jsonb || '["00000000-0000-4000-8000-0000000ad1d3","00000000-0000-4000-8000-0000000ad1d4"]'::jsonb)::json
            where uuid = '00000000-0000-4000-8000-0000000ad1e1';
    end $$;
    SQL);
$readDevice = static fn (string $uuid): string => $integration($acme, 'devices/'.$uuid);
$ask('read', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, $as(1), 200);
$ask('read.viewer', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, $as(2), 200);
$ask('read.collected', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d3'), null, $as(1), 200);
$ask('read.writing-off', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d4'), null, $as(1), 200);
$ask('read.seeded', 'GET', $readDevice((string) Device::where('organization_id', $acme->getKey())->where('code', 'pump-01')->value('uuid')), null, $as(1), 200);
$ask('read.outside', 'GET', $readDevice((string) Device::where('organization_id', $acme->getKey())->where('code', 'pump-02')->value('uuid')), null, $as(1), 404);
$ask('read.unknown', 'GET', $readDevice(NO_SUCH), null, $as(1), 404);
$ask('read.no-token', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, [], 401);
$ask('read.tampered', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, ['Authorization' => 'Bearer '.$tampered], 401);
$ask('read.token-revoked', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, $as(10), 401);
$ask('read.not-a-member', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, $as(3), 403);
$ask('read.elsewhere', 'GET', $integration($harbour, 'devices/00000000-0000-4000-8000-0000000ad1d1'), null, $as(1), 404);
$step('read-retire', "update public.integration_applications set abilities = '[\"alerts:read\"]' where uuid = '00000000-0000-4000-8000-0000000ad1e1'");
$ask('read.application-lacks', 'GET', $readDevice('00000000-0000-4000-8000-0000000ad1d1'), null, $as(1), 403);
$step('read-restore', "update public.integration_applications set abilities = '[\"devices:read\",\"alerts:read\",\"entities:read\"]' where uuid = '00000000-0000-4000-8000-0000000ad1e1'");

// 120 a minute for each connection, from any address.
$busyPartner = $browser();
$busyPartner->address = '198.51.100.142';
for ($i = 1; $i <= 121; $i++) {
    $ask('busy.'.$i, 'GET', $waiting, null, $as(13), $i <= 120 ? 200 : 429, [], [], $busyPartner);
}
$ask('busy.other', 'GET', $waiting, null, $as(1), 200);


$partnerEffects = <<<'SQL'
    select json_build_object(
        'tokens', (select json_agg(json_build_object('id', trim(t.id), 'revoked', t.revoked) order by t.id) from public.oauth_access_tokens t where t.client_id::text like '00000000-0000-4000-8000-0000000ad1c%'),
        'connections', (select json_agg(json_build_object('uuid', c.uuid, 'used', c.last_used_at is not null,
            'expires', case when c.expires_at > '2098-01-01' then 'as it was' when c.expires_at > now() + interval '89 days' then 'ninety days on' else c.expires_at::text end) order by c.uuid)
            from public.agent_connections c where c.uuid::text like '00000000-0000-4000-8000-0000000ad1a%'),
        'commands', (select json_agg(json_build_object('parameter', c.parameter_uuid, 'value', c.value, 'status', c.status, 'by', u.email, 'through', a.name) order by c.id)
            from public.device_commands c left join public.users u on u.id = c.created_by left join public.integration_applications a on a.id = c.integration_application_id
            where c.device_id = (select id from public.devices where uuid = '00000000-0000-4000-8000-0000000ad1d1')),
        'alerts', (select json_agg(json_build_object('uuid', a.uuid, 'acknowledged_by', u.email) order by a.uuid)
            from public.automation_alerts a left join public.users u on u.id = a.acknowledged_by where a.uuid::text like '00000000-0000-4000-8000-0000000ad2a%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'application', l.properties -> 'application') order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id
            where l.event in ('command.prepared', 'command.confirmed', 'alert.acknowledged') and l.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')
              and l.created_at > now() - interval '1 hour')
    )::text as effects
    SQL;
$examples['partners.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $partnerEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($partnerEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['partners.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $partnerOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back: children first out, parents first in.
foreach (array_reverse($partnerTables) as $table) {
    DB::statement("delete from public.{$table}");
}
foreach ($partnerTables as $table) {
    DB::statement("insert into public.{$table} select * from recorded_before.{$table}");
}
DB::statement('drop schema recorded_before cascade');
DB::statement("delete from public.automation_deployments where uuid::text like '00000000-0000-4000-8000-0000000ad2d%'");
DB::statement("delete from public.automation_workflows where uuid::text like '00000000-0000-4000-8000-0000000ad2f%'");
DB::statement("delete from public.device_configurations where uuid = '00000000-0000-4000-8000-0000000ad1f1'");
DB::statement("delete from public.entity_placements where uuid = '00000000-0000-4000-8000-0000000ad5d1'");
DB::statement("delete from public.device_installations where uuid::text like '00000000-0000-4000-8000-0000000ad5c%'");
DB::statement("delete from public.device_adapter_candidates where uuid::text like '00000000-0000-4000-8000-0000000ad5b%'");
DB::statement("delete from public.device_adapter_revisions where uuid::text like '00000000-0000-4000-8000-0000000ad5a%'");
DB::statement("delete from public.device_adapters where uuid::text like '00000000-0000-4000-8000-0000000ad5f%'");
DB::statement("delete from public.adapter_connections where uuid::text like '00000000-0000-4000-8000-0000000ad5e%'");
DB::statement("delete from public.device_configurations where uuid in ('00000000-0000-4000-8000-0000000ad1f3', '00000000-0000-4000-8000-0000000ad1f4')");
DB::statement("delete from public.devices where uuid in ('00000000-0000-4000-8000-0000000ad1d1', '00000000-0000-4000-8000-0000000ad1d3', '00000000-0000-4000-8000-0000000ad1d4')");
DB::table('organizations')->where('id', $acme->getKey())->update(['partner_connections_enabled' => $acmePartners, 'building_writes_enabled' => $acmeBuildingWrites]);
putenv('IOT_BUILDING_WRITES_ENABLED');
unset($_ENV['IOT_BUILDING_WRITES_ENABLED'], $_SERVER['IOT_BUILDING_WRITES_ENABLED']);
foreach (['IOT_PARTNER_CONNECTIONS_ENABLED' => 'false', 'PASSPORT_PRIVATE_KEY' => null, 'PASSPORT_PUBLIC_KEY' => null] as $variable => $value) {
    if ($value === null) {
        putenv($variable);
        unset($_ENV[$variable], $_SERVER[$variable]);
    } else {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
}

/* ------------------------------------------------------------- the OAuth server */

// Agents and partner applications get their tokens from Passport (spec 041, Part 12a):
// discovery, dynamic registration and the token endpoint. Codes and refresh tokens are
// sealed as league seals them, with the application's key; access tokens are signed
// with a key pair of the recording's own, whose halves the Go build is given too.
// Every table touched is put back afterwards.
$oauthTables = ['oauth_clients', 'oauth_auth_codes', 'oauth_access_tokens', 'oauth_refresh_tokens'];
$app = $boot();
DB::statement('create schema if not exists recorded_oauth');
foreach ($oauthTables as $table) {
    DB::statement("drop table if exists recorded_oauth.{$table}");
    DB::statement("create table recorded_oauth.{$table} as table public.{$table}");
}
$oauthKey = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($oauthKey, $oauthPrivate);
$oauthPublic = openssl_pkey_get_details($oauthKey)['key'];
$oauthEnv = static function (string $agents, string $partners, string $domains = '*') use ($oauthPrivate, $oauthPublic): void {
    foreach (['IOT_AGENTS_ENABLED' => $agents, 'IOT_PARTNER_CONNECTIONS_ENABLED' => $partners, 'IOT_AGENTS_REDIRECT_DOMAINS' => $domains,
        'PASSPORT_PRIVATE_KEY' => $oauthPrivate, 'PASSPORT_PUBLIC_KEY' => $oauthPublic] as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$oauthEnv('true', 'false');
$examples['oauth.key'] = ['request' => ['method' => 'KEY', 'path' => '', 'body' => ['private' => $oauthPrivate, 'public' => $oauthPublic], 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// What league seals with: the application's key, as Passport hands it over.
$oauthSeal = static fn (array $payload): string => \Defuse\Crypto\Crypto::encryptWithPassword(
    (string) json_encode($payload), base64_decode('AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='));
$oauthClient = static fn (int $n): string => sprintf('00000000-0000-4000-8000-00000000ac%02d', $n);
$verifier = str_repeat('verifier-', 5).'0';
$challenge = strtr(rtrim(base64_encode(hash('sha256', $verifier, true)), '='), '+/', '-_');
$agentReturn = 'https://agent.example.test/callback';
$asha = (string) User::query()->where('email', 'admin@example.test')->value('id');
$partnerSecret = 'partner-secret-0123456789';
$hashedSecret = Hash::make($partnerSecret);

// Clients: 1 an agent's, 2 revoked, 3 a partner's (with a secret), 4 that may not
// refresh, 5 a service with a secret, 6 a service without one, 7 that may only refresh.
$oauthSetup = sprintf(<<<'SQL'
    insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at) values
        ('00000000-0000-4000-8000-00000000ac01', 'Agent', null, null, '["https:\/\/agent.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac02', 'Revoked agent', null, null, '["https:\/\/agent.example.test\/callback"]', '["authorization_code","refresh_token"]', true, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac03', 'Partner', '%s', null, '["https:\/\/partner.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac04', 'No refresh', null, null, '["https:\/\/agent.example.test\/callback","https:\/\/agent.example.test\/other"]', '["authorization_code"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac05', 'Service', '%s', null, '[]', '["client_credentials"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac06', 'Public service', null, null, '[]', '["client_credentials"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac07', 'Refresh only', null, null, '["https:\/\/agent.example.test\/callback"]', '["refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00');
    SQL, $hashedSecret, $hashedSecret);

// Codes, each with a row unless noted: what it is for, its client, return address,
// scopes, challenge and method, and when it expires.
$codes = [
    'code' => [1, $agentReturn, ['mcp:use'], $challenge, 'S256', 4102444800],
    'plain' => [1, $agentReturn, [], $verifier, 'plain', 4102444800],
    'form' => [1, $agentReturn, ['mcp:use'], $challenge, 'S256', 4102444800],
    'partner' => [3, null, ['*', 'mcp:use'], null, null, 4102444800],
    'partner-body' => [3, null, [], null, null, 4102444800],
    'no-refresh' => [4, null, ['mcp:use'], $challenge, 'S256', 4102444800],
    'expired' => [1, $agentReturn, [], $challenge, 'S256', 1577836800],
    'revoked' => [1, $agentReturn, [], $challenge, 'S256', 4102444800],
    'no-row' => [1, $agentReturn, [], $challenge, 'S256', 4102444800],
    'unknown-scope' => [1, $agentReturn, ['admin'], $challenge, 'S256', 4102444800],
    'unknown-method' => [1, $agentReturn, [], $challenge, 'S512', 4102444800],
    'checks' => [1, $agentReturn, [], $challenge, 'S256', 4102444800],
];
$sealedCodes = [];
$codeRows = [];
foreach ($codes as $what => [$client, $return, $scopes, $codeChallenge, $method, $expires]) {
    $id = str_pad('code'.$what, 80, '0', STR_PAD_LEFT);
    $sealedCodes[$what] = $oauthSeal(['client_id' => $oauthClient($client), 'redirect_uri' => $return, 'auth_code_id' => $id, 'scopes' => $scopes,
        'user_id' => $asha, 'expire_time' => $expires, 'code_challenge' => $codeChallenge, 'code_challenge_method' => $method]);
    if ($what !== 'no-row') {
        $codeRows[] = sprintf("('%s', (select id from public.users where email = 'admin@example.test'), '%s', '%s', %s, '%s')",
            $id, $oauthClient($client), json_encode($scopes), $what === 'revoked' ? 'true' : 'false', date('Y-m-d H:i:s', $expires));
    }
}
$sealedCodes['malformed'] = $oauthSeal(['client_id' => $oauthClient(1), 'redirect_uri' => $agentReturn, 'scopes' => [], 'user_id' => $asha, 'expire_time' => 4102444800]);
$oauthSetup .= "\ninsert into public.oauth_auth_codes (id, user_id, client_id, scopes, revoked, expires_at) values ".implode(', ', $codeRows).';';

// Refresh tokens and the access tokens they were given with.
$refreshes = [
    'refresh' => [1, ['mcp:use'], 4102444800, false, $asha],
    'int-user' => [1, [], 4102444800, false, (int) $asha],
    'expired' => [1, [], 1577836800, false, $asha],
    'revoked' => [1, [], 4102444800, true, $asha],
    'partner' => [3, ['mcp:use'], 4102444800, false, $asha],
];
$sealedRefreshes = [];
$tokenRows = [];
$refreshRows = [];
foreach ($refreshes as $what => [$client, $scopes, $expires, $revoked, $user]) {
    $access = str_pad('access'.$what, 80, '0', STR_PAD_LEFT);
    $id = str_pad('refresh'.$what, 80, '0', STR_PAD_LEFT);
    $sealedRefreshes[$what] = $oauthSeal(['client_id' => $oauthClient($client), 'refresh_token_id' => $id, 'access_token_id' => $access, 'scopes' => $scopes,
        'user_id' => $user, 'expire_time' => $expires]);
    $tokenRows[] = sprintf("('%s', (select id from public.users where email = 'admin@example.test'), '%s', null, '%s', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2026-01-09 09:00:00')",
        $access, $oauthClient($client), json_encode($scopes));
    $refreshRows[] = sprintf("('%s', '%s', %s, '%s')", $id, $access, $revoked ? 'true' : 'false', date('Y-m-d H:i:s', $expires));
}
$oauthSetup .= "\ninsert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values ".implode(', ', $tokenRows).';';
$oauthSetup .= "\ninsert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values ".implode(', ', $refreshRows).';';
DB::unprepared($oauthSetup);
$examples['oauth.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $oauthSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$oauthOrder = [];
$agent = $browser();
$agent->address = '198.51.100.151';
$token = static function (string $name, array|string $body, int $status, array $headers = [], ?object $session = null) use (&$oauthOrder, &$examples, $agent, $expect): void {
    $session ??= $agent;
    $got = is_string($body) ? $session->sendForm('oauth.token.'.$name, 'POST', '/oauth/token', $body, $headers) : $session->send('oauth.token.'.$name, 'POST', '/oauth/token', $body, $headers);
    $expect($got, $status, 'oauth.token.'.$name);
    $oauthOrder[] = 'oauth.token.'.$name;
    // A token is made while answering: the Go tests open and check each one.
    if ($status === 200) {
        $examples['oauth.token.'.$name]['patterned'] = ['access_token' => '^eyJ[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+$', 'refresh_token' => '^def50200[0-9a-f]+$'];
        // PHP counts the seconds left when it answers, 3600 or 3599 across a second.
        $examples['oauth.token.'.$name]['numbered'] = ['expires_in'];
        if (! isset(json_decode(json_encode($examples['oauth.token.'.$name]['response']['body']), true)['refresh_token'])) {
            unset($examples['oauth.token.'.$name]['patterned']['refresh_token']);
        }
    }
};
$code = static fn (string $what, array $more = []): array => ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(1), 'redirect_uri' => $agentReturn,
    'code' => $sealedCodes[$what], 'code_verifier' => $verifier, ...$more];
$basic = static fn (string $id, string $secret): array => ['Authorization' => 'Basic '.base64_encode($id.':'.$secret)];

// The grant and the client.
$token('unsupported', ['grant_type' => 'password', 'client_id' => $oauthClient(1)], 400);
$token('no-grant', [], 400);
$token('no-client', ['grant_type' => 'authorization_code'], 400);
$token('client-list', ['grant_type' => 'authorization_code', 'client_id' => [$oauthClient(1)]], 400);
$token('not-a-uuid', ['grant_type' => 'authorization_code', 'client_id' => 'agent'], 401);
$token('unknown-client', ['grant_type' => 'authorization_code', 'client_id' => NO_SUCH], 401);
$token('revoked-client', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(2)], 401);
$token('basic-wrong', ['grant_type' => 'authorization_code'], 401, $basic($oauthClient(3), 'wrong'));
$token('bearer-header', ['grant_type' => 'authorization_code', 'client_id' => NO_SUCH], 401, ['Authorization' => 'Bearer something']);
$token('no-secret', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(3)], 400);
$token('wrong-secret', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(3), 'client_secret' => 'wrong'], 401);
$token('wrong-grant', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(7)], 400);

// The code.
$token('no-code', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(1)], 400);
$token('bad-code', $code('code', ['code' => 'nonsense']), 400);
$token('malformed', $code('code', ['code' => $sealedCodes['malformed']]), 400);
$token('expired', $code('expired'), 400);
$token('revoked', $code('revoked'), 400);
$token('no-row', $code('no-row'), 400);
$token('other-client', $code('partner'), 400);
$token('no-redirect', $code('checks', ['redirect_uri' => null]), 400);
$token('wrong-redirect', $code('checks', ['redirect_uri' => 'https://agent.example.test/other']), 400);
$token('unknown-scope', $code('unknown-scope'), 400);
$token('no-verifier', $code('checks', ['code_verifier' => null]), 400);
$token('short-verifier', $code('checks', ['code_verifier' => 'short']), 400);
$token('wrong-verifier', $code('checks', ['code_verifier' => str_repeat('x', 43)]), 400);
$token('unknown-method', $code('unknown-method'), 500);
$token('verifier-without-challenge', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(3), 'client_secret' => $partnerSecret,
    'code' => $sealedCodes['partner-body'], 'code_verifier' => $verifier], 400);

// Codes that give tokens.
$token('code', $code('code'), 200);
$token('code.again', $code('code'), 400);
$token('code.plain', $code('plain'), 200);
$token('code.form', http_build_query($code('form')), 200);
$token('code.partner', ['grant_type' => 'authorization_code', 'code' => $sealedCodes['partner']], 200, $basic($oauthClient(3), $partnerSecret));
$token('code.partner-body', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(3), 'client_secret' => $partnerSecret, 'code' => $sealedCodes['partner-body']], 200);
$token('code.no-refresh', ['grant_type' => 'authorization_code', 'client_id' => $oauthClient(4), 'code' => $sealedCodes['no-refresh'], 'code_verifier' => $verifier], 200);
// What PHP stored for the first code's tokens, for the Go build to refresh with.
$issued = json_decode(json_encode($examples['oauth.token.code']['response']['body']), true);
$issuedRefresh = json_decode(\Defuse\Crypto\Crypto::decryptWithPassword($issued['refresh_token'], base64_decode('AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=')), true);
$quote = static fn (mixed $value): string => $value === null ? 'null' : DB::getPdo()->quote((string) $value);
$issuedAccess = DB::table('oauth_access_tokens')->where('id', $issuedRefresh['access_token_id'])->first();
$issuedRow = DB::table('oauth_refresh_tokens')->where('id', $issuedRefresh['refresh_token_id'])->first();
$issuedSQL = sprintf('insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values (%s, %s, %s, null, %s, false, %s, %s, %s);'
    .' insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values (%s, %s, false, %s);',
    $quote($issuedAccess->id), $quote($issuedAccess->user_id), $quote($issuedAccess->client_id), $quote($issuedAccess->scopes), $quote($issuedAccess->created_at),
    $quote($issuedAccess->updated_at), $quote($issuedAccess->expires_at), $quote($issuedRow->id), $quote($issuedRow->access_token_id), $quote($issuedRow->expires_at));
$examples['oauth.issued'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $issuedSQL, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Refreshing.
$refresh = static fn (string $what, array $more = []): array => ['grant_type' => 'refresh_token', 'client_id' => $oauthClient(1), 'refresh_token' => $sealedRefreshes[$what], ...$more];
$token('refresh.missing', ['grant_type' => 'refresh_token', 'client_id' => $oauthClient(1)], 400);
$token('refresh.garbage', $refresh('refresh', ['refresh_token' => 'nonsense']), 400);
$token('refresh.other-client', $refresh('partner'), 400);
$token('refresh.expired', $refresh('expired'), 400);
$token('refresh.revoked', $refresh('revoked'), 400);
$token('refresh.wider', $refresh('refresh', ['scope' => '*']), 400);
$token('refresh.unknown-scope', $refresh('refresh', ['scope' => 'mcp:use admin']), 400);
$token('refresh', $refresh('refresh'), 200);
$token('refresh.again', $refresh('refresh'), 400);
$token('refresh.int-user', $refresh('int-user'), 200);
$token('refresh.partner', ['grant_type' => 'refresh_token', 'refresh_token' => $sealedRefreshes['partner'], 'scope' => 'mcp:use'], 200, $basic($oauthClient(3), $partnerSecret));

// A client's own token.
$token('service', ['grant_type' => 'client_credentials', 'client_id' => $oauthClient(5), 'client_secret' => $partnerSecret, 'scope' => '*'], 200);
$token('service.public', ['grant_type' => 'client_credentials', 'client_id' => $oauthClient(6)], 401);
$token('service.agent', ['grant_type' => 'client_credentials', 'client_id' => $oauthClient(1)], 400);
$token('service.unknown-scope', ['grant_type' => 'client_credentials', 'client_id' => $oauthClient(5), 'client_secret' => $partnerSecret, 'scope' => 'admin'], 400);

// The resource a token is for (RFC 8707).
$token('resource.elsewhere', ['grant_type' => 'password', 'resource' => 'https://elsewhere.example.test/mcp'], 400);
$token('resource.list', ['grant_type' => 'password', 'resource' => ['http://localhost/mcp']], 400);
$token('resource.mcp', ['grant_type' => 'password', 'resource' => 'http://localhost/mcp/'], 400);
$token('resource.partner', ['grant_type' => 'password', 'resource' => 'http://localhost/api/integration/v1'], 400);
$token('resource.form', 'grant_type=password&resource=https%3A%2F%2Felsewhere.example.test%2Fmcp', 400);

$oauthEffects = <<<'SQL'
    select json_build_object(
        'codes', (select json_agg(json_build_object('id', trim(id), 'revoked', revoked) order by id) from public.oauth_auth_codes where client_id::text like '00000000-0000-4000-8000-00000000ac%'),
        'tokens', (select json_agg(json_build_object('client', client_id, 'user', user_id, 'name', name, 'scopes', scopes, 'revoked', revoked,
                'minutes', round(extract(epoch from expires_at - created_at) / 60), 'kept', id like '%access%')
            order by client_id, revoked, scopes, user_id, id like '%access%', case when id like '%access%' then id end) from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac%'),
        'refreshes', (select json_agg(json_build_object('client', a.client_id, 'revoked', r.revoked, 'days', round(extract(epoch from r.expires_at - a.created_at) / 86400), 'kept', r.id like '%refresh%')
            order by a.client_id, r.revoked, r.id like '%refresh%', a.scopes, case when r.id like '%refresh%' then r.id end) from public.oauth_refresh_tokens r join public.oauth_access_tokens a on a.id = r.access_token_id where a.client_id::text like '00000000-0000-4000-8000-00000000ac%')
    )
    SQL;
$examples['oauth.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $oauthEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::scalar($oauthEffects))]];
$examples['oauth.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $oauthOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Registration, each from an address of its own, and discovery.
$registered = static function (string $name, ?array $body, int $status, string $method = 'POST', string $path = '/oauth/register') use ($browser, $expect): void {
    static $n = 0;
    $session = $browser();
    $session->address = '198.51.100.'.(160 + $n++);
    $expect($session->send($name, $method, $path, $body, []), $status, $name);
};
$registered('oauth.register', ['client_name' => 'Claude', 'redirect_uris' => ['https://claude.example.test/api/mcp/auth_callback']], 201);
$examples['oauth.register']['generated'] = ['client_id'];
$registered('oauth.register.no-name', ['redirect_uris' => ['http://localhost:33418/callback', 'http://[::1]:33418/callback']], 201);
$examples['oauth.register.no-name']['generated'] = ['client_id'];
$registered('oauth.register.named', ['name' => 'Cursor', 'redirect_uris' => ['https://cursor.example.test/callback']], 201);
$examples['oauth.register.named']['generated'] = ['client_id'];
$registered('oauth.register.empty', [], 400);
$registered('oauth.register.not-a-list', ['redirect_uris' => 'https://agent.example.test/callback'], 400);
$registered('oauth.register.none', ['redirect_uris' => []], 400);
$registered('oauth.register.too-many', ['redirect_uris' => array_map(static fn (int $i): string => "https://agent.example.test/{$i}", range(1, 11))], 400);
$registered('oauth.register.not-a-url', ['redirect_uris' => ['not a url']], 400);
$registered('oauth.register.custom-scheme', ['redirect_uris' => ['cursor://callback']], 400);
$registered('oauth.register.user-info', ['redirect_uris' => ['https://user:secret@agent.example.test/callback']], 400);
$registered('oauth.register.row-type', ['redirect_uris' => [5]], 400);
$registered('oauth.register.second-row', ['redirect_uris' => ['https://agent.example.test/callback', 'bad']], 400);
$registered('oauth.register.long-name', ['client_name' => str_repeat('n', 256), 'redirect_uris' => ['https://agent.example.test/callback']], 400);
$registered('oauth.register.name-type', ['client_name' => ['Claude'], 'redirect_uris' => ['https://agent.example.test/callback']], 400);
$registered('oauth.register.bad-logo', ['logo_uri' => 'ftp://agent.example.test/logo.png', 'redirect_uris' => ['https://agent.example.test/callback']], 400);
$registered('oauth.register.bad-logo-and-row', ['logo_uri' => 'nope', 'redirect_uris' => ['bad']], 400);
$registered('oauth.register.logo', ['client_name' => 'Logo', 'logo_uri' => 'https://agent.example.test/logo.png', 'client_uri' => 'https://agent.example.test', 'redirect_uris' => ['https://agent.example.test/callback']], 201);
$examples['oauth.register.logo']['generated'] = ['client_id'];
$registered('oauth.discovery.resource', null, 200, 'GET', '/.well-known/oauth-protected-resource');
$registered('oauth.discovery.resource.nested', null, 200, 'GET', '/.well-known/oauth-protected-resource/mcp');
$registered('oauth.discovery.server', null, 200, 'GET', '/.well-known/oauth-authorization-server');
$registered('oauth.discovery.server.nested', null, 200, 'GET', '/.well-known/oauth-authorization-server/mcp');
$examples['oauth.registered'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $oauthRegistered = <<<'SQL'
        select json_agg(json_build_object('name', name, 'secret', secret, 'provider', provider, 'redirect_uris', redirect_uris, 'grant_types', grant_types, 'revoked', revoked,
            'stamped', created_at = updated_at, 'v7', substr(id::text, 15, 1) = '7') order by name)
          from public.oauth_clients where id::text not like '00000000-0000-4000-8000-%'
        SQL, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::scalar($oauthRegistered))]];

// Return addresses limited to some domains.
$oauthEnv('true', 'false', 'https://claude.example.test,http://localhost');
$registered('oauth.register.domains.claude', ['redirect_uris' => ['https://claude.example.test/api/mcp/auth_callback']], 201);
$examples['oauth.register.domains.claude']['generated'] = ['client_id'];
$registered('oauth.register.domains.local', ['redirect_uris' => ['http://localhost:4000/callback']], 201);
$examples['oauth.register.domains.local']['generated'] = ['client_id'];
$registered('oauth.register.domains.elsewhere', ['redirect_uris' => ['https://agent.example.test/callback']], 400);
$registered('oauth.register.domains.prefix', ['redirect_uris' => ['https://claude.example.test.example.test/callback']], 400);

// Partner applications only: the token endpoint stays, the agents' routes go.
$oauthEnv('false', 'true');
$token('partners-only', ['grant_type' => 'password'], 400, [], $partnersOnly = $browser());
$registered('oauth.register.partners-only', ['redirect_uris' => ['https://agent.example.test/callback']], 404);
$registered('oauth.discovery.partners-only', null, 404, 'GET', '/.well-known/oauth-authorization-server');
array_pop($oauthOrder);
// Neither.
$oauthEnv('false', 'false');
$token('off', ['grant_type' => 'password'], 404, [], $browser());
array_pop($oauthOrder);
$registered('oauth.discovery.off', null, 404, 'GET', '/.well-known/oauth-protected-resource');

/* ------------------------------------------------------------- connecting an agent */

// A person connects an agent or a partner application (spec 041, Part 12b): the
// authorize endpoint keeps the request in the session and sends the browser to the
// portal's /connect page, which reads it and approves or denies it. Everything this
// part makes is removed afterwards.
$app = $boot();
$oauthEnv('true', 'true');
$acmeConsent = (bool) DB::table('organizations')->where('id', $acme->getKey())->value('partner_connections_enabled');
$consentClient = static fn (int $n): string => sprintf('00000000-0000-4000-8000-00000000ac%02d', 20 + $n);
// Clients: 1 an agent's with two return addresses, 2 an agent's with one, 3 a partner
// application's, 4 a revoked application's, 5 a service, 6 revoked. Asha was connected
// with 1 before, reading Acme, and holds a token from then.
$consentSetup = sprintf(<<<'SQL'
    update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing';
    insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at) values
        ('00000000-0000-4000-8000-00000000ac21', 'Claude', null, null, '["https:\/\/agent.example.test\/callback","http:\/\/127.0.0.1\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac22', 'Solo', null, null, '["https:\/\/solo.example.test\/back"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac23', 'Plant partner', '%s', null, '["https:\/\/partner.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac24', 'Retired partner', '%s', null, '["https:\/\/partner.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac25', 'Service', '%s', null, '[]', '["client_credentials"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac26', 'Revoked', null, null, '["https:\/\/agent.example.test\/callback"]', '["authorization_code","refresh_token"]', true, '2026-01-09 08:00:00', '2026-01-09 08:00:00');
    insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revoked_at, oauth_client_id, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000ac2e1', (select id from public.organizations where slug = 'acme-manufacturing'), 'Plant partner', '["devices:read"]', '[]', null, null,
            '00000000-0000-4000-8000-00000000ac23', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
        ('00000000-0000-4000-8000-0000000ac2e2', (select id from public.organizations where slug = 'acme-manufacturing'), 'Retired partner', '["devices:read"]', '[]', null, '2026-01-09 09:00:00+00',
            '00000000-0000-4000-8000-00000000ac24', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
    insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000ac2a1', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac21', 'read', '2099-01-01 00:00:00', '2026-01-09 08:00:00', '2026-01-09 08:00:00');
    insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values
        ('consent-before-0000000000000000000000000000000000000000000000000000000000000000', (select id from public.users where email = 'admin@example.test'),
            '00000000-0000-4000-8000-00000000ac21', null, '["mcp:use"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00');
    insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values
        ('consent-before-refresh-000000000000000000000000000000000000000000000000000000000', 'consent-before-0000000000000000000000000000000000000000000000000000000000000000', false, '2099-01-01 00:00:00');
    SQL, $hashedSecret, $hashedSecret, $hashedSecret);
DB::unprepared($consentSetup);
$examples['consent.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $consentSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$authorize = static fn (array $query): string => '/oauth/authorize?'.http_build_query($query);
$asking = static fn (int $client = 1, array $more = []): array => ['response_type' => 'code', 'client_id' => $consentClient($client),
    'redirect_uri' => $client === 3 || $client === 4 ? 'https://partner.example.test/callback' : 'https://agent.example.test/callback',
    'code_challenge' => $challenge, 'code_challenge_method' => 'S256', 'state' => 'st-'.$client, 'scope' => 'mcp:use', ...$more];
$page = ['Accept' => 'text/html'];
$consentOrder = [];
// Each step: a name, the browser it is sent from, and what is asked.
$consentStep = static function (string $name, object $session, string $method, string $path, ?array $body, int $status, array $headers = ['Origin' => ORIGIN]) use (&$consentOrder, $expect): void {
    $expect($session->send('consent.'.$name, $method, $path, $body, $headers), $status, 'consent.'.$name);
    $consentOrder[] = 'consent.'.$name;
};

// Asking as nobody: the request is checked first, then the person is sent to sign in.
$guest = $browser();
$consentStep('guest.no-response-type', $guest, 'GET', $authorize(['client_id' => $consentClient(1)]), null, 400, $page);
$consentStep('guest.token-response', $guest, 'GET', $authorize($asking(1, ['response_type' => 'token'])), null, 400, $page);
$consentStep('guest.no-client', $guest, 'GET', $authorize(['response_type' => 'code']), null, 400, $page);
$consentStep('guest.unknown-client', $guest, 'GET', $authorize($asking(1, ['client_id' => NO_SUCH])), null, 401, $page);
$consentStep('guest.not-a-uuid', $guest, 'GET', $authorize($asking(1, ['client_id' => 'claude'])), null, 401, $page);
$consentStep('guest.revoked-client', $guest, 'GET', $authorize($asking(6)), null, 401, $page);
$consentStep('guest.service', $guest, 'GET', $authorize($asking(5)), null, 400, $page);
$consentStep('guest.wrong-return', $guest, 'GET', $authorize($asking(1, ['redirect_uri' => 'https://agent.example.test/elsewhere'])), null, 401, $page);
$consentStep('guest.which-return', $guest, 'GET', $authorize(array_diff_key($asking(1), ['redirect_uri' => 0])), null, 401, $page);
$consentStep('guest.unknown-scope', $guest, 'GET', $authorize($asking(1, ['scope' => 'mcp:use admin'])), null, 302, $page);
$consentStep('guest.no-challenge', $guest, 'GET', $authorize(array_diff_key($asking(1), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 400, $page);
$consentStep('guest.short-challenge', $guest, 'GET', $authorize($asking(1, ['code_challenge' => 'short'])), null, 400, $page);
$consentStep('guest.unknown-method', $guest, 'GET', $authorize($asking(1, ['code_challenge_method' => 'S512'])), null, 400, $page);
$consentStep('guest.elsewhere', $guest, 'GET', $authorize($asking(1, ['resource' => 'https://elsewhere.example.test/mcp'])), null, 400, $page);
$consentStep('guest.prompt-none', $guest, 'GET', $authorize($asking(1, ['prompt' => 'none'])), null, 302, $page);
$consentStep('guest', $guest, 'GET', $authorize($asking(1, ['resource' => 'http://localhost/mcp'])), null, 302, $page);
$consentStep('guest.loopback', $guest, 'GET', $authorize($asking(1, ['redirect_uri' => 'http://127.0.0.1:43123/callback'])), null, 302, $page);
$consentStep('guest.json', $guest, 'GET', $authorize($asking(2, ['redirect_uri' => null])), null, 401, ['Accept' => 'application/json']);
$consentStep('guest.current', $guest, 'GET', '/api/v1/agent-authorizations/current', null, 401);

// Asha, signed in on the portal.
$asha = $browser();
$asha->signIn('consent.signin', 'admin@example.test');
$consentStep('nothing-waiting', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 404);
$consentStep('approve.nothing-waiting', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => 'abcdefghijklmnop', 'organization_uuid' => $acme->uuid, 'access_level' => 'read'], 409);
$consentStep('authorize', $asha, 'GET', $authorize($asking(1)), null, 302, $page);
$consentStep('current', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$token = json_decode(json_encode($examples['consent.current']['response']['body']), true)['data']['auth_token'];
$examples['consent.current']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$consentStep('approve.empty', $asha, 'POST', '/api/v1/agent-authorizations/approve', [], 422);
$consentStep('approve.types', $asha, 'POST', '/api/v1/agent-authorizations/approve', ['auth_token' => 5, 'organization_uuid' => 'acme', 'access_level' => 'admin'], 422);
$consentStep('approve.outside', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $beacon->uuid, 'access_level' => 'read'], 403);
$consentStep('approve.operate', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'operate'], 422);
// That used the request up.
$consentStep('approve.used', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'read'], 409);
$consentStep('authorize.again', $asha, 'GET', $authorize($asking(1)), null, 302, $page);
$consentStep('current.again', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$token = json_decode(json_encode($examples['consent.current.again']['response']['body']), true)['data']['auth_token'];
$examples['consent.current.again']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$consentStep('approve.wrong-token', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => 'not-the-token', 'organization_uuid' => $acme->uuid, 'access_level' => 'read'], 409);
$consentStep('current.after-wrong-token', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 404);
$consentStep('authorize.switched-off', $asha, 'GET', $authorize($asking(1)), null, 302, $page);
$token = null;
$consentStep('current.switched-off', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.current.switched-off']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.current.switched-off']['response']['body']), true)['data']['auth_token'];
$consentStep('approve.switched-off', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $harbour->uuid, 'access_level' => 'read'], 403);
$consentStep('authorize.approve', $asha, 'GET', $authorize($asking(1, ['redirect_uri' => 'http://127.0.0.1:43123/callback'])), null, 302, $page);
$consentStep('current.approve', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.current.approve']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.current.approve']['response']['body']), true)['data']['auth_token'];
$consentStep('approve', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'draft'], 200);
$examples['consent.approve']['patterned'] = ['data.redirect_to' => '^http://127\\.0\\.0\\.1:43123/callback\\?code=def50200[0-9a-f]+&state=st-1$'];
$consentStep('authorize.deny', $asha, 'GET', $authorize(array_diff_key($asking(2), ['redirect_uri' => 0, 'state' => 0])), null, 302, $page);
$consentStep('current.deny', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.current.deny']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.current.deny']['response']['body']), true)['data']['auth_token'];
$consentStep('deny.empty', $asha, 'POST', '/api/v1/agent-authorizations/deny', [], 422);
$consentStep('deny', $asha, 'POST', '/api/v1/agent-authorizations/deny', ['auth_token' => $token], 200);
$consentStep('deny.again', $asha, 'POST', '/api/v1/agent-authorizations/deny', ['auth_token' => $token], 409);
$consentStep('authorize.prompt-none', $asha, 'GET', $authorize($asking(1, ['prompt' => 'none'])), null, 302, $page);

// A partner application acting for her.
$consentStep('partner.authorize', $asha, 'GET', $authorize(array_diff_key($asking(3), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 302, $page);
$consentStep('partner.current', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.partner.current']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.partner.current']['response']['body']), true)['data']['auth_token'];
$consentStep('partner.approve.read', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'read'], 422);
$consentStep('partner.authorize.other', $asha, 'GET', $authorize(array_diff_key($asking(3), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 302, $page);
$consentStep('partner.current.other', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.partner.current.other']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.partner.current.other']['response']['body']), true)['data']['auth_token'];
$consentStep('partner.approve.other-organization', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $harbour->uuid, 'access_level' => 'operate'], 403);
$consentStep('partner.authorize.approve', $asha, 'GET', $authorize(array_diff_key($asking(3), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 302, $page);
$consentStep('partner.current.approve', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.partner.current.approve']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.partner.current.approve']['response']['body']), true)['data']['auth_token'];
$consentStep('partner.approve', $asha, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'operate'], 200);
$examples['consent.partner.approve']['patterned'] = ['data.redirect_to' => '^https://partner\\.example\\.test/callback\\?code=def50200[0-9a-f]+&state=st-3$'];
$consentStep('partner.retired', $asha, 'GET', $authorize(array_diff_key($asking(4), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 302, $page);
$consentStep('partner.retired.current', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 409);
// Asking to sign in again signs her out.
$consentStep('authorize.prompt-login', $asha, 'GET', $authorize($asking(1, ['prompt' => 'login'])), null, 302, $page);
$consentStep('signed-out', $asha, 'GET', '/api/v1/agent-authorizations/current', null, 401);

// Vik, a member who may not command devices.
$vik = $browser();
$vik->signIn('consent.vik.signin', 'viewer@example.test');
$consentStep('vik.partner.authorize', $vik, 'GET', $authorize(array_diff_key($asking(3), ['code_challenge' => 0, 'code_challenge_method' => 0])), null, 302, $page);
$consentStep('vik.partner.current', $vik, 'GET', '/api/v1/agent-authorizations/current', null, 200);
$examples['consent.vik.partner.current']['patterned'] = ['data.auth_token' => '^[A-Za-z0-9]{16}$'];
$token = json_decode(json_encode($examples['consent.vik.partner.current']['response']['body']), true)['data']['auth_token'];
$consentStep('vik.partner.approve', $vik, 'POST', '/api/v1/agent-authorizations/approve',
    ['auth_token' => $token, 'organization_uuid' => $acme->uuid, 'access_level' => 'operate'], 403);

// Rae, who must set up two-step first.
$rae = $browser();
$rae->signIn('consent.rae.signin', 'required@example.test');
$consentStep('rae.authorize', $rae, 'GET', $authorize($asking(1)), null, 302, $page);

$consentEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('person', u.email, 'organization', o.slug, 'client', c.oauth_client_id, 'level', c.access_level,
                'revoked', c.revoked_at is not null, 'reason', c.revoked_reason, 'by', (select email from public.users b where b.id = c.revoked_by_user_id),
                'days', round(extract(epoch from c.expires_at - c.created_at) / 86400), 'used', c.last_used_at, 'application', (select a.uuid from public.integration_applications a where a.id = c.integration_application_id),
                'uuid', c.uuid::text like '00000000-%', 'stamped', c.created_at = c.updated_at)
            order by c.oauth_client_id, c.revoked_at is null, c.access_level)
            from public.agent_connections c join public.users u on u.id = c.user_id join public.organizations o on o.id = c.organization_id
           where c.oauth_client_id::text like '00000000-0000-4000-8000-00000000ac2%'),
        'codes', (select json_agg(json_build_object('person', u.email, 'client', a.client_id, 'scopes', a.scopes, 'revoked', a.revoked,
                'minutes', round(extract(epoch from a.expires_at - now()) / 60), 'id', length(a.id))
            order by a.client_id) from public.oauth_auth_codes a join public.users u on u.id = a.user_id where a.client_id::text like '00000000-0000-4000-8000-00000000ac2%'),
        'tokens', (select json_agg(json_build_object('id', t.id, 'revoked', t.revoked, 'refresh', (select json_agg(r.revoked) from public.oauth_refresh_tokens r where r.access_token_id = t.id)))
            from public.oauth_access_tokens t where t.client_id::text like '00000000-0000-4000-8000-00000000ac2%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'description', l.description, 'log', l.log_name, 'organization', l.organization_id, 'causer', l.causer_id,
                'subject', l.subject_uuid, 'subject_name', l.subject_name, 'properties', l.properties) order by l.id)
            from public.activity_log l where l.subject_uuid::text like '00000000-0000-4000-8000-0000000ac2e%')
    ) as effects
    SQL;
$examples['consent.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $consentEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($consentEffects)->effects)]];
$examples['consent.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $consentOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Partner applications only: an agent's request is refused once it is read.
$oauthEnv('false', 'true');
$partnersOnly = $browser();
$partnersOnly->signIn('consent.partners-only.signin', 'admin@example.test');
$expect($partnersOnly->send('consent.partners-only.authorize', 'GET', $authorize($asking(1)), null, $page), 302, 'consent.partners-only.authorize');
$expect($partnersOnly->send('consent.partners-only.current', 'GET', '/api/v1/agent-authorizations/current', null), 404, 'consent.partners-only.current');
// Neither.
$oauthEnv('false', 'false');
$expect($partnersOnly->send('consent.off.authorize', 'GET', $authorize($asking(1)), null, $page), 404, 'consent.off.authorize');
$expect($partnersOnly->send('consent.off.current', 'GET', '/api/v1/agent-authorizations/current', null), 404, 'consent.off.current');

// Put back what was there.
$app = $boot();
DB::statement("delete from public.activity_log where subject_uuid::text like '00000000-0000-4000-8000-0000000ac2e%'");
DB::statement("delete from public.agent_connections where oauth_client_id::text like '00000000-0000-4000-8000-00000000ac2%'");
DB::statement("delete from public.oauth_refresh_tokens where access_token_id in (select id from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac2%')");
DB::statement("delete from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac2%'");
DB::statement("delete from public.oauth_auth_codes where client_id::text like '00000000-0000-4000-8000-00000000ac2%'");
DB::statement("delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ac2e%'");
DB::statement("delete from public.oauth_clients where id::text like '00000000-0000-4000-8000-00000000ac2%'");
DB::table('organizations')->where('id', $acme->getKey())->update(['partner_connections_enabled' => $acmeConsent]);

/* ------------------------------------------------------ agent access and connections */

// An organization's agent access settings and its connections, and a person's own
// (spec 041, Part 12c). Every connection state is set up: active, revoked, expired,
// and unavailable because the organization switched agents off or the partner
// application was revoked.
$app = $boot();
$oauthEnv('true', 'true');
$accessWas = DB::table('organizations')->whereIn('id', [$acme->getKey(), $harbour->getKey()])
    ->get(['id', 'agent_access_enabled', 'agent_access_changed_at', 'partner_connections_enabled', 'partner_connections_changed_at', 'updated_at']);
$accessSetup = sprintf(<<<'SQL'
    update public.organizations set partner_connections_enabled = true where slug = 'acme-manufacturing';
    insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at) values
        ('00000000-0000-4000-8000-00000000ac31', 'Claude', null, null, '["https:\/\/agent.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac32', 'Plant partner', '%s', null, '["https:\/\/partner.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac33', 'Retired partner', '%s', null, '["https:\/\/retired.example.test\/callback"]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-00000000ac34', 'Nowhere', null, null, '[]', '["authorization_code","refresh_token"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00');
    insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revoked_at, oauth_client_id, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000ac3e1', (select id from public.organizations where slug = 'acme-manufacturing'), 'Plant partner', '["devices:read"]', '[]', null, null,
            '00000000-0000-4000-8000-00000000ac32', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
        ('00000000-0000-4000-8000-0000000ac3e2', (select id from public.organizations where slug = 'acme-manufacturing'), 'Retired partner', '["devices:read"]', '[]', null, '2026-01-09 09:00:00+00',
            '00000000-0000-4000-8000-00000000ac33', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
    insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, integration_application_id, last_used_at, expires_at, revoked_at, revoked_reason, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000ac3a1', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac31', 'read', null, '2026-01-10 10:30:00', '2099-01-01 00:00:00', null, null, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
        ('00000000-0000-4000-8000-0000000ac3a2', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac32', 'operate', (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ac3e1'), null, '2099-01-01 00:00:00', null, null, '2026-01-09 08:01:00', '2026-01-09 08:01:00'),
        ('00000000-0000-4000-8000-0000000ac3a3', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac33', 'operate', (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ac3e2'), null, '2099-01-01 00:00:00', null, null, '2026-01-09 08:02:00', '2026-01-09 08:02:00'),
        ('00000000-0000-4000-8000-0000000ac3a4', (select id from public.users where email = 'viewer@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac31', 'draft', null, null, '2099-01-01 00:00:00', null, null, '2026-01-09 08:03:00', '2026-01-09 08:03:00'),
        ('00000000-0000-4000-8000-0000000ac3a5', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'harbour-shop'),
            '00000000-0000-4000-8000-00000000ac34', 'read', null, null, '2099-01-01 00:00:00', null, null, '2026-01-09 08:04:00', '2026-01-09 08:04:00'),
        ('00000000-0000-4000-8000-0000000ac3a6', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac31', 'read', null, null, '2099-01-01 00:00:00', '2026-01-09 09:00:00', 'replaced', '2026-01-09 08:05:00', '2026-01-09 09:00:00'),
        ('00000000-0000-4000-8000-0000000ac3a7', (select id from public.users where email = 'viewer@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
            '00000000-0000-4000-8000-00000000ac34', 'read', null, null, '2026-01-10 00:00:00', null, null, '2026-01-09 08:06:00', '2026-01-09 08:06:00');
    insert into public.agent_activity (agent_connection_id, organization_id, user_id, tool, targets, outcome, reason, duration_ms, created_at)
        select c.id, c.organization_id, c.user_id, 'list_devices', '["00000000-0000-4000-8000-0000000ac3d1"]', 'answered', null, 40 + n, timestamp '2026-01-10 09:00:00' + n * interval '1 minute'
          from public.agent_connections c, generate_series(1, 52) n where c.uuid = '00000000-0000-4000-8000-0000000ac3a1';
    insert into public.agent_activity (agent_connection_id, organization_id, user_id, tool, targets, outcome, reason, duration_ms, created_at)
        select c.id, c.organization_id, c.user_id, 'send_command', '[]', 'refused', 'Draft access cannot send commands.', 12, '2026-01-10 11:00:00'
          from public.agent_connections c where c.uuid = '00000000-0000-4000-8000-0000000ac3a4';
    insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at) values
        ('access-before-000000000000000000000000000000000000000000000000000000000000000000', (select id from public.users where email = 'admin@example.test'),
            '00000000-0000-4000-8000-00000000ac31', null, '["mcp:use"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00'),
        ('access-vik-000000000000000000000000000000000000000000000000000000000000000000000', (select id from public.users where email = 'viewer@example.test'),
            '00000000-0000-4000-8000-00000000ac31', null, '["mcp:use"]', false, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00');
    insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values
        ('access-before-refresh-0000000000000000000000000000000000000000000000000000000000', 'access-before-000000000000000000000000000000000000000000000000000000000000000000', false, '2099-01-01 00:00:00');
    SQL, $hashedSecret, $hashedSecret);
DB::unprepared($accessSetup);
$examples['access.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $accessSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$accessOrder = [];
$accessStep = static function (string $name, object $session, string $method, string $path, ?array $body, int $status) use (&$accessOrder, $expect): void {
    $expect($session->send('access.'.$name, $method, $path, $body), $status, 'access.'.$name);
    $accessOrder[] = 'access.'.$name;
};
$in = static fn (Organization $organization, string $rest): string => '/api/v1/organizations/'.$organization->uuid.'/'.$rest;
$connection = static fn (int $n): string => sprintf('00000000-0000-4000-8000-0000000ac3a%d', $n);

$asha = $browser();
$asha->signIn('access.signin', 'admin@example.test');
$vik = $browser();
$vik->signIn('access.vik.signin', 'viewer@example.test');
$accessGuest = $browser();

$accessStep('guest.show', $accessGuest, 'GET', $in($acme, 'agent-access'), null, 401);
$accessStep('show', $asha, 'GET', $in($acme, 'agent-access'), null, 200);
$accessStep('show.harbour', $asha, 'GET', $in($harbour, 'agent-access'), null, 200);
$accessStep('vik.show', $vik, 'GET', $in($acme, 'agent-access'), null, 200);
$accessStep('show.outside', $asha, 'GET', $in($vault, 'agent-access'), null, 403);
$accessStep('show.unknown', $asha, 'GET', '/api/v1/organizations/'.NO_SUCH.'/agent-access', null, 404);
$accessStep('vik.update', $vik, 'PUT', $in($acme, 'agent-access'), ['enabled' => false], 403);
$accessStep('update.empty', $asha, 'PUT', $in($acme, 'agent-access'), [], 422);
$accessStep('update.types', $asha, 'PUT', $in($acme, 'agent-access'), ['enabled' => 'yes', 'partner_connections_enabled' => 'no'], 422);
$accessStep('update.only-partners-wrong', $asha, 'PUT', $in($acme, 'agent-access'), ['partner_connections_enabled' => 2], 422);
$accessStep('index', $asha, 'GET', $in($acme, 'agent-connections'), null, 200);
$accessStep('index.harbour', $asha, 'GET', $in($harbour, 'agent-connections'), null, 403);
$accessStep('vik.index', $vik, 'GET', $in($acme, 'agent-connections'), null, 403);
$accessStep('mine', $asha, 'GET', '/api/v1/me/agent-connections', null, 200);
$accessStep('vik.mine', $vik, 'GET', '/api/v1/me/agent-connections', null, 200);
$accessStep('activity', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(1).'/activity'), null, 200);
$accessStep('activity.page-2', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(1).'/activity?page=2'), null, 200);
$accessStep('activity.page-9', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(1).'/activity?page=9'), null, 200);
$accessStep('activity.page-word', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(1).'/activity?page=two'), null, 200);
$accessStep('activity.of-vik', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(4).'/activity'), null, 200);
$accessStep('vik.activity.own', $vik, 'GET', $in($acme, 'agent-connections/'.$connection(4).'/activity'), null, 200);
$accessStep('vik.activity.asha', $vik, 'GET', $in($acme, 'agent-connections/'.$connection(1).'/activity'), null, 404);
$accessStep('activity.elsewhere', $asha, 'GET', $in($acme, 'agent-connections/'.$connection(5).'/activity'), null, 404);
$accessStep('activity.unknown', $asha, 'GET', $in($acme, 'agent-connections/'.NO_SUCH.'/activity'), null, 404);
$accessStep('vik.disconnect', $vik, 'DELETE', $in($acme, 'agent-connections/'.$connection(1)), null, 403);
$accessStep('disconnect.unknown', $asha, 'DELETE', $in($acme, 'agent-connections/'.NO_SUCH), null, 404);
$accessStep('disconnect.elsewhere', $asha, 'DELETE', $in($acme, 'agent-connections/'.$connection(5)), null, 404);
$accessStep('disconnect', $asha, 'DELETE', $in($acme, 'agent-connections/'.$connection(1)), null, 204);
$accessStep('disconnect.again', $asha, 'DELETE', $in($acme, 'agent-connections/'.$connection(1)), null, 204);
$accessStep('vik.disconnect-mine.asha', $vik, 'DELETE', '/api/v1/me/agent-connections/'.$connection(2), null, 404);
$accessStep('vik.disconnect-mine', $vik, 'DELETE', '/api/v1/me/agent-connections/'.$connection(4), null, 204);
$accessStep('vik.disconnect-mine.again', $vik, 'DELETE', '/api/v1/me/agent-connections/'.$connection(4), null, 204);
$accessStep('vik.mine.after', $vik, 'GET', '/api/v1/me/agent-connections', null, 200);
$accessStep('update.off', $asha, 'PUT', $in($acme, 'agent-access'), ['enabled' => false], 200);
$accessStep('update.off.again', $asha, 'PUT', $in($acme, 'agent-access'), ['enabled' => '0'], 200);
$accessStep('index.off', $asha, 'GET', $in($acme, 'agent-connections'), null, 200);
$accessStep('update.partners-off', $asha, 'PUT', $in($acme, 'agent-access'), ['partner_connections_enabled' => false], 200);
$accessStep('mine.partners-off', $asha, 'GET', '/api/v1/me/agent-connections', null, 200);
$accessStep('update.both', $asha, 'PUT', $in($acme, 'agent-access'), ['enabled' => 1, 'partner_connections_enabled' => true], 200);
$accessStep('update.harbour', $asha, 'PUT', $in($harbour, 'agent-access'), ['enabled' => true], 403);

$accessEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('uuid', c.uuid, 'revoked', c.revoked_at is not null, 'reason', c.revoked_reason,
                'by', (select email from public.users b where b.id = c.revoked_by_user_id), 'stamped', c.updated_at > c.created_at + interval '1 day') order by c.uuid)
            from public.agent_connections c where c.uuid::text like '00000000-0000-4000-8000-0000000ac3a%'),
        'tokens', (select json_agg(json_build_object('id', t.id, 'revoked', t.revoked, 'refresh', (select json_agg(r.revoked) from public.oauth_refresh_tokens r where r.access_token_id = t.id)) order by t.id)
            from public.oauth_access_tokens t where t.client_id::text like '00000000-0000-4000-8000-00000000ac3%'),
        'organizations', (select json_agg(json_build_object('slug', o.slug, 'agents', o.agent_access_enabled, 'agents_changed', o.agent_access_changed_at > now() - interval '1 hour',
                'partners', o.partner_connections_enabled, 'partners_changed', o.partner_connections_changed_at > now() - interval '1 hour', 'touched', o.updated_at > now() - interval '1 hour') order by o.slug)
            from public.organizations o where o.slug = 'acme-manufacturing'),
        'activity', (select json_agg(json_build_object('event', l.event, 'description', l.description, 'log', l.log_name, 'organization', l.organization_id, 'causer', l.causer_id,
                'subject', l.subject_uuid, 'subject_name', l.subject_name, 'properties', l.properties) order by l.id)
            from public.activity_log l where l.event in ('agents.access_enabled', 'agents.access_disabled', 'partners.access_enabled', 'partners.access_disabled', 'agents.connection_revoked')
             and l.created_at > now() - interval '1 hour')
    ) as effects
    SQL;
$examples['access.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $accessEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($accessEffects)->effects)]];
$examples['access.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $accessOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Partner applications only, agents only, and neither.
$oauthEnv('false', 'true');
$partnersOnly = $browser();
$partnersOnly->signIn('access.partners-only.signin', 'admin@example.test');
$expect($partnersOnly->send('access.partners-only.show', 'GET', $in($acme, 'agent-access'), null), 200, 'access.partners-only.show');
$expect($partnersOnly->send('access.partners-only.update', 'PUT', $in($acme, 'agent-access'), ['enabled' => true]), 422, 'access.partners-only.update');
$expect($partnersOnly->send('access.partners-only.update.partners', 'PUT', $in($acme, 'agent-access'), ['partner_connections_enabled' => true]), 200, 'access.partners-only.update.partners');
$expect($partnersOnly->send('access.partners-only.mine', 'GET', '/api/v1/me/agent-connections', null), 200, 'access.partners-only.mine');
$oauthEnv('true', 'false');
$agentsOnly = $browser();
$agentsOnly->signIn('access.agents-only.signin', 'admin@example.test');
$expect($agentsOnly->send('access.agents-only.update', 'PUT', $in($acme, 'agent-access'), ['enabled' => true, 'partner_connections_enabled' => true]), 422, 'access.agents-only.update');
$expect($agentsOnly->send('access.agents-only.index', 'GET', $in($acme, 'agent-connections'), null), 200, 'access.agents-only.index');
$oauthEnv('false', 'false');
$neither = $browser();
$neither->signIn('access.off.signin', 'admin@example.test');
$expect($neither->send('access.off.show', 'GET', $in($acme, 'agent-access'), null), 404, 'access.off.show');
$expect($neither->send('access.off.mine', 'GET', '/api/v1/me/agent-connections', null), 404, 'access.off.mine');

// Put back what was there.
$app = $boot();
DB::statement("delete from public.activity_log where event in ('agents.access_enabled', 'agents.access_disabled', 'partners.access_enabled', 'partners.access_disabled', 'agents.connection_revoked') and created_at > now() - interval '1 hour'");
DB::statement("delete from public.agent_activity where agent_connection_id in (select id from public.agent_connections where uuid::text like '00000000-0000-4000-8000-0000000ac3a%')");
DB::statement("delete from public.agent_connections where uuid::text like '00000000-0000-4000-8000-0000000ac3a%'");
DB::statement("delete from public.oauth_refresh_tokens where access_token_id in (select id from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac3%')");
DB::statement("delete from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac3%'");
DB::statement("delete from public.integration_applications where uuid::text like '00000000-0000-4000-8000-0000000ac3e%'");
DB::statement("delete from public.oauth_clients where id::text like '00000000-0000-4000-8000-00000000ac3%'");
foreach ($accessWas as $was) {
    DB::table('organizations')->where('id', $was->id)->update((array) $was);
}

/* ------------------------------------------------------------------ the MCP endpoint */

// The endpoint agents call (spec 041, Part 12d, T076): laravel/mcp's JSON-RPC over HTTP
// behind Passport's token and the connection the token belongs to. Each agent's token
// is signed as Passport signs one, for a connection in each state AuthenticateAgent
// weighs; the tools' own answers are recorded with their port.
$app = $boot();
$oauthEnv('true', 'true');
$mcpSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        vault bigint := (select id from public.organizations where slug = 'vault-works');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        viewer bigint := (select id from public.users where email = 'viewer@example.test');
    begin
        update public.organizations set partner_connections_enabled = true where id = acme;
        update public.organizations set agent_access_enabled = true where id = vault;
        insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
          select ('00000000-0000-4000-8000-00000000ac4' || n)::uuid, name, null, null, '["https:\/\/agent.example.test\/callback"]', '["authorization_code","refresh_token"]', false,
              '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from (values (1, 'Claude'), (2, 'Drafting agent'), (3, 'Plant partner'), (4, 'Harbour agent'), (5, 'Vault agent'), (6, 'Expired agent'), (7, 'Lost agent'), (8, 'Busy agent')) as v(n, name);
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revoked_at, oauth_client_id, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000ac4e3', acme, 'Plant partner', '["devices:read"]', '[]', null, null, '00000000-0000-4000-8000-00000000ac43', '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, integration_application_id, last_used_at, expires_at, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000ac4a' || n)::uuid, person, organization, ('00000000-0000-4000-8000-00000000ac4' || n)::uuid, level,
              case when n = 3 then (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ac4e3') end,
              used, expires, '2026-01-09 08:00:00', '2026-01-09 08:00:00'
            from (values (1, admin, acme, 'read', null::timestamp, '2099-01-01 00:00:00'::timestamp), (2, viewer, acme, 'draft', null, '2099-01-01 00:00:00'),
                (3, admin, acme, 'operate', null, '2099-01-01 00:00:00'), (4, admin, harbour, 'read', null, '2099-01-01 00:00:00'),
                (5, admin, vault, 'read', null, '2099-01-01 00:00:00'), (6, admin, acme, 'read', null, '2026-01-01 00:00:00'),
                (8, admin, acme, 'read', '2099-01-01 00:00:00', '2099-01-01 00:00:00')) as v(n, person, organization, level, used, expires);
        insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at)
          select lpad('mcp' || n, 80, '0'), case when n = 2 then viewer else admin end, ('00000000-0000-4000-8000-00000000ac4' || least(n, 8))::uuid,
              null, '["mcp:use"]', n = 9, '2026-01-09 08:00:00', '2026-01-09 08:00:00', '2099-01-01 00:00:00'
            from generate_series(1, 9) as n;
        update public.oauth_access_tokens set client_id = '00000000-0000-4000-8000-00000000ac41' where id = lpad('mcp9', 80, '0');
        insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at)
          select lpad('mcp-refresh' || n, 80, '0'), lpad('mcp' || n, 80, '0'), false, '2099-01-01 00:00:00' from generate_series(6, 7) as n;
    end $$;
    SQL;
DB::unprepared($mcpSetup);
$examples['mcp.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $mcpSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// The agents' tokens, as Passport signs them: 1–8 for the client of the same number
// (2 is Vik's), 9 is revoked, 10 has no row.
$mcpTokens = [];
foreach (range(1, 10) as $n) {
    $person = (string) User::query()->where('email', $n === 2 ? 'viewer@example.test' : 'admin@example.test')->value('id');
    $token = new \Laravel\Passport\Bridge\AccessToken($person, [], new \Laravel\Passport\Bridge\Client('00000000-0000-4000-8000-00000000ac4'.min($n === 9 ? 1 : $n, 8)));
    $token->setIdentifier(str_pad('mcp'.$n, 80, '0', STR_PAD_LEFT));
    $token->setExpiryDateTime(new DateTimeImmutable('2099-01-01 00:00:00'));
    $token->setPrivateKey(new \League\OAuth2\Server\CryptKey($oauthPrivate, null, false));
    $mcpTokens[$n] = $token->toString();
}

$mcpOrder = [];
$mcpAgent = $browser();
$mcpAgent->address = '198.51.100.142';
$mcp = static function (string $name, ?int $token, string $raw, int $status, array $headers = [], string $method = 'POST') use (&$mcpOrder, $mcpAgent, $mcpTokens, $expect): void {
    // The text is sent as it is: Laravel still reads `application/json; charset=utf-8` as JSON.
    $headers = ['Accept' => 'application/json, text/event-stream', 'Content-Type' => 'application/json; charset=utf-8',
        ...($token === null ? [] : ['Authorization' => 'Bearer '.$mcpTokens[$token]]), ...$headers];
    $expect($mcpAgent->sendForm('mcp.'.$name, $method, '/mcp', $raw, $headers), $status, 'mcp.'.$name);
    $mcpOrder[] = 'mcp.'.$name;
};
$latest = '{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}';
$now = static fn (string $method, ?string $name = null): array => ['MCP-Protocol-Version' => '2026-07-28', 'Mcp-Method' => $method, ...($name === null ? [] : ['Mcp-Name' => $name])];

// Who may call, and who is turned away.
$mcp('guest', null, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('garbage', null, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401, ['Authorization' => 'Bearer nonsense']);
$mcp('revoked', 9, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('no-row', 10, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('no-connection', 7, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('expired', 6, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('expired.again', 6, '{"jsonrpc":"2.0","id":1,"method":"tools/list"}', 401);
$mcp('partner', 3, '{"jsonrpc":"2.0","id":"p-1","method":"tools/list"}', 200);
$mcp('switched-off', 4, '{"jsonrpc":"2.0","id":2,"method":"tools/list"}', 200);
$mcp('not-member', 5, '{"jsonrpc":"2.0","id":2.5,"method":"tools/list"}', 200);
$mcp('not-member.garbage', 5, '{not json', 200);
$mcp('get', 1, '', 405, [], 'GET');
$mcp('delete', 1, '', 405, [], 'DELETE');
$mcp('get.guest', null, '', 405, [], 'GET');

// The session an agent opens today (the 2025 protocol, no _meta).
$mcp('initialize', 1, '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-ai","version":"0.1.0"}}}', 200);
$mcp('initialize.old', 1, '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}', 200);
$mcp('initialize.header', 1, '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}', 200, ['MCP-Protocol-Version' => '2025-11-25']);
$mcp('initialize.header-old', 1, '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}', 400, ['MCP-Protocol-Version' => '2024-11-05']);
$mcp('initialize.drafts', 2, '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}', 200);
$mcp('initialized', 1, '{"jsonrpc":"2.0","method":"notifications/initialized"}', 202);
$mcp('ping', 1, '{"jsonrpc":"2.0","id":"ping-1","method":"ping"}', 200);
$mcp('tools', 1, '{"jsonrpc":"2.0","id":2,"method":"tools/list"}', 200);
$mcp('tools.drafts', 2, '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}', 200);
$mcp('tools.page', 1, '{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"per_page":3}}', 200);
$mcp('tools.next', 1, '{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{"per_page":3,"cursor":"'.base64_encode('{"offset":3}').'"}}', 200);
$mcp('tools.last', 1, '{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{"per_page":3,"cursor":"'.base64_encode('{"offset":6}').'"}}', 200);
$mcp('tools.past', 1, '{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{"cursor":"'.base64_encode('{"offset":40}').'"}}', 200);
$mcp('tools.bad-cursor', 1, '{"jsonrpc":"2.0","id":6,"method":"tools/list","params":{"cursor":"nonsense"}}', 200);
$mcp('tools.negative', 1, '{"jsonrpc":"2.0","id":6,"method":"tools/list","params":{"per_page":2,"cursor":"'.base64_encode('{"offset":-4}').'"}}', 200);
$mcp('tools.many', 1, '{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{"per_page":500}}', 200);
$mcp('tools.per-page-text', 1, '{"jsonrpc":"2.0","id":8,"method":"tools/list","params":{"per_page":"2"}}', 500);
$mcp('resources', 1, '{"jsonrpc":"2.0","id":9,"method":"resources/list"}', 200);
$mcp('templates', 1, '{"jsonrpc":"2.0","id":10,"method":"resources/templates/list"}', 200);
$mcp('prompts', 1, '{"jsonrpc":"2.0","id":11,"method":"prompts/list"}', 200);
$mcp('prompts.get', 1, '{"jsonrpc":"2.0","id":12,"method":"prompts/get","params":{"name":"summary"}}', 400);
$mcp('resources.read', 1, '{"jsonrpc":"2.0","id":13,"method":"resources/read","params":{"uri":"file:///devices"}}', 400);
$mcp('completion', 1, '{"jsonrpc":"2.0","id":14,"method":"completion/complete","params":{}}', 404);
$mcp('discover', 1, '{"jsonrpc":"2.0","id":15,"method":"server/discover"}', 200);
$mcp('listen', 1, '{"jsonrpc":"2.0","id":16,"method":"subscriptions/listen"}', 200);
$mcp('unknown', 1, '{"jsonrpc":"2.0","id":17,"method":"tools/destroy"}', 404);
$mcp('notification.unknown', 1, '{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}', 202);
$mcp('call.no-name', 1, '{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"arguments":{}}}', 400);
$mcp('call.unknown', 1, '{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"delete_device","arguments":{}}}', 400);
$mcp('call.arguments-list', 1, '{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"list_sites","arguments":[1]}}', 400);

// What is not a JSON-RPC request.
$mcp('parse', 1, '{"jsonrpc":', 400);
$mcp('empty', 1, '', 400);
$mcp('version', 1, '{"jsonrpc":"1.0","id":21,"method":"ping"}', 400);
$mcp('no-version', 1, '{"id":21,"method":"ping"}', 400);
$mcp('id-null', 1, '{"jsonrpc":"2.0","id":null,"method":"ping"}', 400);
$mcp('id-list', 1, '{"jsonrpc":"2.0","id":[1],"method":"ping"}', 400);
$mcp('method-number', 1, '{"jsonrpc":"2.0","id":22,"method":5}', 400);
$mcp('params-list', 1, '{"jsonrpc":"2.0","id":23,"method":"ping","params":[1,2]}', 400);
$mcp('batch', 1, '[{"jsonrpc":"2.0","id":24,"method":"ping"}]', 400);
$mcp('scalar', 1, '"ping"', 500);
$mcp('notification.no-method', 1, '{"jsonrpc":"2.0"}', 400);
$mcp('notification.params-list', 1, '{"jsonrpc":"2.0","method":"notifications/initialized","params":[1]}', 400);
$mcp('notification.version', 1, '{"method":"notifications/initialized"}', 400);

// The 2026 protocol: each request names its version and the headers mirror the body.
$mcp('latest.tools', 1, '{"jsonrpc":"2.0","id":30,"method":"tools/list","params":{"_meta":'.$latest.'}}', 200, $now('tools/list'));
$mcp('latest.ping', 1, '{"jsonrpc":"2.0","id":31,"method":"ping","params":{"_meta":'.$latest.'}}', 200, $now('ping'));
$mcp('latest.discover', 1, '{"jsonrpc":"2.0","id":32,"method":"server/discover","params":{"_meta":'.$latest.'}}', 200, $now('server/discover'));
$mcp('latest.no-headers', 1, '{"jsonrpc":"2.0","id":33,"method":"tools/list","params":{"_meta":'.$latest.'}}', 400);
$mcp('latest.method-differs', 1, '{"jsonrpc":"2.0","id":34,"method":"tools/list","params":{"_meta":'.$latest.'}}', 400, $now('ping'));
$mcp('latest.version-differs', 1, '{"jsonrpc":"2.0","id":35,"method":"tools/list","params":{"_meta":'.$latest.'}}', 400, ['MCP-Protocol-Version' => '2025-06-18', 'Mcp-Method' => 'tools/list']);
$mcp('latest.no-name', 1, '{"jsonrpc":"2.0","id":36,"method":"tools/call","params":{"name":"list_sites","_meta":'.$latest.'}}', 400, $now('tools/call'));
$mcp('latest.name-differs', 1, '{"jsonrpc":"2.0","id":37,"method":"tools/call","params":{"name":"list_sites","_meta":'.$latest.'}}', 400, $now('tools/call', 'get_overview'));
$mcp('latest.name-encoded', 1, '{"jsonrpc":"2.0","id":38,"method":"tools/call","params":{"name":"delete_device","_meta":'.$latest.'}}', 400, $now('tools/call', '=?base64?'.base64_encode('delete_device').'?='));
$mcp('latest.unsupported', 1, '{"jsonrpc":"2.0","id":39,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2025-06-18","io.modelcontextprotocol/clientCapabilities":{}}}}', 400,
    ['MCP-Protocol-Version' => '2025-06-18', 'Mcp-Method' => 'tools/list']);
$mcp('latest.no-capabilities', 1, '{"jsonrpc":"2.0","id":40,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}', 400, $now('tools/list'));
$mcp('latest.capabilities-list', 1, '{"jsonrpc":"2.0","id":41,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":[1]}}}', 400, $now('tools/list'));
$mcp('latest.initialize', 1, '{"jsonrpc":"2.0","id":42,"method":"initialize","params":{"protocolVersion":"2025-06-18","_meta":'.$latest.'}}', 200, $now('initialize'));
$mcp('latest.notification', 1, '{"jsonrpc":"2.0","method":"notifications/initialized","params":{"_meta":'.$latest.'}}', 202);

// A connection that calls too often: the 121st request in a minute is turned away.
foreach (range(1, 120) as $n) {
    $mcpAgent->sendForm('mcp.busy.warm', 'POST', '/mcp', '{"jsonrpc":"2.0","id":'.$n.',"method":"ping"}',
        ['Accept' => 'application/json, text/event-stream', 'Content-Type' => 'application/json', 'Authorization' => 'Bearer '.$mcpTokens[8]]);
}
unset($examples['mcp.busy.warm']);
$mcp('busy', 8, '{"jsonrpc":"2.0","id":121,"method":"ping"}', 200);
$examples['mcp.busy']['patterned'] = ['error.message' => '^Too many requests from this connection\\. Retry in [0-9]+ seconds\\.$'];
$mcpOrder = array_values(array_diff($mcpOrder, ['mcp.busy']));

$mcpEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('uuid', c.uuid, 'used', c.last_used_at > now() - interval '1 hour',
                'extended', c.expires_at > now() + interval '89 days' and c.expires_at < now() + interval '91 days', 'revoked', c.revoked_at is not null) order by c.uuid)
            from public.agent_connections c where c.uuid::text like '00000000-0000-4000-8000-0000000ac4a%'),
        'tokens', (select json_agg(json_build_object('id', ltrim(t.id, '0'), 'revoked', t.revoked,
                'refresh', (select json_agg(r.revoked) from public.oauth_refresh_tokens r where r.access_token_id = t.id)) order by t.id)
            from public.oauth_access_tokens t where t.client_id::text like '00000000-0000-4000-8000-00000000ac4%'),
        'activity', (select count(*) from public.agent_activity a join public.agent_connections c on c.id = a.agent_connection_id
            where c.uuid::text like '00000000-0000-4000-8000-0000000ac4a%')
    ) as effects
    SQL;
$examples['mcp.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $mcpEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($mcpEffects)->effects)]];
$examples['mcp.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $mcpOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// With agents switched off the endpoint is not there.
$oauthEnv('false', 'true');
$mcp('off', 1, '{"jsonrpc":"2.0","id":1,"method":"ping"}', 404);
$mcp('off.get', 1, '', 404, [], 'GET');
$oauthEnv('true', 'false');

// Put back what was there.
$app = $boot();
DB::statement("delete from public.oauth_refresh_tokens where access_token_id in (select id from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac4%')");
DB::statement("delete from public.oauth_access_tokens where client_id::text like '00000000-0000-4000-8000-00000000ac4%'");
DB::statement("delete from public.agent_activity where agent_connection_id in (select id from public.agent_connections where uuid::text like '00000000-0000-4000-8000-0000000ac4a%')");
DB::statement("delete from public.agent_connections where uuid::text like '00000000-0000-4000-8000-0000000ac4a%'");
DB::statement("delete from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ac4e3'");
DB::statement("delete from public.oauth_clients where id::text like '00000000-0000-4000-8000-00000000ac4%'");
DB::statement("update public.organizations set partner_connections_enabled = false where slug = 'acme-manufacturing'");
DB::statement("update public.organizations set agent_access_enabled = false where slug = 'vault-works'");
DB::statement('delete from public.cache where key like ?', ['%agent-connection:%']);

// Put back what was there.
$app = $boot();
// Agent connections recorded before refer to clients there were: only what this part
// made goes.
foreach (array_reverse($oauthTables) as $table) {
    DB::statement("delete from public.{$table} where id not in (select id from recorded_oauth.{$table})");
}
DB::statement('drop schema recorded_oauth cascade');
foreach (['IOT_AGENTS_ENABLED' => 'false', 'IOT_PARTNER_CONNECTIONS_ENABLED' => 'false', 'IOT_AGENTS_REDIRECT_DOMAINS' => null, 'PASSPORT_PRIVATE_KEY' => null, 'PASSPORT_PUBLIC_KEY' => null] as $variable => $value) {
    if ($value === null) {
        putenv($variable);
        unset($_ENV[$variable], $_SERVER[$variable]);
    } else {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
}

/* ------------------------------------------------------------- support tickets */

// Spec 015: members file tickets in their organization, tag colleagues, reply with
// screenshots and PDFs, and are emailed about what happens; the team is emailed about
// every new ticket and reply. Each request is answered at a time of its own (`at`), so a
// ticket's times and the order of its timeline are the same in both builds, and the
// numbers come from sequences set here, so they are the same too.
$app = $boot();
$ticketStart = Carbon\Carbon::parse('2026-03-02 09:00:00', 'UTC');
$ticketClock = 0;
$ticketTick = static function () use ($ticketStart, &$ticketClock): void {
    $ticketClock += 7;
    Carbon\Carbon::setTestNow($ticketStart->copy()->addSeconds($ticketClock));
};
$ticketSequences = implode(";\n", [
    "select setval('public.support_tickets_id_seq', 4100)",
    "select setval('public.support_ticket_messages_id_seq', 8200)",
    "select setval('public.support_ticket_attachments_id_seq', 8300)",
    "select setval('public.support_ticket_events_id_seq', 8400)",
    "select setval('public.support_ticket_participants_id_seq', 8500)",
    "select setval('public.support_ticket_email_deliveries_id_seq', 8600)",
]);
DB::unprepared($ticketSequences);
$examples['tickets.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ticketSequences, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
DB::table('jobs')->delete();

// Screenshots and PDFs as a browser sends them, and an SVG named like a PNG.
$png = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==');
$pdf = "%PDF-1.4\n%\xE2\xE3\xCF\xD3\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n";
$svg = '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>';
$tickets = '/api/v1/organizations/'.$acme->uuid.'/tickets';
$ticketPath = static fn (int $number, string $rest = ''): string => $tickets.'/'.Ticket::query()->whereKey($number)->value('uuid').$rest;
$clientId = static fn (int $n): string => sprintf('00000000-0000-4000-8000-0000000c%04d', $n);

// A colleague checks what a ticket must be: ten tries in the hour, and the eleventh waits.
$vik = $browser();
$vik->stamp = true;
$ticketTick();
$expect($vik->signIn('tickets.login.viewer', 'viewer@example.test'), 200, 'tickets.login.viewer');
$ticketTick();
$expect($vik->send('tickets.index.empty', 'GET', $tickets), 200, 'tickets.index.empty');
$checks = [
    'empty' => [],
    'invalid' => ['client_id' => 'not-a-uuid', 'type' => 'question', 'title' => 'ab', 'body' => ['x'], 'context' => ['path' => 'devices', 'browser' => 'x'], 'files' => 'none'],
    'context' => ['client_id' => $clientId(1), 'type' => 'bug', 'title' => 'Context checks',
        'context' => ['path' => 'devices', 'user_agent' => str_repeat('u', 501), 'screen' => str_repeat('9', 21), 'time_zone' => ['UTC']]],
    // Text only past ASCII spaces: whether the title's own spaces count is the application's.
    'title' => ['client_id' => $clientId(2), 'type' => 'bug', 'title' => "\u{2003}ab", 'body' => 'Wide space'],
    'title-long' => ['client_id' => $clientId(3), 'type' => 'improvement', 'title' => str_repeat('t', 151), 'body' => str_repeat('b', 10001)],
    'blank' => ['client_id' => $clientId(4), 'type' => 'bug', 'title' => 'Nothing to say', 'body' => '   '],
    'context-list' => ['client_id' => $clientId(5), 'type' => 'bug', 'title' => 'A list', 'context' => ['/devices'], 'body' => 'x'],
];
foreach ($checks as $case => $fields) {
    $ticketTick();
    $expect($vik->send('tickets.store.'.$case, 'POST', $tickets, $fields), 422, 'tickets.store.'.$case);
}
$ticketTick();
$expect($vik->sendMultipart('tickets.store.svg', 'POST', $tickets, [['client_id', $clientId(6)], ['type', 'bug'], ['title', 'A picture']],
    [['files[]', 'shot.png', $png], ['files[]', 'evil.png', $svg]]), 422, 'tickets.store.svg');
$ticketTick();
$expect($vik->sendMultipart('tickets.store.many', 'POST', $tickets, [['client_id', $clientId(7)], ['type', 'bug'], ['title', 'Many pictures']],
    array_map(static fn (int $n): array => ['files[]', "shot-{$n}.png", $png], range(1, 6))), 422, 'tickets.store.many');
$ticketTick();
$expect($vik->sendMultipart('tickets.store.nameless', 'POST', $tickets, [['client_id', $clientId(8)], ['type', 'bug'], ['title', 'A file field of text'], ['files[]', 'not a file']]), 422, 'tickets.store.nameless');
$ticketTick();
$expect($vik->send('tickets.store.throttled', 'POST', $tickets, ['client_id' => $clientId(9), 'type' => 'bug', 'title' => 'One too many', 'body' => 'x']), 429, 'tickets.store.throttled');

$asha = $browser();
$asha->stamp = true;
$asha->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options', 'Content-Security-Policy'];
$ticketTick();
$expect($asha->signIn('tickets.login.admin', 'admin@example.test'), 200, 'tickets.login.admin');
// Filed with its browser's context, a screenshot and a PDF: the team is told.
$filing = [['client_id', $clientId(10)], ['type', 'bug'], ['title', "  Chart   stops\tupdating  "], ['body', "The pump chart froze at 09:00.\nIt came back after a reload.  "],
    ['context[path]', '/organizations/acme/devices'], ['context[user_agent]', 'Mozilla/5.0 (Macintosh)'], ['context[screen]', '1440x900'], ['context[time_zone]', 'America/Toronto']];
$filed = [['files[]', 'chart.png', $png], ['files[]', 'Pump report – March.pdf', $pdf]];
$expect($asha->sendMultipart('tickets.store', 'POST', $tickets, $filing, $filed), 201, 'tickets.store');
$ticketTick();
// The same submission again is the same ticket; the same id for something else is refused.
$expect($asha->sendMultipart('tickets.store.again', 'POST', $tickets, $filing, $filed), 201, 'tickets.store.again');
$ticketTick();
$expect($asha->send('tickets.store.reused', 'POST', $tickets, ['client_id' => $clientId(10), 'type' => 'bug', 'title' => 'Something else', 'body' => 'Another thing.']), 409, 'tickets.store.reused');
$ticketTick();
$expect($asha->send('tickets.store.feature', 'POST', $tickets, ['client_id' => $clientId(11), 'type' => 'feature_request', 'title' => 'Export alerts to CSV',
    'body' => 'For the monthly audit.']), 201, 'tickets.store.feature');
$ticketTick();
$expect($asha->send('tickets.store.improvement', 'POST', $tickets, ['client_id' => $clientId(12), 'type' => 'improvement', 'title' => 'Darker map tiles', 'body' => 'At night.']), 201, 'tickets.store.improvement');
$ticketTick();
$expect($asha->send('tickets.store.declined', 'POST', $tickets, ['client_id' => $clientId(13), 'type' => 'feature_request', 'title' => 'Blink every light', 'body' => 'All of them.']), 201, 'tickets.store.declined');
$ticketTick();
$expect($asha->send('tickets.store.waiting', 'POST', $tickets, ['client_id' => $clientId(14), 'type' => 'bug', 'title' => 'Asked for more', 'body' => 'Which pump?']), 201, 'tickets.store.waiting');

// The team declines one and asks for more on another.
$ticketStatuses = "update public.support_tickets set status = 'declined', closed_at = '2026-03-02 09:05:00+00' where id = 4104;\n"
    ."update public.support_tickets set status = 'needs_info' where id = 4105";
DB::unprepared($ticketStatuses);
$examples['tickets.statuses'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ticketStatuses, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$ticketTick();
$expect($asha->send('tickets.people', 'GET', $ticketPath(4102, '/people')), 200, 'tickets.people');
$ticketTick();
$expect($asha->send('tickets.people.search', 'GET', $ticketPath(4102, '/people?search=VIK')), 200, 'tickets.people.search');
$ticketTick();
$expect($asha->send('tickets.people.invalid', 'GET', $ticketPath(4102, '/people?search[]=x')), 422, 'tickets.people.invalid');
$participant = static fn (int $number, User $user): string => $ticketPath($number, '/participants/'.$user->getKey());
$ticketTick();
$expect($asha->send('tickets.tag.viewer', 'PUT', $participant(4102, $viewer), []), 200, 'tickets.tag.viewer');
$ticketTick();
$expect($asha->send('tickets.tag.again', 'PUT', $participant(4102, $viewer), []), 200, 'tickets.tag.again');
$ticketTick();
$expect($asha->send('tickets.tag.reporter', 'PUT', $participant(4102, $admin), []), 200, 'tickets.tag.reporter');
$ticketTick();
$expect($asha->send('tickets.tag.stranger', 'PUT', $participant(4102, $nobody), []), 422, 'tickets.tag.stranger');
$ticketTick();
$expect($asha->send('tickets.tag.missing', 'PUT', $ticketPath(4102, '/participants/999999'), []), 404, 'tickets.tag.missing');
$ticketTick();
$expect($asha->send('tickets.tag.twostep', 'PUT', $participant(4102, $twoStep), []), 200, 'tickets.tag.twostep');
$ticketTick();
$expect($asha->send('tickets.tag.declined', 'PUT', $participant(4104, $viewer), []), 200, 'tickets.tag.declined');
$ticketTick();
$expect($asha->send('tickets.update.title', 'PATCH', $ticketPath(4102), ['title' => "Export   alerts\tas CSV"]), 200, 'tickets.update.title');
$ticketTick();
$expect($asha->send('tickets.update.same', 'PATCH', $ticketPath(4102), ['title' => 'Export alerts as CSV']), 200, 'tickets.update.same');
$ticketTick();
$expect($asha->send('tickets.update.invalid', 'PATCH', $ticketPath(4102), ['title' => 'ab', 'status' => 'new']), 422, 'tickets.update.invalid');
$ticketTick();
$expect($asha->send('tickets.update.resolve', 'PATCH', $ticketPath(4102), ['status' => 'resolved']), 200, 'tickets.update.resolve');
$ticketTick();
$expect($asha->send('tickets.update.closed', 'PATCH', $ticketPath(4102), ['status' => 'resolved']), 422, 'tickets.update.closed');
$ticketTick();
$expect($asha->send('tickets.reply.declined', 'POST', $ticketPath(4104, '/messages'), ['client_id' => $clientId(20), 'body' => 'Please reconsider.']), 422, 'tickets.reply.declined');
$ticketTick();
$expect($asha->send('tickets.reply.invalid', 'POST', $ticketPath(4105, '/messages'), ['client_id' => 'x', 'body' => str_repeat('b', 10001)]), 422, 'tickets.reply.invalid');
$ticketTick();
// Answering a request for information puts the ticket back in review.
$expect($asha->sendMultipart('tickets.reply.needs-info', 'POST', $ticketPath(4105, '/messages'), [['client_id', $clientId(21)], ['body', 'Pump 02, see the screenshot.']],
    [['files[]', 'pump.png', $png]]), 201, 'tickets.reply.needs-info');
$ticketTick();
$expect($asha->sendMultipart('tickets.reply.again', 'POST', $ticketPath(4105, '/messages'), [['client_id', $clientId(21)], ['body', 'Pump 02, see the screenshot.']]), 201, 'tickets.reply.again');
$ticketTick();
$expect($asha->send('tickets.reply.reused', 'POST', $ticketPath(4105, '/messages'), ['client_id' => $clientId(21), 'body' => 'Something else']), 409, 'tickets.reply.reused');
$ticketTick();
$expect($asha->send('tickets.reply.missing', 'POST', $tickets.'/00000000-0000-4000-8000-0000000c9999/messages', ['client_id' => $clientId(22), 'body' => 'x']), 404, 'tickets.reply.missing');
$attachments = Ticket::query()->whereKey(4101)->firstOrFail()->attachments()->orderBy('id')->get();
$ticketTick();
$expect($asha->send('tickets.attachment.image', 'GET', $ticketPath(4101, '/attachments/'.$attachments[0]->uuid)), 200, 'tickets.attachment.image');
$ticketTick();
$expect($asha->send('tickets.attachment.pdf', 'GET', $ticketPath(4101, '/attachments/'.$attachments[1]->uuid)), 200, 'tickets.attachment.pdf');
$ticketTick();
$expect($asha->send('tickets.attachment.elsewhere', 'GET', $ticketPath(4102, '/attachments/'.$attachments[0]->uuid)), 404, 'tickets.attachment.elsewhere');
$ticketTick();
$expect($asha->send('tickets.attachment.missing', 'GET', $ticketPath(4101, '/attachments/00000000-0000-4000-8000-0000000c9998')), 404, 'tickets.attachment.missing');
foreach (['' => 'all', '?status=open' => 'open', '?status=closed' => 'closed', '?type=bug' => 'bug', '?search=%23'.'4103' => 'number', '?search=CSV' => 'search',
    '?search=4102' => 'number-bare', '?status=bogus&type=question&page=0' => 'invalid', '?page=2' => 'page'] as $query => $case) {
    $ticketTick();
    $expect($asha->send('tickets.index.'.$case, 'GET', $tickets.$query), $case === 'invalid' ? 422 : 200, 'tickets.index.'.$case);
}
$ticketTick();
$expect($asha->send('tickets.show', 'GET', $ticketPath(4101)), 200, 'tickets.show');
$ticketTick();
$expect($asha->send('tickets.summary', 'GET', $tickets.'/summary'), 200, 'tickets.summary');

// A colleague tagged on a ticket: reads, replies, cannot manage it, and leaves.
$ticketTick();
$expect($vik->send('tickets.viewer.summary', 'GET', $tickets.'/summary'), 200, 'tickets.viewer.summary');
$ticketTick();
$expect($vik->send('tickets.viewer.index', 'GET', $tickets), 200, 'tickets.viewer.index');
$ticketTick();
$expect($vik->send('tickets.viewer.show', 'GET', $ticketPath(4102)), 200, 'tickets.viewer.show');
$ticketTick();
$expect($vik->send('tickets.viewer.read.invalid', 'POST', $ticketPath(4102, '/read'), ['sequence' => -1]), 422, 'tickets.viewer.read.invalid');
$ticketTick();
$expect($vik->send('tickets.viewer.read.part', 'POST', $ticketPath(4102, '/read'), ['sequence' => 2]), 204, 'tickets.viewer.read.part');
$ticketTick();
$expect($vik->send('tickets.viewer.summary.part', 'GET', $tickets.'/summary'), 200, 'tickets.viewer.summary.part');
$ticketTick();
$expect($vik->send('tickets.viewer.read', 'POST', $ticketPath(4102, '/read'), []), 204, 'tickets.viewer.read');
$ticketTick();
$expect($vik->send('tickets.viewer.read.behind', 'POST', $ticketPath(4102, '/read'), ['sequence' => 1]), 204, 'tickets.viewer.read.behind');
$ticketTick();
// A reply to a resolved ticket reopens it.
$expect($vik->sendMultipart('tickets.viewer.reply', 'POST', $ticketPath(4102, '/messages'), [['client_id', $clientId(30)], ['body', 'Still needed for April.']]), 201, 'tickets.viewer.reply');
$ticketTick();
$expect($vik->send('tickets.viewer.update', 'PATCH', $ticketPath(4102), ['title' => 'Mine now']), 403, 'tickets.viewer.update');
$ticketTick();
$expect($vik->send('tickets.viewer.people', 'GET', $ticketPath(4102, '/people')), 403, 'tickets.viewer.people');
$ticketTick();
$expect($vik->send('tickets.viewer.tag', 'PUT', $participant(4102, $twoStep), []), 403, 'tickets.viewer.tag');
$ticketTick();
$expect($vik->send('tickets.viewer.untag', 'DELETE', $participant(4102, $twoStep)), 403, 'tickets.viewer.untag');
$ticketTick();
$expect($vik->send('tickets.viewer.declined', 'GET', $ticketPath(4104)), 200, 'tickets.viewer.declined');
$ticketTick();
$expect($vik->send('tickets.viewer.leave', 'DELETE', $participant(4102, $viewer)), 204, 'tickets.viewer.leave');
$ticketTick();
$expect($vik->send('tickets.viewer.gone', 'GET', $ticketPath(4102)), 404, 'tickets.viewer.gone');
$ticketTick();
$expect($vik->send('tickets.viewer.unfiled', 'GET', $ticketPath(4101)), 404, 'tickets.viewer.unfiled');
$ticketTick();
$expect($vik->send('tickets.viewer.leave.again', 'DELETE', $participant(4102, $viewer)), 404, 'tickets.viewer.leave.again');

// The reporter removes a colleague; a ticket named under another organization is not found.
$ticketTick();
$expect($asha->send('tickets.untag', 'DELETE', $participant(4102, $twoStep)), 204, 'tickets.untag');
$ticketTick();
$expect($asha->send('tickets.untag.absent', 'DELETE', $participant(4102, $twoStep)), 404, 'tickets.untag.absent');
$ticketTick();
$expect($asha->send('tickets.elsewhere', 'GET', '/api/v1/organizations/'.$harbour->uuid.'/tickets/'.Ticket::query()->whereKey(4101)->value('uuid')), 404, 'tickets.elsewhere');
$ticketTick();
$expect($asha->send('tickets.show.after', 'GET', $ticketPath(4102)), 200, 'tickets.show.after');

// Someone outside the organization, and the team, who files nothing here as a member does.
$nora = $browser();
$ticketTick();
$expect($nora->signIn('tickets.login.nobody', 'nobody@example.test'), 200, 'tickets.login.nobody');
$ticketTick();
$expect($nora->send('tickets.outsider', 'GET', $tickets), 403, 'tickets.outsider');
$ticketTick();
$expect($nora->send('tickets.outsider.missing', 'GET', $tickets.'/00000000-0000-4000-8000-0000000c9999'), 404, 'tickets.outsider.missing');
// Cara, on the team with her second step, files nothing in an organization she is not
// in, sees none of its tickets in the people's list and opens none by its path.
$cara = $browser();
$cara->stamp = true;
$ticketTick();
$expect($cara->signIn('tickets.login.chief', $chief->email), 202, 'tickets.login.chief');
$ticketTick();
$expect($cara->send('tickets.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'tickets.login.chief.two-step');
$ticketTick();
$expect($cara->send('tickets.super.store', 'POST', $tickets, ['client_id' => $clientId(40), 'type' => 'bug', 'title' => 'From the team', 'body' => 'Hello.']), 403, 'tickets.super.store');
$ticketTick();
$expect($cara->send('tickets.super.index', 'GET', $tickets), 200, 'tickets.super.index');
$ticketTick();
$expect($cara->send('tickets.super.show', 'GET', $ticketPath(4101)), 404, 'tickets.super.show');
// The team's queue in the admin app: super administrators only, and a ticket that is not
// there is not found for anyone.
$adminTickets = '/api/v1/admin/tickets';
$adminTicket = static fn (int $number, string $rest = ''): string => $adminTickets.'/'.Ticket::query()->whereKey($number)->value('uuid').$rest;
$revisionOf = static fn (int $number): int => (int) Ticket::query()->whereKey($number)->value('revision');
foreach (['index' => $adminTickets, 'summary' => $adminTickets.'/summary', 'assignees' => $adminTickets.'/assignees', 'show' => $adminTicket(4101)] as $case => $path) {
    $ticketTick();
    $expect($asha->send('adminTickets.forbidden.'.$case, 'GET', $path), 403, 'adminTickets.forbidden.'.$case);
}
$ticketTick();
$expect($asha->send('adminTickets.forbidden.missing', 'GET', $adminTickets.'/00000000-0000-4000-8000-0000000c9999'), 404, 'adminTickets.forbidden.missing');
$ticketTick();
$expect($asha->send('adminTickets.forbidden.update', 'PATCH', $adminTicket(4101), ['revision' => 1, 'priority' => 'urgent']), 403, 'adminTickets.forbidden.update');
$ticketTick();
$expect($asha->send('adminTickets.forbidden.destroy', 'DELETE', $adminTicket(4101)), 403, 'adminTickets.forbidden.destroy');
$cara->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options', 'Content-Security-Policy'];
$ticketTick();
$expect($cara->send('adminTickets.summary', 'GET', $adminTickets.'/summary'), 200, 'adminTickets.summary');
$ticketTick();
$expect($cara->send('adminTickets.assignees', 'GET', $adminTickets.'/assignees'), 200, 'adminTickets.assignees');
foreach (['' => 'open', '?state=closed' => 'closed', '?state=all' => 'all', '?status[]=declined&status[]=new' => 'statuses', '?type=bug' => 'bug',
    '?priority=normal' => 'priority', '?organization='.$acme->uuid => 'organization', '?assignee=none' => 'unassigned', '?awaiting=1' => 'awaiting',
    '?search=CSV' => 'search', '?search=%23'.'4101&state=all' => 'number', '?page=2' => 'page',
    '?state=later&status=new&type=question&priority=soon&organization=acme&assignee=you&awaiting=maybe&page=0' => 'invalid'] as $query => $case) {
    $ticketTick();
    $expect($cara->send('adminTickets.index.'.$case, 'GET', $adminTickets.$query), $case === 'invalid' ? 422 : 200, 'adminTickets.index.'.$case);
}
$ticketTick();
$expect($cara->send('adminTickets.show', 'GET', $adminTicket(4101)), 200, 'adminTickets.show');
$ticketTick();
$expect($cara->send('adminTickets.show.missing', 'GET', $adminTickets.'/00000000-0000-4000-8000-0000000c9999'), 404, 'adminTickets.show.missing');
$ticketTick();
$expect($cara->send('adminTickets.people', 'GET', $adminTicket(4101, '/people')), 200, 'adminTickets.people');
$ticketTick();
$expect($cara->send('adminTickets.people.search', 'GET', $adminTicket(4101, '/people?search=VIK')), 200, 'adminTickets.people.search');
$ticketTick();
$expect($cara->send('adminTickets.read.invalid', 'POST', $adminTicket(4101, '/read'), ['sequence' => -1]), 422, 'adminTickets.read.invalid');
$ticketTick();
$expect($cara->send('adminTickets.read.part', 'POST', $adminTicket(4101, '/read'), ['sequence' => 1]), 204, 'adminTickets.read.part');
$ticketTick();
$expect($cara->send('adminTickets.read', 'POST', $adminTicket(4101, '/read'), []), 204, 'adminTickets.read');
$ticketTick();
$expect($cara->send('adminTickets.read.behind', 'POST', $adminTicket(4105, '/read'), ['sequence' => 0]), 204, 'adminTickets.read.behind');
$ticketTick();
$expect($cara->send('adminTickets.index.read', 'GET', $adminTickets), 200, 'adminTickets.index.read');

// Changes go under the revision the page showed.
$ticketTick();
$expect($cara->send('adminTickets.update.invalid', 'PATCH', $adminTicket(4101), ['status' => 'done', 'priority' => 'soon', 'type' => 'question', 'title' => 'ab', 'assignee_id' => $admin->getKey()]), 422, 'adminTickets.update.invalid');
$ticketTick();
$expect($cara->send('adminTickets.update.stale', 'PATCH', $adminTicket(4101), ['revision' => $revisionOf(4101) + 5, 'priority' => 'high']), 409, 'adminTickets.update.stale');
$ticketTick();
$expect($cara->send('adminTickets.update', 'PATCH', $adminTicket(4101), ['revision' => $revisionOf(4101), 'status' => 'in_progress', 'priority' => 'high',
    'assignee_id' => $chief->getKey()]), 200, 'adminTickets.update');
$ticketTick();
$expect($cara->send('adminTickets.update.internal', 'PATCH', $adminTicket(4103), ['revision' => $revisionOf(4103), 'priority' => 'low', 'assignee_id' => $chief->getKey()]), 200, 'adminTickets.update.internal');
$ticketTick();
$expect($cara->send('adminTickets.update.title', 'PATCH', $adminTicket(4103), ['revision' => $revisionOf(4103), 'title' => "Darker   map\ttiles at night", 'type' => 'feature_request',
    'assignee_id' => null]), 200, 'adminTickets.update.title');
$ticketTick();
$expect($cara->send('adminTickets.update.same', 'PATCH', $adminTicket(4103), ['revision' => $revisionOf(4103), 'type' => 'feature_request', 'priority' => 'low']), 200, 'adminTickets.update.same');
$ticketTick();
$expect($cara->send('adminTickets.update.closed', 'PATCH', $adminTicket(4105), ['revision' => $revisionOf(4105), 'status' => 'resolved']), 200, 'adminTickets.update.closed');

// Replies and internal notes, one with a status change in the same action.
$ticketTick();
$expect($cara->send('adminTickets.message.invalid', 'POST', $adminTicket(4101, '/messages'), ['client_id' => 'x', 'internal' => 'maybe', 'status' => 'done']), 422, 'adminTickets.message.invalid');
$ticketTick();
$expect($cara->send('adminTickets.message.revisionless', 'POST', $adminTicket(4101, '/messages'), ['client_id' => $clientId(50), 'body' => 'x', 'status' => 'planned']), 422, 'adminTickets.message.revisionless');
$ticketTick();
$expect($cara->sendMultipart('adminTickets.message.note', 'POST', $adminTicket(4101, '/messages'), [['client_id', $clientId(51)], ['body', 'Reproduced on staging.'], ['internal', '1']],
    [['files[]', 'trace.pdf', $pdf]]), 201, 'adminTickets.message.note');
$ticketTick();
$expect($cara->sendMultipart('adminTickets.message.note.again', 'POST', $adminTicket(4101, '/messages'), [['client_id', $clientId(51)], ['body', 'Reproduced on staging.'], ['internal', '1']]), 201, 'adminTickets.message.note.again');
$ticketTick();
$expect($cara->send('adminTickets.message.note.status', 'POST', $adminTicket(4101, '/messages'), ['client_id' => $clientId(52), 'body' => 'Fix scheduled.', 'internal' => true,
    'status' => 'planned', 'revision' => $revisionOf(4101)]), 201, 'adminTickets.message.note.status');
$ticketTick();
$expect($cara->send('adminTickets.message.stale', 'POST', $adminTicket(4101, '/messages'), ['client_id' => $clientId(53), 'body' => 'x', 'status' => 'resolved', 'revision' => 1]), 409, 'adminTickets.message.stale');
$ticketTick();
$expect($cara->send('adminTickets.message', 'POST', $adminTicket(4101, '/messages'), ['client_id' => $clientId(54), 'body' => 'Which browser were you using?', 'status' => 'needs_info',
    'revision' => $revisionOf(4101)]), 201, 'adminTickets.message');
$ticketTick();
$expect($cara->send('adminTickets.message.same-status', 'POST', $adminTicket(4101, '/messages'), ['client_id' => $clientId(55), 'body' => 'Any news?', 'status' => 'needs_info',
    'revision' => 1]), 201, 'adminTickets.message.same-status');
$ticketTick();
$expect($cara->send('adminTickets.message.declined', 'POST', $adminTicket(4104, '/messages'), ['client_id' => $clientId(56), 'body' => 'Thanks for the idea.']), 201, 'adminTickets.message.declined');
$ticketTick();
$expect($cara->send('adminTickets.message.reused', 'POST', $adminTicket(4104, '/messages'), ['client_id' => $clientId(56), 'body' => 'Something else.']), 409, 'adminTickets.message.reused');

// Files, internal notes' included, and only of this ticket.
$note = Ticket::query()->whereKey(4101)->firstOrFail()->attachments()->orderByDesc('id')->firstOrFail();
$ticketTick();
$expect($cara->send('adminTickets.attachment.note', 'GET', $adminTicket(4101, '/attachments/'.$note->uuid)), 200, 'adminTickets.attachment.note');
$ticketTick();
$expect($cara->send('adminTickets.attachment.image', 'GET', $adminTicket(4101, '/attachments/'.$attachments[0]->uuid)), 200, 'adminTickets.attachment.image');
$ticketTick();
$expect($cara->send('adminTickets.attachment.elsewhere', 'GET', $adminTicket(4102, '/attachments/'.$note->uuid)), 404, 'adminTickets.attachment.elsewhere');
$ticketTick();
$expect($cara->send('adminTickets.attachment.missing', 'GET', $adminTicket(4101, '/attachments/00000000-0000-4000-8000-0000000c9998')), 404, 'adminTickets.attachment.missing');
$ticketTick();
$expect($asha->send('tickets.attachment.internal', 'GET', $ticketPath(4101, '/attachments/'.$note->uuid)), 404, 'tickets.attachment.internal');
$ticketTick();
$expect($asha->send('tickets.show.team', 'GET', $ticketPath(4101)), 200, 'tickets.show.team');

// The team tags and removes people, and deletes a ticket for good.
$adminParticipant = static fn (int $number, string $user): string => $adminTicket($number, '/participants/'.$user);
$ticketTick();
$expect($cara->send('adminTickets.tag', 'PUT', $adminParticipant(4101, (string) $viewer->getKey()), []), 200, 'adminTickets.tag');
$ticketTick();
$expect($cara->send('adminTickets.tag.stranger', 'PUT', $adminParticipant(4101, (string) $nobody->getKey()), []), 422, 'adminTickets.tag.stranger');
$ticketTick();
$expect($cara->send('adminTickets.tag.missing', 'PUT', $adminParticipant(4101, '999999'), []), 404, 'adminTickets.tag.missing');
$ticketTick();
$expect($asha->send('adminTickets.forbidden.tag', 'PUT', $adminParticipant(4101, (string) $viewer->getKey()), []), 403, 'adminTickets.forbidden.tag');
$ticketTick();
$expect($cara->send('adminTickets.untag', 'DELETE', $adminParticipant(4101, (string) $viewer->getKey())), 200, 'adminTickets.untag');
$ticketTick();
$expect($cara->send('adminTickets.untag.absent', 'DELETE', $adminParticipant(4101, (string) $viewer->getKey())), 404, 'adminTickets.untag.absent');
$ticketTick();
$expect($cara->send('adminTickets.destroy', 'DELETE', $adminTicket(4103)), 204, 'adminTickets.destroy');
$ticketTick();
$expect($cara->send('adminTickets.destroy.files', 'DELETE', $adminTicket(4105)), 204, 'adminTickets.destroy.files');
$ticketTick();
$expect($cara->send('adminTickets.destroy.again', 'DELETE', $adminTickets.'/00000000-0000-4000-8000-0000000c9999'), 404, 'adminTickets.destroy.again');
$ticketTick();
$expect($cara->send('adminTickets.index.after', 'GET', $adminTickets.'?state=all'), 200, 'adminTickets.index.after');
$ticketTick();
$expect($cara->send('adminTickets.summary.after', 'GET', $adminTickets.'/summary'), 200, 'adminTickets.summary.after');
$guestTickets = $browser();
$guestTickets->send('tickets.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guestTickets->send('tickets.guest', 'GET', $tickets), 401, 'tickets.guest');

// The emails: each queued delivery, in order, as the alerts worker sends it. Vik's address
// was never confirmed, so Vik's emails are cancelled.
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
$ticketTick();
foreach (DB::table('jobs')->where('queue', 'alerts')->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['tickets.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => app('mail.manager')->mailer('array')->getSymfonyTransport()->messages()
        ->map(function ($sent): array {
            $email = $sent->getOriginalMessage();

            return [
                'from' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getFrom()),
                'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getTo()),
                'subject' => $email->getSubject(),
                'text' => $email->getTextBody(),
                'html' => $email->getHtmlBody(),
                'message_id' => $email->getHeaders()->get('Message-ID')?->getBodyAsString(),
                'references' => $email->getHeaders()->get('References')?->getBodyAsString(),
                'in_reply_to' => $email->getHeaders()->get('In-Reply-To')?->getBodyAsString(),
            ];
        })->values()->all()]];
config(['mail.default' => 'log']);
app('mail.manager')->forgetMailers();
Carbon\Carbon::setTestNow();

$ticketEffects = <<<'SQL'
    select json_build_object(
        'tickets', (select json_agg(json_build_object('number', t.id, 'organization', o.slug, 'reporter', r.email, 'client_id', t.client_id, 'type', t.type, 'title', t.title,
            'status', t.status, 'priority', t.priority, 'assignee', t.assignee_id, 'context', t.context::text, 'revision', t.revision, 'awaiting_team', t.awaiting_team,
            'last_activity_at', t.last_activity_at, 'last_public_activity_at', t.last_public_activity_at, 'last_public_actor', (select email from public.users where id = t.last_public_actor_id),
            'sequence', t.sequence, 'public_sequence', t.public_sequence, 'closed_at', t.closed_at, 'created_at', t.created_at, 'updated_at', t.updated_at) order by t.id)
            from public.support_tickets t left join public.organizations o on o.id = t.organization_id join public.users r on r.id = t.reporter_id),
        'messages', (select json_agg(json_build_object('id', m.id, 'ticket', m.ticket_id, 'author', u.email, 'body', m.body, 'internal', m.internal, 'from_team', m.from_team,
            'client_id', m.client_id, 'created_at', m.created_at) order by m.id) from public.support_ticket_messages m join public.users u on u.id = m.author_id),
        'attachments', (select json_agg(json_build_object('id', a.id, 'ticket', a.ticket_id, 'message', a.message_id, 'name', a.name, 'mime', a.mime, 'size', a.size,
            'path', regexp_replace(a.path, '[0-9a-f-]{36}', 'uuid', 'g'), 'uuid_in_path', a.path like 'support/' || t.uuid || '/' || a.uuid || '.%', 'created_at', a.created_at) order by a.id)
            from public.support_ticket_attachments a join public.support_tickets t on t.id = a.ticket_id),
        'events', (select json_agg(json_build_object('id', e.id, 'ticket', e.ticket_id, 'actor', u.email, 'kind', e.kind, 'from', e.from::text, 'to', e.to::text, 'internal', e.internal,
            'cause', e.cause, 'message', e.message_id, 'created_at', e.created_at) order by e.id) from public.support_ticket_events e left join public.users u on u.id = e.actor_id),
        'participants', (select json_agg(json_build_object('id', p.id, 'ticket', p.ticket_id, 'user', u.email, 'added_by', (select email from public.users where id = p.added_by),
            'created_at', p.created_at) order by p.id) from public.support_ticket_participants p join public.users u on u.id = p.user_id),
        'reads', (select json_agg(json_build_object('ticket', x.ticket_id, 'user', u.email, 'sequence', x.sequence, 'public_sequence', x.public_sequence, 'read_at', x.read_at)
            order by x.ticket_id, u.email) from public.support_ticket_reads x join public.users u on u.id = x.user_id),
        'deliveries', (select json_agg(json_build_object('id', d.id, 'ticket', d.ticket_id, 'user', u.email, 'action_key', d.action_key, 'audience', d.audience, 'kind', d.kind,
            'message', d.message_id, 'event', d.event_id, 'status', d.status, 'sent_at', d.sent_at, 'created_at', d.created_at, 'updated_at', d.updated_at) order by d.id)
            from public.support_ticket_email_deliveries d join public.users u on u.id = d.user_id),
        'activity', (select json_agg(json_build_object('event', a.event, 'log', a.log_name, 'description', a.description, 'subject_type', a.subject_type, 'subject_id', a.subject_id,
            'subject_uuid', a.subject_uuid::text ~ '^[0-9a-f-]{36}$', 'subject_name', a.subject_name, 'causer_type', a.causer_type, 'causer', (select email from public.users where id = a.causer_id),
            'organization', (select slug from public.organizations where id = a.organization_id), 'changes', a.attribute_changes, 'properties', a.properties,
            'created_at', a.created_at, 'updated_at', a.updated_at) order by a.id) from public.activity_log a where a.event like 'support.%')
    )::text as effects
    SQL;
$examples['tickets.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ticketEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($ticketEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Put back what was there: the tickets go with their messages, files and deliveries.
$app = $boot();
foreach (Ticket::query()->pluck('uuid') as $uuid) {
    Illuminate\Support\Facades\Storage::disk('local')->deleteDirectory('support/'.$uuid);
}
DB::table('support_tickets')->delete();
DB::table('activity_log')->where('event', 'like', 'support.%')->delete();
DB::table('jobs')->delete();

/* ------------------------------------------- the portal's geofences and maps */

require __DIR__.'/record-examples-geospatial.php';

/* ------------------------------------------------------------- keeping them */

$app = $boot();
DB::statement('create schema if not exists api_go_test');
// json, not jsonb: a request is sent again with its keys in the order PHP read them.
DB::statement('create table api_go_test.examples (name text primary key, example json not null)');
foreach ($examples as $name => $example) {
    DB::table('api_go_test.examples')->insert(['name' => $name, 'example' => json_encode($example, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)]);
}
// The cast's sessions and guesses belong to the recording, not to the tests.
DB::table('sessions')->delete();
DB::table('cache')->delete();
// The kept sign-in stays: a test ends it with the cookie recorded beside it.

echo 'recorded '.count($examples)." examples\n";
