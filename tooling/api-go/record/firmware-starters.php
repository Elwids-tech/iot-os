<?php

declare(strict_types=1);

/*
 * Firmware starters (spec 041, Part 13f): the targets a starter can be built for, and
 * starters built from published profiles for a direct device and for gateways, with
 * the gateway's selection saved. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`firmware-starters.setup`), with ids and
 * UUIDs of their own. Each request is a minute after the one before, so the
 * `throttle:10,1` the starters share never answers 429, and the time it was made is
 * recorded, so a test makes it at the same moment. Everything is taken away again at
 * the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$firmwareStart = Carbon\Carbon::parse('2026-03-10 09:00:00', 'UTC');
$firmwareClock = 0;
$firmwareTick = static function () use ($firmwareStart, &$firmwareClock): void {
    $firmwareClock += 61;
    Carbon\Carbon::setTestNow($firmwareStart->copy()->addSeconds($firmwareClock));
};

$firmwareSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line public.sparkplug_gateways := (select g from public.sparkplug_gateways g where g.edge_node_id = 'line-1' and g.organization_id = acme);
        many jsonb := (select jsonb_agg(jsonb_build_object('key', 'reading_with_a_long_descriptive_name_' || n, 'kind', 'measurement', 'data_type', 'string',
            'reports_state', true) order by n) from generate_series(1, 64) n);
        toomany jsonb := (select jsonb_agg(jsonb_build_object('key', 'r' || n, 'kind', 'measurement', 'data_type', 'number', 'reports_state', true) order by n)
            from generate_series(1, 65) n);
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_at, updated_at, deleted_at) values
            (992001, '00000000-0000-4000-8000-0000000f2001', acme, 'fw-meter', 'Flow "meter" ??/', 'published', 2, 3, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992002, '00000000-0000-4000-8000-0000000f2002', acme, 'fw_meter', 'Débit sensor */', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992003, '00000000-0000-4000-8000-0000000f2003', acme, '9-valve', 'Valve', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992004, '00000000-0000-4000-8000-0000000f2004', acme, 'cabinet', 'Cabinet', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992005, '00000000-0000-4000-8000-0000000f2005', acme, 'chatty', 'Chatty logger', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992006, '00000000-0000-4000-8000-0000000f2006', acme, 'crowded', 'Crowded', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992007, '00000000-0000-4000-8000-0000000f2007', harbour, 'harbour-meter', 'Harbour meter', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', null),
            (992008, '00000000-0000-4000-8000-0000000f2008', acme, 'gone', 'Gone', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-02 10:00:00+00');

        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (992011, '00000000-0000-4000-8000-0000000f2011', 992001, 1, repeat('1', 64), '{"profile": {"code": "fw-meter", "name": "Flow meter", "revision": 1}, "parameters": [
                {"key": "flow", "label": "Flow", "kind": "measurement", "data_type": "number", "unit": "L/min", "reports_state": true},
                {"key": "old_total", "kind": "counter", "data_type": "integer", "reports_state": true},
                {"key": "mode", "kind": "state", "data_type": "enum", "reports_state": true}]}', 'retired', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992012, '00000000-0000-4000-8000-0000000f2012', 992001, 2, repeat('2', 64), '{"profile": {"code": "fw-meter", "name": "Flow \"meter\" ??/", "revision": 2}, "parameters": [
                {"key": "flow", "label": "Flow", "description": "Through the main pipe.", "kind": "measurement", "data_type": "number", "unit": "m³/h", "reports_state": true,
                    "validation": {"rule": {"and": [{">=": [{"var": "value"}, 0]}, {"<=": [{"var": "value"}, 1.5e3]}]}}},
                {"key": "mode", "kind": "state", "data_type": "enum", "reports_state": true, "accepts_command": true,
                    "validation": {"rule": {"in": [{"var": "value"}, ["auto", "off", 3]]}}},
                {"key": "setpoint", "label": "Set point", "kind": "state", "data_type": "number", "unit": "°C", "reports_state": true, "accepts_command": true,
                    "validation": {"rule": {">=": [{"var": "value"}, -20.5]}}},
                {"key": "flow.rate", "kind": "measurement", "data_type": "timestamp", "reports_state": true},
                {"key": "efficiency", "kind": "derived", "data_type": "number", "reports_state": true},
                {"key": "hidden", "kind": "measurement", "data_type": "number", "reports_state": false},
                {"key": "uptime", "kind": "measurement", "data_type": "integer", "unit": "", "reports_state": true}]}', 'active', '2026-03-02 10:00:00+00', '2026-03-02 10:00:00+00', '2026-03-02 10:00:00+00'),
            (992021, '00000000-0000-4000-8000-0000000f2021', 992002, 1, repeat('3', 64), '{"profile": {"code": "fw_meter", "name": "Débit sensor */", "revision": 1}, "parameters": [
                {"key": "flow", "kind": "measurement", "data_type": "number", "reports_state": true},
                {"key": "blob", "kind": "measurement", "data_type": "bytes", "reports_state": true, "accepts_command": true}]}', 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992031, '00000000-0000-4000-8000-0000000f2031', 992003, 1, repeat('4', 64), '{"profile": {"code": "9-valve", "name": "Valve", "revision": 1}, "parameters": [
                {"key": "open", "kind": "state", "data_type": "boolean", "reports_state": true, "accepts_command": true},
                {"key": "label", "kind": "state", "data_type": "string", "reports_state": true}]}', 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992041, '00000000-0000-4000-8000-0000000f2041', 992004, 1, repeat('5', 64), '{"profile": {"code": "cabinet", "name": "Cabinet", "revision": 1}, "parameters": [
                {"key": "uptime", "kind": "measurement", "data_type": "integer", "unit": "s", "reports_state": true},
                {"key": "reconnects", "kind": "counter", "data_type": "integer", "reports_state": true},
                {"key": "door_open", "kind": "state", "data_type": "boolean", "reports_state": true}]}', 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992051, '00000000-0000-4000-8000-0000000f2051', 992005, 1, repeat('6', 64), jsonb_build_object('profile', jsonb_build_object('code', 'chatty', 'name', 'Chatty logger', 'revision', 1),
                'parameters', many), 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992061, '00000000-0000-4000-8000-0000000f2061', 992006, 1, repeat('7', 64), jsonb_build_object('profile', jsonb_build_object('code', 'crowded', 'name', 'Crowded', 'revision', 1),
                'parameters', toomany), 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992071, '00000000-0000-4000-8000-0000000f2071', 992007, 1, repeat('8', 64), '{"profile": {"code": "harbour-meter", "name": "Harbour meter", "revision": 1}, "parameters": []}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (992081, '00000000-0000-4000-8000-0000000f2081', 992008, 1, repeat('9', 64), '{"profile": {"code": "gone", "name": "Gone", "revision": 1}, "parameters": []}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        -- Two gateways of Acme's broker, one of them publishing for a device adapter.
        insert into public.sparkplug_gateways select made.* from jsonb_populate_record(line, jsonb_build_object('id', 992101, 'uuid', '00000000-0000-4000-8000-0000000f2101',
            'edge_node_id', 'firmware-1', 'name', 'Firmware gateway', 'firmware_selection', null, 'created_at', '2026-03-01 10:00:00+00', 'updated_at', '2026-03-01 10:00:00+00')) made;
        insert into public.sparkplug_gateways select made.* from jsonb_populate_record(line, jsonb_build_object('id', 992102, 'uuid', '00000000-0000-4000-8000-0000000f2102',
            'edge_node_id', 'firmware-2', 'name', 'Adapter gateway', 'firmware_selection', null, 'created_at', '2026-03-01 10:00:00+00', 'updated_at', '2026-03-01 10:00:00+00')) made;
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at, sparkplug_gateway_id)
            values (992111, '00000000-0000-4000-8000-0000000f2111', acme, 992031, 'Valve decoder', 'export default () => ({})', '[]', '{"type": "platform"}', asha,
                '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', 992102);
    end
    $$;
    SQL;
