<?php

declare(strict_types=1);

/*
 * The assistant's conversations (spec 041, T077, Part 12j): the panel's settings, the
 * list, starting one, opening one, following its events, stopping a reply and deleting
 * a conversation, for the profile, Help, automation and device onboarding assistants.
 * Run by record-examples.php, in its scope; it leaves the tables as it found them.
 *
 * `assistant-conversations.setup` is the SQL both builds start from;
 * `assistant-conversations.order` lists the requests in the order they were made, and
 * `assistant-conversations.effects` is what they changed.
 */

$conversationsEnv = static function (array $variables): void {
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
$conversationsEnv([
    'IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true',
    'IOT_ASSISTANT_PROVIDER' => 'openai', 'IOT_ASSISTANT_MODEL' => '',
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5', 'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => '',
]);
$app = $boot();
$automationBefore = DB::table('automation_settings')->where('organization_id', $acme->getKey())->first();

// The conversations, runs, events, sources and proposals both builds start from. A
// queued run made long ago is one a stopped worker left behind.
$conversationsSetup = <<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.device_adapter_proposals;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.agent_conversation_messages where conversation_id = 'a5c0ffee-0000-4000-8000-00000000a9e1';
delete from public.agent_conversations where id = 'a5c0ffee-0000-4000-8000-00000000a9e1';
delete from public.automation_workflows where uuid = 'a5c0ffee-0000-4000-8000-00000000f101';
delete from public.device_adapters where uuid = 'a5c0ffee-0000-4000-8000-00000000ad01';
insert into public.assistant_budgets (day, spent_usd, reserved_usd) values ('2026-01-10', 0.4, 0.75);
insert into public.automation_settings (organization_id, enabled, stopped, revision)
    select id, true, false, 1 from public.organizations where slug = 'acme-manufacturing'
    on conflict (organization_id) do update set enabled = true;
insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation,
    deployment_status, notification_revision, layout_revision, created_at, updated_at)
    select 'a5c0ffee-0000-4000-8000-00000000f101', id, 'Pump watch', 1, '{}', '{}', repeat('d', 64), 0, 'draft', 0, 0, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
    from public.organizations where slug = 'acme-manufacturing';
insert into public.device_adapters (uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at)
    select 'a5c0ffee-0000-4000-8000-00000000ad01', o.id, a.id, 'Tank decoder', 'export default () => ({})', '[]', '{"kind":"mqtt"}', u.id, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
    from public.organizations o join public.device_profiles p on p.organization_id = o.id and p.code = 'meter'
    join public.device_profile_artifacts a on a.device_profile_id = p.id, public.users u
    where o.slug = 'acme-manufacturing' and u.email = 'admin@example.test' order by a.revision desc limit 1;
insert into public.agent_conversations (id, participant_type, participant_id, title, created_at, updated_at)
    select 'a5c0ffee-0000-4000-8000-00000000a9e1', 'user', id, 'Meter', '2026-01-10 09:00:00', '2026-01-10 09:00:00' from public.users where email = 'admin@example.test';
