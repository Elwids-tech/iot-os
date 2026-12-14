<?php

declare(strict_types=1);

/*
 * An OPC UA data source deployed (spec 041, Part 16e): AdapterController::deploy of one,
 * the DeployAdapter job that sends the connection as its revision saved it with the
 * certificate trusted since and the write sign-in, and carries the device it collects
 * to the revision's command points; then a connection's writing switch and server
 * certificate, which redeploy it. Run by record-examples.php after adapter-reads.php, in
 * its scope: the fixtures of adapter-reads.php (`adapter-reads.setup`) are put back
 * first with the changes in `adapter-servers-deploys.setup`, and taken away again at the
 * end. The requests, SQL steps and jobs are listed in `adapter-servers-deploys.order`;
 * `adapter-servers-deploys.effects` is what they changed.
 */

use App\Domain\DeviceAdapters\Jobs\DeployAdapter;
use Illuminate\Http\Client\Factory as ServersDeploysFactory;
use Illuminate\Http\Client\Request as ServersDeploysRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

$serversDeploysStart = Carbon\Carbon::parse('2026-03-14 09:00:00', 'UTC');
$serversDeploysClock = 0;
$serversDeploysTick = static function () use ($serversDeploysStart, &$serversDeploysClock): void {
    $serversDeploysClock += 61;
    Carbon\Carbon::setTestNow($serversDeploysStart->copy()->addSeconds($serversDeploysClock));
};
$serversDeploysEnvironment = [
    'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789',
    'DEVICE_MQTT_URL' => 'ssl://mqtt.example.test:8883', 'DEVICE_MQTT_CA_FILE' => dirname(__DIR__, 3).'/contracts/firmware/fixtures/settings/test-ca.crt',
    'IOT_BUILDING_WRITES_ENABLED' => 'true',
];
foreach ($serversDeploysEnvironment as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');
$app = $boot();
$serversDeploysWrites = (bool) DB::table('organizations')->where('slug', 'acme-manufacturing')->value('building_writes_enabled');
// The billing account's monthly device peak the carried device's activation counts.
$serversDeploysPeaks = DB::table('billing_device_peaks')->get()->map(static fn (object $row): array => (array) $row)->all();
$serversDeploysMade = [
    'connections' => (int) DB::table('sparkplug_connections')->max('id'),
    'gateways' => (int) DB::table('sparkplug_gateways')->max('id'),
    'outbox' => (int) DB::table('device_outbox')->max('id'),
    'jobs' => (int) DB::table('jobs')->max('id'),
    'activity' => (int) DB::table('activity_log')->max('id'),
];

// Floor 3 server runs a revision that saved its connection with an older certificate
// and marks the flow a command; the flow accepts one. Floor 3 BMS may write: Acme lets
// it, and it has a write sign-in with writing on. One device, VAV 2, is collected
// through the data source from its source L03/VAV-2, configured before the flow was a
// command.
$serversDeploysSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line bigint := (select id from public.sparkplug_gateways where organization_id = acme and edge_node_id = 'line-1');
    begin
        insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name, username, password, created_at, updated_at)
            select 970371, '00000000-0000-4000-8000-0000000b3071', acme, sparkplug_connection_id, 'adapter-00000000-0000-4000-8000-0000000ad050', 'Floor 3 server',
                'edge-00000000-0000-4000-8000-0000000b3072', ':edge', '2026-02-01 10:00:00', '2026-02-01 10:00:00' from public.sparkplug_gateways where id = line;
        update public.device_adapters set sparkplug_gateway_id = 970371 where id = 970044;
        update public.organizations set building_writes_enabled = true where id = acme;
        update public.device_profile_artifacts set definition = '{"parameters": [{"key": "flow", "uuid": "00000000-0000-4000-8000-0000000ad0a1", "kind": "measured",
            "unit": "L/min", "label": "Flow", "data_type": "number", "reports_state": true, "accepts_command": true}]}' where id = 970011;
        update public.adapter_connections set write_identity = 'username', write_secrets = ':writer', write_enabled = true where id = 970031;
        update public.device_adapter_revisions set secret_snapshot = ':snapshot', definition = '{"name": "Floor 3 server", "code": "", "fixtures": [],
            "artifact_uuid": "00000000-0000-4000-8000-0000000ad002", "profile_hash": "dddd",
            "source": {"type": "opcua", "connection_uuid": "00000000-0000-4000-8000-0000000ad060", "point_map": {"rhythm_seconds": 60,
                "readings": [{"key": "flow", "command": {"data_type": "Double"}}], "equipment": [{"source_id": "L03/VAV-2", "display_name": "VAV 2"}]}},
            "connection": {"uuid": "00000000-0000-4000-8000-0000000ad060", "endpoint_url": "opc.tcp://bms.example.test:4840", "security_policy": "Basic256Sha256",
                "security_mode": "SignAndEncrypt", "identity": "username", "server_fingerprint": "9f00"}}' where id = 970055;
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, last_seen_at, created_at, updated_at) values
            (970341, '00000000-0000-4000-8000-0000000b3041', acme, 970371, 'src-vav-2', 'pending', 'online', 4,
                '[{"name": "flow", "value": 6, "datatype": "Double", "timestamp": "2026-02-01T10:00:00.000Z"}]', '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.devices (id, uuid, organization_id, name, code, lifecycle, draft_revision, applied_configuration_uuid, device_discovery_candidate_id,
                reserved_source_uuid, created_by, updated_by, created_at, updated_at) values
            (970331, '00000000-0000-4000-8000-0000000b3031', acme, 'VAV 2', 'vav-2', 'active', 2, '00000000-0000-4000-8000-0000000b30c1', 970341,
                '00000000-0000-4000-8000-0000000b3041',
                asha, asha, '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_by, created_at) values
            (970332, '00000000-0000-4000-8000-0000000b30c1', 970331, 970011, 1, repeat('c', 64),
                '{"profile_artifact_uuid": "00000000-0000-4000-8000-0000000ad002", "mappings": [{"parameter_uuid": "00000000-0000-4000-8000-0000000ad0a1", "metric": "flow", "conversion_mode": "none"}]}',
                asha, '2026-02-01 10:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (970351, '00000000-0000-4000-8000-0000000b3051', acme, 970044, 'L03/VAV-2', 'src-vav-2', '{}', '2026-02-01 10:05:00', 'activated', '2026-02-01 10:05:00', '2026-02-01 10:05:00');
        insert into public.device_installations (id, uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at,
                created_by, created_at, updated_at) values
            (970361, '00000000-0000-4000-8000-0000000b3061', acme, 970331, 970351, '00000000-0000-4000-8000-0000000ad051', 'L03/VAV-2', '2026-02-01 10:05:00',
                asha, '2026-02-01 10:05:00', '2026-02-01 10:05:00');
    end
    $$
    SQL, [
    ':edge' => \Illuminate\Support\Facades\Crypt::encryptString('recordededgepassword0123456789abcdef0123456789ab'),
    ':writer' => $sealed(['username' => 'writer', 'password' => 'recorded-writer-password']),
    ':snapshot' => $sealed(['username' => 'reader', 'password' => 'recorded-reader-password', 'client_certificate' => 'recorded-client-pem']),
]);
DB::unprepared($serversDeploysSetup);
$examples['adapter-servers-deploys.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $serversDeploysSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$serversDeploysOrder = [];
$serversDeploysSource = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/00000000-0000-4000-8000-0000000ad050';
$serversDeploysConnection = '/api/v1/organizations/'.$acme->uuid.'/adapter-connections/00000000-0000-4000-8000-0000000ad060';
$serversDeploysStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, array $moments = []) use (&$serversDeploysOrder, &$examples, $expect, $serversDeploysTick): void {
    $serversDeploysTick();
    $expect($who->send('adapter-servers-deploys.'.$name, $method, $path, $body), $status, 'adapter-servers-deploys.'.$name);
    if ($moments !== []) {
        $examples['adapter-servers-deploys.'.$name]['moments'] = $moments;
    }
    $serversDeploysOrder[] = 'adapter-servers-deploys.'.$name;
};
$serversDeploysSql = static function (string $name, string $sql) use (&$serversDeploysOrder, &$examples): void {
    DB::unprepared($sql);
    $examples['adapter-servers-deploys.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $serversDeploysOrder[] = 'adapter-servers-deploys.'.$name;
};
// The deployment the worker ran for Floor 3 server's newest queued operation: what it
// asked broker-admin, the adapter manager and the device runtime, and what they answered.
$serversDeploysApplied = ['applied' => true, 'broker_url' => 'mqtts://adapters.example.test:41901', 'ca_certificate' => "-----BEGIN CERTIFICATE-----\nMIIBservers\n-----END CERTIFICATE-----\n"];
$serversDeploysJob = static function (string $name) use (&$serversDeploysOrder, &$examples, $serversDeploysTick, $serversDeploysApplied, $boot): void {
    $serversDeploysTick();
    $asked = [];
    $given = [];
    $boot();
    Http::swap(new ServersDeploysFactory(app('events')));
    Http::preventStrayRequests();
    Http::fake(static function (ServersDeploysRequest $request) use (&$asked, &$given, $serversDeploysApplied) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
            'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
            'body' => json_decode($request->body() === '' ? 'null' : $request->body(), false, 512, JSON_THROW_ON_ERROR)];
        $answer = ['status' => 200, 'body' => json_encode(match (true) {
            ($url['path'] ?? '') === '/deploy' => $serversDeploysApplied,
            default => ['ok' => true, 'valid' => true, 'diagnostics' => []],
        })];
        $given[] = $answer;

        return Http::response($answer['body'], $answer['status'], ['Content-Type' => 'application/json']);
    });
    $id = (int) DB::table('device_adapter_operations')->where('device_adapter_id', 970044)->where('status', 'queued')->max('id');
    if ($id === 0) {
        throw new RuntimeException("adapter-servers-deploys.{$name}: no deployment is queued");
    }
    (new DeployAdapter($id))->handle();
    $examples['adapter-servers-deploys.'.$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['adapter' => 970044], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null],
        'at' => now()->toIso8601String(),
        'runtimes' => array_map(static function (array $one, array $answer): array {
            $patterned = match (true) {
                $one['path'] === '/clients' => ['username' => '^(host|edge)-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'],
                $one['path'] === '/deploy' => ['upstream.username' => '^edge-[0-9a-f-]{36}$', 'upstream.password' => '^[A-Za-z0-9]{48}$'],
                default => [],
            };

            return ['request' => [...$one, ...($patterned === [] ? [] : ['patterned' => $patterned])], 'response' => $answer];
        }, $asked, $given)];
    $serversDeploysOrder[] = 'adapter-servers-deploys.'.$name;
};
$serversDeploysUpdated = ['data.updated_at', 'data.server_certificate.accepted_at'];

