<?php

declare(strict_types=1);

/*
 * Trying a device type's settings on samples (spec 041, Part 12l-3f): a sample checked
 * against a parameter's type and rule, converted as it arrives, and a calculation
 * worked out over samples. Nothing is saved. Run by record-examples.php, in its scope.
 */

use Illuminate\Support\Facades\DB;

$profilePreviewSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, definition_hash,
                published_at, created_by, updated_by, created_at, updated_at) values
            (985001, '00000000-0000-4000-8000-0000000ba001', acme, 'preview-meter', 'Preview meter', 'draft', 0, 4, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (985002, '00000000-0000-4000-8000-0000000ba002', acme, 'preview-other', 'Preview other', 'draft', 0, 1, null,
                null, asha, asha, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (985009, '00000000-0000-4000-8000-0000000ba009', beacon, 'preview-beacon', 'Preview beacon', 'draft', 0, 1, null,
                null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, kind, data_type, sort_order, created_at, updated_at) values
            (985031, '00000000-0000-4000-8000-0000000ba031', 985001, 'power', 'Power', 'measurement', 'number', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (985032, '00000000-0000-4000-8000-0000000ba032', 985001, 'count', 'Count', 'counter', 'integer', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (985033, '00000000-0000-4000-8000-0000000ba033', 985001, 'mode', 'Mode', 'state', 'string', 2, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (985034, '00000000-0000-4000-8000-0000000ba034', 985002, 'elsewhere', 'Elsewhere', 'measurement', 'number', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end $$;
    SQL;

DB::unprepared($profilePreviewSetup);
$examples['profile-preview.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profilePreviewSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profilePreviewOrder = [];
$previewCall = static function (object $who, string $name, string $path, ?array $body, int $status) use (&$profilePreviewOrder, $expect): void {
    $expect($who->send("profile-preview.{$name}", 'POST', $path, $body), $status, "profile-preview.{$name}");
    $profilePreviewOrder[] = "profile-preview.{$name}";
};
$previewOf = static fn (string $profile = '001'): string => '/api/v1/organizations/'.$acme->uuid.'/device-profiles/00000000-0000-4000-8000-0000000ba'.$profile.'/preview';
$previewUuid = static fn (string $last): string => '00000000-0000-4000-8000-0000000ba'.$last;
$preview = $previewOf();
$check = static fn (array $parameter, mixed $value, array $extra = []): array => ['kind' => 'validation', 'draft_revision' => 4,
    'parameter' => $parameter, 'value' => $value, ...$extra];
$convert = static fn (array $parameter, mixed $value): array => ['kind' => 'conversion', 'draft_revision' => 4, 'parameter' => $parameter, 'value' => $value];
$calculate = static fn (array $expression, array $inputs, array $samples, array $extra = []): array => ['kind' => 'calculation', 'draft_revision' => 4,
    'expression' => $expression, 'inputs' => $inputs, 'samples' => $samples, ...$extra];
$input = static fn (string $parameter, string $alias): array => ['parameter_uuid' => $previewUuid($parameter), 'alias' => $alias];
$rule = static fn (array $rule): array => ['engine' => 'json_logic', 'rule' => $rule, 'diagnostic_code' => 'out_of_range', 'message' => 'Out of range.'];

// Vik is a member of Acme: he cannot check profiles. The permission comes first.
$previewVik = $browser();
$previewVik->signIn('profile-preview.login.viewer', $viewer->email);
$previewCall($previewVik, 'viewer', $preview, [], 403);

$previewAsha = $browser();
$previewAsha->signIn('profile-preview.login', $admin->email);

$previewCall($previewAsha, 'empty', $preview, [], 422);
$previewCall($previewAsha, 'invalid', $preview, ['kind' => 'guess', 'draft_revision' => 0, 'parameter' => ['data_type' => 'blob', 'kind' => 'state',
    'reports_state' => 'maybe', 'ingress_conversion' => ['factor' => 2], 'format' => 5, 'validation_logic' => 'no'], 'output_data_type' => 'enum',
    'expression' => 'x', 'inputs' => [['alias' => 7]], 'samples' => 'none'], 422);
$previewCall($previewAsha, 'validation.required', $preview, ['kind' => 'validation', 'draft_revision' => 4], 422);
$previewCall($previewAsha, 'calculation.required', $preview, ['kind' => 'calculation', 'draft_revision' => 4], 422);
$previewCall($previewAsha, 'calculation.distinct', $preview, $calculate(['+' => [1, 2]], [$input('031', 'a'), $input('031', 'a')], []), 422);
$previewCall($previewAsha, 'stale', $preview, $check(['data_type' => 'number'], 1, ['draft_revision' => 3]), 409);
$previewCall($previewAsha, 'elsewhere', $previewOf('009'), $check(['data_type' => 'number'], 1, ['draft_revision' => 1]), 404);

// A sample checked against a parameter.
$previewCall($previewAsha, 'validation', $preview, $check(['data_type' => 'number', 'validation_logic' => $rule(['<=' => [['var' => 'value'], 100]])], 42.5), 200);
$previewCall($previewAsha, 'validation.null-value', $preview, $check(['data_type' => 'string'], null), 200);
$previewCall($previewAsha, 'validation.rule-fails', $preview, $check(['data_type' => 'integer', 'validation_logic' => $rule(['<=' => [['var' => 'value'], 100]])], 120), 200);
$previewCall($previewAsha, 'validation.previous', $preview, $check(['data_type' => 'integer',
    'validation_logic' => $rule(['>=' => [['var' => 'value'], ['var' => 'previous_value']]])], 5, ['previous_value' => 9]), 200);
$previewCall($previewAsha, 'validation.type', $preview, $check(['data_type' => 'integer', 'validation_logic' => $rule(['<=' => [['var' => 'value'], 100]])], 1.5), 200);
$previewCall($previewAsha, 'validation.whole-float', $preview, $check(['data_type' => 'integer'], 3.0), 200);
$previewCall($previewAsha, 'validation.colour', $preview, $check(['data_type' => 'string', 'format' => 'hex_color'], '#33FF6'), 200);
$previewCall($previewAsha, 'validation.colour-ok', $preview, $check(['data_type' => 'string', 'format' => 'hex_color'], '#33FF66'), 200);
$previewCall($previewAsha, 'validation.bytes', $preview, $check(['data_type' => 'bytes'], 'aGVsbG8='), 200);
$previewCall($previewAsha, 'validation.bytes-bad', $preview, $check(['data_type' => 'bytes'], 'not base64!'), 200);
$previewCall($previewAsha, 'validation.timestamp', $preview, $check(['data_type' => 'timestamp'], '2026-02-01T10:00:00Z'), 200);
$previewCall($previewAsha, 'validation.timestamp-bad', $preview, $check(['data_type' => 'timestamp'], '2026-02-01 10:00'), 200);
$previewCall($previewAsha, 'validation.evaluation', $preview, $check(['data_type' => 'string', 'validation_logic' => $rule(['>' => [['+' => [['var' => 'value'], 1]], 0]])], 'x'), 200);
$previewCall($previewAsha, 'validation.definition', $preview, $check(['data_type' => 'number', 'validation_logic' => ['engine' => 'lua', 'rule' => 'x']], 1), 200);

// A sample converted as it arrives.
$previewCall($previewAsha, 'conversion', $preview, $convert(['data_type' => 'number', 'kind' => 'measurement',
    'ingress_conversion' => ['source_unit' => 'W', 'multiplier' => 0.001, 'offset' => 0]], 1500), 200);
$previewCall($previewAsha, 'conversion.whole', $preview, $convert(['data_type' => 'integer', 'kind' => 'counter',
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => 10, 'offset' => 2]], 4), 200);
$previewCall($previewAsha, 'conversion.whole-float', $preview, $convert(['data_type' => 'integer', 'kind' => 'counter',
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => 0.5, 'offset' => 0]], 4), 200);
$previewCall($previewAsha, 'conversion.none', $preview, $convert(['data_type' => 'number', 'kind' => 'measurement', 'ingress_conversion' => null], 7), 200);
$previewCall($previewAsha, 'conversion.rounding', $preview, $convert(['data_type' => 'integer', 'kind' => 'counter',
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => 0.5, 'offset' => 0]], 3), 422);
$previewCall($previewAsha, 'conversion.text', $preview, $convert(['data_type' => 'number', 'kind' => 'measurement'], 'ten'), 422);
$previewCall($previewAsha, 'conversion.ineligible', $preview, $convert(['data_type' => 'number', 'kind' => 'measurement', 'accepts_command' => true,
    'ingress_conversion' => ['source_unit' => 'W', 'multiplier' => 2, 'offset' => 0]], 1), 422);
// Only the keys the rules name reach the conversion: `counter` is dropped, so nothing
// says the counter is monotonic; counter_config does.
$previewCall($previewAsha, 'conversion.unnamed-key', $preview, $convert(['data_type' => 'number', 'kind' => 'counter', 'counter' => ['monotonic' => true],
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => -1, 'offset' => 0]], 1), 200);
$previewCall($previewAsha, 'conversion.monotonic', $preview, $convert(['data_type' => 'number', 'kind' => 'counter', 'counter_config' => ['monotonic' => true],
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => -1, 'offset' => 0]], 1), 422);
$previewCall($previewAsha, 'conversion.out-of-type', $preview, $convert(['data_type' => 'number', 'kind' => 'measurement', 'validation_logic' => $rule(['<' => [['var' => 'value'], 1]]),
    'ingress_conversion' => ['source_unit' => null, 'multiplier' => 3, 'offset' => 1]], 2), 200);

// A calculation worked out over samples.
$previewCall($previewAsha, 'calculation', $preview, $calculate(['+' => [['var' => 'p'], ['*' => [['var' => 'c'], 2]]]],
    [$input('031', 'p'), $input('032', 'c')], ['p' => 1.25, 'c' => 3], ['output_data_type' => 'number']), 200);
$previewCall($previewAsha, 'calculation.whole', $preview, $calculate(['/' => [['var' => 'c'], 3]], [$input('032', 'c')], ['c' => 9], ['output_data_type' => 'integer']), 200);
$previewCall($previewAsha, 'calculation.output', $preview, $calculate(['/' => [['var' => 'c'], 2]], [$input('032', 'c')], ['c' => 3], ['output_data_type' => 'integer']), 200);
$previewCall($previewAsha, 'calculation.division', $preview, $calculate(['/' => [['var' => 'p'], ['var' => 'c']]], [$input('031', 'p'), $input('032', 'c')], ['p' => 1, 'c' => 0]), 200);
$previewCall($previewAsha, 'calculation.overflow', $preview, $calculate(['*' => [['var' => 'c'], ['var' => 'd']]], [$input('032', 'c'), $input('031', 'd')],
    ['c' => 9000000000000000000, 'd' => 4]), 200);
$previewCall($previewAsha, 'calculation.missing', $preview, $calculate(['+' => [['var' => 'p'], 1]], [$input('031', 'p')], ['q' => 1]), 200);
$previewCall($previewAsha, 'calculation.sample-type', $preview, $calculate(['+' => [['var' => 'c'], 1]], [$input('032', 'c')], ['c' => 1.5]), 200);
$previewCall($previewAsha, 'calculation.foreign', $preview, $calculate(['+' => [['var' => 'e'], 1]], [$input('034', 'e')], ['e' => 1]), 200);
$previewCall($previewAsha, 'calculation.upper', $preview, $calculate(['+' => [['var' => 'p'], 1]],
    [['parameter_uuid' => '00000000-0000-4000-8000-0000000BA031', 'alias' => 'p']], ['p' => 1]), 200);
$previewCall($previewAsha, 'calculation.unknown-variable', $preview, $calculate(['+' => [['var' => 'z'], 1]], [$input('031', 'p')], ['p' => 1]), 200);
$previewCall($previewAsha, 'calculation.numbered', $preview, $calculate(['-' => [['var' => '1'], ['var' => '0']]], [$input('031', '0'), $input('032', '1')], [2.5, 7]), 200);
$previewCall($previewAsha, 'calculation.text', $preview, $calculate(['in' => [['var' => 'm'], ['auto', 'manual']]], [$input('033', 'm')], ['m' => 'auto'],
    ['output_data_type' => 'boolean']), 200);

$examples['profile-preview.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profilePreviewOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.profile_parameters where device_profile_id between 985000 and 985999;
    delete from public.device_profiles where id between 985000 and 985999;
    SQL);
