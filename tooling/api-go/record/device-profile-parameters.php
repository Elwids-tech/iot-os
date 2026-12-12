<?php

declare(strict_types=1);

/*
 * What a person changes of a device type's parameters (spec 041, Part 12l-3c): adding
 * one, editing it (a published parameter keeps its key, kind, data type and unit),
 * deleting one nothing refers to, and putting them in order. Run by
 * record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`profile-parameters.setup`). Each request
 * that names a draft revision reads it from the database first, so the same numbers
 * come round when the test replays the same requests. `profile-parameters.effects` is
 * what the requests left. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$profileParametersSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, definition_hash,
                published_at, created_by, updated_by, created_at, updated_at) values
            (982001, '00000000-0000-4000-8000-0000000bd001', acme, 'parameter-meter', 'Parameter meter', 'published', 1, 2, repeat('m', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982002, '00000000-0000-4000-8000-0000000bd002', acme, 'parameter-other', 'Parameter other', 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982004, '00000000-0000-4000-8000-0000000bd004', acme, 'parameter-archived', 'Parameter archived', 'archived', 1, 1, repeat('a', 64),
                '2026-02-01 10:00:00+00', asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982009, '00000000-0000-4000-8000-0000000bd009', beacon, 'parameter-beacon', 'Parameter beacon', 'draft', 0, 1, null,
                null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        -- Version 1 published power, and old_energy, whose parameter was deleted since.
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (982011, '00000000-0000-4000-8000-0000000bd011', 982001, 1, repeat('1', 64),
                '{"parameters": [{"uuid": "00000000-0000-4000-8000-0000000bd031", "key": "power", "kind": "measurement", "data_type": "number", "unit": "kW"},
                    {"uuid": "00000000-0000-4000-8000-0000000bd0f1", "key": "old_energy", "kind": "counter", "data_type": "number", "unit": "kWh"}]}',
                'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameter_groups (id, uuid, device_profile_id, code, label, sort_order, created_at, updated_at) values
            (982021, '00000000-0000-4000-8000-0000000bd021', 982001, 'main', 'Main', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982023, '00000000-0000-4000-8000-0000000bd023', 982002, 'elsewhere', 'Elsewhere', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameters (id, uuid, device_profile_id, parameter_group_id, key, label, kind, data_type, unit, validation_logic,
                counter_config, sort_order, created_at, updated_at) values
            (982031, '00000000-0000-4000-8000-0000000bd031', 982001, 982021, 'power', 'Power', 'measurement', 'number', 'kW', null, null, 0,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982032, '00000000-0000-4000-8000-0000000bd032', 982001, null, 'voltage', 'Voltage', 'measurement', 'number', 'V', null, null, 1,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982033, '00000000-0000-4000-8000-0000000bd033', 982001, null, 'total', 'Total', 'derived', 'number', null, null, null, 2,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982035, '00000000-0000-4000-8000-0000000bd035', 982001, null, 'mode', 'Mode', 'state', 'enum', null,
                '{"rule": {"in": [{"var": "value"}, ["auto", "manual"]]}}', null, 3, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982036, '00000000-0000-4000-8000-0000000bd036', 982001, null, 'pulses', 'Pulses', 'counter', 'integer', null, null, '{"monotonic": true}', 4,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982037, '00000000-0000-4000-8000-0000000bd037', 982001, null, 'pressure', 'Pressure', 'measurement', 'number', 'bar', null, null, 5,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982038, '00000000-0000-4000-8000-0000000bd038', 982001, null, 'flow', 'Flow', 'measurement', 'number', null, null, null, 6,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982039, '00000000-0000-4000-8000-0000000bd039', 982001, null, 'notice', 'Notice', 'event', 'string', null, null, null, 7,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982034, '00000000-0000-4000-8000-0000000bd034', 982002, null, 'elsewhere', 'Elsewhere', 'measurement', 'number', null, null, null, 0,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (982044, '00000000-0000-4000-8000-0000000bd044', 982004, null, 'shelved', 'Shelved', 'measurement', 'number', null, null, null, 0,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        -- Total is calculated from the voltage; an alarm watches the pressure; a binding maps the flow.
        insert into public.profile_calculations (id, uuid, device_profile_id, target_profile_parameter_id, engine, expression, trigger, failure_policy, created_at, updated_at) values
            (982041, '00000000-0000-4000-8000-0000000bd041', 982001, 982033, 'json_logic', '{"*": [{"var": "v"}, 2]}', 'on_input_change', 'mark_invalid',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_calculation_inputs (id, profile_calculation_id, profile_parameter_id, alias, created_at, updated_at) values
            (982042, 982041, 982032, 'v', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_alarm_templates (id, uuid, device_profile_id, code, name, type, severity, condition_config, created_at, updated_at) values
            (982051, '00000000-0000-4000-8000-0000000bd051', 982001, 'high-pressure', 'High pressure', 'threshold', 'warning', '{}',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.profile_alarm_template_parameters (id, profile_alarm_template_id, profile_parameter_id, role, created_at, updated_at) values
            (982052, 982051, 982037, 'input', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.transport_bindings (id, uuid, device_profile_id, adapter_key, name, status, compile_status, created_at, updated_at) values
            (982061, '00000000-0000-4000-8000-0000000bd061', 982001, 'modbus', 'Meter bus', 'draft', 'pending', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.binding_parameter_mappings (id, uuid, transport_binding_id, profile_parameter_id, direction, transport_locator, created_at, updated_at) values
            (982062, '00000000-0000-4000-8000-0000000bd062', 982061, 982038, 'ingress', '{"register": 1}', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end
    $$;
    SQL;
DB::unprepared($profileParametersSetup);
$examples['profile-parameters.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileParametersSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileParametersOrder = [];
$parameterWrite = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$profileParametersOrder, $expect): void {
    $expect($who->send("profile-parameters.{$name}", $method, $path, $body), $status, "profile-parameters.{$name}");
    $profileParametersOrder[] = "profile-parameters.{$name}";
};
$parametersOf = static fn (string $profile): string => '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bd'.$profile.'/parameters';
$meterParameters = $parametersOf('001');
$meterParameter = static fn (string $last): string => $meterParameters.'/00000000-0000-4000-8000-0000000bd'.$last;
$meterRevision = static fn (string $profile = '001'): int => (int) DB::table('device_profiles')->where('uuid', '00000000-0000-4000-8000-0000000bd'.$profile)->value('draft_revision');
$order = '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bd001/parameter-order';

// Vik is a member of Acme: he reads profiles and changes none of them.
$parametersVik = $browser();
$parametersVik->signIn('profile-parameters.login.viewer', $viewer->email);
$parameterWrite($parametersVik, 'viewer.store', 'POST', $meterParameters,
    ['key' => 'mine', 'label' => 'Mine', 'kind' => 'measurement', 'data_type' => 'number', 'draft_revision' => 2], 403);
$parameterWrite($parametersVik, 'viewer.update', 'PATCH', $meterParameter('032'), ['label' => 'Mine', 'draft_revision' => 2], 403);
$parameterWrite($parametersVik, 'viewer.destroy', 'DELETE', $meterParameter('039'), ['draft_revision' => 2], 403);
$parameterWrite($parametersVik, 'viewer.reorder', 'PUT', $order, ['parameter_uuids' => ['00000000-0000-4000-8000-0000000bd031'], 'draft_revision' => 2], 403);
// The request's own rules run before the permission check.
$parameterWrite($parametersVik, 'viewer.invalid', 'POST', $meterParameters, [], 422);

$parametersAsha = $browser();
$parametersAsha->signIn('profile-parameters.login', $admin->email);

// Adding a parameter.
$parameterWrite($parametersAsha, 'store.empty', 'POST', $meterParameters, [], 422);
$parameterWrite($parametersAsha, 'store.invalid', 'POST', $meterParameters, ['key' => '1bad', 'label' => str_repeat('l', 256), 'description' => 5,
    'kind' => 'nope', 'data_type' => 'blob', 'format' => [], 'unit' => 7, 'parameter_group_uuid' => 'nope', 'reports_state' => 'maybe',
    'accepts_command' => 'never', 'validation_logic' => 'no', 'display_config' => 'no', 'reporting_config' => 3, 'counter_config' => true,
    'ingress_conversion' => ['factor' => 2], 'sort_order' => 'first', 'draft_revision' => 0], 422);
$parameterWrite($parametersAsha, 'store.config', 'POST', $meterParameters, ['key' => 'configured', 'label' => 'Configured', 'kind' => 'measurement',
    'data_type' => 'number', 'draft_revision' => $meterRevision(),
    'display_config' => ['precision' => 20, 'step' => 0, 'min' => 5, 'max' => 1, 'widget' => 3, 'options' => 'all', 'aggregation' => 'increase',
        'visualization' => 'pie', 'states' => [['value' => 1, 'label' => '', 'tone' => 'loud', 'extra' => true]]],
    'reporting_config' => ['stale_after_seconds' => 0], 'counter_config' => ['monotonic' => 'yes', 'reset_behavior' => 'wrap', 'rollover_at' => -1]], 422);
$parameterWrite($parametersAsha, 'store.enum-bad', 'POST', $meterParameters, ['key' => 'choice', 'label' => 'Choice', 'kind' => 'state',
    'data_type' => 'enum', 'validation_logic' => ['rule' => ['in' => [['var' => 'value'], []]]], 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.enum-states', 'POST', $meterParameters, ['key' => 'choice', 'label' => 'Choice', 'kind' => 'state',
    'data_type' => 'enum', 'validation_logic' => ['rule' => ['in' => [['var' => 'value'], ['auto', 'manual']]]],
    'display_config' => ['states' => [['value' => 'auto', 'label' => 'Auto', 'tone' => 'good'], ['value' => 'off', 'label' => 'Off'],
        ['value' => 'auto', 'label' => 'Again']]], 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.integer-states', 'POST', $meterParameters, ['key' => 'stage', 'label' => 'Stage', 'kind' => 'state',
    'data_type' => 'integer', 'display_config' => ['options' => [0, 1], 'states' => [['value' => 0, 'label' => 'Auto'], ['value' => 2, 'label' => 'Two']]],
    'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.number-states', 'POST', $meterParameters, ['key' => 'level', 'label' => 'Level', 'kind' => 'measurement',
    'data_type' => 'number', 'display_config' => ['states' => [['value' => 1, 'label' => 'One']]], 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.stale', 'POST', $meterParameters, ['key' => 'late', 'label' => 'Late', 'kind' => 'event',
    'data_type' => 'string', 'draft_revision' => 9], 409);
$parameterWrite($parametersAsha, 'store.group-foreign', 'POST', $meterParameters, ['key' => 'grouped', 'label' => 'Grouped', 'kind' => 'event',
    'data_type' => 'string', 'parameter_group_uuid' => '00000000-0000-4000-8000-0000000bd023', 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.published-key', 'POST', $meterParameters, ['key' => 'old_energy', 'label' => 'Energy again', 'kind' => 'counter',
    'data_type' => 'number', 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.taken', 'POST', $meterParameters, ['key' => 'voltage', 'label' => 'Voltage again', 'kind' => 'measurement',
    'data_type' => 'number', 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.ingress-ineligible', 'POST', $meterParameters, ['key' => 'setpoint', 'label' => 'Setpoint', 'kind' => 'state',
    'data_type' => 'number', 'ingress_conversion' => ['source_unit' => 'W', 'multiplier' => 2, 'offset' => 0], 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store.ingress-zero', 'POST', $meterParameters, ['key' => 'scaled', 'label' => 'Scaled', 'kind' => 'measurement',
    'data_type' => 'number', 'ingress_conversion' => ['source_unit' => 'W', 'multiplier' => 0, 'offset' => 1.5], 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'store', 'POST', $meterParameters, ['key' => 'energy', 'label' => 'Energy', 'description' => 'Total delivered.',
    'kind' => 'counter', 'data_type' => 'number', 'format' => '0.00', 'unit' => 'kwh', 'parameter_group_uuid' => '00000000-0000-4000-8000-0000000bd021',
    'reports_state' => true, 'accepts_command' => false, 'display_config' => ['precision' => 2, 'aggregation' => 'increase', 'widget' => 'meter'],
    'reporting_config' => ['stale_after_seconds' => 900], 'counter_config' => ['monotonic' => true, 'reset_behavior' => 'diagnose'],
    'ingress_conversion' => ['source_unit' => 'Wh', 'multiplier' => 0.001, 'offset' => 0], 'sort_order' => 8, 'draft_revision' => $meterRevision()], 201);
$parameterWrite($parametersAsha, 'store.plain', 'POST', $meterParameters, ['key' => 'note', 'label' => 'Note', 'kind' => 'event',
    'data_type' => 'string', 'draft_revision' => $meterRevision()], 201);
$parameterWrite($parametersAsha, 'store.boolean-states', 'POST', $meterParameters, ['key' => 'pump_on', 'label' => 'Pump on', 'kind' => 'state',
    'data_type' => 'boolean', 'accepts_command' => true, 'display_config' => ['states' => [['value' => true, 'label' => 'On', 'tone' => 'good'],
        ['value' => false, 'label' => 'Off', 'tone' => null]], 'visualization' => 'control'], 'draft_revision' => $meterRevision()], 201);

// Editing one.
$parameterWrite($parametersAsha, 'update.unknown', 'PATCH', $meterParameter('0ee'), ['label' => 'Who', 'draft_revision' => $meterRevision()], 404);
$parameterWrite($parametersAsha, 'update.other', 'PATCH', $meterParameter('034'), ['label' => 'Mine', 'draft_revision' => $meterRevision()], 404);
$parameterWrite($parametersAsha, 'update.elsewhere', 'PATCH', '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bd009/parameters/00000000-0000-4000-8000-0000000bd034',
    ['label' => 'Mine', 'draft_revision' => 1], 404);
$parameterWrite($parametersAsha, 'update.no-revision', 'PATCH', $meterParameter('032'), ['label' => 'Line voltage'], 422);
$parameterWrite($parametersAsha, 'update.stale', 'PATCH', $meterParameter('032'), ['label' => 'Line voltage', 'draft_revision' => 1], 409);
$parameterWrite($parametersAsha, 'update.published', 'PATCH', $meterParameter('031'), ['key' => 'watts', 'kind' => 'state', 'data_type' => 'integer',
    'unit' => 'W', 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'update.published-spelling', 'PATCH', $meterParameter('031'), ['label' => 'Active power', 'unit' => 'kw',
    'draft_revision' => $meterRevision()], 200);
$parameterWrite($parametersAsha, 'update', 'PATCH', $meterParameter('032'), ['label' => 'Line voltage', 'unit' => 'v', 'description' => 'Phase to neutral.',
    'parameter_group_uuid' => '00000000-0000-4000-8000-0000000bd021', 'display_config' => ['precision' => 1], 'draft_revision' => $meterRevision()], 200);
$parameterWrite($parametersAsha, 'update.ungroup', 'PATCH', $meterParameter('032'), ['parameter_group_uuid' => null, 'draft_revision' => $meterRevision()], 200);
$parameterWrite($parametersAsha, 'update.same', 'PATCH', $meterParameter('035'), ['label' => 'Mode', 'draft_revision' => $meterRevision()], 200);
// Only what the request sends is checked against the parameter's settings.
$parameterWrite($parametersAsha, 'update.states-unchecked', 'PATCH', $meterParameter('035'), ['display_config' => ['states' => [['value' => 'off', 'label' => 'Off']]],
    'draft_revision' => $meterRevision()], 200);
$parameterWrite($parametersAsha, 'update.ingress-monotonic', 'PATCH', $meterParameter('036'), ['ingress_conversion' => ['source_unit' => null, 'multiplier' => -1, 'offset' => 0],
    'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'update.ingress', 'PATCH', $meterParameter('037'), ['ingress_conversion' => ['offset' => 0, 'multiplier' => 0.001, 'source_unit' => 'mbar'],
    'draft_revision' => $meterRevision()], 200);
$parameterWrite($parametersAsha, 'update.taken', 'PATCH', $meterParameter('039'), ['key' => 'flow', 'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'update.archived', 'PATCH', $parametersOf('004').'/00000000-0000-4000-8000-0000000bd044', ['label' => 'Unshelved',
    'draft_revision' => 1], 422);

// Deleting one.
$parameterWrite($parametersAsha, 'destroy.no-revision', 'DELETE', $meterParameter('039'), null, 422);
$parameterWrite($parametersAsha, 'destroy.calculation-input', 'DELETE', $meterParameter('032'), ['draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'destroy.alarm', 'DELETE', $meterParameter('037'), ['draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'destroy.binding', 'DELETE', $meterParameter('038'), ['draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'destroy.derived', 'DELETE', $meterParameter('033'), ['draft_revision' => $meterRevision()], 204);
$parameterWrite($parametersAsha, 'destroy', 'DELETE', $meterParameter('039'), ['draft_revision' => $meterRevision()], 204);
$parameterWrite($parametersAsha, 'destroy.again', 'DELETE', $meterParameter('039'), ['draft_revision' => $meterRevision()], 404);

// Putting them in order: every parameter, once.
$meterUuids = static fn (): array => DB::table('profile_parameters')->where('device_profile_id', 982001)->orderByDesc('key')->pluck('uuid')->all();
$parameterWrite($parametersAsha, 'reorder.absent', 'PUT', $order, ['draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'reorder.twice', 'PUT', $order, ['parameter_uuids' => ['00000000-0000-4000-8000-0000000bd031', '00000000-0000-4000-8000-0000000bd031'],
    'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'reorder.missing', 'PUT', $order, ['parameter_uuids' => ['00000000-0000-4000-8000-0000000bd031'],
    'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'reorder.foreign', 'PUT', $order, ['parameter_uuids' => [...array_slice($meterUuids(), 1), '00000000-0000-4000-8000-0000000bd034'],
    'draft_revision' => $meterRevision()], 422);
$parameterWrite($parametersAsha, 'reorder', 'PUT', $order, ['parameter_uuids' => $meterUuids(), 'draft_revision' => $meterRevision()], 204);
$parameterWrite($parametersAsha, 'show.after', 'GET', '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000bd001', null, 200);
$examples['profile-parameters.show.after']['moments'] = ['data.updated_at'];
// A parameter made has a UUID of its own.
foreach (['store', 'store.plain', 'store.boolean-states'] as $which) {
    $examples['profile-parameters.'.$which]['generated'] = ['data.uuid'];
}

$profileParametersEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('id', p.id, 'status', p.status, 'draft_revision', p.draft_revision, 'updated_by', p.updated_by,
            'touched', p.updated_at > '2026-02-03') order by p.id)
            from public.device_profiles p where p.id between 982000 and 982999),
        'parameters', (select json_agg(json_build_object('uuid', case when pp.uuid::text like '00000000-0000-4000-8000-0000000bd%' then pp.uuid::text else 'made' end,
            'profile', pp.device_profile_id, 'group', pp.parameter_group_id, 'key', pp.key, 'label', pp.label, 'description', pp.description,
            'kind', pp.kind, 'data_type', pp.data_type, 'format', pp.format, 'unit', pp.unit, 'reports_state', pp.reports_state,
            'accepts_command', pp.accepts_command, 'validation_logic', pp.validation_logic, 'display_config', pp.display_config,
            'reporting_config', pp.reporting_config, 'counter_config', pp.counter_config, 'ingress_conversion', pp.ingress_conversion,
            'sort_order', pp.sort_order, 'touched', pp.updated_at > '2026-02-03') order by pp.device_profile_id, pp.key)
            from public.profile_parameters pp where pp.device_profile_id between 982000 and 982999),
        'calculations', (select json_agg(json_build_object('id', c.id, 'target', c.target_profile_parameter_id) order by c.id)
            from public.profile_calculations c where c.device_profile_id between 982000 and 982999),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb) order by l.id)
            from public.activity_log l where l.event like 'device_profile.%')
    )::text as effects
    SQL;
$examples['profile-parameters.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileParametersEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($profileParametersEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['profile-parameters.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileParametersOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'device_profile.%';
    delete from public.binding_parameter_mappings where id between 982000 and 982999;
    delete from public.transport_bindings where id between 982000 and 982999;
    delete from public.profile_alarm_template_parameters where id between 982000 and 982999;
    delete from public.profile_alarm_templates where id between 982000 and 982999;
    delete from public.profile_calculation_inputs where id between 982000 and 982999;
    delete from public.profile_calculations where id between 982000 and 982999;
    delete from public.profile_parameters where device_profile_id between 982000 and 982999;
    delete from public.profile_parameter_groups where device_profile_id between 982000 and 982999;
    delete from public.device_profile_artifacts where id between 982000 and 982999;
    delete from public.device_profiles where id between 982000 and 982999;
    SQL);
