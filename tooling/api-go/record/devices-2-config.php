<?php

declare(strict_types=1);

/*
 * A device's configuration and lifecycle (spec 041, T058, Part D2): saving its draft,
 * the mappings a profile suggests, checking the draft with the runtime, activating it
 * (or rolling back to an earlier configuration), deactivating it, and resuming or
 * stopping it under an operation UUID the person chose. Required by record-examples.php,
 * with its cast in scope.
 *
 * The fixtures are made by SQL a Go test runs again (`device-config.setup`); rows from
 * before are never changed, and everything made is taken away at the end.
 */

use App\Domain\DeviceProfiles\Support\CanonicalJson;
use App\Domain\Devices\Models\Device;
use Illuminate\Support\Facades\DB;

$configTables = ['devices', 'device_configurations', 'device_operations', 'device_outbox', 'device_onboardings', 'device_discovery_candidates', 'device_profiles',
    'device_profile_artifacts', 'profile_parameters', 'transport_bindings', 'binding_parameter_mappings', 'device_moves', 'device_move_devices', 'activity_log', 'billing_device_peaks'];
DB::statement('create schema if not exists recorded_config');
foreach ($configTables as $table) {
    DB::statement("create table recorded_config.{$table} as table public.{$table}");
}

$configSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line bigint := (select id from public.sparkplug_gateways where edge_node_id = 'line-1');
        building bigint := (select id from public.sparkplug_gateways where edge_node_id = 'building-1');
        meter_artifact bigint := (select a.id from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where p.code = 'meter');
        valve bigint := (select id from public.devices where code = 'valve-05');
        profile bigint := nextval('public.device_profiles_id_seq');
        retired_profile bigint := nextval('public.device_profiles_id_seq');
        artifact bigint := nextval('public.device_profile_artifacts_id_seq');
        retired_artifact bigint := nextval('public.device_profile_artifacts_id_seq');
        direct bigint := nextval('public.transport_bindings_id_seq');
        scaled bigint := nextval('public.transport_bindings_id_seq');
        move bigint := nextval('public.device_moves_id_seq');
        definition jsonb := '{"name": "Config meter / é", "scale": 1.0, "ratio": 2.50, "big": 1e2, "empty": {}, "listed": {"0": "a", "1": "b"}, "flipped": {"1": "a", "0": "b"},
            "keys": {"10": 1, "9": 2, "B": 3, "a": 4}, "parameters": [
            {"uuid": "00000000-0000-4000-8000-0000000d2021", "key": "temperature", "label": "Temperature", "kind": "measurement", "data_type": "number", "reports_state": true, "accepts_command": false, "ingress_conversion": null},
            {"uuid": "00000000-0000-4000-8000-0000000d2022", "key": "setpoint", "label": "Setpoint", "kind": "setting", "data_type": "number", "reports_state": true, "accepts_command": true},
            {"uuid": "00000000-0000-4000-8000-0000000d2023", "key": "running", "label": "Running", "kind": "state", "data_type": "boolean", "reports_state": true, "accepts_command": false},
            {"uuid": "00000000-0000-4000-8000-0000000d2024", "key": "comfort", "label": "Comfort", "kind": "derived", "data_type": "number", "reports_state": true},
            {"uuid": "00000000-0000-4000-8000-0000000d2025", "key": "energy", "label": "Energy", "kind": "counter", "data_type": "integer", "reports_state": true, "accepts_command": false,
                "ingress_conversion": {"source_unit": "Wh", "multiplier": 0.001, "offset": 0}, "counter_config": {"monotonic": true}},
            {"uuid": "00000000-0000-4000-8000-0000000d2026", "key": "serial", "label": "Serial", "kind": "attribute", "data_type": "string", "reports_state": false}]}';
        metrics jsonb := '[{"name": "temperature", "datatype": "Double"}, {"name": "setpoint", "datatype": "Float"}, {"name": "setpoint_cmd", "datatype": "Float"},
            {"name": "running", "datatype": "Boolean"}, {"name": "energy_wh", "datatype": "Double"}, {"name": "label", "datatype": "String"}]';
        mapped jsonb := '[{"conversion_mode": "profile", "ingress_conversion": null, "parameter_uuid": "00000000-0000-4000-8000-0000000d2021", "metric": "temperature", "datatype": "Double", "command_metric": null, "command_datatype": null}]';
    begin
        -- A profile of Acme's with one published revision, and an archived one.
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_by, created_at, updated_at) values
            (profile, '00000000-0000-4000-8000-0000000d2001', acme, 'config-meter', 'Config meter', 'published', 1, 1, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (retired_profile, '00000000-0000-4000-8000-0000000d2002', acme, 'retired-meter', 'Retired meter', 'archived', 1, 1, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, compiled_by, created_at, updated_at) values
            (artifact, '00000000-0000-4000-8000-0000000d2011', profile, 1, repeat('a', 64), definition, 'active', '2026-01-10 09:00:00+00', asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (retired_artifact, '00000000-0000-4000-8000-0000000d2012', retired_profile, 1, repeat('b', 64), definition, 'active', '2026-01-10 09:00:00+00', asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.profile_parameters (uuid, device_profile_id, key, label, kind, data_type, reports_state, accepts_command, created_at, updated_at)
            select (p->>'uuid')::uuid, profile, p->>'key', p->>'label', p->>'kind', p->>'data_type', (p->>'reports_state')::boolean, coalesce((p->>'accepts_command')::boolean, false),
                '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from jsonb_array_elements(definition->'parameters') p;
        -- Its bindings: a direct one, and one that scales its values (left out).
        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, created_at, updated_at) values
            (direct, '00000000-0000-4000-8000-0000000d2031', profile, 'sparkplug', 'Plant floor', 'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (scaled, '00000000-0000-4000-8000-0000000d2032', profile, 'sparkplug', 'Scaled', 'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.binding_parameter_mappings (uuid, transport_binding_id, profile_parameter_id, direction, transport_locator, codec_config, transform_config, created_at, updated_at)
            select m.uuid::uuid, m.binding, (select id from public.profile_parameters where uuid = m.parameter::uuid), m.direction, m.locator::jsonb, m.codec::jsonb, m.transform::jsonb,
                '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from (values
                ('00000000-0000-4000-8000-0000000d2041', direct, '00000000-0000-4000-8000-0000000d2021', 'ingress', '{"metric_name": "temperature"}', null, null),
                ('00000000-0000-4000-8000-0000000d2042', direct, '00000000-0000-4000-8000-0000000d2022', 'ingress', '{"metric": "setpoint"}', null, '{}'),
                ('00000000-0000-4000-8000-0000000d2043', direct, '00000000-0000-4000-8000-0000000d2022', 'egress', '{"metric": "setpoint_cmd"}', '[]', null),
                ('00000000-0000-4000-8000-0000000d2044', direct, '00000000-0000-4000-8000-0000000d2023', 'bidirectional', '{"metric_name": "running"}', null, null),
                ('00000000-0000-4000-8000-0000000d2045', direct, '00000000-0000-4000-8000-0000000d2024', 'ingress', '{"metric": "comfort"}', null, null),
                ('00000000-0000-4000-8000-0000000d2046', direct, '00000000-0000-4000-8000-0000000d2026', 'ingress', '{"metric": "serial"}', null, null),
                ('00000000-0000-4000-8000-0000000d2047', direct, '00000000-0000-4000-8000-0000000d2025', 'egress', '{"metric": "energy_wh"}', null, null),
                ('00000000-0000-4000-8000-0000000d2048', scaled, '00000000-0000-4000-8000-0000000d2021', 'ingress', '{"metric": "temperature"}', null, '{"scale": 2}'),
                ('00000000-0000-4000-8000-0000000d2049', scaled, '00000000-0000-4000-8000-0000000d2023', 'ingress', '{"metric": ""}', null, null)
              ) as m(uuid, binding, parameter, direction, locator, codec, transform);

        -- Discovered sources: the new device's, a rejected one, the configured devices', one behind an
        -- adapter's gateway, Beacon's, and one another device is being set up from.
        insert into public.device_discovery_candidates (uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, session_id, birth_revision, metrics, last_seen_at, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000d2051', acme, line, 'src-cfg-41', 'pending', 'online', 'session-cfg', 2, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2052', acme, line, 'src-rejected', 'rejected', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2053', acme, line, 'src-cfg-42', 'approved', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2054', acme, line, 'src-cfg-43', 'approved', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2055', acme, line, 'src-cfg-45', 'approved', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2056', acme, line, 'src-cfg-46', 'approved', 'online', 'session-cfg', 3, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2057', acme, building, 'vav-cfg', 'pending', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2058', beacon, line, 'src-beacon', 'pending', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            ('00000000-0000-4000-8000-0000000d2059', acme, line, 'src-claimed', 'pending', 'online', 'session-cfg', 1, metrics, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_onboardings (uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id, mode, source_device_id, request_hash, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000d2091', acme, valve, line, meter_artifact, 'guided', 'src-claimed', repeat('c', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00');

        -- The devices: a new one to configure (41), a running one to stop (42), a stopped one to resume
        -- (43), a stopped one with no working configuration (44), a running one to deactivate (45), a
        -- running one with earlier configurations to roll back to (46), one in a move (47).
        insert into public.devices (uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            device_discovery_candidate_id, reserved_source_uuid, desired_configuration_uuid, applied_configuration_uuid, last_applied_configuration_uuid, applied_generation,
            limit_place_at, created_by, created_at, updated_at)
            select v.uuid::uuid, acme, v.code, v.name, v.lifecycle, 'online', v.status, v.revision, v.generation, v.generation,
                (select id from public.device_discovery_candidates where uuid = v.candidate::uuid), v.candidate::uuid, v.desired::uuid, v.applied::uuid, v.last::uuid,
                case when v.applied is null then null else v.generation end, v.placed::timestamptz, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from (values
                ('00000000-0000-4000-8000-0000000d2061', 'cfg-41', 'Config 41', 'registered', 'inactive', 1, 0, null, null, null, null, null),
                ('00000000-0000-4000-8000-0000000d2062', 'cfg-42', 'Config 42', 'active', 'applied', 2, 1, '00000000-0000-4000-8000-0000000d2053', '00000000-0000-4000-8000-0000000d2071', '00000000-0000-4000-8000-0000000d2071', '00000000-0000-4000-8000-0000000d2071', '2026-01-10 09:00:00+00'),
                ('00000000-0000-4000-8000-0000000d2063', 'cfg-43', 'Config 43', 'deactivated', 'inactive', 2, 2, '00000000-0000-4000-8000-0000000d2054', null, null, '00000000-0000-4000-8000-0000000d2072', null),
                ('00000000-0000-4000-8000-0000000d2064', 'cfg-44', 'Config 44', 'deactivated', 'inactive', 1, 2, null, null, null, null, null),
                ('00000000-0000-4000-8000-0000000d2065', 'cfg-45', 'Config 45', 'active', 'applied', 1, 1, '00000000-0000-4000-8000-0000000d2055', '00000000-0000-4000-8000-0000000d2073', '00000000-0000-4000-8000-0000000d2073', '00000000-0000-4000-8000-0000000d2073', '2026-01-10 09:00:00+00'),
                ('00000000-0000-4000-8000-0000000d2066', 'cfg-46', 'Config 46', 'active', 'applied', 4, 2, '00000000-0000-4000-8000-0000000d2056', '00000000-0000-4000-8000-0000000d2075', '00000000-0000-4000-8000-0000000d2075', '00000000-0000-4000-8000-0000000d2075', '2026-01-10 09:00:00+00'),
                ('00000000-0000-4000-8000-0000000d2067', 'cfg-47', 'Config 47', 'active', 'applied', 1, 1, null, null, null, null, null)
              ) as v(uuid, code, name, lifecycle, status, revision, generation, candidate, desired, applied, last, placed);
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_by, created_at)
            select c.uuid::uuid, (select id from public.devices where code = c.code), artifact, c.revision, repeat(c.hash, 64),
                jsonb_build_object('schema_version', 'device-configuration.v2', 'device_uuid', (select uuid::text from public.devices where code = c.code),
                    'organization_uuid', (select uuid::text from public.organizations where id = acme), 'profile_artifact_uuid', '00000000-0000-4000-8000-0000000d2011',
                    'profile_hash', repeat('a', 64), 'profile_canonical_json', '{}', 'configuration_uuid', c.uuid,
                    'source', jsonb_build_object('connection_uuid', (select n.uuid::text from public.sparkplug_connections n join public.sparkplug_gateways g on g.sparkplug_connection_id = n.id where g.id = line),
                        'candidate_uuid', c.candidate, 'group_id', 'plant', 'edge_node_id', 'line-1', 'device_id', c.source),
                    'birth_revision', 1, 'mappings', mapped),
                asha, '2026-01-10 09:00:00+00'
              from (values
                ('00000000-0000-4000-8000-0000000d2071', 'cfg-42', 1, '1', '00000000-0000-4000-8000-0000000d2053', 'src-cfg-42'),
                ('00000000-0000-4000-8000-0000000d2072', 'cfg-43', 1, '2', '00000000-0000-4000-8000-0000000d2054', 'src-cfg-43'),
                ('00000000-0000-4000-8000-0000000d2073', 'cfg-45', 1, '3', '00000000-0000-4000-8000-0000000d2055', 'src-cfg-45'),
                ('00000000-0000-4000-8000-0000000d2074', 'cfg-46', 1, '4', '00000000-0000-4000-8000-0000000d2056', 'src-cfg-46'),
                ('00000000-0000-4000-8000-0000000d2075', 'cfg-46', 2, '5', '00000000-0000-4000-8000-0000000d2056', 'src-cfg-46'),
                ('00000000-0000-4000-8000-0000000d2076', 'cfg-46', 3, '6', '00000000-0000-4000-8000-0000000d2051', 'src-cfg-41')
              ) as c(uuid, code, revision, hash, candidate, source);
        -- Device 47 is in a move that has not finished.
        insert into public.device_moves (id, uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review, confirmed_at, created_at, updated_at)
            select move, '00000000-0000-4000-8000-0000000d2081', '00000000-0000-4000-8000-0000000d2082', repeat('a', 64), acme, harbour, o.billing_account_id, asha, 'devices', 'stopping', '{}', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
              from public.organizations o where o.id = acme;
        insert into public.device_move_devices (device_move_id, predecessor_device_id, name, code, was_active, arrives_active, state, outstanding_key, created_at, updated_at)
            select move, id, 'Config 47', 'cfg-47', true, true, 'stopping', id, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00' from public.devices where code = 'cfg-47';
    end
    $$
    SQL;
DB::unprepared($configSetup);
$examples['device-config.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $configSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// What the profiles' CanonicalJson writes, which a configuration's hash is taken of.
$canonicalInput = '{"name": "Config / é   é", "scale": 1.0, "ratio": 2.50, "big": 1e2, "huge": 1.5e300, "small": 0.000001, "negative": -0.0, "whole": 3,'
    .' "empty": {}, "none": [], "listed": {"0": "a", "1": "b"}, "flipped": {"1": "a", "0": "b"}, "many": {"0": 0, "1": 1, "2": 2, "3": 3, "4": 4, "5": 5, "6": 6, "7": 7, "8": 8, "9": 9, "10": 10},'
    .' "keys": {"10": 1, "9": 2, "B": 3, "a": 4, "": 5}, "nested": [{"z": null, "y": [true, false]}, "text"]}';
$examples['device-config.canonical'] = ['request' => ['method' => 'CANONICAL', 'path' => '', 'body' => $canonicalInput, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [],
        'body' => app(CanonicalJson::class)->encode(json_decode($canonicalInput, true, 512, JSON_THROW_ON_ERROR))]];

$configOrder = [];
// One request, with what the runtime answers it, and the places of its answer that hold now or a new UUID.
$configSend = static function (object $session, string $name, string $method, string $path, ?array $body, int $status, ?array $runtime = null, array $generated = []) use (&$examples, $expect, &$configOrder, $runtimeSays): array {
    $session->runtime = $runtime ?? $runtimeSays(['valid' => true]);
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
    $configOrder[] = $name;

    return (array) ($answer->data ?? []);
};
// A step of SQL between requests, which the Go test runs at the same place.
$configStep = static function (string $name, string $sql) use (&$examples, &$configOrder): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $configOrder[] = $name;
};
$configOf = static fn (string $code): string => "/api/v1/organizations/{$acme->uuid}/devices/".Device::where('code', $code)->where('organization_id', $acme->getKey())->value('uuid');
$draftOf = static fn (string $code): int => (int) Device::where('code', $code)->where('organization_id', $acme->getKey())->value('draft_revision');
$generationOf = static fn (string $code): int => (int) Device::where('code', $code)->where('organization_id', $acme->getKey())->value('deployment_generation');
$artifact = '00000000-0000-4000-8000-0000000d2011';
$p = static fn (string $n): string => '00000000-0000-4000-8000-0000000d20'.$n;
$source = '00000000-0000-4000-8000-0000000d2051';
$goodMappings = [
    ['parameter_uuid' => $p('21'), 'metric' => 'temperature'],
    ['parameter_uuid' => $p('22'), 'metric' => 'setpoint', 'command_metric' => 'setpoint_cmd', 'conversion_mode' => 'none'],
    ['parameter_uuid' => $p('23'), 'metric' => 'running', 'command_metric' => null],
    ['parameter_uuid' => $p('25'), 'metric' => 'energy_wh', 'conversion_mode' => 'profile', 'ingress_conversion' => null],
];
// Saves device 41's draft with these mappings, then asks the runtime to check it.
$saveThenValidate = static function (object $session, string $name, array $mappings, int $validated, ?array $runtime = null, array $draft = []) use ($configSend, $configOf, $draftOf, $artifact, $source): void {
    $configSend($session, "device.saveConfiguration.{$name}", 'PUT', $configOf('cfg-41').'/configuration',
        ['draft_revision' => $draftOf('cfg-41'), 'artifact_uuid' => $artifact, 'candidate_uuid' => $source, 'birth_revision' => 2, 'mappings' => $mappings, ...$draft], 200);
    $configSend($session, "device.validateConfiguration.{$name}", 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => $draftOf('cfg-41')], $validated, $runtime);
};

$guest = $browser();
$guest->send('device-config.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$configSend($guest, 'device.saveConfiguration.guest', 'PUT', $configOf('cfg-41').'/configuration', ['draft_revision' => 1], 401);
$configSend($guest, 'device.lifecycle.guest', 'POST', $configOf('cfg-42').'/lifecycle', [], 401);

$asha = $browser();
$asha->signIn('device-config.login.admin', $admin->email);

// What a profile suggests mapping.
$configSend($asha, 'device.mappingSuggestions', 'GET', $configOf('cfg-41')."/mapping-suggestions?artifact_uuid={$artifact}", null, 200);
$configSend($asha, 'device.mappingSuggestions.archived', 'GET', $configOf('cfg-41').'/mapping-suggestions?artifact_uuid=00000000-0000-4000-8000-0000000d2012', null, 200);
$configSend($asha, 'device.mappingSuggestions.check', 'GET', $configOf('cfg-41').'/mapping-suggestions', null, 422);
$configSend($asha, 'device.mappingSuggestions.check-uuid', 'GET', $configOf('cfg-41').'/mapping-suggestions?artifact_uuid=meter', null, 422);
$configSend($asha, 'device.mappingSuggestions.unknown', 'GET', $configOf('cfg-41').'/mapping-suggestions?artifact_uuid='.NO_SUCH, null, 404);

// What a draft must say, and what it may not name.
$save = static fn (string $name, string $code, array $body, int $status) => $configSend($asha, "device.saveConfiguration.{$name}", 'PUT', $configOf($code).'/configuration', $body, $status);
$save('check.empty', 'cfg-41', [], 422);
$save('check.types', 'cfg-41', ['draft_revision' => 0, 'artifact_uuid' => 'meter', 'candidate_uuid' => 7, 'birth_revision' => -1, 'mappings' => 'all'], 422);
$save('check.mappings', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'mappings' => [
    [], ['parameter_uuid' => 'x', 'metric' => str_repeat('m', 256), 'conversion_mode' => 'scaled', 'ingress_conversion' => ['factor' => 2], 'command_metric' => 5],
    ['parameter_uuid' => $p('21'), 'metric' => ['temperature'], 'ingress_conversion' => 'none']]], 422);
$save('stale', 'cfg-41', ['draft_revision' => 9, 'artifact_uuid' => $artifact, 'mappings' => []], 409);
$save('unknown-artifact', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => NO_SUCH, 'mappings' => []], 404);
$save('archived-profile', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => '00000000-0000-4000-8000-0000000d2012', 'mappings' => []], 422);
$save('other-profile', 'cfg-42', ['draft_revision' => 2, 'artifact_uuid' => DB::table('device_profile_artifacts')
    ->join('device_profiles', 'device_profiles.id', '=', 'device_profile_artifacts.device_profile_id')->where('device_profiles.code', 'meter')->value('device_profile_artifacts.uuid'), 'mappings' => []], 422);
