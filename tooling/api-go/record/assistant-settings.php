<?php

declare(strict_types=1);

/*
 * The admin AI assistant settings (spec 041, T077, Part 13a): what a super
 * administrator sees, saving the provider, model, limits and a key, removing a key,
 * and testing a connection against a fake provider. Run by record-examples.php, in
 * its scope; it leaves the settings as it found them.
 *
 * `assistant-settings.order` lists the requests in the order they were made. The
 * provider is the fake runtime under /openai/v1 and /anthropic/v1: what the PHP
 * application sent it is kept with each example, as the runtime's requests are.
 */

use App\Domain\Assistant\Models\AssistantProviderKey;
use App\Domain\Assistant\Models\AssistantSetting;

$assistantEnv = static function (array $variables): void {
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
$assistantEnv([
    'IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'false',
    'IOT_ASSISTANT_PROVIDER' => 'openai', 'IOT_ASSISTANT_MODEL' => '',
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5', 'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25',
    // A key in the environment for OpenAI only: Anthropic's comes from the page.
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => '',
    'OPENAI_URL' => 'http://runtime.test:8081/openai/v1', 'ANTHROPIC_URL' => 'http://runtime.test:8081/anthropic/v1',
]);
$app = $boot();
AssistantProviderKey::query()->delete();
AssistantSetting::query()->delete();
DB::table('assistant_budgets')->delete();
DB::table('assistant_budgets')->insert(['day' => now()->toDateString(), 'spent_usd' => 1.25, 'reserved_usd' => 0.5]);
DB::table('assistant_budgets')->insert(['day' => now()->subDay()->toDateString(), 'spent_usd' => 4, 'reserved_usd' => 0]);
// Each person's plain throttle is one counter (throttle:6,1 on the test): earlier sections spent some.
DB::table('cache')->where('key', 'like', '%'.sha1((string) $chief->getKey()).'%')->delete();

$assistantOrder = [];
$assistantPath = '/api/v1/admin/assistant-settings';
// The settings' times: when they and each saved key were saved.
$assistantStamps = static function (string $name) use (&$examples): void {
    $body = $examples[$name]['response']['body'] ?? null;
    $moments = [];
    if (isset($body->data->updated_at)) {
        $moments[] = 'data.updated_at';
    }
    foreach ($body->data->providers ?? [] as $index => $provider) {
        if (isset($provider->key->updated_at)) {
            $moments[] = "data.providers.{$index}.key.updated_at";
        }
    }
    if ($moments !== []) {
        $examples[$name]['moments'] = $moments;
    }
    // A provider's own failures name the provider Laravel AI built for the test, by a hash of its address.
    if (isset($body->data->error) && str_contains($body->data->error, '[ondemand_')) {
        $examples[$name]['patterned'] = ['data.error' => '^'.preg_quote(preg_replace('/ondemand_[0-9a-f]{32}/', 'HASH', $body->data->error), '/') .'$'];
        $examples[$name]['patterned']['data.error'] = str_replace('HASH', 'ondemand_[0-9a-f]{32}', $examples[$name]['patterned']['data.error']);
    }
    if (isset($body->data->latency_ms)) {
        $examples[$name]['numbered'] = ['data.latency_ms'];
    }
};
$assistantSend = static function ($browser, string $name, string $method, string $path, ?array $body, int $status, string $what, array $answers = [])
    use (&$assistantOrder, $expect, $assistantStamps): void {
    $browser->runtimeAnswers = $answers;
    $expect($browser->send($name, $method, $path, $body), $status, $what);
    $browser->runtimeAnswers = [];
    $assistantStamps($name);
    $assistantOrder[] = $name;
};
$openAiAnswer = ['status' => 200, 'body' => json_encode(['id' => 'resp_recorded', 'object' => 'response', 'status' => 'completed',
    'model' => 'gpt-5.4-mini-2026-03-17', 'output' => [['type' => 'message', 'id' => 'msg_recorded', 'role' => 'assistant', 'status' => 'completed',
        'content' => [['type' => 'output_text', 'text' => 'OK', 'annotations' => []]]]],
    'usage' => ['input_tokens' => 12, 'output_tokens' => 2, 'total_tokens' => 14]], JSON_THROW_ON_ERROR)];
$anthropicAnswer = ['status' => 200, 'body' => json_encode(['id' => 'msg_recorded', 'type' => 'message', 'role' => 'assistant',
    'model' => 'claude-haiku-5-5', 'content' => [['type' => 'text', 'text' => 'OK']], 'stop_reason' => 'end_turn',
    'usage' => ['input_tokens' => 12, 'output_tokens' => 2]], JSON_THROW_ON_ERROR)];

// Nobody but a super administrator.
$assistantGuest = $browser();
$assistantSend($assistantGuest, 'assistant-settings.show.guest', 'GET', $assistantPath, null, 401, 'the assistant settings for a guest');
$assistantAsha = $browser();
$assistantAsha->signIn('assistant-settings.login.admin', $admin->email);
$assistantOrder[] = 'assistant-settings.login.admin.csrf-cookie';
$assistantOrder[] = 'assistant-settings.login.admin';
$assistantSend($assistantAsha, 'assistant-settings.show.admin', 'GET', $assistantPath, null, 403, 'the assistant settings for an organization administrator');
$assistantSend($assistantAsha, 'assistant-settings.update.admin', 'PUT', $assistantPath, ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17',
    'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0], 403, 'an assistant settings change by an organization administrator');
$assistantSend($assistantAsha, 'assistant-settings.key.admin', 'DELETE', $assistantPath.'/keys/openai', null, 403, 'a key removal by an organization administrator');
$assistantSend($assistantAsha, 'assistant-settings.test.admin', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 403,
    'a connection test by an organization administrator');

// A super administrator without two-step is sent to set it up first.
$assistantSam = $browser();
$assistantSam->signIn('assistant-settings.login.super', $super->email);
$assistantOrder[] = 'assistant-settings.login.super.csrf-cookie';
$assistantOrder[] = 'assistant-settings.login.super';
$assistantSend($assistantSam, 'assistant-settings.show.super', 'GET', $assistantPath, null, 403, 'the assistant settings for a super administrator without two-step');

$codesUsed();
$assistantCara = $browser();
$expect($assistantCara->signIn('assistant-settings.login.chief', $chief->email), 202, 'the super administrator signs in');
$assistantOrder[] = 'assistant-settings.login.chief.csrf-cookie';
$assistantOrder[] = 'assistant-settings.login.chief';
$expect($assistantCara->send('assistant-settings.login.chief.two-step', 'POST', $twoStepPath, ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'her second step');
$assistantOrder[] = 'assistant-settings.login.chief.two-step';
$assistantSam = $assistantCara;
$assistantSend($assistantSam, 'assistant-settings.show.environment', 'GET', $assistantPath, null, 200, 'the settings the environment gives');

// What a save checks.
foreach ([
    'empty' => [],
    'unknown' => ['provider' => 'mistral', 'model' => 'large', 'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0],
    'model' => ['provider' => 'anthropic', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0],
    'absent' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'revision' => 0],
    'small' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 0, 'run_budget_usd' => 0.0001, 'revision' => -1],
    'large' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 10001, 'run_budget_usd' => 1001, 'revision' => 0],
    'text' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 'five', 'run_budget_usd' => 'a little', 'revision' => 'first'],
    'over' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 1, 'run_budget_usd' => 2, 'revision' => 0],
    'over-environment' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => null, 'run_budget_usd' => 6, 'revision' => 0],
    'key-spaces' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0,
        'api_key' => 'sk-recorded key with spaces 0001'],
    'key-short' => ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17', 'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0, 'api_key' => 'sk-short'],
    // A list for the provider fails PHP itself (it reads the provider as text), so not that one.
    'list' => ['provider' => 'openai', 'model' => ['m'], 'daily_budget_usd' => [5], 'run_budget_usd' => [1], 'revision' => [0], 'api_key' => [str_repeat('k', 30)]],
    'no-key' => ['provider' => 'anthropic', 'model' => 'claude-sonnet-5-5', 'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 0],
] as $case => $body) {
    $assistantSend($assistantSam, "assistant-settings.update.check.{$case}", 'PUT', $assistantPath, $body, 422, "an assistant settings change with {$case}");
}
$assistantSend($assistantSam, 'assistant-settings.update.stale', 'PUT', $assistantPath, ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17',
    'daily_budget_usd' => 5, 'run_budget_usd' => 0.25, 'revision' => 4], 409, 'a change from a stale page');