DB::unprepared($firmwareSetup);
$examples['firmware-starters.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $firmwareSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$firmwareOrder = [];
$firmwareStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$firmwareOrder, &$examples, $firmwareTick, $expect): void {
    $firmwareTick();
    $expect($who->send("firmware-starters.{$name}", $method, $path, $body), $status, "firmware-starters.{$name}");
    if ($status === 200 && $method === 'POST') {
        $examples["firmware-starters.{$name}"]['patterned'] = ['data.archive_base64' => '^UEsDB[A-Za-z0-9+/=]+$'];
    }
    $firmwareOrder[] = "firmware-starters.{$name}";
};
$firmwareApi = '/api/v1/organizations/'.$acme->uuid.'/firmware';
$artifactUuid = static fn (string $suffix): string => '00000000-0000-4000-8000-0000000f2'.$suffix;

$firmwareTick();
$firmwareGuest = $browser();
$firmwareGuest->stamp = true;
$firmwareStep($firmwareGuest, 'guest.targets', 'GET', $firmwareApi.'/targets', null, 401);

$firmwareAsha = $browser();
$firmwareAsha->stamp = true;
$firmwareTick();
$expect($firmwareAsha->signIn('firmware-starters.login.admin', $admin->email), 200, 'firmware-starters.login.admin');
$firmwareVik = $browser();
$firmwareVik->stamp = true;
$firmwareTick();
$expect($firmwareVik->signIn('firmware-starters.login.viewer', $viewer->email), 200, 'firmware-starters.login.viewer');
$firmwareNora = $browser();
$firmwareNora->stamp = true;
$firmwareTick();
$expect($firmwareNora->signIn('firmware-starters.login.nobody', $nobody->email), 200, 'firmware-starters.login.nobody');