$save('other-source', 'cfg-42', ['draft_revision' => 2, 'artifact_uuid' => $artifact, 'candidate_uuid' => $source, 'mappings' => []], 422);
$save('rejected-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => '00000000-0000-4000-8000-0000000d2052', 'mappings' => []], 422);
$save('unknown-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => NO_SUCH, 'mappings' => []], 404);
$save('beacon-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => '00000000-0000-4000-8000-0000000d2058', 'mappings' => []], 404);
$save('adapter-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => '00000000-0000-4000-8000-0000000d2057', 'mappings' => []], 422);
$save('taken-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => '00000000-0000-4000-8000-0000000d2053', 'mappings' => []], 409);
$save('claimed-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => '00000000-0000-4000-8000-0000000d2059', 'mappings' => []], 409);
$save('archived-device', 'old-07', ['draft_revision' => $draftOf('old-07'), 'artifact_uuid' => $artifact, 'mappings' => []], 422);
$save('moving', 'cfg-47', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'mappings' => []], 409);

// A draft without a source, which the runtime is not asked about.
$save('no-source', 'cfg-41', ['draft_revision' => 1, 'artifact_uuid' => $artifact, 'candidate_uuid' => null, 'mappings' => (object) []], 200);
$configSend($asha, 'device.validateConfiguration.no-source', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => 2], 422);
$configSend($asha, 'device.validateConfiguration.no-draft', 'POST', $configOf('cfg-44').'/validate', ['draft_revision' => 1], 422);
$configSend($asha, 'device.validateConfiguration.check', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => 'two'], 422);
$configSend($asha, 'device.validateConfiguration.stale', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => 1], 409);
// The source has been born again since.
$saveThenValidate($asha, 'old-birth', $goodMappings, 409, null, ['birth_revision' => 1]);
// Every kind of mapping problem at once.
$saveThenValidate($asha, 'problems', [
    ['parameter_uuid' => NO_SUCH, 'metric' => 'temperature'],
    ['parameter_uuid' => $p('24'), 'metric' => 'temperature'],
    ['parameter_uuid' => $p('21'), 'metric' => 'missing'],
    ['parameter_uuid' => $p('23'), 'metric' => 'temperature'],
    ['parameter_uuid' => $p('23'), 'metric' => 'running'],
    ['parameter_uuid' => $p('22'), 'metric' => 'setpoint', 'command_metric' => 'nothing', 'conversion_mode' => 'none'],
    ['parameter_uuid' => $p('21'), 'metric' => 'label', 'command_metric' => 'setpoint_cmd'],
], 422);
// Mappings keyed by name, and a command metric that is not reported (once a 500).
$saveThenValidate($asha, 'keyed', ['first' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'command_metric' => 'nothing'], 'second' => ['parameter_uuid' => $p('25'), 'metric' => 'label']], 422);
// Conversions, each refused as it is met.
foreach ([
    'custom-without' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom'],
    'settings-on-profile' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'ingress_conversion' => ['multiplier' => 2, 'offset' => 0]],
    'not-eligible' => ['parameter_uuid' => $p('23'), 'metric' => 'running', 'conversion_mode' => 'custom', 'ingress_conversion' => ['multiplier' => 2, 'offset' => 0]],
    'empty-settings' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => []],
    'text-number' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => ['multiplier' => '2', 'offset' => 0]],
    'zero' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => ['multiplier' => 0.0, 'offset' => 1]],
    'monotonic' => ['parameter_uuid' => $p('25'), 'metric' => 'energy_wh', 'conversion_mode' => 'custom', 'ingress_conversion' => ['multiplier' => -1, 'offset' => 0]],
    'long-unit' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => ['source_unit' => str_repeat('é', 256), 'multiplier' => 1, 'offset' => 0]],
    'unit-number' => ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => ['source_unit' => 5, 'multiplier' => 1, 'offset' => 0]],
    'integer-unconverted' => ['parameter_uuid' => $p('25'), 'metric' => 'energy_wh', 'conversion_mode' => 'none'],
] as $case => $mapping) {
    $saveThenValidate($asha, "conversion.{$case}", [$mapping], 422);
}
// A custom conversion the runtime is asked about; what it refuses, and when it is down.
$custom = [...$goodMappings];
$custom[0] = ['parameter_uuid' => $p('21'), 'metric' => 'temperature', 'conversion_mode' => 'custom', 'ingress_conversion' => ['source_unit' => '°F/s', 'multiplier' => 0.5555, 'offset' => -17.0]];
$saveThenValidate($asha, 'custom', $custom, 200, $runtimeSays(['valid' => true, 'preview' => [['parameter_uuid' => $p('21'), 'value' => 21.5]]]));
$configSend($asha, 'device.validateConfiguration.runtime-422', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => $draftOf('cfg-41')], 422, $runtimeSays(['message' => 'Mapping 2 is invalid.'], 422));
$configSend($asha, 'device.validateConfiguration.runtime-500', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => $draftOf('cfg-41')], 503, $runtimeSays(['message' => 'down'], 500));
$saveThenValidate($asha, 'good', $goodMappings, 200);