$assistantSend($assistantSam, 'assistant-settings.update.anthropic', 'PUT', $assistantPath, ['provider' => 'anthropic', 'model' => 'claude-sonnet-5-5',
    'daily_budget_usd' => '12.5', 'run_budget_usd' => 0.5, 'revision' => '0', 'api_key' => '  sk-ant-recorded-saved-key-0002  '], 200, 'Anthropic with a key of its own');
$assistantSend($assistantSam, 'assistant-settings.update.same', 'PUT', $assistantPath, ['provider' => 'anthropic', 'model' => 'claude-sonnet-5-5',
    'daily_budget_usd' => 12.5, 'run_budget_usd' => 0.5, 'revision' => 1, 'api_key' => 'sk-ant-recorded-saved-key-0002'], 200, 'the same settings saved again');
$assistantSend($assistantSam, 'assistant-settings.update.stale-after', 'PUT', $assistantPath, ['provider' => 'anthropic', 'model' => 'claude-haiku-5-5',
    'daily_budget_usd' => 12.5, 'run_budget_usd' => 0.5, 'revision' => 0], 409, 'a change from the page before the save');
$assistantSend($assistantSam, 'assistant-settings.update.key-only', 'PUT', $assistantPath, ['provider' => 'anthropic', 'model' => 'claude-sonnet-5-5',
    'daily_budget_usd' => 12.5, 'run_budget_usd' => 0.5, 'revision' => 1, 'api_key' => 'sk-ant-recorded-replaced-key-0003'], 200, 'a replaced key alone');
