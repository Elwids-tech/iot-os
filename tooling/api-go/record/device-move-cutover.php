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
    'binding_parameter_mappings', 'jobs'];
DB::statement('create schema if not exists recorded_cutover');
foreach ($cutoverTables as $table) {
    DB::statement("create table recorded_cutover.{$table} as select id from public.{$table}");
}
DB::statement('create table recorded_cutover.billing_device_peaks as table public.billing_device_peaks');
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
            (993032, (p || '032')::uuid, 993031, 1, repeat('7', 64), ('{"profile": {"code": "cutpump-993", "name": "Cutover pump 993", "category": "pumps"}, "parameters": [{"uuid": "'
                || p || '041", "key": "flow", "label": "Flow", "kind": "measurement", "data_type": "number", "reports_state": false, "accepts_command": false}]}')::jsonb,
                'active', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');

        -- A running pump and a gauge that never ran, moved together; a running valve; a pump that stays; a lamp that never ran.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, applied_generation,
            state_revision, applied_configuration_uuid, last_applied_configuration_uuid, limit_place_at, created_by, created_at, updated_at) values
            (993101, (p || '101')::uuid, acme, 'cutpump-993', 'Cutover Pump 993', 'active', 'online', 'applied', 2, 2, 2, 0, (p || '111')::uuid, (p || '111')::uuid, '2026-03-01 09:00:00+00', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993102, (p || '102')::uuid, acme, 'cutgauge-993', 'Cutover Gauge 993', 'registered', 'unseen', 'inactive', 1, 0, null, 0, null, null, null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993103, (p || '103')::uuid, acme, 'cutvalve-993', 'Cutover Valve 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '113')::uuid, (p || '113')::uuid, '2026-03-01 09:00:00+00', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993104, (p || '104')::uuid, acme, 'cutstay-993', 'Cutover Stay 993', 'active', 'online', 'applied', 1, 1, 1, 0, (p || '114')::uuid, (p || '114')::uuid, '2026-03-01 09:00:00+00', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00'),
            (993105, (p || '105')::uuid, acme, 'cutlamp-993', 'Cutover Lamp 993', 'registered', 'unseen', 'inactive', 1, 0, null, 0, null, null, null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:00+00');
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (993111, (p || '111')::uuid, 993101, 993032, 1, repeat('8', 64), configuration, '2026-03-01 09:00:00+00'),
            (993113, (p || '113')::uuid, 993103, 993032, 1, repeat('9', 64), configuration, '2026-03-01 09:00:00+00'),
            (993114, (p || '114')::uuid, 993104, 993032, 1, repeat('a', 64), configuration, '2026-03-01 09:00:00+00');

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
$cutoverOperations = [$cutoverUuid('901'), $cutoverUuid('902'), $cutoverUuid('903')];
// The UUIDs a move made: its own until it is named, and its successors'.
$cutoverMade = static function () use ($cutoverOperations): array {
    $moves = "select id from public.device_moves where operation_uuid in ('".implode("', '", $cutoverOperations)."')";

    return array_map(static fn (object $row): string => $row->uuid, DB::select("select uuid::text as uuid from public.device_moves where id in ({$moves}) and uuid::text not like '00000000-%'
        union select d.uuid::text from public.devices d join public.device_move_devices row on row.successor_device_id = d.id where row.device_move_id in ({$moves})"));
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
$cutoverJob = static function (string $name, string $operation) use (&$examples, &$cutoverOrder, $cutoverTick): void {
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
$cutoverCall($cutoverAsha, 'show.completed', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('951'), null, 200);
$cutoverCall($cutoverAsha, 'show.harbour', 'GET', '/api/v1/organizations/'.$cutoverHarbour.'/device-moves/'.$cutoverUuid('951'), null, 200);
$cutoverCall($cutoverAsha, 'store.after', 'POST', $cutoverBase.'/device-moves', $cutoverPairBody, 200);

// The valve: confirmed, then Asha may no longer move devices into Harbour Shop. The
// runtime stops it, the cutover is refused and the valve is resumed.
$cutoverCall($cutoverAsha, 'preview.valve', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('103')]], 200);
$cutoverCall($cutoverAsha, 'store.valve', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.valve', [$cutoverUuid('103')], $cutoverOperations[1]), 202);
$cutoverName('store.valve.named', $cutoverOperations[1], $cutoverUuid('952'));
$cutoverSql('revoked', "delete from public.model_has_permissions where model_type = 'App\\Domain\\Shared\\Models\\User'
    and model_id = (select id from public.users where email = 'admin@example.test') and organization_id = (select id from public.organizations where slug = 'harbour-shop')
    and permission_id = (select id from public.permissions where name = 'Device.move' and guard_name = 'web')");
$cutoverReport('valve.stopped', $cutoverUuid('103'), 2, $cutoverUuid('e02'));
$cutoverJob('job.valve', $cutoverOperations[1]);
$cutoverCall($cutoverAsha, 'show.failed', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('952'), null, 200);
$cutoverSql('granted', "insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
    select p.id, 'App\\Domain\\Shared\\Models\\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
     where p.name = 'Device.move' and p.guard_name = 'web' and u.email = 'admin@example.test' and o.slug = 'harbour-shop'");

// The lamp never ran: it moves while the move is confirmed.
$cutoverCall($cutoverAsha, 'preview.lamp', 'POST', $cutoverBase.'/device-moves/preview', ['target_organization_uuid' => $cutoverHarbour, 'device_uuids' => [$cutoverUuid('105')]], 200);
$cutoverCall($cutoverAsha, 'store.lamp', 'POST', $cutoverBase.'/device-moves', $cutoverConfirmation('preview.lamp', [$cutoverUuid('105')], $cutoverOperations[2]), 202);
$cutoverName('store.lamp.named', $cutoverOperations[2], $cutoverUuid('953'));
$cutoverCall($cutoverAsha, 'show.lamp', 'GET', $cutoverBase.'/device-moves/'.$cutoverUuid('953'), null, 200);
if (DB::table('jobs')->where('payload', 'like', '%ContinueDeviceMove%')->exists()) {
    throw new RuntimeException('cutover: a ContinueDeviceMove job is left queued');
}

// What the moves left, with each UUID made on the way written as `made`.
$cutoverEffects = <<<'SQL'
    with moves as (select id from public.device_moves where operation_uuid in ('00000000-0000-4000-8000-000000993901', '00000000-0000-4000-8000-000000993902', '00000000-0000-4000-8000-000000993903')),
    moved as (select id from public.devices where id between 993101 and 993105 union select successor_device_id from public.device_move_devices where device_move_id in (select id from moves))
    select regexp_replace(json_build_object(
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
            from public.device_outbox b where b.payload->>'device_uuid' in (select uuid::text from public.devices where id in (select id from moved))),
        'profiles', (select json_agg(json_build_object('uuid', p.uuid, 'code', p.code, 'name', p.name, 'category', p.category, 'status', p.status, 'revision', p.revision,
                'draft_revision', p.draft_revision, 'created_by', p.created_by, 'updated_by', p.updated_by, 'created_at', p.created_at, 'updated_at', p.updated_at,
                'artifacts', (select json_agg(json_build_object('uuid', a.uuid, 'revision', a.revision, 'definition', a.definition, 'definition_hash', a.definition_hash, 'status', a.status)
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
    )::text, '(?!00000000-)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}', 'made', 'g') as effects
    SQL;
$examples['cutover.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $cutoverEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($cutoverEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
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
    'device_profiles', 'jobs'] as $table) {
    DB::statement("delete from public.{$table} p where not exists (select 1 from recorded_cutover.{$table} r where r.id = p.id)");
}
$cutoverChanged = DB::selectOne('select count(*) as n from public.devices p join recorded_cutover.devices_before r on r.id = p.id where row(r.*)::text is distinct from row(p.*)::text')->n;
if ($cutoverChanged > 0) {
    fwrite(STDERR, "record-examples: the device move cutover changed {$cutoverChanged} device(s) from before\n");
}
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
