<?php

declare(strict_types=1);

/*
 * A device type's calculations, and checking, compiling and publishing its draft
 * (spec 041, Part 12l-3d): adding a calculated output, saving or removing a derived
 * parameter's calculation, the draft's diagnostics, the definition the next version
 * would hold, and publishing it. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`profile-calculations.setup`). Each request
 * that names a draft revision reads it from the database first. The profiles that are
 * compiled or published hold only fixture UUIDs, so their hashes come round again.
 * `profile-calculations.effects` is what the requests left. Everything is taken away
 * at the end.
 */

use Illuminate\Support\Facades\DB;

$profileCalculationsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, category, status, revision, draft_revision, definition_hash,
                published_at, created_by, updated_by, created_at, updated_at) values
            (983001, '00000000-0000-4000-8000-0000000bc001', acme, 'calc-meter', 'Calc meter', null, 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983002, '00000000-0000-4000-8000-0000000bc002', acme, 'calc-broken', 'Calc broken', null, 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983003, '00000000-0000-4000-8000-0000000bc003', acme, 'calc-versioned', 'Calc versioned / Température', 'climate', 'draft', 1, 3, repeat('1', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983004, '00000000-0000-4000-8000-0000000bc004', acme, 'calc-archived', 'Calc archived', null, 'archived', 1, 2, repeat('a', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983005, '00000000-0000-4000-8000-0000000bc005', acme, 'calc-empty', 'Calc empty', null, 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983006, '00000000-0000-4000-8000-0000000bc006', acme, 'calc-done', 'Calc done', null, 'published', 1, 1, repeat('d', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983007, '00000000-0000-4000-8000-0000000bc007', acme, 'calc-first', 'Calc first', null, 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983009, '00000000-0000-4000-8000-0000000bc009', beacon, 'calc-beacon', 'Calc beacon', null, 'draft', 0, 1, null,
                null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (983011, '00000000-0000-4000-8000-0000000bc011', 983003, 1, repeat('1', 64), '{"parameters": []}', 'active',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983016, '00000000-0000-4000-8000-0000000bc016', 983006, 1, repeat('d', 64), '{"parameters": []}', 'active',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameter_groups (id, uuid, device_profile_id, code, label, sort_order, created_at, updated_at) values
            (983021, '00000000-0000-4000-8000-0000000bc021', 983001, 'main', 'Main', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983022, '00000000-0000-4000-8000-0000000bc022', 983002, 'elsewhere', 'Elsewhere', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameters (id, uuid, device_profile_id, parameter_group_id, key, label, kind, data_type, format, unit,
                accepts_command, validation_logic, display_config, counter_config, ingress_conversion, sort_order, created_at, updated_at) values
            -- The meter: power and voltage measured, total and ratio calculated, spare not yet.
            (983031, '00000000-0000-4000-8000-0000000bc031', 983001, null, 'power', 'Power', 'measurement', 'number', null, 'kW',
                false, null, null, null, null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983032, '00000000-0000-4000-8000-0000000bc032', 983001, null, 'voltage', 'Voltage', 'measurement', 'number', null, 'V',
                false, null, null, null, null, 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983033, '00000000-0000-4000-8000-0000000bc033', 983001, null, 'total', 'Total', 'derived', 'number', null, null,
                false, null, null, null, null, 2, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983034, '00000000-0000-4000-8000-0000000bc034', 983001, null, 'ratio', 'Ratio', 'derived', 'number', null, null,
                false, null, null, null, null, 3, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983036, '00000000-0000-4000-8000-0000000bc036', 983001, null, 'spare', 'Spare', 'derived', 'number', null, null,
                false, null, null, null, null, 4, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            -- The broken draft: every check has something to say.
            (983051, '00000000-0000-4000-8000-0000000bc051', 983002, null, 'lonely', 'Lonely', 'derived', 'number', null, null,
                true, null, null, null, null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983053, '00000000-0000-4000-8000-0000000bc053', 983002, null, 'checked', 'Checked', 'measurement', 'number', null, null,
                false, '{"engine": "lua", "rule": {"+": [{"var": "value"}, 2]}, "message": " "}', '{"precision": 99, "min": 5, "max": 1}', null, null, 1,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983054, '00000000-0000-4000-8000-0000000bc054', 983002, null, 'setting', 'Setting', 'state', 'number', null, null,
                false, '{"engine": "json_logic", "rule": "no", "diagnostic_code": "x", "message": "No."}', null, null, '{"multiplier": 0, "offset": 0, "source_unit": null}', 2,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983056, '00000000-0000-4000-8000-0000000bc056', 983002, null, 'ping', 'Ping', 'derived', 'number', null, null,
                false, null, null, null, null, 3, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983057, '00000000-0000-4000-8000-0000000bc057', 983002, null, 'pong', 'Pong', 'derived', 'number', null, null,
                false, null, null, null, null, 4, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            -- The versioned draft, compiled and published: sort orders tie, aliases are numbers, values are floats.
            (983073, '00000000-0000-4000-8000-0000000bc073', 983003, null, 'temp', 'Température', 'measurement', 'number', '0.0', '°C',
                false, '{"engine": "json_logic", "rule": {">=": [{"var": "value"}, -40]}, "diagnostic_code": "too_cold", "message": "Too cold."}',
                '{"min": 0.0, "max": 10.5, "precision": 1}', null, null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983071, '00000000-0000-4000-8000-0000000bc071', 983003, null, 'energy', 'Energy', 'counter', 'number', null, 'kWh',
                false, null, null, '{"monotonic": true, "rollover_at": 65535}', '{"source_unit": "Wh", "multiplier": 0.001, "offset": 0}', 0,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983072, '00000000-0000-4000-8000-0000000bc072', 983003, null, 'humidity', 'Humidity', 'measurement', 'number', '0/1', '%',
                false, null, '{}', null, null, 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983074, '00000000-0000-4000-8000-0000000bc074', 983003, null, 'sum', 'Sum', 'derived', 'number', null, null,
                false, null, null, null, null, 3, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983075, '00000000-0000-4000-8000-0000000bc075', 983003, null, 'dew', 'Dew point', 'derived', 'number', null, '°C',
                false, null, null, null, null, 2, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983077, '00000000-0000-4000-8000-0000000bc077', 983007, null, 'level', 'Level', 'measurement', 'integer', null, null,
                false, null, null, null, null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983079, '00000000-0000-4000-8000-0000000bc079', 983004, null, 'shelved', 'Shelved', 'derived', 'number', null, null,
                false, null, null, null, null, 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_calculations (id, uuid, device_profile_id, target_profile_parameter_id, engine, expression, trigger, failure_policy, created_at, updated_at) values
            (983041, '00000000-0000-4000-8000-0000000bc041', 983001, 983033, 'json_logic', '{"*": [{"var": "v"}, 1.5]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983042, '00000000-0000-4000-8000-0000000bc042', 983001, 983034, 'json_logic', '{"/": [{"var": "t"}, 2]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            -- Ping and pong each need the other, and ping's expression is not one this application runs.
            (983043, '00000000-0000-4000-8000-0000000bc043', 983002, 983056, 'json_logic', '{"max": [{"var": "zz"}]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983044, '00000000-0000-4000-8000-0000000bc044', 983002, 983057, 'json_logic', '{"+": [{"var": "a"}]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983045, '00000000-0000-4000-8000-0000000bc045', 983003, 983074, 'json_logic', '{"+": [{"var": "10"}, {"var": "9"}]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983046, '00000000-0000-4000-8000-0000000bc046', 983003, 983075, 'json_logic', '{"-": [{"var": "t"}, {"/": [{"-": [100, {"var": "h"}]}, 5.0]}]}',
                'on_input_change', 'mark_invalid', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983048, '00000000-0000-4000-8000-0000000bc048', 983004, 983079, 'json_logic', '{"+": [1, 2]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_calculation_inputs (id, profile_calculation_id, profile_parameter_id, alias, created_at, updated_at) values
            (983061, 983041, 983032, 'v', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983062, 983042, 983033, 't', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983063, 983043, 983057, 'a', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983064, 983044, 983056, 'a', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983065, 983045, 983073, '10', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983066, 983045, 983072, '9', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983067, 983046, 983072, 'h', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (983068, 983046, 983073, 't', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end $$;
    SQL;

DB::unprepared($profileCalculationsSetup);
$examples['profile-calculations.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileCalculationsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileCalculationsOrder = [];
$calculationCall = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$profileCalculationsOrder, $expect): void {
    $expect($who->send("profile-calculations.{$name}", $method, $path, $body), $status, "profile-calculations.{$name}");
    $profileCalculationsOrder[] = "profile-calculations.{$name}";
};
$calcProfile = static fn (string $last, string $org = ''): string => '/api/v1/organizations/'.($org ?: $acme->uuid).'/device-profiles/00000000-0000-4000-8000-0000000bc'.$last;
$calcUuid = static fn (string $last): string => '00000000-0000-4000-8000-0000000bc'.$last;
$calcOf = static fn (string $parameter, string $profile = '001'): string => $calcProfile($profile).'/parameters/'.$calcUuid($parameter).'/calculation';
$calcRevision = static fn (string $profile = '001'): int => (int) DB::table('device_profiles')->where('uuid', '00000000-0000-4000-8000-0000000bc'.$profile)->value('draft_revision');
$calcBody = static fn (array $extra = []): array => ['engine' => 'json_logic', 'expression' => ['*' => [['var' => 'p'], 2]],
    'inputs' => [['parameter_uuid' => $calcUuid('031'), 'alias' => 'p']], ...$extra];

// Vik is a member of Acme: he reads profiles and changes none of them.
$calculationsVik = $browser();
$calculationsVik->signIn('profile-calculations.login.viewer', $viewer->email);
$calculationCall($calculationsVik, 'viewer.store', 'POST', $calcProfile('001').'/calculations',
    $calcBody(['output' => ['key' => 'mine', 'label' => 'Mine', 'data_type' => 'number'], 'draft_revision' => 1]), 403);
$calculationCall($calculationsVik, 'viewer.invalid', 'POST', $calcProfile('001').'/calculations', [], 422);
$calculationCall($calculationsVik, 'viewer.upsert', 'PUT', $calcOf('033'), $calcBody(['draft_revision' => 1]), 403);
$calculationCall($calculationsVik, 'viewer.destroy', 'DELETE', $calcOf('033'), ['draft_revision' => 1], 403);
$calculationCall($calculationsVik, 'viewer.validate', 'POST', $calcProfile('001').'/validate', [], 403);
$calculationCall($calculationsVik, 'viewer.compile', 'POST', $calcProfile('001').'/compile', [], 403);
$calculationCall($calculationsVik, 'viewer.publish', 'POST', $calcProfile('007').'/publish', ['draft_revision' => 1], 403);

$calculationsAsha = $browser();
$calculationsAsha->signIn('profile-calculations.login', $admin->email);

// Adding a calculated output.
$stores = $calcProfile('001').'/calculations';
$calculationCall($calculationsAsha, 'store.empty', 'POST', $stores, [], 422);
$calculationCall($calculationsAsha, 'store.invalid', 'POST', $stores, ['output' => ['key' => '1bad', 'label' => 5, 'data_type' => 'text', 'extra' => true],
    'engine' => 'lua', 'expression' => 'x', 'trigger' => 'hourly', 'failure_policy' => 'ignore', 'inputs' => [], 'draft_revision' => 0], 422);
$calculationCall($calculationsAsha, 'store.distinct', 'POST', $stores, ['engine' => 'json_logic', 'expression' => ['+' => [1, 2]],
    'inputs' => [['parameter_uuid' => $calcUuid('031'), 'alias' => 'a'], ['parameter_uuid' => $calcUuid('031'), 'alias' => 'a'], ['alias' => 'b']],
    'draft_revision' => $calcRevision()], 422);
$calculationCall($calculationsAsha, 'store.no-output', 'POST', $stores, $calcBody(['draft_revision' => $calcRevision()]), 422);
$calculationCall($calculationsAsha, 'store.stale', 'POST', $stores, $calcBody(['output' => ['key' => 'late', 'label' => 'Late', 'data_type' => 'number'],
    'draft_revision' => 9]), 409);
$calculationCall($calculationsAsha, 'store.group-foreign', 'POST', $stores, $calcBody(['output' => ['key' => 'grouped', 'label' => 'Grouped',
    'data_type' => 'number', 'parameter_group_uuid' => $calcUuid('022')], 'draft_revision' => $calcRevision()]), 404);
$calculationCall($calculationsAsha, 'store.input-foreign', 'POST', $stores, ['engine' => 'json_logic', 'expression' => ['*' => [['var' => 'x'], 2]],
    'inputs' => [['parameter_uuid' => $calcUuid('053'), 'alias' => 'x']], 'output' => ['key' => 'foreign', 'label' => 'Foreign', 'data_type' => 'number'],
    'draft_revision' => $calcRevision()], 422);
$calculationCall($calculationsAsha, 'store.taken', 'POST', $stores, $calcBody(['output' => ['key' => 'voltage', 'label' => 'Voltage again',
    'data_type' => 'number'], 'draft_revision' => $calcRevision()]), 422);
$calculationCall($calculationsAsha, 'store.bad-expression', 'POST', $stores, ['engine' => 'json_logic', 'expression' => ['max' => [['var' => 'p'], ['var' => 'q']]],
    'inputs' => [['parameter_uuid' => $calcUuid('031'), 'alias' => 'p']], 'output' => ['key' => 'peak', 'label' => 'Peak', 'data_type' => 'number'],
    'draft_revision' => $calcRevision()], 422);
$calculationCall($calculationsAsha, 'store', 'POST', $stores, $calcBody(['output' => ['key' => 'doubled', 'label' => 'Doubled', 'data_type' => 'number',
    'unit' => 'kw', 'parameter_group_uuid' => $calcUuid('021')], 'draft_revision' => $calcRevision()]), 200);
$calculationCall($calculationsAsha, 'store.integer', 'POST', $stores, ['engine' => 'json_logic', 'expression' => ['+' => [['var' => 'a'], ['var' => 'b']]],
    'inputs' => [['parameter_uuid' => $calcUuid('031'), 'alias' => 'a'], ['parameter_uuid' => $calcUuid('032'), 'alias' => 'b']],
    'trigger' => 'on_input_change', 'failure_policy' => 'mark_invalid', 'output' => ['key' => 'count', 'label' => 'Count', 'data_type' => 'integer'],
    'draft_revision' => $calcRevision()], 200);

// Saving a derived parameter's calculation.
$calculationCall($calculationsAsha, 'upsert.not-derived', 'PUT', $calcOf('032'), $calcBody(['draft_revision' => $calcRevision()]), 422);
$calculationCall($calculationsAsha, 'upsert.unknown', 'PUT', $calcOf('0ee'), $calcBody(['draft_revision' => $calcRevision()]), 404);
$calculationCall($calculationsAsha, 'upsert.other', 'PUT', $calcProfile('001').'/parameters/'.$calcUuid('056').'/calculation',
    $calcBody(['draft_revision' => $calcRevision()]), 404);
$calculationCall($calculationsAsha, 'upsert.elsewhere', 'PUT', $calcProfile('009').'/parameters/'.$calcUuid('033').'/calculation',
    $calcBody(['draft_revision' => 1]), 404);
$calculationCall($calculationsAsha, 'upsert.no-revision', 'PUT', $calcOf('033'), $calcBody(), 422);
$calculationCall($calculationsAsha, 'upsert.stale', 'PUT', $calcOf('033'), $calcBody(['draft_revision' => 1]), 409);
$calculationCall($calculationsAsha, 'upsert.output', 'PUT', $calcOf('033'), $calcBody(['output' => ['key' => 'extra', 'label' => 'Extra', 'data_type' => 'number'],
    'draft_revision' => $calcRevision()]), 422);
$calculationCall($calculationsAsha, 'upsert.self', 'PUT', $calcOf('033'), ['engine' => 'json_logic', 'expression' => ['*' => [['var' => 's'], 2]],
    'inputs' => [['parameter_uuid' => $calcUuid('033'), 'alias' => 's']], 'draft_revision' => $calcRevision()], 422);
$calculationCall($calculationsAsha, 'upsert.cycle', 'PUT', $calcOf('033'), ['engine' => 'json_logic', 'expression' => ['*' => [['var' => 'r'], 2]],
    'inputs' => [['parameter_uuid' => $calcUuid('034'), 'alias' => 'r']], 'draft_revision' => $calcRevision()], 422);
$calculationCall($calculationsAsha, 'upsert.same', 'PUT', $calcOf('033'), ['engine' => 'json_logic', 'expression' => ['*' => [['var' => 'v'], 1.5]],
    'inputs' => [['parameter_uuid' => $calcUuid('032'), 'alias' => 'v']], 'draft_revision' => $calcRevision()], 200);
// One input: the relation reads inputs in no order, so a calculation saved again with
// several would list them as the rows happen to lie (store.integer lists two made at once).
$calculationCall($calculationsAsha, 'upsert', 'PUT', $calcOf('033'), ['engine' => 'json_logic', 'expression' => ['+' => [['var' => 'p'], 0.5]],
    'inputs' => [['parameter_uuid' => $calcUuid('031'), 'alias' => 'p']], 'failure_policy' => null, 'draft_revision' => $calcRevision()], 200);
$calculationCall($calculationsAsha, 'upsert.new', 'PUT', $calcOf('036'), $calcBody(['draft_revision' => $calcRevision()]), 200);
$calculationCall($calculationsAsha, 'upsert.archived', 'PUT', $calcOf('079', '004'), $calcBody(['draft_revision' => 2]), 422);

// Removing one.
$calculationCall($calculationsAsha, 'destroy.no-revision', 'DELETE', $calcOf('034'), null, 422);
$calculationCall($calculationsAsha, 'destroy.stale', 'DELETE', $calcOf('034'), ['draft_revision' => 1], 409);
$calculationCall($calculationsAsha, 'destroy', 'DELETE', $calcOf('034'), ['draft_revision' => $calcRevision()], 204);
$calculationCall($calculationsAsha, 'destroy.none', 'DELETE', $calcOf('032'), ['draft_revision' => $calcRevision()], 204);

// Checking a draft.
$calculationCall($calculationsAsha, 'validate.meter', 'POST', $calcProfile('001').'/validate', [], 200);
$calculationCall($calculationsAsha, 'validate.broken', 'POST', $calcProfile('002').'/validate', ['draft_revision' => 1], 200);
$calculationCall($calculationsAsha, 'validate.empty', 'POST', $calcProfile('005').'/validate', null, 200);
$calculationCall($calculationsAsha, 'validate.stale', 'POST', $calcProfile('003').'/validate', ['draft_revision' => 9], 409);
$calculationCall($calculationsAsha, 'validate.invalid', 'POST', $calcProfile('003').'/validate', ['draft_revision' => 'x'], 422);
$calculationCall($calculationsAsha, 'validate.elsewhere', 'POST', $calcProfile('009').'/validate', [], 404);

// What the next version would hold.
$calculationCall($calculationsAsha, 'compile.broken', 'POST', $calcProfile('002').'/compile', [], 422);
$calculationCall($calculationsAsha, 'compile.empty', 'POST', $calcProfile('005').'/compile', [], 422);
$calculationCall($calculationsAsha, 'compile', 'POST', $calcProfile('003').'/compile', ['draft_revision' => 3], 200);
$calculationCall($calculationsAsha, 'compile.published', 'POST', $calcProfile('006').'/compile', [], 422);
$calculationCall($calculationsAsha, 'compile.stale', 'POST', $calcProfile('003').'/compile', ['draft_revision' => 2], 409);

// Publishing it.
$calculationCall($calculationsAsha, 'publish.no-revision', 'POST', $calcProfile('003').'/publish', [], 422);
$calculationCall($calculationsAsha, 'publish.stale', 'POST', $calcProfile('003').'/publish', ['draft_revision' => 2], 409);
$calculationCall($calculationsAsha, 'publish.archived', 'POST', $calcProfile('004').'/publish', ['draft_revision' => 2], 422);
$calculationCall($calculationsAsha, 'publish.unchanged', 'POST', $calcProfile('006').'/publish', ['draft_revision' => 1], 422);
$calculationCall($calculationsAsha, 'publish.broken', 'POST', $calcProfile('002').'/publish', ['draft_revision' => 1], 422);
$calculationCall($calculationsAsha, 'publish', 'POST', $calcProfile('003').'/publish', ['draft_revision' => 3], 201);
$calculationCall($calculationsAsha, 'publish.again', 'POST', $calcProfile('003').'/publish', ['draft_revision' => 3], 422);
$calculationCall($calculationsAsha, 'publish.first', 'POST', $calcProfile('007').'/publish', ['draft_revision' => 1], 201);
$calculationCall($calculationsAsha, 'artifacts.after', 'GET', $calcProfile('003').'/artifacts', null, 200);

// A calculated output and a calculation made have UUIDs of their own; a version, its time.
foreach (['store', 'store.integer'] as $which) {
    $examples['profile-calculations.'.$which]['generated'] = ['data.uuid', 'data.calculation.uuid'];
}
$examples['profile-calculations.upsert.new']['generated'] = ['data.calculation.uuid'];
foreach (['publish', 'publish.first'] as $which) {
    $examples['profile-calculations.'.$which]['generated'] = ['data.uuid'];
    $examples['profile-calculations.'.$which]['moments'] = ['data.compiled_at'];
}
$examples['profile-calculations.artifacts.after']['generated'] = ['data.0.uuid'];
$examples['profile-calculations.artifacts.after']['moments'] = ['data.0.compiled_at'];

$profileCalculationsEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('id', p.id, 'status', p.status, 'revision', p.revision, 'draft_revision', p.draft_revision,
            'definition_hash', p.definition_hash, 'published', p.published_at > '2026-02-03', 'updated_by', p.updated_by,
            'touched', p.updated_at > '2026-02-03') order by p.id)
            from public.device_profiles p where p.id between 983000 and 983999),
        'parameters', (select json_agg(json_build_object('uuid', case when pp.uuid::text like '00000000-0000-4000-8000-0000000bc%' then pp.uuid::text else 'made' end,
            'profile', pp.device_profile_id, 'group', pp.parameter_group_id, 'key', pp.key, 'label', pp.label, 'kind', pp.kind, 'data_type', pp.data_type,
            'unit', pp.unit, 'reports_state', pp.reports_state, 'accepts_command', pp.accepts_command, 'sort_order', pp.sort_order,
            'touched', pp.updated_at > '2026-02-03') order by pp.device_profile_id, pp.key)
            from public.profile_parameters pp where pp.device_profile_id between 983000 and 983999),
        'calculations', (select json_agg(json_build_object('uuid', case when c.uuid::text like '00000000-0000-4000-8000-0000000bc%' then c.uuid::text else 'made' end,
            'profile', c.device_profile_id, 'target', t.key, 'engine', c.engine, 'expression', c.expression, 'trigger', c.trigger,
            'failure_policy', c.failure_policy, 'touched', c.updated_at > '2026-02-03',
            'inputs', (select json_agg(json_build_object('parameter', ip.key, 'alias', i.alias) order by i.id)
                from public.profile_calculation_inputs i join public.profile_parameters ip on ip.id = i.profile_parameter_id
                where i.profile_calculation_id = c.id)) order by c.device_profile_id, t.key)
            from public.profile_calculations c join public.profile_parameters t on t.id = c.target_profile_parameter_id
            where c.device_profile_id between 983000 and 983999),
        'artifacts', (select json_agg(json_build_object('uuid', case when a.uuid::text like '00000000-0000-4000-8000-0000000bc%' then a.uuid::text else 'made' end,
            'profile', a.device_profile_id, 'revision', a.revision, 'definition_hash', a.definition_hash, 'definition', a.definition,
            'status', a.status, 'compiled_by', a.compiled_by, 'touched', a.updated_at > '2026-02-03') order by a.device_profile_id, a.revision)
            from public.device_profile_artifacts a where a.device_profile_id between 983000 and 983999),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb) order by l.id)
            from public.activity_log l where l.event like 'device_profile.%')
    )::text as effects
    SQL;
$examples['profile-calculations.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileCalculationsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($profileCalculationsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['profile-calculations.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileCalculationsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'device_profile.%';
    delete from public.profile_calculation_inputs where profile_calculation_id in (select id from public.profile_calculations where device_profile_id between 983000 and 983999);
    delete from public.profile_calculations where device_profile_id between 983000 and 983999;
    delete from public.profile_parameters where device_profile_id between 983000 and 983999;
    delete from public.profile_parameter_groups where device_profile_id between 983000 and 983999;
    delete from public.device_profile_artifacts where device_profile_id between 983000 and 983999;
    delete from public.device_profiles where id between 983000 and 983999;
    SQL);
