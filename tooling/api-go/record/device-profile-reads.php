<?php

declare(strict_types=1);

/*
 * What a person reads of an organization's device types (spec 041, Part 12l-3a): the
 * profile list with its search and filters, one profile as the studio edits it, its
 * published artifacts, its transport bindings, and the unit catalogue. Run by
 * record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`profile-reads.setup`), with ids and UUIDs of
 * their own and fixed times. Two copies of pump-01 use the chiller (one through its
 * last confirmed configuration only) and an archived copy does not count. Everything
 * is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$profileReadsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, description, category, status, revision, draft_revision, definition_hash, extensions,
                published_at, created_by, updated_by, created_at, updated_at, deleted_at) values
            (980001, '00000000-0000-4000-8000-0000000bf001', acme, 'chiller', 'Chiller', 'Cold room chiller with a setpoint.', 'hvac', 'published', 2, 3, repeat('c', 64),
                '{"vendor": {"name": "Example Cooling", "models": ["CH-1", "CH-2"]}, "empty": {}}', '2026-02-02 10:00:00+00', asha, asha,
                '2026-02-01 10:00:00+00', '2026-02-03 10:00:00+00', null),
            (980002, '00000000-0000-4000-8000-0000000bf002', acme, 'tracker_v2', 'Pallet tracker', null, 'asset-tracker', 'draft', 0, 1, null, null,
                null, asha, null, '2026-02-01 11:00:00+00', '2026-02-01 11:00:00+00', null),
            (980003, '00000000-0000-4000-8000-0000000bf003', acme, 'old-sensor', 'Old sensor', 'Retired 100% of units.', 'hvac', 'archived', 1, 2, repeat('d', 64), '[]',
                '2026-01-02 10:00:00+00', asha, asha, '2026-01-01 10:00:00+00', '2026-01-05 10:00:00+00', null),
            (980004, '00000000-0000-4000-8000-0000000bf004', acme, 'deleted-meter', 'Deleted meter', null, null, 'draft', 0, 1, null, null,
                null, asha, null, '2026-01-01 10:00:00+00', '2026-01-01 10:00:00+00', '2026-01-02 10:00:00+00'),
            (980005, '00000000-0000-4000-8000-0000000bf005', beacon, 'beacon-gauge', 'Beacon gauge', null, 'gauges', 'draft', 0, 1, null, null,
                null, null, null, '2026-01-01 10:00:00+00', '2026-01-01 10:00:00+00', null);

        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, compiled_by, created_at, updated_at) values
            (980011, '00000000-0000-4000-8000-0000000bf011', 980001, 1, repeat('1', 64),
                '{"schema_version": "device-profile.v1", "parameters": [{"uuid": "00000000-0000-4000-8000-0000000bf031", "key": "temperature", "kind": "measurement", "data_type": "number", "unit": "°C"}]}',
                'retired', '2026-02-01 12:00:00+00', asha, '2026-02-01 12:00:00+00', '2026-02-02 10:00:00+00'),
            (980012, '00000000-0000-4000-8000-0000000bf012', 980001, 2, repeat('2', 64),
                '{"schema_version": "device-profile.v1", "profile": {"code": "chiller", "empty": {}}, "parameters": [{"uuid": "00000000-0000-4000-8000-0000000bf031", "key": "temperature", "kind": "measurement", "data_type": "number", "unit": "°C"},
                  {"uuid": "00000000-0000-4000-8000-0000000bf032", "key": "setpoint", "kind": "state", "data_type": "number", "unit": "°C"}]}',
                'active', '2026-02-02 10:00:00+00', asha, '2026-02-02 10:00:00+00', '2026-02-02 10:00:00+00'),
            (980013, '00000000-0000-4000-8000-0000000bf013', 980003, 1, repeat('3', 64), '{"parameters": []}',
                'active', '2026-01-02 10:00:00+00', null, '2026-01-02 10:00:00+00', '2026-01-02 10:00:00+00');

        insert into public.profile_parameter_groups (id, uuid, device_profile_id, code, label, description, sort_order, created_at, updated_at) values
            (980021, '00000000-0000-4000-8000-0000000bf021', 980001, 'readings', 'Readings', 'What the chiller measures.', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980022, '00000000-0000-4000-8000-0000000bf022', 980001, 'controls', 'Controls', null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980023, '00000000-0000-4000-8000-0000000bf023', 980001, 'alarms', 'Alarms', null, 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameters (id, uuid, device_profile_id, parameter_group_id, key, label, description, kind, data_type, format, unit, reports_state, accepts_command,
                validation_logic, display_config, reporting_config, counter_config, sort_order, ingress_conversion, created_at, updated_at) values
            (980031, '00000000-0000-4000-8000-0000000bf031', 980001, 980021, 'temperature', 'Temperature', 'Supply air.', 'measurement', 'number', null, 'degC', true, false,
                '{"and": [{">=": [{"var": "value"}, -40]}, {"<=": [{"var": "value"}, 60]}]}', '{"decimals": 1, "chart": {}}', '{"stale_after_seconds": 900}', null, 0,
                '{"from_unit": "°F"}', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980032, '00000000-0000-4000-8000-0000000bf032', 980001, 980022, 'setpoint', 'Setpoint', null, 'state', 'number', null, '°C', true, true,
                null, null, null, null, 0, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980033, '00000000-0000-4000-8000-0000000bf033', 980001, null, 'efficiency', 'Efficiency', null, 'derived', 'number', null, 'widgets', true, false,
                null, '[]', null, null, 1, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980034, '00000000-0000-4000-8000-0000000bf034', 980001, 980021, 'runtime', 'Run hours', null, 'counter', 'integer', null, 'H', true, false,
                null, null, null, '{"rollover_at": 65535, "reset_detection": true}', 2, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980035, '00000000-0000-4000-8000-0000000bf035', 980001, 980021, 'mode', 'Mode', null, 'state', 'enum', 'mode-list', null, false, true,
                '{"in": [{"var": "value"}, ["auto", "off"]]}', null, null, null, 2, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_calculations (id, uuid, device_profile_id, target_profile_parameter_id, engine, expression, trigger, failure_policy, created_at, updated_at) values
            (980041, '00000000-0000-4000-8000-0000000bf041', 980001, 980033, 'json_logic', '{"-": [{"var": "s"}, {"var": "t"}]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_calculation_inputs (id, profile_calculation_id, profile_parameter_id, alias, created_at, updated_at) values
            (980042, 980041, 980032, 's', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980043, 980041, 980031, 't', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_alarm_templates (id, uuid, device_profile_id, code, name, type, severity, condition_config, enabled_by_default, created_at, updated_at) values
            (980052, '00000000-0000-4000-8000-0000000bf052', 980001, 'too-warm', 'Too warm', 'threshold', 'warning', '{"operator": ">", "value": 8, "for_seconds": 300}', true,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980051, '00000000-0000-4000-8000-0000000bf051', 980001, 'offline', 'Offline', 'stale', 'critical', '{}', false,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_alarm_template_parameters (id, profile_alarm_template_id, profile_parameter_id, role, created_at, updated_at) values
            (980054, 980052, 980032, 'threshold', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980053, 980052, 980031, 'subject', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, adapter_config, compile_status, created_at, updated_at) values
            (980061, '00000000-0000-4000-8000-0000000bf061', 980001, 'mqtt', 'Main broker', 'active', '{"topic": "chillers/+/live", "qos": 1, "empty": {}}', 'compiled',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980062, '00000000-0000-4000-8000-0000000bf062', 980001, 'http', 'Archive feed', 'draft', null, 'pending',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.binding_parameter_mappings (id, uuid, transport_binding_id, profile_parameter_id, direction, transport_locator, codec_config, transform_config, created_at, updated_at) values
            (980072, '00000000-0000-4000-8000-0000000bf072', 980061, 980032, 'outbound', '{"topic": "chillers/{device}/set"}', null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (980071, '00000000-0000-4000-8000-0000000bf071', 980061, 980031, 'inbound', '{"path": "$.t"}', '{"type": "json"}', '{"scale": 0.1, "offset": []}', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        -- Three copies of pump-01: one applies the chiller's current artifact, one only
        -- last confirmed its first, and an archived one does not count.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', 980081, 'uuid', '00000000-0000-4000-8000-0000000bf081', 'code', 'chiller-01',
            'name', 'Chiller 01', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000bf091', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000bf091',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000bf091')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', 980082, 'uuid', '00000000-0000-4000-8000-0000000bf082', 'code', 'chiller-02',
            'name', 'Chiller 02', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null,
            'applied_configuration_uuid', null, 'desired_configuration_uuid', null,
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000bf092')) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', 980083, 'uuid', '00000000-0000-4000-8000-0000000bf083', 'code', 'chiller-03',
            'name', 'Chiller 03', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'lifecycle', 'archived',
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000bf093', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000bf093',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000bf093')) made;
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (980091, '00000000-0000-4000-8000-0000000bf091', 980081, 980012, 1, repeat('a', 64), '{}', '2026-02-02 11:00:00+00'),
            (980092, '00000000-0000-4000-8000-0000000bf092', 980082, 980011, 1, repeat('a', 64), '{}', '2026-02-02 11:00:00+00'),
            (980093, '00000000-0000-4000-8000-0000000bf093', 980083, 980012, 1, repeat('a', 64), '{}', '2026-02-02 11:00:00+00');
    end
    $$;
    SQL;
DB::unprepared($profileReadsSetup);
$examples['profile-reads.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileReadsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileReadsOrder = [];
$profileRead = static function (object $who, string $name, string $path, int $status) use (&$profileReadsOrder, $expect): void {
    $expect($who->send("profile-reads.{$name}", 'GET', $path), $status, "profile-reads.{$name}");
    $profileReadsOrder[] = "profile-reads.{$name}";
};
$profiles = '/api/v1/organizations/'.$acme->uuid.'/device-profiles';
$chiller = $profiles.'/00000000-0000-4000-8000-0000000bf001';
$tracker = $profiles.'/00000000-0000-4000-8000-0000000bf002';

$profileGuest = $browser();
$profileRead($profileGuest, 'index.guest', $profiles, 401);
$profileRead($profileGuest, 'units.guest', '/api/v1/units', 401);

$profileAsha = $browser();
$profileAsha->signIn('profile-reads.login.admin', $admin->email);
$profileRead($profileAsha, 'index', $profiles, 200);
foreach ([
    'search' => '?search=asset%20tracker', 'search.case' => '?search=CHILL', 'search.separators' => '?search=tracker_v2',
    'search.percent' => '?search=100%25', 'search.blank' => '?search=', 'status.archived' => '?status=archived',
    'status.published' => '?status=published', 'category' => '?category=hvac', 'page' => '?per_page=1&page=2',
    'page.past' => '?page=9', 'per-page.spaced' => '?per_page=%202',
] as $which => $query) {
    $profileRead($profileAsha, "index.{$which}", $profiles.$query, 200);
}
foreach (['status.unknown' => '?status=retired', 'per-page.large' => '?per_page=101', 'page.zero' => '?page=0',
    'search.long' => '?search='.str_repeat('a', 256), 'search.array' => '?search[]=a', 'per-page.decimal' => '?per_page=2.0'] as $which => $query) {
    $profileRead($profileAsha, "index.{$which}", $profiles.$query, 422);
}
$profileRead($profileAsha, 'show', $chiller, 200);
$profileRead($profileAsha, 'show.draft', $tracker, 200);
$profileRead($profileAsha, 'show.archived', $profiles.'/00000000-0000-4000-8000-0000000bf003', 200);
$profileRead($profileAsha, 'show.deleted', $profiles.'/00000000-0000-4000-8000-0000000bf004', 404);
$profileRead($profileAsha, 'show.elsewhere', $profiles.'/00000000-0000-4000-8000-0000000bf005', 404);
$profileRead($profileAsha, 'show.unknown', $profiles.'/00000000-0000-4000-8000-0000000bffff', 404);
$profileRead($profileAsha, 'artifacts', $chiller.'/artifacts', 200);
$profileRead($profileAsha, 'artifacts.page', $chiller.'/artifacts?page=2', 200);
$profileRead($profileAsha, 'artifacts.page-zero', $chiller.'/artifacts?page=0', 422);
$profileRead($profileAsha, 'artifacts.none', $tracker.'/artifacts', 200);
$profileRead($profileAsha, 'artifacts.elsewhere', $profiles.'/00000000-0000-4000-8000-0000000bf005/artifacts', 404);
$profileRead($profileAsha, 'active', $chiller.'/artifacts/active', 200);
$profileRead($profileAsha, 'active.archived', $profiles.'/00000000-0000-4000-8000-0000000bf003/artifacts/active', 200);
$profileRead($profileAsha, 'active.none', $tracker.'/artifacts/active', 404);
$profileRead($profileAsha, 'revision', $chiller.'/artifacts/2', 200);
$profileRead($profileAsha, 'revision.retired', $chiller.'/artifacts/1', 200);
$profileRead($profileAsha, 'revision.unknown', $chiller.'/artifacts/9', 404);
$profileRead($profileAsha, 'revision.elsewhere', $profiles.'/00000000-0000-4000-8000-0000000bf005/artifacts/1', 404);
$profileRead($profileAsha, 'bindings', $chiller.'/transport-bindings', 200);
$profileRead($profileAsha, 'bindings.none', $tracker.'/transport-bindings', 200);
$profileRead($profileAsha, 'bindings.elsewhere', $profiles.'/00000000-0000-4000-8000-0000000bf005/transport-bindings', 404);
$profileRead($profileAsha, 'units', '/api/v1/units', 200);
$profileRead($profileAsha, 'harbour.index', '/api/v1/organizations/'.$harbour->uuid.'/device-profiles', 200);

// Vik is a member of Acme (profiles to read, no transport bindings) and a moderator
// in Beacon Labs.
$profileVik = $browser();
$profileVik->signIn('profile-reads.login.viewer', $viewer->email);
$profileRead($profileVik, 'viewer.index', $profiles, 200);
$profileRead($profileVik, 'viewer.show', $chiller, 200);
$profileRead($profileVik, 'viewer.artifacts', $chiller.'/artifacts', 200);
$profileRead($profileVik, 'viewer.active', $chiller.'/artifacts/active', 200);
$profileRead($profileVik, 'viewer.bindings', $chiller.'/transport-bindings', 403);
$profileRead($profileVik, 'viewer.bindings.elsewhere', $profiles.'/00000000-0000-4000-8000-0000000bf005/transport-bindings', 403);
$profileRead($profileVik, 'viewer.units', '/api/v1/units', 200);
$profileRead($profileVik, 'manager.index', '/api/v1/organizations/'.$beacon->uuid.'/device-profiles', 200);
$profileRead($profileVik, 'manager.show', '/api/v1/organizations/'.$beacon->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bf005', 200);

$profileNora = $browser();
$profileNora->signIn('profile-reads.login.nobody', $nobody->email);
$profileRead($profileNora, 'nobody.index', $profiles, 403);
$profileRead($profileNora, 'nobody.show', $chiller, 403);
$profileRead($profileNora, 'nobody.units', '/api/v1/units', 200);

$examples['profile-reads.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileReadsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.device_configurations where id between 980000 and 980999;
    delete from public.devices where id between 980000 and 980999;
    delete from public.binding_parameter_mappings where id between 980000 and 980999;
    delete from public.transport_bindings where id between 980000 and 980999;
    delete from public.profile_alarm_template_parameters where id between 980000 and 980999;
    delete from public.profile_alarm_templates where id between 980000 and 980999;
    delete from public.profile_calculation_inputs where id between 980000 and 980999;
    delete from public.profile_calculations where id between 980000 and 980999;
    delete from public.profile_parameters where id between 980000 and 980999;
    delete from public.profile_parameter_groups where id between 980000 and 980999;
    delete from public.device_profile_artifacts where id between 980000 and 980999;
    delete from public.device_profiles where id between 980000 and 980999;
    SQL);
