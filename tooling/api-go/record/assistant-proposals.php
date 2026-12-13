<?php

declare(strict_types=1);

/*
 * A profile assistant's proposals (spec 041, T077, Part 12l-4): one section of the draft
 * proposed, checked against a trial write, then approved and saved, or dismissed, and
 * the assistant asked to continue. Run by record-examples.php, in its scope; it leaves
 * the tables as it found them.
 *
 * `assistant-proposals.setup` is the SQL both builds start from; the requests are listed
 * in `assistant-proposals.order` (an `SQL` example in it is run there), and
 * `assistant-proposals.effects` is what they changed.
 */

$proposalsEnv = static function (array $variables): void {
    foreach ($variables as $variable => $value) {
        if ($value === null) {
            putenv($variable);
            unset($_ENV[$variable], $_SERVER[$variable]);

            continue;
        }
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$proposalsEnv([
    'IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true',
    'IOT_ASSISTANT_PROVIDER' => 'openai', 'IOT_ASSISTANT_MODEL' => '',
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5', 'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => '',
    'QUEUE_CONNECTION' => 'database',
]);
$app = $boot();
$proposalsJobs = (int) DB::table('jobs')->max('id');

// A pump profile at draft 3 (a flow and a pressure in group main, a derived total with
// no calculation yet), an archived one and a valve at draft 1. Conversations: p1 makes a
// profile, p2 edits the pump, p3 is Help's, p4 has a reply running, p5 edits the
// archived profile, p6 is the member's, p7 cites a source, p8 edits the valve and its
// provider conversation waits for an approval.
$proposalsSetup = <<<'SQL'
delete from public.assistant_events where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_proposals where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_sources where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_conversations where id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_budgets;
do $$
declare
    acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
    asha bigint := (select id from public.users where email = 'admin@example.test');
    vik bigint := (select id from public.users where email = 'viewer@example.test');
begin
    insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_by, updated_by, created_at, updated_at) values
        (988001, 'b5c0ffee-0000-4000-8000-000000008801', acme, 'pump-988', 'Pump 988', 'draft', 0, 3, asha, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        (988002, 'b5c0ffee-0000-4000-8000-000000008802', acme, 'old-988', 'Old 988', 'archived', 0, 1, asha, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        (988003, 'b5c0ffee-0000-4000-8000-000000008803', acme, 'valve-988', 'Valve 988', 'draft', 0, 1, asha, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.profile_parameter_groups (id, uuid, device_profile_id, code, label, sort_order, created_at, updated_at) values
        (988011, 'b5c0ffee-0000-4000-8000-000000008811', 988001, 'main', 'Main', 1, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.profile_parameters (id, uuid, device_profile_id, parameter_group_id, key, label, kind, data_type, unit, reports_state, accepts_command, sort_order, created_at, updated_at) values
        (988021, 'b5c0ffee-0000-4000-8000-000000008821', 988001, 988011, 'flow', 'Flow', 'measurement', 'number', 'L/min', true, false, 1, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        (988022, 'b5c0ffee-0000-4000-8000-000000008822', 988001, 988011, 'pressure', 'Pressure', 'measurement', 'number', 'bar', true, false, 2, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        (988023, 'b5c0ffee-0000-4000-8000-000000008823', 988001, null, 'total', 'Total', 'derived', 'number', null, true, false, 3, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088e1', 'user', asha, 'Valve', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.agent_conversation_messages (id, conversation_id, agent, role, content, attachments, usage, meta, steps, status, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088e2', 'b5c0ffee-0000-4000-8000-0000000088e1', 'App\Domain\Assistant\Agents\ProfileAssistant', 'assistant', '', '[]', '[]', '[]',
            '[{"tool_calls":[{"id":"call_9","name":"propose_section","arguments":{"section":"groups"},"approval_reason":"Changes the draft"}]}]',
            'paused', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.assistant_conversations (id, organization_id, user_id, device_profile_id, sdk_conversation_id, title, scope, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088c1', acme, asha, null, null, 'New profile', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c2', acme, asha, 988001, null, 'Pump 988', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c3', acme, asha, null, null, 'Help conversation', 'help', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c4', acme, asha, 988001, null, 'Pump 988 again', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c5', acme, asha, 988002, null, 'Old 988', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c6', acme, vik, null, null, 'New profile', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c7', acme, asha, 988001, null, 'Pump datasheet', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088c8', acme, asha, 988003, 'b5c0ffee-0000-4000-8000-0000000088e1', 'Valve 988', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.assistant_runs (id, conversation_id, request_id, prompt, source_ids, status, reserved_usd, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088b4', 'b5c0ffee-0000-4000-8000-0000000088c4', 'b5c0ffee-0000-4000-8000-0000000088f4', 'Add a pressure', '[]', 'running', 0, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, pages, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088d7', 'b5c0ffee-0000-4000-8000-0000000088c7', 'pump.pdf', 'application/pdf', 'assistant/b5c0ffee-0000-4000-8000-0000000088c7/pump.pdf', 1200, repeat('f', 64), 2, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    -- a1 waits with an issue to resolve, a2 was dismissed, a3 was superseded, a4 is in
    -- Help, a5 a valve group the provider waits on.
    insert into public.assistant_proposals (id, conversation_id, section, status, summary, draft_revision, content_hash, changes, before, evidence, diagnostics, result, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000088a1', 'b5c0ffee-0000-4000-8000-0000000088c2', 'identity', 'pending', 'Rename the pump', 3, repeat('1', 64),
            '[{"operation":"upsert","values":{"code":"pump-988","name":"Pump"}}]', '[]', '[]',
            '[{"code":"assistant.unresolved","message":"Which name?","pointer":"name","blocking":true}]', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088a2', 'b5c0ffee-0000-4000-8000-0000000088c2', 'groups', 'dismissed', 'Rename main', 3, repeat('2', 64), '[]', '[]', '[]', '[]', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088a3', 'b5c0ffee-0000-4000-8000-0000000088c2', 'parameters', 'superseded', 'Old idea', 3, repeat('3', 64), '[]', '[]', '[]', '[]', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088a4', 'b5c0ffee-0000-4000-8000-0000000088c3', 'automation', 'pending', 'Alert', 1, repeat('4', 64), '[]', '[]', null, null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000088a5', 'b5c0ffee-0000-4000-8000-0000000088c8', 'groups', 'pending', 'Add a group', 1, repeat('5', 64),
            '[{"operation":"upsert","values":{"code":"extra","label":"Extra"}}]', '[]', '[]', '[]', null, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
end $$;
SQL;
DB::unprepared($proposalsSetup);
$examples['assistant-proposals.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $proposalsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$proposalsOrder = [];
$proposalsBase = '/api/v1/organizations/'.$acme->uuid.'/assistant/conversations/b5c0ffee-0000-4000-8000-0000000088c';
$proposalsId = static fn (string $n): string => 'b5c0ffee-0000-4000-8000-0000000088'.$n;
// A proposal or reply made just now has an id made while answering and the time it
// was made; a profile made just now, its UUID.
$proposalsMarks = static function (string $name) use (&$examples): void {
    $data = $examples[$name]['response']['body']->data ?? null;
    $generated = [];
    $moments = [];
    if (is_object($data) && isset($data->id) && ! str_starts_with((string) $data->id, 'b5c0ffee')) {
        $generated[] = 'data.id';
    }
    if (is_object($data) && isset($data->created_at) && str_starts_with((string) $data->created_at, now()->format('Y-m-d'))) {
        $moments[] = 'data.created_at';
    }
    if (is_object($data) && is_object($data->run ?? null)) {
        $generated[] = 'data.run.id';
        $moments[] = 'data.run.created_at';
    }
    if (is_object($data) && is_object($data->result ?? null) && ! str_starts_with((string) ($data->result->profile_uuid ?? ''), 'b5c0ffee')) {
        $generated[] = 'data.result.profile_uuid';
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    if ($moments !== []) {
        $examples[$name]['moments'] = $moments;
    }
};
$proposalsSend = static function ($browser, string $name, string $path, array $body, int $status, string $what)
    use (&$proposalsOrder, $expect, $proposalsMarks, $proposalsBase): void {
    $response = $browser->send("assistant-proposals.{$name}", 'POST', $proposalsBase.$path, $body);
    $expect($response, $status, $what);
    $proposalsMarks("assistant-proposals.{$name}");
    $proposalsOrder[] = "assistant-proposals.{$name}";
};
$proposalsSql = static function (string $name, string $sql) use (&$examples, &$proposalsOrder): void {
    DB::unprepared($sql);
    $examples["assistant-proposals.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $proposalsOrder[] = "assistant-proposals.{$name}";
};
// A reply queued by a decision has ended, so the next decision may queue another.
$proposalsSettle = "update public.assistant_runs set status = 'completed', reserved_usd = 0 where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%' and status = 'queued'";
$proposalsData = static function (string $name) use (&$examples): object {
    return $examples["assistant-proposals.{$name}"]['response']['body']->data;
};

$proposalsAsha = $browser();
$proposalsAsha->signIn('assistant-proposals.login.admin', $admin->email);
$proposalsOrder[] = 'assistant-proposals.login.admin.csrf-cookie';
$proposalsOrder[] = 'assistant-proposals.login.admin';

$proposalsFlow = $proposalsId('21');
$proposalsParameters = static fn (string $label): array => ['section' => 'parameters', 'summary' => 'Add a temperature, retitle the flow and drop the pressure', 'changes' => [
    ['operation' => 'upsert', 'values' => ['key' => 'temperature', 'label' => 'Temperature', 'kind' => 'measurement', 'data_type' => 'number', 'unit' => '°C', 'display_config' => [['precision' => 1]]]],
    ['operation' => 'upsert', 'uuid' => $proposalsFlow, 'values' => ['key' => 'flow', 'label' => $label, 'kind' => 'measurement', 'data_type' => 'number', 'unit' => 'L/min', 'parameter_group_uuid' => 'b5c0ffee-0000-4000-8000-000000008811']],
    ['operation' => 'remove', 'uuid' => $proposalsId('22'), 'values' => []],
], 'evidence' => [['field' => 'parameters.temperature.unit', 'origin' => 'user_stated', 'note' => 'Celsius']]];

// What may be proposed, and where.
$proposalsSend($proposalsAsha, 'preview.automation', '3/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []]]], 422, 'a proposal in a Help conversation');
$proposalsSend($proposalsAsha, 'preview.busy', '4/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []]]], 409, 'a proposal while a reply runs');
$proposalsSend($proposalsAsha, 'preview.archived', '5/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []]]], 422, 'a proposal for an archived profile');
$proposalsSend($proposalsAsha, 'preview.invalid', '2/proposals', ['section' => 'alarms', 'summary' => str_repeat('s', 256), 'changes' => [],
    'evidence' => [['origin' => 'guess', 'source_id' => 'nope', 'note' => str_repeat('n', 1001)]]], 422, 'a proposal with every field wrong');
$proposalsSend($proposalsAsha, 'preview.unknown-source', '7/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['code' => 'a', 'label' => 'A']]],
    'evidence' => [['field' => 'code', 'origin' => 'source', 'source_id' => $proposalsId('d2')]]], 422, 'evidence citing a source of no conversation');
$proposalsSend($proposalsAsha, 'preview.no-identity', '1/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []]]], 422, 'a section before the identity');
$proposalsSend($proposalsAsha, 'preview.identity.two', '1/proposals', ['section' => 'identity', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []], ['operation' => 'upsert', 'values' => []]]], 422, 'an identity of two changes');
$proposalsSend($proposalsAsha, 'preview.envelope', '2/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'swap', 'uuid' => 'nope']]], 422, 'a change with a wrong envelope');
$proposalsSend($proposalsAsha, 'preview.remove-unnamed', '2/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'remove', 'values' => []]]], 422, 'a removal naming nothing');
$proposalsSend($proposalsAsha, 'preview.unsupported', '2/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['code' => 'a', 'colour' => 'red', 'draft_revision' => 3]]]], 422, 'fields a group has not');
$proposalsSend($proposalsAsha, 'preview.calculation.unsupported', '2/proposals', ['section' => 'calculations', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['calculation' => []]]]], 422, 'a calculation nested the wrong way');
$proposalsSend($proposalsAsha, 'preview.parameter.invalid', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['key' => '1st', 'kind' => 'gauge']]]], 422, 'a parameter missing what one needs');
$proposalsSend($proposalsAsha, 'preview.parameter.configuration', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['key' => 'mode', 'label' => 'Mode', 'kind' => 'state', 'data_type' => 'enum']]]], 422, 'an enum with no values');
$proposalsSend($proposalsAsha, 'preview.parameter.list', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['key' => 'mode', 'label' => 'Mode', 'kind' => 'state', 'data_type' => 'number',
    'validation_logic' => [['engine' => 'json_logic'], ['engine' => 'json_logic']]]]]], 422, 'two settings in a list');
$proposalsSend($proposalsAsha, 'preview.parameter.commandable', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['key' => 'speed', 'label' => 'Speed', 'kind' => 'measurement', 'data_type' => 'number', 'accepts_command' => true]]]], 422, 'a commandable measurement');
$proposalsSend($proposalsAsha, 'preview.calculation.neither', '2/proposals', ['section' => 'calculations', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['engine' => 'json_logic', 'expression' => ['var' => 'f'], 'inputs' => [['parameter_uuid' => $proposalsFlow, 'alias' => 'f']]]]]], 422, 'a calculation with no output');
$proposalsSend($proposalsAsha, 'preview.calculation.both', '2/proposals', ['section' => 'calculations', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'uuid' => $proposalsId('23'), 'values' => ['output' => ['key' => 'x', 'label' => 'X', 'data_type' => 'number'], 'engine' => 'json_logic', 'expression' => ['var' => 'f'], 'inputs' => [['parameter_uuid' => $proposalsFlow, 'alias' => 'f']]]]]], 422, 'a calculation with an output and a new one');
$proposalsSend($proposalsAsha, 'preview.parameter.unknown-group', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['key' => 'level', 'label' => 'Level', 'kind' => 'measurement', 'data_type' => 'number', 'parameter_group_uuid' => $proposalsId('ff')]]]], 404, 'a parameter in a group the profile has not');
$proposalsSend($proposalsAsha, 'preview.parameter.unknown', '2/proposals', ['section' => 'parameters', 'summary' => 'x', 'changes' => [['operation' => 'remove', 'uuid' => $proposalsId('fe'), 'values' => []]]], 404, 'removing a parameter the profile has not');

