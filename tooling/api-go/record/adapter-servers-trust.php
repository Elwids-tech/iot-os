<?php

declare(strict_types=1);

/*
 * A connection's server certificate accepted, its write sign-in given and taken away,
 * and its writing switch (spec 041, Part 16). Run by record-examples.php after
 * adapter-servers-point-maps.php, in its scope: the fixtures of adapter-reads.php
 * (`adapter-reads.setup`) are put back first, with three copies of "Floor 3 BMS"
 * (`server-trust.setup`), and taken away again at the end.
 *
 * Only changes that redeploy nothing are recorded: this build of the Go API does not
 * deploy OPC UA data sources yet, and refuses a change that would.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
// "Trust BMS" waits for its first certificate; "Stopped BMS" stopped for a renewed one,
// with a failed data source and one never deployed, neither redeployed; "Resting BMS"
// is paused, with a running data source the audit names but nothing redeploys.
$trustSetup = <<<'SQL'
    create temporary table server_trust_copy as select * from public.adapter_connections where id = 970031;
    update server_trust_copy set id = 970071, uuid = '00000000-0000-4000-8000-0000000ad071', name = 'Trust BMS', state = 'awaiting_trust', server_certificate = null,
        status = '{"state": "awaiting_trust", "write": {"allowed": false, "checked_at": "2026-02-01T10:00:00+00:00"}, "points_read": 0}';
    insert into public.adapter_connections select * from server_trust_copy;
    update server_trust_copy set id = 970072, uuid = '00000000-0000-4000-8000-0000000ad072', name = 'Stopped BMS', state = 'stopped',
        server_certificate = '{"fingerprint": "ab01", "subject": "CN=bms.example.test", "der": "MIIBrecorded"}', status = null;
    insert into public.adapter_connections select * from server_trust_copy;
    update server_trust_copy set id = 970073, uuid = '00000000-0000-4000-8000-0000000ad073', name = 'Resting BMS', state = 'paused';
    insert into public.adapter_connections select * from server_trust_copy;
    drop table server_trust_copy;

    create temporary table server_trust_sources as select * from public.device_adapters where id = 970044;
    update server_trust_sources set id = 970074, uuid = '00000000-0000-4000-8000-0000000ad074', name = 'Stopped failed', status = 'failed', adapter_connection_id = 970072;
    insert into public.device_adapters select * from server_trust_sources;
    update server_trust_sources set id = 970075, uuid = '00000000-0000-4000-8000-0000000ad075', name = 'Stopped draft', status = 'draft',
        applied_revision_uuid = null, desired_revision_uuid = null;
    insert into public.device_adapters select * from server_trust_sources;
    update server_trust_sources set id = 970076, uuid = '00000000-0000-4000-8000-0000000ad076', name = 'Resting server', status = 'running',
        applied_revision_uuid = '00000000-0000-4000-8000-0000000ad051', desired_revision_uuid = '00000000-0000-4000-8000-0000000ad051', adapter_connection_id = 970073;
    insert into public.device_adapters select * from server_trust_sources;
    drop table server_trust_sources;
    SQL;
DB::unprepared($trustSetup);
$examples['server-trust.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $trustSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');

$trustOrder = [];
$trustPrefix = '/api/v1/organizations/'.$acme->uuid.'/adapter-connections';
$trustNew = $trustPrefix.'/00000000-0000-4000-8000-0000000ad071';
$trustStopped = $trustPrefix.'/00000000-0000-4000-8000-0000000ad072';
$trustResting = $trustPrefix.'/00000000-0000-4000-8000-0000000ad073';
$trustHarbour = $trustPrefix.'/00000000-0000-4000-8000-0000000ad062';
$trustStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, array $moments = []) use (&$trustOrder, &$examples, $expect): void {
    $expect($who->send('server-trust.'.$name, $method, $path, $body), $status, 'server-trust.'.$name);
    if ($moments !== []) {
        $examples['server-trust.'.$name]['moments'] = $moments;
    }
    $trustOrder[] = 'server-trust.'.$name;
};

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$trustAsha = $browser();
$trustAsha->signIn('server-trust.login.admin', $admin->email);
$trustVik = $browser();
$trustVik->signIn('server-trust.login.viewer', $viewer->email);

// The server's certificate: refused by the rules, not the one waiting, another
// organization's, a viewer; then accepted as it waits, by any spelling of its fingerprint.
$trustStep('accept.invalid', $trustAsha, 'POST', $trustNew.'/server-certificate/accept', ['fingerprint' => str_repeat('a', 201)], 422);
$trustStep('accept.missing', $trustAsha, 'POST', $trustNew.'/server-certificate/accept', null, 422);
$trustStep('accept.other', $trustAsha, 'POST', $trustNew.'/server-certificate/accept', ['fingerprint' => 'ab01'], 409);
$trustStep('accept.elsewhere', $trustAsha, 'POST', $trustHarbour.'/server-certificate/accept', ['fingerprint' => 'cd02'], 404);
$trustStep('viewer.accept', $trustVik, 'POST', $trustNew.'/server-certificate/accept', ['fingerprint' => 'cd02'], 403);
$accepted = ['data.updated_at', 'data.server_certificate.accepted_at'];
$trustStep('accept', $trustAsha, 'POST', $trustNew.'/server-certificate/accept', ['fingerprint' => 'cd02'], 200, $accepted);
$trustStep('accept.again', $trustAsha, 'POST', $trustNew.'/server-certificate/accept', ['fingerprint' => 'cd02'], 409);
$trustStep('accept.renewed', $trustAsha, 'POST', $trustStopped.'/server-certificate/accept', ['fingerprint' => 'CD:02'], 200, $accepted);
$trustStep('accept.paused', $trustAsha, 'POST', $trustResting.'/server-certificate/accept', ['fingerprint' => 'cd:02'], 200, $accepted);

// The write sign-in: refused by the rules, anonymous, half a sign-in, a certificate
// without its key; then a name and password, kept when only the name is sent again.
$trustStep('sign-in.invalid', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'nobody', 'username' => ['x'], 'password' => str_repeat('p', 256)], 422);
$trustStep('sign-in.missing', $trustAsha, 'PUT', $trustNew.'/write-sign-in', [], 422);
$trustStep('sign-in.anonymous', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'anonymous'], 422);
$trustStep('sign-in.half', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'username', 'username' => 'writer'], 422);
$trustStep('sign-in.no-key', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'certificate', 'user_certificate' => 'pem'], 422);
$trustStep('sign-in.elsewhere', $trustAsha, 'PUT', $trustHarbour.'/write-sign-in', ['identity' => 'username', 'username' => 'w', 'password' => 'p'], 404);
$trustStep('viewer.sign-in', $trustVik, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'username', 'username' => 'w', 'password' => 'p'], 403);
$trustStep('writing.no-sign-in', $trustAsha, 'PUT', $trustNew.'/writing', ['enabled' => true], 422);
$trustStep('sign-in', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'username', 'username' => 'writer', 'password' => 'recorded-writer-password'], 200, $accepted);
$trustStep('sign-in.kept', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'username', 'username' => 'writer', 'password' => null], 200, $accepted);
$trustStep('sign-in.renamed', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'username', 'username' => 'writer-2'], 200, $accepted);
$trustStep('sign-in.certificate-half', $trustAsha, 'PUT', $trustNew.'/write-sign-in', ['identity' => 'certificate', 'user_private_key' => 'key'], 422);

// The writing switch: refused by the rules, a viewer; on, on again, off.
$trustStep('writing.invalid', $trustAsha, 'PUT', $trustNew.'/writing', ['enabled' => 'perhaps'], 422);
$trustStep('writing.missing', $trustAsha, 'PUT', $trustNew.'/writing', [], 422);
$trustStep('viewer.writing', $trustVik, 'PUT', $trustNew.'/writing', ['enabled' => true], 403);
$trustStep('writing.elsewhere', $trustAsha, 'PUT', $trustHarbour.'/writing', ['enabled' => true], 404);
$trustStep('writing.on', $trustAsha, 'PUT', $trustNew.'/writing', ['enabled' => true], 200, $accepted);
$trustStep('writing.on-again', $trustAsha, 'PUT', $trustNew.'/writing', ['enabled' => '1'], 200, $accepted);

// The write sign-in taken away, and writing with it; again, with nothing to take.
$trustStep('viewer.clear', $trustVik, 'DELETE', $trustNew.'/write-sign-in', null, 403);
$trustStep('clear.elsewhere', $trustAsha, 'DELETE', $trustHarbour.'/write-sign-in', null, 404);
$trustStep('clear', $trustAsha, 'DELETE', $trustNew.'/write-sign-in', null, 200, $accepted);
$trustStep('clear.again', $trustAsha, 'DELETE', $trustNew.'/write-sign-in', null, 200, $accepted);
$trustStep('writing.off', $trustAsha, 'PUT', $trustNew.'/writing', ['enabled' => false], 200, $accepted);

// A paused connection's sign-in and switch redeploy nothing.
$trustStep('sign-in.paused', $trustAsha, 'PUT', $trustResting.'/write-sign-in', ['identity' => 'username', 'username' => 'rester', 'password' => 'recorded-other-password'], 200, $accepted);
$trustStep('writing.paused', $trustAsha, 'PUT', $trustResting.'/writing', ['enabled' => true], 200, $accepted);

$trustEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('name', c.name, 'state', c.state, 'server', c.server_certificate::jsonb - 'accepted_at',
            'accepted', c.server_certificate->>'accepted_at' is not null, 'pending', c.pending_server_certificate, 'status', c.status,
            'write_identity', c.write_identity, 'write_secrets', c.write_secrets is not null, 'write_enabled', c.write_enabled,
            'updated_by', c.updated_by is not null) order by c.id)
            from public.adapter_connections c where c.id between 970071 and 970073),
        'sources', (select json_agg(json_build_object('uuid', a.uuid, 'status', a.status) order by a.id) from public.device_adapters a where a.id between 970074 and 970076),
        'operations', (select count(*) from public.device_adapter_operations where device_adapter_id between 970074 and 970076),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'subject', subject_uuid, 'properties', properties) order by id)
            from public.activity_log where event like 'device.adapter_connection.%')
    ) as effects
    SQL;
$examples['server-trust.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $trustEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($trustEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['server-trust.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $trustOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('activity_log')->where('event', 'like', 'device.adapter_connection.%')->delete();
DB::table('device_adapters')->whereBetween('id', [970074, 970076])->delete();
DB::unprepared($adapterReadsCleanup);
