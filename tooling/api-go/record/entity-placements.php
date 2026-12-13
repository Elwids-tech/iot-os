<?php

declare(strict_types=1);

/*
 * Where a device is in the hierarchy (spec 041, Part 13e; spec 009 FR-009): placing a
 * device at an entity under leaf names, moving it, taking it out, where it has been,
 * and the devices placed at an entity or in its branch. Run by record-examples.php, in
 * its scope. The fixtures are SQL a Go test runs again (`placements.setup`); everything
 * made here goes at the end.
 */

use Illuminate\Support\Facades\DB;

$placementsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        site_type bigint := (select id from public.entity_types where organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and key = 'site');
        meter_artifact bigint := (select a.id from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where p.code = 'meter');
        profile text := '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000e0a01","key":"temp","label":"Temperature","data_type":"number","reports_state":true},'
            '{"uuid":"00000000-0000-4000-8000-0000000e0a02","key":"flow","label":"Flow","data_type":"number","reports_state":true}]}';
    begin
        -- A bay type that takes no devices.
        insert into public.entity_types (id, uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone, carries_location, preset_keys, created_at, updated_at) values
            (987001, '00000000-0000-4000-8000-0000000e0b01', acme, 'bay987', 'Bay', true, '[]', '[]', false, false, false, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        -- A plant with a line under it, the line holding a point named "temp"; a bay; an archived store.
        insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, timezone, archived_at, created_at, updated_at) values
            (987011, '00000000-0000-4000-8000-0000000e0c01', acme, site_type, null, 'Plant 987', 'Plant987', 0, 'Plant987', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (987012, '00000000-0000-4000-8000-0000000e0c02', acme, site_type, 987011, 'Line 987', 'Line987', 1, 'Plant987/Line987', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (987013, '00000000-0000-4000-8000-0000000e0c03', acme, 987001, 987012, 'Temperature', 'temp', 2, 'Plant987/Line987/temp', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (987014, '00000000-0000-4000-8000-0000000e0c04', acme, 987001, null, 'Bay 987', 'Bay987', 0, 'Bay987', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (987015, '00000000-0000-4000-8000-0000000e0c05', acme, site_type, null, 'Old store', 'OldStore987', 0, 'OldStore987', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values
            (987011, 987011, 0), (987012, 987012, 0), (987011, 987012, 1), (987013, 987013, 0), (987012, 987013, 1), (987011, 987013, 2),
            (987014, 987014, 0), (987015, 987015, 0);

        -- A meter whose parameters are temp and flow, a second one with none yet, and one of Beacon's.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            applied_configuration_uuid, last_applied_configuration_uuid, created_by, created_at, updated_at) values
            (987021, '00000000-0000-4000-8000-0000000e0d01', acme, 'meter-987', 'Meter 987', 'active', 'online', 'applied', 1, 1, 0,
                '00000000-0000-4000-8000-0000000e0e01', '00000000-0000-4000-8000-0000000e0e01', asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (987022, '00000000-0000-4000-8000-0000000e0d02', acme, 'gauge-987', 'Gauge 987', 'registered', 'unseen', 'inactive', 1, 0, 0,
                null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (987023, '00000000-0000-4000-8000-0000000e0d03', beacon, 'beacon-987', 'Beacon 987', 'registered', 'unseen', 'inactive', 1, 0, 0,
                null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000e0e01', 987021, meter_artifact, 1, repeat('7', 64), jsonb_build_object('profile_canonical_json', profile), '2026-01-10 09:00:00+00');

        -- History: the plant made on 10 January; the line made under the bay then moved to
        -- the plant on 1 March; an annex made under the plant, in the bay's group for a
        -- while, moved out on 1 March and renamed on 1 April. A sensor sat at the annex
        -- from before history was kept until 20 February, then at the bay; the meter's
        -- flow sat at the annex from 20 January to 25 February.
        insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, timezone, archived_at, created_at, updated_at) values
            (987016, '00000000-0000-4000-8000-0000000e0c06', acme, site_type, null, 'Annex 987', 'Annex987', 0, 'Annex987', null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values (987016, 987016, 0);
        insert into public.entity_changes (id, organization_id, entity_id, kind, old_parent_id, new_parent_id, old_path_name, new_path_name, old_type_id, new_type_id, user_id, changed_at) values
            (987101, acme, 987011, 'created', null, null, null, 'Plant987', null, site_type, asha, '2026-01-10 09:00:00'),
            (987102, acme, 987012, 'created', null, 987014, null, 'Line987', null, site_type, asha, '2026-01-10 09:00:00'),
            (987103, acme, 987016, 'created', null, 987011, null, 'Annex', null, site_type, null, '2026-01-10 09:00:00'),
            (987104, acme, 987012, 'moved', 987014, 987011, 'Line987', 'Line987', site_type, site_type, asha, '2026-03-01 08:00:00'),
            (987105, acme, 987016, 'moved', 987011, null, 'Annex', 'Annex', site_type, site_type, asha, '2026-03-01 08:00:00'),
            (987106, acme, 987016, 'renamed', null, null, 'Annex', 'Annex987', site_type, site_type, asha, '2026-04-01 08:00:00');
        insert into public.entity_memberships (id, organization_id, member_id, group_id, group_type_id, started_at, ended_at, end_reason, started_by, ended_by) values
            (987111, acme, 987016, 987014, 987001, '2026-01-12 08:00:00', '2026-03-05 08:00:00', 'removed', asha, asha);
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            applied_configuration_uuid, last_applied_configuration_uuid, created_by, created_at, updated_at) values
            (987024, '00000000-0000-4000-8000-0000000e0d04', acme, 'sensor-987', 'Sensor 987', 'registered', 'unseen', 'inactive', 1, 0, 0,
                null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.entity_placements (id, uuid, organization_id, device_id, entity_id, leaf_names, started_at, ended_at, end_reason, started_by, ended_by) values
            (987121, '00000000-0000-4000-8000-0000000e0f01', acme, 987024, 987016, null, null, '2026-02-20 08:00:00', 'moved', null, asha),
            (987122, '00000000-0000-4000-8000-0000000e0f02', acme, 987024, 987014, null, '2026-02-20 08:00:00', null, null, asha, null);
        insert into public.parameter_placements (id, uuid, organization_id, device_id, parameter_uuid, parameter_key, entity_id, leaf_name, started_at, ended_at, end_reason, started_by, ended_by) values
            (987131, '00000000-0000-4000-8000-0000000e0f11', acme, 987021, '00000000-0000-4000-8000-0000000e0a02', 'flow', 987016, 'annex_flow', '2026-01-20 08:00:00', '2026-02-25 08:00:00', 'removed', asha, asha);
    end $$;
    SQL;

DB::unprepared($placementsSetup);
$examples['placements.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $placementsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$placementsOrder = [];
$placementsBase = '/api/v1/organizations/'.$acme->uuid;
$placementsMeter = $placementsBase.'/devices/00000000-0000-4000-8000-0000000e0d01';
$placementsGauge = $placementsBase.'/devices/00000000-0000-4000-8000-0000000e0d02';
$placementsPlant = '00000000-0000-4000-8000-0000000e0c01';
$placementsLine = '00000000-0000-4000-8000-0000000e0c02';
$placementsCall = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$placementsOrder, $expect): void {
    $expect($who->send("placements.{$name}", $method, $path, $body), $status, "placements.{$name}");
    $placementsOrder[] = "placements.{$name}";
};

$placementsVik = $browser();
$placementsVik->signIn('placements.login.viewer', $viewer->email);
$placementsAsha = $browser();
$placementsAsha->signIn('placements.login', $admin->email);

$placementsCall($placementsVik, 'viewer.place', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine], 403);
$placementsCall($placementsVik, 'viewer.unplace', 'DELETE', $placementsMeter.'/placement', null, 403);
$placementsCall($placementsAsha, 'place.invalid', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => 'nope', 'leaf_names' => ['00000000-0000-4000-8000-0000000e0a01' => str_repeat('x', 65)]], 422);
$placementsCall($placementsAsha, 'place.missing', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => '00000000-0000-4000-8000-0000000effff'], 422);
$placementsCall($placementsAsha, 'place.bay', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => '00000000-0000-4000-8000-0000000e0c04'], 422);
$placementsCall($placementsAsha, 'place.archived', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => '00000000-0000-4000-8000-0000000e0c05'], 422);
$placementsCall($placementsAsha, 'place.clash', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine], 422);
$placementsCall($placementsAsha, 'place.unknown-leaf', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine, 'leaf_names' => ['00000000-0000-4000-8000-0000000e0aff' => 'other']], 422);
$placementsCall($placementsAsha, 'place.bad-leaf', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine, 'leaf_names' => ['00000000-0000-4000-8000-0000000e0a01' => 'line temp']], 422);
$placementsCall($placementsAsha, 'place.line', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine, 'leaf_names' => ['00000000-0000-4000-8000-0000000e0a01' => 'line_temp']], 200);
$placementsCall($placementsAsha, 'place.same', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsLine, 'leaf_names' => ['00000000-0000-4000-8000-0000000e0a01' => 'line_temp']], 200);
$placementsCall($placementsAsha, 'place.plant', 'PUT', $placementsMeter.'/placement', ['entity_uuid' => $placementsPlant], 200);
$placementsCall($placementsAsha, 'place.gauge', 'PUT', $placementsGauge.'/placement', ['entity_uuid' => $placementsLine], 200);
$placementsCall($placementsAsha, 'place.other-organization', 'PUT', $placementsBase.'/devices/00000000-0000-4000-8000-0000000e0d03/placement', ['entity_uuid' => $placementsLine], 404);
$placementsCall($placementsAsha, 'history', 'GET', $placementsMeter.'/placements', null, 200);
$placementsCall($placementsVik, 'viewer.history', 'GET', $placementsMeter.'/placements', null, 200);
$placementsCall($placementsAsha, 'devices', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/devices', null, 200);
$placementsCall($placementsAsha, 'devices.branch', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/devices?branch=1', null, 200);
$placementsCall($placementsAsha, 'devices.branch.page-two', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/devices?branch=1&page=2', null, 200);
$placementsCall($placementsAsha, 'devices.invalid', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/devices?branch=yes&page=0', null, 422);
$placementsCall($placementsVik, 'viewer.devices', 'GET', $placementsBase.'/entities/'.$placementsLine.'/devices', null, 200);

// One parameter placed apart (points): the meter sits at the plant now, with temp and flow.
$placementsTemp = $placementsMeter.'/parameters/00000000-0000-4000-8000-0000000e0a01/placement';
$placementsFlow = $placementsMeter.'/parameters/00000000-0000-4000-8000-0000000e0a02/placement';
$placementsCall($placementsVik, 'viewer.point', 'PUT', $placementsFlow, ['entity_uuid' => $placementsLine], 403);
$placementsCall($placementsAsha, 'point.invalid', 'PUT', $placementsFlow, ['leaf_name' => str_repeat('x', 65)], 422);
$placementsCall($placementsAsha, 'point.missing', 'PUT', $placementsFlow, ['entity_uuid' => '00000000-0000-4000-8000-0000000effff'], 422);
$placementsCall($placementsAsha, 'point.unknown-parameter', 'PUT', $placementsMeter.'/parameters/00000000-0000-4000-8000-0000000e0aff/placement', ['entity_uuid' => $placementsLine], 422);
$placementsCall($placementsAsha, 'point.bay', 'PUT', $placementsFlow, ['entity_uuid' => '00000000-0000-4000-8000-0000000e0c04'], 422);
$placementsCall($placementsAsha, 'point.archived', 'PUT', $placementsFlow, ['entity_uuid' => '00000000-0000-4000-8000-0000000e0c05'], 422);
$placementsCall($placementsAsha, 'point.clash', 'PUT', $placementsTemp, ['entity_uuid' => $placementsLine], 422);
$placementsCall($placementsAsha, 'point.bad-leaf', 'PUT', $placementsFlow, ['entity_uuid' => $placementsLine, 'leaf_name' => 'line flow'], 422);
$placementsCall($placementsAsha, 'point.line', 'PUT', $placementsFlow, ['entity_uuid' => $placementsLine, 'leaf_name' => 'line_flow'], 200);
$placementsCall($placementsAsha, 'point.same', 'PUT', $placementsFlow, ['entity_uuid' => $placementsLine, 'leaf_name' => 'line_flow'], 200);
$placementsCall($placementsAsha, 'point.renamed', 'PUT', $placementsFlow, ['entity_uuid' => $placementsLine, 'leaf_name' => 'flow2'], 200);
// Its own name at the plant, where the meter's placement holds it: the parameter itself is left out.
$placementsCall($placementsAsha, 'point.own-name', 'PUT', $placementsTemp, ['entity_uuid' => $placementsPlant, 'leaf_name' => ' temp '], 200);
foreach (['point.line', 'point.same', 'point.renamed', 'point.own-name'] as $which) {
    $examples['placements.'.$which]['generated'] = ['data.uuid'];
    $examples['placements.'.$which]['moments'] = ['data.started_at'];
}

// The points, with the runtime's latest readings: a number, a text, a location fix
// (not a scalar, so unknown) and a reading of another parameter.
$placementsLatest = ['status' => 200, 'body' => json_encode(['data' => ['00000000-0000-4000-8000-0000000e0d01' => ['data' => [
    ['parameter_uuid' => '00000000-0000-4000-8000-0000000e0a02', 'value' => 12.5, 'quality' => 'good', 'observed_at' => '2026-12-01T10:00:00.000000Z', 'received_at' => '2026-12-01T10:00:01.000000Z'],
    ['parameter_uuid' => '00000000-0000-4000-8000-0000000e0a01', 'value' => ['lat' => 1, 'lon' => 2]],
    ['parameter_uuid' => '00000000-0000-4000-8000-0000000e0aff', 'value' => 'other'],
]]]], JSON_UNESCAPED_SLASHES)];
$placementsAsha->runtime = $placementsLatest;
$placementsCall($placementsAsha, 'points', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/points', null, 200);
$placementsCall($placementsAsha, 'points.branch', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/points?branch=1', null, 200);
$placementsAsha->runtime = ['status' => 500, 'body' => '{"message":"down"}'];
$placementsCall($placementsAsha, 'points.runtime-down', 'GET', $placementsBase.'/entities/'.$placementsLine.'/points', null, 200);
$placementsCall($placementsAsha, 'points.page-two', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/points?branch=1&page=2', null, 200);
$placementsCall($placementsAsha, 'points.invalid', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/points?branch=2', null, 422);
$placementsVik->runtime = ['status' => 500, 'body' => '{"message":"down"}'];
$placementsCall($placementsVik, 'viewer.points', 'GET', $placementsBase.'/entities/'.$placementsLine.'/points', null, 200);
$placementsCall($placementsAsha, 'point.unplace', 'DELETE', $placementsFlow, null, 204);
$placementsCall($placementsAsha, 'point.unplace.again', 'DELETE', $placementsFlow, null, 204);

// History: an entity's, a group's, a device's, and a branch as it was at past times.
$placementsAnnex = $placementsBase.'/entities/00000000-0000-4000-8000-0000000e0c06';
$placementsBay = $placementsBase.'/entities/00000000-0000-4000-8000-0000000e0c04';
$placementsSensor = $placementsBase.'/devices/00000000-0000-4000-8000-0000000e0d04';
$placementsCall($placementsAsha, 'entity-history', 'GET', $placementsAnnex.'/history', null, 200);
$placementsCall($placementsVik, 'viewer.entity-history', 'GET', $placementsAnnex.'/history', null, 200);
$placementsCall($placementsAsha, 'entity-history.group', 'GET', $placementsBay.'/history', null, 200);
$placementsCall($placementsAsha, 'entity-history.page-two', 'GET', $placementsAnnex.'/history?page=2', null, 200);
$placementsCall($placementsAsha, 'entity-history.invalid', 'GET', $placementsAnnex.'/history?page=0', null, 422);
$placementsCall($placementsAsha, 'place-history', 'GET', $placementsSensor.'/place-history', null, 200);
$placementsCall($placementsVik, 'viewer.place-history', 'GET', $placementsSensor.'/place-history', null, 200);
$placementsCall($placementsAsha, 'place-history.invalid', 'GET', $placementsSensor.'/place-history?page=x', null, 422);
$placementsCall($placementsAsha, 'branch-at.before', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at?time=2025-06-01', null, 200);
$placementsCall($placementsAsha, 'branch-at.february', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at?time=2026-02-01T00:00:00Z', null, 200);
$placementsCall($placementsAsha, 'branch-at.bay', 'GET', $placementsBay.'/branch-at?time=2026-02-01T00:00:00Z', null, 200);
$placementsCall($placementsAsha, 'branch-at.bay.march', 'GET', $placementsBay.'/branch-at?time='.rawurlencode('2026-03-02T00:00:00+02:00'), null, 200);
$placementsCall($placementsAsha, 'branch-at.june', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at?time=2026-06-01T00:00:00Z&page=1', null, 200);
$placementsCall($placementsVik, 'viewer.branch-at', 'GET', $placementsAnnex.'/branch-at?time=2026-02-01', null, 200);
$placementsCall($placementsAsha, 'branch-at.missing', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at', null, 422);
$placementsCall($placementsAsha, 'branch-at.future', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at?time=2999-01-01', null, 422);
$placementsCall($placementsAsha, 'branch-at.not-a-time', 'GET', $placementsBase.'/entities/'.$placementsPlant.'/branch-at?time=soon&page=0', null, 422);

$placementsCall($placementsAsha, 'unplace', 'DELETE', $placementsMeter.'/placement', null, 204);
$placementsCall($placementsAsha, 'unplace.again', 'DELETE', $placementsMeter.'/placement', null, 204);
$placementsCall($placementsAsha, 'history.after', 'GET', $placementsMeter.'/placements', null, 200);

foreach (['place.line', 'place.same'] as $which) {
    $examples['placements.'.$which]['generated'] = ['data.uuid'];
    $examples['placements.'.$which]['moments'] = ['data.started_at'];
}
foreach (['place.plant', 'place.gauge'] as $which) {
    $examples['placements.'.$which]['generated'] = ['data.uuid'];
    $examples['placements.'.$which]['moments'] = ['data.started_at'];
}
foreach (['history', 'viewer.history'] as $which) {
    $examples['placements.'.$which]['generated'] = ['data.0.uuid', 'data.1.uuid'];
    $examples['placements.'.$which]['moments'] = ['data.0.started_at', 'data.1.started_at', 'data.1.ended_at'];
}
$examples['placements.history.after']['generated'] = ['data.0.uuid', 'data.1.uuid'];
$examples['placements.history.after']['moments'] = ['data.0.started_at', 'data.0.ended_at', 'data.1.started_at', 'data.1.ended_at'];

$placementsEffects = <<<'SQL'
    select json_build_object(
        'placements', (select json_agg(json_build_object('device', d.code, 'entity', e.path, 'leaf_names', p.leaf_names, 'ended', p.ended_at is not null,
            'end_reason', p.end_reason, 'started_by', p.started_by, 'ended_by', p.ended_by) order by p.id)
            from public.entity_placements p join public.devices d on d.id = p.device_id join public.entities e on e.id = p.entity_id where p.device_id between 987021 and 987023),
        'devices', (select json_agg(json_build_object('code', d.code, 'entity', d.entity_id, 'site', d.site_id) order by d.id)
            from public.devices d where d.id between 987021 and 987023),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'causer', l.causer_id, 'organization', l.organization_id, 'properties', l.properties::jsonb) order by l.id)
            from public.activity_log l where l.event in ('device.placed', 'device.unplaced', 'parameter.placed', 'parameter.unplaced')),
        'points', (select json_agg(json_build_object('device', d.code, 'parameter_uuid', p.parameter_uuid, 'parameter_key', p.parameter_key, 'entity', e.path,
            'leaf_name', p.leaf_name, 'ended', p.ended_at is not null, 'end_reason', p.end_reason, 'started_by', p.started_by, 'ended_by', p.ended_by) order by p.id)
            from public.parameter_placements p join public.devices d on d.id = p.device_id join public.entities e on e.id = p.entity_id where p.device_id between 987021 and 987023)
    )::text as effects
    SQL;
$examples['placements.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $placementsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($placementsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['placements.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $placementsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event in ('device.placed', 'device.unplaced', 'parameter.placed', 'parameter.unplaced');
    delete from public.parameter_placements where device_id between 987021 and 987023;
    delete from public.entity_placements where device_id between 987021 and 987024;
    delete from public.device_configurations where device_id between 987021 and 987023;
    delete from public.entity_memberships where id = 987111;
    delete from public.entity_changes where id between 987101 and 987106;
    delete from public.devices where id between 987021 and 987024;
    delete from public.entity_closure where descendant_id between 987011 and 987016;
    delete from public.entities where id between 987011 and 987016;
    delete from public.entity_types where id = 987001;
    SQL);
