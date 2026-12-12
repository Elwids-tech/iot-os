<?php

declare(strict_types=1);

/*
 * The assistant worker answering Ask Help (spec 041, T077, Part 12l): RunAssistant on a
 * Help conversation's queued reply, against a fake provider. Run by record-examples.php,
 * in its scope; it leaves the tables as it found them.
 *
 * `assistant-help-replies.setup` is the SQL both builds start from, and
 * `assistant-help-replies.order` lists what happened in order: a reply the worker took
 * (an example whose request is `JOB`, with what was asked of the provider as its
 * `runtimes`) or SQL run between them. `assistant-help-replies.effects` is what the
 * replies changed. `assistant-help-replies.disabled` is a reply taken with Ask Help
 * switched off, in a deployment of its own, and `assistant-help-replies.disabled.effects`
 * what it changed.
 */

use App\Domain\Assistant\Jobs\RunAssistant;
use App\Domain\Help\Services\HelpRetrieval;
use App\Domain\Shared\Models\User;
use Illuminate\Http\Client\Factory as HttpFactory;

$helpEnv = static function (array $variables): void {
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
$helpEnvironment = ['IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true', 'IOT_ASSISTANT_PROVIDER' => 'openai',
    'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25', 'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => 'sk-ant-recorded-environment-0002',
    'OPENAI_URL' => 'http://runtime.test:8081/openai/v1', 'ANTHROPIC_URL' => 'http://runtime.test:8081/anthropic/v1'];
$helpEnv($helpEnvironment);
$app = $boot();

// h1 the administrator's Help on the devices page (OpenAI), h2 theirs on dashboards
// (Anthropic), h3 the member's, on a page they may not read. Every reply holds the run
// allowance of US$0.25, as a message leaves it.
$helpSetup = <<<'SQL'
delete from public.assistant_events;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.assistant_settings;
insert into public.assistant_budgets (day, spent_usd, reserved_usd) values ('2026-01-10', 1, 2.5);
insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at)
select c.id::uuid, o.id, u.id, c.title, 'help', '2026-01-10 09:00:00', '2026-01-10 09:00:00'
from (values
    ('d5c0ffee-0000-4000-8000-0000000000c1', 'admin@example.test', 'Devices help'),
    ('d5c0ffee-0000-4000-8000-0000000000c2', 'admin@example.test', 'Dashboards help'),
    ('d5c0ffee-0000-4000-8000-0000000000c3', 'viewer@example.test', 'Usage help')
) as c (id, email, title)
join public.users u on u.email = c.email
join public.organizations o on o.slug = 'acme-manufacturing';
insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, help_context, reserved_usd, created_at, updated_at)
select r.id::uuid, r.conversation::uuid, r.request::uuid, r.status, r.prompt, r.context::json, 0.25, r.at::timestamp, r.at::timestamp
from (values
    ('d5c0ffee-0000-4000-8000-0000000001a1', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a1', 'queued', 'How do I add a device?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:01:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a2', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a2', 'queued', 'And how do I see its measurements?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:02:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a3', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a3', 'queued', 'Turn off pump 3 for me.', '{"key":"devices","title":"Devices"}', '2026-01-10 09:03:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a4', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a4', 'queued', 'Where is the firmware page?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:04:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a5', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a5', 'queued', 'What does archive do?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:05:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a6', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a6', 'queued', 'Explain everything about devices.', '{"key":"devices","title":"Devices"}', '2026-01-10 09:06:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a7', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a7', 'queued', 'How do I rename a device?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:07:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a8', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a8', 'cancelled', 'Never mind.', '{"key":"devices","title":"Devices"}', '2026-01-10 09:08:00'),
    ('d5c0ffee-0000-4000-8000-0000000001a9', 'd5c0ffee-0000-4000-8000-0000000000c1', 'd5c0ffee-0000-4000-8000-0000000002a9', 'queued', 'How do I delete a device?', '{"key":"devices","title":"Devices"}', '2026-01-10 09:08:30'),
    ('d5c0ffee-0000-4000-8000-0000000001b1', 'd5c0ffee-0000-4000-8000-0000000000c2', 'd5c0ffee-0000-4000-8000-0000000002b1', 'queued', 'How do I share a dashboard?', '{"key":"dashboards","title":"Dashboards"}', '2026-01-10 09:09:00'),
    ('d5c0ffee-0000-4000-8000-0000000001c1', 'd5c0ffee-0000-4000-8000-0000000000c3', 'd5c0ffee-0000-4000-8000-0000000002c1', 'queued', 'Why is my bill high?', '{"key":"billing.usage","title":"Settings · Usage"}', '2026-01-10 09:10:00')
) as r (id, conversation, request, status, prompt, context, at);
update public.assistant_runs set reserved_usd = 0 where status = 'cancelled';
SQL;
DB::unprepared($helpSetup);
$examples['assistant-help-replies.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $helpSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// The excerpts a reply on a page is given: the answers cite them.
$helpCitations = static function (string $email, string $question, string $context): array {
    $user = User::query()->where('email', $email)->firstOrFail();
    $organization = $user->organizations()->where('slug', 'acme-manufacturing')->firstOrFail();

    return array_column(app(HelpRetrieval::class)->retrieve($user, $organization, $question, $context), 'citation_id');
};

$helpOrder = [];
// One reply the worker takes: what it asked the provider, and what the provider said.
$helpJob = static function (string $name, string $run, array $answers) use (&$examples, &$helpOrder): void {
    $asked = [];
    $given = [];
    $queue = $answers;
    // A fresh client: Http::fake adds its stubs to those already there, and the first answers.
    Http::swap(new HttpFactory(app('events')));
    Http::fake(function ($request) use (&$asked, &$given, &$queue) {
        $url = parse_url($request->url());
        parse_str($url['query'] ?? '', $query);
        $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => (object) $query,
            'headers' => collect(['Authorization', 'x-api-key', 'anthropic-version', 'anthropic-beta', 'Accept', 'Content-Type'])
                ->mapWithKeys(fn (string $header): array => [$header => $request->header($header)[0] ?? null])->all(),
            'body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)];
        $answer = count($queue) > 1 ? array_shift($queue) : ($queue[0] ?? ['status' => 500, 'body' => '{}']);
        $given[] = $answer;

        return Http::response($answer['body'] ?? '', $answer['status'] ?? 200, ['Content-Type' => 'application/json', ...($answer['headers'] ?? [])]);
    });
    (new RunAssistant($run))->handle();
    $examples[$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['run' => $run], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null],
        ...($asked === [] ? [] : ['runtimes' => array_map(static fn (array $one, array $answer): array => ['request' => $one,
            'response' => ['status' => $answer['status'] ?? 200, 'body' => $answer['body'] ?? '',
                ...(isset($answer['headers']) ? ['headers' => $answer['headers']] : [])]], $asked, $given)])];
    $helpOrder[] = $name;
};
$helpSql = static function (string $name, string $sql) use (&$examples, &$helpOrder): void {
    DB::unprepared($sql);
    $examples[$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $helpOrder[] = $name;
};
$openAiAnswer = static fn (array $structured, int $input = 3200, int $output = 180): array => ['body' => json_encode([
    'id' => 'resp_recorded_help', 'object' => 'response', 'status' => 'completed', 'model' => 'gpt-5.4-mini-2026-03-17',
    'output' => [
        ['type' => 'reasoning', 'id' => 'rs_recorded_help', 'summary' => []],
        ['type' => 'message', 'id' => 'msg_recorded_help', 'status' => 'completed', 'role' => 'assistant',
            'content' => [['type' => 'output_text', 'text' => json_encode($structured, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES), 'annotations' => []]]],
    ],
    'usage' => ['input_tokens' => $input, 'input_tokens_details' => ['cached_tokens' => 1024], 'output_tokens' => $output,
        'output_tokens_details' => ['reasoning_tokens' => 64], 'total_tokens' => $input + $output],
], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)];
$anthropicAnswer = static fn (array $structured): array => ['body' => json_encode([
    'id' => 'msg_recorded_help', 'type' => 'message', 'role' => 'assistant', 'model' => 'claude-haiku-5-5',
    'content' => [['type' => 'text', 'text' => json_encode($structured, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)]],
    'stop_reason' => 'end_turn', 'stop_sequence' => null,
    'usage' => ['input_tokens' => 2800, 'output_tokens' => 210, 'cache_creation_input_tokens' => 0, 'cache_read_input_tokens' => 512],
], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)];

// A supported answer, with a link and an address taken out of it.
$cited = $helpCitations('admin@example.test', 'How do I add a device?', 'devices');
$helpJob('assistant-help-replies.supported', 'd5c0ffee-0000-4000-8000-0000000001a1', [$openAiAnswer(['answer' => "Open **Devices** and choose **Add device**. See [the guide](/help/devices#purpose) or https://example.com/devices for more.", 'supported' => true, 'citation_ids' => array_slice($cited, 0, 2)])]);
// The next question carries the first as history.
$cited = $helpCitations('admin@example.test', 'And how do I see its measurements?', 'devices');
$helpJob('assistant-help-replies.history', 'd5c0ffee-0000-4000-8000-0000000001a2', [$openAiAnswer(['answer' => 'Open the device and choose **Measurements**.', 'supported' => true, 'citation_ids' => [$cited[0]]])]);
// The model says the guides do not cover it.
$helpJob('assistant-help-replies.unsupported', 'd5c0ffee-0000-4000-8000-0000000001a3', [$openAiAnswer(['answer' => 'I cannot change devices.', 'supported' => false, 'citation_ids' => []])]);
// It cites an excerpt it was not given.
$helpJob('assistant-help-replies.invented', 'd5c0ffee-0000-4000-8000-0000000001a4', [$openAiAnswer(['answer' => 'Open **Firmware**.', 'supported' => true, 'citation_ids' => ['firmware#secret']])]);
// The provider fails: the allowance it held is spent.
$helpJob('assistant-help-replies.failed', 'd5c0ffee-0000-4000-8000-0000000001a5', [['status' => 500, 'body' => json_encode(['error' => ['message' => 'Internal error with sk-recorded-environment-openai-0001.', 'type' => 'server_error']], JSON_THROW_ON_ERROR)]]);
// An answer that costs more than the reply held.
$helpJob('assistant-help-replies.budget', 'd5c0ffee-0000-4000-8000-0000000001a6', [$openAiAnswer(['answer' => 'Long.', 'supported' => false, 'citation_ids' => []], 400000, 20000)]);
// A rate limit with a short Retry-After is tried again.
$cited = $helpCitations('admin@example.test', 'How do I rename a device?', 'devices');
$helpJob('assistant-help-replies.retried', 'd5c0ffee-0000-4000-8000-0000000001a7', [
    ['status' => 429, 'headers' => ['Retry-After' => '1'], 'body' => json_encode(['error' => ['message' => 'Rate limit reached.', 'type' => 'rate_limit_exceeded']], JSON_THROW_ON_ERROR)],
    $openAiAnswer(['answer' => 'Open the device and choose **Edit**.', 'supported' => true, 'citation_ids' => [$cited[0]]]),
]);
// The model wraps its answer in a code fence.
$cited = $helpCitations('admin@example.test', 'How do I delete a device?', 'devices');
$helpJob('assistant-help-replies.fenced', 'd5c0ffee-0000-4000-8000-0000000001a9', [['body' => json_encode([
    'id' => 'resp_recorded_fenced', 'object' => 'response', 'status' => 'completed', 'model' => 'gpt-5.4-mini-2026-03-17',
    'output' => [['type' => 'message', 'id' => 'msg_recorded_fenced', 'status' => 'completed', 'role' => 'assistant', 'content' => [['type' => 'output_text',
        'text' => "Here it is:\n```json\n".json_encode(['answer' => 'Open the device and choose **Delete**.', 'supported' => true, 'citation_ids' => [$cited[0]]], JSON_THROW_ON_ERROR)."\n```", 'annotations' => []]]]],
    'usage' => ['input_tokens' => 3000, 'output_tokens' => 90],
], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES)]]);
// A reply stopped before the worker took it is left alone.
$helpJob('assistant-help-replies.cancelled', 'd5c0ffee-0000-4000-8000-0000000001a8', []);
// Anthropic, chosen on the admin page.
$helpSql('assistant-help-replies.anthropic', <<<'SQL'
insert into public.assistant_settings (scope_key, provider, model, daily_budget_usd, run_budget_usd, revision, created_at, updated_at)
values ('platform', 'anthropic', 'claude-haiku-5-5', 5, 0.25, 1, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
SQL);
$cited = $helpCitations('admin@example.test', 'How do I share a dashboard?', 'dashboards');
$helpJob('assistant-help-replies.claude', 'd5c0ffee-0000-4000-8000-0000000001b1', [$anthropicAnswer(['answer' => 'Open the dashboard and choose **Share**.', 'supported' => true, 'citation_ids' => array_slice($cited, 0, 1)])]);
// A page the member may not read: refused before the provider is asked.
$helpJob('assistant-help-replies.unreadable', 'd5c0ffee-0000-4000-8000-0000000001c1', []);

$helpEffects = <<<'SQL'
select json_build_object(
    'runs', (select json_agg(json_build_object('id', id, 'status', status, 'answer', answer, 'usage', usage, 'cost_usd', cost_usd::float8, 'reserved_usd', reserved_usd::float8,
        'error_code', error_code, 'error_message', error_message, 'started', started_at is not null, 'finished', finished_at is not null,
        'help_context', help_context, 'help_sources', help_sources, 'help_answer', help_answer) order by id) from public.assistant_runs),
    'events', (select json_agg(json_build_object('run', run_id, 'type', type, 'payload', payload) order by id) from public.assistant_events),
    'conversations', (select json_agg(json_build_object('id', id, 'touched', updated_at <> '2026-01-10 09:00:00') order by id) from public.assistant_conversations),
    'budgets', (select json_agg(json_build_object('day', day, 'spent_usd', spent_usd::float8, 'reserved_usd', reserved_usd::float8)) from public.assistant_budgets)
) as effects
SQL;
$examples['assistant-help-replies.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $helpEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($helpEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['assistant-help-replies.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $helpOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Ask Help switched off after the question was queued: the reply fails at once.
DB::unprepared($helpSetup);
$helpEnv(['IOT_HELP_AI_ENABLED' => 'false']);
$app = $boot();
$helpOrder = [];
$helpJob('assistant-help-replies.disabled', 'd5c0ffee-0000-4000-8000-0000000001a1', []);
$examples['assistant-help-replies.disabled.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $helpEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($helpEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Leave the tables as they were found.
DB::unprepared(<<<'SQL'
delete from public.assistant_events;
delete from public.assistant_runs;
delete from public.assistant_conversations;
delete from public.assistant_budgets;
delete from public.assistant_settings;
SQL);
Http::fake();
$helpEnv(array_map(static fn (): ?string => null, $helpEnvironment));
$app = $boot();