$assistantSend($assistantSam, 'assistant-settings.update.limits', 'PUT', $assistantPath, ['provider' => 'anthropic', 'model' => 'claude-haiku-5-5',
    'daily_budget_usd' => null, 'run_budget_usd' => null, 'revision' => 2, 'api_key' => null], 200, 'the limits back on the environment, another model');
$assistantSend($assistantSam, 'assistant-settings.show.saved', 'GET', $assistantPath, null, 200, 'the saved settings');
$assistantSend($assistantSam, 'assistant-settings.key.only', 'DELETE', $assistantPath.'/keys/anthropic', null, 422, 'the active provider\'s only key');
$assistantSend($assistantSam, 'assistant-settings.key.none', 'DELETE', $assistantPath.'/keys/openai', null, 200, 'a key that was never saved');
$assistantSend($assistantSam, 'assistant-settings.key.unknown', 'DELETE', $assistantPath.'/keys/mistral', null, 404, 'a provider there is none of');
$assistantSend($assistantSam, 'assistant-settings.update.openai', 'PUT', $assistantPath, ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17',
    'daily_budget_usd' => 3, 'run_budget_usd' => 3, 'revision' => 3, 'api_key' => 'sk-recorded-saved-openai-0004'], 200, 'back to OpenAI with a saved key');
$assistantSend($assistantSam, 'assistant-settings.key.anthropic', 'DELETE', $assistantPath.'/keys/anthropic', null, 200, 'Anthropic\'s key, no longer active');
$assistantSend($assistantSam, 'assistant-settings.key.openai', 'DELETE', $assistantPath.'/keys/openai', null, 200, 'the active provider\'s key, with one in the environment');

// Connection tests: six a minute for each person.
$assistantSend($assistantSam, 'assistant-settings.test.check', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'claude-haiku-5-5',
    'api_key' => 'sk short'], 422, 'a test with the wrong model and a key with a space');
$assistantSend($assistantSam, 'assistant-settings.test.no-key', 'POST', $assistantPath.'/test', ['provider' => 'anthropic', 'model' => 'claude-haiku-5-5'], 200,
    'a test of a provider with no key');
$assistantSend($assistantSam, 'assistant-settings.test.environment', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 200,
    'a test with the environment\'s key', [$openAiAnswer]);
$assistantSend($assistantSam, 'assistant-settings.test.refused', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17',
    'api_key' => ' sk-recorded-wrong-openai-0005 '], 200, 'a test of a key the provider refuses', [['status' => 401,
        'body' => json_encode(['error' => ['message' => 'Incorrect API key provided: sk-recorded-wrong-openai-0005. Your environment key sk-recorded-environment-openai-0001 works.',
            'type' => 'invalid_request_error', 'code' => 'invalid_api_key']], JSON_THROW_ON_ERROR)]]);
$assistantSend($assistantSam, 'assistant-settings.test.limited', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 200,
    'a test the provider rate limits', [['status' => 429, 'body' => json_encode(['error' => ['message' => 'Rate limit reached.']], JSON_THROW_ON_ERROR)]]);
$assistantSend($assistantSam, 'assistant-settings.test.credits', 'POST', $assistantPath.'/test', ['provider' => 'anthropic', 'model' => 'claude-opus-5-5',
    'api_key' => 'sk-ant-recorded-tested-key-0006'], 200, 'a test of an account without credit', [['status' => 400,
        'body' => json_encode(['type' => 'error', 'error' => ['type' => 'invalid_request_error', 'message' => 'Your credit balance is too low to access the Anthropic API.']], JSON_THROW_ON_ERROR)]]);