// Proposed: checked against a trial write that leaves the draft as it was; the same
// section again supersedes the first.
$proposalsSend($proposalsAsha, 'preview.parameters', '2/proposals', $proposalsParameters('Flow rate'), 201, 'a parameters proposal');
$proposalsSend($proposalsAsha, 'preview.parameters.again', '2/proposals', $proposalsParameters('Flow'), 201, 'the same section again');
$proposalsSend($proposalsAsha, 'preview.groups', '2/proposals', ['section' => 'groups', 'summary' => 'Add a group and retitle main', 'changes' => [
    ['operation' => 'upsert', 'values' => ['code' => 'extra', 'label' => 'Extra', 'sort_order' => 2]],
    ['operation' => 'upsert', 'uuid' => 'b5c0ffee-0000-4000-8000-000000008811', 'values' => ['code' => 'main', 'label' => 'Main readings']],
]], 201, 'a groups proposal');
$proposalsSend($proposalsAsha, 'preview.calculations', '2/proposals', ['section' => 'calculations', 'summary' => 'Flow in cubic metres', 'changes' => [
    ['operation' => 'upsert', 'values' => ['output' => ['key' => 'flow_m3', 'label' => 'Flow m3/h', 'data_type' => 'number', 'unit' => 'm3/h'], 'engine' => 'json_logic',
        'expression' => ['*' => [['var' => 'f'], 0.06]], 'inputs' => [['parameter_uuid' => $proposalsFlow, 'alias' => 'f']]]],
]], 201, 'a calculations proposal');
$proposalsSend($proposalsAsha, 'preview.unresolved', '7/proposals', ['section' => 'groups', 'summary' => 'A group from the datasheet', 'changes' => [['operation' => 'upsert', 'values' => ['code' => 'sheet', 'label' => 'Sheet']]],
    'evidence' => [['field' => 'groups.sheet.label', 'origin' => 'source', 'source_id' => $proposalsId('d7'), 'location' => 'page 2'], ['field' => 'groups.sheet.code', 'origin' => 'unresolved']]], 201, 'a proposal with a value to resolve');
