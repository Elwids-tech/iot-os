<?php

declare(strict_types=1);

/*
 * What the platform's own monitoring reports (spec 041, Part 15a): Alertmanager's
 * alerts and the host watchdog's, recorded in the event log and emailed to the
 * operator as their settings ask, and the watchdog settings the watchdog reads. Run by
 * record-examples.php, in its scope; it leaves the tables as it found them.
 *
 * `monitoring-ingest.setup` is the SQL both builds start from; the requests are listed
 * in `monitoring-ingest.order` (an `SQL` example in it is run there),
 * `monitoring-ingest.effects` is what they changed and `monitoring-ingest.mails` what
 * the alerts worker then sent.
 */

$ingestEnv = static function (array $variables): void {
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
$ingestToken = 'recorded-monitoring-ingest-token-0000000001';
$ingestEnv(['NOTIFICATION_INGEST_TOKEN' => $ingestToken, 'NOTIFICATION_OPERATOR_EMAIL' => 'operator-989@example.test']);
$app = $boot();
$ingestJobs = (int) DB::table('jobs')->max('id');

// The operator, a super administrator with a confirmed address: service alerts at every
// level but info, the watchdog when critical or recovered.
$ingestSetup = <<<'SQL'
delete from public.notification_email_deliveries where notification_event_id in (select id from public.notification_events where summary like '%989%');
delete from public.notification_events where summary like '%989%';
delete from public.notification_preferences where user_id = 989001;
delete from public.users where id = 989001;
insert into public.users (id, name, email, email_verified_at, password, is_super_admin, created_at, updated_at)
    values (989001, 'Olu Operator', 'operator-989@example.test', '2026-01-01 00:00:00', 'not-a-password', true, '2026-01-01 00:00:00', '2026-01-01 00:00:00');
insert into public.notification_preferences (user_id, email_enabled, revision, grid, ticket_email, created_at, updated_at)
    values (989001, true, 1, '{"workflow":{"critical":true,"warning":true,"info":true,"recovery":true},"service":{"critical":true,"warning":true,"info":false,"recovery":true},"watchdog":{"critical":true,"warning":false,"info":false,"recovery":true}}',
        true, '2026-01-01 00:00:00', '2026-01-01 00:00:00');
SQL;
DB::unprepared($ingestSetup);
$examples['monitoring-ingest.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ingestSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$ingestOrder = [];
$ingestBearer = ['Authorization' => 'Bearer '.$ingestToken];
$ingestMonitor = $browser();
$ingestSend = static function (string $name, string $method, string $path, ?array $body, array $headers, int $status, string $what)
    use (&$ingestOrder, $expect, $ingestMonitor): void {
    $expect($ingestMonitor->send("monitoring-ingest.{$name}", $method, $path, $body, $headers), $status, $what);
    $ingestOrder[] = "monitoring-ingest.{$name}";
};
$ingestSql = static function (string $name, string $sql) use (&$examples, &$ingestOrder): void {
    DB::unprepared($sql);
    $examples["monitoring-ingest.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $ingestOrder[] = "monitoring-ingest.{$name}";
};
$alertmanager = '/api/internal/notifications/alertmanager';
$watchdog = '/api/internal/notifications/watchdog';
$disk = ['status' => 'firing', 'fingerprint' => 'disk-989', 'startsAt' => '2026-03-01T10:00:00Z',
    'labels' => ['alertname' => 'DiskFilling989', 'instance' => 'db-1', 'severity' => 'critical', 'service' => 'postgres', 'environment' => 'production'],
    'annotations' => ['summary' => 'Disk filling', 'description' => 'Disk 989 is 91% full.']];
$queue = ['status' => 'firing', 'fingerprint' => 'queue-989', 'startsAt' => '2026-03-01T12:30:00+02:00',
    'labels' => ['environment' => 'staging', 'alertname' => 'QueueBacklog989', 'severity' => 'page'],
    'annotations' => ['summary' => 'Queue 989 is backing up.']];

// Who may report.
$ingestSend('alertmanager.no-token', 'POST', $alertmanager, ['alerts' => [$disk]], [], 401, 'an alert without the ingest token');
$ingestSend('alertmanager.wrong-token', 'POST', $alertmanager, ['alerts' => [$disk]], ['Authorization' => 'Bearer '.str_repeat('x', 43)], 401, 'an alert with another token');
$ingestSend('alertmanager.invalid', 'POST', $alertmanager, ['alerts' => [
    ['status' => 'pending', 'startsAt' => 'soon', 'labels' => ['severity' => str_repeat('s', 21)], 'annotations' => ['summary' => str_repeat('s', 4001)]],
    ['fingerprint' => str_repeat('f', 129), 'endsAt' => 'later', 'labels' => 'all'],
]], $ingestBearer, 422, 'alerts with every field wrong');
$ingestSend('alertmanager.empty', 'POST', $alertmanager, ['alerts' => []], $ingestBearer, 422, 'no alerts');

// Alerts: two firing, the same again, one resolved, a late firing after its recovery, an
// info alert the operator does not want emailed and one resolved with no end.
$ingestSend('alertmanager.firing', 'POST', $alertmanager, ['alerts' => [$disk, $queue]], $ingestBearer, 200, 'two firing alerts');
$ingestSend('alertmanager.again', 'POST', $alertmanager, ['alerts' => [$disk]], $ingestBearer, 200, 'the same alert again');
$ingestSend('alertmanager.resolved', 'POST', $alertmanager, ['alerts' => [[...$disk, 'status' => 'resolved', 'endsAt' => '2026-03-01T11:15:00Z']]], $ingestBearer, 200, 'the alert resolved');
$late = ['fingerprint' => 'late-989', 'startsAt' => '2026-03-02T08:00:00Z', 'labels' => ['alertname' => 'Late989', 'severity' => 'warning'], 'annotations' => ['description' => 'Late 989.']];
$ingestSend('alertmanager.late.resolved', 'POST', $alertmanager, ['alerts' => [[...$late, 'status' => 'resolved', 'endsAt' => '2026-03-02T08:05:00Z']]], $ingestBearer, 200, 'a recovery first');
$ingestSend('alertmanager.late.firing', 'POST', $alertmanager, ['alerts' => [[...$late, 'status' => 'firing']]], $ingestBearer, 200, 'its firing after it');
$ingestSend('alertmanager.info', 'POST', $alertmanager, ['alerts' => [['status' => 'firing', 'fingerprint' => 'info-989', 'startsAt' => '2026-03-03T09:00:00.250Z',
    'labels' => ['alertname' => 'Info989', 'severity' => 'info'], 'annotations' => ['summary' => 'Info 989.']]]], $ingestBearer, 200, 'an info alert');

// The watchdog.
$ingestSend('watchdog-preferences.no-token', 'GET', '/api/internal/notifications/watchdog-preferences', null, [], 401, 'the watchdog settings without the token');
$ingestSend('watchdog-preferences', 'GET', '/api/internal/notifications/watchdog-preferences', null, $ingestBearer, 200, 'the watchdog settings');
$ingestSend('watchdog.no-token', 'POST', $watchdog, ['event_id' => 'e'], [], 401, 'a watchdog report without the token');
$ingestSend('watchdog.invalid', 'POST', $watchdog, ['event_id' => str_repeat('e', 129), 'status' => 'down', 'occurred_at' => 'yesterday-ish'], $ingestBearer, 422, 'a watchdog report with every field wrong');
$ingestSend('watchdog.firing', 'POST', $watchdog, ['event_id' => 'wd-989-1', 'incident_id' => 'wd-989', 'status' => 'firing', 'occurred_at' => '2026-03-04T06:00:00Z',
    'summary' => 'Host 989 stopped answering.'], $ingestBearer, 200, 'the watchdog firing');
$ingestSend('watchdog.resolved', 'POST', $watchdog, ['event_id' => 'wd-989-2', 'incident_id' => 'wd-989', 'status' => 'resolved', 'occurred_at' => '2026-03-04T06:20:00-06:00',
    'summary' => 'Host 989 answers again.'], $ingestBearer, 200, 'the watchdog recovered');

// The operator stops wanting service recoveries before the worker gets to them.
$ingestSql('recoveries-off', <<<'SQL'
update public.notification_preferences set grid = '{"workflow":{"critical":true,"warning":true,"info":true,"recovery":true},"service":{"critical":true,"warning":true,"info":false,"recovery":false},"watchdog":{"critical":true,"warning":false,"info":false,"recovery":true}}'
    where user_id = 989001
SQL);

$ingestEffects = <<<'SQL'
select json_build_object(
    'events', (select coalesce(json_agg(json_build_object('source', source, 'organization', organization_id, 'severity', severity, 'status', status, 'active', active,
        'title', title, 'summary', summary, 'service', service, 'environment', environment, 'link', link, 'labels', labels::jsonb, 'labels_text', labels::text,
        'occurred_at', occurred_at, 'occurrences', occurrences, 'keys', length(event_key) = 64 and length(incident_key) = 64) order by title, status, id), '[]')
        from public.notification_events where summary like '%989%'),
    'deliveries', (select coalesce(json_agg(json_build_object('event', e.title, 'status', e.status, 'user', u.email, 'delivery', d.status) order by e.title, e.status), '[]')
        from public.notification_email_deliveries d join public.notification_events e on e.id = d.notification_event_id join public.users u on u.id = d.user_id
        where e.summary like '%989%')
) as effects
SQL;
$ingestQueued = DB::table('jobs')->where('id', '>', $ingestJobs)->where('queue', 'alerts')->count();
$examples['monitoring-ingest.jobs'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $ingestQueued]];

// The emails: each queued delivery, in order, as the alerts worker sends it.
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
foreach (DB::table('jobs')->where('id', '>', $ingestJobs)->where('queue', 'alerts')->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['monitoring-ingest.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => app('mail.manager')->mailer('array')->getSymfonyTransport()->messages()
        ->map(fn ($sent): array => [
            'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $sent->getOriginalMessage()->getTo()),
            'subject' => $sent->getOriginalMessage()->getSubject(),
            'text' => $sent->getOriginalMessage()->getTextBody(),
        ])->values()->all()]];
config(['mail.default' => 'log']);
app('mail.manager')->forgetMailers();
$examples['monitoring-ingest.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $ingestEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($ingestEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['monitoring-ingest.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $ingestOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables as they were found.
DB::table('jobs')->where('id', '>', $ingestJobs)->delete();
DB::unprepared(<<<'SQL'
delete from public.notification_email_deliveries where notification_event_id in (select id from public.notification_events where summary like '%989%');
delete from public.notification_events where summary like '%989%';
delete from public.notification_preferences where user_id = 989001;
delete from public.users where id = 989001;
SQL);
$ingestEnv(['NOTIFICATION_INGEST_TOKEN' => null, 'NOTIFICATION_OPERATOR_EMAIL' => null]);
$app = $boot();
