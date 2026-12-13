<?php

declare(strict_types=1);

/*
 * Data sources saved and deleted (spec 041, Part 13g): MQTT, webhook and polling
 * sources made, changed and deleted, with the adapter manager faked. Run by
 * record-examples.php after adapter-reads.php, in its scope: the fixtures of
 * adapter-reads.php (`adapter-reads.setup`) are put back first, with two more device
 * type revisions and a data source that waits for a deployment
 * (`adapter-saves.setup`), and taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$savesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        -- Another device type, and a revision of the flow meter that reads flow in another unit.
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, created_at, updated_at) values
            (970004, '00000000-0000-4000-8000-0000000ad007', acme, 'level-sensor', 'Level sensor', 'published', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (970014, '00000000-0000-4000-8000-0000000ad005', 970004, 1, repeat('b', 64),
                '{"parameters": [{"key": "level", "uuid": "00000000-0000-4000-8000-0000000ad0a2", "kind": "measured", "unit": "m", "data_type": "number"}]}',
                'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (970015, '00000000-0000-4000-8000-0000000ad006', 970001, 3, repeat('c', 64),
                '{"parameters": [{"key": "flow", "uuid": "00000000-0000-4000-8000-0000000ad0a1", "kind": "measured", "unit": "m3/h", "data_type": "number"},
                  {"key": "total", "uuid": "00000000-0000-4000-8000-0000000ad0a3", "kind": "derived", "unit": "m3", "data_type": "number"}]}',
                'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        -- A data source a deployment is busy with.
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, draft_revision, code, fixtures, source, secrets,
                status, created_by, created_at, updated_at)
            values (970047, '00000000-0000-4000-8000-0000000ad090', acme, 970011, 'Pending feed', 1, 'function decode(input) { return input; }', '[]',
                '{"type": "platform", "url": null, "topics": ["p/+"]}', null, 'pending', asha, '2026-02-06 10:00:00', '2026-02-06 10:00:00');
        insert into public.device_adapter_revisions (id, uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by, created_at, updated_at)
            values (970058, '00000000-0000-4000-8000-0000000ad091', 970047, 1, repeat('0', 64), '{}', 'x', asha, '2026-02-06 10:00:00', '2026-02-06 10:00:00');
    end
    $$
    SQL;
DB::unprepared($savesSetup);
$examples['adapter-saves.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $savesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');
putenv('IOT_WEBHOOK_PUBLIC_URL=https://hooks.example.test');
$_ENV['IOT_WEBHOOK_PUBLIC_URL'] = $_SERVER['IOT_WEBHOOK_PUBLIC_URL'] = 'https://hooks.example.test';

$savesOrder = [];
$savesPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters';
$savesLine = $savesPrefix.'/00000000-0000-4000-8000-0000000ad020';
$savesHook = $savesPrefix.'/00000000-0000-4000-8000-0000000ad030';
$savesPoll = $savesPrefix.'/00000000-0000-4000-8000-0000000ad040';
$savesPending = $savesPrefix.'/00000000-0000-4000-8000-0000000ad090';
$savesHarbour = $savesPrefix.'/00000000-0000-4000-8000-0000000ad070';
$savesRoof = $savesPrefix.'/00000000-0000-4000-8000-0000000af001';
$savesStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, ?array $manager = null) use (&$savesOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-saves.'.$name, $method, $path, $body), $status, 'adapter-saves.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $savesOrder[] = 'adapter-saves.'.$name;
};

$savesAsha = $browser();
$savesAsha->signIn('adapter-saves.login.admin', $admin->email);
$savesVik = $browser();
$savesVik->signIn('adapter-saves.login.viewer', $viewer->email);
$savesGuest = $browser();
$savesGuest->send('adapter-saves.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

$savesCode = 'function decode(input) { return input; }';
$savesRoofBody = ['request_uuid' => '00000000-0000-4000-8000-0000000af001', 'name' => 'Roof meters', 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002',
    'code' => $savesCode, 'fixtures' => [['payload' => ['flow' => 12.0, 'note' => 'a/b'], 'topic' => 'roof/1/live', 'unknown' => 'dropped'], ['payload_base64' => 'AQID', 'expect_error' => true]],
    'source' => ['type' => 'platform', 'topics' => ['roof/+/live']]];
$savesPollSource = static fn (array $over = []): array => array_replace_recursive(['type' => 'poll',
    'request' => ['method' => 'GET', 'url' => 'https://api.example.test/v2/readings', 'query' => [['name' => 'since', 'value' => '{cursor}']], 'headers' => [['name' => 'X-Client', 'value' => 'iot']]],
    'credentials' => ['placement' => 'header', 'name' => 'X-Api-Key'], 'records' => '/items', 'cursor' => ['kind' => 'timestamp', 'pointer' => '/next']], $over);
$savesPollBody = static fn (array $over = [], string $uuid = '00000000-0000-4000-8000-0000000af003'): array => ['request_uuid' => $uuid, 'name' => 'Vendor readings',
    'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'code' => $savesCode, 'fixtures' => [], 'source' => $savesPollSource($over)];

// Refused by the rules: the request's id, the fields, the samples.
$savesStep('store.no-request', $savesAsha, 'POST', $savesPrefix, ['name' => 'Roof meters'], 422);
$savesStep('store.invalid', $savesAsha, 'POST', $savesPrefix, ['request_uuid' => '00000000-0000-4000-8000-0000000af0ff', 'name' => '', 'artifact_uuid' => 'nope',
    'secrets' => ['username' => 5, 'pin' => '1234']], 422);
$savesStep('store.bad-samples', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'fixtures' => [['topic' => 5, 'payload_base64' => 7, 'expect_error' => 'maybe',
    'source' => 'ftp', 'received_at' => 'not a date', 'http' => 'x']]], 422);
$savesStep('store.no-payload', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'fixtures' => [['topic' => 'roof/1/live']]], 422);
$savesStep('store.archived', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad004'], 422);
$savesStep('store.foreign-type', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad082'], 404);
// Brokers and topics.
$savesStep('store.vendor-no-url', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'vendor', 'topics' => ['v/+'], 'extra' => 1]], 422);
$savesStep('store.vendor-credentials', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'vendor', 'url' => 'mqtts://user:pw@broker.example.test', 'topics' => ['v/+']]], 422);
$savesStep('store.broad-topic', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'platform', 'topics' => ['#']]], 422);
$savesStep('store.half-wildcard', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'platform', 'topics' => ['roof/a+/live']]], 422);
$savesStep('store.no-topics', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'platform', 'topics' => []]], 422);
// Webhooks.
$savesStep('store.webhook-invalid', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'source' => ['type' => 'webhook', 'auth' => ['mode' => 'hmac', 'encoding' => 'hex64', 'prefix' => 'sha 256=']]], 422);
// Polling: the address, placeholders, headers, the body, the credentials, paging and the cursor.
foreach ([
    'poll-http' => ['request' => ['url' => 'http://api.example.test/readings']],
    'poll-private' => ['request' => ['url' => 'https://10.0.0.5/readings']],
    'poll-localhost' => ['request' => ['url' => 'https://localhost/readings']],
    'poll-user' => ['request' => ['url' => 'https://me:pw@api.example.test/readings']],
    'poll-braces' => ['request' => ['url' => 'https://api.example.test/{cursor}']],
    'poll-placeholder' => ['request' => ['query' => [['name' => 'since', 'value' => '{since}']]]],
    'poll-header' => ['request' => ['headers' => [['name' => 'Authorization', 'value' => 'x']]]],
    'poll-get-body' => ['request' => ['body' => '{"since": "{cursor}"}']],
    'poll-not-json' => ['request' => ['method' => 'POST', 'body' => '{"since": {cursor}']],
    'poll-unnamed' => ['credentials' => ['placement' => 'query', 'name' => null]],
    'poll-full-page' => ['page' => ['more' => 'full_page']],
    'poll-window-pages' => ['page' => ['size' => 50], 'cursor' => ['kind' => 'window', 'pointer' => null]],
    'poll-token' => ['page' => ['more' => 'token']],
    'poll-no-pointer' => ['cursor' => ['pointer' => null]],
    'poll-pointer' => ['records' => 'items'],
    'poll-rules' => ['request' => ['method' => 'PATCH', 'headers' => [['name' => 'Bad Header', 'value' => 'x']]], 'interval_seconds' => 5, 'cursor' => ['kind' => 'page']],
] as $savesCase => $savesOver) {
    $savesStep('store.'.$savesCase, $savesAsha, 'POST', $savesPrefix, $savesPollBody($savesOver), 422);
}
$savesStep('viewer.store', $savesVik, 'POST', $savesPrefix, $savesRoofBody, 403);
$savesStep('guest.store', $savesGuest, 'POST', $savesPrefix, $savesRoofBody, 401);

// Made: a platform source; the same request again; the request's id for another setup.
$savesStep('store', $savesAsha, 'POST', $savesPrefix, $savesRoofBody, 201);
$savesStep('store.again', $savesAsha, 'POST', $savesPrefix, $savesRoofBody, 201);
$savesStep('store.reused', $savesAsha, 'POST', $savesPrefix, [...$savesRoofBody, 'name' => 'Other meters'], 409);
// A webhook, a polling source with its key, and a vendor broker with a sign-in.
$savesStep('store.webhook', $savesAsha, 'POST', $savesPrefix, ['request_uuid' => '00000000-0000-4000-8000-0000000af002', 'name' => 'Vendor pushes',
    'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'code' => $savesCode, 'fixtures' => [],
    'source' => ['type' => 'webhook', 'auth' => ['mode' => 'header', 'header' => 'X-Token']], 'secrets' => ['password' => 'ignored']], 201);
$savesStep('store.poll', $savesAsha, 'POST', $savesPrefix, [...$savesPollBody(['request' => ['method' => 'POST', 'body' => '{"since": "{cursor}", "size": {page_size}}'],
    'page' => ['size' => 100, 'size_param' => 'limit']]), 'secrets' => ['api_key' => 'recorded-key', 'token' => '']], 201);
$savesStep('store.vendor', $savesAsha, 'POST', $savesPrefix, ['request_uuid' => '00000000-0000-4000-8000-0000000af004', 'name' => 'Vendor broker',
    'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'code' => $savesCode, 'fixtures' => [['payload' => ['flow' => 3]]],
    'source' => ['type' => 'vendor', 'url' => 'mqtts://broker.example.test:8883', 'topics' => ['vendor/+/data', 'vendor/#']],
    'secrets' => ['username' => 'vendor', 'password' => 'recorded-vendor-password', 'api_key' => 'not for brokers']], 201);
$examples['adapter-saves.store.webhook']['patterned'] = ['data.webhook.ingest_url' => '^https://hooks\.example\.test/w/[A-Za-z0-9]{32}$'];

// Changed: a stale page, a revision sent as text, the draft again and again.
$savesRoofChange = [...$savesRoofBody, 'code' => 'function decode(input) { return { flow: input.flow }; }'];
unset($savesRoofChange['request_uuid']);
$savesStep('update.stale', $savesAsha, 'PUT', $savesRoof, [...$savesRoofChange, 'draft_revision' => 5], 409);
$savesStep('update.no-revision', $savesAsha, 'PUT', $savesRoof, $savesRoofChange, 422);
$savesStep('update', $savesAsha, 'PUT', $savesRoof, [...$savesRoofChange, 'draft_revision' => 1], 200);
$savesStep('update.same', $savesAsha, 'PUT', $savesRoof, [...$savesRoofChange, 'draft_revision' => 2], 200);
// A deployed revision stays as it was: the next save opens another.
$savesStep('update.deployed', $savesAsha, 'PUT', $savesPoll, [...$savesPollBody(), 'name' => 'Vendor API', 'draft_revision' => 1, 'secrets' => ['token' => 'recorded-token']], 200);
// A webhook source becomes a broker's: its secrets start again.
$savesStep('update.retyped', $savesAsha, 'PUT', $savesHook, ['name' => 'Vendor hook', 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'code' => $savesCode,
    'fixtures' => [], 'source' => ['type' => 'platform', 'topics' => ['hook/+']], 'draft_revision' => 1], 200);
// Active devices keep their device type.
$savesLineBody = ['name' => 'Line meters', 'code' => $savesCode, 'fixtures' => [], 'source' => ['type' => 'platform', 'topics' => ['meters/+/live']], 'draft_revision' => 2];
$savesStep('update.other-type', $savesAsha, 'PUT', $savesLine, [...$savesLineBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad005'], 422);
$savesStep('update.drops-readings', $savesAsha, 'PUT', $savesLine, [...$savesLineBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad006'], 422);
$savesStep('update.pending', $savesAsha, 'PUT', $savesPending, [...$savesLineBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'draft_revision' => 1], 409);
$savesStep('update.elsewhere', $savesAsha, 'PUT', $savesHarbour, [...$savesLineBody, 'artifact_uuid' => '00000000-0000-4000-8000-0000000ad002', 'draft_revision' => 1], 404);
$savesStep('viewer.update', $savesVik, 'PUT', $savesRoof, [...$savesRoofChange, 'draft_revision' => 2], 403);
// A revision's id is made when it is saved.
foreach (['store', 'store.again', 'store.webhook', 'store.poll', 'store.vendor', 'update', 'update.same', 'update.deployed', 'update.retyped'] as $savesMade) {
    $examples['adapter-saves.'.$savesMade]['generated'] = ['data.revision.uuid', 'data.revisions.0.uuid'];
}

$examples['adapter-saves.update.retyped']['moments'] = ['data.health.last_delivery_at'];

// Deleted, unless something uses it or a deployment is busy; the runtime lets go first.
$savesStep('destroy.used', $savesAsha, 'DELETE', $savesLine, null, 409);
$savesStep('destroy.pending', $savesAsha, 'DELETE', $savesPending, null, 409);
$savesStep('destroy.down', $savesAsha, 'DELETE', $savesPoll, null, 503, [['refuse' => true]]);
$savesStep('destroy', $savesAsha, 'DELETE', $savesPoll, null, 204, [['status' => 200, 'body' => '{"removed": true}']]);
$savesStep('destroy.webhook', $savesAsha, 'DELETE', $savesHook, null, 204, [['status' => 200, 'body' => '{"removed": true}']]);
$savesStep('destroy.draft', $savesAsha, 'DELETE', $savesRoof, null, 204);
$savesStep('destroy.elsewhere', $savesAsha, 'DELETE', $savesHarbour, null, 404);
$savesStep('viewer.destroy', $savesVik, 'DELETE', $savesLine, null, 403);
$savesStep('destroy.gone', $savesAsha, 'DELETE', $savesRoof, null, 404);

$savesEffects = <<<'SQL'
    select json_build_object(
        'sources', (select json_agg(json_build_object('uuid', a.uuid, 'name', a.name, 'status', a.status, 'draft', a.draft_revision, 'code', a.code,
            'fixtures', a.fixtures::text, 'source', a.source::text, 'ingest', a.ingest_id is not null, 'artifact', p.uuid, 'by', a.created_by is not null,
            'secrets', a.secrets is not null, 'connection', a.adapter_connection_id,
            'revisions', (select json_agg(json_build_object('revision', r.revision, 'hash', r.content_hash, 'definition', r.definition::text,
                'tested', r.tested_at is not null, 'result', r.test_result, 'snapshot', r.secret_snapshot is not null, 'by', r.created_by is not null,
                'touched', r.updated_at > '2026-03-01') order by r.revision)
                from public.device_adapter_revisions r where r.device_adapter_id = a.id)) order by a.uuid)
            from public.device_adapters a join public.device_profile_artifacts p on p.id = a.device_profile_artifact_id
            where a.organization_id = (select organization_id from public.device_adapters where id = 970041)),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'subject', subject_uuid, 'properties', properties) order by id)
            from public.activity_log where event in ('device.adapter.draft.saved', 'device.adapter.deleted'))
    ) as effects
    SQL;
$examples['adapter-saves.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $savesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($savesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// The webhook receivers told of saved webhook sources later (each build's worker reads its own queue).
$examples['adapter-saves.syncs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('queue', 'device-adapters')->count()]];
$examples['adapter-saves.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $savesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
putenv('IOT_WEBHOOK_PUBLIC_URL');
unset($_ENV['IOT_WEBHOOK_PUBLIC_URL'], $_SERVER['IOT_WEBHOOK_PUBLIC_URL']);
$adaptersOn('false');
$app = $boot();
DB::table('jobs')->where('queue', 'device-adapters')->delete();
DB::table('activity_log')->whereIn('event', ['device.adapter.draft.saved', 'device.adapter.deleted'])->delete();
DB::table('device_adapters')->where('uuid', 'like', '00000000-0000-4000-8000-0000000af%')->delete();
DB::table('device_adapter_revisions')->whereBetween('device_adapter_id', [970000, 979999])->delete();
DB::unprepared($adapterReadsCleanup);