$proposalsSend($proposalsAsha, 'preview.identity', '1/proposals', ['section' => 'identity', 'summary' => 'A tank profile', 'changes' => [['operation' => 'upsert', 'values' => ['code' => 'tank-988', 'name' => 'Tank 988', 'category' => 'tanks']]]], 201, 'an identity proposal');

// Decided.
$proposalsDecision = static fn (string $decision, string $hash, string $request): array => ['decision' => $decision, 'content_hash' => $hash, 'request_id' => 'b5c0ffee-0000-4000-8000-00000088'.$request];
$proposalsSend($proposalsAsha, 'decide.unknown', '2/proposals/'.$proposalsId('af').'/decision', $proposalsDecision('approve', str_repeat('1', 64), '0001'), 404, 'a decision on no proposal');
$proposalsSend($proposalsAsha, 'decide.other-conversation', '7/proposals/'.$proposalsId('a1').'/decision', $proposalsDecision('approve', str_repeat('1', 64), '0001'), 404, 'a proposal of another conversation');
$proposalsSend($proposalsAsha, 'decide.automation', '3/proposals/'.$proposalsId('a4').'/decision', $proposalsDecision('approve', str_repeat('4', 64), '0001'), 422, 'a proposal in Help');
$proposalsSend($proposalsAsha, 'decide.invalid', '2/proposals/'.$proposalsId('a1').'/decision', ['decision' => 'maybe', 'content_hash' => 'short', 'request_id' => 'nope'], 422, 'a decision with every field wrong');
$proposalsSend($proposalsAsha, 'decide.stale', '2/proposals/'.$proposalsId('a1').'/decision', $proposalsDecision('approve', str_repeat('9', 64), '0001'), 409, 'a decision on an older proposal');
$proposalsSend($proposalsAsha, 'decide.blocking', '2/proposals/'.$proposalsId('a1').'/decision', $proposalsDecision('approve', str_repeat('1', 64), '0001'), 422, 'approving with an issue left');
$proposalsSend($proposalsAsha, 'decide.superseded', '2/proposals/'.$proposalsId('a3').'/decision', $proposalsDecision('approve', str_repeat('3', 64), '0001'), 409, 'approving a superseded proposal');
$proposalsSend($proposalsAsha, 'decide.dismissed', '2/proposals/'.$proposalsId('a2').'/decision', $proposalsDecision('reject', str_repeat('2', 64), '0101'), 200, 'dismissing a dismissed proposal');
$proposalsSql('settle.1', $proposalsSettle);
$proposalsApproved = $proposalsData('preview.parameters.again');
$proposalsSend($proposalsAsha, 'decide.approve', '2/proposals/'.$proposalsApproved->id.'/decision', $proposalsDecision('approve', $proposalsApproved->content_hash, '0102'), 200, 'approving the parameters');
$proposalsSql('settle.2', $proposalsSettle);
$proposalsSend($proposalsAsha, 'decide.approve.again', '2/proposals/'.$proposalsApproved->id.'/decision', $proposalsDecision('approve', $proposalsApproved->content_hash, '0103'), 200, 'approving them again');
$proposalsSql('settle.3', $proposalsSettle);
$proposalsGroups = $proposalsData('preview.groups');
$proposalsSend($proposalsAsha, 'decide.conflict', '2/proposals/'.$proposalsGroups->id.'/decision', $proposalsDecision('approve', $proposalsGroups->content_hash, '0104'), 409, 'approving a proposal made against an older draft');
$proposalsCalculations = $proposalsData('preview.calculations');
$proposalsSend($proposalsAsha, 'decide.reject', '2/proposals/'.$proposalsCalculations->id.'/decision', $proposalsDecision('reject', $proposalsCalculations->content_hash, '0105'), 200, 'dismissing a proposal');
$proposalsSql('settle.4', $proposalsSettle);
$proposalsIdentity = $proposalsData('preview.identity');
$proposalsSend($proposalsAsha, 'decide.identity', '1/proposals/'.$proposalsIdentity->id.'/decision', $proposalsDecision('approve', $proposalsIdentity->content_hash, '0106'), 200, 'approving an identity');
$proposalsSend($proposalsAsha, 'decide.waiting', '8/proposals/'.$proposalsId('a5').'/decision', $proposalsDecision('approve', str_repeat('5', 64), '0107'), 200, 'approving what the provider waits on');
$proposalsUnresolved = $proposalsData('preview.unresolved');
$proposalsSend($proposalsAsha, 'decide.unresolved', '7/proposals/'.$proposalsUnresolved->id.'/decision', $proposalsDecision('reject', $proposalsUnresolved->content_hash, '0108'), 200, 'dismissing a proposal with an issue');

