<?php

declare(strict_types=1);

/*
 * The assistant worker answering in the automation editor (spec 041, T077, Part 12l-2b):
 * RunAssistant on an automation conversation's queued reply, against a fake provider that
 * streams and a fake runtime. Run by record-examples.php, in its scope; it leaves the
 * tables as it found them.
 *
 * `assistant-automation-replies.setup` is the SQL both builds start from, and
 * `assistant-automation-replies.order` lists what happened in order: a reply the worker
 * took (an example whose request is `JOB`, with what was asked of the provider and the
 * runtime, in order, as its `runtimes`) or SQL run between them.
 * `assistant-automation-replies.effects` is what the replies changed. A reply's streamed
 * text is compared whole: how it is cut into events depends on timing.
 */

use App\Domain\Assistant\Jobs\RunAssistant;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Support\Facades\Cache;

$autoEnv = static function (array $variables): void {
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
$autoEnvironment = ['IOT_ASSISTANT_ENABLED' => 'true', 'IOT_ASSISTANT_PROVIDER' => 'openai',
    'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25', 'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => 'sk-ant-recorded-environment-0002',
    'OPENAI_URL' => 'http://runtime.test:8081/openai/v1', 'ANTHROPIC_URL' => 'http://runtime.test:8081/anthropic/v1'];
$autoEnv($autoEnvironment);
$app = $boot();
$autoWasEnabled = DB::table('automation_settings')->where('organization_id', $acme->getKey())->first();
Cache::forget('automation.dag.node-types');

// A freezer that reports its temperature, a fan that takes commands, a saved yard, and
// five conversations of the administrator's: one with a draft that has a boundary and a
// binding to a configuration the freezer has since replaced, one new, one for failures,
// one that takes many steps and one for Claude.
$autoSetup = <<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.assistant_settings;
insert into public.automation_settings (organization_id, enabled, stopped, revision)
    select id, true, false, 1 from public.organizations where slug = 'acme-manufacturing'
    on conflict (organization_id) do update set enabled = true, stopped = false;
insert into public.assistant_budgets (day, spent_usd, reserved_usd) values ('2026-01-10', 1, 2.5);
do $$
declare
    acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
    pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
    artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
    freezer bigint := nextval('public.devices_id_seq');
    fan bigint := nextval('public.devices_id_seq');
begin
    insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', freezer, 'uuid', 'a7c0ffee-0000-4000-8000-00000000d001', 'code', 'freezer-01',
        'name', 'Freezer 01', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'applied_generation', 2,
        'applied_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c001', 'desired_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c001',
        'last_applied_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c001')) made;
    insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', fan, 'uuid', 'a7c0ffee-0000-4000-8000-00000000d002', 'code', 'fan-02',
        'name', 'Freezer fan 02', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'applied_generation', 1,
        'applied_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c002', 'desired_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c002',
        'last_applied_configuration_uuid', 'a7c0ffee-0000-4000-8000-00000000c002')) made;
    insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
        ('a7c0ffee-0000-4000-8000-00000000c001', freezer, artifact, 2, repeat('a', 64), jsonb_build_object(
            'profile_canonical_json', '{"parameters":[{"uuid":"a7c0ffee-0000-4000-8000-00000000a001","key":"temperature","label":"Temperature","kind":"measurement","data_type":"number","unit":"°C","accepts_command":false,"reports_state":true,"reporting":{"stale_after_seconds":900}}]}',
            'mappings', '[{"parameter_uuid":"a7c0ffee-0000-4000-8000-00000000a001","metric":"temperature"}]'::jsonb), '2026-01-10 09:00:00+00'),
        ('a7c0ffee-0000-4000-8000-00000000c002', fan, artifact, 1, repeat('b', 64), jsonb_build_object(
            'profile_canonical_json', '{"parameters":[{"uuid":"a7c0ffee-0000-4000-8000-00000000a002","key":"fan","label":"Fan","kind":"setting","data_type":"boolean","accepts_command":true,"reports_state":true}]}',
            'mappings', '[{"parameter_uuid":"a7c0ffee-0000-4000-8000-00000000a002","command_metric":"fan/set"}]'::jsonb), '2026-01-10 09:00:00+00');
    insert into public.geofences (uuid, organization_id, name, geometry, revision, created_at, updated_at) values
        ('a7c0ffee-0000-4000-8000-00000000f001', acme, 'Loading yard', '{"type":"Polygon","coordinates":[[[-79.4,43.6],[-79.39,43.6],[-79.39,43.61],[-79.4,43.6]]]}', 1, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
end
$$;
insert into public.assistant_conversations (id, organization_id, user_id, title, scope, onboarding_state, created_at, updated_at)
select c.id::uuid, o.id, u.id, c.title, 'automation', c.state::json, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
from (values
    ('a7c0ffee-0000-4000-8000-0000000000c1', 'Yard watch', '{"target":{"name":"Yard watch","draft_revision":3,"workflow":{"schema_version":"automation-workflow.v2","uuid":null,"version_uuid":null,"organization_uuid":null,"bindings":[{"role":"temperature","device_uuid":"a7c0ffee-0000-4000-8000-00000000d001","configuration_uuid":"a7c0ffee-0000-4000-8000-00000000c009","generation":1,"parameter_uuid":"a7c0ffee-0000-4000-8000-00000000a001","data_type":"number","unit":"°C","fresh_seconds":1800}],"nodes":[{"id":"reading","type":"source.parameter.v1","config":{"binding":"temperature"}},{"id":"yard","type":"condition.geofence.v1","config":{"geometry":{"type":"Polygon","coordinates":[[[-79.4,43.6],[-79.39,43.6],[-79.39,43.61],[-79.4,43.6]]]},"empty":{}}}],"edges":[{"from":"reading","to":"yard"}]}}}'),
    ('a7c0ffee-0000-4000-8000-0000000000c2', 'Freezer alarm', '{"target":{"name":"Freezer alarm","draft_revision":null,"workflow":{"schema_version":"automation-workflow.v2","uuid":null,"version_uuid":null,"organization_uuid":null,"bindings":[],"nodes":[],"edges":[]}}}'),
    ('a7c0ffee-0000-4000-8000-0000000000c3', 'Failures', '{"target":{"name":"Failures","draft_revision":null,"workflow":{"schema_version":"automation-workflow.v2","uuid":null,"version_uuid":null,"organization_uuid":null,"bindings":[],"nodes":[],"edges":[]}}}'),
    ('a7c0ffee-0000-4000-8000-0000000000c4', 'Many steps', '{"target":{"name":"Many steps","draft_revision":null,"workflow":{"schema_version":"automation-workflow.v2","uuid":null,"version_uuid":null,"organization_uuid":null,"bindings":[],"nodes":[],"edges":[]}}}'),
    ('a7c0ffee-0000-4000-8000-0000000000c5', 'Fan control', '{"target":{"name":"Fan control","draft_revision":1,"workflow":{"schema_version":"automation-workflow.v2","uuid":null,"version_uuid":null,"organization_uuid":null,"bindings":[],"nodes":[],"edges":[]}}}')
) as c (id, title, state)
join public.users u on u.email = 'admin@example.test'
join public.organizations o on o.slug = 'acme-manufacturing';
insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, answer, execution_context, reserved_usd, created_at, updated_at)
select r.id::uuid, r.conversation::uuid, r.request::uuid, r.status, r.prompt, r.answer, r.execution::json, r.reserved, r.at::timestamp, r.at::timestamp
from (values
    ('a7c0ffee-0000-4000-8000-0000000001a0', 'a7c0ffee-0000-4000-8000-0000000000c1', 'a7c0ffee-0000-4000-8000-0000000002a0', 'completed', 'Why did it alert at night?', 'The yard reading crossed the boundary at 02:10.', '{"evaluation":{"id":"ev-yard-7"},"trace":[]}', 0, '2026-01-10 09:00:30'),
    ('a7c0ffee-0000-4000-8000-0000000001a1', 'a7c0ffee-0000-4000-8000-0000000000c1', 'a7c0ffee-0000-4000-8000-0000000002a1', 'queued', 'What does this draft do?', null, null, 0.25, '2026-01-10 09:01:00'),
    ('a7c0ffee-0000-4000-8000-0000000001a2', 'a7c0ffee-0000-4000-8000-0000000000c1', 'a7c0ffee-0000-4000-8000-0000000002a2', 'queued', 'Explain this run.', null,
        '{"evaluation":{"id":"ev-yard-9","deployment_generation":4,"draft_revision":3,"citation":"[evaluation]"},"trace":[{"node_id":"yard","output":true,"citation":"[step:1]"}],"actions":[],"captured_at":"2026-01-10T08:59:00Z","empty":{}}', 0.25, '2026-01-10 09:02:00'),
    ('a7c0ffee-0000-4000-8000-0000000001b1', 'a7c0ffee-0000-4000-8000-0000000000c2', 'a7c0ffee-0000-4000-8000-0000000002b1', 'queued', 'Alert me when Freezer 01 is warmer than -10 °C, and say which fan to use.', null, null, 0.25, '2026-01-10 09:03:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d1', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d1', 'queued', 'Try some things.', null, null, 0.25, '2026-01-10 09:04:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d2', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d2', 'queued', 'Stream an error.', null, null, 0.25, '2026-01-10 09:05:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d3', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d3', 'queued', 'Fail on the server.', null, null, 0.25, '2026-01-10 09:06:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d4', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d4', 'queued', 'Cost too much.', null, null, 0.25, '2026-01-10 09:07:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d5', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d5', 'queued', 'Stop half way.', null, null, 0.25, '2026-01-10 09:08:00'),
    ('a7c0ffee-0000-4000-8000-0000000001d6', 'a7c0ffee-0000-4000-8000-0000000000c3', 'a7c0ffee-0000-4000-8000-0000000002d6', 'cancelled', 'Never mind.', null, null, 0, '2026-01-10 09:09:00'),
    ('a7c0ffee-0000-4000-8000-0000000001e1', 'a7c0ffee-0000-4000-8000-0000000000c4', 'a7c0ffee-0000-4000-8000-0000000002e1', 'queued', 'Keep looking at the schema.', null, null, 0.25, '2026-01-10 09:10:00'),
    ('a7c0ffee-0000-4000-8000-0000000001f1', 'a7c0ffee-0000-4000-8000-0000000000c5', 'a7c0ffee-0000-4000-8000-0000000002f1', 'queued', 'Turn the fan on when the freezer is warm.', null, null, 0.25, '2026-01-10 09:11:00')
) as r (id, conversation, request, status, prompt, answer, execution, reserved, at);
SQL;
DB::unprepared($autoSetup);
$examples['assistant-automation-replies.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $autoSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$autoOrder = [];
// One reply the worker takes: what it asked the provider and the runtime, in order, and
// what each answered. The provider's answers are taken in turn; the runtime answers by path.
$autoJob = static function (string $name, string $run, array $answers, array $runtime = []) use (&$examples, &$autoOrder): void {
    $asked = [];
    $given = [];
    $queue = $answers;
    $before = DB::table('assistant_proposals')->pluck('id')->all();
    // A fresh client: Http::fake adds its stubs to those already there, and the first answers.
    Http::swap(new HttpFactory(app('events')));
    Http::fake(function ($request) use (&$asked, &$given, &$queue, $runtime) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $path = $url['path'] ?? '/';
        $asked[] = ['method' => $request->method(), 'path' => $path, 'query' => (object) $query,
            'headers' => collect(['Authorization', 'x-api-key', 'anthropic-version', 'anthropic-beta', 'Accept', 'Content-Type'])
                ->mapWithKeys(fn (string $header): array => [$header => $request->header($header)[0] ?? null])->all(),
            'body' => $request->body() === '' ? null : json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)];
        if (str_starts_with($path, '/internal/')) {
            $answer = $runtime[$path] ?? ['status' => 500, 'body' => '{}'];
        } else {
            $answer = count($queue) > 1 ? array_shift($queue) : ($queue[0] ?? ['status' => 500, 'body' => '{}']);
        }
        $given[] = $answer;

        return Http::response($answer['body'] ?? '', $answer['status'] ?? 200,
            ['Content-Type' => $answer['type'] ?? 'application/json', ...($answer['headers'] ?? [])]);
    });
    (new RunAssistant($run))->handle();
    // A proposal's id is made while answering, and the provider is shown it in a tool's
    // result: those places hold a UUID made then.
    $made = DB::table('assistant_proposals')->whereNotIn('id', $before)->pluck('id')->all();
    $within = static function (mixed $value, string $at) use (&$within, $made): array {
        if (is_string($value)) {
            foreach ($made as $id) {
                if (str_contains($value, $id)) {
                    return [$at];
                }
            }

            return [];
        }
        $places = [];
        foreach ((is_object($value) ? get_object_vars($value) : (is_array($value) ? $value : [])) as $key => $item) {
            $places = [...$places, ...$within($item, $at === '' ? (string) $key : "{$at}.{$key}")];
        }

        return $places;
    };
    $examples[$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['run' => $run], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null],
        ...($asked === [] ? [] : ['runtimes' => array_map(static function (array $one, array $answer) use ($within): array {
            $generated = $one['path'] === '/internal/dag/compile' ? ['workflow.uuid', 'workflow.version_uuid'] : [];
            $inside = $within($one['body'], '');

            return ['request' => [...$one, ...($generated === [] ? [] : ['generated' => $generated]), ...($inside === [] ? [] : ['generated_within' => $inside])],
                'response' => ['status' => $answer['status'] ?? 200, 'body' => $answer['body'] ?? '',
                    ...(isset($answer['headers']) ? ['headers' => $answer['headers']] : []), ...(isset($answer['type']) ? ['type' => $answer['type']] : [])]];
        }, $asked, $given)])];
    $autoOrder[] = $name;
};
$autoSql = static function (string $name, string $sql) use (&$examples, &$autoOrder): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $autoOrder[] = $name;
};

