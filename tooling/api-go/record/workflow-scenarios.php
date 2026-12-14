<?php

declare(strict_types=1);

/*
 * An automation's scenarios (spec 041, Part 14c): listing, saving, deleting, running
 * them against the draft and reading their runs; and reconciling an uncertain command
 * an automation sent. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`workflow-scenarios.setup`), with ids from
 * 986400 and UUIDs from 00000000-0000-4000-8000-0000000a6400, and fixed times. The
 * runtime is faked. Turning automations off and on again are SQL steps in the order
 * (`workflow-scenarios.off`, `.on`). Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$scenariosSetup = <<<'SQL'
    do $$
    declare
        acme public.organizations := (select o from public.organizations o where o.slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        harbour_device public.devices := (select d from public.devices d where d.organization_id = (select id from public.organizations where slug = 'harbour-shop') order by d.id limit 1);
        pump_configuration bigint := (select id from public.device_configurations where device_id = (select id from public.devices where code = 'pump-01'
            and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')) order by id limit 1);
        harbour_configuration bigint;
        tank text;
    begin
        harbour_configuration := (select id from public.device_configurations where device_id = harbour_device.id order by id limit 1);
        tank := '{"schema_version":"automation-workflow.v2","organization_uuid":"' || acme.uuid || '","bindings":['
            || '{"role":"temp","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a64c1","generation":3,"parameter_uuid":"00000000-0000-4000-8000-0000000a64e1","data_type":"number","unit":"C"},'
            || '{"role":"running","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a64c1","generation":3,"parameter_uuid":"00000000-0000-4000-8000-0000000a64e2","data_type":"boolean","unit":""},'
            || '{"role":"mode","device_uuid":"' || pump.uuid || '","configuration_uuid":"00000000-0000-4000-8000-0000000a64c1","generation":3,"parameter_uuid":"00000000-0000-4000-8000-0000000a64e3","data_type":"string","unit":null},'
            || '{"role":"spare","device_uuid":"00000000-0000-4000-8000-0000000a6dff","configuration_uuid":"00000000-0000-4000-8000-0000000a64c9","generation":1,"parameter_uuid":"00000000-0000-4000-8000-0000000a64e9","data_type":"number","unit":"bar"}],'
            || '"nodes":[{"id":"s1","type":"source.parameter.v1","config":{"binding":"temp"}},{"id":"s2","type":"source.parameter.v1","config":{"binding":"running"}},'
            || '{"id":"s3","type":"source.parameter.v1","config":{"binding":"mode"}},{"id":"cmp","type":"compare.v1","config":{"operator":"gt","value":80}},'
            || '{"id":"al","type":"action.alert.v1","config":{"title":"Hot"}},{"id":"cmd","type":"action.command.v1","config":{}}],'
            || '"edges":[{"source":"s1","target":"cmp"},{"source":"cmp","target":"al"}]}';

        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
                layout_revision, created_at, updated_at) values
            (986401, '00000000-0000-4000-8000-0000000a6401', acme.id, 'Tank check', 5, tank::json, '{}', 'scenario-hash-1', 0, 'inactive', 0, '2026-03-01 08:00:00+00', '2026-03-01 08:00:00+00'),
            (986402, '00000000-0000-4000-8000-0000000a6402', acme.id, 'Gate fence', 1, '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '{}', 'scenario-hash-2', 0, 'inactive', 0, '2026-03-01 08:00:00+00', '2026-03-01 08:00:00+00'),
            (986403, '00000000-0000-4000-8000-0000000a6403', harbour, 'Harbour check', 1, tank::json, '{}', 'scenario-hash-3', 0, 'inactive', 0, '2026-03-01 08:00:00+00', '2026-03-01 08:00:00+00'),
            (986404, '00000000-0000-4000-8000-0000000a6404', acme.id, 'Other check', 1, tank::json, '{}', 'scenario-hash-4', 0, 'inactive', 0, '2026-03-01 08:00:00+00', '2026-03-01 08:00:00+00');

        insert into public.automation_scenarios (id, uuid, automation_workflow_id, name, revision, draft_revision, definition, updated_by, created_at, updated_at) values
            (986411, '00000000-0000-4000-8000-0000000a6411', 986401, 'Hot morning', 2, 5, ('{"steps":[{"label":"Warm","at_seconds":0,"device_uuid":"' || pump.uuid || '","readings":[{"binding":"temp","value":72.5,"quality":"good","age_seconds":0},{"binding":"running","value":true,"quality":"good","age_seconds":5}],"expected_actions":{},"expected_outputs":[]},'
                || '{"label":"Hot","at_seconds":60,"device_uuid":"' || pump.uuid || '","readings":[{"binding":"temp","value":85,"quality":"good","age_seconds":2},{"binding":"mode","value":"auto","quality":"bad","age_seconds":0}],"expected_actions":{"al":1},"expected_outputs":[{"node_id":"cmp","port":"out","known":true,"value":true},{"node_id":"s1","port":"out","known":true,"value":85},{"node_id":"al","port":"out","known":false,"value":null}]},'
                || '{"label":"Tick","at_seconds":120,"device_uuid":null,"readings":[],"expected_actions":{"al":0,"cmd":0},"expected_outputs":[{"node_id":"s3","port":"out","known":true,"value":"auto"}]}]}')::json,
                asha, '2026-03-02 08:00:00+00', '2026-03-03 08:00:00+00'),
            (986412, '00000000-0000-4000-8000-0000000a6412', 986401, 'Cold night', 1, 4, '{"steps":[{"label":"Tick","at_seconds":0,"device_uuid":null,"readings":[],"expected_actions":[],"expected_outputs":[]}]}', null, '2026-03-02 09:00:00+00', '2026-03-02 09:00:00+00'),
            (986413, '00000000-0000-4000-8000-0000000a6413', 986403, 'Harbour night', 1, 1, '{"steps":[{"label":"Tick","at_seconds":0,"device_uuid":null,"readings":[],"expected_actions":[],"expected_outputs":[]}]}', null, '2026-03-02 09:00:00+00', '2026-03-02 09:00:00+00'),
            (986414, '00000000-0000-4000-8000-0000000a6414', 986404, 'Elsewhere', 1, 1, '{"steps":[{"label":"Tick","at_seconds":0,"device_uuid":null,"readings":[],"expected_actions":[],"expected_outputs":[]}]}', null, '2026-03-02 09:00:00+00', '2026-03-02 09:00:00+00'),
            (986415, '00000000-0000-4000-8000-0000000a6415', 986401, 'Stale step', 1, 5, '{"steps":[{"label":"Gone","at_seconds":0,"device_uuid":null,"readings":[],"expected_actions":{"vanished":1},"expected_outputs":[]}]}', asha, '2026-03-02 10:00:00+00', '2026-03-02 10:00:00+00');

        insert into public.automation_scenario_runs (id, uuid, automation_scenario_id, scenario_revision, draft_revision, definition_hash, scenario, result, created_by, created_at) values
            (986421, '00000000-0000-4000-8000-0000000a6421', 986411, 1, 4, 'scenario-hash-0', '{"steps":[]}', '{"passed":false,"checks":[],"steps":[],"mode":"side-effect-free"}', asha, '2026-03-02 08:30:00'),
            (986422, '00000000-0000-4000-8000-0000000a6422', 986411, 2, 5, 'scenario-hash-1', '{"steps":{}}', '{"passed":true,"checks":{},"steps":[],"mode":"side-effect-free"}', null, '2026-03-03 08:30:00');

        insert into public.device_commands (id, uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, status, created_by, expires_at, created_at, updated_at) values
            (986431, '00000000-0000-4000-8000-0000000a6431', pump.id, pump_configuration, '00000000-0000-4000-8000-0000000a64e2', '00000000-0000-4000-8000-0000000a64f1', 'true', 'uncertain', asha, '2026-03-01 09:00:00+00', '2026-03-01 08:59:00+00', '2026-03-01 09:00:00+00'),
            (986432, '00000000-0000-4000-8000-0000000a6432', pump.id, pump_configuration, '00000000-0000-4000-8000-0000000a64e3', '00000000-0000-4000-8000-0000000a64f2', '"auto"', 'timed_out', asha, '2026-03-01 09:00:00+00', '2026-03-01 08:59:00+00', '2026-03-01 09:00:00+00'),
            (986433, '00000000-0000-4000-8000-0000000a6433', pump.id, pump_configuration, '00000000-0000-4000-8000-0000000a64e3', '00000000-0000-4000-8000-0000000a64f3', '"manual"', 'succeeded', asha, '2026-03-01 09:00:00+00', '2026-03-01 08:59:00+00', '2026-03-01 09:00:00+00'),
            (986434, '00000000-0000-4000-8000-0000000a6434', harbour_device.id, coalesce(harbour_configuration, pump_configuration), '00000000-0000-4000-8000-0000000a64e2', '00000000-0000-4000-8000-0000000a64f4', '1', 'uncertain', asha, '2026-03-01 09:00:00+00', '2026-03-01 08:59:00+00', '2026-03-01 09:00:00+00'),
            (986435, '00000000-0000-4000-8000-0000000a6435', pump.id, pump_configuration, '00000000-0000-4000-8000-0000000a64e1', '00000000-0000-4000-8000-0000000a64f5', '{"level":3}', 'uncertain', asha, '2026-03-01 09:00:00+00', '2026-03-01 08:59:00+00', '2026-03-01 09:00:00+00');
        insert into public.automation_command_targets (device_id, parameter_uuid, uncertain_command_uuid) values
            (pump.id, '00000000-0000-4000-8000-0000000a64e2', '00000000-0000-4000-8000-0000000a6431'),
            (pump.id, '00000000-0000-4000-8000-0000000a64e3', '00000000-0000-4000-8000-0000000a6499');

        insert into public.automation_settings (organization_id, enabled) values (acme.id, true)
            on conflict (organization_id) do update set enabled = true;
    end
    $$;
    SQL;
$app = $boot();
$scenariosSettings = DB::table('automation_settings')->where('organization_id', $acme->getKey())->first();
DB::unprepared($scenariosSetup);
$examples['workflow-scenarios.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $scenariosSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$scenariosOrder = [];
$scenarioSend = static function (object $who, string $name, string $method, string $path, int $status, ?array $body = null) use (&$scenariosOrder, $expect): void {
    $expect($who->send("workflow-scenarios.{$name}", $method, $path, $body), $status, "workflow-scenarios.{$name}");
    $scenariosOrder[] = "workflow-scenarios.{$name}";
};
$scenarioSql = static function (string $name, string $sql) use (&$scenariosOrder, &$examples, $boot): void {
    $boot();
    DB::unprepared($sql);
    $examples["workflow-scenarios.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $scenariosOrder[] = "workflow-scenarios.{$name}";
};
$acmeFlows = '/api/v1/organizations/'.$acme->uuid.'/workflows';
$scenarioFlow = static fn (int $n, string $more = ''): string => $acmeFlows.'/00000000-0000-4000-8000-0000000a64'.str_pad((string) $n, 2, '0', STR_PAD_LEFT).$more;
$scenarioPath = static fn (int $flow, int $scenario, string $more = ''): string => $scenarioFlow($flow, '/scenarios/00000000-0000-4000-8000-0000000a64'.$scenario.$more);
$pumpForScenarios = (string) DB::table('devices')->where('code', 'pump-01')->where('organization_id', $acme->getKey())->value('uuid');
$reconcile = static fn (string $command): string => $acmeFlows.'/dag/commands/'.$command.'/reconcile';

$scenariosGuest = $browser();
$scenarioSend($scenariosGuest, 'index.guest', 'GET', $scenarioFlow(1, '/scenarios'), 401);

$scenariosNora = $browser();
$scenariosNora->signIn('workflow-scenarios.login.nobody', $nobody->email);
$scenarioSend($scenariosNora, 'nobody.index', 'GET', $scenarioFlow(1, '/scenarios'), 403);
$scenarioSend($scenariosNora, 'nobody.reconcile', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 403, ['note' => 'Checked on site today.', 'confirmed' => true]);

$scenariosVik = $browser();
$scenariosVik->signIn('workflow-scenarios.login.viewer', $viewer->email);
$scenarioSend($scenariosVik, 'viewer.index', 'GET', $scenarioFlow(1, '/scenarios'), 200);
$scenarioSend($scenariosVik, 'viewer.history', 'GET', $scenarioPath(1, 11, '/runs'), 200);
$scenarioSend($scenariosVik, 'viewer.save', 'POST', $scenarioFlow(1, '/scenarios'), 403, ['name' => 'No', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => []]]);
$scenarioSend($scenariosVik, 'viewer.run', 'POST', $scenarioPath(1, 11, '/runs'), 403, ['revision' => 2, 'draft_revision' => 5]);
$scenarioSend($scenariosVik, 'viewer.reconcile', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 403, ['note' => 'Checked on site today.', 'confirmed' => true]);

$scenariosAsha = $browser();
$scenariosAsha->signIn('workflow-scenarios.login.admin', $admin->email);
$scenarioSend($scenariosAsha, 'index', 'GET', $scenarioFlow(1, '/scenarios'), 200);
$scenarioSend($scenariosAsha, 'index.empty', 'GET', $scenarioFlow(4, '/scenarios'), 200);
$scenarioSend($scenariosAsha, 'index.geofence', 'GET', $scenarioFlow(2, '/scenarios'), 422);
$scenarioSend($scenariosAsha, 'index.elsewhere', 'GET', $scenarioFlow(3, '/scenarios'), 404);
$scenarioSend($scenariosAsha, 'history', 'GET', $scenarioPath(1, 11, '/runs'), 200);
$scenarioSend($scenariosAsha, 'history.none', 'GET', $scenarioPath(1, 12, '/runs'), 200);
$scenarioSend($scenariosAsha, 'history.other-workflow', 'GET', $scenarioPath(1, 14, '/runs'), 404);
$scenarioSend($scenariosAsha, 'history.unknown', 'GET', $scenarioPath(1, 99, '/runs'), 404);

// Saving: a new scenario, then checks, then an edit.
$hot = ['steps' => [
    ['label' => 'Start', 'at_seconds' => 0, 'device_uuid' => $pumpForScenarios, 'readings' => [['binding' => 'temp', 'value' => 20, 'quality' => 'good', 'age_seconds' => 0]],
        'expected_actions' => new stdClass, 'expected_outputs' => []],
    ['label' => 'Later', 'at_seconds' => 30, 'device_uuid' => null, 'readings' => [], 'expected_actions' => ['al' => 0], 'expected_outputs' => [['node_id' => 'cmp', 'port' => 'out', 'known' => false, 'value' => null]]],
]];
$scenarioSend($scenariosAsha, 'save.new', 'POST', $scenarioFlow(1, '/scenarios'), 201, ['name' => 'Startup', 'draft_revision' => 5, 'revision' => 0, 'definition' => $hot]);
$examples['workflow-scenarios.save.new']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['workflow-scenarios.save.new']['generated'] = ['data.uuid'];
$examples['workflow-scenarios.save.new']['numbered'] = ['data.id'];
// Second precision: the scenario edited next could share its time with this one, and
// the list's order with it. It is set back so the order is certain.
$scenarioSql('backdate', "update public.automation_scenarios set created_at = '2026-03-05 08:07:00+00', updated_at = '2026-03-05 08:07:00+00' where id < 986400;");
$step = static fn (array $change): array => ['steps' => [array_replace(['label' => 'One', 'at_seconds' => 0, 'device_uuid' => null, 'readings' => [], 'expected_actions' => [], 'expected_outputs' => []], $change)]];
foreach ([
    'missing' => [],
    'name-long' => ['name' => str_repeat('n', 121), 'draft_revision' => 5, 'revision' => 0, 'definition' => $step([])],
    'definition-keys' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => [], 'extra' => 1]],
    'steps-empty' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => []]],
    'step-fields' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => [['label' => '', 'at_seconds' => -1, 'device_uuid' => 'pump',
        'readings' => [['binding' => 'temp', 'quality' => 'fine', 'age_seconds' => 'x']], 'expected_actions' => ['al' => 101], 'expected_outputs' => [['node_id' => 'cmp', 'known' => 'maybe']], 'extra' => 1]]]],
    'first-not-zero' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['at_seconds' => 5])],
    'not-increasing' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => [$step([])['steps'][0], array_replace($step([])['steps'][0], ['label' => 'Two', 'at_seconds' => 0])]]],
    'action-gone' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['expected_actions' => ['cmp' => 1]])],
    'action-list' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['expected_actions' => [1]])],
    'output-gone' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['expected_outputs' => [['node_id' => 'nope', 'port' => 'out', 'known' => false, 'value' => null]]])],
    'output-not-scalar' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['expected_outputs' => [['node_id' => 'cmp', 'port' => 'out', 'known' => true, 'value' => [1]]]])],
    'device-unbound' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => '00000000-0000-4000-8000-0000000a64aa'])],
    'clock-readings' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['readings' => [['binding' => 'temp', 'value' => 1, 'quality' => 'good', 'age_seconds' => 0]]])],
    'reading-unbound' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => $pumpForScenarios, 'readings' => [['binding' => 'spare', 'value' => 1, 'quality' => 'good', 'age_seconds' => 0]]])],
    'reading-twice' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => $pumpForScenarios, 'readings' => [
        ['binding' => 'temp', 'value' => 1, 'quality' => 'good', 'age_seconds' => 0], ['binding' => 'temp', 'value' => 2, 'quality' => 'good', 'age_seconds' => 0]]])],
    'reading-type' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => $pumpForScenarios, 'readings' => [['binding' => 'running', 'value' => 'yes', 'quality' => 'good', 'age_seconds' => 0]]])],
    'reading-number' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => $pumpForScenarios, 'readings' => [['binding' => 'temp', 'value' => '20', 'quality' => 'good', 'age_seconds' => 0]]])],
    'reading-long' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step(['device_uuid' => $pumpForScenarios, 'readings' => [['binding' => 'mode', 'value' => str_repeat('m', 1025), 'quality' => 'good', 'age_seconds' => 0]]])],
    'too-large' => ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => ['steps' => array_fill(0, 3, ['label' => str_repeat('l', 100), 'at_seconds' => 0, 'device_uuid' => null, 'readings' => [], 'expected_actions' => [],
        'expected_outputs' => array_fill(0, 100, ['node_id' => 'cmp', 'port' => 'out', 'known' => false, 'value' => str_repeat('v', 1000)])])]],
] as $which => $body) {
    $scenarioSend($scenariosAsha, "save.check.{$which}", 'POST', $scenarioFlow(1, '/scenarios'), 422, $body);
}
$scenarioSend($scenariosAsha, 'save.stale-draft', 'POST', $scenarioFlow(1, '/scenarios'), 409, ['name' => 'X', 'draft_revision' => 4, 'revision' => 0, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.text-draft', 'POST', $scenarioFlow(1, '/scenarios'), 409, ['name' => 'X', 'draft_revision' => '5', 'revision' => 0, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.new-revision', 'POST', $scenarioFlow(1, '/scenarios'), 409, ['name' => 'X', 'draft_revision' => 5, 'revision' => 1, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.geofence', 'POST', $scenarioFlow(2, '/scenarios'), 422, ['name' => 'X', 'draft_revision' => 1, 'revision' => 0, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.elsewhere', 'POST', $scenarioFlow(3, '/scenarios'), 404, ['name' => 'X', 'draft_revision' => 1, 'revision' => 0, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.edit', 'PUT', $scenarioPath(1, 12), 200, ['name' => 'Cold night, edited', 'draft_revision' => 5, 'revision' => 1, 'definition' => $step(['label' => 'Edited'])]);
$examples['workflow-scenarios.save.edit']['moments'] = ['data.updated_at'];
$scenarioSend($scenariosAsha, 'save.edit.stale', 'PUT', $scenarioPath(1, 12), 409, ['name' => 'Again', 'draft_revision' => 5, 'revision' => 1, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'save.edit.other-workflow', 'PUT', $scenarioPath(1, 14), 404, ['name' => 'Again', 'draft_revision' => 5, 'revision' => 1, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'index.after', 'GET', $scenarioFlow(1, '/scenarios'), 200);
$examples['workflow-scenarios.index.after']['moments'] = ['data.0.updated_at'];
$examples['workflow-scenarios.index.after']['generated'] = ['data.1.uuid'];
$examples['workflow-scenarios.index.after']['numbered'] = ['data.1.id'];

// Running: the simulator's answer checked against each step.
$scenariosAsha->runtime = ['status' => 200, 'body' => json_encode(['steps' => [
    ['trace' => [['node_id' => 's1', 'outputs' => ['out' => ['known' => true, 'value' => 72.5]]]], 'intents' => [], 'trace_truncated' => false],
    ['trace' => [['node_id' => 'cmp', 'outputs' => ['out' => ['known' => true, 'value' => true]]], ['node_id' => 's1', 'outputs' => ['out' => ['known' => true, 'value' => 85.0]]],
        ['node_id' => 'al', 'outputs' => []]], 'intents' => [['node_id' => 'al'], ['node_id' => 'extra']], 'trace_truncated' => false],
    ['trace' => [['node_id' => 's3', 'outputs' => ['out' => ['known' => true, 'value' => 'manual']]]], 'intents' => [['node_id' => 'cmd']], 'trace_truncated' => true],
], 'extra' => 1])];
$scenarioSend($scenariosAsha, 'run', 'POST', $scenarioPath(1, 11, '/runs'), 200, ['revision' => 2, 'draft_revision' => 5]);
$examples['workflow-scenarios.run']['moments'] = ['data.created_at'];
$examples['workflow-scenarios.run']['generated'] = ['data.uuid'];
$examples['workflow-scenarios.run']['runtime']['request']['generated'] = ['steps.0.event.event_id', 'steps.1.event.event_id'];
$scenariosAsha->runtime = ['status' => 200, 'body' => '{"steps":[{"trace":[],"intents":[],"trace_truncated":false}]}'];
$scenarioSend($scenariosAsha, 'run.short', 'POST', $scenarioPath(1, 11, '/runs'), 200, ['revision' => 2, 'draft_revision' => 5]);
$examples['workflow-scenarios.run.short']['moments'] = ['data.created_at'];
$examples['workflow-scenarios.run.short']['generated'] = ['data.uuid'];
$examples['workflow-scenarios.run.short']['runtime']['request']['generated'] = ['steps.0.event.event_id', 'steps.1.event.event_id'];
$scenariosAsha->runtime = ['status' => 200, 'body' => '[]'];
$scenarioSend($scenariosAsha, 'run.nothing', 'POST', $scenarioPath(1, 12, '/runs'), 200, ['revision' => 2, 'draft_revision' => 5]);
$examples['workflow-scenarios.run.nothing']['moments'] = ['data.created_at'];
$examples['workflow-scenarios.run.nothing']['generated'] = ['data.uuid'];
$scenarioSend($scenariosAsha, 'run.stale', 'POST', $scenarioPath(1, 11, '/runs'), 409, ['revision' => 1, 'draft_revision' => 5]);
$scenarioSend($scenariosAsha, 'run.check', 'POST', $scenarioPath(1, 11, '/runs'), 422, ['revision' => 0]);
$scenarioSend($scenariosAsha, 'run.stale-step', 'POST', $scenarioPath(1, 15, '/runs'), 422, ['revision' => 1, 'draft_revision' => 5]);
$scenariosAsha->runtime = ['status' => 503, 'body' => '{"message":"The rules engine is starting."}'];
$scenarioSend($scenariosAsha, 'run.down', 'POST', $scenarioPath(1, 11, '/runs'), 503, ['revision' => 2, 'draft_revision' => 5]);
$examples['workflow-scenarios.run.down']['runtime']['request']['generated'] = ['steps.0.event.event_id', 'steps.1.event.event_id'];
// Runs are listed by id: the fixtures first, then the two made here, their times set
// to a fixed one (stored without a zone, they are answered as they are stored).
$scenarioSql('runs-backdate', "update public.automation_scenario_runs set created_at = '2026-03-04 08:00:00' where id < 986400;");
$scenarioSend($scenariosAsha, 'history.after', 'GET', $scenarioPath(1, 11, '/runs'), 200);
$examples['workflow-scenarios.history.after']['generated'] = ['data.2.uuid', 'data.3.uuid'];
$examples['workflow-scenarios.history.after']['numbered'] = ['data.2.id', 'data.3.id'];

// Deleting.
$scenarioSend($scenariosAsha, 'destroy.stale', 'DELETE', $scenarioPath(1, 12), 409, ['revision' => 1]);
$scenarioSend($scenariosAsha, 'destroy.check', 'DELETE', $scenarioPath(1, 12), 422, ['revision' => 0]);
$scenarioSend($scenariosAsha, 'destroy', 'DELETE', $scenarioPath(1, 12), 200, ['revision' => 2]);
$scenarioSend($scenariosAsha, 'destroy.again', 'DELETE', $scenarioPath(1, 12), 404, ['revision' => 2]);

// With automations off, scenarios can be read but not saved or run.
$scenarioSql('off', "update public.automation_settings set enabled = false where organization_id = (select id from public.organizations where slug = 'acme-manufacturing');");
$scenarioSend($scenariosAsha, 'off.index', 'GET', $scenarioFlow(1, '/scenarios'), 200);
$examples['workflow-scenarios.off.index']['generated'] = ['data.0.uuid'];
$examples['workflow-scenarios.off.index']['numbered'] = ['data.0.id'];
$scenarioSend($scenariosAsha, 'off.save', 'POST', $scenarioFlow(1, '/scenarios'), 403, ['name' => 'X', 'draft_revision' => 5, 'revision' => 0, 'definition' => $step([])]);
$scenarioSend($scenariosAsha, 'off.run', 'POST', $scenarioPath(1, 11, '/runs'), 403, ['revision' => 2, 'draft_revision' => 5]);
$scenarioSend($scenariosAsha, 'off.destroy', 'DELETE', $scenarioPath(1, 11), 403, ['revision' => 2]);
$scenarioSql('on', "update public.automation_settings set enabled = true where organization_id = (select id from public.organizations where slug = 'acme-manufacturing');");

// Reconciling a command the automation is unsure of.
$note = ['note' => 'Checked on site today.', 'confirmed' => true];
foreach (['missing' => [], 'short' => ['note' => 'Too short', 'confirmed' => true], 'unconfirmed' => ['note' => 'Checked on site today.', 'confirmed' => false]] as $which => $body) {
    $scenarioSend($scenariosAsha, "reconcile.check.{$which}", 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 422, $body);
}
$scenarioSend($scenariosAsha, 'reconcile.unknown', 'POST', $reconcile('00000000-0000-4000-8000-0000000a64ff'), 404, $note);
$scenarioSend($scenariosAsha, 'reconcile.elsewhere', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6434'), 404, $note);
$scenarioSend($scenariosAsha, 'reconcile.settled', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6433'), 409, $note);
$scenariosAsha->runtime = ['status' => 200, 'body' => '{"already_at_target":false,"current_value":false}'];
$scenarioSend($scenariosAsha, 'reconcile.not-there', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 409, $note);
$scenariosAsha->runtime = ['status' => 503, 'body' => '{"message":"The device runtime is unavailable."}'];
$scenarioSend($scenariosAsha, 'reconcile.down', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6435'), 503, $note);
$scenariosAsha->runtime = ['status' => 200, 'body' => '{"already_at_target":true}'];
$scenarioSend($scenariosAsha, 'reconcile', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 200, $note);
$scenarioSend($scenariosAsha, 'reconcile.timed-out', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6432'), 200, ['note' => '  Mode set by hand on site.  ', 'confirmed' => 'yes']);
$scenarioSend($scenariosAsha, 'reconcile.again', 'POST', $reconcile('00000000-0000-4000-8000-0000000a6431'), 200, ['note' => 'Second look, still fine.', 'confirmed' => 1]);

$examples['workflow-scenarios.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $scenariosOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$scenariosEffects = <<<'SQL'
    select json_build_object(
        'scenarios', (select json_agg(json_build_object('name', s.name, 'workflow', s.automation_workflow_id, 'revision', s.revision, 'draft_revision', s.draft_revision,
            'definition', s.definition::text, 'by', u.email, 'touched', s.updated_at > '2026-04-01') order by s.name)
            from public.automation_scenarios s left join public.users u on u.id = s.updated_by where s.automation_workflow_id between 986400 and 986499),
        'runs', (select json_agg(json_build_object('scenario', r.automation_scenario_id, 'scenario_revision', r.scenario_revision, 'draft_revision', r.draft_revision,
            'definition_hash', r.definition_hash, 'scenario', r.scenario::text, 'result', r.result::text, 'by', u.email, 'recent', r.created_at > '2026-04-01') order by r.automation_scenario_id, r.id)
            from public.automation_scenario_runs r left join public.users u on u.id = r.created_by
            join public.automation_scenarios s on s.id = r.automation_scenario_id where s.automation_workflow_id between 986400 and 986499),
        'reconciliations', (select json_agg(json_build_object('command', c.command_uuid, 'by', u.email, 'note', c.note, 'recent', c.created_at > '2026-04-01') order by c.command_uuid)
            from public.automation_command_reconciliations c join public.users u on u.id = c.user_id where c.command_uuid::text like '00000000-0000-4000-8000-0000000a64%'),
        'targets', (select json_agg(json_build_object('parameter', t.parameter_uuid, 'uncertain', t.uncertain_command_uuid) order by t.parameter_uuid)
            from public.automation_command_targets t where t.parameter_uuid::text like '00000000-0000-4000-8000-0000000a64%'),
        'commands', (select json_agg(json_build_object('command', c.uuid, 'status', c.status) order by c.id) from public.device_commands c where c.id between 986400 and 986499),
        'activity', (select json_agg(json_build_object('event', l.event, 'by', u.email, 'subject', l.subject_uuid, 'organization', l.organization_id is not null,
            'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id where l.subject_uuid::text like '00000000-0000-4000-8000-0000000a64%')
    )::text as effects
    SQL;
$app = $boot();
$examples['workflow-scenarios.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $scenariosEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($scenariosEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Put back what was there.
DB::unprepared(<<<'SQL'
    delete from public.activity_log where subject_uuid::text like '00000000-0000-4000-8000-0000000a64%';
    delete from public.automation_command_reconciliations where command_uuid::text like '00000000-0000-4000-8000-0000000a64%';
    delete from public.automation_command_targets where parameter_uuid::text like '00000000-0000-4000-8000-0000000a64%';
    delete from public.device_commands where id between 986400 and 986499;
    delete from public.automation_scenario_runs where automation_scenario_id in (select id from public.automation_scenarios where automation_workflow_id between 986400 and 986499);
    delete from public.automation_scenarios where automation_workflow_id between 986400 and 986499;
    delete from public.automation_workflows where id between 986400 and 986499;
    SQL);
if ($scenariosSettings === null) {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->delete();
} else {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->update(['enabled' => $scenariosSettings->enabled]);
}
