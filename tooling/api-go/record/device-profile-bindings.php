<?php

declare(strict_types=1);

/*
 * What a person changes of a device type's transport bindings (spec 041, Part 12l-3e):
 * adding a binding, mapping a parameter to a place of the transport, and deleting a
 * binding. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`profile-bindings.setup`). Each request that
 * names a draft revision reads it from the database first. `profile-bindings.effects`
 * is what the requests left. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$profileBindingsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, definition_hash,
                published_at, created_by, updated_by, created_at, updated_at) values
            (984001, '00000000-0000-4000-8000-0000000bb001', acme, 'binding-meter', 'Binding meter', 'published', 1, 1, repeat('b', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984002, '00000000-0000-4000-8000-0000000bb002', acme, 'binding-other', 'Binding other', 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984004, '00000000-0000-4000-8000-0000000bb004', acme, 'binding-archived', 'Binding archived', 'archived', 1, 1, repeat('a', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984009, '00000000-0000-4000-8000-0000000bb009', beacon, 'binding-beacon', 'Binding beacon', 'draft', 0, 1, null,
                null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, kind, data_type, sort_order, created_at, updated_at) values
            (984031, '00000000-0000-4000-8000-0000000bb031', 984001, 'power', 'Power', 'measurement', 'number', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984032, '00000000-0000-4000-8000-0000000bb032', 984001, 'setpoint', 'Setpoint', 'state', 'number', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984034, '00000000-0000-4000-8000-0000000bb034', 984002, 'elsewhere', 'Elsewhere', 'measurement', 'number', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, adapter_config, compile_status, created_at, updated_at) values
            (984041, '00000000-0000-4000-8000-0000000bb041', 984001, 'modbus', 'Modbus meter', 'active', '{"unit_id": 1}', 'valid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984042, '00000000-0000-4000-8000-0000000bb042', 984001, 'mqtt.json', 'Old feed', 'draft', null, 'pending',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984043, '00000000-0000-4000-8000-0000000bb043', 984002, 'modbus', 'Other binding', 'draft', null, 'pending',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984044, '00000000-0000-4000-8000-0000000bb044', 984004, 'modbus', 'Shelved binding', 'draft', null, 'pending',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.binding_parameter_mappings (id, uuid, transport_binding_id, profile_parameter_id, direction, transport_locator, codec_config,
                transform_config, created_at, updated_at) values
            (984051, '00000000-0000-4000-8000-0000000bb051', 984041, 984031, 'ingress', '{"register": 40001}', '{"type": "float32"}', null,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (984052, '00000000-0000-4000-8000-0000000bb052', 984042, 984031, 'ingress', '{"path": "$.power"}', null, null,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end $$;
    SQL;

DB::unprepared($profileBindingsSetup);
$examples['profile-bindings.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileBindingsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileBindingsOrder = [];
$bindingCall = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$profileBindingsOrder, $expect): void {
    $expect($who->send("profile-bindings.{$name}", $method, $path, $body), $status, "profile-bindings.{$name}");
    $profileBindingsOrder[] = "profile-bindings.{$name}";
};
$bindingsOf = static fn (string $profile, string $org = ''): string => '/api/v1/organizations/'.($org ?: $acme->uuid).'/device-profiles/00000000-0000-4000-8000-0000000bb'.$profile.'/transport-bindings';
$bindingOf = static fn (string $binding, string $profile = '001'): string => $bindingsOf($profile).'/00000000-0000-4000-8000-0000000bb'.$binding;
$bindingRevision = static fn (string $profile = '001'): int => (int) DB::table('device_profiles')->where('uuid', '00000000-0000-4000-8000-0000000bb'.$profile)->value('draft_revision');
$mappingBody = static fn (array $extra = []): array => ['parameter_uuid' => '00000000-0000-4000-8000-0000000bb032', 'direction' => 'bidirectional',
    'transport_locator' => ['register' => 40010, 'function' => 'holding'], ...$extra];

// Vik is a member of Acme: he reads profiles and changes none of them.
$bindingsVik = $browser();
$bindingsVik->signIn('profile-bindings.login.viewer', $viewer->email);
$bindingCall($bindingsVik, 'viewer.store', 'POST', $bindingsOf('001'), ['adapter_key' => 'modbus', 'name' => 'Mine', 'draft_revision' => 1], 403);
$bindingCall($bindingsVik, 'viewer.invalid', 'POST', $bindingsOf('001'), [], 422);
$bindingCall($bindingsVik, 'viewer.mapping', 'POST', $bindingOf('041').'/parameter-mappings', $mappingBody(['draft_revision' => 1]), 403);
$bindingCall($bindingsVik, 'viewer.destroy', 'DELETE', $bindingOf('042'), ['draft_revision' => 1], 403);

$bindingsAsha = $browser();
$bindingsAsha->signIn('profile-bindings.login', $admin->email);

// Adding a binding.
$bindingCall($bindingsAsha, 'store.empty', 'POST', $bindingsOf('001'), [], 422);
$bindingCall($bindingsAsha, 'store.invalid', 'POST', $bindingsOf('001'), ['adapter_key' => 'Modbus TCP', 'name' => str_repeat('n', 256),
    'adapter_config' => 'x', 'status' => 'live', 'compile_status' => 'done', 'draft_revision' => 0], 422);
$bindingCall($bindingsAsha, 'store.stale', 'POST', $bindingsOf('001'), ['adapter_key' => 'modbus', 'name' => 'Late', 'draft_revision' => 9], 409);
$bindingCall($bindingsAsha, 'store.taken', 'POST', $bindingsOf('001'), ['adapter_key' => 'modbus', 'name' => 'Modbus meter',
    'draft_revision' => $bindingRevision()], 422);
$bindingCall($bindingsAsha, 'store', 'POST', $bindingsOf('001'), ['adapter_key' => 'opcua', 'name' => 'OPC UA meter',
    'adapter_config' => ['namespace' => 'urn:example.test:meter', 'interval_ms' => 1000, 'scale' => 1.0], 'status' => 'active',
    'compile_status' => 'pending', 'draft_revision' => $bindingRevision()], 201);
$bindingCall($bindingsAsha, 'store.plain', 'POST', $bindingsOf('001'), ['adapter_key' => 'mqtt.json', 'name' => 'Plain feed',
    'adapter_config' => [], 'draft_revision' => $bindingRevision()], 201);
$bindingCall($bindingsAsha, 'store.archived', 'POST', $bindingsOf('004'), ['adapter_key' => 'modbus', 'name' => 'Unshelved', 'draft_revision' => 1], 422);
$bindingCall($bindingsAsha, 'store.elsewhere', 'POST', $bindingsOf('009'), ['adapter_key' => 'modbus', 'name' => 'Theirs', 'draft_revision' => 1], 404);

// Mapping a parameter.
$mappings = $bindingOf('041').'/parameter-mappings';
$bindingCall($bindingsAsha, 'mapping.empty', 'POST', $mappings, [], 422);
$bindingCall($bindingsAsha, 'mapping.invalid', 'POST', $mappings, ['parameter_uuid' => 'nope', 'direction' => 'sideways', 'transport_locator' => 'x',
    'codec_config' => 1, 'transform_config' => 'y', 'draft_revision' => 'one'], 422);
$bindingCall($bindingsAsha, 'mapping.unknown-binding', 'POST', $bindingOf('0ee').'/parameter-mappings', $mappingBody(['draft_revision' => $bindingRevision()]), 404);
$bindingCall($bindingsAsha, 'mapping.other-binding', 'POST', $bindingOf('043').'/parameter-mappings', $mappingBody(['draft_revision' => $bindingRevision()]), 404);
$bindingCall($bindingsAsha, 'mapping.stale', 'POST', $mappings, $mappingBody(['draft_revision' => 1]), 409);
$bindingCall($bindingsAsha, 'mapping.foreign-parameter', 'POST', $mappings, $mappingBody(['parameter_uuid' => '00000000-0000-4000-8000-0000000bb034',
    'draft_revision' => $bindingRevision()]), 422);
$bindingCall($bindingsAsha, 'mapping', 'POST', $mappings, $mappingBody(['codec_config' => ['type' => 'int16', 'scale' => 0.1],
    'transform_config' => null, 'draft_revision' => $bindingRevision()]), 201);
$bindingCall($bindingsAsha, 'mapping.upper', 'POST', $mappings, ['parameter_uuid' => '00000000-0000-4000-8000-0000000BB032', 'direction' => 'egress',
    'transport_locator' => [40011], 'transform_config' => ['invert' => true], 'draft_revision' => $bindingRevision()], 201);
$bindingCall($bindingsAsha, 'mapping.twice', 'POST', $mappings, $mappingBody(['draft_revision' => $bindingRevision()]), 422);

// Deleting one.
$bindingCall($bindingsAsha, 'destroy.no-revision', 'DELETE', $bindingOf('042'), null, 422);
$bindingCall($bindingsAsha, 'destroy.stale', 'DELETE', $bindingOf('042'), ['draft_revision' => 1], 409);
$bindingCall($bindingsAsha, 'destroy.other', 'DELETE', $bindingOf('043'), ['draft_revision' => $bindingRevision()], 404);
$bindingCall($bindingsAsha, 'destroy', 'DELETE', $bindingOf('042'), ['draft_revision' => $bindingRevision()], 204);
$bindingCall($bindingsAsha, 'destroy.again', 'DELETE', $bindingOf('042'), ['draft_revision' => $bindingRevision()], 404);
$bindingCall($bindingsAsha, 'index.after', 'GET', $bindingsOf('001'), null, 200);

// A binding and a mapping made have UUIDs of their own.
foreach (['store', 'store.plain'] as $which) {
    $examples['profile-bindings.'.$which]['generated'] = ['data.uuid'];
}
$examples['profile-bindings.mapping']['generated'] = ['data.parameter_mappings.1.uuid'];
$examples['profile-bindings.mapping.upper']['generated'] = ['data.parameter_mappings.1.uuid', 'data.parameter_mappings.2.uuid'];
$examples['profile-bindings.index.after']['generated'] = ['data.1.uuid', 'data.2.uuid', 'data.0.parameter_mappings.1.uuid', 'data.0.parameter_mappings.2.uuid'];

$profileBindingsEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('id', p.id, 'status', p.status, 'draft_revision', p.draft_revision, 'updated_by', p.updated_by,
            'touched', p.updated_at > '2026-02-03') order by p.id)
            from public.device_profiles p where p.id between 984000 and 984999),
        'bindings', (select json_agg(json_build_object('uuid', case when b.uuid::text like '00000000-0000-4000-8000-0000000bb%' then b.uuid::text else 'made' end,
            'profile', b.device_profile_id, 'adapter_key', b.adapter_key, 'name', b.name, 'status', b.status, 'adapter_config', b.adapter_config,
            'compile_status', b.compile_status, 'touched', b.updated_at > '2026-02-03',
            'mappings', (select json_agg(json_build_object('parameter', p.key, 'direction', m.direction, 'transport_locator', m.transport_locator,
                'codec_config', m.codec_config, 'transform_config', m.transform_config, 'touched', m.updated_at > '2026-02-03') order by p.key, m.direction)
                from public.binding_parameter_mappings m join public.profile_parameters p on p.id = m.profile_parameter_id
                where m.transport_binding_id = b.id)) order by b.device_profile_id, b.name)
            from public.transport_bindings b where b.device_profile_id between 984000 and 984999),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb) order by l.id)
            from public.activity_log l where l.event like 'device_profile.%')
    )::text as effects
    SQL;
$examples['profile-bindings.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileBindingsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($profileBindingsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['profile-bindings.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileBindingsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'device_profile.%';
    delete from public.binding_parameter_mappings where transport_binding_id in (select id from public.transport_bindings where device_profile_id between 984000 and 984999);
    delete from public.transport_bindings where device_profile_id between 984000 and 984999;
    delete from public.profile_parameters where device_profile_id between 984000 and 984999;
    delete from public.device_profile_artifacts where device_profile_id between 984000 and 984999;
    delete from public.device_profiles where id between 984000 and 984999;
    SQL);
