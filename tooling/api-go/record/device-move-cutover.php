<?php

declare(strict_types=1);

/*
 * Confirming a device move and its cutover (spec 041, Part 13h-2; spec 031): Asha
 * confirms moving two of Acme's devices to Harbour Shop, the same request again, a
 * confirmation of a review that changed and one reusing the request for another move;
 * the runtime then reports the running device stopped, and the queued ContinueDeviceMove
 * job moves the devices, their dashboard and automation, copying the profile they use.
 * A second move fails at its cutover, because Asha may no longer move devices into
 * Harbour Shop, and the device it stopped is resumed; a third, of a device that was
 * not running, moves at once. Run by record-examples.php, in its scope.
 *
 * Each request is a minute after the one before. A move's UUID is made when it is
 * confirmed; a step of SQL then names it, so the requests after can find it in either
 * application. The effects are read with every UUID made on the way written as `made`.
 * Everything is put back at the end: each table this touches is snapshotted first.
 */

use App\Domain\Devices\Jobs\ContinueDeviceMove;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Spatie\Permission\PermissionRegistrar;

$cutoverTables = ['activity_log', 'automation_deployments', 'automation_workflow_revisions', 'automation_workflows', 'dashboard_revisions', 'dashboard_shares', 'dashboards',
    'device_configurations', 'device_links', 'device_move_devices', 'device_move_items', 'device_moves', 'device_operations', 'device_outbox', 'device_profile_artifacts',
    'device_profile_copies', 'device_profiles', 'devices', 'entity_placements', 'parameter_placements', 'profile_parameters', 'profile_parameter_groups',
    'binding_parameter_mappings', 'jobs', 'sparkplug_connections', 'sparkplug_gateways', 'device_discovery_candidates', 'device_adapters', 'device_adapter_revisions',
    'device_adapter_candidates', 'device_adapter_operations', 'device_installations'];
DB::statement('create schema if not exists recorded_cutover');
foreach ($cutoverTables as $table) {
    DB::statement("create table recorded_cutover.{$table} as select id from public.{$table}");
}
DB::statement('create table recorded_cutover.billing_device_peaks as table public.billing_device_peaks');
DB::statement('create table recorded_cutover.automation_settings as table public.automation_settings');
DB::statement('create table recorded_cutover.model_has_permissions as table public.model_has_permissions');
DB::statement('create table recorded_cutover.devices_before as table public.devices');

$cutoverStart = Carbon\Carbon::parse('2026-03-20 09:00:00', 'UTC');
$cutoverClock = 0;
$cutoverTick = static function () use ($cutoverStart, &$cutoverClock): void {
    $cutoverClock += 61;
    Carbon\Carbon::setTestNow($cutoverStart->copy()->addSeconds($cutoverClock));
};

$cutoverSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        move_permission bigint := (select id from public.permissions where name = 'Device.move' and guard_name = 'web');
        p text := '00000000-0000-4000-8000-000000993';
        configuration jsonb := ('{"profile_artifact_uuid": "00000000-0000-4000-8000-000000993032", "source": {"candidate_uuid": null}, "birth_revision": null,'
            || ' "mappings": [{"parameter_uuid": "00000000-0000-4000-8000-000000993041", "metric": "flow"}]}')::jsonb;
    begin
        -- Asha may move devices into Harbour Shop, where she is a moderator.
        insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id) values (move_permission, 'App\Domain\Shared\Models\User', asha, harbour);

        -- The profile the pumps use, which Harbour Shop has no copy of.
        insert into public.device_profiles (id, uuid, organization_id, code, name, category, status, revision, draft_revision, created_at, updated_at) values
            (993031, (p || '031')::uuid, acme, 'cutpump-993', 'Cutover pump 993', 'pumps', 'published', 1, 2, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (993032, (p || '032')::uuid, 993031, 1, repeat('7', 64), ('{"alarm_templates": [], "calculations": [], "parameters": [{"accepts_command": false, "counter": null,'
                || ' "data_type": "number", "display": null, "format": null, "ingress_conversion": null, "key": "flow", "kind": "measurement", "label": "Flow", "reporting": null,'
                || ' "reports_state": true, "unit": "L/min", "uuid": "' || p || '041", "validation": null}],'
                || ' "profile": {"category": "pumps", "code": "cutpump-993", "name": "Cutover pump 993", "revision": 1, "uuid": "' || p || '031"}, "schema_version": "device-profile.v2"}')::jsonb,
                'active', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, description, kind, data_type, unit, reports_state, sort_order, created_at, updated_at) values
            (993041, (p || '041')::uuid, 993031, 'flow', 'Flow', 'Litres a minute through the pump.', 'measurement', 'number', 'L/min', true, 0, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');

        -- A gateway of Acme's, with the sources it reported: the gauge's, the tap's and the meter's.
        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at) values
            (993160, (p || '160')::uuid, acme, 'Cutover broker 993', 'cutover-993', 'cutover-993-host', 'cutover-993-user', 'sealed', 'ready', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name, presence, created_at, updated_at) values
            (993161, (p || '161')::uuid, acme, 993160, 'cutline-993', 'Cutover line 993', 'online', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, created_at, updated_at) values
            (993171, (p || '171')::uuid, acme, 993161, 'tap-src', 'claimed', 'online', 1, '[]', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993172, (p || '172')::uuid, acme, 993161, 'gauge-src', 'claimed', 'online', 1, '[]', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993173, (p || '173')::uuid, acme, 993161, 'meter-src', 'approved', 'online', 1, '[{"name": "flow", "datatype": "Double"}]', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');

        -- A running pump and a gauge behind the gateway that never ran, moved together; a running valve and a running tap behind the
        -- gateway, moved together; a pump that stays; a lamp that never ran; a running meter behind the gateway.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, applied_generation,
            state_revision, applied_configuration_uuid, last_applied_configuration_uuid, limit_place_at, device_discovery_candidate_id, created_by, created_at, updated_at) values
            (993101, (p || '101')::uuid, acme, 'cutpump-993', 'Cutover Pump 993', 'active', 'online', 'applied', 2, 2, 2, 0, (p || '111')::uuid, (p || '111')::uuid, '2026-03-01 09:00:00+00', null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993102, (p || '102')::uuid, acme, 'cutgauge-993', 'Cutover Gauge 993', 'registered', 'unseen', 'inactive', 1, 0, null, 0, null, null, null, 993172, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993103, (p || '103')::uuid, acme, 'cutvalve-993', 'Cutover Valve 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '113')::uuid, (p || '113')::uuid, '2026-03-01 09:00:00+00', null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993104, (p || '104')::uuid, acme, 'cutstay-993', 'Cutover Stay 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '114')::uuid, (p || '114')::uuid, '2026-03-01 09:00:00+00', null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993105, (p || '105')::uuid, acme, 'cutlamp-993', 'Cutover Lamp 993', 'registered', 'unseen', 'inactive', 1, 0, null, 0, null, null, null, null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993106, (p || '106')::uuid, acme, 'cuttap-993', 'Cutover Tap 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '116')::uuid, (p || '116')::uuid, '2026-03-01 09:00:00+00', 993171, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993107, (p || '107')::uuid, acme, 'cutmeter-993', 'Cutover Meter 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '117')::uuid, (p || '117')::uuid, '2026-03-01 09:00:00+00', 993173, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        -- Two adapters of Acme's, running: a platform decoder feeding a pipe, and an OPC UA collector feeding a PLC.
        -- Neither device ever ran, so each moves while its move is confirmed.
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, applied_revision_uuid, desired_revision_uuid,
            created_by, created_at, updated_at) values
            (993151, (p || '151')::uuid, acme, 993032, 'Cutover decoder 993', 'export default () => ({})', '[]', '{"type": "platform"}', 'running', (p || '154')::uuid, (p || '154')::uuid,
                asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00'),
            (993155, (p || '155')::uuid, acme, 993032, 'Cutover collector 993', 'export default () => ({})', '[]', '{"type": "opcua"}', 'running', (p || '157')::uuid, (p || '157')::uuid,
                asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        insert into public.device_adapter_revisions (id, uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, test_result, tested_at, created_by, created_at, updated_at) values
            (993154, (p || '154')::uuid, 993151, 1, repeat('1', 64), '{"source": {"type": "platform"}}', '', '{"valid": true}', '2026-03-01 09:00:00', asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00'),
            (993157, (p || '157')::uuid, 993155, 1, repeat('2', 64), '{"source": {"type": "opcua", "point_map": []}}', '', '{"valid": true}', '2026-03-01 09:00:00', asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (993152, (p || '152')::uuid, acme, 993151, 'pipe-src', 'pipe-993', '{}', '2026-03-01 09:00:00', 'claimed', '2026-03-01 09:00:00', '2026-03-01 09:00:00'),
            (993156, (p || '156')::uuid, acme, 993155, 'plc-src', 'plc-993', '{}', '2026-03-01 09:00:00', 'claimed', '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            created_by, created_at, updated_at) values
            (993108, (p || '108')::uuid, acme, 'cutpipe-993', 'Cutover Pipe 993', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993109, (p || '109')::uuid, acme, 'cutplc-993', 'Cutover PLC 993', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.device_installations (id, uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at) values
            (993153, (p || '153')::uuid, acme, 993108, 993152, (p || '154')::uuid, 'SER-PIPE-993', '2026-03-01 09:00:00', asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00'),
            (993158, (p || '158')::uuid, acme, 993109, 993156, (p || '157')::uuid, 'SER-PLC-993', '2026-03-01 09:00:00', asha, '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (993111, (p || '111')::uuid, 993101, 993032, 1, repeat('8', 64), configuration, '2026-03-01 09:00:00+00'),
            (993113, (p || '113')::uuid, 993103, 993032, 1, repeat('9', 64), configuration, '2026-03-01 09:00:00+00'),
            (993114, (p || '114')::uuid, 993104, 993032, 1, repeat('a', 64), configuration, '2026-03-01 09:00:00+00'),
            (993116, (p || '116')::uuid, 993106, 993032, 1, repeat('d', 64), jsonb_set(configuration, '{source,candidate_uuid}', to_jsonb(p || '171')), '2026-03-01 09:00:00+00'),
            (993117, (p || '117')::uuid, 993107, 993032, 1, repeat('e', 64), jsonb_set(jsonb_set(configuration, '{source,candidate_uuid}', to_jsonb(p || '173')), '{birth_revision}', '1'), '2026-03-01 09:00:00+00');

        -- An automation on the pump alone, with two recipients; one on the pump and the pump that stays.
        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
            notification_settings, notification_revision, created_at, updated_at) values
            (993401, (p || '401')::uuid, acme, 'Cutover watch 993', 2,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "flow", "device_uuid": "' || p || '101", "configuration_uuid": "' || p || '111", "generation": 2, "parameter_uuid": "' || p || '041"}],'
                || ' "nodes": [{"id": "n1", "type": "source.binding.v1", "config": {"role": "flow"}}], "edges": []}')::json,
                '{}', repeat('b', 64), 0, 'inactive', json_build_object('enabled', true, 'recipient_ids', json_build_array(asha, vik)), 1, '2026-03-01 09:00:00', '2026-03-01 09:00:00'),
            (993402, (p || '402')::uuid, acme, 'Cutover pair 993', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "a", "device_uuid": "' || p || '101", "configuration_uuid": "' || p || '111", "generation": 2, "parameter_uuid": "' || p || '041"},'
                || ' {"role": "b", "device_uuid": "' || p || '104", "configuration_uuid": "' || p || '114", "generation": 1, "parameter_uuid": "' || p || '041"}], "nodes": [], "edges": []}')::json,
                '{}', repeat('c', 64), 0, 'inactive', null, 0, '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        -- An automation on the meter alone, running.
        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
            desired_deployment_uuid, applied_deployment_uuid, notification_settings, notification_revision, created_at, updated_at) values
            (993403, (p || '403')::uuid, acme, 'Cutover meter watch 993', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "flow", "device_uuid": "' || p || '107", "configuration_uuid": "' || p || '117", "generation": 1, "parameter_uuid": "' || p || '041"}],'
                || ' "nodes": [{"id": "n1", "type": "source.binding.v1", "config": {"role": "flow"}}], "edges": []}')::json,
                '{}', repeat('f', 64), 1, 'applied', (p || '481')::uuid, (p || '481')::uuid, null, 0, '2026-03-01 09:00:00', '2026-03-01 09:00:00');
        insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at) values
            (993481, (p || '481')::uuid, 993403, 1, 1, 'active', '{}', 'deployed-993', 'succeeded', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:01+00');

        -- A dashboard on the pump and the gauge, shared with Vik; one on the pump and the pump that stays.
        insert into public.dashboards (id, uuid, organization_id, name, widgets, layouts, created_by, updated_by, revision, access, created_at, updated_at) values
            (993501, (p || '501')::uuid, acme, 'Cutover board 993', ('[{"id": "w1", "type": "line", "title": "Flow", "config": {"sources": [{"device_uuid": "' || p || '101", "parameter_uuid": "' || p || '041"},'
                || ' {"device_uuid": "' || p || '102", "parameter_uuid": "' || p || '041"}]}}, {"id": "w2", "type": "text", "title": "Notes", "config": {}}]')::jsonb,
                '{"lg": [{"i": "w1", "x": 0, "y": 0, "w": 6, "h": 4}, {"i": "w2", "x": 6, "y": 0, "w": 6, "h": 4}]}', asha, asha, 3, 'organization', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993502, (p || '502')::uuid, acme, 'Cutover mix 993', ('[{"id": "m1", "type": "stat", "title": "Stays", "config": {"sources": [{"device_uuid": "' || p || '104", "parameter_uuid": "' || p || '041"}]}},'
                || ' {"id": "m2", "type": "line", "title": "Both", "config": {"sources": [{"device_uuid": "' || p || '101", "parameter_uuid": "' || p || '041"}, {"device_uuid": "' || p || '104", "parameter_uuid": "' || p || '041"}]}}]')::jsonb,
                '{"lg": [{"i": "m1"}, {"i": "m2"}]}', asha, asha, 1, 'organization', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.dashboard_shares (dashboard_id, role_id, user_id, level, created_at, updated_at) values (993501, null, vik, 'edit', '2026-03-01 09:00:00', '2026-03-01 09:00:00');
    end
    $$;
    SQL;

DB::unprepared($cutoverSetup);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$examples['cutover.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $cutoverSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$cutoverOrder = [];
$cutoverUuid = static fn (string $n): string => '00000000-0000-4000-8000-000000993'.$n;
$cutoverOperations = [$cutoverUuid('901'), $cutoverUuid('902'), $cutoverUuid('903'), $cutoverUuid('904'), $cutoverUuid('905'), $cutoverUuid('906')];
// The UUIDs a move made: its own until it is named, and its successors'.
$cutoverMade = static function () use ($cutoverOperations): array {
    $moves = "select id from public.device_moves where operation_uuid in ('".implode("', '", $cutoverOperations)."')";

    return array_map(static fn (object $row): string => $row->uuid, DB::select("select uuid::text as uuid from public.device_moves where id in ({$moves}) and uuid::text not like '00000000-%'
        union select d.uuid::text from public.devices d join public.device_move_devices row on row.successor_device_id = d.id where row.device_move_id in ({$moves})
        union select d.uuid::text from public.dashboards d join public.device_move_items i on i.kind = 'dashboard' and i.target_item_id = d.id
            where i.device_move_id in ({$moves}) and d.uuid::text not like '00000000-%'
        union select w.uuid::text from public.automation_workflows w join public.device_move_items i on i.kind = 'automation' and i.target_item_id = w.id
            where i.device_move_id in ({$moves}) and w.uuid::text not like '00000000-%'
        union select p.uuid::text from public.device_profiles p join public.device_profile_copies c on c.target_profile_id = p.id where c.source_profile_id = 993031
        union select a.uuid::text from public.device_profile_artifacts a join public.device_profile_copies c on c.target_profile_id = a.device_profile_id where c.source_profile_id = 993031
        union select x.uuid::text from public.profile_parameters x join public.device_profile_copies c on c.target_profile_id = x.device_profile_id where c.source_profile_id = 993031"));
};
// The places in a body that hold one of them.
$cutoverPlaces = static function (mixed $value, string $at, array $made) use (&$cutoverPlaces): array {
    if (is_string($value)) {
        return in_array($value, $made, true) ? [$at] : [];
    }
    if (! is_array($value) && ! is_object($value)) {
        return [];
    }
    $found = [];
    foreach ((array) $value as $key => $one) {
        $found = [...$found, ...$cutoverPlaces($one, $at === '' ? (string) $key : "{$at}.{$key}", $made)];
    }

    return $found;
};
// The places in a body whose text holds one of them, each with the pattern its text
// must match with any UUID there; and a profile's hash, which covers its UUIDs.
$cutoverPatterns = static function (mixed $value, string $at, array $made) use (&$cutoverPatterns): array {
    if (is_string($value)) {
        if (str_ends_with($at, 'profile_hash') && preg_match('/^[0-9a-f]{64}$/', $value)) {
            return [$at => '^[0-9a-f]{64}$'];
        }
        if (in_array($value, $made, true) || array_filter($made, static fn (string $uuid): bool => str_contains($value, $uuid)) === []) {
            return [];
        }

        return [$at => '^'.str_replace(array_map(static fn (string $uuid): string => preg_quote($uuid), $made), '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}', preg_quote($value)).'$'];
    }
    if (! is_array($value) && ! is_object($value)) {
        return [];
    }
    $found = [];
    foreach ((array) $value as $key => $one) {
        $found = [...$found, ...$cutoverPatterns($one, $at === '' ? (string) $key : "{$at}.{$key}", $made)];
    }

    return $found;
};
$cutoverCall = static function (object $who, string $name, string $method, string $path, ?array $body, int $status, array $headers = ['Origin' => ORIGIN]) use (&$cutoverOrder, &$examples, $expect, $cutoverTick, $cutoverMade, $cutoverPlaces): void {
    $cutoverTick();
    $got = $who->send("cutover.{$name}", $method, $path, $body, $headers);
    if ($got !== $status) {
        fwrite(STDERR, json_encode($examples["cutover.{$name}"]['response']['body'], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
    }
    $expect($got, $status, "cutover.{$name}");
    $made = $cutoverPlaces($examples["cutover.{$name}"]['response']['body'], '', $cutoverMade());
    if ($made !== []) {
        $examples["cutover.{$name}"]['generated'] = $made;
    }
    $cutoverOrder[] = "cutover.{$name}";
};
$cutoverSql = static function (string $name, string $sql) use (&$examples, &$cutoverOrder): void {
    DB::unprepared($sql);
    app(PermissionRegistrar::class)->forgetCachedPermissions();
    $examples["cutover.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $cutoverOrder[] = "cutover.{$name}";
};
// A move's UUID, named once it is confirmed, with the activity that names it.
$cutoverName = static function (string $name, string $operation, string $uuid) use ($cutoverSql): void {
    $cutoverSql($name, "update public.activity_log set subject_uuid = '{$uuid}' where subject_uuid = (select uuid from public.device_moves where operation_uuid = '{$operation}');
        update public.device_moves set uuid = '{$uuid}' where operation_uuid = '{$operation}'");
};
// The move's queued ContinueDeviceMove as the worker takes it, a minute later: what it
// asked the runtime (the telemetry captures of the source, which has none).
$cutoverJob = static function (string $name, string $operation) use (&$examples, &$cutoverOrder, $cutoverTick, $cutoverMade, $cutoverPlaces, $cutoverPatterns): void {
    $cutoverTick();
    $asked = [];
    Http::swap(new HttpFactory(app('events')));
    Http::fake(function ($request) use (&$asked) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
            'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
            ...($request->method() === 'GET' ? [] : ['body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)])];

        return Http::response('{"data":[]}', 200, ['Content-Type' => 'application/json']);
    });
    config(['devices.runtime_token' => env('DEVICE_RUNTIME_TOKEN')]);
    $queued = DB::table('jobs')->where('payload', 'like', '%ContinueDeviceMove%')->count();
    if ($queued !== 1) {
        throw new RuntimeException("cutover.{$name}: {$queued} ContinueDeviceMove jobs were queued, not one");
    }
    DB::table('jobs')->where('payload', 'like', '%ContinueDeviceMove%')->delete();
    app()->call([new ContinueDeviceMove((int) DB::table('device_moves')->where('operation_uuid', $operation)->value('id')), 'handle']);
    Http::swap(new HttpFactory(app('events')));
    $made = $cutoverMade();
    foreach ($asked as $i => $one) {
        if (isset($one['body'])) {
            $generated = $cutoverPlaces($one['body'], '', $made);
            $patterned = $cutoverPatterns($one['body'], '', $made);
            $asked[$i] += [...($generated === [] ? [] : ['generated' => $generated]), ...($patterned === [] ? [] : ['patterned' => $patterned])];
        }
    }
    $examples["cutover.{$name}"] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['operation' => $operation], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null], 'at' => now()->toIso8601String(),
        ...($asked === [] ? [] : ['runtimes' => array_map(static fn (array $one): array => ['request' => $one,
            'response' => ['status' => 200, 'body' => '{"data":[]}']], $asked)])];
    $cutoverOrder[] = "cutover.{$name}";
};

$cutoverAsha = $browser();
$cutoverAsha->stamp = true;
// A move of devices that never ran cuts over while it is confirmed, and asks the runtime for captures.
$cutoverAsha->runtime = ['status' => 200, 'body' => '{"data":[]}'];
$cutoverTick();
$expect($cutoverAsha->signIn('cutover.login', $admin->email), 200, 'cutover.login');
$cutoverRuntime = $browser();
$cutoverRuntime->stamp = true;

$cutoverBase = '/api/v1/organizations/'.$acme->uuid;
$cutoverHarbour = $harbour->uuid;
$cutoverReport = static function (string $name, string $device, int $generation, string $event) use ($cutoverCall, $cutoverRuntime, $acme): void {
    $cutoverCall($cutoverRuntime, $name, 'POST', '/api/internal/devices/events', ['uuid' => $event, 'type' => 'device.deactivated.v1',
        'payload' => ['organization_uuid' => $acme->uuid, 'device_uuid' => $device, 'generation' => $generation]], 200, RUNTIME);
};
// A confirmation of what the review just answered, with each archive it lists.
$cutoverConfirmation = static function (string $review, array $devices, string $operation) use (&$examples, $cutoverHarbour): array {
    $answer = $examples["cutover.{$review}"]['response']['body'];

    return ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => $devices, 'operation_uuid' => $operation, 'preview_hash' => $answer->preview_hash,
        'confirmed_archives' => array_map(static fn (object $one): array => ['kind' => $one->kind, 'uuid' => $one->uuid], $answer->archives ?? [])];
};

// What a confirmation must be sent.
$cutoverCall($cutoverAsha, 'store.empty', 'POST', $cutoverBase.'/device-moves', [], 422);
// The pump and the gauge: reviewed, confirmed against a review that changed, then confirmed.
$cutoverPair = [$cutoverUuid('101'), $cutoverUuid('102')];
$cutoverCall($cutoverAsha, 'preview.pair', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => $cutoverPair], 200);
$cutoverPairBody = $cutoverConfirmation('preview.pair', $cutoverPair, $cutoverOperations[0]);
$cutoverCall($cutoverAsha, 'store.changed', 'POST', $cutoverBase.'/device-moves', [...$cutoverPairBody, 'preview_hash' => str_repeat('0', 64)], 409);
$cutoverCall($cutoverAsha, 'store.archives', 'POST', $cutoverBase.'/device-moves', [...$cutoverPairBody, 'confirmed_archives' => [['kind' => 'dashboard', 'uuid' => $cutoverUuid('502')]]], 422);
$cutoverCall($cutoverAsha, 'store', 'POST', $cutoverBase.'/device-moves', $cutoverPairBody, 202);
$cutoverName('store.named', $cutoverOperations[0], $cutoverUuid('951'));
// The same request again answers the same move; the request reused for another move is refused.
$cutoverCall($cutoverAsha, 'store.again', 'POST', $cutoverBase.'/device-moves', $cutoverPairBody, 200);
$cutoverCall($cutoverAsha, 'store.reused', 'POST', $cutoverBase.'/device-moves', [...$cutoverPairBody, 'device_uuids' => [$cutoverUuid('101')]], 409);
$cutoverCall($cutoverAsha, 'show.stopping', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('951'), null, 200);
// The pump stays put while it moves.
$cutoverCall($cutoverAsha, 'pump.while-moving', 'POST', $cutoverBase.'/devices/'.$cutoverUuid('101').'/deactivate', ['draft_revision' => 3], 409);
// The runtime stops the pump; the job moves both.
$cutoverReport('stopped', $cutoverUuid('101'), 3, $cutoverUuid('e01'));
$cutoverJob('job', $cutoverOperations[0]);
$cutoverEnds = static function (string $operation, string $status): void {
    $ended = DB::table('device_moves')->where('operation_uuid', $operation)->value('status');
    if ($ended !== $status) {
        throw new RuntimeException("cutover: the move {$operation} is {$ended}, not {$status}; see storage/logs/laravel.log");
    }
};
$cutoverEnds($cutoverOperations[0], 'completed');
$cutoverCall($cutoverAsha, 'show.completed', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('951'), null, 200);
$cutoverCall($cutoverAsha, 'show.harbour', 'GET', '/api/v1/organizations/'.$cutoverHarbour.'/device-moves/'.$cutoverUuid('951'), null, 200);
$cutoverCall($cutoverAsha, 'store.after', 'POST', $cutoverBase.'/device-moves', $cutoverPairBody, 200);

// The valve and the tap: confirmed, then Asha may no longer move devices into Harbour
// Shop. The runtime stops the valve, and the move waits for the tap; once the tap has
// stopped the cutover is refused and both are resumed: the tap is, the valve's own
// configuration names no source it still has, so it stays stopped with the reason.
$cutoverValve = [$cutoverUuid('103'), $cutoverUuid('106')];
$cutoverCall($cutoverAsha, 'preview.valve', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => $cutoverValve], 200);
$cutoverCall($cutoverAsha, 'store.valve', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.valve', $cutoverValve, $cutoverOperations[1]), 202);
$cutoverName('store.valve.named', $cutoverOperations[1], $cutoverUuid('952'));
$cutoverSql('revoked', "delete from public.model_has_permissions where model_type = 'App\\Domain\\Shared\\Models\\User'
    and model_id = (select id from public.users where email = 'admin@example.test') and organization_id = (select id from public.organizations where slug = 'harbour-shop')
    and permission_id = (select id from public.permissions where name = 'Device.move' and guard_name = 'web')");
$cutoverReport('valve.stopped', $cutoverUuid('103'), 2, $cutoverUuid('e02'));
$cutoverJob('job.valve', $cutoverOperations[1]);
$cutoverEnds($cutoverOperations[1], 'stopping');
$cutoverCall($cutoverAsha, 'show.waiting', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('952'), null, 200);
$cutoverReport('tap.stopped', $cutoverUuid('106'), 2, $cutoverUuid('e03'));
$cutoverJob('job.tap', $cutoverOperations[1]);
$cutoverEnds($cutoverOperations[1], 'failed');
$cutoverCall($cutoverAsha, 'show.failed', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('952'), null, 200);
$cutoverSql('granted', "insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
    select p.id, 'App\\Domain\\Shared\\Models\\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
     where p.name = 'Device.move' and p.guard_name = 'web' and u.email = 'admin@example.test' and o.slug = 'harbour-shop'");

// The lamp never ran: it moves while the move is confirmed.
$cutoverCall($cutoverAsha, 'preview.lamp', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('105')]], 200);
$cutoverCall($cutoverAsha, 'store.lamp', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.lamp', [$cutoverUuid('105')], $cutoverOperations[2]), 202);
$cutoverName('store.lamp.named', $cutoverOperations[2], $cutoverUuid('953'));
$cutoverEnds($cutoverOperations[2], 'completed');
$cutoverCall($cutoverAsha, 'show.lamp', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('953'), null, 200);
// The meter, with the automation that runs on it alone: Asha may now activate devices and
// turn automations on in Harbour Shop, and asks to. Its successor arrives being
// activated, and the automation arrives to start once the successor runs. Before the
// runtime answers, Asha may no longer turn automations on there: the successor's answer
// takes the move on, and the automation is left for someone in Harbour Shop to turn on.
$cutoverSql('meter.granted', "insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
    select p.id, 'App\\Domain\\Shared\\Models\\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
     where p.name in ('Device.activate', 'Workflow.manage', 'Workflow.activate') and p.guard_name = 'web' and u.email = 'admin@example.test' and o.slug = 'harbour-shop'");
$cutoverCall($cutoverAsha, 'preview.meter', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('107')], 'turn_on_automations' => true], 200);
$cutoverCall($cutoverAsha, 'store.meter', 'POST', $cutoverBase.'/device-moves',
    [...$cutoverConfirmation('preview.meter', [$cutoverUuid('107')], $cutoverOperations[3]), 'turn_on_automations' => true], 202);
$cutoverName('store.meter.named', $cutoverOperations[3], $cutoverUuid('954'));
$cutoverReport('meter.stopped', $cutoverUuid('107'), 2, $cutoverUuid('e04'));
$cutoverJob('job.meter', $cutoverOperations[3]);
$cutoverEnds($cutoverOperations[3], 'completed');
$cutoverCall($cutoverAsha, 'show.meter', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('954'), null, 200);
$cutoverSql('meter.revoked', "delete from public.model_has_permissions where model_type = 'App\\Domain\\Shared\\Models\\User'
    and model_id = (select id from public.users where email = 'admin@example.test') and organization_id = (select id from public.organizations where slug = 'harbour-shop')
    and permission_id = (select id from public.permissions where name = 'Workflow.activate' and guard_name = 'web')");
$cutoverArrived = DB::selectOne('select d.uuid::text as uuid, d.desired_configuration_uuid::text as configuration, d.deployment_generation as generation from public.devices d
    join public.device_move_devices r on r.successor_device_id = d.id join public.device_moves m on m.id = r.device_move_id where m.operation_uuid = ?', [$cutoverOperations[3]]);
$cutoverCall($cutoverRuntime, 'meter.applied', 'POST', '/api/internal/devices/events', ['uuid' => $cutoverUuid('e05'), 'type' => 'device.applied.v1',
    'payload' => ['organization_uuid' => $cutoverHarbour, 'device_uuid' => $cutoverArrived->uuid, 'generation' => (int) $cutoverArrived->generation,
        'configuration_uuid' => $cutoverArrived->configuration, 'presence' => 'online']], 200, RUNTIME);
$cutoverJob('job.meter.started', $cutoverOperations[3]);
$cutoverCall($cutoverAsha, 'show.meter.started', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('954'), null, 200);

// The pipe, which an adapter feeds: its successor takes the same adapter source, and the
// adapter is redeployed once, after the commit, with the revision it runs.
$cutoverCall($cutoverAsha, 'preview.pipe', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('108')]], 200);
$cutoverCall($cutoverAsha, 'store.pipe', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.pipe', [$cutoverUuid('108')], $cutoverOperations[4]), 202);
$cutoverName('store.pipe.named', $cutoverOperations[4], $cutoverUuid('955'));
$cutoverEnds($cutoverOperations[4], 'completed');
$cutoverDeploys = DB::table('jobs')->where('queue', 'device-adapters')->where('payload', 'like', '%DeployAdapter%')->count();
if ($cutoverDeploys !== 1) {
    throw new RuntimeException("cutover: {$cutoverDeploys} DeployAdapter jobs were queued for the pipe, not one");
}
DB::table('jobs')->where('queue', 'device-adapters')->delete();

if (DB::table('jobs')->where('payload', 'like', '%ContinueDeviceMove%')->exists()) {
    throw new RuntimeException('cutover: a ContinueDeviceMove job is left queued');
}

// What the moves left, with each UUID made on the way written as `made`.
$cutoverEffects = <<<'SQL'
    with moves as (select id from public.device_moves where operation_uuid in ('00000000-0000-4000-8000-000000993901', '00000000-0000-4000-8000-000000993902', '00000000-0000-4000-8000-000000993903',
        '00000000-0000-4000-8000-000000993904', '00000000-0000-4000-8000-000000993905')),
    moved as (select id from public.devices where id between 993101 and 993108 union select successor_device_id from public.device_move_devices where device_move_id in (select id from moves))
    select regexp_replace(regexp_replace(json_build_object(
        'moves', (select json_agg(json_build_object('uuid', m.uuid, 'operation', m.operation_uuid, 'request_hash', m.request_hash, 'source', m.source_organization_id,
                'target', m.target_organization_id, 'account', m.billing_account_id, 'mover', m.mover_id, 'origin', m.origin, 'status', m.status, 'failure_reason', m.failure_reason,
                'include_history', m.include_history, 'turns_on_automations', m.turns_on_automations, 'review', m.review, 'confirmed_at', m.confirmed_at,
                'cutover_at', m.cutover_at, 'finished_at', m.finished_at, 'created_at', m.created_at, 'updated_at', m.updated_at) order by m.operation_uuid)
            from public.device_moves m where m.id in (select id from moves)),
        'move_devices', (select json_agg(json_build_object('move', m.uuid, 'predecessor', p.code, 'successor', s.code, 'name', r.name, 'code', r.code, 'entity', r.target_entity_id,
                'was_active', r.was_active, 'arrives_active', r.arrives_active, 'stops', r.stop_operation_uuid is not null, 'stop_is_operation', o.id is not null,
                'state', r.state, 'outstanding', r.outstanding_key, 'created_at', r.created_at, 'updated_at', r.updated_at) order by m.operation_uuid, r.id)
            from public.device_move_devices r join public.device_moves m on m.id = r.device_move_id join public.devices p on p.id = r.predecessor_device_id
            left join public.devices s on s.id = r.successor_device_id left join public.device_operations o on o.uuid = r.stop_operation_uuid
            where r.device_move_id in (select id from moves)),
        'move_items', (select json_agg(json_build_object('move', m.uuid, 'kind', i.kind, 'source', i.source_item_id, 'uses_only_moving', i.uses_only_moving, 'action', i.action,
                'omitted', i.omitted, 'target_name', coalesce(w.name, d.name), 'target_organization', coalesce(w.organization_id, d.organization_id),
                'arrives_running', i.arrives_running, 'attention', i.attention, 'created_at', i.created_at, 'updated_at', i.updated_at) order by m.operation_uuid, i.kind, i.source_item_id)
            from public.device_move_items i join public.device_moves m on m.id = i.device_move_id
            left join public.automation_workflows w on i.kind = 'automation' and w.id = i.target_item_id left join public.dashboards d on i.kind = 'dashboard' and d.id = i.target_item_id
            where i.device_move_id in (select id from moves)),
        'devices', (select json_agg(json_build_object('uuid', d.uuid, 'organization', d.organization_id, 'code', d.code, 'name', d.name, 'lifecycle', d.lifecycle, 'presence', d.presence,
                'status', d.deployment_status, 'revision', d.draft_revision, 'generation', d.deployment_generation, 'applied_generation', d.applied_generation,
                'state_revision', d.state_revision, 'draft', d.draft, 'desired', d.desired_configuration_uuid, 'applied', d.applied_configuration_uuid,
                'last_applied', d.last_applied_configuration_uuid, 'diagnostic', d.diagnostic, 'candidate', d.device_discovery_candidate_id, 'reserved', d.reserved_source_uuid,
                'placed_at', d.limit_place_at, 'entity', d.entity_id, 'site', d.site_id, 'created_by', d.created_by, 'updated_by', d.updated_by,
                'created_at', d.created_at, 'updated_at', d.updated_at) order by d.organization_id, d.code)
            from public.devices d where d.id in (select id from moved)),
        'links', (select json_agg(json_build_object('predecessor', p.code, 'successor', s.code, 'source', l.source_organization_id, 'target', l.target_organization_id,
                'move', m.uuid, 'cutover_at', l.cutover_at, 'history', l.history_included, 'created_at', l.created_at) order by p.code)
            from public.device_links l join public.devices p on p.id = l.predecessor_device_id join public.devices s on s.id = l.successor_device_id
            join public.device_moves m on m.id = l.device_move_id where l.device_move_id in (select id from moves)),
        'operations', (select json_agg(json_build_object('device', d.code, 'organization', d.organization_id, 'uuid', o.uuid, 'actor', o.actor_id, 'target', o.target_state, 'kind', o.kind,
                'expected', o.expected_generation, 'generation', o.generation, 'configuration', o.configuration_uuid, 'status', o.status, 'outstanding', o.outstanding_key,
                'diagnostic', o.diagnostic, 'created_at', o.created_at, 'completed_at', o.completed_at) order by d.organization_id, d.code, o.generation)
            from public.device_operations o join public.devices d on d.id = o.device_id where d.id in (select id from moved)),
        'outbox', (select json_agg(json_build_object('type', b.type, 'payload', b.payload, 'created_at', b.created_at) order by b.payload->>'device_uuid', b.payload->>'generation', b.type)
            from public.device_outbox b where b.payload->>'device_uuid' in (select uuid::text from public.devices where id in (select id from moved))
                or b.payload->>'rule_uuid' in (select uuid::text from public.automation_workflows where name like 'Cutover %')),
        'candidates', (select json_agg(json_build_object('uuid', c.uuid, 'status', c.status, 'presence', c.presence, 'updated_at', c.updated_at) order by c.id)
            from public.device_discovery_candidates c where c.sparkplug_gateway_id = 993161),
        'installations', (select json_agg(json_build_object('uuid', i.uuid, 'organization', i.organization_id, 'device', d.code, 'device_organization', d.organization_id,
                'candidate', i.device_adapter_candidate_id, 'revision', i.adapter_revision_uuid, 'serial', i.manufacturer_serial, 'keeps_last_readings', i.keeps_last_readings,
                'started_at', i.started_at, 'ended_at', i.ended_at, 'ended_reason', i.ended_reason, 'by', i.created_by, 'created_at', i.created_at, 'updated_at', i.updated_at)
                order by i.started_at, d.organization_id)
            from public.device_installations i join public.devices d on d.id = i.device_id where i.device_adapter_candidate_id = 993152),
        'adapters', (select json_agg(json_build_object('uuid', a.uuid, 'status', a.status, 'applied', a.applied_revision_uuid, 'desired', a.desired_revision_uuid, 'updated_at', a.updated_at,
                'operations', (select json_agg(json_build_object('uuid', o.uuid, 'organization', o.organization_id, 'revision', o.revision_uuid, 'action', o.action, 'status', o.status,
                    'by', o.created_by, 'created_at', o.created_at, 'updated_at', o.updated_at) order by o.id) from public.device_adapter_operations o where o.device_adapter_id = a.id))
                order by a.id)
            from public.device_adapters a where a.id in (993151, 993155)),
        'settings', (select json_agg(json_build_object('organization', s.organization_id, 'enabled', s.enabled, 'stopped', s.stopped, 'revision', s.revision) order by s.organization_id)
            from public.automation_settings s),
        'profiles', (select json_agg(json_build_object('uuid', p.uuid, 'code', p.code, 'name', p.name, 'category', p.category, 'status', p.status, 'revision', p.revision,
                'draft_revision', p.draft_revision, 'created_by', p.created_by, 'updated_by', p.updated_by, 'created_at', p.created_at, 'updated_at', p.updated_at,
                'artifacts', (select json_agg(json_build_object('uuid', a.uuid, 'revision', a.revision, 'definition', a.definition,
                    'definition_hash', case when p.uuid::text like '00000000-%' then a.definition_hash else 'made' end, 'status', a.status)
                    order by a.revision) from public.device_profile_artifacts a where a.device_profile_id = p.id),
                'parameters', (select json_agg(json_build_object('uuid', x.uuid, 'key', x.key, 'label', x.label, 'kind', x.kind, 'data_type', x.data_type, 'unit', x.unit,
                    'sort_order', x.sort_order) order by x.sort_order, x.key) from public.profile_parameters x where x.device_profile_id = p.id),
                'copies', (select json_agg(json_build_object('source_profile', c.source_profile_id, 'source_artifact', c.source_artifact_id, 'target', c.target_organization_id,
                    'parameter_map', c.parameter_map, 'created_at', c.created_at)) from public.device_profile_copies c where c.target_profile_id = p.id)) order by p.organization_id, p.code)
            from public.device_profiles p where p.code = 'cutpump-993'),
        'automations', (select json_agg(json_build_object('uuid', w.uuid, 'organization', w.organization_id, 'name', w.name, 'revision', w.draft_revision, 'workflow', w.workflow,
                'definition', w.definition, 'generation', w.deployment_generation, 'status', w.deployment_status, 'notifications', w.notification_settings,
                'notification_revision', w.notification_revision, 'archived_at', w.archived_at, 'archived_by', w.archived_by, 'archived_by_move', am.uuid,
                'updated_by', w.updated_by, 'desired', w.desired_deployment_uuid, 'applied', w.applied_deployment_uuid, 'pending', w.pending_operation_uuid,
                'revisions', (select json_agg(json_build_object('revision', r.revision, 'by', r.created_by, 'created_at', r.created_at) order by r.revision)
                    from public.automation_workflow_revisions r where r.automation_workflow_id = w.id),
                'deployments', (select json_agg(json_build_object('uuid', x.uuid, 'generation', x.generation, 'revision', x.draft_revision, 'target', x.target, 'status', x.status,
                    'stopped_reason', x.stopped_reason, 'by', x.created_by, 'created_at', x.created_at, 'completed_at', x.completed_at) order by x.generation)
                    from public.automation_deployments x where x.automation_workflow_id = w.id),
                'created_at', w.created_at, 'updated_at', w.updated_at) order by w.organization_id, w.name, w.id)
            from public.automation_workflows w left join public.device_moves am on am.id = w.archived_by_move_id where w.name like 'Cutover %'),
        'dashboards', (select json_agg(json_build_object('uuid', d.uuid, 'organization', d.organization_id, 'name', d.name, 'widgets', d.widgets, 'layouts', d.layouts,
                'revision', d.revision, 'access', d.access, 'created_by', d.created_by, 'updated_by', d.updated_by, 'archived_at', d.archived_at, 'archived_by', d.archived_by, 'archived_by_move', am.uuid,
                'shares', (select json_agg(json_build_object('role', s.role_id, 'user', s.user_id, 'level', s.level) order by s.user_id, s.role_id) from public.dashboard_shares s where s.dashboard_id = d.id),
                'revisions', (select json_agg(json_build_object('revision', r.revision, 'name', r.name, 'widgets', r.widgets, 'origin', r.origin, 'by', r.created_by,
                    'created_at', r.created_at) order by r.revision) from public.dashboard_revisions r where r.dashboard_id = d.id),
                'created_at', d.created_at, 'updated_at', d.updated_at) order by d.organization_id, d.name, d.id)
            from public.dashboards d left join public.device_moves am on am.id = d.archived_by_move_id where d.name like 'Cutover %'),
        'placements', (select json_agg(json_build_object('device', d.code, 'organization', e.organization_id, 'entity', e.entity_id, 'reason', e.end_reason,
                'started_at', e.started_at, 'ended_at', e.ended_at) order by d.code, e.started_at)
            from public.entity_placements e join public.devices d on d.id = e.device_id where d.id in (select id from moved)),
        'peaks', (select json_agg(json_build_object('account', p.billing_account_id, 'month', p.month, 'peak', p.peak) order by p.billing_account_id, p.month) from public.billing_device_peaks p),
        'activity', (select json_agg(json_build_object('event', a.event, 'description', a.description, 'causer', a.causer_id, 'organization', a.organization_id,
                'subject_type', a.subject_type, 'subject', a.subject_uuid, 'subject_name', a.subject_name, 'properties', a.properties, 'created_at', a.created_at) order by a.id)
            from public.activity_log a where a.created_at >= '2026-03-20 09:00:00+00' and a.created_at < '2026-03-21 00:00:00+00' and a.event not like 'auth.%')
    )::text, '(?!00000000-)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}', 'made', 'g'), '("profile_hash"\s*:\s*")[0-9a-f]{64}', '\1made', 'g') as effects
    SQL;
$examples['cutover.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $cutoverEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($cutoverEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// The PLC, which an OPC UA adapter feeds: PHP moves it and redeploys the collector, which
// the Go build does not deploy yet, so there its confirmation is refused as not available.
// Read after the effects, so what PHP's move left is not compared.
$cutoverCall($cutoverAsha, 'preview.plc', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('109')]], 200);
$cutoverCall($cutoverAsha, 'store.plc', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.plc', [$cutoverUuid('109')], $cutoverOperations[5]), 202);
$cutoverEnds($cutoverOperations[5], 'completed');

$examples['cutover.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $cutoverOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there: rows this section added go, children first; devices from
// before it are checked; and the device peaks, grants, throttle counts and sessions.
Carbon\Carbon::setTestNow();
$app = $boot();
DB::statement('update public.automation_workflows set archived_by_move_id = null where archived_by_move_id not in (select id from recorded_cutover.device_moves)');
DB::statement('update public.dashboards set archived_by_move_id = null where archived_by_move_id not in (select id from recorded_cutover.device_moves)');
foreach (['activity_log', 'device_move_items', 'device_move_devices', 'device_links', 'automation_deployments', 'automation_workflow_revisions', 'dashboard_revisions',
    'dashboard_shares', 'entity_placements', 'parameter_placements', 'binding_parameter_mappings', 'device_operations', 'device_outbox', 'device_configurations',
    'automation_workflows', 'dashboards', 'device_moves', 'devices', 'device_profile_copies', 'profile_parameters', 'profile_parameter_groups', 'device_profile_artifacts',
    'device_profiles', 'device_discovery_candidates', 'sparkplug_gateways', 'sparkplug_connections', 'jobs'] as $table) {
    if ($table === 'devices') {
        foreach (['device_installations', 'device_adapter_operations', 'device_adapter_candidates', 'device_adapter_revisions', 'device_adapters'] as $adapterTable) {
            DB::statement("delete from public.{$adapterTable} p where not exists (select 1 from recorded_cutover.{$adapterTable} r where r.id = p.id)");
        }
    }
    DB::statement("delete from public.{$table} p where not exists (select 1 from recorded_cutover.{$table} r where r.id = p.id)");
}
$cutoverChanged = DB::selectOne('select count(*) as n from public.devices p join recorded_cutover.devices_before r on r.id = p.id where row(r.*)::text is distinct from row(p.*)::text')->n;
if ($cutoverChanged > 0) {
    fwrite(STDERR, "record-examples: the device move cutover changed {$cutoverChanged} device(s) from before\n");
}
DB::statement("delete from public.device_inbox where uuid in ('00000000-0000-4000-8000-000000993e01', '00000000-0000-4000-8000-000000993e02', '00000000-0000-4000-8000-000000993e03',
    '00000000-0000-4000-8000-000000993e04', '00000000-0000-4000-8000-000000993e05')");
DB::statement('delete from public.automation_settings');
DB::statement('insert into public.automation_settings select * from recorded_cutover.automation_settings');
DB::statement('delete from public.model_has_permissions p where not exists (select 1 from recorded_cutover.model_has_permissions r
    where r.permission_id = p.permission_id and r.model_type = p.model_type and r.model_id = p.model_id and r.organization_id is not distinct from p.organization_id)');
DB::statement('delete from public.billing_device_peaks');
DB::statement('insert into public.billing_device_peaks select * from recorded_cutover.billing_device_peaks');
DB::statement('drop schema recorded_cutover cascade');
DB::statement("delete from public.model_has_permissions where model_type = 'App\\Domain\\Shared\\Models\\User'
    and model_id = (select id from public.users where email = 'admin@example.test') and organization_id = (select id from public.organizations where slug = 'harbour-shop')
    and permission_id = (select id from public.permissions where name = 'Device.move' and guard_name = 'web')");
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();