$firmwareStep($firmwareAsha, 'targets', 'GET', $firmwareApi.'/targets', null, 200);
$firmwareStep($firmwareVik, 'viewer.targets', 'GET', $firmwareApi.'/targets', null, 200);
$firmwareStep($firmwareNora, 'nobody.targets', 'GET', $firmwareApi.'/targets', null, 403);
$firmwareStep($firmwareNora, 'nobody.starter', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012')], 403);

// Starters: a direct device on a built target and on AI-assisted ones, gateways with
// the default health table and with a profile of their own.
$firmwareStep($firmwareAsha, 'direct.linux', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012')], 200);
$firmwareStep($firmwareAsha, 'direct.esp32', 'POST', $firmwareApi.'/starters', ['target' => 'esp32-esp-idf', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('031')], 200);
$firmwareStep($firmwareAsha, 'direct.stm32', 'POST', $firmwareApi.'/starters', ['target' => 'stm32', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('021')], 200);
$firmwareStep($firmwareAsha, 'direct.other', 'POST', $firmwareApi.'/starters', ['target' => 'other', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('011')], 200);
$firmwareStep($firmwareAsha, 'gateway.health', 'POST', $firmwareApi.'/starters', ['target' => 'nxp-imxrt1050-mcuxpresso', 'role' => 'gateway',
    'device_type_artifact_uuids' => [$artifactUuid('012'), $artifactUuid('021'), $artifactUuid('031')]], 200);
$firmwareStep($firmwareAsha, 'gateway.saved', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'gateway', 'node_artifact_uuid' => $artifactUuid('041'),
    'device_type_artifact_uuids' => [$artifactUuid('051'), $artifactUuid('031')], 'gateway_uuid' => $artifactUuid('101')], 200);
$firmwareStep($firmwareAsha, 'gateway.own-health', 'POST', $firmwareApi.'/starters', ['target' => 'rpi-pico', 'role' => 'gateway', 'node_artifact_uuid' => $artifactUuid('012'),
    'device_type_artifact_uuids' => [$artifactUuid('041')]], 200);

// Refusals.
foreach ([
    'empty' => [],
    'target.unknown' => ['target' => 'arduino', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012')],
    'target.number' => ['target' => 7, 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012')],
    'role.unknown' => ['target' => 'linux', 'role' => 'bridge', 'node_artifact_uuid' => $artifactUuid('012')],
    'direct.no-node' => ['target' => 'linux', 'role' => 'direct'],
    'direct.types' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012'), 'device_type_artifact_uuids' => [$artifactUuid('021')]],
    'direct.gateway' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('012'), 'gateway_uuid' => $artifactUuid('101')],
    'node.not-uuid' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => 'meter'],
    'gateway.no-types' => ['target' => 'linux', 'role' => 'gateway'],
    'gateway.empty-types' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => []],
    'gateway.types-text' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => $artifactUuid('012')],
    'gateway.nine' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => array_map(fn (int $n): string => sprintf('00000000-0000-4000-8000-0000000f29%02d', $n), range(1, 9))],
    'gateway.repeated' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('012'), $artifactUuid('012')]],
    'gateway.not-uuid' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => ['meter', 5], 'gateway_uuid' => 'gw'],
    'gateway.same-profile' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('011'), $artifactUuid('012')]],
    'gateway.too-many-metrics' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('061')]],
    'direct.too-many-metrics' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('061')],
    'gateway.adapter' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('031')], 'gateway_uuid' => $artifactUuid('102')],
] as $case => $body) {
    $firmwareStep($firmwareAsha, "invalid.{$case}", 'POST', $firmwareApi.'/starters', $body, 422);
}
foreach ([
    'gateway.unknown' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('031')], 'gateway_uuid' => $artifactUuid('1ff')],
    'node.unknown' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('fff')],
    'node.elsewhere' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('071')],
    'node.deleted' => ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('081')],
    'type.elsewhere' => ['target' => 'linux', 'role' => 'gateway', 'device_type_artifact_uuids' => [$artifactUuid('012'), $artifactUuid('071')]],
] as $case => $body) {
    $firmwareStep($firmwareAsha, "missing.{$case}", 'POST', $firmwareApi.'/starters', $body, 404);
}
$firmwareStep($firmwareVik, 'viewer.direct', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'direct', 'node_artifact_uuid' => $artifactUuid('031')], 200);
$firmwareStep($firmwareVik, 'viewer.gateway', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'gateway',
    'device_type_artifact_uuids' => [$artifactUuid('031')], 'gateway_uuid' => $artifactUuid('101')], 403);