$serversDeploysTick();
$serversDeploysAsha = $browser();
$serversDeploysAsha->stamp = true;
$serversDeploysAsha->signIn('adapter-servers-deploys.login.admin', $admin->email);
$serversDeploysTick();
$serversDeploysVik = $browser();
$serversDeploysVik->stamp = true;
$serversDeploysVik->signIn('adapter-servers-deploys.login.viewer', $viewer->email);

// Refused while the connection is paused, and to a viewer; then deployed.
$serversDeploysSql('paused', 'update public.adapter_connections set state = \'paused\' where id = 970031');
$serversDeploysStep('deploy.paused', $serversDeploysAsha, 'POST', $serversDeploysSource.'/deploy', ['request_uuid' => 'b5c0ffee-0000-4000-8000-00000000e001', 'draft_revision' => 1], 409);
$serversDeploysSql('resumed', 'update public.adapter_connections set state = \'connected\' where id = 970031');
$serversDeploysStep('viewer.deploy', $serversDeploysVik, 'POST', $serversDeploysSource.'/deploy', ['request_uuid' => 'b5c0ffee-0000-4000-8000-00000000e001', 'draft_revision' => 1], 403);
$serversDeploysStep('deploy', $serversDeploysAsha, 'POST', $serversDeploysSource.'/deploy', ['request_uuid' => 'b5c0ffee-0000-4000-8000-00000000e001', 'draft_revision' => 1], 202);
// The worker: the connection with its trusted certificate and the write sign-in; VAV 2
// then commands the flow.
$serversDeploysJob('job.deploy');

