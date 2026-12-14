<?php

declare(strict_types=1);

/*
 * A data source's sources activated (spec 041, Part 16c): AdapterController::activate,
 * activateMany and activation, and the ActivateSources job the device-adapters worker
 * ran for the batch, with the device runtime faked as it answered the configurations'
 * checks. Run by record-examples.php after adapter-reads.php, in its scope: the fixtures
 * of adapter-reads.php (`adapter-reads.setup`) are put back first with the devices and
 * sources in `adapter-sources-activate.setup`, and taken away again at the end. The
 * requests, SQL steps and the job are listed in `adapter-sources-activate.order`;
 * `adapter-sources-activate.effects` is what they changed.
 */

use App\Domain\DeviceAdapters\Jobs\ActivateSources;
use Illuminate\Http\Client\Factory as ActivateFactory;
use Illuminate\Http\Client\Request as ActivateRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');
$app = $boot();
$activateMade = [
    'devices' => (int) DB::table('devices')->max('id'),
    'installations' => (int) DB::table('device_installations')->max('id'),
    'outbox' => (int) DB::table('device_outbox')->max('id'),
    'jobs' => (int) DB::table('jobs')->max('id'),
    'activity' => (int) DB::table('activity_log')->max('id'),
    'operations' => (int) DB::table('device_adapter_operations')->max('id'),
];

