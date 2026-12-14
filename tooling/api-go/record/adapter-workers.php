<?php

declare(strict_types=1);

/*
 * A data source deployed (spec 041, Part 13j): AdapterController::deploy and
 * PollingController::cursor and resume, each answered at a time of its own, and the
 * DeployAdapter job the device-adapters worker ran after them, with the adapter manager
 * and broker-admin faked as they answered. Run by record-examples.php after
 * adapter-tests.php, in its scope: the fixtures of adapter-reads.php
 * (`adapter-reads.setup`) are put back first with the changes in
 * `adapter-workers.setup`, and taken away again at the end. The requests and jobs are
 * listed in `adapter-workers.order`, and `adapter-workers.effects` is what they changed.
 */

use App\Domain\DeviceAdapters\Jobs\DeployAdapter;
use Illuminate\Http\Client\Factory as WorkersFactory;
use Illuminate\Http\Client\Request as WorkersRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

$workersStart = Carbon\Carbon::parse('2026-03-12 09:00:00', 'UTC');
$workersClock = 0;
$workersTick = static function () use ($workersStart, &$workersClock): void {
    $workersClock += 61;
    Carbon\Carbon::setTestNow($workersStart->copy()->addSeconds($workersClock));
};
$workersEnvironment = [
    'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789',
    'DEVICE_MQTT_URL' => 'ssl://mqtt.example.test:8883', 'DEVICE_MQTT_CA_FILE' => dirname(__DIR__, 3).'/contracts/firmware/fixtures/settings/test-ca.crt',
];
foreach ($workersEnvironment as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');
$app = $boot();
$workersMade = [
    'connections' => (int) DB::table('sparkplug_connections')->max('id'),
    'gateways' => (int) DB::table('sparkplug_gateways')->max('id'),
    'outbox' => (int) DB::table('device_outbox')->max('id'),
    'jobs' => (int) DB::table('jobs')->max('id'),
];

// The revisions each get a decoder and their device type; Vendor hook's draft passed
// its tests.
$workersSetup = <<<'SQL'
update public.device_adapter_revisions set definition = (definition::jsonb || '{"artifact_uuid": "00000000-0000-4000-8000-0000000ad002", "code": "function decode(input) { return input; }", "fixtures": []}'::jsonb)::json
    where id in (970051, 970052, 970053, 970054);
update public.device_adapter_revisions set test_result = '{"valid": true, "results": []}', tested_at = '2026-02-02 10:05:00' where id = 970053;
SQL;
DB::unprepared($workersSetup);
$examples['adapter-workers.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workersSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$workersOrder = [];
$workersPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/';
$workersLine = $workersPrefix.'00000000-0000-4000-8000-0000000ad020';
$workersHook = $workersPrefix.'00000000-0000-4000-8000-0000000ad030';
$workersApi = $workersPrefix.'00000000-0000-4000-8000-0000000ad040';
$workersRequest = static fn (string $n): string => 'b5c0ffee-0000-4000-8000-00000000d0'.$n;
$workersStep = static function (string $name, object $who, string $path, ?array $body, int $status) use (&$workersOrder, $expect, $workersTick): void {
    $workersTick();
    $expect($who->send('adapter-workers.'.$name, 'POST', $path, $body), $status, 'adapter-workers.'.$name);
    $workersOrder[] = 'adapter-workers.'.$name;
};
// A deployment the worker ran: what it asked broker-admin and the adapter manager, and
// what they answered.
$workersSecret = ['username' => '^(host|edge)-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'];
$workersJob = static function (string $name, string $operation, array $answers) use (&$workersOrder, &$examples, $workersTick, $workersSecret, $boot): void {
    $workersTick();
    $asked = [];
    $given = [];
    $queue = $answers;
    // A fresh application and client: Http::fake adds its stubs to those already there,
    // and the first answers.
    $boot();
    Http::swap(new WorkersFactory(app('events')));
    Http::preventStrayRequests();
    Http::fake(static function (WorkersRequest $request) use (&$asked, &$given, &$queue) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
            'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
            'body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)];
        $answer = count($queue) > 1 ? array_shift($queue) : ($queue[0] ?? ['status' => 500, 'body' => '{}']);
        $given[] = $answer;

        return Http::response($answer['body'] ?? '', $answer['status'] ?? 200, ['Content-Type' => 'application/json']);
    });
    $id = (int) DB::table('device_adapter_operations')->where('uuid', $operation)->value('id');
    (new DeployAdapter($id))->handle();
    $examples['adapter-workers.'.$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['operation' => $operation], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null],
        'at' => now()->toIso8601String(),
        'runtimes' => array_map(static function (array $one, array $answer) use ($workersSecret): array {
            $patterned = match (true) {
                $one['path'] === '/clients' => $workersSecret,
                $one['path'] === '/deploy' => ['upstream.username' => '^edge-[0-9a-f-]{36}$', 'upstream.password' => '^[A-Za-z0-9]{48}$'],
                default => [],
            };

            return ['request' => [...$one, ...($patterned === [] ? [] : ['patterned' => $patterned])],
                'response' => ['status' => $answer['status'] ?? 200, 'body' => $answer['body'] ?? '']];
        }, $asked, $given)];
    $workersOrder[] = 'adapter-workers.'.$name;
};
$workersOk = ['status' => 200, 'body' => '{"ok": true}'];
$workersApplied = ['status' => 200, 'body' => json_encode(['applied' => true, 'broker_url' => 'mqtts://adapters.example.test:41901', 'ca_certificate' => "-----BEGIN CERTIFICATE-----\nMIIBworkers\n-----END CERTIFICATE-----\n"])];

