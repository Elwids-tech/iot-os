<?php

declare(strict_types=1);

/*
 * A data source reached through the adapter manager (spec 041, Part 13e): a platform MQTT
 * source's device credentials made, downloaded as a connection kit, rotated and revoked;
 * Fetch now on a polling source; and the connection test. Run by record-examples.php
 * after adapter-secrets.php, in its scope: the fixtures of adapter-reads.php
 * (`adapter-reads.setup`) are put back first, and taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');

$sourcesOrder = [];
$sourcesPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/';
$sourcesLine = $sourcesPrefix.'00000000-0000-4000-8000-0000000ad020';
$sourcesHook = $sourcesPrefix.'00000000-0000-4000-8000-0000000ad030';
$sourcesApi = $sourcesPrefix.'00000000-0000-4000-8000-0000000ad040';
$sourcesServer = $sourcesPrefix.'00000000-0000-4000-8000-0000000ad050';
$credentialPath = static fn (string $uuid, string $action): string => $sourcesLine.'/credentials/00000000-0000-4000-8000-0000000'.$uuid.'/'.$action;
$managerAnswers = static fn (array|string $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES)];
$sourceStep = static function (string $name, object $who, string $path, ?array $body, int $status, ?array $manager = null) use (&$sourcesOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-sources.'.$name, 'POST', $path, $body), $status, 'adapter-sources.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $sourcesOrder[] = 'adapter-sources.'.$name;
};
$broker = static fn (string $host): array => $managerAnswers(['broker_url' => 'mqtts://'.$host.':41901', 'ca_certificate' => "-----BEGIN CERTIFICATE-----\nMIIBrecorded".$host."\n-----END CERTIFICATE-----\n", 'username_hint' => null]);
// A kit's password and archive are made anew each time; the archive is a zip.
$kitShapes = ['data.archive_base64' => '^UEsDB[A-Za-z0-9+/=]+$'];
$madeShapes = [...$kitShapes, 'data.password' => '^[A-Za-z0-9]{48}$', 'data.username' => '^device-[0-9a-f-]{36}$', 'data.filename' => '^device-connection-[0-9a-f-]{36}\.zip$'];

// Laravel's throttle counts a person's requests on every limited route under one key:
// credentials take ten a minute and the connection test six, so six are sent below.
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%adapter-fetch:%')->delete();
$sourcesAsha = $browser();
$sourcesAsha->signIn('adapter-sources.login.admin', $admin->email);
$sourcesVik = $browser();
$sourcesVik->signIn('adapter-sources.login.viewer', $viewer->email);
$sourcesGuest = $browser();
$sourcesGuest->send('adapter-sources.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

// Credentials: refused before anything is made.
$sourceStep('create.not-platform', $sourcesAsha, $sourcesHook.'/credentials', ['name' => 'Hook'], 422);
$sourceStep('viewer.create', $sourcesVik, $sourcesLine.'/credentials', ['name' => 'Viewer'], 403);
$sourceStep('guest.create', $sourcesGuest, $sourcesLine.'/credentials', ['name' => 'Guest'], 401);

// A credential made, the tenant given the broker's address and CA.
$sourceStep('create', $sourcesAsha, $sourcesLine.'/credentials', ['name' => 'Gateway D'], 200, [$broker('adapters.example.test')]);
$examples['adapter-sources.create']['generated'] = ['data.credential_uuid'];
$examples['adapter-sources.create']['patterned'] = $madeShapes;
$examples['adapter-sources.create']['runtime']['request']['patterned'] = ['username' => '^device-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'];

// A kit downloaded again, from a broker that moved; one revoked, one of another source,
// one nobody has, and the manager down.
$sourceStep('kit', $sourcesAsha, $credentialPath('ad028', 'kit'), null, 200, [$broker('mqtt.example.test')]);
$examples['adapter-sources.kit']['patterned'] = $kitShapes;
$sourceStep('kit.revoked', $sourcesAsha, $credentialPath('ad029', 'kit'), null, 404);
$sourceStep('kit.other-source', $sourcesAsha, $sourcesHook.'/credentials/00000000-0000-4000-8000-0000000ad028/kit', null, 404);
$sourceStep('kit.unknown', $sourcesAsha, $credentialPath('adfff', 'kit'), null, 404);
$sourceStep('kit.unavailable', $sourcesAsha, $credentialPath('ad028', 'kit'), null, 503, [$managerAnswers(['message' => 'down'], 503)]);
$sourceStep('viewer.kit', $sourcesVik, $credentialPath('ad028', 'kit'), null, 403);

// A new password, in a new kit.
$sourceStep('rotate', $sourcesAsha, $credentialPath('ad02a', 'rotate'), null, 200, [$broker('mqtt.example.test')]);
$examples['adapter-sources.rotate']['patterned'] = [...$kitShapes, 'data.password' => '^[A-Za-z0-9]{48}$'];
$examples['adapter-sources.rotate']['runtime']['request']['patterned'] = ['password' => '^[A-Za-z0-9]{48}$'];
$sourceStep('rotate.revoked', $sourcesAsha, $credentialPath('ad029', 'rotate'), null, 404);
$sourceStep('viewer.rotate', $sourcesVik, $credentialPath('ad02a', 'rotate'), null, 403);

// Revoked; revoked again; refused by the manager; the manager not reached.
$told = [$managerAnswers(['ok' => true])];
$sourceStep('revoke', $sourcesAsha, $credentialPath('ad028', 'revoke'), null, 200, $told);
$sourceStep('revoke.again', $sourcesAsha, $credentialPath('ad029', 'revoke'), null, 200, $told);
$sourceStep('revoke.rejected', $sourcesAsha, $credentialPath('ad02a', 'revoke'), null, 422, [$managerAnswers(['message' => 'no'], 422)]);
$sourceStep('revoke.refused', $sourcesAsha, $credentialPath('ad02a', 'revoke'), null, 503, [['refuse' => true]]);
$sourceStep('revoke.other-source', $sourcesAsha, $sourcesHook.'/credentials/00000000-0000-4000-8000-0000000ad02a/revoke', null, 404);
$sourceStep('viewer.revoke', $sourcesVik, $credentialPath('ad02a', 'revoke'), null, 403);

// Fetch now: refused for a draft not saved, a revision sent as text, a source that does
// not poll.
$sourceStep('fetch.invalid', $sourcesAsha, $sourcesApi.'/fetch-now', [], 422);
$sourceStep('fetch.stale', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => 2], 409);
$sourceStep('fetch.text-revision', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => '1'], 409);
$sourceStep('fetch.not-poll', $sourcesAsha, $sourcesLine.'/fetch-now', ['draft_revision' => 2], 422);
$sourceStep('viewer.fetch', $sourcesVik, $sourcesApi.'/fetch-now', ['draft_revision' => 1], 403);
// From the saved cursor; a source that answered with an error status; the manager down.
$sourceStep('fetch', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => 1], 200,
    [$managerAnswers(['status' => 200, 'duration_ms' => 84, 'headers' => ['content-type' => 'application/json'], 'excerpt' => '{"data": [{"flow": 1}], "next": "def"}',
        'truncated' => false, 'record_count' => 1, 'records' => [['flow' => 1]], 'next_cursor' => 'def', 'more' => false, 'error' => null])]);
$sourceStep('fetch.failed', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => 1], 200,
    [$managerAnswers(['status' => 500, 'duration_ms' => 12, 'headers' => [], 'excerpt' => 'Internal Server Error', 'truncated' => false, 'record_count' => 0, 'records' => [],
        'next_cursor' => null, 'more' => false, 'error' => null])]);
$sourceStep('fetch.unavailable', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => 1], 503, [$managerAnswers(['message' => 'down'], 503)]);
// With no cursor yet: an hour back, as ISO 8601.
$sourcesNoCursor = <<<'SQL'
    update public.device_adapters set poll_state = jsonb_set(poll_state::jsonb, '{cursor}', 'null')::json where id = 970043
    SQL;
DB::unprepared($sourcesNoCursor);
$examples['adapter-sources.no-cursor'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sourcesNoCursor, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$sourceStep('fetch.first', $sourcesAsha, $sourcesApi.'/fetch-now', ['draft_revision' => 1], 200,
    [$managerAnswers(['status' => 200, 'duration_ms' => 40, 'headers' => [], 'excerpt' => '{}', 'truncated' => false, 'record_count' => 0, 'records' => [],
        'next_cursor' => null, 'more' => false, 'error' => 'Missing records pointer /data'])]);
$examples['adapter-sources.fetch.first']['runtime']['request']['moments'] = ['cursor'];

// The connection test: a polling source and a webhook source are checked otherwise; a
// platform source's endpoint made ready; an OPC UA source reached.
$sourceStep('test.poll', $sourcesAsha, $sourcesApi.'/connection-test', null, 422);
$sourceStep('test.webhook', $sourcesAsha, $sourcesHook.'/connection-test', null, 422);
$sourceStep('test.platform', $sourcesAsha, $sourcesLine.'/connection-test', null, 200, [$broker('broker.example.test')]);
$sourceStep('test.opcua', $sourcesAsha, $sourcesServer.'/connection-test', null, 200, [$managerAnswers(['connected' => true, 'server' => 'Floor 3 BMS', 'endpoints' => []])]);
$sourceStep('viewer.test', $sourcesVik, $sourcesLine.'/connection-test', null, 403);

$sourcesEffects = <<<'SQL'
    select json_build_object(
        'credentials', (select json_agg(json_build_object('name', name, 'device', username like 'device-%', 'by', created_by is not null, 'revoked', revoked_at is not null,
            'password', length(password) > 100) order by name) from public.device_adapter_credentials where device_adapter_id = 970041),
        'tenant', (select json_build_object('broker', broker_url, 'ca', ca_certificate, 'status', status) from public.device_adapter_tenants where id = 970021),
        'fetched', (select health::jsonb #- '{last_fetch,at}' from public.device_adapters where id = 970043),
        'fetched_at', (select (health->'last_fetch'->>'at') ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\+00:00$' from public.device_adapters where id = 970043),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'organization', organization_id is not null,
            'credential', properties->>'credential_uuid' is not null) order by id)
            from public.activity_log where subject_uuid = '00000000-0000-4000-8000-0000000ad020' and event like 'device.adapter.credential.%')
    ) as effects
    SQL;
$examples['adapter-sources.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sourcesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($sourcesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-sources.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $sourcesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%adapter-fetch:%')->delete();
DB::table('activity_log')->where('subject_uuid', '00000000-0000-4000-8000-0000000ad020')->delete();
DB::unprepared($adapterReadsCleanup);