insert into public.agent_conversation_messages (id, conversation_id, agent, role, content, attachments, usage, meta, steps, status, created_at, updated_at)
    values ('a5c0ffee-0000-4000-8000-00000000a9e2', 'a5c0ffee-0000-4000-8000-00000000a9e1', 'App\Domain\Assistant\Agents\ProfileAssistant', 'user', 'Add a temperature', '[]', '[]', '[]', '[]', 'completed', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
insert into public.assistant_conversations (id, organization_id, user_id, device_profile_id, sdk_conversation_id, title, scope, automation_workflow_id, device_adapter_id, onboarding_state, created_at, updated_at)
select c.id::uuid, o.id, u.id, p.id, c.sdk::uuid, c.title, c.scope, w.id, d.id, c.state::json, c.made::timestamp, c.made::timestamp
from (values
    ('a5c0ffee-0000-4000-8000-0000000000a1', 'admin@example.test', 'acme-manufacturing', 'meter', null, 'Meter', 'profile', null, null, '{"questions":[{"id":"unit","question":"Which unit?"}],"answers":[]}', '2026-01-10 09:05:00', 'a5c0ffee-0000-4000-8000-00000000a9e1'),
    ('a5c0ffee-0000-4000-8000-0000000000a2', 'admin@example.test', 'acme-manufacturing', null, null, 'New profile conversation', 'profile', null, null, null, '2026-01-10 09:04:00', null),
    ('a5c0ffee-0000-4000-8000-0000000000a3', 'admin@example.test', 'acme-manufacturing', null, null, 'Help conversation', 'help', null, null, null, '2026-01-10 09:03:00', null),
    ('a5c0ffee-0000-4000-8000-0000000000a4', 'admin@example.test', 'acme-manufacturing', null, 'a5c0ffee-0000-4000-8000-00000000f101', 'Pump watch', 'automation', null, null, null, '2026-01-10 09:02:00', null),
    ('a5c0ffee-0000-4000-8000-0000000000a5', 'admin@example.test', 'acme-manufacturing', 'meter', null, 'Tank decoder', 'onboarding', null, 'a5c0ffee-0000-4000-8000-00000000ad01', '{"step":"fixtures"}', '2026-01-10 09:01:00', null),
    ('a5c0ffee-0000-4000-8000-0000000000a6', 'admin@example.test', 'acme-manufacturing', null, null, 'Device onboarding', 'onboarding', null, null, null, '2026-01-10 09:00:30', null),
    ('a5c0ffee-0000-4000-8000-0000000000a7', 'viewer@example.test', 'acme-manufacturing', null, null, 'Vik''s profile', 'profile', null, null, null, '2026-01-10 09:00:20', null),
    ('a5c0ffee-0000-4000-8000-0000000000a8', 'admin@example.test', 'harbour-shop', null, null, 'Harbour profile', 'profile', null, null, null, '2026-01-10 09:00:10', null),
    ('a5c0ffee-0000-4000-8000-0000000000a9', 'viewer@example.test', 'acme-manufacturing', null, null, 'Vik''s help', 'help', null, null, null, '2026-01-10 09:00:05', null)
) as c(id, email, slug, profile, workflow, title, scope, unused, adapter, state, made, sdk)
join public.organizations o on o.slug = c.slug
join public.users u on u.email = c.email
left join public.device_profiles p on p.organization_id = o.id and p.code = c.profile
left join public.automation_workflows w on w.uuid = c.workflow::uuid
left join public.device_adapters d on d.uuid = c.adapter::uuid;
insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, source_ids, decisions, answer, usage, cost_usd, reserved_usd, error_code, error_message,
    started_at, finished_at, created_at, updated_at, execution_context, help_context, help_answer) values
    ('a5c0ffee-0000-4000-8000-0000000001b1', 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000002c1', 'succeeded', 'Add a temperature',
        '["a5c0ffee-0000-4000-8000-0000000003d1"]', null, 'I proposed a temperature parameter.', '{"input_tokens":1200,"output_tokens":80}', 0.0123, 0, null, null,
        '2026-01-10 09:05:01', '2026-01-10 09:05:09', '2026-01-10 09:05:00', '2026-01-10 09:05:09', null, null, null),
    ('a5c0ffee-0000-4000-8000-0000000001b2', 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000002c2', 'failed', 'And humidity',
        '[]', null, null, null, 0, 0, 'assistant.provider_failed', 'The provider did not answer.',
        '2026-01-10 09:06:01', '2026-01-10 09:06:05', '2026-01-10 09:06:00', '2026-01-10 09:06:05', null, null, null),
    ('a5c0ffee-0000-4000-8000-0000000001b3', 'a5c0ffee-0000-4000-8000-0000000000a2', 'a5c0ffee-0000-4000-8000-0000000002c3', 'queued', 'Start a profile',
        '[]', null, null, null, 0, 0.25, null, null, null, null, '2026-01-10 09:07:00', '2026-01-10 09:07:00', null, null, null),
    ('a5c0ffee-0000-4000-8000-0000000001b4', 'a5c0ffee-0000-4000-8000-0000000000a3', 'a5c0ffee-0000-4000-8000-0000000002c4', 'succeeded', 'How do I add a device?',
        '[]', null, 'Open Devices and choose Add.', '{"input_tokens":300,"output_tokens":20}', 0.001, 0, null, null,
        '2026-01-10 09:03:01', '2026-01-10 09:03:04', '2026-01-10 09:03:00', '2026-01-10 09:03:04', null,
        '{"key":"getting-started","title":"Getting started"}', '{"text":"Open Devices and choose Add.","citations":[]}'),
    ('a5c0ffee-0000-4000-8000-0000000001b5', 'a5c0ffee-0000-4000-8000-0000000000a3', 'a5c0ffee-0000-4000-8000-0000000002c5', 'succeeded', 'And dashboards?',
        '[]', null, 'See the dashboards guide.', null, 0.001, 0, null, null,
        '2026-01-10 09:03:11', '2026-01-10 09:03:14', '2026-01-10 09:03:10', '2026-01-10 09:03:14', null,
        '{"key":"dashboards","title":"Dashboards"}', '{"text":"See the dashboards guide.","citations":[{"slug":"getting-started","revision":"stale-revision"}]}'),
    ('a5c0ffee-0000-4000-8000-0000000001b6', 'a5c0ffee-0000-4000-8000-0000000000a4', 'a5c0ffee-0000-4000-8000-0000000002c6', 'running', 'Why did it not fire?',
        '[]', null, null, null, 0, 0.25, null, null, '2099-01-01 00:00:01', null, '2099-01-01 00:00:00', '2099-01-01 00:00:01',
        '{"workflow_uuid":"a5c0ffee-0000-4000-8000-00000000f101","workflow_name":"Pump watch","captured_at":"2026-01-10T09:02:00+00:00","evaluation":{"id":"77","at":"2026-01-10T09:01:00+00:00","generation":3,"draft_revision":2,"trace_truncated":false,"trace":[{"node_id":"n1","node_type":"trigger","citation":"[step:1]"},{"node_id":"n2","node_type":"condition","citation":"[step:2]"}],"actions":[{"id":"a1","node_id":"n3","citation":"[action:1]"},{"id":"a2","citation":"[action:2]"}],"citation":"[evaluation]"}}',
        null, null),
    ('a5c0ffee-0000-4000-8000-0000000001b7', 'a5c0ffee-0000-4000-8000-0000000000a5', 'a5c0ffee-0000-4000-8000-0000000002c7', 'queued', 'Decode the tank',
        '[]', null, null, null, 0, 0.25, null, null, null, null, '2099-01-01 00:00:00', '2099-01-01 00:00:00', null, null, null),
    ('a5c0ffee-0000-4000-8000-0000000001b8', 'a5c0ffee-0000-4000-8000-0000000000a7', 'a5c0ffee-0000-4000-8000-0000000002c8', 'queued', 'Vik asks',
        '[]', null, null, null, 0, 0.25, null, null, null, null, '2099-01-01 00:00:00', '2099-01-01 00:00:00', null, null, null);
