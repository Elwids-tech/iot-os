<?php

declare(strict_types=1);

/*
 * What a workflow's pages read (spec 041, Part 14a): the workflow list with its search
 * and filters, the geofence node catalog, a workflow's transitions, what runs, the
 * location and alert overviews, the runtime's tenant-safe status, and archiving and
 * restoring an automation. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`workflow-reads.setup`), with ids from 986000
 * and UUIDs from 00000000-0000-4000-8000-0000000a6000, and fixed times. The runtime is
 * faked. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$workflowReadsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        pump text := (select uuid::text from public.devices where code = 'pump-01' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        fence text := '{"schema_version":"automation-workflow.v1","nodes":[{"id":"loc","type":"location.source.v1","config":{"binding":{"device_uuid":"' || pump || '"}}},{"id":"zone","type":"geofence.v1","config":[]},{"id":"note","type":"sink.v1","config":{"note":"é/1"}}],"edges":[{"source":"loc","target":"zone"}]}';
        watch text := '{"schema_version":"automation-workflow.v2","nodes":[{"id":"src","type":"source.parameter.v1","config":{"binding":"pump"}},{"id":"alert","type":"action.alert.v1","config":[]}],"edges":[{"source":"src","target":"alert"}],"bindings":[{"role":"pump","device_uuid":"' || pump || '","parameter_uuid":"00000000-0000-4000-8000-0000000a6e01"}]}';
    begin
        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
                layout, layout_revision, archived_at, archived_by, created_at, updated_at) values
            (986001, '00000000-0000-4000-8000-0000000a6001', acme, 'Yard fence', 2, fence::json, '{}', 'reads-hash-1', 1, 'applied', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986002, '00000000-0000-4000-8000-0000000a6002', acme, 'Lost fence', 1, fence::json, '{}', 'reads-hash-2', 1, 'applied', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986003, '00000000-0000-4000-8000-0000000a6003', acme, 'Draft fence', 1, fence::json, '{}', 'reads-hash-3', 0, 'inactive', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986004, '00000000-0000-4000-8000-0000000a6004', acme, 'Old fence 100%', 1, fence::json, '{}', 'reads-hash-4', 0, 'inactive', null, 0, '2026-03-02 10:00:00+00', vik, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986005, '00000000-0000-4000-8000-0000000a6005', acme, 'Pressure watch', 3, watch::json, '{}', 'reads-hash-5', 2, 'applied', '{"positions":{}}', 1, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986006, '00000000-0000-4000-8000-0000000a6006', acme, 'Pending watch', 1, watch::json, '{}', 'reads-hash-6', 1, 'pending', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986007, '00000000-0000-4000-8000-0000000a6007', acme, 'Idle watch', 1, watch::json, '{}', 'reads-hash-7', 0, 'inactive', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986008, '00000000-0000-4000-8000-0000000a6008', acme, 'Shelved watch', 1, watch::json, '{}', 'reads-hash-8', 0, 'inactive', null, 0, '2026-03-03 10:00:00+00', asha, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986009, '00000000-0000-4000-8000-0000000a6009', acme, 'Stopping watch', 1, watch::json, '{}', 'reads-hash-9', 2, 'pending', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00'),
            (986010, '00000000-0000-4000-8000-0000000a6010', harbour, 'Harbour fence', 1, fence::json, '{}', 'reads-hash-10', 0, 'inactive', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:00:00+00');

        insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, command_grants, status, created_by, created_at, completed_at) values
            (986101, '00000000-0000-4000-8000-0000000a6101', 986001, 1, 2, 'active', ('{"binding":{"device_uuid":"' || pump || '"},"zones":{}}')::json, 'deployed-1', null, 'succeeded', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:01+00'),
            (986102, '00000000-0000-4000-8000-0000000a6102', 986002, 1, 1, 'active', '{"binding":{"device_uuid":"00000000-0000-4000-8000-0000000a6dff"},"zones":{}}', 'deployed-2', null, 'succeeded', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:01+00'),
            (986104, '00000000-0000-4000-8000-0000000a6104', 986005, 1, 2, 'active', watch::json, 'deployed-4', '[]', 'succeeded', asha, '2026-03-01 08:30:00+00', '2026-03-01 08:30:01+00'),
            (986105, '00000000-0000-4000-8000-0000000a6105', 986005, 2, 3, 'active', watch::json, 'deployed-5', '[]', 'succeeded', asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:01+00'),
            (986106, '00000000-0000-4000-8000-0000000a6106', 986006, 1, 1, 'active', watch::json, 'deployed-6', '[]', 'pending', asha, '2026-03-01 09:00:00+00', null),
            (986108, '00000000-0000-4000-8000-0000000a6108', 986009, 1, 1, 'active', watch::json, 'deployed-8', '[]', 'succeeded', asha, '2026-03-01 08:00:00+00', '2026-03-01 08:00:01+00'),
            (986109, '00000000-0000-4000-8000-0000000a6109', 986009, 2, 1, 'inactive', null, null, '[]', 'pending', asha, '2026-03-01 09:00:00+00', null);
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6101', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6101' where id = 986001;
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6102', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6102' where id = 986002;
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6105', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6105' where id = 986005;
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6106', pending_operation_uuid = '00000000-0000-4000-8000-0000000a6106' where id = 986006;
        update public.automation_workflows set applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6108', pending_operation_uuid = '00000000-0000-4000-8000-0000000a6109' where id = 986009;

        insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, expires_at, created_at, updated_at) values
            ('reads-act-1', acme, 986105, 'alert', 'action.alert.v1', 'accepted', '{}', '2026-03-01 10:10:00+00', '2026-03-01 09:10:00+00', '2026-03-01 09:10:00+00'),
            ('reads-act-2', acme, 986105, 'alert', 'action.alert.v1', 'succeeded', '{}', '2026-03-01 10:11:00+00', '2026-03-01 09:11:00+00', '2026-03-01 09:11:00+00');

        insert into public.automation_transitions (id, automation_deployment_id, transition, received_at) values
            ('reads-tr-b', 986101, '{"kind":"entered","zone":{},"speed":1.50,"tags":[]}', '2026-03-01 10:00:00+00'),
            ('reads-tr-a', 986101, '{"kind":"left","zone":{"name":"Yard"},"at":"2026-03-01T10:00:00Z"}', '2026-03-01 10:00:00+00'),
            ('reads-tr-c', 986101, '{"kind":"entered","note":"first"}', '2026-03-01 09:30:00+00'),
            ('reads-tr-d', 986105, '[1,2]', '2026-03-01 11:00:00+00');

        insert into public.automation_alerts (id, uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, activated_at, cleared_at, acknowledged_at, acknowledged_by, created_at, updated_at)
            select 986200 + n, ('00000000-0000-4000-8000-0000000a62' || lpad(n::text, 2, '0'))::uuid, acme, 986001, 986101, n,
                '2026-03-01 10:00:00+00'::timestamptz + n * interval '1 hour',
                case when n % 3 = 0 then '2026-03-01 10:30:00+00'::timestamptz + n * interval '1 hour' end,
                case when n % 4 = 0 then '2026-03-01 10:15:00+00'::timestamptz + n * interval '1 hour' end,
                case when n % 4 = 0 then asha end,
                '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'
            from generate_series(1, 12) as n;
    end
    $$;
    SQL;
$app = $boot();
DB::unprepared($workflowReadsSetup);
$examples['workflow-reads.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowReadsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$workflowReadsOrder = [];
$workflowRead = static function (object $who, string $name, string $method, string $path, int $status, array $moments = []) use (&$workflowReadsOrder, &$examples, $expect, $boot): void {
    // The status is kept ten seconds; each request but the one that reads it again asks afresh.
    if (str_starts_with($name, 'runtime-status.') && ! str_ends_with($name, '.cached')) {
        $boot();
        DB::table('cache')->where('key', 'like', '%devices.runtime-status')->delete();
    }
    $expect($who->send("workflow-reads.{$name}", $method, $path), $status, "workflow-reads.{$name}");
    if ($moments !== []) {
        $examples["workflow-reads.{$name}"]['moments'] = $moments;
    }
    $workflowReadsOrder[] = "workflow-reads.{$name}";
};
$flows = '/api/v1/organizations/'.$acme->uuid.'/workflows';
$flow = static fn (int $n, string $more = ''): string => $flows.'/00000000-0000-4000-8000-0000000a60'.str_pad((string) $n, 2, '0', STR_PAD_LEFT).$more;
$runtimeStatusPath = '/api/v1/organizations/'.$acme->uuid.'/runtime-status';

$readsGuest = $browser();
$workflowRead($readsGuest, 'index.guest', 'GET', $flows, 401);
$workflowRead($readsGuest, 'runtime-status.guest', 'GET', $runtimeStatusPath, 401);

$readsNora = $browser();
$readsNora->signIn('workflow-reads.login.nobody', $nobody->email);
$workflowRead($readsNora, 'nobody.index', 'GET', $flows, 403);
$workflowRead($readsNora, 'nobody.runtime-status', 'GET', $runtimeStatusPath, 403);

$readsVik = $browser();
$readsVik->signIn('workflow-reads.login.viewer', $viewer->email);
$workflowRead($readsVik, 'viewer.index', 'GET', $flows.'?kind=all', 200);
$readsVik->runtime = ['status' => 200, 'body' => '[{"type":"geofence.v1"}]'];
$workflowRead($readsVik, 'viewer.node-types', 'GET', $flows.'/node-types', 403);
$workflowRead($readsVik, 'viewer.transitions', 'GET', $flow(1, '/transitions'), 200);
$workflowRead($readsVik, 'viewer.alert-overview', 'GET', $flow(1, '/alert-overview'), 200, ['data.checked_at']);
$workflowRead($readsVik, 'viewer.archive', 'POST', $flow(7, '/archive'), 403);
$workflowRead($readsVik, 'viewer.restore', 'POST', $flow(8, '/restore'), 403);
$readsVik->runtime = ['status' => 200, 'body' => '{"storage":"ok","messaging":"ok","workflows":{"state":"running"},"broker":"secret"}'];
$workflowRead($readsVik, 'runtime-status.viewer', 'GET', $runtimeStatusPath, 200, ['data.checked_at']);

$readsAsha = $browser();
$readsAsha->signIn('workflow-reads.login.admin', $admin->email);
foreach ([
    'index' => '', 'index.all' => '?kind=all', 'index.geofence' => '?kind=geofence', 'index.search' => '?kind=all&search=fence',
    'index.search.case' => '?search=FENCE', 'index.search.percent' => '?search=%25', 'index.search.underscore' => '?search=Yard_fence',
    'index.search.blank' => '?search=', 'index.archived.only' => '?kind=all&archived=only', 'index.archived.include' => '?archived=include',
    'index.archived.blank' => '?archived=', 'index.page' => '?kind=all&per_page=2&page=2', 'index.page.past' => '?page=9', 'index.per-page.spaced' => '?per_page=%201',
] as $which => $query) {
    $workflowRead($readsAsha, $which, 'GET', $flows.$query, 200);
}
foreach (['kind' => '?kind=automation', 'per-page.large' => '?per_page=101', 'page.zero' => '?page=0', 'archived.all' => '?archived=all',
    'search.array' => '?search[]=a', 'per-page.text' => '?per_page=x', 'search.long' => '?search='.str_repeat('a', 256)] as $which => $query) {
    $workflowRead($readsAsha, "index.check.{$which}", 'GET', $flows.$query, 422);
}
$workflowRead($readsAsha, 'harbour.index', 'GET', '/api/v1/organizations/'.$harbour->uuid.'/workflows', 200);

$readsAsha->runtime = ['status' => 200, 'body' => '[{"type":"geofence.v1","label":"Geofence","config":{}},{"type":"sink.v1","inputs":[]}]'];
$workflowRead($readsAsha, 'node-types', 'GET', $flows.'/node-types', 200);
$readsAsha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$workflowRead($readsAsha, 'node-types.down', 'GET', $flows.'/node-types', 503);

$workflowRead($readsAsha, 'transitions', 'GET', $flow(1, '/transitions'), 200);
$workflowRead($readsAsha, 'transitions.page', 'GET', $flow(1, '/transitions?per_page=1&page=2'), 200);
$workflowRead($readsAsha, 'transitions.none', 'GET', $flow(3, '/transitions'), 200);
$workflowRead($readsAsha, 'transitions.automation', 'GET', $flow(5, '/transitions'), 200);
$workflowRead($readsAsha, 'transitions.check', 'GET', $flow(1, '/transitions?per_page=0'), 422);
$workflowRead($readsAsha, 'transitions.elsewhere', 'GET', $flow(10, '/transitions'), 404);

$readsAsha->runtime = ['status' => 200, 'body' => '{"operation_uuid":"00000000-0000-4000-8000-0000000a6101","state":{"inside":true,"zones":{}},"last":null}'];
$workflowRead($readsAsha, 'execution.geofence', 'GET', $flow(1, '/execution'), 200);
$workflowRead($readsAsha, 'execution.none', 'GET', $flow(3, '/execution'), 200);
$workflowRead($readsAsha, 'execution.automation.none', 'GET', $flow(7, '/execution'), 200);
$readsAsha->runtime = ['status' => 200, 'body' => '{"state":"stopped","stopped_reason":"device_review_required: pump","nodes":[]}'];
$workflowRead($readsAsha, 'execution.automation', 'GET', $flow(5, '/execution'), 200);
$readsAsha->runtime = ['status' => 200, 'body' => '{"state":"running","stopped_reason":"binding_changed","counts":{}}'];
$workflowRead($readsAsha, 'execution.automation.reason', 'GET', $flow(5, '/execution'), 200);
$readsAsha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$workflowRead($readsAsha, 'execution.down', 'GET', $flow(5, '/execution'), 503);
$workflowRead($readsAsha, 'execution.elsewhere', 'GET', $flow(10, '/execution'), 404);

$readsAsha->runtime = ['status' => 200, 'body' => '{"device":{"latitude":51.5,"longitude":-0.12},"zones":[],"retention":{}}'];
$workflowRead($readsAsha, 'location-overview', 'GET', $flow(1, '/location-overview'), 200);
$workflowRead($readsAsha, 'location-overview.none', 'GET', $flow(3, '/location-overview'), 200);
$workflowRead($readsAsha, 'location-overview.lost', 'GET', $flow(2, '/location-overview'), 404);
$readsAsha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$workflowRead($readsAsha, 'location-overview.down', 'GET', $flow(1, '/location-overview'), 503);
$workflowRead($readsAsha, 'location-overview.elsewhere', 'GET', $flow(10, '/location-overview'), 404);

$workflowRead($readsAsha, 'alert-overview', 'GET', $flow(1, '/alert-overview'), 200, ['data.checked_at']);
$workflowRead($readsAsha, 'alert-overview.none', 'GET', $flow(3, '/alert-overview'), 200, ['data.checked_at']);
$workflowRead($readsAsha, 'alert-overview.elsewhere', 'GET', $flow(10, '/alert-overview'), 404);

foreach ([
    'operational' => '{"storage":"ok","messaging":"ok","workflows":{"state":"delayed","fault":{"code":"lagging","since":"2026-03-01T10:00:00Z","message":"hidden"}}}',
    'paused' => '{"storage":"ok","messaging":"ok","workflows":{"state":"paused","fault":{"code":7,"since":null}}}',
    'messaging-down' => '{"storage":"ok","messaging":"down","workflows":{"state":"running"}}',
    'storage-down' => '{"storage":"down","messaging":"ok","workflows":"broken"}',
    'unknown-state' => '{"storage":"ok","messaging":"ok","workflows":{"state":"stopped","fault":"text"}}',
    'empty' => '[]',
] as $which => $body) {
    $readsAsha->runtime = ['status' => 200, 'body' => $body];
    $workflowRead($readsAsha, "runtime-status.{$which}", 'GET', $runtimeStatusPath, 200, ['data.checked_at']);
}
$readsAsha->runtime = ['status' => 503, 'body' => '{"message":"The device runtime is unavailable."}'];
$workflowRead($readsAsha, 'runtime-status.down', 'GET', $runtimeStatusPath, 200, ['data.checked_at']);
$readsAsha->runtime = ['status' => 200, 'body' => '{"storage":"ok","messaging":"ok","workflows":{"state":"running"}}'];
$workflowRead($readsAsha, 'runtime-status.cached', 'GET', $runtimeStatusPath, 200, ['data.checked_at']);
$workflowRead($readsAsha, 'runtime-status.harbour', 'GET', '/api/v1/organizations/'.$harbour->uuid.'/runtime-status', 200, ['data.checked_at']);

$workflowRead($readsAsha, 'archive.geofence', 'POST', $flow(3, '/archive'), 422);
$workflowRead($readsAsha, 'archive.activating', 'POST', $flow(6, '/archive'), 409);
$workflowRead($readsAsha, 'archive.running', 'POST', $flow(5, '/archive'), 200, ['data.archived_at']);
$workflowRead($readsAsha, 'archive.again', 'POST', $flow(5, '/archive'), 200, ['data.archived_at']);
$workflowRead($readsAsha, 'archive.idle', 'POST', $flow(7, '/archive'), 200, ['data.archived_at']);
$workflowRead($readsAsha, 'archive.stopping', 'POST', $flow(9, '/archive'), 200, ['data.archived_at']);
$workflowRead($readsAsha, 'archive.elsewhere', 'POST', $flow(10, '/archive'), 404);
$workflowRead($readsAsha, 'restore', 'POST', $flow(8, '/restore'), 200);
$workflowRead($readsAsha, 'restore.again', 'POST', $flow(8, '/restore'), 200);
$workflowRead($readsAsha, 'restore.geofence', 'POST', $flow(4, '/restore'), 200);
$workflowRead($readsAsha, 'restore.elsewhere', 'POST', $flow(10, '/restore'), 404);
$workflowRead($readsAsha, 'index.after', 'GET', $flows.'?kind=all&archived=include', 200);
$examples['workflow-reads.index.after']['moments'] = ['data.4.archived_at', 'data.6.archived_at', 'data.8.archived_at'];
$examples['workflow-reads.index.after']['generated'] = ['data.4.pending_operation_uuid'];

$examples['workflow-reads.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $workflowReadsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$app = $boot();
$workflowReadsEffects = <<<'SQL'
    select json_build_object(
        'workflows', (select json_agg(json_build_object('workflow', w.name, 'generation', w.deployment_generation, 'status', w.deployment_status,
            'desired', w.desired_deployment_uuid, 'applied', w.applied_deployment_uuid,
            'pending', case when w.pending_operation_uuid is null then null when w.pending_operation_uuid::text like '00000000-0000-4000-8000-0000000a6%' then w.pending_operation_uuid::text else 'made' end,
            'archived', w.archived_at is not null, 'archived_now', w.archived_at > '2026-04-01', 'archived_by', u.email, 'touched', w.updated_at > '2026-04-01') order by w.id)
            from public.automation_workflows w left join public.users u on u.id = w.archived_by where w.id between 986001 and 986010),
        'deployments', (select json_agg(json_build_object('workflow', w.name, 'generation', d.generation, 'draft_revision', d.draft_revision, 'target', d.target,
            'definition', d.definition::text, 'definition_hash', d.definition_hash, 'command_grants', d.command_grants::text, 'status', d.status, 'stopped_reason', d.stopped_reason,
            'by', u.email, 'pending', d.uuid = w.pending_operation_uuid) order by d.generation)
            from public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id left join public.users u on u.id = d.created_by
            where d.automation_workflow_id between 986001 and 986010 and d.id not between 986100 and 986199),
        'actions', (select json_agg(json_build_object('action', a.id, 'status', a.status, 'diagnostic', a.diagnostic, 'touched', a.updated_at > '2026-04-01') order by a.id)
            from public.automation_actions a where a.id like 'reads-act-%'),
        'outbox', (select json_agg(json_build_object('type', o.type, 'payload', o.payload - 'operation_uuid', 'recent', o.created_at > '2026-04-01') order by o.id)
            from public.device_outbox o where o.type like 'workflow.deploy.%' and o.payload->>'rule_uuid' like '00000000-0000-4000-8000-0000000a60%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'subject_type', l.subject_type, 'subject_id', l.subject_id, 'subject', l.subject_uuid,
            'name', l.subject_name, 'organization', l.organization_id is not null, 'properties', l.properties::jsonb - 'operation_uuid') order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id where l.subject_uuid::text like '00000000-0000-4000-8000-0000000a60%')
    )::text as effects
    SQL;
$examples['workflow-reads.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowReadsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($workflowReadsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Put back what was there.
DB::unprepared(<<<'SQL'
    delete from public.activity_log where subject_uuid::text like '00000000-0000-4000-8000-0000000a60%';
    delete from public.device_outbox where type like 'workflow.deploy.%' and payload->>'rule_uuid' like '00000000-0000-4000-8000-0000000a60%';
    delete from public.automation_alerts where id between 986000 and 986999;
    delete from public.automation_transitions where id like 'reads-tr-%';
    delete from public.automation_actions where id like 'reads-act-%';
    update public.automation_workflows set desired_deployment_uuid = null, applied_deployment_uuid = null, pending_operation_uuid = null where id between 986000 and 986999;
    delete from public.automation_deployments where automation_workflow_id between 986000 and 986999;
    delete from public.automation_workflows where id between 986000 and 986999;
    SQL);
DB::table('cache')->where('key', 'like', '%devices.runtime-status')->delete();