// Two devices of Acme's: one inactive to collect into, one configured already. Line
// meters' sources M-5 to M-7, each with a birth: M-5's names no reading of the device
// type, M-6's and M-7's name the flow.
$activateSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        gateway bigint := (select id from public.sparkplug_gateways where organization_id = acme and edge_node_id = 'line-1');
    begin
        insert into public.devices (id, uuid, organization_id, name, code, created_by, updated_by, created_at, updated_at) values
            (970301, '00000000-0000-4000-8000-0000000b1001', acme, 'Spare meter', 'spare-meter', asha, asha, '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.devices (id, uuid, organization_id, name, code, applied_configuration_uuid, created_by, updated_by, created_at, updated_at) values
            (970302, '00000000-0000-4000-8000-0000000b1002', acme, 'Busy meter', 'busy-meter', '00000000-0000-4000-8000-0000000b10ff', asha, asha, '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (970311, '00000000-0000-4000-8000-0000000b1011', acme, 970041, 'M-5', 'src-m5', '{}', '2026-02-01 10:05:00', 'discovered', '2026-02-01 10:05:00', '2026-02-01 10:05:00'),
            (970312, '00000000-0000-4000-8000-0000000b1012', acme, 970041, 'M-6', 'src-m6', '{}', '2026-02-01 10:05:00', 'discovered', '2026-02-01 10:05:00', '2026-02-01 10:05:00'),
            (970313, '00000000-0000-4000-8000-0000000b1013', acme, 970041, 'M-7', 'src-m7', '{}', '2026-02-01 10:05:00', 'discovered', '2026-02-01 10:05:00', '2026-02-01 10:05:00');
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, last_seen_at, created_at, updated_at) values
            (970321, '00000000-0000-4000-8000-0000000b1021', acme, gateway, 'src-m5', 'pending', 'online', 2,
                '[{"name": "noise", "value": 3, "datatype": "Double", "timestamp": "2026-02-01T10:00:00.000Z"}]', '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970322, '00000000-0000-4000-8000-0000000b1022', acme, gateway, 'src-m6', 'pending', 'online', 3,
                '[{"name": "flow", "value": 6, "datatype": "Double", "timestamp": "2026-02-01T10:00:00.000Z"}]', '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (970323, '00000000-0000-4000-8000-0000000b1023', acme, gateway, 'src-m7', 'pending', 'online', 1,
                '[{"name": "flow", "value": 7, "datatype": "Double", "timestamp": "2026-02-01T10:00:00.000Z"}, {"name": "noise", "value": 1, "datatype": "Double", "timestamp": "2026-02-01T10:00:00.000Z"}]',
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00');
    end
    $$
    SQL;
DB::unprepared($activateSetup);
$examples['adapter-sources-activate.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $activateSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$activateOrder = [];
$activateValid = ['status' => 200, 'body' => json_encode(['valid' => true, 'diagnostics' => []])];
$activateLine = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/00000000-0000-4000-8000-0000000ad020';
$activateHook = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/00000000-0000-4000-8000-0000000ad030';
$activateSource = static fn (string $candidate): string => $activateLine.'/candidates/'.$candidate.'/activate';
// What PHP made while answering: a new device, a batch, the runtime asked of either.
$activateMarks = static function (string $name) use (&$examples): void {
    $body = $examples[$name]['response']['body'] ?? null;
    $data = is_object($body) ? ($body->data ?? null) : null;
    $generated = [];
    $patterned = [];
    if (is_object($data) && is_string($data->uuid ?? null)) {
        $generated[] = 'data.uuid';
    }
    if (is_object($data) && is_string($data->installation_uuid ?? null) && ! str_starts_with($data->installation_uuid, '00000000')) {
        $generated[] = 'data.installation_uuid';
    }
    $device = is_object($data) ? ($data->device ?? null) : null;
    if (is_object($device) && str_starts_with((string) $device->code, 'device-')) {
        $generated[] = 'data.device.uuid';
        $patterned['data.device.code'] = '^device-[0-9a-f-]{36}$';
    }
    // A device configured here: its configuration and the operation that asked for it.
    if (is_object($device) && is_object($device->operation ?? null) && $device->operation->status === 'pending') {
        $generated = [...$generated, 'data.device.desired_configuration_uuid', 'data.device.operation.uuid', 'data.device.operation.configuration_uuid'];
        // The birth adapter-reads.php stores is dated by the clock.
        $examples[$name]['moments'] = ['data.device.operation.created_at',
            ...array_map(static fn (int $i): string => "data.device.candidate.metrics.{$i}.timestamp", array_keys($device->candidate->metrics ?? []))];
    }
    foreach ((is_object($data) ? ($data->results ?? []) : []) as $i => $result) {
        if (is_object($result->device ?? null) && ! str_starts_with((string) $result->device->uuid, '00000000')) {
            $generated[] = "data.results.{$i}.device.uuid";
        }
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    if ($patterned !== []) {
        $examples[$name]['patterned'] = $patterned;
    }
    // The configuration checked names the installation made here, and a device made here;
    // a birth adapter-reads.php stores is dated by the clock.
    $marked = static function (array $request): array {
        $generated = ['definition.adapter.installation_uuid'];
        if (! str_starts_with((string) ($request['body']->definition->device_uuid ?? ''), '00000000')) {
            $generated[] = 'definition.device_uuid';
        }

        return [...$request, 'generated' => $generated, 'moments' => array_map(static fn (int $i): string => "metrics.{$i}.timestamp", array_keys($request['body']->metrics ?? []))];
    };
    if (isset($examples[$name]['runtime'])) {
        $examples[$name]['runtime']['request'] = $marked($examples[$name]['runtime']['request']);
    }
    foreach ($examples[$name]['runtimes'] ?? [] as $i => $exchange) {
        $examples[$name]['runtimes'][$i]['request'] = $marked($exchange['request']);
    }
};
$activateStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status)
    use (&$activateOrder, $expect, $activateMarks, $activateValid): void {
    $who->runtime = $activateValid;
    $expect($who->send('adapter-sources-activate.'.$name, $method, $path, $body), $status, 'adapter-sources-activate.'.$name);
    $activateMarks('adapter-sources-activate.'.$name);
    $activateOrder[] = 'adapter-sources-activate.'.$name;
};
$activateSql = static function (string $name, string $sql) use (&$examples, &$activateOrder): void {
    DB::unprepared($sql);
    $examples['adapter-sources-activate.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $activateOrder[] = 'adapter-sources-activate.'.$name;
};

$activateAsha = $browser();
$activateAsha->signIn('adapter-sources-activate.login.admin', $admin->email);
$activateVik = $browser();
$activateVik->signIn('adapter-sources-activate.login.viewer', $viewer->email);

// One source: refused for its fields, a viewer, a source of another data source, one
// with no birth, one in use in Beacon Labs, one installed on another device than named,
// a device not found, a device configured already, a source whose birth named no
// reading of the device type.
$activateStep('one.invalid', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'), ['device_uuid' => 'nope', 'keep_last_readings' => 'maybe'], 422);
$activateStep('viewer.one', $activateVik, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'), ['name' => 'Meter 2'], 403);
$activateStep('one.elsewhere', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad0c3'), ['name' => 'VAV 1'], 404);
$activateStep('one.no-birth', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad0c1'), ['name' => 'Meter 3'], 422);
$activateStep('one.beacon', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad0c2'), ['name' => 'Meter 4'], 409);
$activateStep('one.other-device', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad025'),
    ['name' => 'Meter 1', 'device_uuid' => '00000000-0000-4000-8000-0000000b1001'], 409);
$activateStep('one.installed', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad025'), ['name' => 'Meter 1'], 202);
$activateStep('one.no-device', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'),
    ['name' => 'Meter 2', 'device_uuid' => '00000000-0000-4000-8000-0000000b10fe'], 404);
$activateStep('one.busy-device', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'),
    ['name' => 'Meter 2', 'device_uuid' => '00000000-0000-4000-8000-0000000b1002'], 422);
$activateStep('one.no-readings', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000b1011'), ['name' => 'Meter 5'], 422);
// M-2 collected into the spare meter, keeping its last readings: configured, and the
// data source redeployed; while that runs, another source waits.
$activateStep('one', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'),
    ['name' => 'Meter 2', 'device_uuid' => '00000000-0000-4000-8000-0000000b1001', 'keep_last_readings' => true], 202);
$activateStep('one.again', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000ad026'), ['name' => 'Meter 2'], 202);
$activateStep('one.deploying', $activateAsha, 'POST', $activateSource('00000000-0000-4000-8000-0000000b1012'), ['name' => 'Meter 6'], 422);
$activateSql('deployed', "update public.device_adapters set status = 'running' where id = 970041;"
    ." update public.device_adapter_operations set status = 'applied' where device_adapter_id = 970041 and status = 'queued';");

// Many: refused for their fields, a viewer, a data source not deployed; then a batch of
// a new source named by its source id, one named, one already active, one with no birth
// and one not of the data source, read back while queued, run, and read back done.
$activateStep('many.invalid', $activateAsha, 'POST', $activateLine.'/candidates/activate',
    ['sources' => [['candidate_uuid' => '00000000-0000-4000-8000-0000000b1012'], ['candidate_uuid' => '00000000-0000-4000-8000-0000000b1012', 'name' => str_repeat('x', 256)]]], 422);
$activateStep('viewer.many', $activateVik, 'POST', $activateLine.'/candidates/activate', ['sources' => [['candidate_uuid' => '00000000-0000-4000-8000-0000000b1012']]], 403);
$activateStep('many.not-deployed', $activateAsha, 'POST', $activateHook.'/candidates/activate', ['sources' => [['candidate_uuid' => '00000000-0000-4000-8000-0000000b1012']]], 422);
$activateBatch = ['sources' => [
    ['candidate_uuid' => '00000000-0000-4000-8000-0000000b1012'],
    ['candidate_uuid' => '00000000-0000-4000-8000-0000000b1013', 'name' => 'Pump 7'],
    ['candidate_uuid' => '00000000-0000-4000-8000-0000000ad025', 'name' => null],
    ['candidate_uuid' => '00000000-0000-4000-8000-0000000ad0c1'],
    ['candidate_uuid' => '00000000-0000-4000-8000-0000000b10fd'],
]];
$activateStep('many', $activateAsha, 'POST', $activateLine.'/candidates/activate', $activateBatch, 202);
$activateBatchUuid = $examples['adapter-sources-activate.many']['response']['body']->data->uuid;
$activateStep('activation.queued', $activateAsha, 'GET', $activateLine.'/candidates/activations/'.$activateBatchUuid, null, 200);
$activateStep('viewer.activation', $activateVik, 'GET', $activateLine.'/candidates/activations/'.$activateBatchUuid, null, 403);
$activateStep('activation.unknown', $activateAsha, 'GET', $activateLine.'/candidates/activations/00000000-0000-4000-8000-0000000b10fc', null, 404);
$activateStep('activation.elsewhere', $activateAsha, 'GET', $activateHook.'/candidates/activations/'.$activateBatchUuid, null, 404);

// The worker runs the batch: each new device's configuration checked by the runtime.
$activateJob = DB::table('jobs')->where('id', '>', $activateMade['jobs'])->where('payload', 'like', '%ActivateSources%')->orderByDesc('id')->first();
$activateJobRun = unserialize(json_decode($activateJob->payload, true)['data']['command']);
$asked = [];
$given = [];
$boot();
Http::swap(new ActivateFactory(app('events')));
Http::preventStrayRequests();
Http::fake(static function (ActivateRequest $request) use (&$asked, &$given, $activateValid) {
    $url = parse_url($request->url());
    parse_str($url['query'] ?? '', $query);
    $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
        'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
        'body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)];
    $given[] = $activateValid;

    return Http::response($activateValid['body'], 200, ['Content-Type' => 'application/json']);
});
app()->call([$activateJobRun, 'handle']);
$examples['adapter-sources-activate.job'] = ['request' => ['method' => 'JOB', 'path' => '', 'headers' => new stdClass,
    'body' => ['batch' => $activateJobRun->batch, 'sources' => $activateJobRun->sources]],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null], 'at' => now()->toIso8601String(),
    'runtimes' => array_map(static fn (array $one, array $answer): array => ['request' => $one, 'response' => $answer], $asked, $given)];
$activateMarks('adapter-sources-activate.job');
$activateOrder[] = 'adapter-sources-activate.job';
$activateStep('activation.done', $activateAsha, 'GET', $activateLine.'/candidates/activations/'.$activateBatchUuid, null, 200);

$activateEffects = <<<SQL
    select json_build_object(
        'devices', (select json_agg(json_build_object('name', d.name, 'code', d.code ~ '^device-[0-9a-f-]{36}$' or d.code = 'spare-meter', 'lifecycle', d.lifecycle,
            'deployment', d.deployment_status, 'draft_revision', d.draft_revision, 'draft', d.draft::jsonb, 'desired', d.desired_configuration_uuid is not null,
            'source', d.reserved_source_uuid, 'by', d.created_by is not null) order by d.name)
            from public.devices d where d.id > {$activateMade['devices']} or d.id in (970301, 970302)),
        'configurations', (select json_agg(json_build_object('device', d.name, 'revision', c.revision, 'artifact', c.device_profile_artifact_id,
            'source', c.definition::jsonb -> 'source', 'birth', c.definition::jsonb -> 'birth_revision') order by d.name, c.revision)
            from public.device_configurations c join public.devices d on d.id = c.device_id where d.id > {$activateMade['devices']} or d.id = 970301),
        'installations', (select json_agg(json_build_object('device', d.name, 'candidate', i.device_adapter_candidate_id, 'revision', i.adapter_revision_uuid,
            'serial', i.manufacturer_serial, 'keeps', i.keeps_last_readings, 'ended', i.ended_at is not null) order by i.id)
            from public.device_installations i join public.devices d on d.id = i.device_id where i.id not between 970000 and 979999),
        'candidates', (select json_agg(json_build_object('id', id, 'status', status) order by id) from public.device_adapter_candidates where device_adapter_id = 970041),
        'births', (select json_agg(json_build_object('id', id, 'status', status) order by id) from public.device_discovery_candidates where id between 970000 and 979999),
        'adapter', (select json_build_object('status', status, 'desired', desired_revision_uuid) from public.device_adapters where id = 970041),
        'operations', (select coalesce(json_agg(json_build_object('action', action, 'status', status, 'revision', revision_uuid) order by id), '[]')
            from public.device_adapter_operations where id not between 970000 and 979999),
        'outbox', (select coalesce(json_agg(type order by id), '[]') from public.device_outbox where id > {$activateMade['outbox']}),
        'activity', (select coalesce(json_agg(event order by id), '[]') from public.activity_log where id > {$activateMade['activity']})
    ) as effects
    SQL;
$examples['adapter-sources-activate.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $activateEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($activateEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-sources-activate.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('id', '>', $activateMade['jobs'])->where('queue', 'device-adapters')->count()]];
$examples['adapter-sources-activate.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $activateOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%adapter-activation%')->delete();
DB::table('jobs')->where('id', '>', $activateMade['jobs'])->delete();
DB::table('device_outbox')->where('id', '>', $activateMade['outbox'])->delete();
DB::table('activity_log')->where('id', '>', $activateMade['activity'])->delete();
DB::table('device_adapter_operations')->whereNotBetween('id', [970000, 979999])->where('device_adapter_id', 970041)->delete();
$activateDevices = DB::table('devices')->where('id', '>', $activateMade['devices'])->orWhereIn('id', [970301, 970302])->pluck('id')->all();
DB::table('devices')->whereIn('id', $activateDevices)->update(['applied_configuration_uuid' => null, 'desired_configuration_uuid' => null,
    'last_applied_configuration_uuid' => null, 'device_discovery_candidate_id' => null]);
DB::table('device_installations')->whereIn('device_id', $activateDevices)->whereNotBetween('id', [970000, 979999])->delete();
DB::table('device_configurations')->whereIn('device_id', $activateDevices)->delete();
foreach (['device_limit_places', 'device_operations', 'device_deployments'] as $activateTable) {
    if (DB::getSchemaBuilder()->hasTable($activateTable) && DB::getSchemaBuilder()->hasColumn($activateTable, 'device_id')) {
        DB::table($activateTable)->whereIn('device_id', $activateDevices)->delete();
    }
}
DB::table('devices')->whereIn('id', $activateDevices)->delete();
DB::unprepared('delete from public.device_discovery_candidates where id between 970321 and 970323; delete from public.device_adapter_candidates where id between 970311 and 970313;');
DB::unprepared($adapterReadsCleanup);