insert into public.assistant_events (id, conversation_id, run_id, type, payload, created_at) values
    (9001, 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000001b1', 'status', '{"status":"queued"}', '2026-01-10 09:05:00'),
    (9002, 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000001b1', 'delta', '{"text":"I proposed","cost":1.0,"ratio":0.5}', '2026-01-10 09:05:05'),
    (9003, 'a5c0ffee-0000-4000-8000-0000000000a1', null, 'proposal', '{"id":"a5c0ffee-0000-4000-8000-0000000004e1","section":"parameters"}', '2026-01-10 09:05:08'),
    (9004, 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000001b1', 'status', '{"status":"succeeded"}', '2026-01-10 09:05:09'),
    (9005, 'a5c0ffee-0000-4000-8000-0000000000a2', 'a5c0ffee-0000-4000-8000-0000000001b3', 'status', '{"status":"queued"}', '2026-01-10 09:07:00');
insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, pages, created_at, updated_at) values
    ('a5c0ffee-0000-4000-8000-0000000003d1', 'a5c0ffee-0000-4000-8000-0000000000a1', 'datasheet.pdf', 'application/pdf', 'assistant/a5c0ffee-0000-4000-8000-0000000000a1/sheet.pdf', 48213, repeat('e', 64), 4, '2026-01-10 09:04:50', '2026-01-10 09:04:50'),
    ('a5c0ffee-0000-4000-8000-0000000003d2', 'a5c0ffee-0000-4000-8000-0000000000a1', 'notes.txt', 'text/plain', 'assistant/a5c0ffee-0000-4000-8000-0000000000a1/notes.txt', 120, repeat('f', 64), null, '2026-01-10 09:04:55', '2026-01-10 09:04:55');
insert into public.assistant_proposals (id, conversation_id, run_id, section, status, summary, draft_revision, content_hash, changes, before, evidence, diagnostics, result, created_at, updated_at) values
    ('a5c0ffee-0000-4000-8000-0000000004e1', 'a5c0ffee-0000-4000-8000-0000000000a1', 'a5c0ffee-0000-4000-8000-0000000001b1', 'parameters', 'pending', 'Add temperature', 3, repeat('1', 64),
        '[{"operation":"upsert","uuid":null,"values":{"key":"temperature","label":"Temperature","scale":1.0}}]', '[]', '[{"source":"datasheet.pdf","page":2}]', null, null, '2026-01-10 09:05:08', '2026-01-10 09:05:08'),
    ('a5c0ffee-0000-4000-8000-0000000004e2', 'a5c0ffee-0000-4000-8000-0000000000a1', null, 'identity', 'applied', 'Name the profile', 2, repeat('2', 64),
        '[{"operation":"upsert","uuid":null,"values":{"name":"Meter"}}]', '{"name":"Old"}', null, '[]', '{"draft_revision":3}', '2026-01-10 09:04:00', '2026-01-10 09:04:30');
insert into public.device_adapter_proposals (uuid, device_adapter_id, conversation_id, user_id, organization_id, draft_revision, kind, name, artifact_uuid, code, source, fixtures,
    removed_fixtures, summary, evidence, content_hash, status, created_at, updated_at)
select p.uuid::uuid, d.id, 'a5c0ffee-0000-4000-8000-0000000000a5', u.id, d.organization_id, p.revision, p.kind, p.name, null, p.code, p.source::json, p.fixtures::json,
    null, p.summary, '[{"source":"manual","quote":"bytes 0-1"}]', repeat(p.hash, 64), p.status, p.made::timestamp, p.made::timestamp
from (values
    ('a5c0ffee-0000-4000-8000-0000000005f1', 1, 'change', null, 'export default (b) => ({ level: b[0] })', null, '[{"name":"full","payload":"ff"}]', 'Read the level', '3', 'pending', '2026-01-10 09:01:10'),
    ('a5c0ffee-0000-4000-8000-0000000005f2', null, 'reuse', 'Tank decoder', null, '{"kind":"mqtt","topic":"tanks/+"}', null, 'Use this adapter', '4', 'applied', '2026-01-10 09:01:05')
) as p(uuid, revision, kind, name, code, source, fixtures, summary, hash, status, made)
join public.device_adapters d on d.uuid = 'a5c0ffee-0000-4000-8000-00000000ad01', public.users u
where u.email = 'admin@example.test';
SQL;
DB::unprepared($conversationsSetup);
$examples['assistant-conversations.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $conversationsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// The plain throttles (`throttle:30,1` on starting one) count per person across routes.
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$conversationsMeter = (string) DB::table('device_profiles')->where('organization_id', $acme->getKey())->where('code', 'meter')->value('uuid');
$conversationsOrder = [];
$conversationsPath = '/api/v1/organizations/'.$acme->uuid.'/assistant';
$conversation = static fn (string $n): string => $conversationsPath.'/conversations/a5c0ffee-0000-4000-8000-0000000000a'.$n;
// What an answer made just now holds: the times it was made, and the ids it made.
$conversationsMarks = static function (string $name) use (&$examples): void {
    $body = $examples[$name]['response']['body'] ?? null;
    $data = $body->data ?? null;
    // An event made while answering has the id its sequence gave; the recorded ones are 9001 on.
    foreach (is_object($data) && isset($data->events) ? $data->events : [] as $index => $event) {
        if ($event->id < 9000) {
            $examples[$name]['numbered'][] = "data.events.{$index}.id";
        }
    }
    if (is_object($data) && isset($data->id, $data->updated_at) && str_starts_with((string) $data->updated_at, now()->format('Y-m-d'))) {
        $examples[$name]['generated'] = ['data.id'];
        $examples[$name]['moments'] = ['data.updated_at'];
    }
};
$conversationsSend = static function ($browser, string $name, string $method, string $path, ?array $body, int $status, string $what)
    use (&$conversationsOrder, $expect, $conversationsMarks): void {
    $expect($browser->send($name, $method, $path, $body), $status, $what);
    $conversationsMarks($name);
    $conversationsOrder[] = $name;
};
$conversationsSignIn = static function ($browser, string $name, string $email) use (&$conversationsOrder): void {
    $browser->signIn($name, $email);
    $conversationsOrder[] = $name.'.csrf-cookie';
    $conversationsOrder[] = $name;
};

// A guest, and a person outside the organization.
$conversationsGuest = $browser();
$conversationsSend($conversationsGuest, 'assistant-conversations.index.guest', 'GET', $conversationsPath.'/conversations', null, 401, 'the conversations for a guest');
$conversationsNora = $browser();
$conversationsSignIn($conversationsNora, 'assistant-conversations.login.nobody', $nobody->email);
$conversationsSend($conversationsNora, 'assistant-conversations.index.nobody', 'GET', $conversationsPath.'/conversations', null, 403, 'the conversations for someone outside');
$conversationsSend($conversationsNora, 'assistant-conversations.settings.nobody', 'GET', $conversationsPath.'/settings?scope=help', null, 403, 'Help for someone outside');

// The organization's administrator, with data sources switched off.
$conversationsAsha = $browser();
$conversationsSignIn($conversationsAsha, 'assistant-conversations.login.admin', $admin->email);
foreach (['profile' => '', 'profile.named' => '?scope=profile', 'help' => '?scope=help', 'automation' => '?scope=automation',
    'onboarding' => '?scope=onboarding', 'adapter' => '?scope=adapter', 'unknown' => '?scope=dashboard', 'list' => '?scope[]=help'] as $case => $query) {
    $status = match ($case) {
        'onboarding', 'adapter' => 404,
        'unknown', 'list' => 422,
        default => 200,
    };
    $conversationsSend($conversationsAsha, "assistant-conversations.settings.{$case}", 'GET', $conversationsPath.'/settings'.$query, null, $status, "the {$case} assistant's settings");
    $conversationsSend($conversationsAsha, "assistant-conversations.index.{$case}", 'GET', $conversationsPath.'/conversations'.$query, null, $status, "the {$case} conversations");
}
foreach ([1, 2, 3, 4] as $n) {
    $conversationsSend($conversationsAsha, "assistant-conversations.show.{$n}", 'GET', $conversation((string) $n), null, 200, "conversation {$n}");
}
$conversationsSend($conversationsAsha, 'assistant-conversations.show.onboarding-off', 'GET', $conversation('5'), null, 404, 'an onboarding conversation with data sources off');
$conversationsSend($conversationsAsha, 'assistant-conversations.show.someone-else', 'GET', $conversation('7'), null, 404, 'another person\'s conversation');
$conversationsSend($conversationsAsha, 'assistant-conversations.show.elsewhere', 'GET', $conversation('8'), null, 404, 'a conversation in another organization');
$conversationsSend($conversationsAsha, 'assistant-conversations.show.missing', 'GET', $conversationsPath.'/conversations/a5c0ffee-0000-4000-8000-000000000999', null, 404, 'a conversation that is not there');
$conversationsSend($conversationsAsha, 'assistant-conversations.show.malformed', 'GET', $conversationsPath.'/conversations/not-a-uuid', null, 404, 'a conversation id that is not one');

// Following a conversation: everything, then what came after an event, then bad cursors.
foreach (['all' => '', 'after' => '?after=9002', 'end' => '?after=9999', 'zero' => '?after=0', 'negative' => '?after=-1', 'text' => '?after=next', 'list' => '?after[]=1'] as $case => $query) {
    $status = in_array($case, ['negative', 'text', 'list'], true) ? 422 : 200;
    $conversationsSend($conversationsAsha, "assistant-conversations.events.{$case}", 'GET', $conversation('1').'/events'.$query, null, $status, "the events, {$case}");
}
// A reply a stopped worker left queued long ago is failed when someone follows the conversation.
$conversationsSend($conversationsAsha, 'assistant-conversations.events.recovered', 'GET', $conversation('2').'/events', null, 200, 'the events of a conversation whose worker stopped');
$conversationsSend($conversationsAsha, 'assistant-conversations.show.recovered', 'GET', $conversation('2'), null, 200, 'the conversation whose worker stopped');

// Stopping a reply: a running one, one already finished, and one from another conversation.
$conversationsSend($conversationsAsha, 'assistant-conversations.cancel.running', 'POST', $conversation('4').'/runs/a5c0ffee-0000-4000-8000-0000000001b6/cancel', null, 200, 'stopping a running reply');
$conversationsSend($conversationsAsha, 'assistant-conversations.cancel.again', 'POST', $conversation('4').'/runs/a5c0ffee-0000-4000-8000-0000000001b6/cancel', null, 200, 'stopping it again');
$conversationsSend($conversationsAsha, 'assistant-conversations.cancel.finished', 'POST', $conversation('1').'/runs/a5c0ffee-0000-4000-8000-0000000001b1/cancel', null, 200, 'stopping a finished reply');
$conversationsSend($conversationsAsha, 'assistant-conversations.cancel.elsewhere', 'POST', $conversation('1').'/runs/a5c0ffee-0000-4000-8000-0000000001b6/cancel', null, 404, 'stopping another conversation\'s reply');
$conversationsSend($conversationsAsha, 'assistant-conversations.cancel.missing', 'POST', $conversation('1').'/runs/a5c0ffee-0000-4000-8000-000000000999/cancel', null, 404, 'stopping a reply that is not there');

// Starting conversations.
foreach ([
    'profile' => [['profile_uuid' => $conversationsMeter], 201],
    'profile.titled' => [['title' => 'Flow meter'], 201],
    'profile.missing' => [['profile_uuid' => 'a5c0ffee-0000-4000-8000-000000000999'], 404],
    'profile.invalid' => [['profile_uuid' => 'meter', 'title' => str_repeat('t', 256)], 422],
    'help' => [['scope' => 'help'], 201],
    'help.titled' => [['scope' => 'help', 'title' => 'Where are alerts?'], 201],
    'help.profile' => [['scope' => 'help', 'profile_uuid' => $conversationsMeter, 'workflow_uuid' => 'x'], 422],
    'automation' => [['scope' => 'automation', 'workflow_uuid' => 'a5c0ffee-0000-4000-8000-00000000f101'], 201],
    'automation.new' => [['scope' => 'automation'], 201],
    'automation.missing' => [['scope' => 'automation', 'workflow_uuid' => 'a5c0ffee-0000-4000-8000-000000000999'], 404],
    'automation.invalid' => [['scope' => 'automation', 'workflow_uuid' => 12, 'title' => ['x']], 422],
    'onboarding.off' => [['scope' => 'onboarding'], 404],
    'unknown' => [['scope' => 'dashboard'], 422],
] as $case => [$body, $status]) {
    $conversationsSend($conversationsAsha, "assistant-conversations.store.{$case}", 'POST', $conversationsPath.'/conversations', $body, $status, "starting a {$case} conversation");
}

// Deleting: one with a reply still holding its allowance, then one with the SDK's messages.
$conversationsSend($conversationsAsha, 'assistant-conversations.destroy.busy', 'DELETE', $conversation('4'), null, 409, 'deleting a conversation whose reply is stopping');
$conversationsSend($conversationsAsha, 'assistant-conversations.destroy', 'DELETE', $conversation('1'), null, 204, 'deleting a conversation');
$conversationsSend($conversationsAsha, 'assistant-conversations.destroy.again', 'DELETE', $conversation('1'), null, 404, 'deleting it again');
$conversationsSend($conversationsAsha, 'assistant-conversations.destroy.someone-else', 'DELETE', $conversation('7'), null, 404, 'deleting another person\'s conversation');

// A member of the organization: what the role allows.
$conversationsVik = $browser();
$conversationsSignIn($conversationsVik, 'assistant-conversations.login.viewer', $viewer->email);
foreach (['settings' => '/settings', 'settings.help' => '/settings?scope=help', 'settings.automation' => '/settings?scope=automation',
    'index' => '/conversations', 'index.help' => '/conversations?scope=help', 'index.automation' => '/conversations?scope=automation'] as $case => $path) {
    $conversationsOrder[] = 'assistant-conversations.viewer.'.$case;
    $conversationsVik->send('assistant-conversations.viewer.'.$case, 'GET', $conversationsPath.$path);
    $conversationsMarks('assistant-conversations.viewer.'.$case);
}
foreach (['show' => ['GET', $conversation('7'), null], 'show.help' => ['GET', $conversation('9'), null], 'events' => ['GET', $conversation('7').'/events', null],
    'cancel' => ['POST', $conversation('7').'/runs/a5c0ffee-0000-4000-8000-0000000001b8/cancel', null],
    'store' => ['POST', $conversationsPath.'/conversations', []], 'store.help' => ['POST', $conversationsPath.'/conversations', ['scope' => 'help']],
    'store.profile' => ['POST', $conversationsPath.'/conversations', ['profile_uuid' => $conversationsMeter]],
    'destroy.help' => ['DELETE', $conversation('9'), null]] as $case => [$method, $path, $body]) {
    $conversationsOrder[] = 'assistant-conversations.viewer.'.$case;
    $conversationsVik->send('assistant-conversations.viewer.'.$case, $method, $path, $body);
    $conversationsMarks('assistant-conversations.viewer.'.$case);
}

$conversationsEffects = <<<'SQL'
select json_build_object(
    'conversations', (select coalesce(json_agg(json_build_object('title', c.title, 'scope', c.scope, 'organization', o.slug, 'person', u.email,
        'profile', p.code, 'workflow', w.uuid, 'adapter', d.uuid, 'sdk', c.sdk_conversation_id, 'state', c.onboarding_state::jsonb)
        order by c.scope, c.title, o.slug, u.email, p.code, w.uuid, d.uuid, c.sdk_conversation_id, c.onboarding_state::text), '[]') from public.assistant_conversations c
        join public.organizations o on o.id = c.organization_id join public.users u on u.id = c.user_id
        left join public.device_profiles p on p.id = c.device_profile_id left join public.automation_workflows w on w.id = c.automation_workflow_id
        left join public.device_adapters d on d.id = c.device_adapter_id),
    'runs', (select coalesce(json_agg(json_build_object('id', id, 'conversation', conversation_id, 'status', status, 'cost', cost_usd, 'reserved', reserved_usd,
        'error_code', error_code, 'error_message', error_message, 'finished', finished_at is not null) order by id), '[]') from public.assistant_runs),
    'events', (select coalesce(json_agg(json_build_object('conversation', conversation_id, 'run', run_id, 'type', type, 'payload', payload::jsonb) order by id), '[]') from public.assistant_events),
    'sources', (select count(*) from public.assistant_sources),
    'proposals', (select count(*) from public.assistant_proposals),
    'adapter_proposals', (select count(*) from public.device_adapter_proposals),
    'budgets', (select coalesce(json_agg(json_build_object('day', day, 'spent', spent_usd, 'reserved', reserved_usd) order by day), '[]') from public.assistant_budgets),
    'sdk', (select json_build_object('conversations', (select count(*) from public.agent_conversations where id = 'a5c0ffee-0000-4000-8000-00000000a9e1'),
        'messages', (select count(*) from public.agent_conversation_messages where conversation_id = 'a5c0ffee-0000-4000-8000-00000000a9e1')))
)::text as effects
SQL;
$examples['assistant-conversations.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $conversationsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($conversationsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// The onboarding assistant starts again from the same tables, in a deployment with data
// sources switched on.
DB::unprepared($conversationsSetup);
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$conversationsMainOrder = $conversationsOrder;
$conversationsOrder = [];
// With data sources switched on: the device onboarding assistant.
$adaptersOn('true');
$conversationsAdapters = $browser();
$conversationsSignIn($conversationsAdapters, 'assistant-conversations.adapters.login.admin', $admin->email);
foreach (['settings' => '/settings?scope=onboarding', 'settings.adapter' => '/settings?scope=adapter&adapter_uuid=a5c0ffee-0000-4000-8000-00000000ad01',
    'index' => '/conversations?scope=onboarding', 'index.adapter' => '/conversations?scope=adapter&adapter_uuid=a5c0ffee-0000-4000-8000-00000000ad01',
    'index.other' => '/conversations?scope=onboarding&adapter_uuid=a5c0ffee-0000-4000-8000-000000000999',
    'index.long' => '/conversations?scope=onboarding&adapter_uuid='.str_repeat('a', 65)] as $case => $path) {
    $conversationsSend($conversationsAdapters, "assistant-conversations.adapters.{$case}", 'GET', $conversationsPath.$path, null, $case === 'index.long' ? 422 : 200, "the onboarding {$case}");
}
$conversationsSend($conversationsAdapters, 'assistant-conversations.adapters.show', 'GET', $conversation('5'), null, 200, 'an onboarding conversation');
$conversationsSend($conversationsAdapters, 'assistant-conversations.adapters.show.unbound', 'GET', $conversation('6'), null, 200, 'an unbound onboarding conversation');
$conversationsSend($conversationsAdapters, 'assistant-conversations.adapters.events', 'GET', $conversation('5').'/events', null, 200, 'an onboarding conversation\'s events');
foreach ([
    'store' => [['scope' => 'onboarding', 'adapter_uuid' => 'a5c0ffee-0000-4000-8000-00000000ad01'], 201],
    'store.alias' => [['scope' => 'adapter', 'title' => 'Tank intake'], 201],
    'store.new' => [['scope' => 'onboarding'], 201],
    'store.missing' => [['scope' => 'onboarding', 'adapter_uuid' => 'a5c0ffee-0000-4000-8000-000000000999'], 404],
    'store.invalid' => [['scope' => 'onboarding', 'adapter_uuid' => 'tank'], 422],
] as $case => [$body, $status]) {
    $conversationsSend($conversationsAdapters, "assistant-conversations.adapters.{$case}", 'POST', $conversationsPath.'/conversations', $body, $status, "an onboarding {$case}");
}
$conversationsSend($conversationsAdapters, 'assistant-conversations.adapters.cancel', 'POST', $conversation('5').'/runs/a5c0ffee-0000-4000-8000-0000000001b7/cancel', null, 200, 'stopping a queued onboarding reply');
$conversationsSend($conversationsAdapters, 'assistant-conversations.adapters.destroy', 'DELETE', $conversation('5'), null, 204, 'deleting an onboarding conversation');
$adaptersOn('false');

$examples['assistant-conversations.adapters.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $conversationsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($conversationsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['assistant-conversations.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $conversationsMainOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$examples['assistant-conversations.adapters.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $conversationsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::unprepared(<<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.device_adapter_proposals;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.agent_conversation_messages where conversation_id = 'a5c0ffee-0000-4000-8000-00000000a9e1';
delete from public.agent_conversations where id = 'a5c0ffee-0000-4000-8000-00000000a9e1';
delete from public.automation_workflows where uuid = 'a5c0ffee-0000-4000-8000-00000000f101';
delete from public.device_adapters where uuid = 'a5c0ffee-0000-4000-8000-00000000ad01';
SQL);
if ($automationBefore === null) {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->delete();
} else {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->update((array) $automationBefore);
}
// Each person's plain throttle is one counter: later sections count from zero, as a
// test's browser does.
foreach ([$admin, $viewer, $nobody] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$conversationsEnv(['IOT_ASSISTANT_ENABLED' => null, 'IOT_HELP_AI_ENABLED' => null, 'IOT_ASSISTANT_PROVIDER' => null, 'IOT_ASSISTANT_MODEL' => null,
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => null, 'IOT_ASSISTANT_RUN_BUDGET_USD' => null, 'OPENAI_API_KEY' => null, 'ANTHROPIC_API_KEY' => null]);
