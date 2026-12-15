<?php

declare(strict_types=1);

/*
 * The scheduler and the console commands (spec 041, T083). Run by record-examples.php,
 * in its scope; it leaves the tables as it found them.
 *
 * `scheduler.schedule` is every task the PHP application schedules, as its scheduler
 * holds them: the command (or the closure's name), the cron expression, the overlap
 * lock's lifetime in minutes (0 for none), whether it runs in the background and on one
 * server. `scheduler.commands` is every console command the application itself defines
 * (its own classes and the closures of routes/console.php). The Go parity test
 * (tests/feature/scheduler_test.go) reads both, so a task or command added to PHP fails
 * the Go build's tests until it has a counterpart or a stated reason not to.
 *
 * Then each scheduled pruning command is run on rows made for it: `<key>.setup` is the
 * SQL both builds start from, `<key>.output` what the command said, `<key>.left` what
 * it left. Each runs in a transaction that is rolled back, so it prunes nothing of the
 * cast's, and the section runs last (its name sorts last), so what a command finds
 * besides its own rows is what the template keeps and the Go tests find.
 */

use Illuminate\Console\Scheduling\CallbackEvent;
use Illuminate\Console\Scheduling\Schedule as ScheduleRegistry;
use Illuminate\Foundation\Console\ClosureCommand;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;

$app = $boot();
// Defining the commands loads routes/console.php, and with it the schedule.
$schedulerCommands = Artisan::all();
$schedulerTasks = [];
foreach (app(ScheduleRegistry::class)->events() as $event) {
    $schedulerTasks[] = [
        // `'/usr/bin/php' 'artisan' devices:prune-ledgers` is `devices:prune-ledgers`.
        'command' => $event instanceof CallbackEvent ? null : (string) preg_replace("/^.*?'?artisan'?\\s+/", '', (string) $event->command),
        'name' => $event instanceof CallbackEvent ? $event->description : null,
        'expression' => $event->expression,
        'overlap_minutes' => $event->withoutOverlapping ? $event->expiresAt : 0,
        'background' => (bool) $event->runInBackground,
        'one_server' => (bool) $event->onOneServer,
    ];
}
$examples['scheduler.schedule'] = ['request' => ['method' => 'SCHEDULE', 'path' => 'schedule:list', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $schedulerTasks]];

$schedulerOwn = [];
foreach ($schedulerCommands as $name => $command) {
    if ($command instanceof ClosureCommand || str_starts_with($command::class, 'App\\')) {
        $schedulerOwn[] = ['name' => $name, 'description' => $command->getDescription()];
    }
}
usort($schedulerOwn, static fn (array $a, array $b): int => strcmp($a['name'], $b['name']));
$examples['scheduler.commands'] = ['request' => ['method' => 'COMMANDS', 'path' => 'list', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $schedulerOwn]];