// Activation.
$activate = static fn (string $name, string $code, array $body, int $status, ?array $runtime = null, array $generated = []) => $configSend($asha, "device.activate.{$name}", 'POST', $configOf($code).'/activate', $body, $status, $runtime, $generated);
$activate('check', 'cfg-41', ['draft_revision' => $draftOf('cfg-41'), 'rollback_configuration_uuid' => 'last'], 422);
$activate('stale', 'cfg-41', ['draft_revision' => 1], 409);
$activate('runtime-refused', 'cfg-41', ['draft_revision' => $draftOf('cfg-41')], 422, $runtimeSays(['message' => 'The source is offline.'], 422));
// A limit of as many devices as hold a place refuses the next.
$configStep('device-config.limit.sql', "insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
    select o.billing_account_id, 'devices', (select count(*) from public.devices d join public.organizations x on x.id = d.organization_id
        where x.billing_account_id = o.billing_account_id and x.deleted_at is null and d.limit_place_at is not null), 'recorded limit', null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'
    from public.organizations o where o.slug = 'acme-manufacturing'");
$activate('at-limit', 'cfg-41', ['draft_revision' => $draftOf('cfg-41')], 422);
$configSend($asha, 'device.lifecycle.at-limit', 'POST', $configOf('cfg-43').'/lifecycle',
    ['operation_uuid' => '00000000-0000-4000-8000-0000000d20a0', 'target_state' => 'active', 'expected_generation' => 2], 422);
$configStep('device-config.unlimit.sql', "delete from public.billing_allowance_overrides where kind = 'devices' and note = 'recorded limit'");
$activate('first', 'cfg-41', ['draft_revision' => $draftOf('cfg-41')], 202);
$activate('pending', 'cfg-41', ['draft_revision' => $draftOf('cfg-41')], 409);
$configSend($asha, 'device.show.activating', 'GET', $configOf('cfg-41'), null, 200);
// Rolling back to an earlier configuration of the same source; not to another source's, nor one it never had.
$activate('rollback.unknown', 'cfg-46', ['draft_revision' => 4, 'rollback_configuration_uuid' => '00000000-0000-4000-8000-0000000d2071'], 404);
$activate('rollback.other-source', 'cfg-46', ['draft_revision' => 4, 'rollback_configuration_uuid' => '00000000-0000-4000-8000-0000000d2076'], 422);
$activate('rollback', 'cfg-46', ['draft_revision' => 4, 'rollback_configuration_uuid' => '00000000-0000-4000-8000-0000000D2074'], 202);
$activate('archived', 'old-07', ['draft_revision' => $draftOf('old-07')], 422);
$activate('moving', 'cfg-47', ['draft_revision' => 1], 409);

// What activation made: a configuration and an operation of new UUIDs, made now, and the
// configuration's hash, which is of its definition with its UUID (the Go test checks it).
$madeNow = static function (string $name, bool $configured) use (&$examples): void {
    $examples[$name]['generated'] = ['data.operation.uuid', ...($configured ? ['data.desired_configuration_uuid', 'data.operation.configuration_uuid',
        'data.configurations.0.uuid', 'data.configurations.0.definition.configuration_uuid'] : [])];
    $examples[$name]['moments'] = [...($examples[$name]['moments'] ?? []), 'data.operation.created_at', ...($configured ? ['data.configurations.0.created_at'] : [])];
    if ($configured) {
        $examples[$name]['patterned'] = ['data.configurations.0.definition_hash' => '^[0-9a-f]{64}$'];
    }
};
foreach (['device.activate.first', 'device.show.activating', 'device.activate.rollback'] as $name) {
    $madeNow($name, true);
}

// Deactivation.
$configSend($asha, 'device.deactivate.check', 'POST', $configOf('cfg-45').'/deactivate', [], 422);
$configSend($asha, 'device.deactivate.pending', 'POST', $configOf('wait-09').'/deactivate', ['draft_revision' => $draftOf('wait-09')], 409);
$configSend($asha, 'device.deactivate', 'POST', $configOf('cfg-45').'/deactivate', ['draft_revision' => 1], 202);
$madeNow('device.deactivate', false);

// Stopping and resuming under the person's own operation UUID.
$lifecycle = static fn (string $name, string $code, array $body, int $status) => $configSend($asha, "device.lifecycle.{$name}", 'POST', $configOf($code).'/lifecycle', $body, $status);
$operation = static fn (string $n): string => '00000000-0000-4000-8000-0000000d20'.$n;
$lifecycle('check', 'cfg-42', ['operation_uuid' => 'op', 'target_state' => 'paused', 'expected_generation' => -1], 422);
$lifecycle('stop', 'cfg-42', ['operation_uuid' => $operation('a1'), 'target_state' => 'inactive', 'expected_generation' => 1], 202);
$lifecycle('stop.again', 'cfg-42', ['operation_uuid' => $operation('a1'), 'target_state' => 'inactive', 'expected_generation' => 1], 202);
$lifecycle('stop.reused', 'cfg-42', ['operation_uuid' => $operation('a1'), 'target_state' => 'active', 'expected_generation' => 1], 409);
$lifecycle('reused-elsewhere', 'cfg-45', ['operation_uuid' => $operation('a1'), 'target_state' => 'inactive', 'expected_generation' => 2], 409);
$lifecycle('resume', 'cfg-43', ['operation_uuid' => $operation('a2'), 'target_state' => 'active', 'expected_generation' => 2], 202);
$lifecycle('no-working', 'cfg-44', ['operation_uuid' => $operation('a3'), 'target_state' => 'active', 'expected_generation' => 2], 422);
$lifecycle('changed', 'cfg-46', ['operation_uuid' => $operation('a4'), 'target_state' => 'inactive', 'expected_generation' => 1], 409);
$lifecycle('pending', 'wait-09', ['operation_uuid' => $operation('a5'), 'target_state' => 'inactive', 'expected_generation' => $generationOf('wait-09')], 409);
$lifecycle('not-running', 'valve-05', ['operation_uuid' => $operation('a6'), 'target_state' => 'inactive', 'expected_generation' => 0], 409);
$lifecycle('not-stopped', 'quiet-10', ['operation_uuid' => $operation('a7'), 'target_state' => 'active', 'expected_generation' => $generationOf('quiet-10')], 409);
$lifecycle('archived', 'old-07', ['operation_uuid' => $operation('a8'), 'target_state' => 'active', 'expected_generation' => $generationOf('old-07')], 422);
$lifecycle('moving', 'cfg-47', ['operation_uuid' => $operation('a9'), 'target_state' => 'inactive', 'expected_generation' => 1], 409);
// A lifecycle operation keeps the UUID the person chose, made now.
foreach (['stop', 'stop.again', 'resume'] as $case) {
    $examples["device.lifecycle.{$case}"]['moments'] = [...($examples["device.lifecycle.{$case}"]['moments'] ?? []), 'data.operation.created_at', 'operation.created_at'];
}
$configSend($asha, 'device.lifecycle.elsewhere', 'POST', "/api/v1/organizations/{$acme->uuid}/devices/".Device::where('organization_id', $beacon->getKey())->value('uuid').'/lifecycle',
    ['operation_uuid' => $operation('aa'), 'target_state' => 'inactive', 'expected_generation' => 1], 404);

// Vik may look at Acme's devices but configure none of them.
$vik = $browser();
$vik->signIn('device-config.login.viewer', $viewer->email);
$configSend($vik, 'device.saveConfiguration.viewer', 'PUT', $configOf('cfg-41').'/configuration', ['draft_revision' => 1], 403);
$configSend($vik, 'device.mappingSuggestions.viewer', 'GET', $configOf('cfg-41')."/mapping-suggestions?artifact_uuid={$artifact}", null, 403);
$configSend($vik, 'device.validateConfiguration.viewer', 'POST', $configOf('cfg-41').'/validate', ['draft_revision' => 1], 403);
$configSend($vik, 'device.activate.viewer', 'POST', $configOf('cfg-41').'/activate', ['draft_revision' => 1], 403);
$configSend($vik, 'device.deactivate.viewer', 'POST', $configOf('cfg-42').'/deactivate', ['draft_revision' => 1], 403);
$configSend($vik, 'device.lifecycle.viewer', 'POST', $configOf('cfg-42').'/lifecycle', [], 403);

$configEffects = <<<'SQL'
    select json_build_object(
        'devices', (select json_agg(json_build_object('code', d.code, 'lifecycle', d.lifecycle, 'status', d.deployment_status, 'revision', d.draft_revision,
            'generation', d.deployment_generation, 'state_revision', d.state_revision, 'draft', d.draft, 'candidate', c.uuid, 'reserved', d.reserved_source_uuid,
            'desired', case when d.desired_configuration_uuid::text like '00000000-0000-4000-8000-0000000d2%' then d.desired_configuration_uuid::text
                when d.desired_configuration_uuid is null then null else 'made' end,
            'applied', d.applied_configuration_uuid, 'diagnostic', d.diagnostic, 'placed_in_limit', d.limit_place_at is not null, 'updated_by', u.name) order by d.code)
            from public.devices d left join public.device_discovery_candidates c on c.id = d.device_discovery_candidate_id left join public.users u on u.id = d.updated_by
            where d.code like 'cfg-%' or d.code in ('valve-05', 'wait-09', 'quiet-10', 'old-07')),
        'configurations', (select json_agg(json_build_object('device', d.code, 'revision', c.revision, 'artifact', a.uuid, 'by', u.name,
            'definition', c.definition - 'configuration_uuid', 'names_itself', c.definition->>'configuration_uuid' = c.uuid::text) order by d.code, c.revision)
            from public.device_configurations c join public.devices d on d.id = c.device_id join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
            left join public.users u on u.id = c.created_by where d.code like 'cfg-%' and c.uuid::text not like '00000000-0000-4000-8000-0000000d2%'),
        'operations', (select json_agg(json_build_object('device', d.code, 'chosen', case when o.uuid::text like '00000000-0000-4000-8000-0000000d2%' then o.uuid::text end,
            'kind', o.kind, 'target', o.target_state, 'expected', o.expected_generation, 'generation', o.generation,
            'configuration', case when o.configuration_uuid::text like '00000000-0000-4000-8000-0000000d2%' then o.configuration_uuid::text
                when o.configuration_uuid is null then null else 'made' end,
            'status', o.status, 'outstanding', o.outstanding_key = d.uuid::text, 'by', u.name) order by d.code, o.id)
            from public.device_operations o join public.devices d on d.id = o.device_id left join public.users u on u.id = o.actor_id where d.code like 'cfg-%'),
        'outbox', (select json_agg(json_build_object('type', b.type, 'device', d.code,
            'payload', (b.payload - 'operation_uuid') || case when jsonb_exists(b.payload, 'definition') then jsonb_build_object('definition', (b.payload->'definition') - 'configuration_uuid') else '{}' end,
            'operation_chosen', b.payload->>'operation_uuid' like '00000000-0000-4000-8000-0000000d2%') order by b.id)
            from public.device_outbox b join public.devices d on d.uuid::text = b.payload->>'device_uuid' where d.code like 'cfg-%'),
        'candidates', (select json_agg(json_build_object('uuid', c.uuid, 'status', c.status) order by c.uuid)
            from public.device_discovery_candidates c where c.uuid::text like '00000000-0000-4000-8000-0000000d2%'),
        'peaks', (select json_agg(json_build_object('peak', p.peak) order by p.billing_account_id) from public.billing_device_peaks p),
        'activity', (select json_agg(json_build_object('event', a.event, 'by', u.name, 'subject', d.code,
            'properties', case when a.event in ('device.activation.requested', 'device.rollback.requested') then a.properties::jsonb - 'configuration_uuid' else a.properties::jsonb end,
            'organization', o.slug) order by a.id)
            from public.activity_log a left join public.users u on u.id = a.causer_id left join public.devices d on d.uuid = a.subject_uuid
            left join public.organizations o on o.id = a.organization_id
            where a.event like 'device.%' and d.code like 'cfg-%')
    )::text as effects
    SQL;
$examples['device-config.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $configEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($configEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['device-config.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $configOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back only what this section changed: rows it added go, children first, and rows
// from before it changed get their old values.
DB::statement("delete from public.billing_allowance_overrides where kind = 'devices' and note = 'recorded limit'");
foreach (['device_move_devices', 'device_moves', 'device_operations', 'device_outbox', 'device_configurations', 'device_onboardings', 'activity_log', 'devices',
    'device_discovery_candidates', 'binding_parameter_mappings', 'transport_bindings', 'profile_parameters', 'device_profile_artifacts', 'device_profiles'] as $table) {
    DB::statement("delete from public.{$table} p where not exists (select 1 from recorded_config.{$table} r where r.id = p.id)");
}
foreach (['devices', 'device_configurations', 'device_operations', 'device_onboardings', 'device_discovery_candidates', 'device_profiles', 'device_profile_artifacts',
    'profile_parameters', 'transport_bindings', 'binding_parameter_mappings', 'device_moves', 'device_move_devices'] as $table) {
    $columns = array_map(static fn (object $c): string => '"'.$c->column_name.'"', DB::select(
        "select column_name from information_schema.columns where table_schema = 'public' and table_name = ? and column_name <> 'id' order by ordinal_position", [$table]));
    $set = implode(', ', $columns);
    $from = implode(', ', array_map(static fn (string $c): string => 'r.'.$c, $columns));
    $changed = DB::update("update public.{$table} p set ({$set}) = ({$from}) from recorded_config.{$table} r where r.id = p.id and row(r.*)::text is distinct from row(p.*)::text");
    if ($changed > 0) {
        // A row put back moves in its table, and later reads without an order see it elsewhere.
        fwrite(STDERR, "record-examples: the device configuration changed {$changed} row(s) of {$table} from before\n");
    }
}
DB::statement('delete from public.billing_device_peaks');
DB::statement('insert into public.billing_device_peaks select * from recorded_config.billing_device_peaks');
DB::statement('drop schema recorded_config cascade');