$firmwareStep($firmwareVik, 'viewer.gateway.unknown', 'POST', $firmwareApi.'/starters', ['target' => 'linux', 'role' => 'gateway',
    'device_type_artifact_uuids' => [$artifactUuid('031')], 'gateway_uuid' => $artifactUuid('1ff')], 404);
$firmwareStep($firmwareAsha, 'harbour.targets', 'GET', '/api/v1/organizations/'.$harbour->uuid.'/firmware/targets', null, 200);

$firmwareEffects = <<<'SQL'
    select json_build_object(
        'gateways', (select json_agg(json_build_object('uuid', uuid, 'selection', firmware_selection, 'updated_at', updated_at) order by id)
            from public.sparkplug_gateways where id between 992000 and 992999)
    )::text as effects
    SQL;
$examples['firmware-starters.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $firmwareEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($firmwareEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['firmware-starters.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $firmwareOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the people's `throttle` counts included: Laravel keys them
// by person, whatever the limit, and later sections record at earlier times.
Carbon\Carbon::setTestNow();
$app = $boot();
foreach (['admin@example.test', 'viewer@example.test', 'nobody@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::unprepared(<<<'SQL'
    delete from public.device_adapters where id between 992000 and 992999;
    delete from public.sparkplug_gateways where id between 992000 and 992999;
    delete from public.device_profile_artifacts where id between 992000 and 992999;
    delete from public.device_profiles where id between 992000 and 992999;
    SQL);