// Runs `$line` on the rows `$setup` makes, records what it said and what `$left` reads,
// then rolls it all back. `$env` is the deployment it runs in (`<key>.env` for the Go
// test), and files go to an empty folder of their own, as the Go tests' disk does.
// $broker, when given, fakes broker-admin or the runtime with these answers in turn (the last one
// again past them); what the command asked it is kept with its output, as is an exit
// status other than 0.
$schedulerRun = static function (string $key, string $setup, string $line, string $left, array $env = [], ?array $broker = null) use (&$examples, $boot): void {
    $schedulerEnv = ['PORTAL_ADDRESSES' => 'off', 'PORTAL_ADDRESSES_DOMAIN' => '', 'PORTAL_ADDRESSES_DNS_CHECK' => 'on', 'PORTAL_ADDRESSES_CERTIFICATE_PROBE' => ''];
    foreach ($env + $schedulerEnv as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
    $boot();
    Carbon\Carbon::setTestNow();
    Carbon\CarbonImmutable::setTestNow();
    $files = sys_get_temp_dir().'/record-scheduler-'.bin2hex(random_bytes(6));
    config(['filesystems.disks.local.root' => $files]);
    $examples[$key.'.env'] = ['request' => ['method' => 'ENV', 'path' => '', 'body' => (object) $env, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    DB::beginTransaction();
    DB::unprepared($setup);
    $examples[$key.'.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $setup, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $asked = [];
    $given = [];
    if ($broker !== null) {
        Illuminate\Support\Facades\Http::preventStrayRequests();
        Illuminate\Support\Facades\Http::fake(static function (Illuminate\Http\Client\Request $request) use (&$asked, &$given, &$broker) {
            $url = parse_url($request->url());
            $asked[] = ['method' => $request->method(), 'path' => $url['path'] ?? '/', 'query' => new stdClass,
                'headers' => ['Authorization' => $request->header('Authorization')[0] ?? null, 'Accept' => $request->header('Accept')[0] ?? null],
                ...($request->method() === 'GET' ? [] : ['body' => json_decode($request->body(), false, 512, JSON_THROW_ON_ERROR)])];
            $answer = count($broker) > 1 ? array_shift($broker) : $broker[0];
            $given[] = $answer;

            return Illuminate\Support\Facades\Http::response($answer['body'] ?? '', $answer['status'] ?? 200, ['Content-Type' => 'application/json']);
        });
    }
    $exit = Artisan::call($line);
    $examples[$key.'.output'] = ['request' => ['method' => 'COMMAND', 'path' => $line, 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => Artisan::output()],
        ...($exit === 0 ? [] : ['exit' => $exit]),
        ...($asked === [] ? [] : ['runtimes' => array_map(static fn (array $one, array $answered) => ['request' => $one, 'response' => $answered], $asked, $given)])];
    $examples[$key.'.left'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $left, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($left)->left, false, 512, JSON_THROW_ON_ERROR)]];
    DB::rollBack();
    Illuminate\Support\Facades\File::deleteDirectory($files);
    foreach ($schedulerEnv as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};

// auth:prune-kept-sign-ins: a kept sign-in goes 30 days after it ended or expired.
$schedulerRun('scheduler.kept-sign-ins', <<<'SQL'
    insert into public.kept_sign_ins (uuid, user_id, secret_hash, label, created_at, expires_at, ended_at, end_reason)
    select ('00000000-0000-4000-8000-0000000e10' || n)::uuid, (select id from public.users where email = 'admin@example.test'), repeat('a', 64), 'Kept ' || n,
        now() - interval '90 days', now() - expires, now() - ended, case when ended is null then null else 'signed_out' end
      from (values ('01', interval '31 days', null::interval), ('02', interval '29 days', null), ('03', interval '-10 days', interval '31 days'),
        ('04', interval '-10 days', interval '29 days'), ('05', interval '-10 days', null)) as v(n, expires, ended)
    SQL, 'auth:prune-kept-sign-ins', <<<'SQL'
    select coalesce(json_agg(right(uuid::text, 2) order by uuid), '[]')::text as left from public.kept_sign_ins where uuid::text like '00000000-0000-4000-8000-0000000e10%'
    SQL);

// sign-ups:prune: unconfirmed after 7 days, refused after 30; a completed one stays
// without its password.
$schedulerRun('scheduler.sign-ups', <<<'SQL'
    insert into public.sign_ups (uuid, name, email, organization_name, password, state, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e20' || n)::uuid, 'Sign-up ' || n, 'sign-up-' || n || '@example.test', 'Org ' || n, 'hashed', state,
        now() - age, now() - interval '100 days'
      from (values ('01', 'waiting', interval '8 days'), ('02', 'waiting', interval '6 days'), ('03', 'refused', interval '31 days'),
        ('04', 'refused', interval '29 days'), ('05', 'completed', interval '400 days')) as v(n, state, age)
    SQL, 'sign-ups:prune', <<<'SQL'
    select coalesce(json_agg(json_build_array(right(uuid::text, 2), password is null, updated_at > now() - interval '1 hour') order by uuid), '[]')::text as left
      from public.sign_ups where uuid::text like '00000000-0000-4000-8000-0000000e20%'
    SQL);

// integrations:prune-stream-sessions: a stream session goes 30 days after it opened.
$schedulerRun('scheduler.stream-sessions', <<<'SQL'
    insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e3001', (select id from public.organizations where slug = 'acme-manufacturing'), 'Scheduler stream', '["telemetry:stream"]', '[]', null, now(), now());
    insert into public.integration_stream_sessions (integration_application_id, organization_id, opened_at, last_seen_at, device_count, last_position)
    select (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000e3001'), (select id from public.organizations where slug = 'acme-manufacturing'),
        now() - age, now() - age, 1, n
      from (values ('01', interval '31 days'), ('02', interval '29 days'), ('03', interval '30 days 1 minute')) as v(n, age)
    SQL, 'integrations:prune-stream-sessions', <<<'SQL'
    select coalesce(json_agg(last_position order by last_position), '[]')::text as left from public.integration_stream_sessions
     where integration_application_id = (select id from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000e3001')
    SQL);

// adapters:prune: deliveries and poll runs go after 7 days, outcome counts and report ids
// after 8.
$schedulerRun('scheduler.adapters', <<<'SQL'
    insert into public.device_adapters (uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, created_by, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e4001', (select id from public.organizations where slug = 'acme-manufacturing'), (select min(id) from public.device_profile_artifacts),
         'Scheduler adapter', '', '[]', '{}', 'draft', (select id from public.users where email = 'admin@example.test'), now(), now());
    insert into public.device_adapter_deliveries (uuid, organization_id, device_adapter_id, kind, source, received_at, created_at)
    select ('00000000-0000-4000-8000-0000000e41' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'),
        (select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000e4001'), 'accepted', 'webhook', now() at time zone 'utc' - age, now()
      from (values ('01', interval '8 days'), ('02', interval '6 days')) as v(n, age);
    insert into public.device_adapter_poll_runs (uuid, organization_id, device_adapter_id, run_id, started_at, outcome, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e42' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'),
        (select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000e4001'), 'run-' || n, now() at time zone 'utc' - age, 'succeeded', now(), now()
      from (values ('01', interval '8 days'), ('02', interval '6 days')) as v(n, age);
    insert into public.device_adapter_outcome_counts (device_adapter_id, organization_id, bucket, outcome, count)
    select (select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000e4001'), (select id from public.organizations where slug = 'acme-manufacturing'),
        date_trunc('minute', now() at time zone 'utc' - age), n, 1
      from (values ('01', interval '9 days'), ('02', interval '7 days')) as v(n, age);
    insert into public.device_adapter_reports (report_id, created_at)
    select 'scheduler-report-' || n, now() at time zone 'utc' - age from (values ('01', interval '9 days'), ('02', interval '7 days')) as v(n, age)
    SQL, 'adapters:prune', <<<'SQL'
    select json_build_object(
        'deliveries', (select json_agg(right(uuid::text, 2) order by uuid) from public.device_adapter_deliveries where uuid::text like '00000000-0000-4000-8000-0000000e41%'),
        'runs', (select json_agg(run_id order by run_id) from public.device_adapter_poll_runs where uuid::text like '00000000-0000-4000-8000-0000000e42%'),
        'counts', (select json_agg(outcome order by outcome) from public.device_adapter_outcome_counts where device_adapter_id = (select id from public.device_adapters where uuid = '00000000-0000-4000-8000-0000000e4001')),
        'reports', (select json_agg(report_id order by report_id) from public.device_adapter_reports where report_id like 'scheduler-report-%')
    )::text as left
    SQL);

// agents:prune: an authorization-code client nobody connected goes after a day (one a
// connection or a partner application holds stays, as does one of another grant);
// activity goes after 90 days; an open proposal past its time expires.
$schedulerRun('scheduler.agents', <<<'SQL'
    insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e50' || n)::uuid, 'Scheduler client ' || n, null, null, '["https:\/\/agent.example.com\/back"]', grants, false, now() at time zone 'utc' - age, now() at time zone 'utc' - age
      from (values ('01', '["authorization_code","refresh_token"]', interval '25 hours'), ('02', '["authorization_code","refresh_token"]', interval '23 hours'),
        ('03', '["authorization_code"]', interval '25 hours'), ('04', '["authorization_code"]', interval '25 hours'), ('05', '["client_credentials"]', interval '25 hours')) as v(n, grants, age);
    insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, oauth_client_id, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e5101', (select id from public.organizations where slug = 'acme-manufacturing'), 'Scheduler partner', '["devices:read"]', '[]', null,
         '00000000-0000-4000-8000-0000000e5004', now(), now());
    insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e5201', (select id from public.users where email = 'admin@example.test'), (select id from public.organizations where slug = 'acme-manufacturing'),
         '00000000-0000-4000-8000-0000000e5003', 'read', now() + interval '30 days', now(), now());
    insert into public.agent_activity (agent_connection_id, organization_id, user_id, tool, outcome, duration_ms, created_at)
    select (select id from public.agent_connections where uuid = '00000000-0000-4000-8000-0000000e5201'), (select id from public.organizations where slug = 'acme-manufacturing'),
        (select id from public.users where email = 'admin@example.test'), 'scheduler_' || n, 'answered', 5, now() at time zone 'utc' - age
      from (values ('01', interval '91 days'), ('02', interval '89 days')) as v(n, age);
    insert into public.agent_proposal_groups (uuid, organization_id, user_id, title, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e5301', (select id from public.organizations where slug = 'acme-manufacturing'), (select id from public.users where email = 'admin@example.test'), 'Scheduler proposals', now(), now());
    insert into public.agent_proposals (uuid, agent_proposal_group_id, kind, summary, payload, content_hash, status, expires_at, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e54' || n)::uuid, (select id from public.agent_proposal_groups where uuid = '00000000-0000-4000-8000-0000000e5301'),
        'dashboard', 'Proposal ' || n, '{}', repeat('b', 64), status, now() at time zone 'utc' + until, now() at time zone 'utc' - interval '100 days', now() at time zone 'utc' - interval '100 days'
      from (values ('01', 'open', interval '-1 minute'), ('02', 'open', interval '1 hour'), ('03', 'applied', interval '-1 day')) as v(n, status, until)
    SQL, 'agents:prune', <<<'SQL'
    select json_build_object(
        'clients', (select json_agg(right(id::text, 2) order by id) from public.oauth_clients where id::text like '00000000-0000-4000-8000-0000000e50%'),
        'activity', (select json_agg(tool order by tool) from public.agent_activity where tool like 'scheduler_%'),
        'proposals', (select json_agg(json_build_array(right(uuid::text, 2), status, updated_at > now() at time zone 'utc' - interval '1 hour') order by uuid)
            from public.agent_proposals where uuid::text like '00000000-0000-4000-8000-0000000e54%')
    )::text as left
    SQL);

// passport:purge: revoked tokens, codes and refresh tokens go, and those expired more
// than a week ago; an access token whose refresh token still works stays.
$schedulerRun('scheduler.passport', <<<'SQL'
    insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e6001', 'Scheduler purge', null, null, '[]', '["authorization_code","refresh_token"]', false, now(), now());
    insert into public.oauth_access_tokens (id, user_id, client_id, name, scopes, revoked, created_at, updated_at, expires_at)
    select 'scheduler-token-' || n, (select id from public.users where email = 'admin@example.test'), '00000000-0000-4000-8000-0000000e6001', null, '[]', revoked,
        now() - interval '30 days', now() - interval '30 days', now() at time zone 'utc' - expired
      from (values ('01', true, interval '-1 hour'), ('02', false, interval '8 days'), ('03', false, interval '6 days'), ('04', false, interval '-1 hour'),
        ('05', true, interval '-1 hour'), ('06', false, interval '8 days')) as v(n, revoked, expired);
    insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values
        ('scheduler-refresh-05', 'scheduler-token-05', false, now() at time zone 'utc' + interval '1 day'),
        ('scheduler-refresh-06', 'scheduler-token-06', true, now() at time zone 'utc' + interval '1 day'),
        ('scheduler-refresh-07', 'scheduler-token-04', false, now() at time zone 'utc' - interval '8 days');
    insert into public.oauth_auth_codes (id, user_id, client_id, scopes, revoked, expires_at)
    select 'scheduler-code-' || n, (select id from public.users where email = 'admin@example.test'), '00000000-0000-4000-8000-0000000e6001', '[]', revoked, now() at time zone 'utc' - expired
      from (values ('01', true, interval '-1 hour'), ('02', false, interval '8 days'), ('03', false, interval '1 hour')) as v(n, revoked, expired)
    SQL, 'passport:purge', <<<'SQL'
    select json_build_object(
        'tokens', (select json_agg(trim(id) order by id) from public.oauth_access_tokens where id like 'scheduler-token-%'),
        'refresh', (select json_agg(trim(id) order by id) from public.oauth_refresh_tokens where id like 'scheduler-refresh-%'),
        'codes', (select json_agg(trim(id) order by id) from public.oauth_auth_codes where id like 'scheduler-code-%')
    )::text as left
    SQL);

// assistant:recover: a reply that still holds part of the allowance five minutes after it
// was asked for fails (or stays cancelled) and gives back its reservation; one that never
// started costs nothing.
$schedulerRun('scheduler.assistant-recover', <<<'SQL'
    insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e7001', (select id from public.organizations where slug = 'acme-manufacturing'), (select id from public.users where email = 'admin@example.test'),
         'Scheduler recovery', 'profile', now(), now());
    insert into public.assistant_budgets (day, spent_usd, reserved_usd) values ((now() at time zone 'utc')::date, 0, 0.75)
        on conflict (day) do update set reserved_usd = public.assistant_budgets.reserved_usd + 0.75;
    insert into public.assistant_runs (id, conversation_id, request_id, prompt, source_ids, status, reserved_usd, started_at, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e71' || n)::uuid, '00000000-0000-4000-8000-0000000e7001', ('00000000-0000-4000-8000-0000000e72' || n)::uuid, 'Prompt ' || n, '[]',
        status, 0.25, case when started then now() at time zone 'utc' - age else null end, now() at time zone 'utc' - age, now() at time zone 'utc' - age
      from (values ('01', 'running', true, interval '6 minutes'), ('02', 'queued', false, interval '6 minutes'), ('03', 'running', true, interval '4 minutes')) as v(n, status, started, age)
    SQL, 'assistant:recover', <<<'SQL'
    select json_build_object(
        'runs', (select json_agg(json_build_array(right(id::text, 2), status, error_code, reserved_usd::float8, coalesce(cost_usd, 0)::float8, finished_at is not null) order by id)
            from public.assistant_runs where conversation_id = '00000000-0000-4000-8000-0000000e7001'),
        'events', (select json_agg(json_build_array(type, payload::jsonb) order by id) from public.assistant_events where conversation_id = '00000000-0000-4000-8000-0000000e7001')
    )::text as left
    SQL);

// branding:prune-assets: an image replaced more than a day ago goes, row and files; one
// replaced since, or still in use, stays.
$schedulerRun('scheduler.brand-assets', <<<'SQL'
    insert into public.brand_assets (uuid, billing_account_id, role, content_hash, variants, replaced_at, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e80' || n)::uuid, (select id from public.billing_accounts where name = 'Acme Group'), 'logo', repeat('c', 64), '{}',
        now() at time zone 'utc' - replaced, now() at time zone 'utc' - interval '3 days', now() at time zone 'utc' - interval '3 days'
      from (values ('01', interval '25 hours'), ('02', interval '23 hours'), ('03', null::interval)) as v(n, replaced)
    SQL, 'branding:prune-assets', <<<'SQL'
    select coalesce(json_agg(right(uuid::text, 2) order by uuid), '[]')::text as left from public.brand_assets where uuid::text like '00000000-0000-4000-8000-0000000e80%'
    SQL);

// branding:check-addresses, with the DNS check off (every record points here): a waiting
// domain goes live, a serving one not checked for 15 minutes is checked, one checked
// since is not; a live address whose account lost its allowance starts counting, one
// counting for 30 days is released and its owners told.
$schedulerAddresses = ['PORTAL_ADDRESSES' => 'on', 'PORTAL_ADDRESSES_DOMAIN' => 'portal.example.test', 'PORTAL_ADDRESSES_DNS_CHECK' => 'off'];
$schedulerRun('scheduler.addresses', <<<'SQL'
    insert into public.billing_accounts (id, uuid, name, contact_email, created_at, updated_at) values
        (989001, '00000000-0000-4000-8000-000000989001', 'Oak Group', 'oak@example.test', now(), now()),
        (989002, '00000000-0000-4000-8000-000000989002', 'Ash Group', 'ash@example.test', now(), now()),
        (989003, '00000000-0000-4000-8000-000000989003', 'Elm Group', 'elm@example.test', now(), now());
    insert into public.billing_account_owners (billing_account_id, user_id, created_at) values
        (989002, (select id from public.users where email = 'admin@example.test'), now());
    insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at, updated_at) values
        (989001, 'branding', 1, 'scheduler', now(), now()), (989001, 'custom_domain', 1, 'scheduler', now(), now()),
        (989003, 'branding', 1, 'scheduler', now(), now()), (989003, 'custom_domain', 1, 'scheduler', now(), now());
    insert into public.portal_addresses (id, uuid, billing_account_id, kind, host, state, claim_token, claimed_at, activated_at, last_checked_at, failed_checks, allowance_off_since, created_at, updated_at) values
        (989011, '00000000-0000-4000-8000-000000989011', 989001, 'domain', 'one.oak.example.com', 'waiting_dns', 'tok-989011', now() at time zone 'utc' - interval '1 day', null, null, 0, null, now(), now()),
        (989012, '00000000-0000-4000-8000-000000989012', 989003, 'domain', 'one.elm.example.com', 'active', 'tok-989012', now() at time zone 'utc' - interval '9 days', now() at time zone 'utc' - interval '8 days',
            now() at time zone 'utc' - interval '20 minutes', 1, null, now(), now()),
        (989013, '00000000-0000-4000-8000-000000989013', 989001, 'name', 'oak.portal.example.test', 'active', null, now() at time zone 'utc' - interval '9 days', now() at time zone 'utc' - interval '9 days',
            null, 0, now() at time zone 'utc' - interval '2 days', now(), now()),
        (989021, '00000000-0000-4000-8000-000000989021', 989002, 'name', 'ash.portal.example.test', 'active', null, now() at time zone 'utc' - interval '40 days', now() at time zone 'utc' - interval '40 days',
            null, 0, null, now(), now()),
        (989022, '00000000-0000-4000-8000-000000989022', 989002, 'domain', 'one.ash.example.com', 'active', 'tok-989022', now() at time zone 'utc' - interval '40 days', now() at time zone 'utc' - interval '40 days',
            now() at time zone 'utc' - interval '1 minute', 0, now() at time zone 'utc' - interval '31 days', now(), now())
    SQL, 'branding:check-addresses', <<<'SQL'
    select json_build_object(
        'addresses', (select json_agg(json_build_array(id, state, failed_checks, last_checked_at is not null, activated_at is not null, allowance_off_since is not null, released_at is not null) order by id)
            from public.portal_addresses where id between 989000 and 989999),
        'notices', (select json_agg(json_build_array(billing_account_id, kind) order by id) from public.billing_notices where billing_account_id between 989000 and 989999),
        'activity', (select json_agg(json_build_array(event, properties::jsonb) order by id) from public.activity_log where event like 'portal_address.%'
            and properties::text like '%example.com%')
    )::text as left
    SQL, $schedulerAddresses);

// branding:serving-name: the first active claimed name whose account allows it.
$schedulerRun('scheduler.serving-name', <<<'SQL'
    select 1
    SQL, 'branding:serving-name', <<<'SQL'
    select '[]' as left
    SQL, $schedulerAddresses);

// Billing (spec 029). Accounts 989101 to 989108, owned by the platform administrator,
// on a plan of their own priced from 2020.
$schedulerBilling = static fn (string $accounts): string => <<<SQL
    insert into public.billing_plans (id, uuid, name, created_at, updated_at) values (989101, '00000000-0000-4000-8000-0000000e9201', 'Scheduler Plan', now(), now());
    insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at)
        values (989101, '2020-01-01', 5000, 0, 0, 1000, now());
    insert into public.billing_accounts (id, uuid, name, created_at, updated_at)
    select id, ('00000000-0000-4000-8000-000000' || id)::uuid, 'Scheduler Account ' || id, now(), now() from unnest(array[{$accounts}]) as id;
    insert into public.billing_account_owners (billing_account_id, user_id, created_at)
    select id, (select id from public.users where email = 'admin@example.test'), now() from unnest(array[{$accounts}]) as id;
    SQL;

// billing:prune: notices and buckets older than 13 months, Stripe events older than 30
// days, floors that ended.
$schedulerRun('scheduler.billing-prune', $schedulerBilling('989101').<<<'SQL'
    insert into public.billing_notices (billing_account_id, kind, key, sent_at) values
        (989101, 'usage_threshold', 'old', now() - interval '14 months'), (989101, 'usage_threshold', 'kept', now() - interval '12 months');
    insert into public.billing_data_point_buckets (organization_uuid, hour, count, billing_account_id) values
        ('00000000-0000-4000-8000-0000000e9301', date_trunc('hour', now()) - interval '14 months', 5, 989101),
        ('00000000-0000-4000-8000-0000000e9301', date_trunc('hour', now()) - interval '12 months', 7, 989101);
    insert into public.billing_provider_events (provider_event_id, type, received_at) values
        ('evt_scheduler_old', 'invoice.paid', now() - interval '31 days'), ('evt_scheduler_kept', 'invoice.paid', now() - interval '29 days');
    insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
    select (select id from public.organizations where slug = 'acme-manufacturing'), days, now() + offset_by, 'scheduler', now()
      from (values (400, interval '-1 hour'), (401, interval '1 day')) as v(days, offset_by);
    SQL, 'billing:prune', <<<'SQL'
    select json_build_array(
        (select json_agg(key order by key) from public.billing_notices where billing_account_id = 989101),
        (select json_agg(count order by count) from public.billing_data_point_buckets where organization_uuid = '00000000-0000-4000-8000-0000000e9301'),
        (select json_agg(provider_event_id order by provider_event_id) from public.billing_provider_events where provider_event_id like 'evt_scheduler_%'),
        (select json_agg(days order by days) from public.telemetry_retention_floors where reason = 'scheduler'))::text as left
    SQL);

// billing:end-trials: a trial past its end ends from it; one ending within a day and one
// within 7 days are reminded once; one 10 days out is not.
$schedulerRun('scheduler.billing-trials', $schedulerBilling('989102, 989103, 989104, 989105').<<<'SQL'
    insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, trial_ends_at)
    select ('00000000-0000-4000-8000-0000000e94' || right(id::text, 2))::uuid, id, 989101, 'trial', date_trunc('second', now()) - interval '20 days', date_trunc('second', now()) + ends
      from (values (989102, interval '-1 hour'), (989103, interval '12 hours'), (989104, interval '5 days'), (989105, interval '10 days')) as v(id, ends);
    SQL, 'billing:end-trials', <<<'SQL'
    select json_build_array(
        (select json_agg(json_build_array(billing_account_id, kind, end_reason, ended_at is null, trial_ends_at is null) order by billing_account_id, started_at, id)
           from public.billing_plan_assignments where billing_account_id between 989102 and 989105),
        (select json_agg(json_build_array(billing_account_id, kind, right(key, 2)) order by billing_account_id, kind, key)
           from public.billing_notices where billing_account_id between 989102 and 989105))::text as left
    SQL);

// billing:device-peaks: Acme's devices holding a place, as this month's peak.
$schedulerRun('scheduler.billing-peaks', <<<'SQL'
    update public.devices set limit_place_at = now() where organization_id = (select id from public.organizations where slug = 'acme-manufacturing');
    SQL, 'billing:device-peaks', <<<'SQL'
    select coalesce(json_agg(json_build_array(billing_account_id, peak) order by billing_account_id), '[]')::text as left from public.billing_device_peaks
     where month = date_trunc('month', now() at time zone 'utc')::date
    SQL);

// billing:retention-warnings: retention kept at 3651 days until 3 days from now, then
// at 3650 until 10 days from now: the first step is warned, the second not yet.
$schedulerRun('scheduler.billing-retention', <<<'SQL'
    insert into public.billing_account_owners (billing_account_id, user_id, created_at)
    select billing_account_id, (select id from public.users where email = 'admin@example.test'), now() from public.organizations where slug = 'acme-manufacturing'
    on conflict do nothing;
    insert into public.telemetry_retention_floors (organization_id, days, until, reason, created_at)
    select (select id from public.organizations where slug = 'acme-manufacturing'), days, date_trunc('second', now()) + offset_by, 'scheduler', now()
      from (values (3651, interval '3 days'), (3650, interval '10 days')) as v(days, offset_by);
    SQL, 'billing:retention-warnings', <<<'SQL'
    select json_build_array(
        (select json_agg(json_build_array(days, warned_at is not null) order by days) from public.telemetry_retention_floors where reason = 'scheduler'),
        (select json_agg(kind order by kind) from public.billing_notices where billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')))::text as left
    SQL);

// billing:draft-invoices: an account on the plan for two ended months waits while usage
// is not final, and is drafted for both once it is.
$schedulerInvoiced = $schedulerBilling('989106').<<<'SQL'
    insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at)
        values ('00000000-0000-4000-8000-0000000e9506', 989106, 989101, 'paid', (date_trunc('month', now() at time zone 'utc') - interval '2 months') at time zone 'utc');
    SQL;
$schedulerDrafted = <<<'SQL'
    select coalesce(json_agg(json_build_array(status, usage_incomplete, subtotal, total, (select count(*) from public.billing_invoice_lines line where line.invoice_id = invoice.id)) order by month), '[]')::text as left
      from public.billing_invoices invoice where billing_account_id = 989106
    SQL;
$schedulerRun('scheduler.billing-waiting', $schedulerInvoiced."\ndelete from public.billing_usage_watermarks;", 'billing:draft-invoices', $schedulerDrafted);
$schedulerRun('scheduler.billing-drafts', $schedulerInvoiced.<<<'SQL'

    delete from public.billing_usage_watermarks;
    insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', date_trunc('month', now() at time zone 'utc') at time zone 'utc', now());
    SQL, 'billing:draft-invoices', $schedulerDrafted);

// billing:payment-reminders: an invoice due today and one due 8 days ago are reminded,
// one 40 days overdue only flags the account; a paid account loses its flag.
$schedulerRun('scheduler.billing-payments', $schedulerBilling('989107, 989108').<<<'SQL'
    update public.billing_accounts set past_due_since = now() - interval '3 days' where id = 989108;
    insert into public.billing_invoices (uuid, billing_account_id, month, status, number, currency, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e96' || n)::uuid, account, ('2026-' || n || '-01')::date, 'issued', 'SCH-' || n, 'USD', 12345, now() - due, paid, now(), now(), now(), now()
      from (values ('01', 989107, interval '1 hour', 'pending'), ('02', 989107, interval '8 days', 'failed'), ('03', 989107, interval '40 days', 'pending'),
        ('04', 989108, interval '9 days', 'paid')) as v(n, account, due, paid);
    SQL, 'billing:payment-reminders', <<<'SQL'
    select json_build_array(
        (select json_agg(right(key, 6) order by key) from public.billing_notices where billing_account_id in (989107, 989108)),
        (select json_agg(json_build_array(id, past_due_since is not null) order by id) from public.billing_accounts where id in (989107, 989108)))::text as left
    SQL);

// With card payments on, a saved card is charged again: attempt 2 on the due date, 3 seven
// days after, unless that attempt was made; an invoice whose payment is processing waits,
// and an account with no card is only reminded. The charges are queued, not made.
$schedulerStripeBefore = ['STRIPE_SECRET' => getenv('STRIPE_SECRET'), 'STRIPE_WEBHOOK_SECRET' => getenv('STRIPE_WEBHOOK_SECRET')];
$schedulerRun('scheduler.billing-charges', $schedulerBilling('989109, 989110').<<<'SQL'
    update public.billing_accounts set stripe_id = 'cus_scheduler', pm_type = 'visa', pm_last_four = '4242' where id = 989109;
    insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, currency, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at)
    select 989700 + n, ('00000000-0000-4000-8000-0000000e970' || n)::uuid, account, make_date(2026, n, 1), 'issued', 'SCH-CARD-' || n, 'USD', 500, now() - due, 'pending', now(), now(), now(), now()
      from (values (1, 989109, interval '1 hour'), (2, 989109, interval '8 days'), (3, 989109, interval '8 days'), (4, 989109, interval '1 hour'), (5, 989110, interval '1 hour')) as v(n, account, due);
    insert into public.billing_payments (uuid, invoice_id, amount, method, attempt, status, status_at, created_at, updated_at) values
        ('00000000-0000-4000-8000-0000000e9711', 989703, 500, 'card', 3, 'failed', now(), now(), now()),
        ('00000000-0000-4000-8000-0000000e9712', 989704, 500, 'card', 1, 'pending', now(), now(), now());
    SQL, 'billing:payment-reminders', <<<'SQL'
    select json_build_array(
        (select json_agg(right(key, 7) order by key) from public.billing_notices where billing_account_id in (989109, 989110)),
        (select json_agg(json_build_array(id, past_due_since is not null) order by id) from public.billing_accounts where id in (989109, 989110)))::text as left
    SQL, ['STRIPE_SECRET' => 'sk_test_scheduler', 'STRIPE_WEBHOOK_SECRET' => 'whsec_scheduler']);
foreach ($schedulerStripeBefore as $variable => $value) {
    putenv($value === false ? $variable : "{$variable}={$value}");
    unset($_ENV[$variable], $_SERVER[$variable]);
    if ($value !== false) {
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
}

// A certificate made for this test (no key kept), for the platform's side of a connection.
$schedulerPem = implode("\n", [
    '-----BEGIN CERTIFICATE-----',
    'MIIBlzCCAT2gAwIBAgIUcJP/EEhSY/C89HgWFomiqV6/hHEwCgYIKoZIzj0EAwIw',
    'ITEfMB0GA1UEAwwWc2NoZWR1bGVyLmV4YW1wbGUudGVzdDAeFw0yNjEyMTQwNzQx',
    'MzhaFw0zNjEyMTEwNzQxMzhaMCExHzAdBgNVBAMMFnNjaGVkdWxlci5leGFtcGxl',
    'LnRlc3QwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAATNLXVDAY7vekHRmWFV+2oX',
    'XweP1CPaH3Bn0H0fIpKXyE06YN9z53pOeGRUMLO0MO07DtE0nSfOAd0c+FEc8KIM',
    'o1MwUTAdBgNVHQ4EFgQUmgzCFgMIDNnXmKiqDe83Ze6XEpMwHwYDVR0jBBgwFoAU',
    'mgzCFgMIDNnXmKiqDe83Ze6XEpMwDwYDVR0TAQH/BAUwAwEB/zAKBggqhkjOPQQD',
    'AgNIADBFAiBssS+fpsY5+JxY6zmegWRzYTJtFhSzS9AlKzxpytH1CAIhAIjfFNsG',
    'd/Hc9bGkuLcyl9Af57E98opVXORXM6MzMMcX',
    '-----END CERTIFICATE-----',
]);
// adapters:check-certificates: on Acme's connections, a server certificate and the
// platform's expiring within 30 days are told about; one told about before is not told
// again; a renewed one is told about though it expired; one 40 days out loses its
// notice. Acme's brand is not in effect, so the mail is the platform's.
$schedulerRun('scheduler.certificates', str_replace("'PEMTEXT'", "'".$schedulerPem."'", <<<'SQL'
    delete from public.billing_allowance_overrides where kind = 'branding' and billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
    insert into public.adapter_connections (uuid, organization_id, protocol, name, endpoint_url, runs_at, security_policy, security_mode, identity, secrets,
        client_certificate, client_certificate_expires_at, server_certificate, certificate_notices, state, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e980' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'), 'opcua', 'Scheduler line ' || n,
        'opc.tcp://plc-' || n || '.example.test:4840', 'cloud', 'Basic256Sha256', 'SignAndEncrypt', 'anonymous', 'not read',
        'PEMTEXT',
        (now() at time zone 'utc') + case when n = '1' then interval '5 days' else interval '1 year' end,
        json_build_object('fingerprint', fingerprint, 'valid_to', to_char((now() + valid) at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')),
        earlier::json, 'connected', now(), now()
      from (values ('1', 'aa11', interval '10 days', null),
        ('2', 'bb22', interval '3 days', '{"server":{"certificate":"server","fingerprint":"bb22","expires_at":"2026-12-17T00:00:00+00:00","notified_at":"2026-12-01T00:00:00+00:00"}}'),
        ('3', 'cc33', interval '-2 days', '{"server":{"certificate":"server","fingerprint":"old","expires_at":"2026-12-12T00:00:00+00:00","notified_at":"2026-11-12T00:00:00+00:00"}}'),
        ('4', 'dd44', interval '40 days', '{"server":{"certificate":"server","fingerprint":"dd44","expires_at":"2027-01-23T00:00:00+00:00","notified_at":"2026-12-01T00:00:00+00:00"}}'))
        as v(n, fingerprint, valid, earlier);
    SQL), 'adapters:check-certificates', <<<'SQL'
    select json_build_array(
        (select json_agg(json_build_array(name, (select json_agg(json_build_array(e.key, e.value->>'fingerprint', e.value->>'notified_at' is not null,
              e.value->>'notified_at' = '2026-12-01T00:00:00+00:00')) from json_each(certificate_notices) e)) order by name)
           from public.adapter_connections where name like 'Scheduler line %'),
        (select json_agg(json_build_array(subject_uuid, properties->>'certificate', properties->>'told') order by subject_uuid, properties->>'certificate')
           from public.activity_log where event = 'device.adapter_connection.certificate_expiring'))::text as left
    SQL);

// auth:reset-two-step: the operator's reset, found by the address in any case: the
// authenticator, recovery codes and passkeys go, kept sign-ins end, sessions end, and
// the reset is logged with no causer and the source `console`.
$schedulerRun('scheduler.reset-two-step', <<<'SQL'
    insert into public.users (name, email, password, is_super_admin, two_factor_secret, two_factor_recovery_codes, two_factor_confirmed_at, created_at, updated_at)
        values ('Locked Out', 'locked-out@example.test', 'hashed', false, 'secret', 'codes', now(), now(), now());
    insert into public.passkeys (user_id, name, credential_id, credential, relying_party_id, created_at, updated_at)
    select (select id from public.users where email = 'locked-out@example.test'), 'Key ' || n, 'credential-' || n, '{}', 'example.test', now(), now()
      from (values ('1'), ('2')) as v(n);
    insert into public.kept_sign_ins (uuid, user_id, secret_hash, label, created_at, expires_at)
        values ('00000000-0000-4000-8000-0000000e9901', (select id from public.users where email = 'locked-out@example.test'), repeat('a', 64), 'Kept',
            now(), now() + interval '30 days');
    insert into public.sessions (id, user_id, payload, last_activity)
        values ('scheduler-locked-out', (select id from public.users where email = 'locked-out@example.test'), 'e30=', extract(epoch from now())::int);
    SQL, 'auth:reset-two-step Locked-Out@Example.test --reason="Checked by phone"', <<<'SQL'
    select json_build_array(
        (select json_build_array(two_factor_secret is null, two_factor_recovery_codes is null, two_factor_confirmed_at is null) from public.users where email = 'locked-out@example.test'),
        (select count(*) from public.passkeys where user_id = (select id from public.users where email = 'locked-out@example.test')),
        (select json_agg(json_build_array(ended_at is not null, end_reason)) from public.kept_sign_ins where uuid = '00000000-0000-4000-8000-0000000e9901'),
        (select count(*) from public.sessions where id = 'scheduler-locked-out'),
        (select json_agg(json_build_array(event, causer_id, properties->>'reason', properties->>'source', properties->>'passkeys_removed'))
           from public.activity_log where subject_id = (select id from public.users where email = 'locked-out@example.test')))::text as left
    SQL);

// devices:reprovision-broker: every connection and every gateway with managed
// credentials is given its access again; a connection is ready afterwards and its
// change queued for the runtime; a gateway broker-admin refuses is listed and the run
// fails, after the rest.
$schedulerReprovision = str_replace([':connection', ':managed', ':refused'],
    ["'".Illuminate\Support\Facades\Crypt::encryptString('connection-secret')."'", "'".Illuminate\Support\Facades\Crypt::encryptString('managed-secret')."'", "'".Illuminate\Support\Facades\Crypt::encryptString('refused-secret')."'"], <<<'SQL'
    insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, diagnostic, created_at, updated_at)
        values (989201, '00000000-0000-4000-8000-0000000e9201', (select id from public.organizations where slug = 'acme-manufacturing'), 'Reprovisioned',
            'reprovision-group', 'reprovision-host', 'host-reprovision', :connection, 'failed', 'broker-admin was down', now() - interval '1 day', now() - interval '1 day');
    insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, edge_node_id, name, username, password, presence, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e921' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'), 989201,
        'edge-' || n, 'Gateway ' || n, username, password, 'offline', now(), now()
      from (values ('1', 'edge-managed', :managed), ('2', null, null), ('3', 'edge-refused', :refused)) as v(n, username, password);
    SQL);
$schedulerRun('scheduler.reprovision-broker', $schedulerReprovision, 'devices:reprovision-broker', <<<'SQL'
    select json_build_array(
        (select json_agg(json_build_array(uuid, status, diagnostic, updated_at > created_at) order by id) from public.sparkplug_connections),
        (select json_agg(payload->>'connection_uuid' order by payload->>'connection_uuid') from public.device_outbox where type = 'connection.changed.v1' and created_at >= date_trunc('second', now() at time zone 'utc')))::text as left
    SQL, ['DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789'],
    [['status' => 200, 'body' => '{"ok":true}'], ['status' => 200, 'body' => '{"ok":true}'], ['status' => 200, 'body' => '{"ok":true}'], ['status' => 200, 'body' => '{"ok":true}'],
        ['status' => 200, 'body' => '{"ok":true}'], ['status' => 200, 'body' => '{"ok":true}'], ['status' => 500, 'body' => '{"error":"down"}']]);

// notifications:backfill: a workflow alert's activation and clearing go into the
// notification log unless it holds them already; an alert never activated has none, and
// another kind of alert is left alone.
$schedulerRun('scheduler.notifications-backfill', <<<'SQL'
    insert into public.automation_workflows (id, uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at)
        values (989301, '00000000-0000-4000-8000-0000000e9301', (select id from public.organizations where slug = 'acme-manufacturing'), 'Pump pressure',
            '{"schema_version":"automation-workflow.v1"}', '{}', repeat('a', 64), '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, status, created_at)
        values (989302, '00000000-0000-4000-8000-0000000e9302', 989301, 1, 1, '{}', 'applied', '2026-01-10 09:00:00');
    insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, activated_at, cleared_at, kind, severity, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e931' || n)::uuid, (select id from public.organizations where slug = 'acme-manufacturing'), 989301, 989302, episode,
        activated::timestamp, cleared::timestamp, 'workflow', 'warning', '2026-01-10 09:00:00', '2026-01-10 09:00:00'
      from (values ('1', 1, '2026-01-11 08:00:00', '2026-01-11 09:30:00'), ('2', 2, '2026-01-12 08:00:00', null), ('3', 3, null, null)) as v(n, episode, activated, cleared);
    insert into public.notification_events (uuid, source, event_key, incident_key, organization_id, severity, status, active, title, summary, occurred_at, last_seen_at, created_at, updated_at)
        values ('00000000-0000-4000-8000-0000000e9320', 'workflow', encode(sha256('workflow:00000000-0000-4000-8000-0000000e9312:activated'), 'hex'),
            encode(sha256('workflow:00000000-0000-4000-8000-0000000e9312'), 'hex'), (select id from public.organizations where slug = 'acme-manufacturing'),
            'warning', 'firing', true, 'Pump pressure', 'Recorded before.', '2026-01-12 08:00:00', '2026-01-12 08:00:00', '2026-01-12 08:00:00', '2026-01-12 08:00:00');
    SQL, 'notifications:backfill', <<<'SQL'
    select coalesce(json_agg(json_build_array(e.uuid = '00000000-0000-4000-8000-0000000e9320', e.event_key = encode(sha256(('workflow:' || a.uuid || ':' || t.kind)::bytea), 'hex'),
            e.incident_key = encode(sha256(('workflow:' || a.uuid)::bytea), 'hex'), e.severity, e.status, e.active, e.title, e.summary, e.link, e.occurred_at, e.occurrences)
            order by a.uuid, t.kind), '[]')::text as left
      from public.automation_alerts a cross join (values ('activated'), ('cleared')) as t(kind)
      join public.notification_events e on e.event_key = encode(sha256(('workflow:' || a.uuid || ':' || t.kind)::bytea), 'hex')
     where a.automation_workflow_id = 989301
    SQL);

// devices:recover-workflow-checkpoint: with nothing lost the runtime's state is said;
// with a lost checkpoint and --force the runtime is asked to rebaseline, with the reason.
$schedulerRuntime = ['DEVICE_RUNTIME_URL' => 'http://runtime.test:8090', 'DEVICE_RUNTIME_TOKEN' => 'recorded-runtime-token-0123456789'];
$schedulerRun('scheduler.checkpoint-running', 'select 1;', 'devices:recover-workflow-checkpoint --force', "select '[]' as left", $schedulerRuntime,
    [['status' => 200, 'body' => '{"workflows":{"state":"running","fault":null}}']]);
$schedulerRun('scheduler.checkpoint-lost', 'select 1;', 'devices:recover-workflow-checkpoint --force --reason="  NATS volume replaced  "', "select '[]' as left", $schedulerRuntime,
    [['status' => 200, 'body' => '{"workflows":{"state":"paused","fault":{"code":"checkpoint_continuity","since":"2026-12-01T10:00:00Z","message":"The stream was recreated."}}}'],
        ['status' => 200, 'body' => '{"previous":{"sequence":41,"stream_created":"2026-11-01T00:00:00Z"},"current":{"sequence":1207}}']]);

// adapters:timestamp-audit: an applied revision whose test outputs never name
// observedAt is listed only when devices it installs have a location binding; the cast's
// have none.
$schedulerRun('scheduler.timestamp-audit', <<<'SQL'
    insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, test_result, created_by, created_at, updated_at)
    select ('00000000-0000-4000-8000-0000000e950' || n)::uuid, (select id from public.device_adapters order by id limit 1), 9000 + n::int, repeat('e', 64), '{}', 'not read',
        result::json, (select id from public.users where email = 'admin@example.test'), now(), now()
      from (values ('1', '{"results":[{"output":{"temperature":1}},{"output":null}]}'), ('2', '{"results":[{"output":{"observedAt":"2026-01-01T00:00:00Z"}}]}')) as v(n, result);
    update public.device_adapters set applied_revision_uuid = '00000000-0000-4000-8000-0000000e9501' where id = (select id from public.device_adapters order by id limit 1);
    SQL, 'adapters:timestamp-audit', "select '[]' as left");
