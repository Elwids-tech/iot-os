<?php

declare(strict_types=1);

/*
 * What an organization's automation pages read (spec 041, Part 14b): the automation
 * directory with where each stands, what starts it and its latest problem; the alert
 * limits of applied automations on a set of devices; and an automation's execution
 * history (the series band, the timeline and one evaluation). Run by
 * record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`workflow-history.setup`), with ids from
 * 986300 and UUIDs from 00000000-0000-4000-8000-0000000a6300, and fixed times. The
 * runtime is faked. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$workflowHistorySetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        bindings text;
        watch text;
        quiet text;
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_at, updated_at) values
            (986390, '00000000-0000-4000-8000-0000000a6390', acme, 'history-meter', 'History meter', 'published', 1, 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (986391, '00000000-0000-4000-8000-0000000a6391', 986390, 1, repeat('h', 64), '{"parameters": []}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (986392, '00000000-0000-4000-8000-0000000a63c1', pump.id, 986391, 99, repeat('h', 64),
                jsonb_build_object('profile_canonical_json', '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000a63e1","key":"temp","label":"Temperature"},{"uuid":"00000000-0000-4000-8000-0000000a63e2","key":"flow","name":"Flow rate"},{"uuid":"00000000-0000-4000-8000-0000000a63e3","key":"level"}]}'),
                '2026-02-01 10:00:00+00');

        bindings := '[{"role":"temp","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a63c1","generation":1,"parameter_uuid":"00000000-0000-4000-8000-0000000a63e1","data_type":"number","unit":"C","fresh_seconds":120},'
            || '{"role":"flow","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a63c1","generation":1,"parameter_uuid":"00000000-0000-4000-8000-0000000a63e2","data_type":"number","unit":""},'
            || '{"role":"level","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a63c1","generation":1,"parameter_uuid":"00000000-0000-4000-8000-0000000a63e3","data_type":"number","unit":"m"},'
            || '{"role":"ghost_sensor","device_uuid":"00000000-0000-4000-8000-0000000a6dff","configuration_uuid":"00000000-0000-4000-8000-0000000a63c9","generation":1,"parameter_uuid":"00000000-0000-4000-8000-0000000a63e4","data_type":"number","unit":"bar"}]';
        watch := '{"schema_version":"automation-workflow.v2","bindings":' || bindings || ',"nodes":['
            || '{"id":"s1","type":"source.parameter.v1","config":{"binding":"temp"}},{"id":"cmp","type":"compare.v1","config":{"operator":"gt","value":80}},'
            || '{"id":"sus","type":"sustained.v1","config":{"seconds":"60"}},{"id":"al","type":"action.alert.v1","config":{"title":"Hot"}},'
            || '{"id":"s2","type":"source.parameter.v1","config":{"binding":"flow"}},{"id":"hy","type":"hysteresis.v1","config":{"activate_above":5,"clear_below":2.5}},'
            || '{"id":"al2","type":"action.alert.v1","config":[]},{"id":"s3","type":"source.parameter.v1","config":{"binding":"ghost_sensor"}},'
            || '{"id":"s4","type":"source.parameter.v1","config":{"binding":"level"}},{"id":"cv","type":"convert.v1","config":{"from":"m","to":"cm"}},'
            || '{"id":"lo","type":"compare.v1","config":{"operator":"lt","value":40}},{"id":"al3","type":"action.alert.v1","config":{"title":7}}],"edges":['
            || '{"source":"s1","source_port":"out","target":"cmp","target_port":"in"},{"source":"cmp","source_port":"out","target":"sus","target_port":"in"},'
            || '{"source":"sus","source_port":"out","target":"al","target_port":"in"},{"source":"s2","source_port":"out","target":"hy","target_port":"in"},'
            || '{"source":"hy","source_port":"out","target":"al2","target_port":"in"},{"source":"s4","target":"cv"},{"source":"cv","target":"lo"},{"source":"lo","target":"al3"}]}';
        quiet := '{"schema_version":"automation-workflow.v2","bindings":' || bindings || ',"nodes":[{"id":"s1","type":"source.parameter.v1","config":{"binding":"temp"}}],"edges":[]}';

        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
                layout, layout_revision, archived_at, archived_by, created_at, updated_at) values
            (986301, '00000000-0000-4000-8000-0000000a6301', acme, 'Boiler watch', 4, watch::json, '{}', 'history-1', 2, 'applied', '{"positions":{"s1":{"x":1,"y":2}}}', 3, null, null, '2026-03-01 08:00:00+00', '2026-03-01 09:30:00.5+00'),
            (986302, '00000000-0000-4000-8000-0000000a6302', acme, 'Fan watch', 1, quiet::json, '{}', 'history-2', 1, 'failed', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986303, '00000000-0000-4000-8000-0000000a6303', acme, 'Valve watch', 1, watch::json, '{}', 'history-3', 1, 'applied', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986304, '00000000-0000-4000-8000-0000000a6304', acme, 'Moved watch', 1, quiet::json, '{}', 'history-4', 1, 'suspended', null, 0, null, null, '2026-03-01 08:00:00+00', null),
            (986305, '00000000-0000-4000-8000-0000000a6305', acme, 'Review watch', 1, watch::json, '{}', 'history-5', 1, 'suspended', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986306, '00000000-0000-4000-8000-0000000a6306', acme, 'Empty watch', 1, quiet::json, '{}', 'history-6', 0, 'inactive', null, 0, '2026-03-03 10:00:00+00', asha, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986307, '00000000-0000-4000-8000-0000000a6307', acme, 'Yard fence', 1, '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '{}', 'history-7', 0, 'inactive', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986308, '00000000-0000-4000-8000-0000000a6308', harbour, 'Harbour watch', 1, quiet::json, '{}', 'history-8', 0, 'inactive', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00'),
            (986309, '00000000-0000-4000-8000-0000000a6309', acme, 'Failed silently', 1, quiet::json, '{}', 'history-9', 1, 'failed', null, 0, null, null, '2026-03-01 08:00:00+00', '2026-03-02 08:00:00+00');

        insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, command_grants, status, stopped_reason,
                diagnostic, created_by, created_at, completed_at) values
            (986311, '00000000-0000-4000-8000-0000000a6311', 986301, 1, 2, 'active', quiet::json, 'deployed-1', '[]', 'succeeded', 'superseded', null, asha, '2026-03-01 08:30:00+00', '2026-03-01 08:30:01+00'),
            (986312, '00000000-0000-4000-8000-0000000a6312', 986301, 2, 4, 'active', watch::json, 'deployed-2', '[]', 'succeeded', null, null, asha, '2026-03-01 09:00:00+00', '2026-03-01 09:00:01.75+00'),
            (986313, '00000000-0000-4000-8000-0000000a6313', 986302, 1, 1, 'active', null, null, '[]', 'failed', null, 'device_review_required: temp', asha, '2026-03-02 07:59:00+00', '2026-03-02 08:00:00+00'),
            (986314, '00000000-0000-4000-8000-0000000a6314', 986303, 1, 1, 'active', watch::json, 'deployed-4', '[]', 'succeeded', 'binding_changed', null, asha, '2026-03-02 07:00:00+00', '2026-03-02 07:00:01+00'),
            (986315, '00000000-0000-4000-8000-0000000a6315', 986304, 1, 1, 'active', quiet::json, 'deployed-5', '[]', 'succeeded', 'device_moved', null, asha, '2026-03-02 06:00:00+00', null),
            (986316, '00000000-0000-4000-8000-0000000a6316', 986305, 1, 1, 'active', watch::json, 'deployed-6', '[]', 'succeeded', 'device_review_required', null, asha, '2026-03-02 05:00:00+00', '2026-03-02 05:00:01+00'),
            (986318, '00000000-0000-4000-8000-0000000a6318', 986308, 1, 1, 'active', quiet::json, 'deployed-8', '[]', 'succeeded', null, null, asha, '2026-03-02 05:00:00+00', null),
            (986319, '00000000-0000-4000-8000-0000000a6319', 986309, 1, 1, 'active', null, null, '[]', 'failed', null, null, asha, '2026-03-02 04:00:00+00', null);
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6312', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6312' where id = 986301;
        update public.automation_workflows set desired_deployment_uuid = '00000000-0000-4000-8000-0000000a6314', applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6314' where id = 986303;
        update public.automation_workflows set applied_deployment_uuid = '00000000-0000-4000-8000-0000000a6316' where id = 986305;

        insert into public.automation_actions (id, organization_id, automation_deployment_id, node_id, kind, status, intent, command_uuid, diagnostic, expires_at, created_at, updated_at, dispatch_authorized_at) values
            ('hist-act-1', acme, 986312, 'al', 'action.alert.v1', 'failed', '{"config":{"binding":"temp","value":1.5},"occurred_at":"2026-03-01T10:00:00Z"}', '00000000-0000-4000-8000-0000000a63a1',
                'Device offline.', '2026-03-01 11:00:00+00', '2026-03-01 10:00:01+00', '2026-03-01 10:05:00+00', '2026-03-01 10:00:02+00'),
            ('hist-act-2', acme, 986312, 'al', 'action.alert.v1', 'succeeded', '{}', null, null, '2026-03-01 11:10:00+00', '2026-03-01 10:10:00+00', '2026-03-01 10:10:00+00', null),
            ('hist-act-3', acme, 986311, 'al', 'action.alert.v1', 'expired', '{"config":{"binding":"ghost_sensor"}}', null, null, '2026-03-01 09:40:00+00', '2026-03-01 08:40:00+00', '2026-03-01 10:20:00+00', null),
            ('hist-act-4', acme, 986313, 'al', 'action.alert.v1', 'uncertain', '{}', null, '', '2026-03-02 09:30:00+00', '2026-03-02 08:30:00+00', '2026-03-02 09:00:00+00', null),
            ('hist-act-5', harbour, 986312, 'al', 'action.alert.v1', 'failed', '{}', null, 'Not ours.', '2026-03-05 09:30:00+00', '2026-03-05 08:30:00+00', '2026-03-05 09:00:00+00', null);
    end
    $$;
    SQL;
$app = $boot();
DB::unprepared($workflowHistorySetup);
$examples['workflow-history.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $workflowHistorySetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$workflowHistoryOrder = [];
$workflowHistoryRead = static function (object $who, string $name, string $path, int $status, array $moments = []) use (&$workflowHistoryOrder, &$examples, $expect): void {
    $expect($who->send("workflow-history.{$name}", 'GET', $path), $status, "workflow-history.{$name}");
    if ($moments !== []) {
        $examples["workflow-history.{$name}"]['moments'] = $moments;
    }
    $workflowHistoryOrder[] = "workflow-history.{$name}";
};
$histories = '/api/v1/organizations/'.$acme->uuid.'/workflows';
$history = static fn (int $n, string $more = ''): string => $histories.'/00000000-0000-4000-8000-0000000a63'.str_pad((string) $n, 2, '0', STR_PAD_LEFT).$more;
$pumpUuid = (string) DB::table('devices')->where('code', 'pump-01')->where('organization_id', $acme->getKey())->value('uuid');
$harbourDevice = (string) DB::table('devices')->where('organization_id', $harbour->getKey())->value('uuid');

$historyGuest = $browser();
$workflowHistoryRead($historyGuest, 'index.guest', $histories.'/dag', 401);

$historyNora = $browser();
$historyNora->signIn('workflow-history.login.nobody', $nobody->email);
$workflowHistoryRead($historyNora, 'nobody.index', $histories.'/dag', 403);
$workflowHistoryRead($historyNora, 'nobody.alert-limits', $histories.'/alert-limits?device[]='.$pumpUuid, 403);

$historyVik = $browser();
$historyVik->signIn('workflow-history.login.viewer', $viewer->email);
$workflowHistoryRead($historyVik, 'viewer.index', $histories.'/dag', 200);
$workflowHistoryRead($historyVik, 'viewer.alert-limits', $histories.'/alert-limits?device[]='.$pumpUuid, 200, ['meta.checked_at']);

$historyAsha = $browser();
$historyAsha->signIn('workflow-history.login.admin', $admin->email);
foreach (['index' => '', 'index.search' => '?search=watch', 'index.search.case' => '?search=Watch', 'index.archived.only' => '?archived=only',
    'index.archived.include' => '?archived=include', 'index.page.past' => '?page=2', 'index.search.blank' => '?search=%20'] as $which => $query) {
    $workflowHistoryRead($historyAsha, $which, $histories.'/dag'.$query, 200);
}
foreach (['page.zero' => '?page=0', 'archived.all' => '?archived=all', 'search.long' => '?search='.str_repeat('w', 256), 'search.array' => '?search[]=w'] as $which => $query) {
    $workflowHistoryRead($historyAsha, "index.check.{$which}", $histories.'/dag'.$query, 422);
}
$workflowHistoryRead($historyAsha, 'harbour.index', '/api/v1/organizations/'.$harbour->uuid.'/workflows/dag', 200);

$limits = $histories.'/alert-limits';
$workflowHistoryRead($historyAsha, 'alert-limits', $limits.'?device[]='.$pumpUuid.'&device[]='.$harbourDevice.'&device[]=00000000-0000-4000-8000-0000000a6dff', 200, ['meta.checked_at']);
$workflowHistoryRead($historyAsha, 'alert-limits.elsewhere', $limits.'?device[]='.$harbourDevice, 200, ['meta.checked_at']);
$workflowHistoryRead($historyAsha, 'alert-limits.upper', $limits.'?device[]='.strtoupper($pumpUuid), 200, ['meta.checked_at']);
foreach (['none' => '', 'text' => '?device='.$pumpUuid, 'not-a-uuid' => '?device[]=pump', 'empty' => '?device[]=',
    'too-many' => '?'.implode('&', array_fill(0, 101, 'device[]='.$pumpUuid))] as $which => $query) {
    $workflowHistoryRead($historyAsha, "alert-limits.check.{$which}", $limits.$query, 422);
}

$historyAsha->runtime = ['status' => 200, 'body' => '{"from":"2026-03-01T04:00:00Z","to":"2026-03-01T10:00:00Z","data":['
    .'{"id":"12","operation_uuid":"00000000-0000-4000-8000-0000000a6312","at":"2026-03-01T09:30:00Z","trigger":"telemetry","outcome":"triggered","intents":1,'
    .'"nodes":[{"node_id":"s1","status":"ok","known":true,"value":81},{"node_id":"cmp","status":"ok","known":true,"value":true},{"node_id":"sus","status":"waiting","known":false,"reason":"sustaining"}]},'
    .'{"id":"13","operation_uuid":"00000000-0000-4000-8000-0000000a6318","at":"2026-03-01T09:40:00Z","trigger":"timer","outcome":"evaluated","intents":0,"nodes":[]},'
    .'{"id":"14","operation_uuid":"00000000-0000-4000-8000-0000000a6311","at":"2026-03-01T09:50:00Z","trigger":"timer","outcome":"evaluated","intents":0,"nodes":[{"node_id":"s1","status":"ok","known":false}]}]}'];
$workflowHistoryRead($historyAsha, 'series', $history(1, '/series'), 200);
$historyAsha->runtime = ['status' => 200, 'body' => '{"from":"2026-03-01T04:00:00Z","to":"2026-03-02T04:00:00Z","data":[]}'];
$workflowHistoryRead($historyAsha, 'series.hours', $history(1, '/series?hours=24'), 200);
$workflowHistoryRead($historyAsha, 'series.not-applied', $history(2, '/series'), 200);
$workflowHistoryRead($historyAsha, 'series.archived', $history(6, '/series'), 200);
foreach (['zero' => '?hours=0', 'large' => '?hours=169', 'text' => '?hours=six'] as $which => $query) {
    $workflowHistoryRead($historyAsha, "series.check.{$which}", $history(1, '/series'.$query), 422);
}
$workflowHistoryRead($historyAsha, 'series.geofence', $history(7, '/series'), 422);
$workflowHistoryRead($historyAsha, 'series.elsewhere', $history(8, '/series'), 404);
$historyAsha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$workflowHistoryRead($historyAsha, 'series.down', $history(1, '/series'), 503);
$historyVik->runtime = ['status' => 200, 'body' => '{"from":"2026-03-01T04:00:00Z","to":"2026-03-01T10:00:00Z","data":[]}'];
$workflowHistoryRead($historyVik, 'viewer.series', $history(1, '/series'), 200);

$historyAsha->runtime = ['status' => 200, 'body' => '{"data":[{"id":"12","operation_uuid":"00000000-0000-4000-8000-0000000a6312","source":{"device_uuid":"'.$pumpUuid.'","value":81},"outcome":"alert"},'
    .'{"id":"11","operation_uuid":"00000000-0000-4000-8000-0000000a6311","source":null},{"id":"10","operation_uuid":"00000000-0000-4000-8000-0000000a6311","source":{"device_uuid":"00000000-0000-4000-8000-0000000a6dff"}}],"next_before":"10"}'];
$workflowHistoryRead($historyAsha, 'timeline', $history(1, '/timeline'), 200);
$workflowHistoryRead($historyAsha, 'timeline.before', $history(1, '/timeline?before=12'), 200);
$historyAsha->runtime = ['status' => 200, 'body' => '{"data":[{"id":"9","operation_uuid":"00000000-0000-4000-8000-0000000a6318"}]}'];
$workflowHistoryRead($historyAsha, 'timeline.foreign', $history(1, '/timeline'), 404);
$historyAsha->runtime = ['status' => 200, 'body' => '{"data":[]}'];
$workflowHistoryRead($historyAsha, 'timeline.empty', $history(6, '/timeline'), 200);
foreach (['zero' => '?before=0', 'text' => '?before=x', 'huge' => '?before=9223372036854775808'] as $which => $query) {
    $workflowHistoryRead($historyAsha, "timeline.check.{$which}", $history(1, '/timeline'.$query), 422);
}
$workflowHistoryRead($historyAsha, 'timeline.geofence', $history(7, '/timeline'), 422);
$workflowHistoryRead($historyAsha, 'timeline.elsewhere', $history(8, '/timeline'), 404);

$historyAsha->runtime = ['status' => 200, 'body' => '{"data":{"id":"12","operation_uuid":"00000000-0000-4000-8000-0000000a6312","source":{"device_uuid":"'.$pumpUuid.'"},'
    .'"trace":[{"node_id":"s1","value":81},{"node_id":"al","fired":true},{"node_id":"al2"},{"node_id":"gone"}],"intent_ids":["hist-act-1","hist-act-2","hist-act-9","hist-act-5"]},"cursor":null}'];
$workflowHistoryRead($historyAsha, 'evaluation', $history(1, '/timeline/12'), 200);
$historyAsha->runtime = ['status' => 200, 'body' => '{"data":{"id":"7","operation_uuid":"00000000-0000-4000-8000-0000000a6311","trace":[],"intent_ids":[]}}'];
$workflowHistoryRead($historyAsha, 'evaluation.older', $history(1, '/timeline/7?before=3'), 200);
foreach (['zero' => '/timeline/0', 'text' => '/timeline/twelve', 'huge' => '/timeline/9223372036854775808'] as $which => $more) {
    $workflowHistoryRead($historyAsha, "evaluation.check.{$which}", $history(1, $more), 422);
}
$workflowHistoryRead($historyAsha, 'evaluation.geofence', $history(7, '/timeline/12'), 422);
$historyAsha->runtime = ['status' => 404, 'body' => '{"message":"Evaluation not found."}'];
$workflowHistoryRead($historyAsha, 'evaluation.unknown', $history(1, '/timeline/99'), 503);
$historyVik->runtime = ['status' => 200, 'body' => '{"data":[]}'];
$workflowHistoryRead($historyVik, 'viewer.timeline', $history(1, '/timeline'), 200);

$examples['workflow-history.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $workflowHistoryOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.automation_actions where id like 'hist-act-%';
    update public.automation_workflows set desired_deployment_uuid = null, applied_deployment_uuid = null, pending_operation_uuid = null where id between 986300 and 986399;
    delete from public.automation_deployments where automation_workflow_id between 986300 and 986399;
    delete from public.automation_workflows where id between 986300 and 986399;
    delete from public.device_configurations where id between 986300 and 986399;
    delete from public.device_profile_artifacts where id between 986300 and 986399;
    delete from public.device_profiles where id between 986300 and 986399;
    SQL);