$proposalsVik = $browser();
$proposalsVik->signIn('assistant-proposals.login.viewer', $viewer->email);
$proposalsOrder[] = 'assistant-proposals.login.viewer.csrf-cookie';
$proposalsOrder[] = 'assistant-proposals.login.viewer';
$proposalsSend($proposalsVik, 'viewer.preview', '6/proposals', ['section' => 'identity', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => ['code' => 'v', 'name' => 'V']]]], 403, 'a member proposing a profile');
$proposalsSend($proposalsVik, 'viewer.other', '2/proposals', ['section' => 'groups', 'summary' => 'x', 'changes' => [['operation' => 'upsert', 'values' => []]]], 404, "someone else's conversation");

// What the requests changed: proposals, the profiles they saved, the replies queued and
// what the conversations heard. Made UUIDs are left out.
$proposalsEffects = <<<'SQL'
select json_build_object(
    'proposals', (select coalesce(json_agg(json_build_object('conversation', p.conversation_id, 'section', p.section, 'status', p.status, 'summary', p.summary,
        'draft_revision', p.draft_revision, 'hash', p.content_hash, 'changes', p.changes::jsonb, 'evidence', p.evidence::jsonb, 'diagnostics', p.diagnostics::jsonb,
        'result', p.result::jsonb - 'profile_uuid') order by p.conversation_id, p.summary, p.status), '[]')
        from public.assistant_proposals p where p.conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%'),
    'profiles', (select coalesce(json_agg(json_build_object('code', d.code, 'name', d.name, 'category', d.category, 'status', d.status, 'draft_revision', d.draft_revision,
        'revision', d.revision, 'touched', d.updated_at > '2026-01-10 09:00:00',
        'groups', (select coalesce(json_agg(json_build_object('code', g.code, 'label', g.label, 'sort_order', g.sort_order) order by g.code), '[]') from public.profile_parameter_groups g where g.device_profile_id = d.id),
        'parameters', (select coalesce(json_agg(json_build_object('key', x.key, 'label', x.label, 'kind', x.kind, 'data_type', x.data_type, 'unit', x.unit,
            'group', (select code from public.profile_parameter_groups where id = x.parameter_group_id), 'reports_state', x.reports_state, 'accepts_command', x.accepts_command,
            'display', x.display_config, 'sort_order', x.sort_order) order by x.key), '[]') from public.profile_parameters x where x.device_profile_id = d.id),
        'calculations', (select coalesce(json_agg(json_build_object('target', t.key, 'expression', c.expression) order by t.key), '[]')
            from public.profile_calculations c join public.profile_parameters t on t.id = c.target_profile_parameter_id where c.device_profile_id = d.id)
        ) order by d.code), '[]') from public.device_profiles d where d.code in ('pump-988', 'old-988', 'valve-988', 'tank-988')),
    'audits', (select coalesce(json_agg(json_build_object('profile', d.code, 'hash', a.content_hash, 'draft_revision', a.draft_revision, 'changes', a.changes::jsonb) order by a.id), '[]')
        from public.assistant_profile_audits a join public.device_profiles d on d.id = a.device_profile_id where d.code like '%-988'),
    'activity', (select coalesce(json_agg(json_build_object('event', l.event, 'subject', l.subject_name, 'properties', l.properties::jsonb) order by l.id), '[]')
        from public.activity_log l where l.event like 'device_profile.%' and l.subject_name in ('Pump 988', 'Valve 988', 'Tank 988')),
    'runs', (select coalesce(json_agg(json_build_object('conversation', conversation_id, 'request', request_id, 'status', status, 'prompt', prompt,
        'decisions', decisions::jsonb, 'reserved', reserved_usd) order by request_id), '[]') from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%'),
    'conversations', (select coalesce(json_agg(json_build_object('id', c.id, 'profile', d.code, 'title', c.title, 'pending', c.sdk_pending_approvals::jsonb) order by c.id), '[]')
        from public.assistant_conversations c left join public.device_profiles d on d.id = c.device_profile_id where c.id::text like 'b5c0ffee-0000-4000-8000-0000000088%'),
    'events', (select coalesce(json_agg(json_build_object('conversation', e.conversation_id, 'type', e.type, 'payload', e.payload::jsonb - 'proposal_id' - 'profile_uuid') order by e.id), '[]')
        from public.assistant_events e where e.conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%')
) as effects
SQL;
$examples['assistant-proposals.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $proposalsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($proposalsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$proposalsQueued = DB::table('jobs')->where('id', '>', $proposalsJobs)->where('queue', 'assistant')->count();
$examples['assistant-proposals.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $proposalsQueued]];
$examples['assistant-proposals.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $proposalsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::table('jobs')->where('id', '>', $proposalsJobs)->delete();
DB::unprepared(<<<'SQL'
delete from public.assistant_profile_audits where device_profile_id in (select id from public.device_profiles where code like '%-988');
delete from public.assistant_events where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_proposals where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_sources where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_conversations where id::text like 'b5c0ffee-0000-4000-8000-0000000088%';
delete from public.assistant_budgets;
delete from public.agent_conversation_messages where conversation_id = 'b5c0ffee-0000-4000-8000-0000000088e1';
delete from public.agent_conversations where id = 'b5c0ffee-0000-4000-8000-0000000088e1';
delete from public.activity_log where event like 'device_profile.%' and subject_name in ('Pump 988', 'Valve 988', 'Tank 988');
delete from public.profile_calculation_inputs where profile_calculation_id in (select c.id from public.profile_calculations c join public.device_profiles d on d.id = c.device_profile_id where d.code like '%-988');
delete from public.profile_calculations where device_profile_id in (select id from public.device_profiles where code like '%-988');
delete from public.profile_parameters where device_profile_id in (select id from public.device_profiles where code like '%-988');
delete from public.profile_parameter_groups where device_profile_id in (select id from public.device_profiles where code like '%-988');
delete from public.device_profiles where code in ('pump-988', 'old-988', 'valve-988', 'tank-988');
SQL);
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$proposalsEnv(['IOT_ASSISTANT_ENABLED' => null, 'IOT_HELP_AI_ENABLED' => null, 'IOT_ASSISTANT_PROVIDER' => null, 'IOT_ASSISTANT_MODEL' => null,
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => null, 'IOT_ASSISTANT_RUN_BUDGET_USD' => null, 'OPENAI_API_KEY' => null, 'ANTHROPIC_API_KEY' => null,
    'QUEUE_CONNECTION' => 'sync']);
$app = $boot();
