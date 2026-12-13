<?php

declare(strict_types=1);

/*
 * Bulk onboarding (spec 041, Part 13g-2): a gateway's discovered sources onboarded in one
 * run, the refusals on the way, the run read back and its failed sources retried. Run by
 * record-examples.php, in its scope, after onboarding.php.
 *
 * A run's job goes on the device queue, which is the database's here too; the worker
 * runs it as a step of its own, asking the faked runtime what PHP's asked. The billing
 * account's device
 * limit is full when the run starts, so the sources that fit are registered and held
 * there; the limit is lifted and the retry activates them, asking the faked runtime to
 * check each configuration. Each request is a minute after the one before, so the
 * throttles never answer 429. Everything is put back at the end, the people's throttle
 * counts included.
 */

use App\Domain\Devices\Jobs\OnboardDiscoveredSources;
use App\Domain\Devices\Services\BulkOnboarding;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

$bulkTables = ['devices', 'device_configurations', 'device_operations', 'device_outbox', 'device_onboardings', 'device_discovery_candidates', 'activity_log',
    'device_bulk_onboardings', 'device_bulk_onboarding_items', 'billing_device_peaks'];
DB::statement('create schema if not exists recorded_bulk');
foreach ($bulkTables as $table) {
    DB::statement("create table recorded_bulk.{$table} as table public.{$table}");
}

$bulkStart = Carbon\Carbon::parse('2026-03-16 09:00:00', 'UTC');
$bulkClock = 0;
$bulkTick = static function () use ($bulkStart, &$bulkClock): void {
    $bulkClock += 61;
    Carbon\Carbon::setTestNow($bulkStart->copy()->addSeconds($bulkClock));
};

$bulkSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line public.sparkplug_gateways := (select g from public.sparkplug_gateways g where g.edge_node_id = 'line-1' and g.organization_id = acme);
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
        definition jsonb := '{"profile": {"code": "bulk-meter", "name": "Bulk meter", "revision": 1}, "parameters": [
            {"uuid": "00000000-0000-4000-8000-0000000f4321", "key": "flow", "label": "Flow rate", "kind": "measurement", "data_type": "number", "reports_state": true, "accepts_command": false, "ingress_conversion": null},
            {"uuid": "00000000-0000-4000-8000-0000000f4322", "key": "valve", "label": "Valve", "kind": "state", "data_type": "boolean", "reports_state": true, "accepts_command": true},
            {"uuid": "00000000-0000-4000-8000-0000000f4323", "key": "comfort", "label": "Comfort", "kind": "derived", "data_type": "number", "reports_state": true},
            {"uuid": "00000000-0000-4000-8000-0000000f4324", "key": "serial", "label": "Serial", "kind": "attribute", "data_type": "string", "reports_state": false}]}';
    begin
        -- A profile with one published revision whose binding maps Flow to `flow_rate`, and an archived one.
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_by, created_at, updated_at) values
            (994301, '00000000-0000-4000-8000-0000000f4301', acme, 'bulk-meter', 'Bulk meter', 'published', 1, 1, asha, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (994302, '00000000-0000-4000-8000-0000000f4302', acme, 'bulk-old', 'Old bulk meter', 'archived', 1, 1, asha, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, compiled_by, created_at, updated_at) values
            (994311, '00000000-0000-4000-8000-0000000f4311', 994301, 1, repeat('8', 64), definition, 'active', '2026-03-01 10:00:00+00', asha, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (994312, '00000000-0000-4000-8000-0000000f4312', 994302, 1, repeat('9', 64), definition, 'active', '2026-03-01 10:00:00+00', asha, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, kind, data_type, reports_state, accepts_command, created_at, updated_at)
            select 994330 + n, (p->>'uuid')::uuid, 994301, p->>'key', p->>'label', p->>'kind', p->>'data_type', (p->>'reports_state')::boolean,
                coalesce((p->>'accepts_command')::boolean, false), '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'
              from jsonb_array_elements(definition->'parameters') with ordinality as e(p, n);
        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, created_at, updated_at) values
            (994341, '00000000-0000-4000-8000-0000000f4341', 994301, 'sparkplug', 'Meter floor', 'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.binding_parameter_mappings (uuid, transport_binding_id, profile_parameter_id, direction, transport_locator, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000f4345', 994341, 994331, 'ingress', '{"metric_name": "flow_rate"}', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at) values
            (994351, '00000000-0000-4000-8000-0000000f4351', acme, 'Bulk broker', 'bulk-group', 'bulk-host', 'bulk-host-user', 'unused', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (994352, '00000000-0000-4000-8000-0000000f4352', acme, 'Unready bulk broker', 'bulk-failed', 'bulk-failed-host', 'bulk-failed-user', 'unused', 'failed', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (994353, '00000000-0000-4000-8000-0000000f4353', harbour, 'Harbour bulk broker', 'harbour-bulk', 'harbour-bulk-host', 'harbour-bulk-user', 'unused', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.sparkplug_gateways select made.*
            from (values
                (994361, '00000000-0000-4000-8000-0000000f4361', acme, 994351, 'Bulk-GW.1', 'Bulk gateway'),
                (994362, '00000000-0000-4000-8000-0000000f4362', acme, 994352, 'bulk-gw-2', 'Unready bulk gateway'),
                (994363, '00000000-0000-4000-8000-0000000f4363', acme, 994351, 'bulk-gw-3', 'Adapter bulk gateway'),
                (994369, '00000000-0000-4000-8000-0000000f4369', harbour, 994353, 'harbour-bulk-gw', 'Harbour bulk gateway')
            ) as g (id, uuid, organization, connection, edge, name)
            cross join lateral jsonb_populate_record(line, jsonb_build_object('id', g.id, 'uuid', g.uuid, 'organization_id', g.organization,
                'sparkplug_connection_id', g.connection, 'edge_node_id', g.edge, 'name', g.name, 'username', g.edge || '-user', 'password', null,
                'firmware_selection', null, 'presence', 'online', 'last_seen_at', null, 'runtime_seen_at', null,
                'created_at', '2026-03-01 10:00:00+00', 'updated_at', '2026-03-01 10:00:00+00')) made;
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at, sparkplug_gateway_id)
            values (994391, '00000000-0000-4000-8000-0000000f4391', acme, 994311, 'Bulk decoder', 'export default () => ({})', '[]', '{"type": "platform"}', asha,
                '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', 994363);

        -- The gateway's sources: three that fit (by the binding's metric, by name, by label), one of
        -- the wrong type, one with no metrics, one ignored in Discovery, one another device holds.
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, session_id, birth_revision, metrics, last_seen_at, created_at, updated_at)
            select 994370 + n, ('00000000-0000-4000-8000-0000000f437' || n)::uuid, acme, 994361, s.id, s.status, 'online', 'bulk-session', s.birth, s.metrics::jsonb,
                '2026-03-15 08:00:00+00', '2026-03-15 08:00:00+00', '2026-03-15 08:00:00+00'
              from (values
                (1, 'meter-1', 'pending', 2, '[{"name": "flow_rate", "datatype": "Float"}, {"name": "valve", "datatype": "Boolean"}, {"name": "flow", "datatype": "Float"}]'),
                (2, 'meter-2', 'pending', 1, '[{"name": "Flow", "datatype": "Double"}, {"name": "VALVE", "datatype": "Boolean"}]'),
                (3, 'meter-10', 'pending', 1, '[{"name": "flow-rate", "datatype": "Int32"}, {"name": "Valve", "datatype": "Boolean"}]'),
                (4, 'bad-type', 'pending', 1, '[{"name": "flow_rate", "datatype": "String"}, {"name": "valve", "datatype": "Boolean"}]'),
                (5, 'missing', 'pending', 1, '[]'),
                (6, 'ignored', 'rejected', 1, '[{"name": "flow_rate", "datatype": "Float"}, {"name": "valve", "datatype": "Boolean"}]'),
                (7, 'taken', 'pending', 1, '[{"name": "flow_rate", "datatype": "Float"}, {"name": "valve", "datatype": "Boolean"}]')
              ) as s (n, id, status, birth, metrics);
        insert into public.devices select made.*
            from (values
                (994381, '00000000-0000-4000-8000-0000000f4381', acme, 'bulk-holder', 'Bulk holder', '00000000-0000-4000-8000-0000000f4377'::uuid),
                (994382, '00000000-0000-4000-8000-0000000f4382', acme, 'bulk-gw.1-meter-2', 'Code holder', null::uuid)
            ) as d (id, uuid, organization, code, name, reserved)
            cross join lateral jsonb_populate_record(pump, jsonb_build_object('id', d.id, 'uuid', d.uuid, 'organization_id', d.organization,
                'code', d.code, 'name', d.name, 'lifecycle', 'registered', 'device_discovery_candidate_id', null, 'reserved_source_uuid', d.reserved, 'limit_place_at', null,
                'applied_configuration_uuid', null, 'desired_configuration_uuid', null, 'last_applied_configuration_uuid', null)) made;

        -- Runs: one still running, one finished with nothing failed, and Harbour's.
        insert into public.device_bulk_onboardings (id, uuid, organization_id, sparkplug_gateway_id, device_profile_artifact_id, name_pattern, request_hash, status, created_by,
            started_at, finished_at, created_at, updated_at) values
            (994401, '00000000-0000-4000-8000-0000000f4401', acme, 994361, 994311, '{device_id}', repeat('1', 64), 'running', asha, '2026-03-15 09:00:00+00', null, '2026-03-15 09:00:00+00', '2026-03-15 09:00:00+00'),
            (994402, '00000000-0000-4000-8000-0000000f4402', acme, 994361, 994311, '{device_id} on {gateway}', repeat('2', 64), 'succeeded', asha, '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00', '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00'),
            (994409, '00000000-0000-4000-8000-0000000f4409', harbour, 994369, 994311, '{device_id}', repeat('3', 64), 'failed', asha, '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00', '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00');
        insert into public.device_bulk_onboarding_items (id, device_bulk_onboarding_id, source_device_id, discovery_candidate_id, device_id, status, reason, attempts, created_at, updated_at) values
            (994411, 994402, 'earlier', null, null, 'skipped', 'missing metric flow_rate', 0, '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00'),
            (994412, 994409, 'harbour-1', null, null, 'failed', 'Onboarding stopped before this source. Retry the failed sources.', 0, '2026-03-15 09:00:00+00', '2026-03-15 09:01:00+00');
    end
    $$;
    SQL;
DB::unprepared($bulkSetup);
$examples['bulk.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $bulkSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$bulkOrder = [];
// A step of SQL between requests, which the Go test runs at the same place.
$bulkSQL = static function (string $name, string $sql) use (&$examples, &$bulkOrder): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $bulkOrder[] = $name;
};
// One request; a run's items name the devices it made, which have UUIDs of their own in Go.
$bulkStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$examples, &$bulkOrder, $bulkTick, $expect): void {
    $bulkTick();
    $got = $who->send("bulk.{$name}", $method, $path, $body);
    if ($got !== $status) {
        fwrite(STDERR, json_encode($examples["bulk.{$name}"]['response']['body'], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
    }
    $expect($got, $status, "bulk.{$name}");
    $made = [];
    foreach ($examples["bulk.{$name}"]['response']['body']->data->items ?? [] as $i => $item) {
        if (($item->device_uuid ?? null) !== null && ! str_starts_with($item->device_uuid, '00000000-0000-4000-8000-0000000f4')) {
            $made[] = "data.items.{$i}.device_uuid";
        }
    }
    if ($made !== []) {
        $examples["bulk.{$name}"]['generated'] = $made;
    }
    foreach (isset($examples["bulk.{$name}"]['runtime']) ? ['runtime'] : array_keys($examples["bulk.{$name}"]['runtimes'] ?? []) as $one) {
        if ($one === 'runtime') {
            $examples["bulk.{$name}"]['runtime']['request']['generated'] = ['definition.device_uuid'];
        } else {
            $examples["bulk.{$name}"]['runtimes'][$one]['request']['generated'] = ['definition.device_uuid'];
        }
    }
    $bulkOrder[] = "bulk.{$name}";
};
// The run's queued job as the worker takes it, a minute later: what it asked the runtime,
// whose device UUIDs are of the devices it made.
$bulkJob = static function (string $name, string $run) use (&$examples, &$bulkOrder, $bulkTick): void {
    $bulkTick();
    $asked = [];
    // A fresh client: Http::fake adds its stubs to those already there, and the first answers.
    Http::swap(new HttpFactory(app('events')));
    Http::fake(function ($request) use (&$asked) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
            'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
            'body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR), 'generated' => ['definition.device_uuid']];

        return Http::response('{"valid":true}', 200, ['Content-Type' => 'application/json']);
    });
    // A request that asked the runtime nothing leaves it unconfigured; the worker has it.
    config(['devices.runtime_token' => env('DEVICE_RUNTIME_TOKEN')]);
    $queued = DB::table('jobs')->where('payload', 'like', '%OnboardDiscoveredSources%')->count();
    if ($queued !== 1) {
        throw new RuntimeException("{$name}: {$queued} bulk onboarding jobs were queued, not one");
    }
    DB::table('jobs')->where('payload', 'like', '%OnboardDiscoveredSources%')->delete();
    (new OnboardDiscoveredSources((int) DB::table('device_bulk_onboardings')->where('uuid', $run)->value('id')))->handle(app(BulkOnboarding::class));
    Http::swap(new HttpFactory(app('events')));
    $examples[$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['run' => $run], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null], 'at' => now()->toIso8601String(),
        ...($asked === [] ? [] : ['runtimes' => array_map(static fn (array $one): array => ['request' => $one,
            'response' => ['status' => 200, 'body' => '{"valid":true}']], $asked)])];
    $bulkOrder[] = $name;
};
$bulkPrefix = '/api/v1/organizations/'.$acme->uuid;
$bulkFixture = static fn (string $suffix): string => '00000000-0000-4000-8000-0000000f4'.$suffix;
$bulkRuns = static fn (string $gateway): string => $bulkPrefix.'/gateways/'.$bulkFixture($gateway).'/bulk-onboardings';
$bulkRun = static fn (string $run, string $what = ''): string => $bulkPrefix.'/bulk-onboardings/'.$run.$what;

