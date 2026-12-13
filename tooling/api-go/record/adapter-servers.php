<?php

declare(strict_types=1);

/*
 * OPC UA connections saved, deleted, paused, resumed, tried and browsed (spec 041, Part
 * 13f), with the adapter manager faked. Run by record-examples.php after
 * adapter-secrets.php, in its scope: the fixtures of adapter-reads.php
 * (`adapter-reads.setup`) are put back first, with a write sign-in on "Floor 3 BMS"
 * (`adapter-servers.setup`), and taken away again at the end.
 */

use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$serversSetup = strtr(<<<'SQL'
    update public.adapter_connections set write_identity = 'username', write_secrets = ':writer' where id = 970031
    SQL, [':writer' => Crypt::encryptString((string) json_encode(['username' => 'writer', 'password' => 'recorded-writer-password']))]);
DB::unprepared($serversSetup);
$examples['adapter-servers.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $serversSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');

$serversOrder = [];
$serversPrefix = '/api/v1/organizations/'.$acme->uuid.'/adapter-connections';
$serversFloor = $serversPrefix.'/00000000-0000-4000-8000-0000000ad060';
$serversAnnex = $serversPrefix.'/00000000-0000-4000-8000-0000000ad061';
$serversHarbour = $serversPrefix.'/00000000-0000-4000-8000-0000000ad062';
$serversAnswers = static fn (array $body, int $status = 200): array => ['status' => $status, 'body' => json_encode($body, JSON_UNESCAPED_SLASHES)];
$serversStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, ?array $manager = null) use (&$serversOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-servers.'.$name, $method, $path, $body), $status, 'adapter-servers.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $serversOrder[] = 'adapter-servers.'.$name;
};
$serversChangedAt = static function (string $name, array $places) use (&$examples): void {
    $examples['adapter-servers.'.$name]['moments'] = $places;
};

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$serversAsha = $browser();
$serversAsha->signIn('adapter-servers.login.admin', $admin->email);
$serversVik = $browser();
$serversVik->signIn('adapter-servers.login.viewer', $viewer->email);
$serversGuest = $browser();
$serversGuest->send('adapter-servers.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

// Saving: refused by the rules, a taken name, half "None", unconfirmed, a missing
// password, a certificate that is not PEM, and a server another connection reaches.
$serversRoof = ['name' => 'Roof BMS', 'endpoint_url' => 'opc.tcp://roof.example.test:4840', 'security_policy' => 'Basic256Sha256', 'security_mode' => 'SignAndEncrypt',
    'identity' => 'username', 'username' => 'roof', 'password' => 'recorded-roof-password'];
$serversStep('create.invalid', $serversAsha, 'POST', $serversPrefix, ['name' => '', 'endpoint_url' => 'http://user:pw@bms.example.test', 'security_policy' => 'Weird',
    'security_mode' => 'None', 'identity' => 'nobody', 'unencrypted_confirmed' => 'perhaps'], 422);
$serversStep('create.taken', $serversAsha, 'POST', $serversPrefix, [...$serversRoof, 'name' => 'Floor 3 BMS'], 422);
$serversStep('create.half-none', $serversAsha, 'POST', $serversPrefix, [...$serversRoof, 'security_policy' => 'None'], 422);
$serversStep('create.unconfirmed', $serversAsha, 'POST', $serversPrefix, [...$serversRoof, 'security_policy' => 'None', 'security_mode' => 'None'], 422);
$serversStep('create.no-password', $serversAsha, 'POST', $serversPrefix, [...$serversRoof, 'password' => null], 422);
// A key that is not PEM (a certificate that is not PEM is a PHP warning, a 500).
$serversStep('create.not-pem', $serversAsha, 'POST', $serversPrefix, [...$serversRoof, 'identity' => 'certificate', 'user_certificate' => $clientPem, 'user_private_key' => 'not a key'], 422);
$serversStep('create.duplicate', $serversAsha, 'POST', $serversPrefix, ['name' => 'Annex again', 'endpoint_url' => 'opc.tcp://annex.example.test:4840',
    'security_policy' => 'None', 'security_mode' => 'None', 'identity' => 'anonymous', 'unencrypted_confirmed' => true], 422);
$serversStep('viewer.create', $serversVik, 'POST', $serversPrefix, $serversRoof, 403);
$serversStep('guest.create', $serversGuest, 'POST', $serversPrefix, $serversRoof, 401);
// Saved: an encrypted one with a password, and an unencrypted one confirmed.
$serversStep('create', $serversAsha, 'POST', $serversPrefix, $serversRoof, 201);
$serversStep('create.unencrypted', $serversAsha, 'POST', $serversPrefix, ['name' => 'Yard PLC', 'endpoint_url' => 'opc.tcp://yard.example.test',
    'security_policy' => 'None', 'security_mode' => 'None', 'identity' => 'anonymous', 'unencrypted_confirmed' => true, 'password' => 'ignored'], 201);
foreach (['create', 'create.unencrypted'] as $serversMade) {
    $examples['adapter-servers.'.$serversMade]['generated'] = ['data.uuid'];
    $examples['adapter-servers.'.$serversMade]['patterned'] = ['data.client_certificate.fingerprint' => '^[0-9a-f]{64}$'];
    $serversChangedAt($serversMade, ['data.client_certificate.expires_at', 'data.created_at', 'data.updated_at']);
}
$examples['adapter-servers.create.unencrypted']['numbered'] = ['data.unencrypted_confirmed_by'];

// Tried while its data sources collect: a refused second session leaves it connected.
$serversStep('test.collecting', $serversAsha, 'POST', $serversFloor.'/test', null, 200,
    [$serversAnswers(['connected' => false, 'reason' => 'server_busy', 'message' => 'The server refused a second session.', 'fix' => 'Close a session on the server.'])]);
$examples['adapter-servers.test.collecting']['runtime']['request']['patterned'] = ['secrets.client_certificate' => '^-----BEGIN CERTIFICATE-----'];
// Connected, with what the write sign-in may do; then a server that does not answer.
$serversStep('test.connected', $serversAsha, 'POST', $serversFloor.'/test', null, 200,
    [$serversAnswers(['connected' => true, 'security' => ['policy' => 'Basic256Sha256', 'mode' => 'SignAndEncrypt'], 'limits' => ['max_nodes_per_read' => 100],
        'clock_difference_ms' => 12, 'write' => ['signed_in' => true, 'point' => null, 'writable' => false]])]);
$serversChangedAt('test.connected', ['data.connection.status.since', 'data.connection.status.checked_at', 'data.connection.status.write.checked_at', 'data.connection.updated_at']);
$serversStep('test.unreachable', $serversAsha, 'POST', $serversAnnex.'/test', null, 200,
    [$serversAnswers(['connected' => false, 'reason' => 'unreachable', 'message' => 'Nothing answered at opc.tcp://annex.example.test:4840.', 'fix' => 'Check the address.'])]);
$serversChangedAt('test.unreachable', ['data.connection.status.since', 'data.connection.status.checked_at', 'data.connection.status.problems.0.at', 'data.connection.updated_at']);
$serversStep('test.down', $serversAsha, 'POST', $serversAnnex.'/test', null, 503, [['refuse' => true]]);

// What the servers offer: a new certificate to review; a server that does not answer.
$serversStep('endpoints', $serversAsha, 'POST', $serversFloor.'/endpoints', null, 200,
    [$serversAnswers(['endpoints' => [
        ['policy' => 'Basic256Sha256', 'mode' => 'SignAndEncrypt', 'label' => 'Encrypted (Basic256Sha256)', 'strength' => 3, 'refused' => null,
            'server_certificate' => ['fingerprint' => 'ef03', 'subject' => 'CN=bms.example.test', 'valid_to' => '2031-01-01T00:00:00+00:00', 'der' => 'MIIBnewer']],
        ['policy' => 'None', 'mode' => 'None', 'label' => 'Not encrypted', 'strength' => 0, 'refused' => 'The platform does not connect unencrypted here.', 'server_certificate' => null],
    ]])]);
$serversChangedAt('endpoints', ['data.connection.updated_at', 'data.connection.status.since', 'data.connection.status.checked_at', 'data.connection.status.write.checked_at']);
$serversStep('endpoints.reason', $serversAsha, 'POST', $serversAnnex.'/endpoints', null, 422,
    [$serversAnswers(['reason' => 'unreachable', 'message' => 'Nothing answered.', 'fix' => 'Check the address.'])]);

// Browsing: the nodes under one, a node named the wrong way, values read, a search.
$serversStep('nodes', $serversAsha, 'GET', $serversFloor.'/nodes?parent='.rawurlencode('nsu=urn:example:bms;s=L03'), null, 200,
    [$serversAnswers(['items' => [['node_id' => 's=L03-VAV-1', 'namespace_uri' => 'urn:example:bms', 'name' => 'L03-VAV-1', 'display_name' => 'VAV 1', 'kind' => 'object', 'type' => null, 'has_children' => true]], 'cursor' => null])]);
$serversStep('nodes.top', $serversAsha, 'GET', $serversFloor.'/nodes', null, 200, [$serversAnswers(['items' => [], 'cursor' => 'more'])]);
$serversStep('nodes.bad-address', $serversAsha, 'GET', $serversFloor.'/nodes?parent=L03', null, 422);
$serversStep('read', $serversAsha, 'POST', $serversFloor.'/nodes/read', ['nodes' => ['nsu=urn:example:bms;s=L03-VAV-1.Flow', 'nsu=urn:example:bms;i=2258']], 200,
    [$serversAnswers(['points' => [['node_id' => 's=L03-VAV-1.Flow', 'namespace_uri' => 'urn:example:bms', 'value' => 12.5, 'data_type' => 'Double', 'unit' => 'L/s', 'status' => 'Good', 'quality' => 'good']]])]);
$serversStep('read.invalid', $serversAsha, 'POST', $serversFloor.'/nodes/read', ['nodes' => []], 422);
$serversStep('read.reason', $serversAsha, 'POST', $serversFloor.'/nodes/read', ['nodes' => ['nsu=urn:example:bms;s=X']], 422,
    [$serversAnswers(['reason' => 'timeout', 'message' => 'The server took too long.', 'fix' => null])]);
$serversStep('search', $serversAsha, 'POST', $serversFloor.'/nodes/search', ['text' => 'VAV', 'root' => null], 200,
    [$serversAnswers(['matches' => [['node_id' => 's=L03-VAV-1', 'namespace_uri' => 'urn:example:bms', 'name' => 'VAV 1', 'path' => ['L03']]], 'visited' => 40, 'truncated' => false])]);
$serversStep('search.invalid', $serversAsha, 'POST', $serversFloor.'/nodes/search', ['text' => ''], 422);
$serversStep('viewer.nodes', $serversVik, 'GET', $serversFloor.'/nodes', null, 403);

// Paused and resumed; a paused connection is neither tried nor browsed.
$serversStep('resume.not-paused', $serversAsha, 'POST', $serversAnnex.'/resume', null, 409);
$serversStep('pause', $serversAsha, 'POST', $serversAnnex.'/pause', null, 200);
$serversStep('pause.again', $serversAsha, 'POST', $serversAnnex.'/pause', null, 200);
$serversStep('test.paused', $serversAsha, 'POST', $serversAnnex.'/test', null, 409);
$serversStep('search.paused', $serversAsha, 'POST', $serversAnnex.'/nodes/search', ['text' => 'VAV'], 409);
$serversStep('resume', $serversAsha, 'POST', $serversAnnex.'/resume', null, 200);
foreach (['pause', 'pause.again', 'resume'] as $serversSwitched) {
    $serversChangedAt($serversSwitched, ['data.updated_at', 'data.status.since', 'data.status.checked_at', 'data.status.problems.0.at']);
}

// Changed: a new name; a new password (a draft again); another server; refused.
$serversStep('update.rename', $serversAsha, 'PUT', $serversFloor, ['name' => 'Floor 3 BMS (east)'], 200);
$serversStep('update.password', $serversAsha, 'PUT', $serversFloor, ['password' => 'recorded-new-password'], 200);
$serversStep('update.endpoint', $serversAsha, 'PUT', $serversAnnex, ['endpoint_url' => 'opc.tcp://annex2.example.test:4840', 'name' => 'Annex BMS'], 200);
$serversStep('update.unconfirmed', $serversAsha, 'PUT', $serversFloor, ['security_policy' => 'None', 'security_mode' => 'None'], 422);
$serversStep('update.taken', $serversAsha, 'PUT', $serversAnnex, ['name' => 'Floor 3 BMS (east)'], 422);
$serversStep('update.elsewhere', $serversAsha, 'PUT', $serversHarbour, ['name' => 'Mine'], 404);
$serversStep('viewer.update', $serversVik, 'PUT', $serversAnnex, ['name' => 'Viewer'], 403);
foreach (['update.rename', 'update.password'] as $serversChanged) {
    $serversChangedAt($serversChanged, ['data.updated_at', 'data.status.since', 'data.status.checked_at', 'data.status.write.checked_at']);
}
$serversChangedAt('update.endpoint', ['data.updated_at', 'data.status.since', 'data.status.checked_at', 'data.status.problems.0.at']);

// Deleted, unless a data source reads through it.
$serversStep('destroy.used', $serversAsha, 'DELETE', $serversFloor, null, 409);
$serversStep('destroy.elsewhere', $serversAsha, 'DELETE', $serversHarbour, null, 404);
$serversStep('viewer.destroy', $serversVik, 'DELETE', $serversAnnex, null, 403);
$serversStep('destroy', $serversAsha, 'DELETE', $serversAnnex, null, 204);

$serversEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('name', c.name, 'endpoint', c.endpoint_url, 'policy', c.security_policy, 'mode', c.security_mode,
            'identity', c.identity, 'state', c.state, 'confirmed', c.unencrypted_confirmed_by is not null, 'runs_at', c.runs_at, 'protocol', c.protocol,
            'server', c.server_certificate->>'fingerprint', 'pending', c.pending_server_certificate->>'fingerprint', 'reason', c.status->>'reason',
            'problems', json_array_length(coalesce(c.status->'problems', '[]'::json)), 'write', c.status->'write'->>'allowed',
            'certificate', c.client_certificate like '-----BEGIN CERTIFICATE-----%', 'expires', c.client_certificate_expires_at > now() + interval '1800 days',
            'by', c.created_by is not null, 'updated_by', c.updated_by is not null) order by c.name)
            from public.adapter_connections c where c.organization_id = (select organization_id from public.adapter_connections where id = 970031)),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'name', properties->>'name', 'identity', properties->>'identity',
            'before', properties->'before'->>'name', 'after', properties->'after'->>'state', 'settings', properties->>'endpoint_url') order by id)
            from public.activity_log where event like 'device.adapter_connection.%')
    ) as effects
    SQL;
$examples['adapter-servers.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $serversEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($serversEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-servers.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $serversOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('activity_log')->where('event', 'like', 'device.adapter_connection.%')->delete();
DB::table('adapter_connections')->whereIn('name', ['Roof BMS', 'Yard PLC'])->delete();
DB::unprepared($adapterReadsCleanup);