// Writing turned off redeploys the data source; on again while that deployment is
// pending is followed up later; the renewed certificate accepted asks again and is
// refused for the pending deployment.
$serversDeploysStep('writing.off', $serversDeploysAsha, 'PUT', $serversDeploysConnection.'/writing', ['enabled' => false], 200, ['data.updated_at']);
$serversDeploysStep('writing.on', $serversDeploysAsha, 'PUT', $serversDeploysConnection.'/writing', ['enabled' => true], 200, ['data.updated_at']);
$serversDeploysStep('accept', $serversDeploysAsha, 'POST', $serversDeploysConnection.'/server-certificate/accept', ['fingerprint' => 'cd02'], 200, $serversDeploysUpdated);
// The redeployment: the renewed certificate and the write sign-in again; VAV 2 waits
// for its own deployment.
$serversDeploysJob('job.redeploy');

$serversDeploysEffects = <<<SQL
    select json_build_object(
        'adapter', (select json_build_object('status', status, 'diagnostic', diagnostic, 'applied', applied_revision_uuid, 'desired', desired_revision_uuid,
            'gateway', sparkplug_gateway_id is not null) from public.device_adapters where id = 970044),
        'operations', (select coalesce(json_agg(json_build_object('action', o.action, 'status', o.status, 'diagnostic', o.diagnostic, 'revision', o.revision_uuid,
            'by', u.email) order by o.id), '[]') from public.device_adapter_operations o join public.users u on u.id = o.created_by where o.device_adapter_id = 970044),
        'connection', (select json_build_object('state', state, 'server', server_certificate::jsonb - 'accepted_at', 'pending', pending_server_certificate,
            'write_identity', write_identity, 'write_enabled', write_enabled) from public.adapter_connections where id = 970031),
        'device', (select json_build_object('lifecycle', d.lifecycle, 'deployment', d.deployment_status, 'draft_revision', d.draft_revision, 'draft', d.draft::jsonb,
            'desired', d.desired_configuration_uuid is not null, 'applied', d.applied_configuration_uuid) from public.devices d where d.id = 970331),
        'configurations', (select json_agg(json_build_object('revision', c.revision, 'artifact', c.device_profile_artifact_id, 'mappings', c.definition::jsonb -> 'mappings',
            'source', c.definition::jsonb -> 'source', 'birth', c.definition::jsonb -> 'birth_revision') order by c.revision)
            from public.device_configurations c where c.device_id = 970331),
        'tenant', (select json_build_object('status', status, 'broker', broker_url, 'ca', ca_certificate) from public.device_adapter_tenants where id = 970021),
        'outbox', (select coalesce(json_agg(type order by id), '[]') from public.device_outbox where id > {$serversDeploysMade['outbox']}),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject', subject_uuid, 'properties', properties::jsonb - 'operation_uuid') order by id), '[]')
            from public.activity_log where id > {$serversDeploysMade['activity']} and (event like 'device.adapter%'))
    ) as effects
    SQL;