$assistantSend($assistantSam, 'assistant-settings.test.throttled', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 429,
    'a seventh test in a minute');

// A second minute's tests, replayed by a test of their own: the throttle is cleared, and
// her next sign-in takes the next step's code.
$examples['assistant-settings.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $assistantOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$assistantOrder = [];
DB::table('cache')->where('key', 'like', '%'.sha1((string) $chief->getKey()).'%')->delete();
$assistantCara = $browser();
$expect($assistantCara->signIn('assistant-settings.second.login', $chief->email), 202, 'the super administrator signs in again');
$assistantOrder[] = 'assistant-settings.second.login.csrf-cookie';
$assistantOrder[] = 'assistant-settings.second.login';
$expect($assistantCara->send('assistant-settings.second.login.two-step', 'POST', $twoStepPath,
    ['code' => $authenticator->oathTotp($chiefSecret, $authenticator->getTimestamp() + 1)]), 200, 'her second step again');
$assistantOrder[] = 'assistant-settings.second.login.two-step';
$assistantSend($assistantCara, 'assistant-settings.test.anthropic-ok', 'POST', $assistantPath.'/test', ['provider' => 'anthropic', 'model' => 'claude-haiku-5-5',
    'api_key' => 'sk-ant-recorded-tested-key-0006'], 200, 'a test of an Anthropic key that works', [$anthropicAnswer]);
$assistantSend($assistantCara, 'assistant-settings.test.unavailable', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 200,
    'a test the provider fails without a message', [['status' => 500, 'body' => 'upstream exploded']]);
$assistantSend($assistantCara, 'assistant-settings.test.overloaded', 'POST', $assistantPath.'/test', ['provider' => 'anthropic', 'model' => 'claude-sonnet-5-5',
    'api_key' => 'sk-ant-recorded-tested-key-0006'], 200, 'a test of an overloaded provider', [['status' => 503, 'body' => '{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}']]);
$assistantSend($assistantCara, 'assistant-settings.test.empty', 'POST', $assistantPath.'/test', ['provider' => 'openai', 'model' => 'gpt-5.4-mini-2026-03-17'], 200,
    'a test the provider refuses with an empty message', [['status' => 403, 'body' => '{"error":{"message":""}}']]);

$assistantEffects = <<<'SQL'
    select json_build_object(
        'settings', (select json_agg(json_build_object('scope', scope_key, 'provider', provider, 'model', model, 'daily', daily_budget_usd::text,
            'run', run_budget_usd::text, 'revision', revision, 'by', (select email from public.users where id = updated_by),
            'stamped', created_at is not null and updated_at is not null) order by id) from public.assistant_settings),
        'keys', (select json_agg(json_build_object('provider', provider, 'by', (select email from public.users where id = updated_by),
            'sealed', api_key not like 'sk-%', 'stamped', created_at is not null and updated_at is not null) order by provider) from public.assistant_provider_keys),
        'activity', (select json_agg(json_build_object('event', event, 'log', log_name, 'description', description, 'organization', organization_id,
            'subject_type', subject_type, 'subject_uuid', subject_uuid, 'causer', (select email from public.users where id = causer_id),
            'properties', properties) order by id) from public.activity_log where event like 'assistant.%')
    )::text as effects
    SQL;
$examples['assistant-settings.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $assistantEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($assistantEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['assistant-settings.second.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $assistantOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// What the settings' allowance spent today and yesterday, for a test to write.
$examples['assistant-settings.budgets'] = ['request' => ['method' => 'SQL', 'path' => '', 'headers' => new stdClass,
    'body' => "insert into public.assistant_budgets (day, spent_usd, reserved_usd) values (current_date, 1.25, 0.5), (current_date - 1, 4, 0)"],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

AssistantProviderKey::query()->delete();
AssistantSetting::query()->delete();
DB::table('assistant_budgets')->delete();
DB::table('activity_log')->where('event', 'like', 'assistant.%')->delete();
$assistantEnv(array_fill_keys(['IOT_ASSISTANT_ENABLED', 'IOT_HELP_AI_ENABLED', 'IOT_ASSISTANT_PROVIDER', 'IOT_ASSISTANT_MODEL', 'IOT_ASSISTANT_DAILY_BUDGET_USD',
    'IOT_ASSISTANT_RUN_BUDGET_USD', 'OPENAI_API_KEY', 'ANTHROPIC_API_KEY', 'OPENAI_URL', 'ANTHROPIC_URL'], null));
