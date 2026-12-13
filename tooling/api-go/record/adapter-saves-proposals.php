<?php

declare(strict_types=1);

/*
 * The device onboarding assistant's proposals decided and made again (spec 041, Part
 * 13h): a data source reused, made or changed from a proposal and the assistant asked
 * to go on, or the proposal rejected; an outdated change made again against today's
 * draft. Run by record-examples.php after adapter-reads.php, in its scope: the fixtures
 * of adapter-reads.php (`adapter-reads.setup`) are put back first, with conversations
 * and proposals of their own (`adapter-proposals.setup`), and taken away again at the
 * end. The requests are listed in `adapter-proposals.order` (an `SQL` example in it is
 * run there), and `adapter-proposals.effects` is what they changed.
 */

use Illuminate\Support\Facades\DB;

$adproposalsEnv = static function (array $variables): void {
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
$adproposalsEnv([
    'IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true',
    'IOT_ASSISTANT_PROVIDER' => 'openai', 'IOT_ASSISTANT_MODEL' => '',
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => '5', 'IOT_ASSISTANT_RUN_BUDGET_USD' => '0.25',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001', 'ANTHROPIC_API_KEY' => '',
    'QUEUE_CONNECTION' => 'database',
]);
$adaptersOn('true');
$app = $boot();
DB::unprepared($adapterReadsSetup);
$adproposalsJobs = (int) DB::table('jobs')->max('id');

// Conversations: c1 makes a data source, c2 works on Line meters (draft 2, one sample),
// c3 is a profile's, c4 has a reply running, c5 is the member's. Proposals: a1 makes a
// data source, a2 changes Line meters' draft 2 (swapping its sample), a3 and a6 were
// made against draft 1, a4 reuses Line meters, a5 would leave eleven samples, a7 was
// applied already, a8 is in the profile's conversation, a9 waits while a reply runs, a10
// names a device type there is not, a11 has no name, a12 is rejected, a13 is the
// member's.
$adproposalsSetup = <<<'SQL'
delete from public.assistant_events where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.device_adapter_proposals where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_conversations where id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_budgets;
do $$
declare
    acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
    asha bigint := (select id from public.users where email = 'admin@example.test');
    vik bigint := (select id from public.users where email = 'viewer@example.test');
    ten text := (select json_agg(json_build_object('topic', 'roof/' || n, 'payload', json_build_object('flow', n)))::text from generate_series(1, 10) n);
begin
    insert into public.assistant_conversations (id, organization_id, user_id, device_adapter_id, title, scope, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000087c1', acme, asha, null, 'New data source', 'onboarding', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000087c2', acme, asha, 970041, 'Line meters', 'onboarding', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000087c3', acme, asha, null, 'A profile', 'profile', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000087c4', acme, asha, null, 'Busy', 'onboarding', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        ('b5c0ffee-0000-4000-8000-0000000087c5', acme, vik, null, 'The member''s', 'onboarding', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.assistant_runs (id, conversation_id, request_id, prompt, source_ids, status, reserved_usd, created_at, updated_at) values
        ('b5c0ffee-0000-4000-8000-0000000087b4', 'b5c0ffee-0000-4000-8000-0000000087c4', 'b5c0ffee-0000-4000-8000-0000000087f4', 'Find my meter', '[]', 'running', 0, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
    insert into public.device_adapter_proposals (id, uuid, organization_id, conversation_id, user_id, kind, device_adapter_id, draft_revision, name, artifact_uuid,
            code, source, fixtures, removed_fixtures, summary, evidence, content_hash, status, created_at, updated_at) values
        (987001, 'b5c0ffee-0000-4000-8000-0000000087a1', acme, 'b5c0ffee-0000-4000-8000-0000000087c1', asha, 'create', null, null, 'Roof feed 987', '00000000-0000-4000-8000-0000000ad002',
            null, '{"type": "platform", "topics": ["roof/+/live"]}', '[{"topic": "roof/1/live", "payload": {"flow": 1.5, "unit": "m3/h"}}]', null,
            'A broker feed for the roof meters', '[{"field": "source.topics", "origin": "user_stated"}]', repeat('1', 64), 'pending', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
        (987002, 'b5c0ffee-0000-4000-8000-0000000087a2', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'change', 970041, 2, null, null,
            'function decode(input) { return { sourceDeviceId: "M-2", metrics: [] }; }', null, '[{"topic": "meters/2/live", "payload": {"flow": 3}}]',
            '[{"topic": "meters/1/live", "payload": {"flow": 12}}]', 'Swap the sample for meter 2', '[]', repeat('2', 64), 'pending', '2026-01-10 09:01:00', '2026-01-10 09:01:00'),
        (987003, 'b5c0ffee-0000-4000-8000-0000000087a3', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'change', 970041, 1, null, null,
            'function decode(input) { return { sourceDeviceId: "M-3", metrics: [] }; }', '{"type": "platform", "topics": ["meters/+/v2"]}',
            '[{"topic": "meters/3/live", "payload": {"flow": 4}}]', '[{"topic": "meters/1/live", "payload": {"flow": 12}}, {"topic": "gone/1", "payload": {}}]',
            'Read the v2 topics', '[{"field": "source.topics", "origin": "source", "note": "manual"}]', repeat('3', 64), 'pending', '2026-01-10 09:02:00', '2026-01-10 09:02:00'),
        (987004, 'b5c0ffee-0000-4000-8000-0000000087a4', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'reuse', 970041, null, null, null,
            null, null, null, null, 'Use Line meters', '[]', repeat('4', 64), 'pending', '2026-01-10 09:03:00', '2026-01-10 09:03:00'),
        (987005, 'b5c0ffee-0000-4000-8000-0000000087a5', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'change', 970041, 2, null, null,
            null, null, ten::json, null, 'Ten more samples', '[]', repeat('5', 64), 'pending', '2026-01-10 09:04:00', '2026-01-10 09:04:00'),
        (987006, 'b5c0ffee-0000-4000-8000-0000000087a6', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'change', 970041, 1, null, null,
            null, null, ten::json, null, 'Ten samples on an old draft', '[]', repeat('6', 64), 'pending', '2026-01-10 09:05:00', '2026-01-10 09:05:00'),
        (987007, 'b5c0ffee-0000-4000-8000-0000000087a7', acme, 'b5c0ffee-0000-4000-8000-0000000087c2', asha, 'reuse', 970041, null, null, null,
            null, null, null, null, 'Used before', '[]', repeat('7', 64), 'applied', '2026-01-10 09:06:00', '2026-01-10 09:06:00'),
        (987008, 'b5c0ffee-0000-4000-8000-0000000087a8', acme, 'b5c0ffee-0000-4000-8000-0000000087c3', asha, 'reuse', 970041, null, null, null,
            null, null, null, null, 'In a profile', '[]', repeat('8', 64), 'pending', '2026-01-10 09:07:00', '2026-01-10 09:07:00'),
        (987009, 'b5c0ffee-0000-4000-8000-0000000087a9', acme, 'b5c0ffee-0000-4000-8000-0000000087c4', asha, 'reuse', 970041, null, null, null,
            null, null, null, null, 'While busy', '[]', repeat('9', 64), 'pending', '2026-01-10 09:08:00', '2026-01-10 09:08:00'),
        (987010, 'b5c0ffee-0000-4000-8000-0000000087aa', acme, 'b5c0ffee-0000-4000-8000-0000000087c1', asha, 'create', null, null, 'Ghost feed 987', 'b5c0ffee-0000-4000-8000-0000000087ff',
            null, '{"type": "platform", "topics": ["ghost/+"]}', null, null, 'No such device type', '[]', repeat('a', 64), 'pending', '2026-01-10 09:09:00', '2026-01-10 09:09:00'),
        (987011, 'b5c0ffee-0000-4000-8000-0000000087ab', acme, 'b5c0ffee-0000-4000-8000-0000000087c1', asha, 'create', null, null, null, '00000000-0000-4000-8000-0000000ad002',
            'function decode(input) { return input; }', '{"type": "platform", "topics": ["anon/+"]}', null, null, 'No name', '[]', repeat('b', 64), 'pending', '2026-01-10 09:10:00', '2026-01-10 09:10:00'),
        (987012, 'b5c0ffee-0000-4000-8000-0000000087ac', acme, 'b5c0ffee-0000-4000-8000-0000000087c1', asha, 'create', null, null, 'Not wanted 987', '00000000-0000-4000-8000-0000000ad002',
            null, '{"type": "platform", "topics": ["no/+"]}', null, null, 'Not wanted', '[]', repeat('c', 64), 'pending', '2026-01-10 09:11:00', '2026-01-10 09:11:00'),
        (987013, 'b5c0ffee-0000-4000-8000-0000000087ad', acme, 'b5c0ffee-0000-4000-8000-0000000087c5', vik, 'create', null, null, 'Member feed 987', '00000000-0000-4000-8000-0000000ad002',
            null, '{"type": "platform", "topics": ["vik/+"]}', null, null, 'The member''s idea', '[]', repeat('d', 64), 'pending', '2026-01-10 09:12:00', '2026-01-10 09:12:00');
end $$;
SQL;
DB::unprepared($adproposalsSetup);
$examples['adapter-proposals.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $adproposalsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$adproposalsOrder = [];
$adproposalsBase = '/api/v1/organizations/'.$acme->uuid.'/assistant/conversations/b5c0ffee-0000-4000-8000-0000000087c';
$adproposalsId = static fn (string $n): string => 'b5c0ffee-0000-4000-8000-0000000087'.$n;
// What was made while answering: a proposal made again, a data source and its
// revisions, a reply queued.
$adproposalsMarks = static function (string $name) use (&$examples): void {
    $data = $examples[$name]['response']['body']->data ?? null;
    if (! is_object($data)) {
        return;
    }
    $generated = [];
    $moments = [];
    if (isset($data->uuid) && ! str_starts_with((string) $data->uuid, 'b5c0ffee')) {
        $generated[] = 'data.uuid';
        $moments[] = 'data.created_at';
    }
    if (is_object($data->run ?? null)) {
        $generated[] = 'data.run.id';
        $moments[] = 'data.run.created_at';
    }
    $adapter = $data->adapter ?? null;
    if (is_object($adapter)) {
        if (! str_starts_with((string) $adapter->uuid, '00000000')) {
            $generated[] = 'data.adapter.uuid';
        }
        if (is_object($adapter->revision ?? null) && ! str_starts_with((string) $adapter->revision->uuid, '00000000')) {
            $generated[] = 'data.adapter.revision.uuid';
        }
        foreach ($adapter->revisions ?? [] as $i => $revision) {
            if (! str_starts_with((string) $revision->uuid, '00000000')) {
                $generated[] = "data.adapter.revisions.{$i}.uuid";
            }
        }
    }
    if ($generated !== []) {
        $examples[$name]['generated'] = $generated;
    }
    if ($moments !== []) {
        $examples[$name]['moments'] = $moments;
    }
};
$adproposalsSend = static function ($browser, string $name, string $path, array $body, int $status, string $what)
    use (&$adproposalsOrder, $expect, $adproposalsMarks, $adproposalsBase): void {
    $response = $browser->send("adapter-proposals.{$name}", 'POST', $adproposalsBase.$path, $body);
    $expect($response, $status, $what);
    $adproposalsMarks("adapter-proposals.{$name}");
    $adproposalsOrder[] = "adapter-proposals.{$name}";
};
$adproposalsSql = static function (string $name, string $sql) use (&$examples, &$adproposalsOrder): void {
    DB::unprepared($sql);
    $examples["adapter-proposals.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $adproposalsOrder[] = "adapter-proposals.{$name}";
};
// A reply queued by a decision has ended, so the next decision may queue another.
$adproposalsSettle = "update public.assistant_runs set status = 'completed', reserved_usd = 0 where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%' and status = 'queued'";
$adproposalsDecision = static fn (string $action, string $hash, string $request): array => ['action' => $action, 'content_hash' => $hash, 'request_id' => 'b5c0ffee-0000-4000-8000-00000087'.$request];
$adproposalsPath = static fn (string $conversation, string $proposal, string $what = 'decision'): string => "{$conversation}/adapter-proposals/{$proposal}/{$what}";

$adproposalsAsha = $browser();
$adproposalsAsha->signIn('adapter-proposals.login.admin', $admin->email);
$adproposalsOrder[] = 'adapter-proposals.login.admin.csrf-cookie';
$adproposalsOrder[] = 'adapter-proposals.login.admin';

// Refused before anything is decided.
$adproposalsSend($adproposalsAsha, 'decide.unknown', $adproposalsPath('2', $adproposalsId('fe')), $adproposalsDecision('apply', str_repeat('4', 64), '0001'), 404, 'a decision on no proposal');
$adproposalsSend($adproposalsAsha, 'decide.other-conversation', $adproposalsPath('1', $adproposalsId('a4')), $adproposalsDecision('apply', str_repeat('4', 64), '0001'), 404, 'a proposal of another conversation');
$adproposalsSend($adproposalsAsha, 'decide.profile', $adproposalsPath('3', $adproposalsId('a8')), $adproposalsDecision('apply', str_repeat('8', 64), '0001'), 404, "a proposal in a profile's conversation");
$adproposalsSend($adproposalsAsha, 'decide.invalid', $adproposalsPath('2', $adproposalsId('a4')), ['action' => 'approve', 'content_hash' => 'short', 'request_id' => 'nope'], 422, 'a decision with every field wrong');
$adproposalsSend($adproposalsAsha, 'decide.empty', $adproposalsPath('2', $adproposalsId('a4')), [], 422, 'a decision with nothing in it');
$adproposalsSend($adproposalsAsha, 'decide.busy', $adproposalsPath('4', $adproposalsId('a9')), $adproposalsDecision('apply', str_repeat('9', 64), '0001'), 409, 'a decision while a reply runs');
$adproposalsSend($adproposalsAsha, 'decide.stale', $adproposalsPath('2', $adproposalsId('a4')), $adproposalsDecision('apply', str_repeat('0', 64), '0001'), 409, 'a decision on a proposal that changed');
$adproposalsSend($adproposalsAsha, 'decide.reviewed', $adproposalsPath('2', $adproposalsId('a7')), $adproposalsDecision('reject', str_repeat('7', 64), '0001'), 409, 'rejecting what was applied');
$adproposalsSend($adproposalsAsha, 'decide.too-many', $adproposalsPath('2', $adproposalsId('a5')), $adproposalsDecision('apply', str_repeat('5', 64), '0001'), 422, 'a change leaving eleven samples');
$adproposalsSend($adproposalsAsha, 'decide.outdated', $adproposalsPath('2', $adproposalsId('a3')), $adproposalsDecision('apply', str_repeat('3', 64), '0001'), 409, 'applying a change to an older draft');
$adproposalsSend($adproposalsAsha, 'decide.no-type', $adproposalsPath('1', $adproposalsId('aa')), $adproposalsDecision('apply', str_repeat('a', 64), '0001'), 404, 'a data source of no device type');
$adproposalsSend($adproposalsAsha, 'decide.no-name', $adproposalsPath('1', $adproposalsId('ab')), $adproposalsDecision('apply', str_repeat('b', 64), '0001'), 422, 'a data source with no name');

// Made again against today's draft.
$adproposalsSend($adproposalsAsha, 'renew.unknown', $adproposalsPath('2', $adproposalsId('fe'), 'renew'), [], 404, 'renewing no proposal');
$adproposalsSend($adproposalsAsha, 'renew.profile', $adproposalsPath('3', $adproposalsId('a8'), 'renew'), [], 404, "renewing in a profile's conversation");
$adproposalsSend($adproposalsAsha, 'renew.busy', $adproposalsPath('4', $adproposalsId('a9'), 'renew'), [], 409, 'renewing while a reply runs');
$adproposalsSend($adproposalsAsha, 'renew.reuse', $adproposalsPath('2', $adproposalsId('a4'), 'renew'), [], 409, 'renewing a reuse');
$adproposalsSend($adproposalsAsha, 'renew.current', $adproposalsPath('2', $adproposalsId('a2'), 'renew'), [], 409, 'renewing a change to the current draft');
$adproposalsSend($adproposalsAsha, 'renew.too-many', $adproposalsPath('2', $adproposalsId('a6'), 'renew'), [], 409, 'renewing a change that would leave eleven samples');
$adproposalsSend($adproposalsAsha, 'renew', $adproposalsPath('2', $adproposalsId('a3'), 'renew'), [], 200, 'renewing an outdated change');
$adproposalsSend($adproposalsAsha, 'renew.again', $adproposalsPath('2', $adproposalsId('a3'), 'renew'), [], 409, 'renewing it again');

// Decided: rejected, reused, made and changed, and the assistant asked to go on.
$adproposalsSend($adproposalsAsha, 'decide.reject', $adproposalsPath('1', $adproposalsId('ac')), $adproposalsDecision('reject', str_repeat('c', 64), '0101'), 200, 'rejecting a new data source');
$adproposalsSql('settle.1', $adproposalsSettle);
$adproposalsSend($adproposalsAsha, 'decide.reject.again', $adproposalsPath('1', $adproposalsId('ac')), $adproposalsDecision('reject', str_repeat('c', 64), '0102'), 200, 'rejecting it again');
$adproposalsSql('settle.2', $adproposalsSettle);
$adproposalsSend($adproposalsAsha, 'decide.dismiss-outdated', $adproposalsPath('2', $adproposalsId('a6')), $adproposalsDecision('reject', str_repeat('6', 64), '0103'), 200, 'dismissing an outdated change');
$adproposalsSend($adproposalsAsha, 'decide.reuse', $adproposalsPath('2', $adproposalsId('a4')), $adproposalsDecision('apply', str_repeat('4', 64), '0104'), 200, 'reusing a data source');
$adproposalsSql('settle.3', $adproposalsSettle);
$adproposalsSend($adproposalsAsha, 'decide.reuse.again', $adproposalsPath('2', $adproposalsId('a4')), $adproposalsDecision('apply', str_repeat('4', 64), '0105'), 200, 'reusing it again');
$adproposalsSql('settle.4', $adproposalsSettle);
$adproposalsSend($adproposalsAsha, 'decide.create', $adproposalsPath('1', $adproposalsId('a1')), $adproposalsDecision('apply', str_repeat('1', 64), '0106'), 200, 'making a data source');
$adproposalsSql('settle.5', $adproposalsSettle);
$adproposalsRenewed = $examples['adapter-proposals.renew']['response']['body']->data;
$adproposalsSend($adproposalsAsha, 'decide.renewed', $adproposalsPath('2', $adproposalsRenewed->uuid), $adproposalsDecision('apply', $adproposalsRenewed->content_hash, '0107'), 200, 'applying the change made again');
$adproposalsSql('settle.6', $adproposalsSettle);
$adproposalsSend($adproposalsAsha, 'decide.moved-on', $adproposalsPath('2', $adproposalsId('a2')), $adproposalsDecision('apply', str_repeat('2', 64), '0108'), 409, 'applying a change the draft moved past');

$adproposalsVik = $browser();
$adproposalsVik->signIn('adapter-proposals.login.viewer', $viewer->email);
$adproposalsOrder[] = 'adapter-proposals.login.viewer.csrf-cookie';
$adproposalsOrder[] = 'adapter-proposals.login.viewer';
$adproposalsSend($adproposalsVik, 'viewer.decide', $adproposalsPath('5', $adproposalsId('ad')), $adproposalsDecision('apply', str_repeat('d', 64), '0201'), 403, 'a member making a data source');
$adproposalsSend($adproposalsVik, 'viewer.other', $adproposalsPath('2', $adproposalsId('a4')), $adproposalsDecision('apply', str_repeat('4', 64), '0202'), 404, "someone else's conversation");

// What the requests changed: the proposals, the data sources they saved, the replies
// queued and what the conversations heard. Made UUIDs are left out.
$adproposalsEffects = <<<'SQL'
select json_build_object(
    'proposals', (select coalesce(json_agg(json_build_object('conversation', p.conversation_id, 'kind', p.kind, 'status', p.status, 'summary', p.summary,
        'draft_revision', p.draft_revision, 'hash', p.content_hash, 'code', p.code, 'source', p.source::text, 'fixtures', p.fixtures::text,
        'removed', p.removed_fixtures::text, 'evidence', p.evidence::text, 'adapter', a.name, 'touched', p.updated_at > '2026-01-10 09:30:00') order by p.conversation_id, p.summary, p.status), '[]')
        from public.device_adapter_proposals p left join public.device_adapters a on a.id = p.device_adapter_id where p.conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%'),
    'sources', (select coalesce(json_agg(json_build_object('name', a.name, 'status', a.status, 'draft', a.draft_revision, 'code', a.code, 'fixtures', a.fixtures::text,
        'source', a.source::text, 'artifact', p.uuid, 'revisions', (select json_agg(json_build_object('revision', r.revision, 'hash', r.content_hash, 'definition', r.definition::text,
            'tested', r.tested_at is not null) order by r.revision) from public.device_adapter_revisions r where r.device_adapter_id = a.id)) order by a.name), '[]')
        from public.device_adapters a join public.device_profile_artifacts p on p.id = a.device_profile_artifact_id
        where a.organization_id = (select organization_id from public.device_adapters where id = 970041) and (a.id = 970041 or a.name like '% 987')),
    'conversations', (select coalesce(json_agg(json_build_object('id', c.id, 'adapter', a.name, 'touched', c.updated_at > '2026-01-10 09:30:00') order by c.id), '[]')
        from public.assistant_conversations c left join public.device_adapters a on a.id = c.device_adapter_id where c.id::text like 'b5c0ffee-0000-4000-8000-0000000087%'),
    'runs', (select coalesce(json_agg(json_build_object('conversation', conversation_id, 'request', request_id, 'status', status, 'prompt', prompt, 'reserved', reserved_usd) order by request_id), '[]')
        from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%'),
    'events', (select coalesce(json_agg(json_build_object('conversation', e.conversation_id, 'type', e.type, 'payload', e.payload::jsonb - 'uuid') order by e.id), '[]')
        from public.assistant_events e where e.conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%'),
    'activity', (select coalesce(json_agg(json_build_object('event', l.event, 'properties', l.properties::jsonb) order by l.id), '[]')
        from public.activity_log l where l.event = 'device.adapter.draft.saved')
) as effects
SQL;
$examples['adapter-proposals.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $adproposalsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($adproposalsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-proposals.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('id', '>', $adproposalsJobs)->where('queue', 'assistant')->count()]];
$examples['adapter-proposals.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $adproposalsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::table('jobs')->where('id', '>', $adproposalsJobs)->delete();
DB::unprepared(<<<'SQL'
delete from public.assistant_events where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.device_adapter_proposals where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_runs where conversation_id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_conversations where id::text like 'b5c0ffee-0000-4000-8000-0000000087%';
delete from public.assistant_budgets;
delete from public.activity_log where event = 'device.adapter.draft.saved';
delete from public.device_adapter_revisions where device_adapter_id in (select id from public.device_adapters where name like '% 987') or device_adapter_id between 970000 and 979999;
delete from public.device_adapters where name like '% 987';
SQL);
DB::unprepared($adapterReadsCleanup);
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$adproposalsEnv(['IOT_ASSISTANT_ENABLED' => null, 'IOT_HELP_AI_ENABLED' => null, 'IOT_ASSISTANT_PROVIDER' => null, 'IOT_ASSISTANT_MODEL' => null,
    'IOT_ASSISTANT_DAILY_BUDGET_USD' => null, 'IOT_ASSISTANT_RUN_BUDGET_USD' => null, 'OPENAI_API_KEY' => null, 'ANTHROPIC_API_KEY' => null,
    'QUEUE_CONNECTION' => 'sync']);
$adaptersOn('false');
$app = $boot();
