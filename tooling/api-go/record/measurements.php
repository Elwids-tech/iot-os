<?php

declare(strict_types=1);

/*
 * A device's measurements in the portal and get_measurements (spec 041, Part 12g):
 * aggregated history at observed time, stored records, a state parameter's durations
 * and transitions, and a counter's increase per calendar bucket. Required by
 * record-examples.php, with its cast in scope.
 *
 * get_measurements is recorded in record-examples.php, where the agents are switched on.
 *
 * Relay 30 (Harbour) came from Relay 29 (Acme), which came from Relay 28 (Harbour), as
 * in the application reads (`apps.telemetry-moves-setup`, run again here): the move to
 * Harbour shared its history, so the earlier parts are read and joined. Till 02 stopped
 * sharing, so it reads only its own. `measurements.setup` gives both a configuration
 * whose profile names a counter, a switch, a colour and a plain number, and maps them
 * across the profile copies. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;

DB::unprepared($movesSetup);
$measurementsSetup = <<<'SQL'
    do $$
    declare
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        sensor bigint := (select id from public.device_profiles where name = 'Sensor' and organization_id = acme);
        sensor_artifact bigint := (select min(id) from public.device_profile_artifacts where device_profile_id = sensor);
        profile jsonb := jsonb_build_object('parameters', jsonb_build_array(
            jsonb_build_object('uuid', '00000000-0000-4000-8000-0000000ab6f0', 'key', 'energy', 'kind', 'counter', 'data_type', 'number',
                'counter', jsonb_build_object('rollover_at', 99999)),
            jsonb_build_object('uuid', '00000000-0000-4000-8000-0000000ab6f4', 'key', 'running', 'data_type', 'boolean'),
            jsonb_build_object('uuid', '00000000-0000-4000-8000-0000000ab6f7', 'key', 'lamp', 'data_type', 'string', 'format', 'hex_color'),
            jsonb_build_object('uuid', '00000000-0000-4000-8000-0000000ab6f8', 'key', 'flow', 'data_type', 'number'),
            jsonb_build_object('uuid', '00000000-0000-4000-8000-0000000ab6fb', 'key', 'pulses', 'kind', 'counter', 'data_type', 'integer')));
    begin
        -- Relay 30's configuration holds the profile as JSON text, Till 02's as an object.
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
          select v.uuid, d.id, sensor_artifact, 1, 'recorded',
              jsonb_build_object('profile_artifact_uuid', 'recorded', 'mappings', '[]'::jsonb,
                  'profile_canonical_json', case when v.text then to_jsonb(profile::text) else profile end), '2026-01-09 00:00:00+00'
            from (values ('00000000-0000-4000-8000-0000000ab6fa'::uuid, '00000000-0000-4000-8000-0000000ab6da', true),
                         ('00000000-0000-4000-8000-0000000ab6fc'::uuid, null, false)) as v(uuid, device, text)
            join public.devices d on d.uuid::text = coalesce(v.device, (select uuid::text from public.devices where code = 'till-02' and organization_id = harbour))
            order by v.uuid;
        -- The switch is mapped across both copies, as the counter is.
        update public.device_profile_copies set parameter_map = parameter_map || '{"00000000-0000-4000-8000-0000000ab6f5": "00000000-0000-4000-8000-0000000ab6f4"}'
         where created_at = '2026-01-08 00:00:00+00';
        update public.device_profile_copies set parameter_map = parameter_map || '{"00000000-0000-4000-8000-0000000ab6f6": "00000000-0000-4000-8000-0000000ab6f5"}'
         where created_at = '2026-01-05 00:00:00+00';
    end $$;
    SQL;
DB::unprepared($measurementsSetup);
$examples['measurements.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $measurementsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$measurementsOrder = [];
$measured = $browser();
$measured->signIn('measurements.login.admin', $admin->email);
$measuredNobody = $browser();
$measuredNobody->signIn('measurements.login.nobody', $nobody->email);
$measuredGuest = $browser();
$measuredGuest->send('measurements.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$relay30 = '00000000-0000-4000-8000-0000000ab6da';
$till02 = (string) DB::table('devices')->where('organization_id', $harbour->getKey())->where('code', 'till-02')->value('uuid');
$runtimeSays = static fn (mixed $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)];
$measure = static function (object $session, string $name, string $device, string $read, array $query, array $runtime, int $status, string $what)
    use (&$measurementsOrder, $expect, $harbour): void {
    $session->runtime = $runtime === [] ? ['status' => 500, 'body' => '{"message":"not asked"}'] : $runtime[0];
    $session->runtimeAnswers = count($runtime) > 1 ? $runtime : [];
    $expect($session->send('measurements.'.$name, 'GET', "/api/v1/organizations/{$harbour->uuid}/devices/{$device}/measurements/{$read}?".http_build_query($query)), $status, $what);
    $session->runtimeAnswers = [];
    $measurementsOrder[] = 'measurements.'.$name;
};
$span = static fn (string $parameter, array $more = []): array => ['parameter_uuid' => $parameter, 'from' => '2026-01-01T00:00:00Z', 'to' => '2026-01-20T00:00:00Z', ...$more];
$counter = '00000000-0000-4000-8000-0000000ab6f0';
$switch = '00000000-0000-4000-8000-0000000ab6f4';

// History at observed time: the earlier parts' series join the device's own by data type
// and unit, buckets at one time recombine, and pauses are found again across the joins.
$at = static fn (string $time): string => gmdate('Y-m-d\TH:i:s\Z', strtotime($time));
$point = static fn (string $time, mixed $value, int $count, array $more = []): array => ['at' => $at($time), 'value' => $value, 'min' => is_numeric($value) ? $value - 1 : null,
    'max' => is_numeric($value) ? $value + 1 : null, 'count' => $count, ...$more];
$numbers = static fn (array $points, array $more = []): array => ['configuration_uuid' => null, 'unit' => '°C', 'data_type' => 'number', 'points' => $points,
    'configurations' => [['configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1', 'from' => '2026-01-01T00:00:00.000000Z']], ...$more];
$historyOf = static fn (array $data, array $more = []): array => $runtimeSays(['from' => '2026-01-01T00:00:00.000000Z', 'to' => '2026-01-20T00:00:00.000000Z',
    'bucket_seconds' => 3600, 'data' => $data, ...$more]);
$oldest = $historyOf([$numbers([$point('2026-01-02 00:00', 20, 2), $point('2026-01-02 01:00', 21, 0, ['value' => null, 'min' => null, 'max' => null]),
    $point('2026-01-02 02:00', 22, 1)])], ['from' => '2025-12-30T00:00:00.000000Z']);
$middle = $historyOf([$numbers([$point('2026-01-02 02:00', 24, 3), $point('2026-01-02 03:00', 25, 1), $point('2026-01-02 04:00', 26, 1)]),
    $numbers([$point('2026-01-06 00:00', true, 1), $point('2026-01-06 00:00', false, 1)], ['unit' => null, 'data_type' => 'boolean'])]);
$own = $historyOf([$numbers([$point('2026-01-02 04:00', 'high', 1), $point('2026-01-03 04:00', 30, 2), $point('2026-01-03 05:00', 31, 2), $point('2026-01-03 06:00', 32, 2)]),
    $numbers([$point('2026-01-09 00:00', 7, 1)], ['unit' => 'kWh'])]);
// The device's own answer first, then the earlier parts' oldest first, as PHP asks them.
$measure($measured, 'history.moved', $relay30, 'history', $span($counter), [$own, $middle, $oldest], 200, "a moved device's history joined across its moves");
$measure($measured, 'history.moved.max-points', $relay30, 'history', $span($counter, ['max_points' => 1000]), [$own, $oldest, $middle], 200, 'more points, the parts answering the other way round');
$measure($measured, 'history.moved.one-point', $relay30, 'history', $span($counter), [$historyOf([$numbers([$point('2026-01-09 00:00', 7, 1)])]), $historyOf([]), $historyOf([$numbers([])])], 200,
    'series too short to find pauses in');
$measure($measured, 'history.moved.too-many', $relay30, 'history', $span($counter),
    [$historyOf([$numbers(array_map(static fn (int $n): array => ['at' => gmdate('Y-m-d\TH:i:s\Z', strtotime('2026-01-02') + $n * 60), 'value' => $n, 'count' => 1], range(1, 2001)))])], 422,
    'more than 2000 points over every answer');
$measure($measured, 'history.own', $till02, 'history', $span($counter), [$own], 200, 'a device whose move stopped sharing reads its own only');
$measure($measured, 'history.runtime-504', $relay30, 'history', $span($counter), [$runtimeSays(['message' => 'The range took too long.'], 504)], 504, 'a runtime that ran out of time');
$measure($measured, 'history.runtime-422', $till02, 'history', $span($counter), [$runtimeSays(['message' => 'The configuration does not compile.'], 422)], 422, 'a runtime that refuses');
foreach (['max-points-low' => ['max_points' => 9], 'max-points-high' => ['max_points' => 1001], 'backwards' => ['to' => '2025-12-01T00:00:00Z'],
    'no-parameter' => ['parameter_uuid' => null], 'not-a-uuid' => ['parameter_uuid' => 'energy'], 'not-a-date' => ['from' => 'yesterday-ish']] as $case => $more) {
    $measure($measured, 'history.invalid.'.$case, $relay30, 'history', array_filter($span($counter, $more), static fn (mixed $value): bool => $value !== null), [], 422, 'history with '.$case);
}

// Stored readings, as the application read pages them.
$record = static fn (int $n): array => ['event_uuid' => sprintf('00000000-0000-4000-8000-0000000ab8%02d', $n), 'configuration_uuid' => '00000000-0000-4000-8000-0000000ab6c1',
    'parameter_uuid' => '00000000-0000-4000-8000-0000000ab6f1', 'received_at' => sprintf('2026-01-%02dT09:00:00.000000Z', 20 - $n), 'observed_at' => sprintf('2026-01-%02dT08:59:59.500000Z', 20 - $n),
    'data_type' => 'number', 'unit' => '°C', 'value' => 20 + $n / 4, 'quality' => 'good', 'timestamp_source' => 'device', 'historical' => false, 'tags' => []];
$recordsOf = static fn (array $meta): array => $runtimeSays(['data' => array_map($record, [1, 2]), 'meta' => ['from' => '2026-01-01T00:00:00.000000Z', 'to' => '2026-01-20T00:00:00.000000Z',
    'limit' => 500, 'page_size' => 50, 'returned' => 2, 'consumed' => 2, 'next_cursor' => null, 'has_more' => false, 'limit_reached' => false, ...$meta]]);
$measure($measured, 'records.moved', $relay30, 'records', $span($counter), [$recordsOf([])], 200, "a moved device's records, then each earlier part's");
$measure($measured, 'records.own-cursor', $relay30, 'records', $span($counter, ['page_size' => 2, 'limit' => 10]), [$recordsOf(['next_cursor' => 'own-2', 'has_more' => true])], 200, 'its own records go on');
$measure($measured, 'records.earlier-page', $relay30, 'records', $span($counter, ['page_size' => 2, 'cursor' => 'earlier.2.1.']), [$recordsOf([])], 200, 'a page from before the move');
foreach (['limit-zero' => ['limit' => 0], 'page-size' => ['page_size' => 101], 'cursor-long' => ['cursor' => str_repeat('c', 513)], 'cursor-bad' => ['cursor' => 'earlier.x.1.']] as $case => $more) {
    $measure($measured, 'records.invalid.'.$case, $relay30, 'records', $span($counter, $more), [], 422, 'records with '.$case);
}

// A state parameter: its durations and transitions; a moved device's ranges are shared
// out by the time each covers, and the durations summed across them.
$timeline = static fn (array $changes): array => array_map(static fn (array $change): array => ['at' => $change[0], 'value' => $change[1], 'known' => true, 'data_type' => 'boolean'], $changes);
$stateOf = static fn (string $from, string $to, array $durations, array $changes, bool $sampled = false): array => $runtimeSays(['data' => ['from' => $from, 'to' => $to,
    'durations' => array_map(static fn (array $one): array => ['value' => $one[0], 'known' => $one[0] !== null, 'data_type' => 'boolean', 'duration_ms' => $one[1], 'percentage' => 50.0], $durations),
    'timeline' => $timeline($changes), 'sampled' => $sampled]]);
$measure($measured, 'state.moved', $relay30, 'state-history', $span($switch), [
    $stateOf('2026-01-01T00:00:00.000000Z', '2026-01-05T00:00:00.000000Z', [[true, 3600000], [false, 1800000]], [['2026-01-02T00:00:00Z', true], ['2026-01-03T00:00:00Z', false]]),
    $stateOf('2026-01-05T00:00:00.000000Z', '2026-01-08T00:00:00.000000Z', [[false, 7200000], [null, 60000]], [['2026-01-06T00:00:00Z', false]], true),
    $stateOf('2026-01-08T00:00:00.000000Z', '2026-01-20T00:00:00.000000Z', [[true, 1800000]], [['2026-01-09T00:00:00Z', true]]),
], 200, "a moved device's state over its moves, the durations summed");
$measure($measured, 'state.moved.max-points', $relay30, 'state-history', $span($switch, ['max_points' => 37]), [
    $stateOf('2026-01-01T00:00:00.000000Z', '2026-01-05T00:00:00.000000Z', [], []),
], 200, 'fewer points shared out by the time each range covers');
$measure($measured, 'state.after-the-moves', $relay30, 'state-history', $span($switch, ['from' => '2026-01-09T00:00:00Z']), [
    $stateOf('2026-01-09T00:00:00.000000Z', '2026-01-20T00:00:00.000000Z', [[true, 60000]], [['2026-01-09T00:00:00Z', true]]),
], 200, 'a range after the last move reads only the device');
$measure($measured, 'state.before-the-moves', $relay30, 'state-history', $span($switch, ['to' => '2026-01-04T00:00:00Z']), [
    $stateOf('2026-01-01T00:00:00.000000Z', '2026-01-04T00:00:00.000000Z', [[false, 60000]], [['2026-01-02T00:00:00Z', false]]),
], 200, 'a range that ends before the first move reads only the oldest part');
$measure($measured, 'state.colour', $till02, 'state-history', $span('00000000-0000-4000-8000-0000000ab6f7'), [
    $stateOf('2026-01-01T00:00:00.000000Z', '2026-01-20T00:00:00.000000Z', [['#ff0000', 1000]], [['2026-01-02T00:00:00Z', '#ff0000']]),
], 200, 'a colour parameter, from a profile held as an object');
$measure($measured, 'state.number', $relay30, 'state-history', $span('00000000-0000-4000-8000-0000000ab6f8'), [], 422, 'a plain number has no states');
$measure($measured, 'state.unknown-parameter', $relay30, 'state-history', $span('00000000-0000-4000-8000-0000000ab6ff'), [], 422, 'a parameter no configuration names');
$measure($measured, 'state.runtime-422', $till02, 'state-history', $span($switch), [$runtimeSays(['message' => 'Too many transitions.'], 422)], 422, 'a runtime that refuses');
foreach (['max-points-high' => ['max_points' => 501], 'backwards' => ['to' => '2025-12-01T00:00:00Z']] as $case => $more) {
    $measure($measured, 'state.invalid.'.$case, $relay30, 'state-history', $span($switch, $more), [], 422, 'state history with '.$case);
}

// A counter's increase per calendar bucket, in the device's reporting time zone or one
// given: buckets that meet are summed, and partial only at the joined range's ends.
$bucket = static fn (string $time, float $increase, array $more = []): array => ['at' => $time, 'increase' => $increase, 'samples' => 3, 'resets' => 0, 'partial' => false, ...$more];
$increaseOf = static fn (string $from, array $points, array $more = []): array => $runtimeSays(['data' => ['from' => $from, 'to' => '2026-01-20T00:00:00.000000Z', 'bucket' => '1d',
    'timezone' => 'UTC', 'unit' => 'kWh', 'points' => $points, ...$more]]);
// The device's own answer first, then the earlier parts' oldest first, as PHP asks them.
$measure($measured, 'increase.moved', $relay30, 'increase', $span($counter, ['bucket' => '1d']), [
    $increaseOf('2026-01-08T00:00:00.000000Z', [$bucket('2026-01-08T00:00:00Z', 4.5), $bucket('2026-01-19T00:00:00Z', 1, ['resets' => 1])]),
    $increaseOf('2025-12-31T00:00:00.000000Z', [], ['unit' => null]),
    $increaseOf('2026-01-05T00:00:00.000000Z', [$bucket('2026-01-05T00:00:00Z', 2), $bucket('2026-01-08T00:00:00Z', 0.5)]),
], 200, "a moved device's increase over its moves, the buckets that meet summed; a part without readings has no unit");
$measure($measured, 'increase.moved.unit-from-earlier', $relay30, 'increase', $span($counter, ['bucket' => '1w']), [
    $increaseOf('2026-01-08T00:00:00.000000Z', [], ['unit' => null, 'bucket' => '1w']),
    $increaseOf('2026-01-01T00:00:00.000000Z', [$bucket('2025-12-29T00:00:00Z', 1.25)], ['bucket' => '1w']),
    $increaseOf('2026-01-05T00:00:00.000000Z', [$bucket('2026-01-05T00:00:00Z', 2)], ['bucket' => '1w', 'unit' => 'kWh']),
], 200, "the newest earlier part's unit when the device's own answer has none");
$measure($measured, 'increase.moved.unit-changed', $relay30, 'increase', $span($counter, ['bucket' => '1mo']), [
    $increaseOf('2026-01-08T00:00:00.000000Z', [$bucket('2026-01-01T00:00:00Z', 4.5)]),
    $increaseOf('2026-01-01T00:00:00.000000Z', []),
    $increaseOf('2026-01-05T00:00:00.000000Z', [$bucket('2026-01-01T00:00:00Z', 2)], ['unit' => 'Wh']),
], 422, "the counter's unit changed in the range");
$measure($measured, 'increase.timezone', $till02, 'increase', $span('00000000-0000-4000-8000-0000000ab6fb', ['bucket' => '1w', 'timezone' => 'Asia/Colombo']), [
    $increaseOf('2026-01-01T00:00:00.000000Z', [$bucket('2025-12-28T18:30:00Z', 3, ['partial' => true])], ['timezone' => 'Asia/Colombo', 'bucket' => '1w', 'unit' => null]),
], 200, 'an integer counter by the week, in a time zone given');
foreach (['15m', '1h', '1y'] as $width) {
    $measure($measured, 'increase.bucket-'.$width, $relay30, 'increase', $span($counter, ['bucket' => $width]), [
        $increaseOf('2026-01-01T00:00:00.000000Z', [$bucket('2026-01-19T23:45:00Z', 1)], ['bucket' => $width]),
    ], 200, 'buckets of '.$width);
}
$measure($measured, 'increase.not-a-counter', $relay30, 'increase', $span($switch, ['bucket' => '1d']), [], 422, 'a switch is no counter');
$measure($measured, 'increase.runtime-500', $till02, 'increase', $span($counter, ['bucket' => '1d']), [$runtimeSays(['message' => 'storage down'], 500)], 503, 'a runtime that fails');
foreach (['no-bucket' => ['bucket' => null], 'bad-bucket' => ['bucket' => '2d'], 'bad-timezone' => ['bucket' => '1d', 'timezone' => 'Mars/Olympus']] as $case => $more) {
    $measure($measured, 'increase.invalid.'.$case, $relay30, 'increase', array_filter($span($counter, $more), static fn (mixed $value): bool => $value !== null), [], 422, 'an increase with '.$case);
}

// Who may read them.
$measure($measuredGuest, 'history.guest', $relay30, 'history', $span($counter), [], 401, 'nobody signed in');
$measure($measuredNobody, 'history.no-permission', $relay30, 'history', $span($counter), [], 403, 'a member who may not view devices');
$measure($measuredNobody, 'increase.no-permission', $relay30, 'increase', $span($counter, ['bucket' => '1d']), [], 403, 'a member who may not view devices');
$measure($measured, 'history.not-here', '00000000-0000-4000-8000-0000000ab6ff', 'history', $span($counter), [], 404, 'a device that is not there');
$examples['measurements.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $measurementsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

DB::unprepared(<<<'SQL'
    delete from public.device_configurations where uuid in ('00000000-0000-4000-8000-0000000ab6fa', '00000000-0000-4000-8000-0000000ab6fc');
    SQL);
DB::table('personal_access_tokens')->where('id', 990019)->delete();
DB::statement("delete from public.integration_applications where uuid = '00000000-0000-4000-8000-0000000ab0ee'");
DB::statement('delete from public.telemetry_retention_settings where organization_id in (?, ?)', [$acme->getKey(), $harbour->getKey()]);
DB::statement('delete from public.device_profile_copies');
DB::statement("delete from public.device_links where uuid::text like '00000000-0000-4000-8000-0000000ab6e%'");
DB::statement("update public.devices set last_applied_configuration_uuid = null where uuid = '00000000-0000-4000-8000-0000000ab6d9'");
DB::statement("delete from public.device_configurations where uuid = '00000000-0000-4000-8000-0000000ab6f9'");
DB::statement("delete from public.devices where uuid::text like '00000000-0000-4000-8000-0000000ab6d%'");
