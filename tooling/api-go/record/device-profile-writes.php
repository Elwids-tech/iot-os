<?php

declare(strict_types=1);

/*
 * What a person changes of a device type's own record (spec 041, Part 12l-3b): making
 * one, editing it (which turns a published profile back into a draft and counts the
 * draft revision), deleting an unused draft, archiving one nothing uses and restoring
 * it, and its parameter groups. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`profile-writes.setup`). Each request that
 * names a draft revision reads it from the database first, so the same numbers come
 * round when the test replays the same requests. `profile-writes.effects` is what the
 * requests left. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$profileWritesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, description, category, status, revision, draft_revision, definition_hash, extensions,
                published_at, created_by, updated_by, created_at, updated_at) values
            (981001, '00000000-0000-4000-8000-0000000bc001', acme, 'boiler', 'Boiler', 'Gas boiler.', 'heating', 'published', 1, 2, repeat('b', 64), '{"vendor": "Example"}',
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981002, '00000000-0000-4000-8000-0000000bc002', acme, 'spare-draft', 'Spare draft', null, null, 'draft', 0, 1, null, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981003, '00000000-0000-4000-8000-0000000bc003', acme, 'used-meter', 'Used meter', null, null, 'published', 1, 1, repeat('u', 64), null,
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981004, '00000000-0000-4000-8000-0000000bc004', acme, 'archived-meter', 'Archived meter', null, null, 'archived', 1, 3, repeat('a', 64), null,
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981005, '00000000-0000-4000-8000-0000000bc005', acme, 'archived-draft', 'Archived draft', null, null, 'archived', 0, 2, null, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981006, '00000000-0000-4000-8000-0000000bc006', acme, 'edited', 'Edited', null, null, 'draft', 1, 4, repeat('e', 64), null,
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981007, '00000000-0000-4000-8000-0000000bc007', acme, 'bound-draft', 'Bound draft', null, null, 'draft', 0, 1, null, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981008, '00000000-0000-4000-8000-0000000bc008', acme, 'idle', 'Idle', null, null, 'published', 1, 1, repeat('i', 64), null,
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981009, '00000000-0000-4000-8000-0000000bc009', beacon, 'beacon-boiler', 'Beacon boiler', null, null, 'draft', 0, 1, null, null,
                null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981010, '00000000-0000-4000-8000-0000000bc010', acme, 'gone', 'Gone', null, null, 'draft', 0, 1, null, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        update public.device_profiles set deleted_at = '2026-02-02 10:00:00+00' where id = 981010;

        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (981011, '00000000-0000-4000-8000-0000000bc011', 981001, 1, repeat('1', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981013, '00000000-0000-4000-8000-0000000bc013', 981003, 1, repeat('3', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981014, '00000000-0000-4000-8000-0000000bc014', 981004, 1, repeat('4', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981016, '00000000-0000-4000-8000-0000000bc016', 981006, 1, repeat('6', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981018, '00000000-0000-4000-8000-0000000bc018', 981008, 1, repeat('8', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameter_groups (id, uuid, device_profile_id, code, label, description, sort_order, created_at, updated_at) values
            (981021, '00000000-0000-4000-8000-0000000bc021', 981001, 'readings', 'Readings', null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981022, '00000000-0000-4000-8000-0000000bc022', 981001, 'spare', 'Spare', 'Nothing yet.', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (981023, '00000000-0000-4000-8000-0000000bc023', 981002, 'other', 'Other profile', null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_parameters (id, uuid, device_profile_id, parameter_group_id, key, label, kind, data_type, unit, sort_order, created_at, updated_at) values
            (981031, '00000000-0000-4000-8000-0000000bc031', 981001, 981022, 'flow_temperature', 'Flow temperature', 'measurement', 'number', '°C', 0,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, compile_status, created_at, updated_at) values
            (981061, '00000000-0000-4000-8000-0000000bc061', 981007, 'mqtt', 'Broker', 'draft', 'pending', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        -- A device configured from the used meter, and one with a draft on it.
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', 981081, 'uuid', '00000000-0000-4000-8000-0000000bc081', 'code', 'meter-81',
            'name', 'Meter 81', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null,
            'applied_configuration_uuid', null, 'desired_configuration_uuid', null, 'last_applied_configuration_uuid', null, 'draft', null)) made;
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', 981082, 'uuid', '00000000-0000-4000-8000-0000000bc082', 'code', 'meter-82',
            'name', 'Meter 82', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null,
            'applied_configuration_uuid', null, 'desired_configuration_uuid', null, 'last_applied_configuration_uuid', null,
            'draft', '{"artifact_uuid": "00000000-0000-4000-8000-0000000bc013"}'::jsonb)) made;
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (981091, '00000000-0000-4000-8000-0000000bc091', 981081, 981013, 1, repeat('a', 64), '{}', '2026-02-02 11:00:00+00');
    end
    $$;
    SQL;
DB::unprepared($profileWritesSetup);
$examples['profile-writes.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileWritesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileWritesOrder = [];
$profileWrite = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$profileWritesOrder, $expect): void {
    $expect($who->send("profile-writes.{$name}", $method, $path, $body), $status, "profile-writes.{$name}");
    $profileWritesOrder[] = "profile-writes.{$name}";
};
$writesPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-profiles';
$writesProfile = static fn (string $last): string => $writesPrefix.'/00000000-0000-4000-8000-0000000bc'.$last;
$draftRevision = static fn (string $last): int => (int) DB::table('device_profiles')->where('uuid', '00000000-0000-4000-8000-0000000bc'.$last)->value('draft_revision');

// Vik is a member of Acme: he reads profiles and changes none of them.
$writesVik = $browser();
$writesVik->signIn('profile-writes.login.viewer', $viewer->email);
$profileWrite($writesVik, 'viewer.store', 'POST', $writesPrefix, ['code' => 'mine', 'name' => 'Mine'], 403);
$profileWrite($writesVik, 'viewer.update', 'PATCH', $writesProfile('001'), ['name' => 'Mine', 'draft_revision' => 2], 403);
$profileWrite($writesVik, 'viewer.destroy', 'DELETE', $writesProfile('002'), ['draft_revision' => 1], 403);
$profileWrite($writesVik, 'viewer.archive', 'POST', $writesProfile('008').'/archive', ['draft_revision' => 1], 403);
$profileWrite($writesVik, 'viewer.group', 'POST', $writesProfile('001').'/parameter-groups', ['code' => 'mine', 'label' => 'Mine', 'draft_revision' => 2], 403);
$profileWrite($writesVik, 'viewer.reorder', 'PUT', $writesProfile('001').'/group-order', ['draft_revision' => 2, 'group_uuids' => []], 403);

$writesAsha = $browser();
$writesAsha->signIn('profile-writes.login.admin', $admin->email);
$profileWrite($writesAsha, 'store.empty', 'POST', $writesPrefix, [], 422);
foreach ([
    'store.invalid' => ['code' => 'Bad Code', 'name' => str_repeat('n', 256), 'description' => ['x'], 'category' => 5, 'extensions' => 'x'],
    'store.prohibited' => ['code' => 'ok', 'name' => 'Ok', 'status' => 'published', 'organization_id' => 1],
    'store.taken' => ['code' => 'boiler', 'name' => 'Another boiler'],
    'store.taken-deleted' => ['code' => 'gone', 'name' => 'Gone again'],
] as $which => $body) {
    $profileWrite($writesAsha, $which, 'POST', $writesPrefix, $body, 422);
}
$profileWrite($writesAsha, 'store', 'POST', $writesPrefix, ['code' => 'heat-pump.v2', 'name' => ' Heat pump ', 'description' => '', 'category' => 'heating',
    'extensions' => ['vendor' => ['name' => 'Example'], 'tags' => []]], 201);
$examples['profile-writes.store']['generated'] = ['data.uuid'];
$profileWrite($writesAsha, 'store.plain', 'POST', $writesPrefix, ['code' => 'plain', 'name' => 'Plain'], 201);
$examples['profile-writes.store.plain']['generated'] = ['data.uuid'];
$heatPump = (string) DB::table('device_profiles')->where('organization_id', $acme->getKey())->where('code', 'heat-pump.v2')->value('uuid');

$profileWrite($writesAsha, 'update.no-revision', 'PATCH', $writesProfile('001'), ['name' => 'Boiler'], 422);
$profileWrite($writesAsha, 'update.invalid', 'PATCH', $writesProfile('001'), ['code' => '-bad', 'name' => null, 'draft_revision' => 0, 'revision' => 4, 'status' => 'draft'], 422);
$profileWrite($writesAsha, 'update.stale', 'PATCH', $writesProfile('001'), ['name' => 'Boiler', 'draft_revision' => 1], 409);
$profileWrite($writesAsha, 'update', 'PATCH', $writesProfile('001'), ['name' => 'Boiler 2', 'category' => 'hot-water', 'description' => null,
    'extensions' => ['vendor' => 'Example', 'models' => ['B-1']], 'draft_revision' => $draftRevision('001')], 200);
$profileWrite($writesAsha, 'update.same', 'PATCH', $writesProfile('001'), ['name' => 'Boiler 2', 'draft_revision' => $draftRevision('001')], 200);
$profileWrite($writesAsha, 'update.code-taken', 'PATCH', $writesProfile('001'), ['code' => 'spare-draft', 'draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'update.code', 'PATCH', $writesProfile('001'), ['code' => 'boiler.v2', 'draft_revision' => $draftRevision('001')], 200);
$profileWrite($writesAsha, 'update.archived', 'PATCH', $writesProfile('004'), ['name' => 'Back', 'draft_revision' => $draftRevision('004')], 422);
$profileWrite($writesAsha, 'update.elsewhere', 'PATCH', '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bc009', ['name' => 'Mine', 'draft_revision' => 1], 404);
$profileWrite($writesAsha, 'update.deleted', 'PATCH', $writesProfile('010'), ['name' => 'Back', 'draft_revision' => 1], 404);
$profileWrite($writesAsha, 'update.made', 'PATCH', $writesPrefix.'/'.$heatPump, ['description' => 'Air source.', 'draft_revision' => 1], 200);

$profileWrite($writesAsha, 'destroy.no-revision', 'DELETE', $writesProfile('002'), null, 422);
$profileWrite($writesAsha, 'destroy.stale', 'DELETE', $writesProfile('002'), ['draft_revision' => 7], 409);
$profileWrite($writesAsha, 'destroy.published', 'DELETE', $writesProfile('008'), ['draft_revision' => 1], 422);
$profileWrite($writesAsha, 'destroy.versions', 'DELETE', $writesProfile('001'), ['draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'destroy.bound', 'DELETE', $writesProfile('007'), ['draft_revision' => 1], 422);
$profileWrite($writesAsha, 'destroy', 'DELETE', $writesProfile('002'), ['draft_revision' => 1], 204);
$profileWrite($writesAsha, 'destroy.again', 'DELETE', $writesProfile('002'), ['draft_revision' => 1], 404);

$profileWrite($writesAsha, 'archive.no-revision', 'POST', $writesProfile('008').'/archive', [], 422);
$profileWrite($writesAsha, 'archive.used', 'POST', $writesProfile('003').'/archive', ['draft_revision' => 1], 422);
$profileWrite($writesAsha, 'archive.unpublished', 'POST', $writesProfile('006').'/archive', ['draft_revision' => 4], 422);
$profileWrite($writesAsha, 'archive.already', 'POST', $writesProfile('004').'/archive', ['draft_revision' => 3], 422);
$profileWrite($writesAsha, 'archive.stale', 'POST', $writesProfile('008').'/archive', ['draft_revision' => 5], 409);
$profileWrite($writesAsha, 'archive', 'POST', $writesProfile('008').'/archive', ['draft_revision' => 1], 200);
$profileWrite($writesAsha, 'archive.draft', 'POST', $writesProfile('007').'/archive', ['draft_revision' => 1], 200);
$profileWrite($writesAsha, 'restore.not-archived', 'POST', $writesProfile('003').'/restore', ['draft_revision' => 1], 422);
$profileWrite($writesAsha, 'restore', 'POST', $writesProfile('004').'/restore', ['draft_revision' => 3], 200);
$profileWrite($writesAsha, 'restore.draft', 'POST', $writesProfile('005').'/restore', ['draft_revision' => 2], 200);
$profileWrite($writesAsha, 'restore.again', 'POST', $writesProfile('008').'/restore', ['draft_revision' => $draftRevision('008')], 200);

// The boiler's parameter groups.
$groups = $writesProfile('001').'/parameter-groups';
$profileWrite($writesAsha, 'group.invalid', 'POST', $groups, ['code' => 'Power!', 'label' => '', 'sort_order' => 'first', 'draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'group.stale', 'POST', $groups, ['code' => 'power', 'label' => 'Power', 'draft_revision' => 1], 409);
$profileWrite($writesAsha, 'group.taken', 'POST', $groups, ['code' => 'readings', 'label' => 'More readings', 'draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'group', 'POST', $groups, ['code' => 'power', 'label' => ' Power ', 'description' => 'Electrical.', 'draft_revision' => $draftRevision('001')], 201);
$examples['profile-writes.group']['generated'] = ['data.uuid'];
$profileWrite($writesAsha, 'group.ordered', 'POST', $groups, ['code' => 'gas', 'label' => 'Gas', 'sort_order' => 7, 'draft_revision' => $draftRevision('001')], 201);
$examples['profile-writes.group.ordered']['generated'] = ['data.uuid'];
$power = (string) DB::table('profile_parameter_groups')->where('device_profile_id', 981001)->where('code', 'power')->value('uuid');
$gas = (string) DB::table('profile_parameter_groups')->where('device_profile_id', 981001)->where('code', 'gas')->value('uuid');
$profileWrite($writesAsha, 'group.update', 'PATCH', $groups.'/00000000-0000-4000-8000-0000000bc021', ['label' => 'Live readings', 'description' => null, 'draft_revision' => $draftRevision('001')], 200);
$profileWrite($writesAsha, 'group.update.made', 'PATCH', $groups.'/'.$power, ['code' => 'electrical', 'draft_revision' => $draftRevision('001')], 200);
$profileWrite($writesAsha, 'group.update.taken', 'PATCH', $groups.'/'.$power, ['code' => 'readings', 'draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'group.update.invalid', 'PATCH', $groups.'/'.$power, ['code' => 'Bad', 'label' => null], 422);
$profileWrite($writesAsha, 'group.update.other', 'PATCH', $groups.'/00000000-0000-4000-8000-0000000bc023', ['label' => 'Mine', 'draft_revision' => $draftRevision('001')], 404);
$profileWrite($writesAsha, 'group.update.unknown', 'PATCH', $groups.'/00000000-0000-4000-8000-0000000bc0ff', ['label' => 'Gone', 'draft_revision' => $draftRevision('001')], 404);
$profileWrite($writesAsha, 'group.destroy.no-revision', 'DELETE', $groups.'/00000000-0000-4000-8000-0000000bc022', null, 422);
$profileWrite($writesAsha, 'group.destroy', 'DELETE', $groups.'/00000000-0000-4000-8000-0000000bc022', ['draft_revision' => $draftRevision('001')], 204);
$order = $writesProfile('001').'/group-order';
$profileWrite($writesAsha, 'reorder.missing', 'PUT', $order, ['draft_revision' => $draftRevision('001'), 'group_uuids' => [$gas]], 422);
$profileWrite($writesAsha, 'reorder.twice', 'PUT', $order, ['draft_revision' => $draftRevision('001'), 'group_uuids' => [$gas, $gas, $power]], 422);
$profileWrite($writesAsha, 'reorder.not-a-list', 'PUT', $order, ['draft_revision' => $draftRevision('001'), 'group_uuids' => 'all'], 422);
$profileWrite($writesAsha, 'reorder.absent', 'PUT', $order, ['draft_revision' => $draftRevision('001')], 422);
$profileWrite($writesAsha, 'reorder.foreign', 'PUT', $order, ['draft_revision' => $draftRevision('001'),
    'group_uuids' => [$gas, $power, '00000000-0000-4000-8000-0000000bc023']], 422);
$profileWrite($writesAsha, 'reorder', 'PUT', $order, ['draft_revision' => $draftRevision('001'),
    'group_uuids' => [$gas, '00000000-0000-4000-8000-0000000bc021', $power]], 204);
$profileWrite($writesAsha, 'show.after', 'GET', $writesProfile('001'), null, 200);

// A change's moment is when it ran: any time will do there.
foreach (['store', 'store.plain', 'update', 'update.same', 'update.code', 'update.made', 'archive', 'archive.draft', 'restore', 'restore.draft', 'restore.again', 'show.after'] as $which) {
    $examples['profile-writes.'.$which]['moments'] = ['data.updated_at'];
}

$profileWritesEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('uuid', case when p.uuid::text like '00000000-0000-4000-8000-0000000bc%' then p.uuid::text else 'made' end,
            'code', p.code, 'name', p.name, 'description', p.description, 'category', p.category, 'status', p.status, 'revision', p.revision,
            'draft_revision', p.draft_revision, 'extensions', p.extensions, 'created_by', p.created_by, 'updated_by', p.updated_by,
            'deleted', p.deleted_at is not null, 'touched', p.updated_at > '2026-02-03') order by p.code)
            from public.device_profiles p where p.id between 981000 and 981999 or p.code in ('heat-pump.v2', 'plain')),
        'groups', (select json_agg(json_build_object('uuid', case when g.uuid::text like '00000000-0000-4000-8000-0000000bc%' then g.uuid::text else 'made' end,
            'profile', g.device_profile_id, 'code', g.code, 'label', g.label, 'description', g.description, 'sort_order', g.sort_order,
            'touched', g.updated_at > '2026-02-03') order by g.device_profile_id, g.code)
            from public.profile_parameter_groups g where g.device_profile_id between 981000 and 981999),
        'parameters', (select json_agg(json_build_object('key', pp.key, 'group', pp.parameter_group_id, 'touched', pp.updated_at > '2026-02-03') order by pp.key)
            from public.profile_parameters pp where pp.device_profile_id between 981000 and 981999),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000bc%' then l.subject_uuid::text else 'made' end,
            'subject_id', case when l.subject_id between 981000 and 981999 then l.subject_id end,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb) order by l.id)
            from public.activity_log l where l.event like 'device_profile.%')
    )::text as effects
    SQL;
$examples['profile-writes.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileWritesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($profileWritesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['profile-writes.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileWritesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'device_profile.%';
    delete from public.device_configurations where id between 981000 and 981999;
    delete from public.devices where id between 981000 and 981999;
    delete from public.transport_bindings where id between 981000 and 981999;
    delete from public.profile_parameters where device_profile_id between 981000 and 981999;
    delete from public.profile_parameter_groups where device_profile_id between 981000 and 981999;
    delete from public.device_profile_artifacts where id between 981000 and 981999;
    delete from public.device_profiles where id between 981000 and 981999 or code in ('heat-pump.v2', 'plain');
    SQL);