$workersTick();
$workersAsha = $browser();
$workersAsha->stamp = true;
$workersAsha->signIn('adapter-workers.login.admin', $admin->email);
$workersTick();
$workersVik = $browser();
$workersVik->stamp = true;
$workersVik->signIn('adapter-workers.login.viewer', $viewer->email);

// Refused: not a request, a viewer, a draft that moved on, an untested draft, a rollback
// with no revision.
$workersStep('deploy.invalid', $workersAsha, $workersLine.'/deploy', ['draft_revision' => 'two'], 422);
$workersStep('viewer.deploy', $workersVik, $workersLine.'/deploy', ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2], 403);
$workersStep('deploy.stale', $workersAsha, $workersLine.'/deploy', ['request_uuid' => $workersRequest('01'), 'draft_revision' => 1], 409);
$workersStep('deploy.untested', $workersAsha, $workersLine.'/deploy', ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2], 422);
$workersStep('deploy.rollback-none', $workersAsha, $workersLine.'/deploy', ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2, 'action' => 'rollback'], 422);
$workersStep('deploy.unknown-revision', $workersAsha, $workersLine.'/deploy',
    ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2, 'action' => 'rollback', 'revision_uuid' => '00000000-0000-4000-8000-0000000adfff'], 404);
// Line meters rolled back to its tested revision; the same request again; the request
// used for another action; another request while it runs.
$workersStep('deploy.rollback', $workersAsha, $workersLine.'/deploy',
    ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2, 'action' => 'rollback', 'revision_uuid' => '00000000-0000-4000-8000-0000000AD021'], 202);
$workersStep('deploy.again', $workersAsha, $workersLine.'/deploy',
    ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2, 'action' => 'rollback', 'revision_uuid' => '00000000-0000-4000-8000-0000000ad021'], 202);
$workersStep('deploy.reused', $workersAsha, $workersLine.'/deploy', ['request_uuid' => $workersRequest('01'), 'draft_revision' => 2, 'action' => 'pause'], 409);
$workersStep('deploy.pending', $workersAsha, $workersLine.'/deploy',
    ['request_uuid' => $workersRequest('02'), 'draft_revision' => 2, 'action' => 'rollback', 'revision_uuid' => '00000000-0000-4000-8000-0000000ad021'], 409);
// The worker: the organization's adapter connection and the source's Edge Node given
// broker access, then the revision deployed; the same job again does nothing.
$workersJob('job.rollback', $workersRequest('01'), [$workersOk, $workersOk, $workersApplied]);
$workersJob('job.rollback.again', $workersRequest('01'), []);
// Line meters publishes through a gateway people run, with no broker login of its
// own: the deployment stops before the runtime is asked, and the operation and the
// source are marked failed. Paused, likewise.
$workersStep('deploy.pause', $workersAsha, $workersLine.'/deploy', ['request_uuid' => $workersRequest('03'), 'draft_revision' => 2, 'action' => 'pause'], 202);
$workersJob('job.pause.refused', $workersRequest('03'), [$workersOk, ['status' => 200, 'body' => '{"applied": false}']]);

// A webhook source deployed: the receiver is told its route after.
$workersStep('deploy.webhook', $workersAsha, $workersHook.'/deploy', ['request_uuid' => $workersRequest('04'), 'draft_revision' => 1], 202);
$workersJob('job.webhook', $workersRequest('04'), [$workersOk, $workersOk, $workersApplied, $workersOk]);