// A provider stream: each event as the provider sends it.
$sse = static fn (array $events): string => implode('', array_map(static fn (array $event): string => 'event: '.$event['type']."\ndata: "
    .json_encode($event, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n\n", $events));
$stream = static fn (string $body): array => ['body' => $body, 'type' => 'text/event-stream'];

// An OpenAI Responses stream of output items: reasoning, text (sent in two pieces) and
// function calls (their arguments in two pieces).
$openAiStream = static function (array $items, array $usage = ['input_tokens' => 1200, 'output_tokens' => 80], string $status = 'completed', bool $complete = true) use ($sse, $stream): array {
    static $response = 0;
    $id = 'resp_auto_'.(++$response);
    $events = [['type' => 'response.created', 'response' => ['id' => $id, 'object' => 'response', 'status' => 'in_progress', 'model' => 'gpt-5.4-mini-2026-03-17', 'output' => []]]];
    $output = [];
    foreach ($items as $index => $item) {
        if ($item['type'] === 'reasoning') {
            $done = ['id' => $item['id'], 'type' => 'reasoning', 'summary' => [], 'encrypted_content' => $item['encrypted']];
            $events[] = ['type' => 'response.output_item.added', 'output_index' => $index, 'item' => ['id' => $item['id'], 'type' => 'reasoning', 'summary' => []]];
            $events[] = ['type' => 'response.output_item.done', 'output_index' => $index, 'item' => $done];
        } elseif ($item['type'] === 'message') {
            $done = ['id' => $item['id'], 'type' => 'message', 'status' => 'completed',
                'content' => [['type' => 'output_text', 'annotations' => [], 'logprobs' => [], 'text' => $item['text']]], 'role' => 'assistant', 'metadata' => new stdClass];
            $events[] = ['type' => 'response.output_item.added', 'output_index' => $index, 'item' => ['id' => $item['id'], 'type' => 'message', 'status' => 'in_progress', 'content' => [], 'role' => 'assistant']];
            $half = intdiv(mb_strlen($item['text']), 2);
            foreach ([mb_substr($item['text'], 0, $half), mb_substr($item['text'], $half)] as $piece) {
                $events[] = ['type' => 'response.output_text.delta', 'item_id' => $item['id'], 'output_index' => $index, 'content_index' => 0, 'delta' => $piece];
            }
            $events[] = ['type' => 'response.output_text.done', 'item_id' => $item['id'], 'output_index' => $index, 'content_index' => 0, 'text' => $item['text']];
            $events[] = ['type' => 'response.output_item.done', 'output_index' => $index, 'item' => $done];
        } else {
            $arguments = json_encode(['action' => $item['action'], 'arguments_json' => is_string($item['arguments']) ? $item['arguments'] : json_encode($item['arguments'], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
            $done = ['id' => $item['id'], 'type' => 'function_call', 'status' => 'completed', 'arguments' => $arguments, 'call_id' => $item['call'], 'name' => 'WorkflowAssistantTools'];
            $events[] = ['type' => 'response.output_item.added', 'output_index' => $index, 'item' => [...$done, 'status' => 'in_progress', 'arguments' => '']];
            $half = intdiv(strlen($arguments), 2);
            foreach ([substr($arguments, 0, $half), substr($arguments, $half)] as $piece) {
                $events[] = ['type' => 'response.function_call_arguments.delta', 'item_id' => $item['id'], 'output_index' => $index, 'delta' => $piece];
            }
            $events[] = ['type' => 'response.function_call_arguments.done', 'item_id' => $item['id'], 'output_index' => $index, 'arguments' => $arguments];
            $events[] = ['type' => 'response.output_item.done', 'output_index' => $index, 'item' => $done];
        }
        $output[] = $done;
    }
    if ($complete) {
        $events[] = ['type' => 'response.completed', 'response' => ['id' => $id, 'object' => 'response', 'status' => $status, 'model' => 'gpt-5.4-mini-2026-03-17', 'output' => $output,
            'usage' => [...$usage, 'input_tokens_details' => ['cached_tokens' => 256], 'output_tokens_details' => ['reasoning_tokens' => 12]]]];
    }

    return $stream($sse($events));
};
$say = static fn (string $id, string $text): array => ['type' => 'message', 'id' => $id, 'text' => $text];
$call = static fn (string $id, string $action, array|string $arguments): array => ['type' => 'call', 'id' => 'fc_'.$id, 'call' => 'call_'.$id, 'action' => $action, 'arguments' => $arguments];
$think = static fn (string $id): array => ['type' => 'reasoning', 'id' => 'rs_'.$id, 'encrypted' => 'ENC/'.$id.'+=='];

// An Anthropic Messages stream of content blocks.
$anthropicStream = static function (array $blocks, string $stop) use ($sse, $stream): array {
    $events = [['type' => 'message_start', 'message' => ['id' => 'msg_auto', 'type' => 'message', 'role' => 'assistant', 'model' => 'claude-haiku-5-5', 'content' => [],
        'stop_reason' => null, 'usage' => ['input_tokens' => 900, 'cache_creation_input_tokens' => 40, 'cache_read_input_tokens' => 300, 'output_tokens' => 1]]]];
    foreach ($blocks as $index => $block) {
        if ($block['type'] === 'thinking') {
            $events[] = ['type' => 'content_block_start', 'index' => $index, 'content_block' => ['type' => 'thinking', 'thinking' => '', 'signature' => '']];
            $events[] = ['type' => 'content_block_delta', 'index' => $index, 'delta' => ['type' => 'thinking_delta', 'thinking' => $block['text']]];
            $events[] = ['type' => 'content_block_delta', 'index' => $index, 'delta' => ['type' => 'signature_delta', 'signature' => 'SIG/'.$index.'==']];
        } elseif ($block['type'] === 'text') {
            $events[] = ['type' => 'content_block_start', 'index' => $index, 'content_block' => ['type' => 'text', 'text' => '']];
            foreach (mb_str_split($block['text'], max(1, intdiv(mb_strlen($block['text']), 2))) as $piece) {
                $events[] = ['type' => 'content_block_delta', 'index' => $index, 'delta' => ['type' => 'text_delta', 'text' => $piece]];
            }
        } else {
            $input = json_encode(['action' => $block['action'], 'arguments_json' => json_encode($block['arguments'], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
            $events[] = ['type' => 'content_block_start', 'index' => $index, 'content_block' => ['type' => 'tool_use', 'id' => $block['id'], 'name' => 'WorkflowAssistantTools', 'input' => new stdClass]];
            foreach (str_split($input, max(1, intdiv(strlen($input), 2))) as $piece) {
                $events[] = ['type' => 'content_block_delta', 'index' => $index, 'delta' => ['type' => 'input_json_delta', 'partial_json' => $piece]];
            }
        }
        $events[] = ['type' => 'content_block_stop', 'index' => $index];
    }
    $events[] = ['type' => 'message_delta', 'delta' => ['stop_reason' => $stop, 'stop_sequence' => null], 'usage' => ['output_tokens' => 140]];
    $events[] = ['type' => 'message_stop'];

    return $stream($sse($events));
};

// What the runtime answers: its node types, what it knows of the devices' rhythm, and a
// graph it compiles with a warning.
$autoRuntime = [
    '/internal/dag/node-types' => ['body' => json_encode([
        ['type' => 'source.parameter.v1', 'label' => 'Device reading', 'config' => ['binding' => 'string']],
        ['type' => 'condition.threshold.v1', 'label' => 'Threshold', 'config' => ['operator' => ['>', '<'], 'value' => 'number']],
        ['type' => 'action.alert.v1', 'label' => 'Alert', 'config' => ['title' => 'string']],
    ], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)],
    '/internal/connectivity' => ['body' => json_encode(['devices' => [
        ['device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d001', 'reporting_interval_seconds' => 300, 'last_heard_at' => '2026-01-10T08:59:40Z', 'last_observed_at' => '2026-01-10T08:59:10Z'],
        ['device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d002', 'reporting_interval_seconds' => 60, 'last_heard_at' => '2026-01-10T08:59:40Z', 'last_observed_at' => '2026-01-09T08:59:10Z'],
    ]], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)],
    '/internal/dag/compile' => ['body' => json_encode(['valid' => true, 'diagnostics' => [['node_id' => 'warm', 'severity' => 'warning', 'message' => 'The threshold has no hysteresis.']],
        'definition' => ['schema_version' => 'automation-workflow.v2', 'uuid' => 'a7c0ffee-0000-4000-8000-0000000009f1', 'version_uuid' => 'a7c0ffee-0000-4000-8000-0000000009f2',
            'organization_uuid' => 'a7c0ffee-0000-4000-8000-0000000009f3',
            'bindings' => [['role' => 'temperature', 'device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d001', 'configuration_uuid' => 'a7c0ffee-0000-4000-8000-00000000c001', 'generation' => 2,
                'parameter_uuid' => 'a7c0ffee-0000-4000-8000-00000000a001', 'data_type' => 'number', 'unit' => '°C', 'fresh_seconds' => 600]],
            'nodes' => [['id' => 'reading', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'temperature']], ['id' => 'warm', 'type' => 'condition.threshold.v1', 'config' => ['operator' => '>', 'value' => -10]],
                ['id' => 'alert', 'type' => 'action.alert.v1', 'config' => ['title' => 'Freezer warm']]],
            'edges' => [['from' => 'reading', 'to' => 'warm'], ['from' => 'warm', 'to' => 'alert']]],
        'definition_hash' => str_repeat('d', 64)], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)],
];
$freezerAlarm = ['schema_version' => 'automation-workflow.v2', 'uuid' => null, 'version_uuid' => null, 'organization_uuid' => null,
    // Written as models write them: a whole number as text, a UUID in capitals, the configuration and freshness left out.
    'bindings' => [['role' => 'temperature', 'device_uuid' => 'A7C0FFEE-0000-4000-8000-00000000D001', 'generation' => '2',
        'parameter_uuid' => 'a7c0ffee-0000-4000-8000-00000000a001', 'data_type' => 'number', 'unit' => '°C']],
    'nodes' => [['id' => 'reading', 'type' => 'source.parameter.v1', 'config' => ['binding' => 'temperature']], ['id' => 'warm', 'type' => 'condition.threshold.v1', 'config' => ['operator' => '>', 'value' => -10]],
        ['id' => 'alert', 'type' => 'action.alert.v1', 'config' => ['title' => 'Freezer warm']]],
    'edges' => [['from' => 'reading', 'to' => 'warm'], ['from' => 'warm', 'to' => 'alert']]];

// A text answer about a draft with a boundary and an outdated binding, after an earlier
// question about one of its runs.
$autoJob('assistant-automation-replies.explained', 'a7c0ffee-0000-4000-8000-0000000001a1', [$openAiStream([
    $think('a1'), $say('msg_a1', 'It reads **Freezer 01** and checks whether it is inside `Loading yard`.'),
])]);
// A run explained from its evidence alone.
$autoJob('assistant-automation-replies.execution', 'a7c0ffee-0000-4000-8000-0000000001a2', [$openAiStream([
    $say('msg_a2', 'The yard step was true [step:1] in generation 4 [evaluation].'),
])]);
// Discovery, a preview the compiler warns about, then the answer: three steps, the text
// of each its own paragraph.
$autoJob('assistant-automation-replies.drafted', 'a7c0ffee-0000-4000-8000-0000000001b1', [
    $openAiStream([$think('b1'), $say('msg_b1', 'Let me look up the freezer.'), $call('b1', 'discover', ['device_search' => 'Freezer', 'control_search' => 'fan', 'geofence_search' => 'yard'])]),
    $openAiStream([$think('b2'), $call('b2', 'preview_workflow', ['summary' => 'Alert when Freezer 01 is warmer than -10 °C', 'workflow' => $freezerAlarm])]),
    $openAiStream([$say('msg_b3', 'I drafted an alert for **Freezer 01**; review it in the editor. Use `Freezer fan 02` to cool it.')], ['input_tokens' => 2600, 'output_tokens' => 90]),
], $autoRuntime);
// Tools refused: an unknown action, arguments that are not JSON, a page that cannot be,
// devices to control by a page that cannot be, a geometry the draft does not have, then
// the answer.
$autoJob('assistant-automation-replies.refused', 'a7c0ffee-0000-4000-8000-0000000001d1', [
    $openAiStream([$call('d1', 'delete_everything', [])]),
    $openAiStream([$call('d2', 'find_devices', '{not json')]),
    $openAiStream([$call('d3', 'find_geofences', ['page' => 0])]),
    $openAiStream([$call('d4', 'find_devices', ['controllable' => true, 'page' => 'second'])]),
    $openAiStream([$call('d5', 'preview_workflow', ['summary' => 'Yard', 'workflow' => ['schema_version' => 'automation-workflow.v2', 'bindings' => [],
        'nodes' => [['id' => 'yard', 'type' => 'condition.geofence.v1', 'config' => ['geometry' => ['draft_geometry' => 'elsewhere']]]], 'edges' => []]])]),
    $openAiStream([$call('d6', 'find_devices', ['device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d002', 'controllable' => true])]),
    $openAiStream([$say('msg_d7', 'Those requests were refused.')]),
], $autoRuntime);
// The provider reports an error in its stream.
$autoJob('assistant-automation-replies.stream-error', 'a7c0ffee-0000-4000-8000-0000000001d2', [$stream($sse([
    ['type' => 'response.created', 'response' => ['id' => 'resp_error', 'model' => 'gpt-5.4-mini-2026-03-17', 'output' => []]],
    ['type' => 'response.output_text.delta', 'item_id' => 'msg_e', 'delta' => 'Starting'],
    ['type' => 'error', 'code' => 'server_error', 'message' => 'The server had an error while processing your request.'],
]))]);
// The provider refuses the request.
$autoJob('assistant-automation-replies.server-error', 'a7c0ffee-0000-4000-8000-0000000001d3', [
    ['status' => 500, 'body' => json_encode(['error' => ['message' => 'Internal error with sk-recorded-environment-openai-0001.', 'type' => 'server_error', 'code' => 'internal']], JSON_THROW_ON_ERROR)],
]);
// A reply that costs more than it held.
$autoJob('assistant-automation-replies.budget', 'a7c0ffee-0000-4000-8000-0000000001d4', [$openAiStream([$say('msg_d4', 'A very long answer.')], ['input_tokens' => 400000, 'output_tokens' => 30000])]);
// A stream that ends before the step completes.
$autoJob('assistant-automation-replies.incomplete', 'a7c0ffee-0000-4000-8000-0000000001d5', [$openAiStream([$say('msg_d5', 'Half an answer')], complete: false)]);
// A reply stopped before the worker took it is left alone.
$autoJob('assistant-automation-replies.cancelled', 'a7c0ffee-0000-4000-8000-0000000001d6', []);
// Eight steps that all ask for the schema: the eighth's call is not run, and there is no ninth.
$autoJob('assistant-automation-replies.steps', 'a7c0ffee-0000-4000-8000-0000000001e1', array_map(
    static fn (int $step): array => $openAiStream([$say('msg_e'.$step, "Step {$step}."), $call('e'.$step, 'schema', [])]), range(1, 8)), $autoRuntime);
// Claude: thinking, a device found by its UUID, a preview refused for an outdated binding, then the answer.
$autoSql('assistant-automation-replies.anthropic', <<<'SQL'
insert into public.assistant_settings (scope_key, provider, model, daily_budget_usd, run_budget_usd, revision, created_at, updated_at)
values ('platform', 'anthropic', 'claude-haiku-5-5', 5, 0.25, 1, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
SQL);
$autoJob('assistant-automation-replies.claude', 'a7c0ffee-0000-4000-8000-0000000001f1', [
    $anthropicStream([['type' => 'thinking', 'text' => 'Find the fan first.'], ['type' => 'text', 'text' => 'Finding the fan.'],
        ['type' => 'tool_use', 'id' => 'toolu_f1', 'action' => 'find_devices', 'arguments' => ['device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d002', 'controllable' => true]]], 'tool_use'),
    $anthropicStream([['type' => 'tool_use', 'id' => 'toolu_f2', 'action' => 'preview_workflow', 'arguments' => ['summary' => 'Fan on when warm', 'workflow' => [
        'schema_version' => 'automation-workflow.v2', 'bindings' => [['role' => 'fan', 'device_uuid' => 'a7c0ffee-0000-4000-8000-00000000d002', 'configuration_uuid' => 'a7c0ffee-0000-4000-8000-00000000c009',
            'generation' => 1, 'parameter_uuid' => 'a7c0ffee-0000-4000-8000-00000000a002', 'data_type' => 'boolean', 'unit' => null, 'fresh_seconds' => 120]],
        'nodes' => [], 'edges' => []]]]], 'tool_use'),
    $anthropicStream([['type' => 'text', 'text' => 'The fan was reconfigured; I need its current configuration.']], 'end_turn'),
], $autoRuntime);

$autoEffects = <<<'SQL'
select json_build_object(
    'runs', (select json_agg(json_build_object('id', id, 'status', status, 'answer', answer, 'usage', usage, 'cost_usd', cost_usd::float8, 'reserved_usd', reserved_usd::float8,
        'error_code', error_code, 'error_message', error_message, 'started', started_at is not null, 'finished', finished_at is not null) order by id) from public.assistant_runs),
    'streamed', (select json_agg(json_build_object('run', run_id, 'text', text) order by run_id) from (select run_id, string_agg(payload->>'delta', '' order by id) as text
        from public.assistant_events where type = 'text_delta' group by run_id) streamed),
    'events', (select json_agg(json_build_object('run', run_id, 'type', type, 'payload', payload::jsonb - 'proposal_id', 'proposal', jsonb_exists(payload::jsonb, 'proposal_id')) order by id)
        from public.assistant_events where type <> 'text_delta'),
    'proposals', (select json_agg(json_build_object('run', run_id, 'conversation', conversation_id, 'section', section, 'summary', summary, 'status', status, 'draft_revision', draft_revision,
        'before', before, 'changes', changes, 'evidence', evidence, 'diagnostics', diagnostics, 'content_hash', content_hash) order by run_id, created_at) from public.assistant_proposals),
    'conversations', (select json_agg(json_build_object('id', id, 'touched', updated_at <> '2026-01-10 09:00:00') order by id) from public.assistant_conversations),
    'budgets', (select json_agg(json_build_object('day', day, 'spent_usd', spent_usd::float8, 'reserved_usd', reserved_usd::float8)) from public.assistant_budgets)
) as effects
SQL;
$examples['assistant-automation-replies.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $autoEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($autoEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['assistant-automation-replies.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $autoOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::unprepared(<<<'SQL'
delete from public.assistant_events;
delete from public.assistant_proposals;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.assistant_settings;
delete from public.geofences where uuid = 'a7c0ffee-0000-4000-8000-00000000f001';
delete from public.device_configurations where uuid::text like 'a7c0ffee-0000-4000-8000-00000000c00%';
delete from public.devices where uuid::text like 'a7c0ffee-0000-4000-8000-00000000d00%';
SQL);
if ($autoWasEnabled) {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->update((array) $autoWasEnabled);
} else {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->delete();
}
Cache::forget('automation.dag.node-types');
Http::fake();
$autoEnv(array_map(static fn (): ?string => null, $autoEnvironment));
$app = $boot();