$bulkAsha = $browser();
$bulkAsha->stamp = true;
$bulkTick();
$expect($bulkAsha->signIn('bulk.login.admin', $admin->email), 200, 'bulk.login.admin');
$bulkVik = $browser();
$bulkVik->stamp = true;
$bulkTick();
$expect($bulkVik->signIn('bulk.login.viewer', $viewer->email), 200, 'bulk.login.viewer');

$sources = ['taken', 'meter-10', 'missing', 'meter-2', 'ignored', 'bad-type', 'meter-1'];
$started = ['operation_uuid' => $bulkFixture('501'), 'artifact_uuid' => $bulkFixture('311'), 'name_pattern' => ' {gateway} · {device_id} #{n} ', 'source_device_ids' => $sources];
// What is refused before a run starts.
$bulkStep($bulkAsha, 'store.invalid.empty', 'POST', $bulkRuns('361'), [], 422);
$bulkStep($bulkAsha, 'store.invalid.shape', 'POST', $bulkRuns('361'), ['operation_uuid' => 'not-a-uuid', 'artifact_uuid' => 5, 'name_pattern' => 'Meter {n}',
    'source_device_ids' => ['meter-1', 'meter 2', '', 'meter-1', str_repeat('m', 129), 7]], 422);
$bulkStep($bulkAsha, 'store.invalid.placeholder', 'POST', $bulkRuns('361'), [...$started, 'name_pattern' => '{device_id} at {site}'], 422);
$bulkStep($bulkAsha, 'store.invalid.long-pattern', 'POST', $bulkRuns('361'), [...$started, 'name_pattern' => str_repeat('x', 121), 'source_device_ids' => 'meter-1'], 422);
$bulkStep($bulkAsha, 'store.invalid.too-many', 'POST', $bulkRuns('361'), [...$started, 'source_device_ids' => array_map(static fn (int $i): string => "s-{$i}", range(1, 501))], 422);
$bulkStep($bulkAsha, 'store.unknown-source', 'POST', $bulkRuns('361'), [...$started, 'source_device_ids' => ['meter-1', 'nowhere', 'meter-2', 'gone']], 422);
$bulkStep($bulkAsha, 'store.not-ready', 'POST', $bulkRuns('362'), $started, 422);
$bulkStep($bulkAsha, 'store.adapter', 'POST', $bulkRuns('363'), $started, 422);
$bulkStep($bulkAsha, 'store.archived-profile', 'POST', $bulkRuns('361'), [...$started, 'artifact_uuid' => $bulkFixture('312')], 422);
$bulkStep($bulkAsha, 'store.unknown-artifact', 'POST', $bulkRuns('361'), [...$started, 'artifact_uuid' => $bulkFixture('3ff')], 422);
$bulkStep($bulkAsha, 'store.elsewhere', 'POST', $bulkRuns('369'), $started, 404);
$bulkStep($bulkAsha, 'store.used-elsewhere', 'POST', $bulkRuns('361'), [...$started, 'operation_uuid' => $bulkFixture('409')], 404);
$bulkStep($bulkVik, 'viewer.store', 'POST', $bulkRuns('361'), $started, 403);

