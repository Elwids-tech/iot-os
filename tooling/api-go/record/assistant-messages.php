<?php

declare(strict_types=1);

/*
 * Sending the assistant a message (spec 041, T077, Part 12k): a reply is queued for the
 * worker, for the profile, Help and automation assistants. Run by record-examples.php,
 * in its scope; it leaves the tables as it found them.
 *
 * `assistant-messages.setup` is the SQL both builds start from;
 * `assistant-messages.order` lists the requests in the order they were made (an `SQL`
 * example in it is run there), `assistant-messages.effects` is what they changed and
 * `assistant-messages.jobs` how many replies were queued for the worker. Jobs go to the
 * database queue here, as a deployment's do, so none runs while recording.
 */

$messagesEnv = static function (array $variables): void {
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
$messagesEnv([
    'IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true',
    'IOT_ASSISTANT_PROVIDER' => 'openai', 'IOT_ASSISTANT_MODEL' => '',
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5', 'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => '',
    'QUEUE_CONNECTION' => 'database',
]);
$app = $boot();
$messagesAutomation = DB::table('automation_settings')->where('organization_id', $acme->getKey())->first();
$messagesJobs = (int) DB::table('jobs')->max('id');
$messagesDevice = (string) DB::table('devices')->where('organization_id', $acme->getKey())->orderBy('id')->value('uuid');

// The conversations both builds start from: c1 a profile conversation with questions
// answered so far, c2 one with two sources, c3 Help, c4 an automation not yet tied to a
// workflow with a proposal pending, c5 one tied to workflow f201, c6 a profile
// conversation whose provider conversation waits for an approval, c7 the member's Help.
$messagesSetup = <<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.agent_conversation_messages where conversation_id = 'b5c0ffee-0000-4000-8000-0000000000e1';
delete from public.agent_conversations where id = 'b5c0ffee-0000-4000-8000-0000000000e1';
delete from public.automation_workflows where uuid in ('b5c0ffee-0000-4000-8000-00000000f201', 'b5c0ffee-0000-4000-8000-00000000f202');
insert into public.automation_settings (organization_id, enabled, stopped, revision)
    select id, true, false, 1 from public.organizations where slug = 'acme-manufacturing'
    on conflict (organization_id) do update set enabled = true;
insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation,
    deployment_status, notification_revision, layout_revision, created_at, updated_at)
    select w.uuid, o.id, w.name, 1, '{}', '{}', repeat('d', 64), 0, 'draft', 0, 0, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
    from public.organizations o, (values ('b5c0ffee-0000-4000-8000-00000000f201'::uuid, 'Pump watch'), ('b5c0ffee-0000-4000-8000-00000000f202'::uuid, 'Tank watch')) as w (uuid, name)
    where o.slug = 'acme-manufacturing';
insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at)
    select 'b5c0ffee-0000-4000-8000-0000000000e1', 'user', id, 'Meter', '2026-01-10 09:00:00', '2026-01-10 09:00:00' from public.users where email = 'admin@example.test';
