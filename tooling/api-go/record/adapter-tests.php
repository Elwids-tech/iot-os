<?php

declare(strict_types=1);

/*
 * A draft's decoder tested and a data source's proposal decided from its page (spec 041,
 * Part 13i): AdapterController::test with the adapter manager faked as it answered (an
 * OPC UA draft by PointMaps::check), and
 * AdapterController::proposalDecision. Run by record-examples.php after
 * adapter-sources.php, in its scope: the fixtures of adapter-reads.php
 * (`adapter-reads.setup`) are put back first with the changes in `adapter-tests.setup`,
 * and taken away again at the end. The requests are listed in `adapter-tests.order`, and
 * `adapter-tests.effects` is what they changed.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');

// Line meters' draft 2 and Vendor API's draft 1 get a decoder and samples to test (the
// API's kept with numbered keys, as an old save left them); one more pending change to
// Line meters is the admin's to reject.
$testsSetup = <<<'SQL'
update public.device_adapter_revisions set definition = '{"name": "Line meters", "artifact_uuid": "00000000-0000-4000-8000-0000000ad002", "code": "function decode(input) { return {sourceDeviceId: \"M-1\", metrics: []}; }", "fixtures": [{"topic": "meters/1/live", "payload": {"flow": 12}}, {"topic": "meters/2/live", "payload_base64": "eyJmbG93IjogM30="}], "source": {"type": "platform", "url": null, "topics": ["meters/+/live"]}}' where id = 970052;
update public.device_adapter_revisions set definition = '{"name": "Vendor API", "code": "function decode(input) { return input; }", "fixtures": {"1": {"payload": {"b": 2}, "source": "poll"}, "0": {"payload": {"a": 1}, "source": "poll"}}, "source": {"type": "poll"}}' where id = 970054;
insert into public.device_adapter_proposals (id, uuid, device_adapter_id, conversation_id, user_id, draft_revision, code, summary, evidence, content_hash, status,
        created_at, updated_at, organization_id, kind, name, artifact_uuid, source, fixtures, removed_fixtures)
    select 970104, '00000000-0000-4000-8000-0000000ad02e', 970041, '00000000-0000-4000-8000-0000000ad0c1', id, 2, null, 'Drop the topic filter.', '{}', repeat('b', 64), 'pending',
        '2026-02-01 11:10:00', '2026-02-01 11:10:00', organization_id, 'change', null, null, null, null, null
    from (select u.id, a.organization_id from public.users u, public.device_adapters a where u.email = 'admin@example.test' and a.id = 970041) found;
SQL;
DB::unprepared($testsSetup);
$examples['adapter-tests.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $testsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Laravel's throttle counts a person's requests on every limited route under one key.
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$testsOrder = [];
$testsPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/';
$testsLine = $testsPrefix.'00000000-0000-4000-8000-0000000ad020';
$testsHook = $testsPrefix.'00000000-0000-4000-8000-0000000ad030';
$testsApi = $testsPrefix.'00000000-0000-4000-8000-0000000ad040';
$testsAnswers = static fn (array|string $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES)];
$testsStep = static function (string $name, object $who, string $path, ?array $body, int $status, ?array $manager = null) use (&$testsOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-tests.'.$name, 'POST', $path, $body), $status, 'adapter-tests.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $testsOrder[] = 'adapter-tests.'.$name;
};
$testsAsha = $browser();
$testsAsha->signIn('adapter-tests.login.admin', $admin->email);
$testsVik = $browser();
$testsVik->signIn('adapter-tests.login.viewer', $viewer->email);

// The decoder test: refused for no revision, a draft not the latest, a viewer, a data
// source nobody has.
$testsStep('test.invalid', $testsAsha, $testsLine.'/test', [], 422);
$testsStep('test.zero', $testsAsha, $testsLine.'/test', ['draft_revision' => 0], 422);
$testsStep('test.stale', $testsAsha, $testsLine.'/test', ['draft_revision' => 1], 409);
$testsStep('viewer.test', $testsVik, $testsLine.'/test', ['draft_revision' => 2], 403);
$testsStep('test.unknown', $testsAsha, $testsPrefix.'00000000-0000-4000-8000-0000000adfff/test', ['draft_revision' => 1], 404);
// Run by the manager and kept on the revision; the samples sent as a list in their
// numbered order; refused by the manager; the manager down.
$testsStep('test', $testsAsha, $testsLine.'/test', ['draft_revision' => 2], 200,
    [$testsAnswers(['valid' => true, 'results' => [['passed' => true, 'output' => ['sourceDeviceId' => 'M-1', 'metrics' => []], 'logs' => ['décodé / ok']], ['passed' => true, 'output' => ['sourceDeviceId' => 'M-1', 'metrics' => []]]]])]);
$testsStep('test.poll', $testsAsha, $testsApi.'/test', ['draft_revision' => 1], 200,
    [$testsAnswers(['valid' => false, 'results' => [['passed' => true], ['passed' => false, 'error' => 'b is not a reading']]])]);
$testsStep('test.rejected', $testsAsha, $testsApi.'/test', ['draft_revision' => 1], 422, [$testsAnswers(['message' => 'The decoder does not compile.'], 422)]);
$testsStep('test.unavailable', $testsAsha, $testsApi.'/test', ['draft_revision' => 1], 503, [$testsAnswers(['message' => 'down'], 503)]);

// An OPC UA draft tested by its review check (spec 038 US3): the manager finds and reads
// every point, with the organization's limit of five points. A command on a connection
// with no write sign-in is refused; given one, a map one point over the limit is refused;
// back inside it, valid. The server out of reach, and a connection of another
// organization, are refused.
$testsFloor = $testsPrefix.'00000000-0000-4000-8000-0000000ad050';
$testsMap = static fn (string $connection, int $equipment): string => json_encode(['name' => 'Floor 3 server', 'source' => ['type' => 'opcua', 'connection_uuid' => '00000000-0000-4000-8000-0000000'.$connection,
    'point_map' => ['rhythm_seconds' => 60, 'readings' => [['key' => 'flow'], ['key' => 'valve', 'command' => ['kind' => 'setpoint', 'min' => 0, 'max' => 100]]],
        'equipment' => array_map(fn (int $i) => ['source_id' => 'L03/VAV-'.$i, 'display_name' => 'VAV '.$i, ...($i % 2 === 1 ? ['missing' => ['valve']] : [])], range(1, $equipment))]]], JSON_UNESCAPED_SLASHES);
$testsSql = static function (string $name, string $sql) use (&$examples, &$testsOrder): void {
    DB::unprepared($sql);
    $examples['adapter-tests.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $testsOrder[] = 'adapter-tests.'.$name;
};
$testsPoints = static function (string $value): void {
    putenv("IOT_OPCUA_MAX_POINTS={$value}");
    $_ENV['IOT_OPCUA_MAX_POINTS'] = $_SERVER['IOT_OPCUA_MAX_POINTS'] = $value;
};
$testsPoints('5');
$testsChecked = $testsAnswers(['valid' => true, 'equipment' => [['source_id' => 'L03/VAV-1', 'readings' => [['key' => 'flow', 'value' => 12.5, 'data_type' => 'Double']]]], 'problems' => []]);
$testsSql('opcua.setup', "update public.device_adapter_revisions set definition = '".$testsMap('ad060', 2)."' where id = 970055;");
$testsStep('test.opcua.command', $testsAsha, $testsFloor.'/test', ['draft_revision' => 1], 200, [$testsChecked]);
$testsSql('opcua.over', "update public.adapter_connections set write_identity = 'username', write_secrets = ':writer' where id = 970031;
    update public.device_adapter_revisions set definition = '".$testsMap('ad060', 4)."' where id = 970055;");
$testsStep('test.opcua.over', $testsAsha, $testsFloor.'/test', ['draft_revision' => 1], 200,
    [$testsAnswers(['valid' => true, 'equipment' => [], 'problems' => [['source_id' => 'L03/VAV-4/Valve', 'key' => 'valve', 'problem' => 'The server does not let this point be written.']]])]);
$testsSql('opcua.inside', "update public.device_adapter_revisions set definition = '".$testsMap('ad060', 3)."' where id = 970055;");
$testsStep('test.opcua', $testsAsha, $testsFloor.'/test', ['draft_revision' => 1], 200, [$testsChecked]);
$testsStep('test.opcua.unreachable', $testsAsha, $testsFloor.'/test', ['draft_revision' => 1], 422,
    [$testsAnswers(['reason' => 'timeout', 'message' => 'The server did not answer in time.', 'fix' => 'Check the address and the firewall.'])]);
$testsSql('opcua.elsewhere', "update public.device_adapter_revisions set definition = '".$testsMap('ad062', 2)."' where id = 970055;");
$testsStep('test.opcua.elsewhere', $testsAsha, $testsFloor.'/test', ['draft_revision' => 1], 422);
$testsPoints('10000');

// A proposal decided from the adapter's page: refused when invalid, for a viewer, for
// another person's proposal, for another data source's, for one nobody has, for a
// content hash that changed; then applied (the proposal takes the adapter's
// organization), applied again, rejected once applied, and another one rejected.
$testsProposal = static fn (string $path, string $uuid): string => $path.'/proposals/00000000-0000-4000-8000-0000000'.$uuid.'/decision';
$testsStep('decide.invalid', $testsAsha, $testsProposal($testsLine, 'ad02b'), ['action' => 'keep', 'content_hash' => 'short'], 422);
$testsStep('viewer.decide', $testsVik, $testsProposal($testsLine, 'ad02b'), ['action' => 'apply', 'content_hash' => str_repeat('8', 64)], 403);
$testsStep('decide.someone-else', $testsAsha, $testsProposal($testsLine, 'ad02d'), ['action' => 'apply', 'content_hash' => str_repeat('a', 64)], 404);
$testsStep('decide.other-source', $testsAsha, $testsProposal($testsHook, 'ad02b'), ['action' => 'apply', 'content_hash' => str_repeat('8', 64)], 404);
$testsStep('decide.unknown', $testsAsha, $testsProposal($testsLine, 'adfff'), ['action' => 'apply', 'content_hash' => str_repeat('8', 64)], 404);
$testsStep('decide.changed', $testsAsha, $testsProposal($testsLine, 'ad02b'), ['action' => 'apply', 'content_hash' => str_repeat('c', 64)], 409);
$testsStep('decide.apply', $testsAsha, $testsProposal($testsLine, 'ad02b'), ['action' => 'apply', 'content_hash' => str_repeat('8', 64)], 200);
$testsStep('decide.apply.again', $testsAsha, $testsProposal($testsLine, 'ad02b'), ['action' => 'apply', 'content_hash' => str_repeat('8', 64)], 200);
$testsStep('decide.reject.applied', $testsAsha, $testsProposal($testsLine, 'ad02b'), ['action' => 'reject', 'content_hash' => str_repeat('8', 64)], 409);
$testsStep('decide.reject', $testsAsha, $testsProposal($testsLine, 'ad02e'), ['action' => 'reject', 'content_hash' => str_repeat('b', 64)], 200);

$testsEffects = <<<'SQL'
    select json_build_object(
        'revisions', (select json_agg(json_build_object('id', id, 'hash', content_hash, 'definition', definition::text, 'result', test_result::text,
            'tested', tested_at > '2026-03-01') order by id) from public.device_adapter_revisions where id between 970000 and 979999),
        'proposals', (select json_agg(json_build_object('uuid', uuid, 'status', status, 'organization', organization_id is not null, 'adapter', device_adapter_id,
            'touched', updated_at > '2026-03-01') order by id) from public.device_adapter_proposals where id between 970000 and 979999),
        'draft', (select json_build_object('draft', draft_revision, 'code', code, 'fixtures', fixtures::text, 'source', source::text) from public.device_adapters where id = 970041),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'properties', properties::jsonb) order by id), '[]')
            from public.activity_log where event = 'device.adapter.draft.saved')
    ) as effects
    SQL;
$examples['adapter-tests.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $testsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($testsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['adapter-tests.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $testsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
DB::table('activity_log')->where('event', 'device.adapter.draft.saved')->delete();
putenv('IOT_OPCUA_MAX_POINTS');
unset($_ENV['IOT_OPCUA_MAX_POINTS'], $_SERVER['IOT_OPCUA_MAX_POINTS']);
DB::unprepared($adapterReadsCleanup);