// The account's device limit is full: the sources that fit are registered and held
// when the run's job takes them.
$bulkSQL('bulk.limit.sql', "insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
    select o.billing_account_id, 'devices', (select count(*) from public.devices d join public.organizations x on x.id = d.organization_id
        where x.billing_account_id = o.billing_account_id and x.deleted_at is null and d.limit_place_at is not null), 'recorded bulk limit', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'
    from public.organizations o where o.slug = 'acme-manufacturing'");
$bulkStep($bulkAsha, 'store', 'POST', $bulkRuns('361'), $started, 202);
$bulkJob('bulk.job.store', $bulkFixture('501'));
$bulkStep($bulkAsha, 'store.again', 'POST', $bulkRuns('361'), [...$started, 'source_device_ids' => array_reverse($sources)], 202);
$bulkStep($bulkAsha, 'store.changed', 'POST', $bulkRuns('361'), [...$started, 'name_pattern' => '{device_id}'], 409);
$bulkStep($bulkAsha, 'show', 'GET', $bulkRun($bulkFixture('501')), null, 200);
$bulkStep($bulkAsha, 'show.cursor', 'GET', $bulkRun($bulkFixture('501'), '?cursor=eyJpZCI6MCwiX3BvaW50c1RvTmV4dEl0ZW1zIjp0cnVlfQ'), null, 200);
$bulkStep($bulkAsha, 'show.cursor.garbage', 'GET', $bulkRun($bulkFixture('501'), '?cursor=%%%'), null, 200);
$bulkStep($bulkAsha, 'show.cursor.long', 'GET', $bulkRun($bulkFixture('501'), '?cursor='.str_repeat('a', 513)), null, 422);
$bulkStep($bulkVik, 'viewer.show', 'GET', $bulkRun($bulkFixture('501')), null, 200);
$bulkStep($bulkAsha, 'show.earlier', 'GET', $bulkRun($bulkFixture('402')), null, 200);
$bulkStep($bulkAsha, 'show.elsewhere', 'GET', $bulkRun($bulkFixture('409')), null, 404);
$bulkStep($bulkAsha, 'show.unknown', 'GET', $bulkRun($bulkFixture('4ff')), null, 404);

// The limit lifted, the retry queues the held sources and the job activates them; the
// runtime checks each.
$bulkSQL('bulk.unlimit.sql', "delete from public.billing_allowance_overrides where kind = 'devices' and note = 'recorded bulk limit'");
$bulkStep($bulkAsha, 'retry', 'POST', $bulkRun($bulkFixture('501'), '/retry'), null, 202);
$bulkStep($bulkAsha, 'show.retrying', 'GET', $bulkRun($bulkFixture('501')), null, 200);
$bulkJob('bulk.job.retry', $bulkFixture('501'));
$bulkStep($bulkAsha, 'retry.nothing-failed', 'POST', $bulkRun($bulkFixture('501'), '/retry'), null, 409);
$bulkStep($bulkAsha, 'retry.running', 'POST', $bulkRun($bulkFixture('401'), '/retry'), null, 409);
$bulkStep($bulkAsha, 'retry.elsewhere', 'POST', $bulkRun($bulkFixture('409'), '/retry'), null, 404);
$bulkStep($bulkVik, 'viewer.retry', 'POST', $bulkRun($bulkFixture('402'), '/retry'), null, 403);
$bulkStep($bulkAsha, 'show.retried', 'GET', $bulkRun($bulkFixture('501')), null, 200);

$bulkEffects = <<<'SQL'
    select json_build_object(
        'runs', (select json_agg(json_build_object('uuid', r.uuid, 'status', r.status, 'name_pattern', r.name_pattern, 'request_hash', r.request_hash,
                'artifact', r.device_profile_artifact_id, 'gateway', r.sparkplug_gateway_id, 'created_by', r.created_by, 'started_at', r.started_at,
                'finished_at', r.finished_at, 'created_at', r.created_at, 'updated_at', r.updated_at) order by r.uuid)
            from public.device_bulk_onboardings r where r.uuid::text like '00000000-0000-4000-8000-0000000f4%'),
        'items', (select json_agg(json_build_object('run', r.uuid, 'source', i.source_device_id, 'candidate', i.discovery_candidate_id, 'status', i.status,
                'reason', i.reason, 'attempts', i.attempts, 'device', d.code, 'created_at', i.created_at, 'updated_at', i.updated_at) order by r.uuid, i.id)
            from public.device_bulk_onboarding_items i join public.device_bulk_onboardings r on r.id = i.device_bulk_onboarding_id
            left join public.devices d on d.id = i.device_id where r.uuid::text like '00000000-0000-4000-8000-0000000f4%'),
        'devices', (select json_agg(json_build_object('name', d.name, 'code', d.code, 'lifecycle', d.lifecycle, 'status', d.deployment_status,
                'revision', d.draft_revision, 'generation', d.deployment_generation, 'draft', d.draft, 'candidate', c.uuid, 'reserved', d.reserved_source_uuid,
                'desired', d.desired_configuration_uuid is not null, 'placed_in_limit', d.limit_place_at is not null, 'created_by', d.created_by,
                'updated_by', d.updated_by, 'created_at', d.created_at) order by d.code)
            from public.devices d join public.device_onboardings o on o.device_id = d.id left join public.device_discovery_candidates c on c.id = d.device_discovery_candidate_id
            where o.sparkplug_gateway_id = 994361),
        'setups', (select json_agg(json_build_object('device', d.code, 'mode', o.mode, 'source', o.source_device_id, 'artifact', o.device_profile_artifact_id,
                'request_hash', o.request_hash, 'provisioned_at', o.provisioned_at, 'created_at', o.created_at) order by d.code)
            from public.device_onboardings o join public.devices d on d.id = o.device_id where o.sparkplug_gateway_id = 994361),
        'configurations', (select json_agg(json_build_object('device', d.code, 'revision', c.revision, 'artifact', c.device_profile_artifact_id, 'by', c.created_by,
                'definition', (c.definition - 'configuration_uuid') - 'device_uuid', 'names_itself', c.definition->>'configuration_uuid' = c.uuid::text,
                'names_device', c.definition->>'device_uuid' = d.uuid::text, 'created_at', c.created_at) order by d.code)
            from public.device_configurations c join public.devices d on d.id = c.device_id join public.device_onboardings o on o.device_id = d.id
            where o.sparkplug_gateway_id = 994361),
        'operations', (select json_agg(json_build_object('device', d.code, 'kind', op.kind, 'target', op.target_state, 'generation', op.generation,
                'status', op.status, 'by', op.actor_id) order by d.code, op.id)
            from public.device_operations op join public.devices d on d.id = op.device_id join public.device_onboardings o on o.device_id = d.id
            where o.sparkplug_gateway_id = 994361),
        'outbox', (select json_agg(json_build_object('type', b.type, 'device', d.code, 'birth_revision', b.payload->'birth_revision',
                'mappings', b.payload->'definition'->'mappings', 'created_at', b.created_at) order by d.code)
            from public.device_outbox b join public.devices d on d.uuid::text = b.payload->>'device_uuid' join public.device_onboardings o on o.device_id = d.id
            where o.sparkplug_gateway_id = 994361),
        'candidates', (select json_agg(json_build_object('source', c.source_device_id, 'status', c.status) order by c.id)
            from public.device_discovery_candidates c where c.id between 994371 and 994377),
        'peaks', (select json_agg(json_build_object('peak', p.peak, 'month', p.month) order by p.billing_account_id, p.month) from public.billing_device_peaks p),
        'activity', (select json_agg(json_build_object('event', a.event, 'causer', a.causer_id, 'organization', a.organization_id, 'subject_type', a.subject_type,
                'subject', coalesce(d.code, g.edge_node_id), 'properties', case when a.event in ('device.activation.requested') then a.properties::jsonb - 'configuration_uuid'
                    else a.properties::jsonb end, 'created_at', a.created_at) order by a.id)
            from public.activity_log a left join public.devices d on d.uuid = a.subject_uuid
            left join public.sparkplug_gateways g on g.id = a.subject_id and a.subject_type like '%SparkplugGateway'
            where a.created_at >= '2026-03-16 00:00:00+00' and (a.event like 'device.bulk_onboarding.%' or d.id in
                (select device_id from public.device_onboardings where sparkplug_gateway_id = 994361)))
    )::text as effects
    SQL;
$examples['bulk.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $bulkEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($bulkEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['bulk.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $bulkOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there: rows this section added go, children first; rows from before it
// changed get their old values; and the people's throttle counts.
Carbon\Carbon::setTestNow();
foreach (['admin@example.test', 'viewer@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::statement("delete from public.billing_allowance_overrides where kind = 'devices' and note = 'recorded bulk limit'");
foreach (['device_bulk_onboarding_items', 'device_bulk_onboardings', 'device_operations', 'device_outbox', 'device_configurations', 'device_onboardings', 'activity_log', 'devices',
    'device_discovery_candidates'] as $table) {
    DB::statement("delete from public.{$table} p where not exists (select 1 from recorded_bulk.{$table} r where r.id = p.id)");
}
foreach (['devices', 'device_discovery_candidates'] as $table) {
    $columns = array_map(static fn (object $c): string => '"'.$c->column_name.'"', DB::select(
        "select column_name from information_schema.columns where table_schema = 'public' and table_name = ? and column_name <> 'id' order by ordinal_position", [$table]));
    $set = implode(', ', $columns);
    $from = implode(', ', array_map(static fn (string $c): string => 'r.'.$c, $columns));
    $changed = DB::update("update public.{$table} p set ({$set}) = ({$from}) from recorded_bulk.{$table} r where r.id = p.id and row(r.*)::text is distinct from row(p.*)::text");
    if ($changed > 0) {
        fwrite(STDERR, "record-examples: bulk onboarding changed {$changed} row(s) of {$table} from before\n");
    }
}
DB::statement('delete from public.billing_device_peaks');
DB::statement('insert into public.billing_device_peaks select * from recorded_bulk.billing_device_peaks');
DB::statement('drop schema recorded_bulk cascade');
DB::table('jobs')->where('payload', 'like', '%OnboardDiscoveredSources%')->delete();
DB::unprepared(<<<'SQL'
    delete from public.binding_parameter_mappings where transport_binding_id between 994300 and 994499;
    delete from public.transport_bindings where id between 994300 and 994499;
    delete from public.profile_parameters where id between 994300 and 994499;
    delete from public.device_adapters where id between 994300 and 994499;
    delete from public.sparkplug_gateways where id between 994300 and 994499;
    delete from public.sparkplug_connections where id between 994300 and 994499;
    delete from public.device_profile_artifacts where id between 994300 and 994499;
    delete from public.device_profiles where id between 994300 and 994499;
    SQL);