$examples['adapter-servers-deploys.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $serversDeploysEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($serversDeploysEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-servers-deploys.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('id', '>', $serversDeploysMade['jobs'])->where('queue', 'device-adapters')->count()]];
$examples['adapter-servers-deploys.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $serversDeploysOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the clock and the environment included.
Carbon\Carbon::setTestNow();
foreach (array_keys($serversDeploysEnvironment) as $variable) {
    putenv($variable);
    unset($_ENV[$variable], $_SERVER[$variable]);
}
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('jobs')->where('id', '>', $serversDeploysMade['jobs'])->delete();
DB::table('device_outbox')->where('id', '>', $serversDeploysMade['outbox'])->delete();
DB::table('activity_log')->where('id', '>', $serversDeploysMade['activity'])->delete();
DB::table('device_adapter_operations')->whereNotBetween('id', [970000, 979999])->where('device_adapter_id', 970044)->delete();
DB::table('devices')->where('id', 970331)->update(['applied_configuration_uuid' => null, 'desired_configuration_uuid' => null,
    'last_applied_configuration_uuid' => null, 'device_discovery_candidate_id' => null, 'reserved_source_uuid' => null]);
DB::table('device_installations')->where('device_id', 970331)->delete();
DB::table('device_configurations')->where('device_id', 970331)->delete();
foreach (['device_limit_places', 'device_operations', 'device_deployments'] as $serversDeploysTable) {
    if (DB::getSchemaBuilder()->hasTable($serversDeploysTable) && DB::getSchemaBuilder()->hasColumn($serversDeploysTable, 'device_id')) {
        DB::table($serversDeploysTable)->where('device_id', 970331)->delete();
    }
}
DB::table('devices')->where('id', 970331)->delete();
DB::unprepared('delete from public.device_discovery_candidates where id = 970341; delete from public.device_adapter_candidates where id = 970351;');
DB::table('organizations')->where('slug', 'acme-manufacturing')->update(['building_writes_enabled' => $serversDeploysWrites]);
DB::table('device_adapters')->whereBetween('id', [970000, 979999])->update(['sparkplug_gateway_id' => null]);
DB::unprepared($adapterReadsCleanup);
DB::table('sparkplug_gateways')->where('id', '>', $serversDeploysMade['gateways'])->delete();
DB::table('sparkplug_connections')->where('id', '>', $serversDeploysMade['connections'])->delete();
DB::table('billing_device_peaks')->delete();
DB::table('billing_device_peaks')->insert($serversDeploysPeaks);
