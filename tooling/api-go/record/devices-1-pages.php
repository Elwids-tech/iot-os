<?php

declare(strict_types=1);

/*
 * A device's own page and its edits (spec 041, T058, Part D1): showing a device in
 * detail, registering one, editing it with its place, archiving it, and one of its
 * lifecycle operations. Required by record-examples.php, with its cast in scope.
 *
 * The fixtures are made by SQL a Go test runs again (`device-pages.setup`), with the
 * building of the commands section beside them (`commands.setup`); everything is put
 * back at the end.
 */

use App\Domain\Devices\Models\Device;
use Illuminate\Support\Facades\DB;
use Spatie\Permission\PermissionRegistrar;

$pageTables = ['devices', 'device_configurations', 'device_operations', 'device_installations', 'device_onboardings', 'entity_placements', 'parameter_placements',
    'entities', 'entity_closure', 'entity_types', 'activity_log', 'billing_device_peaks', 'device_moves', 'device_move_devices'];
DB::statement('create schema if not exists recorded_pages');
foreach ($pageTables as $table) {
    DB::statement("create table recorded_pages.{$table} as table public.{$table}");
}

$pageSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        acme_site_type bigint := (select id from public.entity_types where organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and key = 'site');
        hall bigint := (select id from public.entities where name = 'Packaging hall');
        annex bigint := (select id from public.entities where name = 'Annex');
        meter_artifact bigint := (select a.id from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where p.code = 'meter');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        till public.devices := (select d from public.devices d where d.code = 'till-01');
        zone_type bigint := nextval('public.entity_types_id_seq');
        beacon_site_type bigint := nextval('public.entity_types_id_seq');
        roof bigint := nextval('public.entities_id_seq');
        shed bigint := nextval('public.entities_id_seq');
        probe bigint := nextval('public.entities_id_seq');
        yard bigint := nextval('public.entities_id_seq');
        clash bigint := nextval('public.devices_id_seq');
        retired bigint := nextval('public.devices_id_seq');
        moving bigint := nextval('public.devices_id_seq');
        move bigint := nextval('public.device_moves_id_seq');
        profile text := '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000d0a01","key":"temperature","label":"Temperature","data_type":"number","reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000d0a02","key":"flow","label":"Flow","data_type":"number","reports_state":true}]}';
    begin
        -- A type that takes no devices, and a site type of Beacon's.
        insert into public.entity_types (id, uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone, carries_location, preset_keys, created_at, updated_at) values
            (zone_type, '00000000-0000-4000-8000-0000000d0b01', acme, 'zone', 'Zone', true, '["site"]', '[]', false, false, false, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (beacon_site_type, '00000000-0000-4000-8000-0000000d0b02', beacon, 'site', 'Site', true, '[]', '[]', true, true, true, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        -- A roof that takes no devices, an archived shed, a probe point under the annex whose path name a parameter would take, Beacon's yard.
        insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, timezone, archived_at, created_at, updated_at) values
            (roof, '00000000-0000-4000-8000-0000000d0c01', acme, zone_type, null, 'Roof', 'Roof', 0, 'Roof', 'Europe/Paris', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (shed, '00000000-0000-4000-8000-0000000d0c02', acme, acme_site_type, null, 'Old shed', 'OldShed', 0, 'OldShed', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (probe, '00000000-0000-4000-8000-0000000d0c03', acme, zone_type, annex, 'Temperature probe', 'temperature', 1, 'Annex/temperature', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (yard, '00000000-0000-4000-8000-0000000d0c04', beacon, beacon_site_type, null, 'Beacon yard', 'BeaconYard', 0, 'BeaconYard', 'Asia/Colombo', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values (roof, roof, 0), (shed, shed, 0), (probe, probe, 0), (annex, probe, 1), (yard, yard, 0);

        -- A device whose profile has a "temperature", which clashes at the annex.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', clash, 'uuid', '00000000-0000-4000-8000-0000000d0d01', 'code', 'clash-41',
            'name', 'Clash 41', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'site_id', null, 'entity_id', null, 'tags', null,
            'custom_attributes', null, 'serial_number', null, 'description', null, 'draft', null, 'draft_revision', 3,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000d0e02', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000d0e02',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000d0e02')) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000d0e01', clash, meter_artifact, 1, repeat('e', 64), jsonb_build_object('profile_canonical_json', '{"parameters":[]}', 'source', jsonb_build_object('device_id', 'old')), '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d0e02', clash, meter_artifact, 2, repeat('f', 64), jsonb_build_object('profile_canonical_json', profile, 'profile_artifact_uuid', 'kept'), '2026-01-11 09:00:00+00');

        -- A registered device placed at the annex, with an installation, a guided setup and a place in the device limit: archived below.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            site_id, entity_id, limit_place_at, created_by, created_at, updated_at) values
            (retired, '00000000-0000-4000-8000-0000000d0d02', acme, 'retire-41', 'Retire 41', 'registered', 'unseen', 'inactive', 2, 0, 0, annex, annex, '2026-01-10 09:00:00+00', asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (moving, '00000000-0000-4000-8000-0000000d0d03', acme, 'moving-41', 'Moving 41', 'registered', 'unseen', 'inactive', 1, 0, 0, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.entity_placements (uuid, organization_id, device_id, entity_id, started_at, started_by) values
            ('00000000-0000-4000-8000-0000000d0f01', acme, retired, annex, '2026-01-10 09:00:00', asha);
        insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at)
            select '00000000-0000-4000-8000-0000000d1001', acme, retired, c.id, '00000000-0000-4000-8000-0000000d1101', 'SER-41', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
              from public.device_adapter_candidates c where c.sparkplug_device_id = 'vav-b';
        insert into public.device_onboardings (uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id, mode, source_device_id, request_hash, created_at, updated_at)
            select '00000000-0000-4000-8000-0000000d1201', acme, retired, g.id, meter_artifact, 'guided', 'src-retire-41', repeat('d', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00'
              from public.sparkplug_gateways g where g.edge_node_id = 'setup-1';
        -- A device in a move that has not finished.
        insert into public.device_moves (id, uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review, confirmed_at, created_at, updated_at)
            select move, '00000000-0000-4000-8000-0000000d1301', '00000000-0000-4000-8000-0000000d1302', repeat('a', 64), acme, harbour, o.billing_account_id, asha, 'devices', 'stopping', '{}', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from public.organizations o where o.id = acme;
        insert into public.device_move_devices (device_move_id, predecessor_device_id, name, code, was_active, arrives_active, state, outstanding_key, created_at, updated_at)
            values (move, moving, 'Moving 41', 'moving-41', false, false, 'stopping', moving, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');

        -- The clashing device's draft names the meter's revision (no row from before is changed:
        -- putting one back moves it, and later reads without an order see another order).
        -- A parameter of the pump is placed at the annex; an operation to read.
        update public.devices set draft = jsonb_build_object('artifact_uuid', (select uuid::text from public.device_profile_artifacts where id = meter_artifact),
            'candidate_uuid', null, 'birth_revision', 4, 'mappings', '[]'::jsonb) where id = clash;
        insert into public.parameter_placements (uuid, organization_id, device_id, parameter_uuid, parameter_key, entity_id, leaf_name, started_at, started_by) values
            ('00000000-0000-4000-8000-0000000d1401', acme, pump.id, '00000000-0000-4000-8000-0000000d0a09', 'flow', annex, 'pump-flow', '2026-01-10 09:00:00', asha);
        insert into public.device_operations (uuid, device_id, actor_id, target_state, kind, expected_generation, generation, configuration_uuid, status, diagnostic, created_at, completed_at) values
            ('00000000-0000-4000-8000-0000000d1501', pump.id, asha, 'active', 'configure', 1, 2, pump.applied_configuration_uuid, 'failed', 'The gateway said no.', '2026-01-11 09:00:00+00', '2026-01-11 09:05:00+00');

        -- Harbour Shop's hosted till runs a configuration that names Acme's connection and adapter, through Acme's data source.
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000d0e03', till.id, meter_artifact, 1, repeat('9', 64), jsonb_build_object('device_uuid', till.uuid::text,
                'source', jsonb_build_object('connection_uuid', '00000000-0000-4000-8000-0000000d1601', 'candidate_uuid', '00000000-0000-4000-8000-0000000d1602', 'group_id', 'plant', 'edge_node_id', 'line-1', 'device_id', 'src-till-01'),
                'adapter', jsonb_build_object('installation_uuid', '00000000-0000-4000-8000-0000000d1002', 'adapter_uuid', '00000000-0000-4000-8000-0000000d1603', 'manufacturer_serial', 'TILL-1')), '2026-01-10 09:00:00+00');
        insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, ended_at, ended_reason, created_by, created_at, updated_at)
            select '00000000-0000-4000-8000-0000000d1002', acme, till.id, c.id, '00000000-0000-4000-8000-0000000d1102', 'TILL-1', '2026-01-09 09:00:00', '2026-01-10 09:00:00', 'moved', asha, '2026-01-09 09:00:00', '2026-01-10 09:00:00'
              from public.device_adapter_candidates c where c.sparkplug_device_id = 'ahu';
    end
    $$
    SQL;
DB::unprepared($pageSetup);
$examples['device-pages.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pageSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// The commands section's building: collected devices whose server writes, or does not.
DB::unprepared($commandSetup);
app(PermissionRegistrar::class)->forgetCachedPermissions();

$pageOrder = [];
// One request, and the places of its answer that hold now or a new UUID.
$pageSend = static function (object $session, string $name, string $method, string $path, ?array $body, int $status, array $generated = [])
    use (&$examples, $expect, &$pageOrder): array {
    $got = $session->send($name, $method, $path, $body);
    $answer = $examples[$name]['response']['body'];
    if ($got !== $status) {
        // What PHP said, so a refused setup is plain without a debugger.
        fwrite(STDERR, json_encode($answer, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
    }
    $expect($got, $status, $name);
    if ($status < 300 && isset($answer->data->retention)) {
        $examples[$name]['moments'] = ['data.retention.cutoff'];
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    $pageOrder[] = $name;

    return (array) ($answer->data ?? []);
};
$acmeDevices = "/api/v1/organizations/{$acme->uuid}/devices";
$deviceOf = static fn (string $code, ?\App\Domain\Shared\Models\Organization $in = null): string => "/api/v1/organizations/".($in ?? $acme)->uuid.'/devices/'
    .Device::where('code', $code)->where('organization_id', ($in ?? $acme)->getKey())->value('uuid');
$revisionOf = static fn (string $code): int => (int) Device::where('code', $code)->where('organization_id', $acme->getKey())->value('draft_revision');

$guest = $browser();
$guest->send('device-pages.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$pageSend($guest, 'device.show.guest', 'GET', $deviceOf('pump-01'), null, 401);
$pageSend($guest, 'device.store.guest', 'POST', $acmeDevices, ['name' => 'X', 'code' => 'x'], 401);

$asha = $browser();
$asha->signIn('device-pages.login.admin', $admin->email);

// A device's page, for each kind of device.
foreach (['pump-01', 'pump-02', 'meter-03', 'meter-04', 'valve-05', 'fan-06', 'old-07', 'fail-08', 'vav-11', 'ahu-12', 'track-14', 'lost-15', 'new-17', 'till-18',
    'clash-41', 'retire-41', 'vav-33', 'vav-34'] as $code) {
    $pageSend($asha, "device.show.{$code}", 'GET', $deviceOf($code), null, 200);
}
// Harbour Shop's devices: one on Acme's gateway, one that moved in.
$pageSend($asha, 'device.show.hosted', 'GET', $deviceOf('till-01', $harbour), null, 200);
$pageSend($asha, 'device.show.moved-in', 'GET', $deviceOf('till-02', $harbour), null, 200);
// Not Acme's, nobody's, and no UUID.
$pageSend($asha, 'device.show.elsewhere', 'GET', "{$acmeDevices}/".Device::where('organization_id', $beacon->getKey())->value('uuid'), null, 404);
$pageSend($asha, 'device.show.unknown', 'GET', "{$acmeDevices}/".NO_SUCH, null, 404);
$pageSend($asha, 'device.show.not-a-uuid', 'GET', "{$acmeDevices}/pump-01", null, 404);
$pageSend($asha, 'device.show.harbour-path', 'GET', "/api/v1/organizations/{$harbour->uuid}/devices/".Device::where('code', 'pump-01')->where('organization_id', $acme->getKey())->value('uuid'), null, 404);

// An operation of the pump's, and what is not one.
$pageSend($asha, 'device.operation', 'GET', $deviceOf('pump-01').'/operations/00000000-0000-4000-8000-0000000d1501', null, 200);
$pageSend($asha, 'device.operation.upper', 'GET', $deviceOf('pump-01').'/operations/00000000-0000-4000-8000-0000000D1501', null, 200);
$pageSend($asha, 'device.operation.unknown', 'GET', $deviceOf('pump-01').'/operations/'.NO_SUCH, null, 404);
$pageSend($asha, 'device.operation.other-device', 'GET', $deviceOf('pump-02').'/operations/00000000-0000-4000-8000-0000000d1501', null, 404);
$pageSend($asha, 'device.operation.not-a-uuid', 'GET', $deviceOf('pump-01').'/operations/latest', null, 404);
$pageSend($asha, 'device.operation.elsewhere', 'GET', "{$acmeDevices}/".Device::where('organization_id', $beacon->getKey())->value('uuid').'/operations/00000000-0000-4000-8000-0000000d1501', null, 404);

// What a device must say.
foreach ([
    'empty' => [],
    'types' => ['name' => ['a'], 'code' => 7, 'serial_number' => 5, 'description' => true, 'site_uuid' => 9, 'entity_uuid' => [], 'tags' => 'a', 'attributes' => 'a'],
    'long' => ['name' => str_repeat('n', 256), 'code' => str_repeat('c', 129), 'serial_number' => str_repeat('s', 256), 'description' => str_repeat('d', 5001)],
    'code-shape' => ['name' => 'Shape', 'code' => '-dash first'],
    'code-taken' => ['name' => 'Again', 'code' => 'pump-01'],
    'code-case' => ['name' => 'Case', 'code' => 'PUMP-01', 'site_uuid' => NO_SUCH],
    'both-places' => ['name' => 'Both', 'code' => 'both-41', 'site_uuid' => $hall->uuid, 'entity_uuid' => $annex->uuid],
    'unknown-places' => ['name' => 'Where', 'code' => 'where-41', 'entity_uuid' => NO_SUCH],
    'archived-place' => ['name' => 'Shed', 'code' => 'shed-41', 'entity_uuid' => '00000000-0000-4000-8000-0000000d0c02'],
    'archived-site' => ['name' => 'Shed', 'code' => 'shed-41', 'site_uuid' => '00000000-0000-4000-8000-0000000d0c02'],
    'not-a-site' => ['name' => 'Roof', 'code' => 'roof-41', 'site_uuid' => '00000000-0000-4000-8000-0000000d0c01'],
    'other-site' => ['name' => 'Yard', 'code' => 'yard-41', 'site_uuid' => '00000000-0000-4000-8000-0000000d0c04'],
    'tags' => ['name' => 'Tags', 'code' => 'tags-41', 'tags' => [...array_fill(0, 20, 'a'), 'b', ['c'], str_repeat('t', 33)]],
    'tag-kinds' => ['name' => 'Tags', 'code' => 'tags-41', 'tags' => [1, true, null, '']],
    'attribute-name' => ['name' => 'Attr', 'code' => 'attr-41', 'attributes' => ['Floor' => 1]],
    'attribute-list' => ['name' => 'Attr', 'code' => 'attr-41', 'attributes' => ['one']],
    'attribute-values' => ['name' => 'Attr', 'code' => 'attr-41', 'attributes' => ['a' => ['x'], 'b' => str_repeat('v', 256), 'c' => 1.5, 'd' => null, 'e' => false]],
    'attribute-count' => ['name' => 'Attr', 'code' => 'attr-41', 'attributes' => array_combine(array_map(fn ($i) => "k{$i}", range(1, 31)), range(1, 31))],
] as $case => $body) {
    $pageSend($asha, "device.store.check.{$case}", 'POST', $acmeDevices, $body, 422);
}
// A place a device cannot take.
$pageSend($asha, 'device.store.roof', 'POST', $acmeDevices, ['name' => 'Roof', 'code' => 'roof-41', 'entity_uuid' => '00000000-0000-4000-8000-0000000d0c01'], 422);

// Registered: with nothing but a name and code, at a site with everything, at a place.
$pageSend($asha, 'device.store.plain', 'POST', $acmeDevices, ['name' => '  Plain 41 ', 'code' => 'plain-41'], 201, ['data.uuid']);
$full = $pageSend($asha, 'device.store.full', 'POST', $acmeDevices, ['name' => 'Full 41', 'code' => 'full-41', 'serial_number' => 'SN/41 é', 'description' => "Two\nlines",
    'site_uuid' => $hall->uuid, 'tags' => [' Line-B ', 'line-b', 'Roof/2', 'é'], 'attributes' => ['floor' => 3, 'vendor-name' => 'Northwind', 'ok' => true, 'ratio' => 0.5, 'none' => null]], 201, ['data.uuid']);
// A name with a dot passes the name check, but Laravel's own dot escaping makes the
// attributes no longer match their `array:` key list.
$pageSend($asha, 'device.store.check.dotted-attribute', 'POST', $acmeDevices, ['name' => 'Dotted 41', 'code' => 'dotted-41', 'attributes' => ['vendor.name' => 'Northwind', 'floor' => 3]], 422);
$placed = $pageSend($asha, 'device.store.placed', 'POST', $acmeDevices, ['name' => 'Placed 41', 'code' => 'placed-41', 'entity_uuid' => $annex->uuid, 'tags' => null, 'attributes' => []], 201, ['data.uuid']);
$pageSend($asha, 'device.store.nowhere', 'POST', $acmeDevices, ['name' => 'Nowhere 41', 'code' => 'nowhere-41', 'site_uuid' => null, 'entity_uuid' => null, 'serial_number' => null], 201, ['data.uuid']);
$pageSend($asha, 'device.show.full', 'GET', "{$acmeDevices}/{$full['uuid']}", null, 200);

// Edits.
$fullPath = "{$acmeDevices}/{$full['uuid']}";
$pageSend($asha, 'device.update.check.empty', 'PATCH', $fullPath, [], 422);
$pageSend($asha, 'device.update.check.revision', 'PATCH', $fullPath, ['name' => 'Full 41', 'code' => 'full-41', 'draft_revision' => 0], 422);
$pageSend($asha, 'device.update.check.code-taken', 'PATCH', $fullPath, ['name' => 'Full 41', 'code' => 'plain-41', 'draft_revision' => 1], 422);
$pageSend($asha, 'device.update.stale', 'PATCH', $fullPath, ['name' => 'Full 41', 'code' => 'full-41', 'draft_revision' => 7], 409);
// Its own code is its own; the site and attributes are left as they are when not sent.
$pageSend($asha, 'device.update.same', 'PATCH', $fullPath, ['name' => 'Full 41', 'code' => 'full-41', 'draft_revision' => 1], 200);
$pageSend($asha, 'device.update.renamed', 'PATCH', $fullPath, ['name' => 'Full 41b', 'code' => 'full-41b', 'serial_number' => null, 'description' => 'One line',
    'tags' => ['line-c'], 'attributes' => ['floor' => 4], 'draft_revision' => 2], 200);
$pageSend($asha, 'device.update.moved', 'PATCH', $fullPath, ['name' => 'Full 41b', 'code' => 'full-41b', 'entity_uuid' => $annex->uuid, 'draft_revision' => 3], 200);
$pageSend($asha, 'device.update.same-place', 'PATCH', $fullPath, ['name' => 'Full 41b', 'code' => 'full-41b', 'site_uuid' => $annex->uuid, 'draft_revision' => 4], 200);
$pageSend($asha, 'device.update.unplaced', 'PATCH', $fullPath, ['name' => 'Full 41b', 'code' => 'full-41b', 'entity_uuid' => null, 'tags' => null, 'attributes' => null, 'draft_revision' => 5], 200);
$pageSend($asha, 'device.update.roof', 'PATCH', $fullPath, ['name' => 'Full 41b', 'code' => 'full-41b', 'entity_uuid' => '00000000-0000-4000-8000-0000000d0c01', 'draft_revision' => 6], 422);
// Leaves that clash, and those that do not.
$pageSend($asha, 'device.update.clash', 'PATCH', $deviceOf('clash-41'), ['name' => 'Clash 41', 'code' => 'clash-41', 'entity_uuid' => $annex->uuid, 'draft_revision' => 3], 422);
$pageSend($asha, 'device.update.clash-free', 'PATCH', $deviceOf('clash-41'), ['name' => 'Clash 41', 'code' => 'clash-41', 'site_uuid' => $hall->uuid, 'draft_revision' => 3], 200);
$pageSend($asha, 'device.update.beside', 'PATCH', $deviceOf('plain-41'), ['name' => 'Plain 41', 'code' => 'plain-41', 'entity_uuid' => $hall->uuid, 'draft_revision' => 1], 200);
// Archived, moving, another organization's.
$pageSend($asha, 'device.update.archived', 'PATCH', $deviceOf('old-07'), ['name' => 'Old 07', 'code' => 'old-07', 'draft_revision' => $revisionOf('old-07')], 422);
$pageSend($asha, 'device.update.moving', 'PATCH', $deviceOf('moving-41'), ['name' => 'Moving 41', 'code' => 'moving-41', 'draft_revision' => 1], 409);
$pageSend($asha, 'device.update.elsewhere', 'PATCH', "{$acmeDevices}/".Device::where('organization_id', $beacon->getKey())->value('uuid'), ['name' => 'B', 'code' => 'b', 'draft_revision' => 1], 404);

// Archiving.
$pageSend($asha, 'device.archive.check', 'POST', $deviceOf('retire-41').'/archive', ['draft_revision' => 'two'], 422);
$pageSend($asha, 'device.archive.stale', 'POST', $deviceOf('retire-41').'/archive', ['draft_revision' => 1], 409);
$pageSend($asha, 'device.archive.active', 'POST', $deviceOf('pump-01').'/archive', ['draft_revision' => $revisionOf('pump-01')], 422);
$pageSend($asha, 'device.archive.pending', 'POST', $deviceOf('wait-09').'/archive', ['draft_revision' => $revisionOf('wait-09')], 422);
$pageSend($asha, 'device.archive.moving', 'POST', $deviceOf('moving-41').'/archive', ['draft_revision' => 1], 409);
$pageSend($asha, 'device.archive', 'POST', $deviceOf('retire-41').'/archive', ['draft_revision' => 2], 200);
// Archiving ends its installation now.
$examples['device.archive']['moments'][] = 'data.installations.0.ended_at';
$pageSend($asha, 'device.archive.again', 'POST', $deviceOf('retire-41').'/archive', ['draft_revision' => 3], 422);
$pageSend($asha, 'device.archive.placed', 'POST', "{$acmeDevices}/{$placed['uuid']}/archive", ['draft_revision' => 1], 200);
$pageSend($asha, 'device.show.archived', 'GET', $deviceOf('retire-41'), null, 200);
// Archiving ends its installation now.
$examples['device.show.archived']['moments'][] = 'data.installations.0.ended_at';

// Vik looks at Acme's devices and may change none; at Beacon, a direct grant lets him register one at a site but not at a place.
$vik = $browser();
$vik->signIn('device-pages.login.viewer', $viewer->email);
$pageSend($vik, 'device.show.viewer', 'GET', $deviceOf('pump-01'), null, 200);
$pageSend($vik, 'device.store.viewer', 'POST', $acmeDevices, ['name' => 'Vik', 'code' => 'vik-41'], 403);
$pageSend($vik, 'device.update.viewer', 'PATCH', $deviceOf('pump-01'), [], 403);
$pageSend($vik, 'device.archive.viewer', 'POST', $deviceOf('pump-01').'/archive', [], 403);
$pageSend($vik, 'device.operation.viewer', 'GET', $deviceOf('pump-01').'/operations/00000000-0000-4000-8000-0000000d1501', null, 200);
$beaconDevices = "/api/v1/organizations/{$beacon->uuid}/devices";
$pageSend($vik, 'device.store.beacon.place', 'POST', $beaconDevices, ['name' => 'Yard 41', 'code' => 'yard-41', 'entity_uuid' => '00000000-0000-4000-8000-0000000d0c04'], 403);
$pageSend($vik, 'device.store.beacon.place-invalid', 'POST', $beaconDevices, ['name' => 'Yard 41', 'code' => 'pump-01', 'entity_uuid' => '00000000-0000-4000-8000-0000000d0c04'], 422);
$pageSend($vik, 'device.store.beacon.site', 'POST', $beaconDevices, ['name' => 'Yard 41', 'code' => 'yard-41', 'site_uuid' => '00000000-0000-4000-8000-0000000d0c04'], 201, ['data.uuid']);
$pageSend($vik, 'device.update.beacon.unplace', 'PATCH', "{$beaconDevices}/".Device::where('code', 'yard-41')->value('uuid'), ['name' => 'Yard 41', 'code' => 'yard-41', 'entity_uuid' => null, 'draft_revision' => 1], 200);

// Nora belongs to Harbour Shop and may do nothing there.
$nora = $browser();
$nora->signIn('device-pages.login.nobody', $nobody->email);
$pageSend($nora, 'device.show.no-permission', 'GET', $deviceOf('till-01', $harbour), null, 403);
$pageSend($nora, 'device.store.no-permission', 'POST', "/api/v1/organizations/{$harbour->uuid}/devices", [], 403);

$pageEffects = <<<'SQL'
    select json_build_object(
        'devices', (select json_agg(json_build_object('code', d.code, 'name', d.name, 'serial', d.serial_number, 'description', d.description, 'tags', d.tags::text,
            'attributes', d.custom_attributes::text, 'lifecycle', d.lifecycle, 'presence', d.presence, 'status', d.deployment_status, 'revision', d.draft_revision,
            'generation', d.deployment_generation, 'state_revision', d.state_revision, 'site', s.name, 'entity', e.path, 'created_by', cu.name, 'updated_by', uu.name,
            'reserved', d.reserved_source_uuid, 'placed_in_limit', d.limit_place_at is not null, 'stamped', d.created_at is not null and d.updated_at >= d.created_at) order by d.code)
            from public.devices d left join public.entities s on s.id = d.site_id left join public.entities e on e.id = d.entity_id
            left join public.users cu on cu.id = d.created_by left join public.users uu on uu.id = d.updated_by
            where d.code in ('plain-41', 'full-41b', 'placed-41', 'nowhere-41', 'clash-41', 'retire-41', 'moving-41', 'yard-41')),
        'placements', (select json_agg(json_build_object('device', d.code, 'entity', e.path, 'leaves', p.leaf_names::text, 'ended', p.ended_at is not null, 'reason', p.end_reason,
            'started_by', su.name, 'ended_by', eu.name) order by d.code, p.id)
            from public.entity_placements p join public.devices d on d.id = p.device_id join public.entities e on e.id = p.entity_id
            left join public.users su on su.id = p.started_by left join public.users eu on eu.id = p.ended_by
            where d.code in ('plain-41', 'full-41b', 'placed-41', 'nowhere-41', 'clash-41', 'retire-41', 'yard-41')),
        'parameters', (select json_agg(json_build_object('device', d.code, 'leaf', p.leaf_name, 'ended', p.ended_at is not null, 'reason', p.end_reason) order by p.id)
            from public.parameter_placements p join public.devices d on d.id = p.device_id),
        'installations', (select json_agg(json_build_object('serial', i.manufacturer_serial, 'ended', i.ended_at is not null, 'reason', i.ended_reason) order by i.id)
            from public.device_installations i where i.uuid::text like '00000000-0000-4000-8000-0000000d10%'),
        'onboardings', (select json_agg(json_build_object('source', o.source_device_id, 'released', o.released_at is not null) order by o.id)
            from public.device_onboardings o join public.devices d on d.id = o.device_id where d.code = 'retire-41'),
        'peaks', (select json_agg(json_build_object('peak', p.peak) order by p.billing_account_id) from public.billing_device_peaks p),
        'activity', (select json_agg(json_build_object('event', a.event, 'by', u.name, 'subject_type', a.subject_type, 'subject', d.code, 'subject_name', a.subject_name,
            'properties', a.properties::jsonb, 'changes', a.attribute_changes::jsonb, 'organization', o.slug) order by a.id)
            from public.activity_log a left join public.users u on u.id = a.causer_id left join public.devices d on d.uuid = a.subject_uuid
            left join public.organizations o on o.id = a.organization_id
            where a.event like 'device.%')
    )::text as effects
    SQL;
$examples['device-pages.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pageEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($pageEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['device-pages.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $pageOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// The commands section's building first, as it put it back, with the commands it made.
DB::statement("delete from public.device_commands where device_configuration_id in (select id from public.device_configurations where uuid::text like '00000000-0000-4000-8000-0000000c0c%')");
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
// Put back only what this section changed: rows it added go, children first (deleting
// every row would cascade into other sections' overrides), and rows its requests
// changed get their old values.
foreach (['device_move_devices', 'device_moves', 'device_operations', 'device_configurations', 'device_installations', 'device_onboardings',
    'entity_placements', 'parameter_placements', 'activity_log', 'entity_closure', 'devices', 'entities', 'entity_types'] as $table) {
    $same = $table === 'entity_closure' ? 'r.ancestor_id = p.ancestor_id and r.descendant_id = p.descendant_id' : 'r.id = p.id';
    DB::statement("delete from public.{$table} p where not exists (select 1 from recorded_pages.{$table} r where {$same})");
}
foreach (['devices', 'device_configurations', 'device_operations', 'device_installations', 'device_onboardings', 'entity_placements', 'parameter_placements',
    'entities', 'entity_types', 'device_moves', 'device_move_devices'] as $table) {
    $columns = array_map(static fn (object $c): string => '"'.$c->column_name.'"', DB::select(
        "select column_name from information_schema.columns where table_schema = 'public' and table_name = ? and column_name <> 'id' order by ordinal_position", [$table]));
    $set = implode(', ', $columns);
    $from = implode(', ', array_map(static fn (string $c): string => 'r.'.$c, $columns));
    $changed = DB::update("update public.{$table} p set ({$set}) = ({$from}) from recorded_pages.{$table} r where r.id = p.id and row(r.*)::text is distinct from row(p.*)::text");
    if ($changed > 0) {
        // A row put back moves in its table, and later reads without an order see it elsewhere.
        fwrite(STDERR, "record-examples: the device pages changed {$changed} row(s) of {$table} from before\n");
    }
}
DB::statement('delete from public.billing_device_peaks');
DB::statement('insert into public.billing_device_peaks select * from recorded_pages.billing_device_peaks');
DB::statement('drop schema recorded_pages cascade');
DB::table('organizations')->where('id', $acme->getKey())->update(['building_writes_enabled' => $acmeWrites]);
app(PermissionRegistrar::class)->forgetCachedPermissions();