insert into public.agent_conversation_messages (id, conversation_id, agent, role, content, attachments, usage, meta, steps, status, created_at, updated_at)
    values ('b5c0ffee-0000-4000-8000-0000000000e2', 'b5c0ffee-0000-4000-8000-0000000000e1', 'App\Domain\Assistant\Agents\ProfileAssistant', 'assistant', '', '[]', '[]', '[]',
        '[{"tool_calls":[{"id":"call_1","name":"propose_section","arguments":{"section":"parameters"},"approval_reason":"Changes the draft"},{"id":"call_2","name":"read_profile","arguments":{},"approval_reason":"Reads","result":"done"}]},{"tool_calls":[{"id":"call_3","name":"read_profile","arguments":{"uuid":"x"}}]}]',
        'paused', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
insert into public.assistant_conversations (id, organization_id, user_id, device_profile_id, sdk_conversation_id, title, scope, automation_workflow_id, onboarding_state, created_at, updated_at)
select c.id::uuid, o.id, u.id, null, c.sdk::uuid, c.title, c.scope, w.id, c.state::json, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
from (values
    ('b5c0ffee-0000-4000-8000-0000000000c1', 'admin@example.test', 'Meter', 'profile', null, '{"questions":[{"id":"unit","question":"Which unit?"}],"answers":[{"id":"range","answer":"0 to 100"}],"step":"parameters"}', null),
    ('b5c0ffee-0000-4000-8000-0000000000c2', 'admin@example.test', 'Datasheet', 'profile', null, null, null),
    ('b5c0ffee-0000-4000-8000-0000000000c3', 'admin@example.test', 'Help conversation', 'help', null, null, null),
    ('b5c0ffee-0000-4000-8000-0000000000c4', 'admin@example.test', 'New automation conversation', 'automation', null, null, null),
    ('b5c0ffee-0000-4000-8000-0000000000c5', 'admin@example.test', 'Pump watch', 'automation', 'b5c0ffee-0000-4000-8000-00000000f201', null, null),
    ('b5c0ffee-0000-4000-8000-0000000000c6', 'admin@example.test', 'Waiting', 'profile', null, null, 'b5c0ffee-0000-4000-8000-0000000000e1'),
    ('b5c0ffee-0000-4000-8000-0000000000c7', 'viewer@example.test', 'Help conversation', 'help', null, null, null)
) as c (id, email, title, scope, workflow, state, sdk)
join public.users u on u.email = c.email
join public.organizations o on o.slug = 'acme-manufacturing'
left join public.automation_workflows w on w.uuid = c.workflow::uuid;
insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, pages, created_at, updated_at) values
    ('b5c0ffee-0000-4000-8000-0000000000d1', 'b5c0ffee-0000-4000-8000-0000000000c2', 'notes.txt', 'text/plain', 'assistant/b5c0ffee-0000-4000-8000-0000000000c2/notes.txt', 1200, repeat('f', 64), null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
    ('b5c0ffee-0000-4000-8000-0000000000d2', 'b5c0ffee-0000-4000-8000-0000000000c2', 'scan.pdf', 'application/pdf', 'assistant/b5c0ffee-0000-4000-8000-0000000000c2/scan.pdf', 26214000, repeat('e', 64), 90, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
insert into public.assistant_proposals (id, conversation_id, run_id, section, status, summary, draft_revision, content_hash, changes, before, evidence, diagnostics, result, created_at, updated_at) values
    ('b5c0ffee-0000-4000-8000-0000000000a1', 'b5c0ffee-0000-4000-8000-0000000000c4', null, 'automation', 'pending', 'Alert on high pressure', 1, repeat('1', 64), '[]', '[]', null, null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
    ('b5c0ffee-0000-4000-8000-0000000000a2', 'b5c0ffee-0000-4000-8000-0000000000c4', null, 'automation', 'applied', 'Named it', 1, repeat('2', 64), '[]', '[]', null, null, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
SQL;
DB::unprepared($messagesSetup);
$examples['assistant-messages.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $messagesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$messagesOrder = [];
$messagesPath = static fn (string $n): string => '/api/v1/organizations/'.$acme->uuid.'/assistant/conversations/b5c0ffee-0000-4000-8000-0000000000c'.$n.'/messages';
$messagesRequest = static fn (string $n): string => 'b5c0ffee-0000-4000-8000-00000000'.$n;
// A reply queued just now has an id made while answering and the time it was made.
$messagesMarks = static function (string $name) use (&$examples): void {
    $data = $examples[$name]['response']['body']->data ?? null;
    if (is_object($data) && isset($data->id) && ! str_starts_with((string) $data->id, 'b5c0ffee')) {
        $examples[$name]['generated'] = ['data.id'];
    }
    if (is_object($data) && isset($data->created_at) && str_starts_with((string) $data->created_at, now()->format('Y-m-d'))) {
        $examples[$name]['moments'] = ['data.created_at'];
    }
};
$messagesSend = static function ($browser, string $name, string $n, array $body, int $status, string $what)
    use (&$messagesOrder, $expect, $messagesMarks, $messagesPath): void {
    $expect($browser->send($name, 'POST', $messagesPath($n), $body), $status, $what);
    $messagesMarks($name);
    $messagesOrder[] = $name;
};
$messagesSql = static function (string $name, string $sql) use (&$examples, &$messagesOrder): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $messagesOrder[] = $name;
};
$messagesTarget = static fn (?string $workflow, array $bindings = []): array => ['name' => 'Pump watch', 'draft_revision' => 2, 'workflow' => [
    'schema_version' => 'automation-workflow.v2', 'uuid' => $workflow, 'version_uuid' => null, 'organization_uuid' => null,
    'bindings' => $bindings, 'nodes' => [['id' => 'n1', 'type' => 'trigger', 'config' => ['geometry' => ['type' => 'Polygon', 'coordinates' => [[[79.861234567, 6.9], [79.87, 6.91], [79.86, 6.92], [79.861234567, 6.9]]]]]]], 'edges' => [],
]];

$messagesAsha = $browser();
$messagesAsha->signIn('assistant-messages.login.admin', $admin->email);
$messagesOrder[] = 'assistant-messages.login.admin.csrf-cookie';
$messagesOrder[] = 'assistant-messages.login.admin';

// What a message must hold.
$messagesSend($messagesAsha, 'assistant-messages.profile.invalid', '1', ['request_id' => 'nope', 'text' => str_repeat('x', 8001), 'source_ids' => ['x', 'x'],
    'answers' => [['answer' => 'no id'], ['id' => str_repeat('i', 81), 'answer' => ['a']]], 'execution_id' => 0], 422, 'a message with every field wrong');
$messagesSend($messagesAsha, 'assistant-messages.profile.execution', '1', ['request_id' => $messagesRequest('0001'), 'text' => 'Why?', 'execution_id' => 77], 422, 'execution evidence outside automations');
$messagesSend($messagesAsha, 'assistant-messages.profile.unknown-source', '2', ['request_id' => $messagesRequest('0001'), 'text' => 'Read this', 'source_ids' => [$messagesRequest('9001')]], 422, 'a source of no conversation');
$messagesSend($messagesAsha, 'assistant-messages.profile.too-large', '2', ['request_id' => $messagesRequest('0001'), 'text' => 'Read these',
    'source_ids' => ['b5c0ffee-0000-4000-8000-0000000000d1', 'b5c0ffee-0000-4000-8000-0000000000d2']], 422, 'sources over 25 MiB together');

// Queued: answers join the ones given before; the same request again is the same reply.
$messagesSend($messagesAsha, 'assistant-messages.profile', '1', ['request_id' => $messagesRequest('0101'), 'text' => '  Add a temperature  ',
    'answers' => [['id' => 'unit', 'answer' => 'Celsius']]], 202, 'a message');
$messagesSend($messagesAsha, 'assistant-messages.profile.again', '1', ['request_id' => $messagesRequest('0101'), 'text' => 'Add a temperature'], 202, 'the same message again');
$messagesSend($messagesAsha, 'assistant-messages.profile.busy', '1', ['request_id' => $messagesRequest('0102'), 'text' => 'And humidity'], 409, 'a message while one is answered');
$messagesSend($messagesAsha, 'assistant-messages.profile.sources', '2', ['request_id' => $messagesRequest('0201'), 'text' => 'Read this',
    'source_ids' => ['b5c0ffee-0000-4000-8000-0000000000d1']], 202, 'a message with a source');
$messagesSend($messagesAsha, 'assistant-messages.profile.waiting', '6', ['request_id' => $messagesRequest('0601'), 'text' => 'Not like that'], 202, 'a message instead of an approval');

// Help.
$messagesSend($messagesAsha, 'assistant-messages.help.invalid', '3', ['request_id' => $messagesRequest('0301'), 'text' => 'Hi', 'source_ids' => [], 'answers' => [], 'target' => 'x', 'execution_id' => 1], 422, 'Help with fields it refuses');
$messagesSend($messagesAsha, 'assistant-messages.help.unknown-page', '3', ['request_id' => $messagesRequest('0301'), 'text' => 'Hi', 'page_context' => 'kitchen'], 422, 'Help on an unknown page');
$messagesSend($messagesAsha, 'assistant-messages.help', '3', ['request_id' => $messagesRequest('0301'), 'text' => 'How do I add a device?', 'page_context' => 'devices.overview'], 202, 'a question for Help');

// Automations: the editor's draft goes with each message, as sent.
$messagesSend($messagesAsha, 'assistant-messages.automation.no-target', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me'], 422, 'an automation message without its draft');
$messagesSend($messagesAsha, 'assistant-messages.automation.bad-target', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me',
    'target' => ['name' => '', 'extra' => 1, 'draft_revision' => 0, 'workflow' => ['schema_version' => 'v1', 'nodes' => 'x', 'bindings' => [['device_uuid' => 'nope']]]]], 422, 'a draft with every field wrong');
$messagesSend($messagesAsha, 'assistant-messages.automation.gone-device', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me',
    'target' => $messagesTarget(null, [['role' => 'pump', 'device_uuid' => $messagesRequest('9009')]])], 422, 'a draft bound to a device that is gone');
$messagesSend($messagesAsha, 'assistant-messages.automation.sources', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me', 'source_ids' => ['b5c0ffee-0000-4000-8000-0000000000d1'],
    'target' => $messagesTarget(null)], 422, 'sources in an automation conversation');
$messagesSend($messagesAsha, 'assistant-messages.automation.missing-workflow', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me', 'target' => $messagesTarget($messagesRequest('f299'))], 404, 'a draft of no workflow');
$messagesSend($messagesAsha, 'assistant-messages.automation.other-workflow', '5', ['request_id' => $messagesRequest('0501'), 'text' => 'Alert me', 'target' => $messagesTarget('b5c0ffee-0000-4000-8000-00000000f202')], 409, 'a draft of another workflow');
$messagesSend($messagesAsha, 'assistant-messages.automation', '4', ['request_id' => $messagesRequest('0401'), 'text' => 'Alert me on high pressure',
    'target' => $messagesTarget('b5c0ffee-0000-4000-8000-00000000f201', [['role' => 'pump', 'device_uuid' => $messagesDevice, 'label' => '  ', 'unit' => '']])], 202, 'a message with the draft');

// The member's Help, and a day whose allowance is spent.
$messagesVik = $browser();
$messagesVik->signIn('assistant-messages.login.viewer', $viewer->email);
$messagesOrder[] = 'assistant-messages.login.viewer.csrf-cookie';
$messagesOrder[] = 'assistant-messages.login.viewer';
$messagesSend($messagesVik, 'assistant-messages.viewer.help.usage', '7', ['request_id' => $messagesRequest('0701'), 'text' => 'What is left?', 'page_context' => 'billing.usage'], 403, 'Help on a page the member may not read');
$messagesSql('assistant-messages.spent', 'update public.assistant_budgets set spent_usd = 4.9 where day = current_date');
$messagesSend($messagesVik, 'assistant-messages.viewer.help.spent', '7', ['request_id' => $messagesRequest('0701'), 'text' => 'How do alerts work?', 'page_context' => 'alerts'], 429, 'a question once the day is spent');
$messagesSql('assistant-messages.unspent', 'update public.assistant_budgets set spent_usd = 0 where day = current_date');
$messagesSend($messagesVik, 'assistant-messages.viewer.help', '7', ['request_id' => $messagesRequest('0701'), 'text' => 'How do alerts work?', 'page_context' => 'alerts'], 202, 'a question from a member');

// What the requests changed: the replies queued, the conversations' state, proposals,
// events and the day's allowance. Replies are named by their request.
$messagesEffects = <<<'SQL'
select json_build_object(
    'runs', (select coalesce(json_agg(json_build_object('conversation', conversation_id, 'request', request_id, 'status', status, 'prompt', prompt,
        'sources', source_ids::jsonb, 'decisions', decisions::jsonb, 'help', help_context::jsonb, 'execution', execution_context::jsonb,
        'reserved', reserved_usd, 'cost', cost_usd) order by request_id), '[]') from public.assistant_runs),
    'conversations', (select coalesce(json_agg(json_build_object('id', c.id, 'workflow', w.uuid, 'state', c.onboarding_state::jsonb,
        'pending', c.sdk_pending_approvals::jsonb, 'touched', c.updated_at > '2026-01-10 09:00:00') order by c.id), '[]')
        from public.assistant_conversations c left join public.automation_workflows w on w.id = c.automation_workflow_id),
    'proposals', (select coalesce(json_agg(json_build_object('id', id, 'status', status) order by id), '[]') from public.assistant_proposals),
    'events', (select coalesce(json_agg(json_build_object('conversation', e.conversation_id, 'request', r.request_id, 'type', e.type, 'payload', e.payload::jsonb) order by e.id), '[]')
        from public.assistant_events e left join public.assistant_runs r on r.id = e.run_id),
    'budgets', (select coalesce(json_agg(json_build_object('today', day = current_date, 'spent', spent_usd, 'reserved', reserved_usd) order by day), '[]') from public.assistant_budgets)
) as effects
SQL;
$examples['assistant-messages.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $messagesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($messagesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$messagesQueued = DB::table('jobs')->where('id', '>', $messagesJobs)->where('queue', 'assistant')->count();
$examples['assistant-messages.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $messagesQueued]];
$examples['assistant-messages.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $messagesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::table('jobs')->where('id', '>', $messagesJobs)->delete();
DB::unprepared(<<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.agent_conversation_messages where conversation_id = 'b5c0ffee-0000-4000-8000-0000000000e1';
delete from public.agent_conversations where id = 'b5c0ffee-0000-4000-8000-0000000000e1';
delete from public.automation_workflows where uuid in ('b5c0ffee-0000-4000-8000-00000000f201', 'b5c0ffee-0000-4000-8000-00000000f202');
SQL);
if ($messagesAutomation === null) {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->delete();
} else {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->update((array) $messagesAutomation);
}
// Each person's plain throttle is one counter: later sections count from zero.
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$messagesEnv(['IOT_ASSISTANT_ENABLED' => null, 'IOT_HELP_AI_ENABLED' => null, 'IOT_ASSISTANT_PROVIDER' => null, 'IOT_ASSISTANT_MODEL' => null,
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => null, 'IOT_ASSISTANT_RUN_BUDGET_USD' => null, 'OPENAI_API_KEY' => null, 'ANTHROPIC_API_KEY' => null,
    'QUEUE_CONNECTION' => 'sync']);
