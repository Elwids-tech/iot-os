<?php

declare(strict_types=1);

/*
 * OPC UA data sources saved (spec 041, Part 16b): the point map held to the contract,
 * the device type and the organization's limit of five points (PointMaps::source), and a
 * map with command points publishing a device type revision whose parameters accept
 * commands, the server asked for its names of a state's values (PointMaps::deviceTypeFor).
 * An OPC UA data source's change proposal is decided from its page through the same
 * save. Run by record-examples.php after adapter-reads.php, in its scope: the fixtures of
 * adapter-reads.php (`adapter-reads.setup`) are put back first, with two device types
 * (`adapter-saves-opcua.setup`), and taken away again at the end. The requests and SQL
 * steps are listed in `adapter-saves-opcua.order`; `adapter-saves-opcua.effects` is what
 * they changed.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$opcuaSavesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
    begin
        -- An air handler: a temperature, a damper and a mode that may become commands (the
        -- mode's first state labelled), and a fan that already accepts one.
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, definition_hash, published_at, created_at, updated_at) values
            (970005, '00000000-0000-4000-8000-0000000ae001', acme, 'air-handler', 'Air handler', 'published', 1, 1, repeat('a', 64), '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970006, '00000000-0000-4000-8000-0000000ae002', acme, 'chiller', 'Chiller', 'draft', 1, 2, repeat('c', 64), '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, kind, data_type, unit, reports_state, accepts_command, display_config, sort_order, created_at, updated_at) values
            (970201, '00000000-0000-4000-8000-0000000ae0a1', 970005, 'supply_temp', 'Supply temperature', 'measurement', 'number', '°C', true, false, null, 0, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970202, '00000000-0000-4000-8000-0000000ae0a2', 970005, 'damper', 'Damper', 'measurement', 'number', '%', true, false, '{"precision": 0}', 1, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970203, '00000000-0000-4000-8000-0000000ae0a3', 970005, 'mode', 'Mode', 'state', 'integer', null, true, false, '{"states": [{"value": 0, "label": "Auto", "tone": "good"}]}', 2, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970204, '00000000-0000-4000-8000-0000000ae0a4', 970005, 'fan', 'Fan', 'state', 'boolean', null, true, true, null, 3, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970205, '00000000-0000-4000-8000-0000000ae0a5', 970006, 'valve', 'Valve', 'measurement', 'number', '%', true, false, null, 0, '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (970016, '00000000-0000-4000-8000-0000000ae011', 970005, 1, repeat('a', 64),
                '{"parameters": [
                    {"key": "supply_temp", "uuid": "00000000-0000-4000-8000-0000000ae0a1", "label": "Supply temperature", "kind": "measurement", "data_type": "number", "unit": "°C", "reports_state": true, "accepts_command": false, "display": []},
                    {"key": "damper", "uuid": "00000000-0000-4000-8000-0000000ae0a2", "label": "Damper", "kind": "measurement", "data_type": "number", "unit": "%", "reports_state": true, "accepts_command": false, "display": {"precision": 0}},
                    {"key": "mode", "uuid": "00000000-0000-4000-8000-0000000ae0a3", "label": "Mode", "kind": "state", "data_type": "integer", "unit": null, "reports_state": true, "accepts_command": false,
                        "display": {"states": [{"value": 0, "label": "Auto", "tone": "good"}]}},
                    {"key": "fan", "uuid": "00000000-0000-4000-8000-0000000ae0a4", "label": "Fan", "kind": "state", "data_type": "boolean", "unit": null, "reports_state": true, "accepts_command": true, "display": []}]}',
                'active', '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970017, '00000000-0000-4000-8000-0000000ae012', 970006, 1, repeat('c', 64),
                '{"parameters": [{"key": "valve", "uuid": "00000000-0000-4000-8000-0000000ae0a5", "label": "Valve", "kind": "measurement", "data_type": "number", "unit": "%", "reports_state": true, "accepts_command": false, "display": []}]}',
                'active', '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00');
    end
    $$
    SQL;
DB::unprepared($opcuaSavesSetup);
$examples['adapter-saves-opcua.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $opcuaSavesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');
putenv('IOT_OPCUA_MAX_POINTS=5');
$_ENV['IOT_OPCUA_MAX_POINTS'] = $_SERVER['IOT_OPCUA_MAX_POINTS'] = '5';
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}

$opcuaSavesOrder = [];
$opcuaSavesPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters';
$opcuaSavesAhu = $opcuaSavesPrefix.'/00000000-0000-4000-8000-0000000ae101';
$opcuaSavesAnswers = static fn (array $body, int $status = 200): array => ['status' => $status, 'body' => json_encode($body, JSON_UNESCAPED_SLASHES)];
// What PHP made while answering: the published device type revision, and the revisions.
$opcuaSavesMarks = static function (string $name) use (&$examples): void {
    $data = $examples[$name]['response']['body']->data ?? null;
    if (! is_object($data)) {
        return;
    }
    $generated = [];
    foreach (['artifact_uuid', 'artifact.uuid'] as $path) {
        $value = data_get($data, $path);
        if (is_string($value) && ! str_starts_with($value, '00000000')) {
            $generated[] = 'data.'.$path;
        }
    }
    if (is_object($data->revision ?? null) && ! str_starts_with((string) $data->revision->uuid, '00000000')) {
        $generated[] = 'data.revision.uuid';
    }
    foreach ($data->revisions ?? [] as $i => $revision) {
        if (! str_starts_with((string) $revision->uuid, '00000000')) {
            $generated[] = "data.revisions.{$i}.uuid";
        }
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    // A revision's content hash covers the device type revision it names: one PHP made
    // is a hash in either answer, not the same one.
    $made = data_get($data, 'artifact_uuid');
    if (is_string($made) && ! str_starts_with($made, '00000000')) {
        $hashes = [];
        if (is_object($data->revision ?? null)) {
            $hashes['data.revision.content_hash'] = '^[0-9a-f]{64}$';
        }
        foreach ($data->revisions ?? [] as $i => $revision) {
            $hashes["data.revisions.{$i}.content_hash"] = '^[0-9a-f]{64}$';
        }
        $examples[$name]['patterned'] = $hashes;
    }
};
$opcuaSavesStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, ?array $manager = null)
    use (&$opcuaSavesOrder, $expect, $opcuaSavesMarks): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-saves-opcua.'.$name, $method, $path, $body), $status, 'adapter-saves-opcua.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $opcuaSavesMarks('adapter-saves-opcua.'.$name);
    $opcuaSavesOrder[] = 'adapter-saves-opcua.'.$name;
};
$opcuaSavesSql = static function (string $name, string $sql) use (&$examples, &$opcuaSavesOrder): void {
    DB::unprepared($sql);
    $examples['adapter-saves-opcua.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $opcuaSavesOrder[] = 'adapter-saves-opcua.'.$name;
};

// A map's readings and equipment, as the point map contract has them.
$opcuaSavesReading = static fn (string $key, string $name, string $type, ?string $unit, ?array $command = null): array => [
    'key' => $key, 'name' => $name, 'data_type' => $type, 'unit' => $unit, 'report' => ['sample_ms' => 10000, 'deadband' => ['kind' => 'none', 'value' => 0]],
    ...($command === null ? [] : ['command' => ['state_key' => $key, ...$command]]),
    'address' => ['relative_path' => [['namespace_uri' => 'urn:example:bms', 'name' => $key]]]];
$opcuaSavesEquipment = static fn (int $i): array => ['source_id' => 'L05/AHU-'.$i, 'display_name' => 'AHU '.$i,
    'address' => ['node_id' => 's=L05-AHU-'.$i, 'namespace_uri' => 'urn:example:bms', 'path' => [['namespace_uri' => 'urn:example:bms', 'name' => 'L05'], ['namespace_uri' => 'urn:example:bms', 'name' => 'AHU-'.$i]]]];
$opcuaSavesMap = static fn (array $readings, int $equipment = 1): array => ['version' => 1, 'protocol' => 'opcua', 'rhythm_seconds' => 300,
    'readings' => $readings, 'equipment' => array_map($opcuaSavesEquipment, range(1, $equipment))];
$opcuaSavesTemp = $opcuaSavesReading('supply_temp', 'Supply temperature', 'number', '°C');
$opcuaSavesDamper = $opcuaSavesReading('damper', 'Damper', 'number', '%', ['limits' => [0, 100]]);
$opcuaSavesMode = $opcuaSavesReading('mode', 'Mode', 'state', null, ['states' => [0, 1, 2], 'override' => ['automatic' => 0]]);
$opcuaSavesFan = $opcuaSavesReading('fan', 'Fan', 'boolean', null, []);
$opcuaSavesBody = static fn (array $source, string $artifact = '00000000-0000-4000-8000-0000000ae011', array $more = []): array => [
    'request_uuid' => '00000000-0000-4000-8000-0000000ae101', 'name' => 'AHU 1', 'artifact_uuid' => $artifact,
    'source' => ['type' => 'opcua', 'connection_uuid' => '00000000-0000-4000-8000-0000000ad060', ...$source], ...$more];

$opcuaSavesAsha = $browser();
$opcuaSavesAsha->signIn('adapter-saves-opcua.login.admin', $admin->email);

// Refused: another organization's connection, no map, a map the contract refuses, a
// reading the device type does not publish, a map over the organization's limit.
$opcuaSavesStep('store.elsewhere', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix,
    $opcuaSavesBody(['connection_uuid' => '00000000-0000-4000-8000-0000000ad062', 'point_map' => $opcuaSavesMap([$opcuaSavesTemp])]), 422);
$opcuaSavesStep('store.no-map', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix, $opcuaSavesBody([]), 422);
$opcuaSavesStep('store.bad-map', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix, $opcuaSavesBody(['point_map' => ['version' => 1, 'readings' => []]]), 422);
$opcuaSavesStep('store.unknown-reading', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix,
    $opcuaSavesBody(['point_map' => $opcuaSavesMap([$opcuaSavesTemp, $opcuaSavesReading('humidity', 'Humidity', 'number', '%'), $opcuaSavesReading('co2', 'CO2', 'number', 'ppm')])]), 422);
$opcuaSavesStep('store.over', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix,
    $opcuaSavesBody(['point_map' => $opcuaSavesMap([$opcuaSavesTemp, $opcuaSavesReading('damper', 'Damper', 'number', '%')], 3)]), 422);
// A command on a device type with unpublished changes.
$opcuaSavesStep('store.unpublished', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix,
    $opcuaSavesBody(['point_map' => $opcuaSavesMap([$opcuaSavesReading('valve', 'Chilled water valve', 'number', '%', ['limits' => [0, 100]])])], '00000000-0000-4000-8000-0000000ae012'), 422);

// Saved with no command: the device type is kept. Then with commands: the server names
// the mode's states, and the device type is published again with the damper and the
// mode accepting commands (the fan already does).
$opcuaSavesStep('store', $opcuaSavesAsha, 'POST', $opcuaSavesPrefix, $opcuaSavesBody(['point_map' => $opcuaSavesMap([$opcuaSavesTemp])]), 201);
$opcuaSavesCommands = $opcuaSavesMap([$opcuaSavesTemp, $opcuaSavesDamper, $opcuaSavesMode, $opcuaSavesFan]);
$opcuaSavesStep('update.commands', $opcuaSavesAsha, 'PUT', $opcuaSavesAhu, [...$opcuaSavesBody(['point_map' => $opcuaSavesCommands]), 'draft_revision' => 1], 200,
    [$opcuaSavesAnswers(['equipment' => [['source_id' => 'L05/AHU-1', 'readings' => [
        ['key' => 'supply_temp', 'node_id' => 's=L05-AHU-1.supply_temp', 'namespace_uri' => 'urn:example:bms', 'data_type' => 'number', 'writable' => false, 'range' => null, 'states' => null],
        ['key' => 'damper', 'node_id' => 's=L05-AHU-1.damper', 'namespace_uri' => 'urn:example:bms', 'data_type' => 'number', 'writable' => true, 'range' => [0, 100], 'states' => null],
        ['key' => 'mode', 'node_id' => 's=L05-AHU-1.mode', 'namespace_uri' => 'urn:example:bms', 'data_type' => 'state', 'writable' => true, 'range' => null,
            'states' => ['Automatic', ' Manual ', str_repeat('Overridden by the building operator ', 3)]],
        ['key' => 'fan', 'node_id' => 's=L05-AHU-1.fan', 'namespace_uri' => 'urn:example:bms', 'data_type' => 'boolean', 'writable' => true, 'range' => null, 'states' => null],
    ]]], 'problems' => []])]);
// The page still names revision 1, which the device type moved past; the latest one
// already accepts the commands, and the server is not asked again.
$opcuaSavesStep('update.old-revision', $opcuaSavesAsha, 'PUT', $opcuaSavesAhu, [...$opcuaSavesBody(['point_map' => $opcuaSavesCommands]), 'draft_revision' => 2], 422);
// The revision published is given a known uuid, so the page can name it.
$opcuaSavesSql('published', "update public.device_profile_artifacts set uuid = '00000000-0000-4000-8000-0000000ae013' where device_profile_id = 970005 and revision = 2");
$opcuaSavesStep('update.latest', $opcuaSavesAsha, 'PUT', $opcuaSavesAhu, [...$opcuaSavesBody(['point_map' => $opcuaSavesCommands], '00000000-0000-4000-8000-0000000ae013'), 'draft_revision' => 2], 200);

// A change proposed for it, decided from its page: one reading fewer, through the same save.
$opcuaSavesProposal = json_encode(['type' => 'opcua', 'connection_uuid' => '00000000-0000-4000-8000-0000000ad060',
    'point_map' => $opcuaSavesMap([$opcuaSavesTemp, $opcuaSavesDamper, $opcuaSavesFan])], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
$opcuaSavesSql('proposal', "insert into public.device_adapter_proposals (id, uuid, device_adapter_id, conversation_id, user_id, draft_revision, code, summary, evidence, content_hash, status,
        created_at, updated_at, organization_id, kind, name, artifact_uuid, source, fixtures, removed_fixtures)
    select 970105, '00000000-0000-4000-8000-0000000ae1a1', a.id, '00000000-0000-4000-8000-0000000ad0c1', u.id, 3, null, 'Stop collecting the mode.', '{}', repeat('e', 64), 'pending',
        '2026-02-01 11:10:00', '2026-02-01 11:10:00', a.organization_id, 'change', null, null, '".str_replace("'", "''", $opcuaSavesProposal)."', null, null
    from public.device_adapters a, public.users u where a.uuid = '00000000-0000-4000-8000-0000000ae101' and u.email = 'admin@example.test'");
$opcuaSavesStep('decide', $opcuaSavesAsha, 'POST', $opcuaSavesAhu.'/proposals/00000000-0000-4000-8000-0000000ae1a1/decision',
    ['action' => 'apply', 'content_hash' => str_repeat('e', 64)], 200);

$opcuaSavesEffects = <<<'SQL'
    select json_build_object(
        'adapter', (select json_build_object('name', a.name, 'draft', a.draft_revision, 'code', a.code, 'fixtures', a.fixtures::text, 'source', a.source::jsonb,
            'secrets', a.secrets is not null, 'connection', a.adapter_connection_id is not null, 'artifact', t.revision, 'status', a.status)
            from public.device_adapters a join public.device_profile_artifacts t on t.id = a.device_profile_artifact_id where a.uuid = '00000000-0000-4000-8000-0000000ae101'),
        'revisions', (select json_agg(json_build_object('revision', r.revision, 'hash', r.content_hash, 'definition', r.definition::jsonb - 'artifact_uuid',
            'snapshot', r.secret_snapshot is not null, 'tested', r.tested_at is not null) order by r.revision)
            from public.device_adapter_revisions r join public.device_adapters a on a.id = r.device_adapter_id where a.uuid = '00000000-0000-4000-8000-0000000ae101'),
        'profiles', (select json_agg(json_build_object('id', p.id, 'status', p.status, 'revision', p.revision, 'draft', p.draft_revision, 'hash', p.definition_hash) order by p.id)
            from public.device_profiles p where p.id in (970005, 970006)),
        'parameters', (select json_agg(json_build_object('key', x.key, 'reports', x.reports_state, 'accepts', x.accepts_command, 'display', x.display_config::jsonb,
            'conversion', x.ingress_conversion::jsonb) order by x.id) from public.profile_parameters x where x.device_profile_id in (970005, 970006)),
        'artifacts', (select json_agg(json_build_object('profile', t.device_profile_id, 'revision', t.revision, 'status', t.status, 'hash', t.definition_hash,
            'definition', t.definition::jsonb) order by t.device_profile_id, t.revision) from public.device_profile_artifacts t where t.device_profile_id in (970005, 970006)),
        'proposal', (select json_build_object('status', status) from public.device_adapter_proposals where id = 970105),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'properties', properties::jsonb) order by id), '[]')
            from public.activity_log where subject_uuid in ('00000000-0000-4000-8000-0000000ae101', '00000000-0000-4000-8000-0000000ae001'))
    ) as effects
    SQL;
$examples['adapter-saves-opcua.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $opcuaSavesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($opcuaSavesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-saves-opcua.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $opcuaSavesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
putenv('IOT_OPCUA_MAX_POINTS');
unset($_ENV['IOT_OPCUA_MAX_POINTS'], $_SERVER['IOT_OPCUA_MAX_POINTS']);
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::unprepared(<<<'SQL'
    delete from public.device_adapter_proposals where id = 970105;
    delete from public.device_adapter_revisions where device_adapter_id in (select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000ae101');
    delete from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000ae101';
    delete from public.activity_log where subject_uuid in ('00000000-0000-4000-8000-0000000ae101', '00000000-0000-4000-8000-0000000ae001');
    delete from public.device_profile_artifacts where device_profile_id in (970005, 970006);
    delete from public.profile_parameters where device_profile_id in (970005, 970006);
    delete from public.device_profiles where id in (970005, 970006);
    SQL);
DB::table('activity_log')->where('event', 'device.adapter.draft.saved')->delete();
DB::unprepared($adapterReadsCleanup);