// Polling: the first deployment starts an hour back unless told otherwise, at most 30
// days back.
$workersStep('deploy.poll.far', $workersAsha, $workersApi.'/deploy', ['request_uuid' => $workersRequest('05'), 'draft_revision' => 1, 'cursor_start_at' => '2026-02-01T00:00:00Z'], 422);
$workersStep('deploy.poll', $workersAsha, $workersApi.'/deploy', ['request_uuid' => $workersRequest('05'), 'draft_revision' => 1, 'cursor_start_at' => '2026-03-10T08:30:00+02:00'], 202);
$workersJob('job.poll', $workersRequest('05'), [$workersOk, $workersApplied]);
// The cursor moved back, refused first for another kind of source and too far back.
$workersStep('cursor.invalid', $workersAsha, $workersApi.'/cursor', ['start_at' => 'soon'], 422);
$workersStep('viewer.cursor', $workersVik, $workersApi.'/cursor', ['request_uuid' => $workersRequest('06'), 'start_at' => '2026-03-11T00:00:00Z'], 403);
$workersStep('cursor.not-poll', $workersAsha, $workersLine.'/cursor', ['request_uuid' => $workersRequest('06'), 'start_at' => '2026-03-11T00:00:00Z'], 422);
$workersStep('cursor.far', $workersAsha, $workersApi.'/cursor', ['request_uuid' => $workersRequest('06'), 'start_at' => '2026-01-01T00:00:00Z'], 422);
$workersStep('cursor', $workersAsha, $workersApi.'/cursor', ['request_uuid' => $workersRequest('06'), 'start_at' => '2026-03-11T00:00:00Z'], 202);
$workersStep('cursor.again', $workersAsha, $workersApi.'/cursor', ['request_uuid' => $workersRequest('06'), 'start_at' => '2026-03-11T06:00:00Z'], 202);
$workersStep('cursor.pending', $workersAsha, $workersApi.'/cursor', ['request_uuid' => $workersRequest('07'), 'start_at' => '2026-03-11T06:00:00Z'], 409);
$workersJob('job.cursor', $workersRequest('06'), [$workersOk, $workersApplied]);
// Resumed: refused while polling runs, then once the poller stopped.
$workersStep('resume.invalid', $workersAsha, $workersApi.'/resume', [], 422);
$workersStep('resume.running', $workersAsha, $workersApi.'/resume', ['request_uuid' => $workersRequest('08')], 422);
$workersSql = "update public.device_adapters set poll_state = jsonb_set(poll_state::jsonb, '{state}', '\"stopped\"')::json where id = 970043";
DB::unprepared($workersSql);
$examples['adapter-workers.stopped'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workersSql, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$workersOrder[] = 'adapter-workers.stopped';
$workersStep('viewer.resume', $workersVik, $workersApi.'/resume', ['request_uuid' => $workersRequest('08')], 403);
$workersStep('resume', $workersAsha, $workersApi.'/resume', ['request_uuid' => $workersRequest('08')], 202);
$workersStep('resume.again', $workersAsha, $workersApi.'/resume', ['request_uuid' => $workersRequest('08')], 202);

$workersEffects = <<<SQL
    select json_build_object(
        'adapters', (select json_agg(json_build_object('id', id, 'status', status, 'diagnostic', diagnostic, 'applied', applied_revision_uuid, 'desired', desired_revision_uuid,
            'gateway', sparkplug_gateway_id is not null, 'generation', cursor_generation, 'start', cursor_start, 'poll', poll_state::text) order by id)
            from public.device_adapters where id between 970000 and 979999),
        'operations', (select json_agg(json_build_object('uuid', o.uuid, 'adapter', o.device_adapter_id, 'revision', o.revision_uuid, 'action', o.action, 'status', o.status,
            'diagnostic', o.diagnostic, 'by', u.email) order by o.uuid) from public.device_adapter_operations o join public.users u on u.id = o.created_by
            where o.device_adapter_id between 970000 and 979999),
        'gateways', (select json_agg(json_build_object('name', g.name, 'edge', g.edge_node_id, 'user', g.username ~ '^edge-[0-9a-f-]{36}$', 'group', c.group_id, 'host', c.host_id,
            'connection', c.name, 'status', c.status, 'host_user', c.username ~ '^host-[0-9a-f-]{36}$') order by g.edge_node_id)
            from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where g.id > {$workersMade['gateways']}),
        'tenant', (select json_build_object('status', status, 'broker', broker_url, 'ca', ca_certificate, 'diagnostic', diagnostic) from public.device_adapter_tenants where id = 970021),
        'outbox', (select coalesce(json_agg(type order by id), '[]') from public.device_outbox where id > {$workersMade['outbox']}),
        'activity', (select json_agg(json_build_object('event', event, 'subject', subject_uuid, 'by', causer_id is not null, 'properties', properties::jsonb) order by id)
            from public.activity_log where event like 'device.adapter.%' and subject_uuid::text like '00000000-0000-4000-8000-0000000ad0%')
    ) as effects
    SQL;
$examples['adapter-workers.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workersEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($workersEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-workers.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('id', '>', $workersMade['jobs'])->where('queue', 'device-adapters')->count()]];
$examples['adapter-workers.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $workersOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the clock and the environment included.
Carbon\Carbon::setTestNow();
foreach (array_keys($workersEnvironment) as $variable) {
    putenv($variable);
    unset($_ENV[$variable], $_SERVER[$variable]);
}
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('jobs')->where('id', '>', $workersMade['jobs'])->delete();
DB::table('device_outbox')->where('id', '>', $workersMade['outbox'])->delete();
DB::table('activity_log')->where('event', 'like', 'device.adapter.%')->where('subject_uuid', 'like', '00000000-0000-4000-8000-0000000ad0%')->delete();
DB::table('device_adapters')->whereBetween('id', [970000, 979999])->update(['sparkplug_gateway_id' => null]);
DB::unprepared($adapterReadsCleanup);
DB::table('sparkplug_gateways')->where('id', '>', $workersMade['gateways'])->delete();
DB::table('sparkplug_connections')->where('id', '>', $workersMade['connections'])->delete();
