<?php

declare(strict_types=1);

/*
 * Firmware kits and connection settings (spec 041, Part 13f-2): a direct device's and a
 * gateway's settings, alone or with a starter, and the refusals on the way. Run by
 * record-examples.php, in its scope.
 *
 * Broker-admin is the faked runtime, answering what each step gives it; the MQTT
 * endpoint and CA are the test CA in contracts/. The fixtures are SQL a test runs again
 * (`firmware-kits.setup`), with sealed gateway passwords. Each request is a minute after
 * the one before, so the `throttle:10,1` the downloads share never answers 429.
 * Everything is taken away again at the end, the people's throttle counts included.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$kitsStart = Carbon\Carbon::parse('2026-03-12 09:00:00', 'UTC');
$kitsClock = 0;
$kitsTick = static function () use ($kitsStart, &$kitsClock): void {
    $kitsClock += 61;
    Carbon\Carbon::setTestNow($kitsStart->copy()->addSeconds($kitsClock));
};
$kitsEnvironment = [
    'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789',
    'DEVICE_MQTT_PUBLIC_URL' => 'ssl://mqtt.example.test:8883', 'DEVICE_MQTT_CA_FILE' => dirname(__DIR__, 3).'/contracts/firmware/fixtures/settings/test-ca.crt',
];
foreach ($kitsEnvironment as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}

$kitsSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line public.sparkplug_gateways := (select g from public.sparkplug_gateways g where g.edge_node_id = 'line-1' and g.organization_id = acme);
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_at, updated_at, deleted_at) values
            (992301, '00000000-0000-4000-8000-0000000f2301', acme, 'kit-meter', 'Kit meter', 'published', 2, 3, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992302, '00000000-0000-4000-8000-0000000f2302', acme, 'kit-valve', 'Kit valve', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992303, '00000000-0000-4000-8000-0000000f2303', acme, 'kit-cabinet', 'Kit cabinet', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992304, '00000000-0000-4000-8000-0000000f2304', acme, 'kit-gone', 'Kit gone', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-02 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (992311, '00000000-0000-4000-8000-0000000f2311', 992301, 1, repeat('1', 64), '{"profile": {"code": "kit-meter", "name": "Kit meter", "revision": 1}, "parameters": [
                {"key": "flow", "label": "Flow", "kind": "measurement", "data_type": "number", "unit": "L/min", "reports_state": true, "accepts_command": false},
                {"key": "valve", "label": "Valve", "kind": "state", "data_type": "boolean", "unit": null, "reports_state": true, "accepts_command": true},
                {"key": "ratio", "label": "Ratio", "kind": "derived", "data_type": "number", "reports_state": true, "accepts_command": false},
                {"key": "note", "label": "Note", "kind": "state", "data_type": "string", "reports_state": false, "accepts_command": true}]}',
                'retired', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992312, '00000000-0000-4000-8000-0000000f2312', 992301, 2, repeat('2', 64), '{"profile": {"code": "kit-meter", "name": "Kit meter", "revision": 2}, "parameters": [
                {"key": "flow", "label": "Flow", "kind": "measurement", "data_type": "number", "unit": "m³/h", "reports_state": true, "accepts_command": false},
                {"key": "pressure", "label": "Pressure", "kind": "measurement", "data_type": "number", "unit": "bar", "reports_state": true, "accepts_command": false}]}',
                'active', '2026-03-02 10:00:00+00', '2026-03-02 10:00:00+00', '2026-03-02 10:00:00+00'),
            (992321, '00000000-0000-4000-8000-0000000f2321', 992302, 1, repeat('3', 64), '{"profile": {"code": "kit-valve", "name": "Kit valve", "revision": 1}, "parameters": [
                {"key": "open", "label": "Open", "kind": "state", "data_type": "boolean", "reports_state": true, "accepts_command": true}]}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992331, '00000000-0000-4000-8000-0000000f2331', 992303, 1, repeat('4', 64), '{"profile": {"code": "kit-cabinet", "name": "Kit cabinet", "revision": 1}, "parameters": [
                {"key": "uptime", "label": "Uptime", "kind": "measurement", "data_type": "integer", "unit": "s", "reports_state": true},
                {"key": "door", "label": "Door", "kind": "state", "data_type": "boolean", "reports_state": true}]}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992341, '00000000-0000-4000-8000-0000000f2341', 992304, 1, repeat('5', 64), '{"profile": {"code": "kit-gone", "name": "Kit gone", "revision": 1}, "parameters": []}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at) values
            (992351, '00000000-0000-4000-8000-0000000f2351', acme, 'Kit broker', 'kit-group', 'kit-host', 'kit-host-user', ':connectionPassword', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992352, '00000000-0000-4000-8000-0000000f2352', acme, 'Failed broker', 'kit-failed', 'kit-failed-host', 'kit-failed-user', ':connectionPassword', 'failed', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992353, '00000000-0000-4000-8000-0000000f2353', harbour, 'Harbour kit broker', 'harbour-kit', 'harbour-kit-host', 'harbour-kit-user', ':connectionPassword', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        insert into public.sparkplug_gateways select made.*
            from (values
                (992361, '00000000-0000-4000-8000-0000000f2361', acme, 992351, 'kit-gw-1', 'Kit gateway', 'kit-gw-1-user', ':gatewayPassword',
                    jsonb_build_object('format', 1, 'target', 'linux', 'node_profile_uuid', '00000000-0000-4000-8000-0000000f2303',
                        'device_profile_uuids', jsonb_build_array('00000000-0000-4000-8000-0000000f2301', '00000000-0000-4000-8000-0000000f2304', '00000000-0000-4000-8000-0000000f23ff'))),
                (992362, '00000000-0000-4000-8000-0000000f2362', acme, 992351, 'kit-gw-2', 'Bare gateway', null, null, null),
                (992363, '00000000-0000-4000-8000-0000000f2363', acme, 992352, 'kit-gw-3', 'Unready gateway', 'kit-gw-3-user', ':gatewayPassword', null),
                (992364, '00000000-0000-4000-8000-0000000f2364', acme, 992351, 'kit-gw-4', 'Adapter gateway', 'kit-gw-4-user', ':gatewayPassword', null),
                (992365, '00000000-0000-4000-8000-0000000f2365', acme, 992351, 'kit-gw-5', 'Fresh gateway', 'kit-gw-5-user', ':gatewayPassword', null),
                (992366, '00000000-0000-4000-8000-0000000f2366', acme, 992351, 'kit-direct-1', 'Direct node', 'kit-direct-1-user', ':directPassword', null),
                (992367, '00000000-0000-4000-8000-0000000f2367', acme, 992351, 'kit-direct-3', 'Unprovisioned node', 'kit-direct-3-user', ':directPassword', null),
                (992368, '00000000-0000-4000-8000-0000000f2368', acme, 992351, 'kit-direct-2', 'Applied node', 'kit-direct-2-user', ':directPassword', null),
                (992370, '00000000-0000-4000-8000-0000000f2370', acme, 992351, 'kit-direct-4', 'Archived node', 'kit-direct-4-user', ':directPassword', null),
                (992369, '00000000-0000-4000-8000-0000000f2369', harbour, 992353, 'harbour-kit-gw', 'Harbour gateway', 'harbour-kit-user', ':gatewayPassword', null)
            ) as g (id, uuid, organization, connection, edge, name, username, password, selection)
            cross join lateral jsonb_populate_record(line, jsonb_build_object('id', g.id, 'uuid', g.uuid, 'organization_id', g.organization,
                'sparkplug_connection_id', g.connection, 'edge_node_id', g.edge, 'name', g.name, 'username', g.username, 'password', g.password,
                'firmware_selection', g.selection, 'created_at', '2026-03-01 10:00:00+00', 'updated_at', '2026-03-01 10:00:00+00')) made;
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at, sparkplug_gateway_id)
            values (992391, '00000000-0000-4000-8000-0000000f2391', acme, 992321, 'Kit decoder', 'export default () => ({})', '[]', '{"type": "platform"}', asha,
                '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', 992364);

        insert into public.devices select made.*
            from (values
                (992371, '00000000-0000-4000-8000-0000000f2371', acme, 'kit-direct-1', 'Kit direct "one" ??/', 'active', null),
                (992372, '00000000-0000-4000-8000-0000000f2372', acme, 'kit-direct-2', 'Kit direct two', 'active', '00000000-0000-4000-8000-0000000f2381'),
                (992373, '00000000-0000-4000-8000-0000000f2373', acme, 'kit-direct-3', 'Kit direct three', 'active', null),
                (992374, '00000000-0000-4000-8000-0000000f2374', acme, 'kit-direct-4', 'Kit direct archived', 'archived', null),
                (992375, '00000000-0000-4000-8000-0000000f2375', acme, 'kit-behind-5', 'Kit behind a gateway', 'active', null),
                (992376, '00000000-0000-4000-8000-0000000f2376', acme, 'kit-plain-6', 'Kit plain', 'active', null),
                (992377, '00000000-0000-4000-8000-0000000f2377', harbour, 'kit-harbour-7', 'Kit harbour', 'active', null)
            ) as d (id, uuid, organization, code, name, lifecycle, applied)
            cross join lateral jsonb_populate_record(pump, jsonb_build_object('id', d.id, 'uuid', d.uuid, 'organization_id', d.organization,
                'code', d.code, 'name', d.name, 'lifecycle', d.lifecycle, 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null,
                'applied_configuration_uuid', d.applied, 'desired_configuration_uuid', d.applied, 'last_applied_configuration_uuid', d.applied)) made;
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (992381, '00000000-0000-4000-8000-0000000f2381', 992372, 992312, 1, repeat('a', 64), '{}', '2026-03-02 11:00:00+00');
        insert into public.device_onboardings (id, uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id, mode, request_hash, provisioned_at, created_at, updated_at) values
            (992401, '00000000-0000-4000-8000-0000000f2401', acme, 992371, 992366, 992311, 'direct', repeat('b', 64), '2026-03-02 12:00:00', '2026-03-02 12:00:00', '2026-03-02 12:00:00'),
            (992402, '00000000-0000-4000-8000-0000000f2402', acme, 992372, 992368, 992311, 'direct', repeat('c', 64), '2026-03-02 12:00:00', '2026-03-02 12:00:00', '2026-03-02 12:00:00'),
            (992403, '00000000-0000-4000-8000-0000000f2403', acme, 992373, 992367, 992311, 'direct', repeat('d', 64), null, '2026-03-02 12:00:00', '2026-03-02 12:00:00'),
            (992404, '00000000-0000-4000-8000-0000000f2404', acme, 992374, 992370, 992311, 'direct', repeat('e', 64), '2026-03-02 12:00:00', '2026-03-02 12:00:00', '2026-03-02 12:00:00'),
            (992405, '00000000-0000-4000-8000-0000000f2405', acme, 992375, 992361, 992321, 'gateway', repeat('f', 64), '2026-03-02 12:00:00', '2026-03-02 12:00:00', '2026-03-02 12:00:00');
    end
    $$;
    SQL, [
    ':connectionPassword' => $sealed('recorded-connection-password'),
    ':gatewayPassword' => $sealed('recorded-gateway-password-0123'),
    ':directPassword' => $sealed('recorded-direct-"password"?'),
]);
DB::unprepared($kitsSetup);
$examples['firmware-kits.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $kitsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$kitsOrder = [];
$kitsBroker = static fn (int $status = 200): array => [['status' => $status, 'body' => $status === 200 ? '{"ok":true}' : '{"error":"down"}']];
$kitsStep = static function (object $who, string $name, string $path, ?array $body, int $status, array $broker = []) use (&$kitsOrder, &$examples, $kitsTick, $expect): void {
    $kitsTick();
    $who->runtimeAnswers = $broker;
    try {
        $expect($who->send("firmware-kits.{$name}", 'POST', $path, $body), $status, "firmware-kits.{$name}");
    } finally {
        $who->runtimeAnswers = [];
    }
    if ($status === 200) {
        $examples["firmware-kits.{$name}"]['patterned'] = ['data.archive_base64' => '^UEsDB[A-Za-z0-9+/=]+$'];
    }
    $kitsOrder[] = "firmware-kits.{$name}";
};
$kitsOrganization = '/api/v1/organizations/'.$acme->uuid;
$kitDevice = static fn (string $suffix, string $what): string => $kitsOrganization.'/devices/00000000-0000-4000-8000-0000000f2'.$suffix.'/'.$what;
$kitGateway = static fn (string $suffix, string $what): string => $kitsOrganization.'/gateways/00000000-0000-4000-8000-0000000f2'.$suffix.'/'.$what;
$kitArtifact = static fn (string $suffix): string => '00000000-0000-4000-8000-0000000f2'.$suffix;

$kitsAsha = $browser();
$kitsAsha->stamp = true;
$kitsTick();
$expect($kitsAsha->signIn('firmware-kits.login.admin', $admin->email), 200, 'firmware-kits.login.admin');
$kitsVik = $browser();
$kitsVik->stamp = true;
$kitsTick();
$expect($kitsVik->signIn('firmware-kits.login.viewer', $viewer->email), 200, 'firmware-kits.login.viewer');

// A direct device's settings: its connection kit is in them.
$kitsStep($kitsAsha, 'device.settings', $kitDevice('371', 'connection-settings'), null, 200);
$kitsStep($kitsAsha, 'device.settings.applied', $kitDevice('372', 'connection-settings'), null, 200);
$kitsStep($kitsAsha, 'device.settings.unprovisioned', $kitDevice('373', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'device.settings.archived', $kitDevice('374', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'device.settings.behind', $kitDevice('375', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'device.settings.none', $kitDevice('376', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'device.settings.elsewhere', $kitDevice('377', 'connection-settings'), null, 404);
$kitsStep($kitsAsha, 'device.settings.unknown', $kitDevice('3ff', 'connection-settings'), null, 404);
// A gateway's settings: broker-admin gives it its access first.
$kitsStep($kitsAsha, 'gateway.settings', $kitGateway('361', 'connection-settings'), null, 200, $kitsBroker());
$kitsStep($kitsAsha, 'gateway.settings.no-credentials', $kitGateway('362', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'gateway.settings.not-ready', $kitGateway('363', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'gateway.settings.adapter', $kitGateway('364', 'connection-settings'), null, 422);
$kitsStep($kitsAsha, 'gateway.settings.broker-down', $kitGateway('365', 'connection-settings'), null, 503, $kitsBroker(500));
$kitsStep($kitsAsha, 'gateway.settings.elsewhere', $kitGateway('369', 'connection-settings'), null, 404);
$kitsStep($kitsAsha, 'gateway.settings.unknown', $kitGateway('3ff', 'connection-settings'), null, 404);
// A direct device's kit: its applied revision, else the onboarding's.
$kitsStep($kitsAsha, 'device.kit', $kitDevice('371', 'firmware-kit'), ['target' => 'linux'], 200);
$kitsStep($kitsAsha, 'device.kit.applied', $kitDevice('372', 'firmware-kit'), ['target' => 'esp32-esp-idf'], 200);
$kitsStep($kitsAsha, 'device.kit.no-target', $kitDevice('371', 'firmware-kit'), [], 422);
$kitsStep($kitsAsha, 'device.kit.unknown-target', $kitDevice('371', 'firmware-kit'), ['target' => 'arduino'], 422);
$kitsStep($kitsAsha, 'device.kit.behind', $kitDevice('375', 'firmware-kit'), ['target' => 'linux'], 422);
$kitsStep($kitsAsha, 'device.kit.none', $kitDevice('376', 'firmware-kit'), ['target' => 'linux'], 422);
$kitsStep($kitsAsha, 'device.kit.unprovisioned', $kitDevice('373', 'firmware-kit'), ['target' => 'linux'], 422);
// A gateway's kit: what the request leaves out comes from its saved selection.
$kitsStep($kitsAsha, 'gateway.kit.saved', $kitGateway('361', 'firmware-kit'), [], 200, $kitsBroker());
$kitsStep($kitsAsha, 'gateway.kit.no-target', $kitGateway('365', 'firmware-kit'), [], 422);
$kitsStep($kitsAsha, 'gateway.kit.target-null', $kitGateway('365', 'firmware-kit'), ['target' => null], 422);
$kitsStep($kitsAsha, 'gateway.kit.no-types', $kitGateway('365', 'firmware-kit'), ['target' => 'linux'], 422);
$kitsStep($kitsAsha, 'gateway.kit.nine', $kitGateway('365', 'firmware-kit'), ['target' => 'linux',
    'device_type_artifact_uuids' => array_map(fn (int $n): string => sprintf('00000000-0000-4000-8000-0000000f29%02d', $n), range(1, 9))], 422);
$kitsStep($kitsAsha, 'gateway.kit.unknown-type', $kitGateway('365', 'firmware-kit'), ['target' => 'linux', 'device_type_artifact_uuids' => [$kitArtifact('3ff')]], 404);
$kitsStep($kitsAsha, 'gateway.kit.given', $kitGateway('365', 'firmware-kit'), ['target' => 'stm32', 'node_artifact_uuid' => null,
    'device_type_artifact_uuids' => [$kitArtifact('321'), $kitArtifact('311')]], 200, $kitsBroker());
$kitsStep($kitsAsha, 'gateway.kit.adapter', $kitGateway('364', 'firmware-kit'), ['target' => 'linux'], 422);
$kitsStep($kitsAsha, 'gateway.kit.no-credentials', $kitGateway('362', 'firmware-kit'), ['target' => 'linux', 'device_type_artifact_uuids' => [$kitArtifact('321')]], 422);
$kitsStep($kitsAsha, 'gateway.kit.broker-down', $kitGateway('361', 'firmware-kit'), ['target' => 'rpi-pico'], 503, $kitsBroker(500));
$kitsStep($kitsVik, 'viewer.device.settings', $kitDevice('371', 'connection-settings'), null, 403);
$kitsStep($kitsVik, 'viewer.gateway.kit', $kitGateway('361', 'firmware-kit'), [], 403);

$kitsEffects = <<<'SQL'
    select json_build_object(
        'gateways', (select json_agg(json_build_object('uuid', uuid, 'selection', firmware_selection, 'updated_at', updated_at) order by id)
            from public.sparkplug_gateways where id between 992300 and 992399),
        'events', (select json_agg(json_build_object('event', event, 'subject', subject_uuid::text, 'subject_type', subject_type, 'causer', causer_id,
            'organization', organization_id, 'properties', properties::jsonb, 'log', log_name, 'description', description, 'created_at', created_at) order by id)
            from public.activity_log where event in ('device.firmware-kit.downloaded', 'gateway.firmware-kit.downloaded',
                'device.connection-settings.downloaded', 'gateway.connection-settings.downloaded'))
    )::text as effects
    SQL;
$examples['firmware-kits.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $kitsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($kitsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['firmware-kits.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $kitsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the people's throttle counts and the environment included.
Carbon\Carbon::setTestNow();
foreach (array_keys($kitsEnvironment) as $variable) {
    putenv($variable);
    unset($_ENV[$variable], $_SERVER[$variable]);
}
$app = $boot();
foreach (['admin@example.test', 'viewer@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::unprepared(<<<'SQL'
    delete from public.activity_log where subject_uuid::text like '00000000-0000-4000-8000-0000000f23%';
    delete from public.device_onboardings where id between 992300 and 992499;
    delete from public.device_configurations where id between 992300 and 992499;
    delete from public.devices where id between 992300 and 992499;
    delete from public.device_adapters where id between 992300 and 992499;
    delete from public.sparkplug_gateways where id between 992300 and 992499;
    delete from public.sparkplug_connections where id between 992300 and 992499;
    delete from public.device_profile_artifacts where id between 992300 and 992499;
    delete from public.device_profiles where id between 992300 and 992499;
    SQL);
