<?php

declare(strict_types=1);

/*
 * Building a point map (spec 041, Part 13j): equipment like one mapped, readings
 * suggested from the server's points, a map's command points and a device type made
 * from its readings, with the adapter manager faked. Run by
 * record-examples.php after adapter-reads.php, in its scope: its fixtures
 * (`adapter-reads.setup`) are put back first, with a paused copy of "Annex BMS"
 * (`point-maps.setup`), and taken away again at the end.
 */

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;

$app = $boot();
DB::unprepared($adapterReadsSetup);
// A paused copy of "Annex BMS"; "Floor 3 BMS" and "Annex BMS" share the cases
// between them, sixty a minute each.
$pointMapsSetup = <<<'SQL'
    create temporary table point_maps_copy as select * from public.adapter_connections where id = 970032;
    update point_maps_copy set id = 970039, uuid = '00000000-0000-4000-8000-0000000ad069', name = 'Paused BMS', state = 'paused';
    insert into public.adapter_connections select * from point_maps_copy;
    drop table point_maps_copy;
    SQL;
DB::unprepared($pointMapsSetup);
$examples['point-maps.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pointMapsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');

$pointMapsOrder = [];
$pointMapsPrefix = '/api/v1/organizations/'.$acme->uuid.'/adapter-connections';
$pointMapsFloor = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad060';
$pointMapsAnnex = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad061';
$pointMapsPaused = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad069';
$pointMapsHarbour = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad062';
$pointMapsAnswers = static fn (array $body, int $status = 200): array => ['status' => $status, 'body' => json_encode($body, JSON_UNESCAPED_SLASHES)];
$pointMapsStep = static function (string $name, object $who, string $method, string $path, ?array $body, int $status, ?array $manager = null) use (&$pointMapsOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('point-maps.'.$name, $method, $path, $body), $status, 'point-maps.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $pointMapsOrder[] = 'point-maps.'.$name;
};

foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$pointMapsAsha = $browser();
$pointMapsAsha->signIn('point-maps.login.admin', $admin->email);
$pointMapsVik = $browser();
$pointMapsVik->signIn('point-maps.login.viewer', $viewer->email);

/* Equipment like one mapped. */

$pointMapsEquipment = ['node' => 'nsu=urn:example:bms;s=L03-VAV-1', 'path' => [
    ['namespace_uri' => 'urn:example:bms', 'name' => 'L03', 'display_name' => 'Level 3'],
    ['namespace_uri' => 'urn:example:vav', 'name' => 'L03-VAV-1'],
]];
$pointMapsLike = ['matches' => [['source_id' => 'L03-VAV-2', 'display_name' => 'VAV 2', 'address' => ['node_id' => 's=L03-VAV-2', 'namespace_uri' => 'urn:example:bms',
    'path' => [['namespace_uri' => 'urn:example:bms', 'name' => 'L03'], ['namespace_uri' => 'urn:example:vav', 'name' => 'L03-VAV-2']]], 'missing' => ['damper']]], 'truncated' => false];
$pointMapsStep('similar', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'names',
    'points' => [['key' => 'flow', 'name' => 'Flow', 'pattern' => null], ['key' => 'damper', 'name' => 'Damper', 'extra' => 'kept']],
], 200, [$pointMapsAnswers($pointMapsLike)]);
$pointMapsStep('similar.pattern', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => ['path' => [['namespace_uri' => 'urn:example:bms', 'name' => 'AHU-1']]], 'by' => 'pattern', 'root' => 'nsu=urn:example:bms;s=Plant',
    'points' => [['key' => 'supply_temp', 'pattern' => '{equipment}.SAT']],
], 200, [$pointMapsAnswers(['matches' => [], 'truncated' => true])]);
$pointMapsStep('similar.invalid', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => ['path' => []], 'by' => 'pattern', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 422);
$pointMapsStep('similar.names-missing', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'type', 'points' => [['key' => 'flow']], 'root' => str_repeat('r', 4201),
], 422);
$pointMapsStep('similar.bad-address', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => [...$pointMapsEquipment, 'node' => 'L03-VAV-1'], 'by' => 'type', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 422);
$pointMapsStep('similar.reason', $pointMapsAsha, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'type', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 422, [$pointMapsAnswers(['reason' => 'unreachable', 'message' => 'Nothing answered.', 'fix' => 'Check the address.'])]);
$pointMapsStep('similar.paused', $pointMapsAsha, 'POST', $pointMapsPaused.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'type', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 409);
$pointMapsStep('similar.elsewhere', $pointMapsAsha, 'POST', $pointMapsHarbour.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'type', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 404);
$pointMapsStep('viewer.similar', $pointMapsVik, 'POST', $pointMapsFloor.'/nodes/similar', [
    'equipment' => $pointMapsEquipment, 'by' => 'type', 'points' => [['key' => 'flow', 'name' => 'Flow']],
], 403);

/* Readings suggested from ticked points: a vendor tag, a name given twice, a state the
   server names, a point that cannot be stored, one read as nothing. */

$pointMapsStep('suggest', $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.ZN-T', 'name' => 'ZN-T', 'display_name' => null],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Flow', 'name' => 'Air Flow', 'display_name' => 'supply_air flow'],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Flow2', 'name' => 'airFlow'],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Mode', 'name' => '2nd mode'],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Raw', 'name' => 'Raw'],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Lost', 'name' => 'Lost'],
    ['node' => 'nsu=urn:example:bms;s=L03-VAV-1.Note', 'name' => '%%%'],
]], 200, [$pointMapsAnswers(['points' => [
    ['node_id' => 's=L03-VAV-1.ZN-T', 'namespace_uri' => 'urn:example:bms', 'value' => 21.5, 'data_type' => 'number', 'unit' => '°C', 'range' => [0, 50], 'writable' => false, 'storable' => true],
    ['node_id' => 's=L03-VAV-1.Flow', 'namespace_uri' => 'urn:example:bms', 'value' => 12, 'data_type' => 'number', 'unit' => 'L/s', 'range' => [10, 5], 'writable' => true, 'storable' => true],
    ['node_id' => 's=L03-VAV-1.Flow2', 'namespace_uri' => 'urn:example:bms', 'value' => 1.5, 'data_type' => 'Double', 'unit' => 'L/s', 'range' => [0, 100.5], 'writable' => true, 'storable' => true],
    ['node_id' => 's=L03-VAV-1.Mode', 'namespace_uri' => 'urn:example:bms', 'value' => 1, 'data_type' => 'state', 'states' => ['Auto', null, 'Manual'], 'writable' => true, 'storable' => true],
    ['node_id' => 's=L03-VAV-1.Raw', 'namespace_uri' => 'urn:example:bms', 'value' => 'AAEC', 'data_type' => null, 'storable' => false, 'not_storable' => 'A byte string is not a reading.'],
    null,
    ['node_id' => 's=L03-VAV-1.Note', 'namespace_uri' => 'urn:example:bms', 'value' => 'ok', 'data_type' => 'text', 'unit' => 'x', 'writable' => true, 'storable' => true],
]])]);
$pointMapsStep('suggest.invalid', $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [['node' => '', 'name' => str_repeat('n', 513)]]], 422);
$pointMapsStep('suggest.bad-address', $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [['node' => 'L03', 'name' => 'L03']]], 422);
$pointMapsStep('suggest.reason', $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [['node' => 'nsu=urn:example:bms;s=X', 'name' => 'X']]], 422,
    [$pointMapsAnswers(['reason' => 'timeout', 'message' => 'The server took too long.', 'fix' => null])]);
$pointMapsStep('suggest.paused', $pointMapsAsha, 'POST', $pointMapsPaused.'/point-map/suggest', ['points' => [['node' => 'nsu=urn:example:bms;s=X', 'name' => 'X']]], 409);
$pointMapsStep('viewer.suggest', $pointMapsVik, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [['node' => 'nsu=urn:example:bms;s=X', 'name' => 'X']]], 403);

/* The command points of a map: every case of the point map contract and of its rules
   (contracts/pointmaps/v1), the valid ones asked of the server; refused input. */

$pointMapsContracts = dirname(__DIR__, 3).'/contracts/pointmaps/v1/';
$pointMapsCases = [
    ...json_decode((string) file_get_contents($pointMapsContracts.'point-map.v1.cases.json'), true, 512, JSON_THROW_ON_ERROR),
    ...json_decode((string) file_get_contents($pointMapsContracts.'point-map.v1.rules.json'), true, 512, JSON_THROW_ON_ERROR),
];
// What the server says of each reading's point on the first equipment: the second has
// no data type, the third is not found, the others alternate writable.
$pointMapsCheck = static function (array $map) use ($pointMapsAnswers): array {
    $rows = [];
    foreach (array_values($map['readings']) as $i => $reading) {
        if ($i === 2) {
            continue;
        }
        $rows[] = ['key' => $reading['key'], 'node_id' => 's=P'.$i, 'namespace_uri' => 'urn:example:bms', 'data_type' => $i === 1 ? null : $reading['data_type'],
            'writable' => $i % 2 === 0, 'range' => $i === 3 ? [5, 1] : [0, 100], 'states' => $reading['data_type'] === 'state' ? ['Auto', null, 'Manual'] : null];
    }

    return [$pointMapsAnswers(['equipment' => [['source_id' => $map['equipment'][0]['source_id'], 'readings' => $rows]], 'problems' => []])];
};
$pointMapsBroken = 0;
foreach ($pointMapsCases as $i => $case) {
    // A schema case says whether it is valid; a rules case lists its problems, and those
    // that need the server's answer are not found without it.
    $broken = isset($case['problems']) ? array_diff(array_column($case['problems'], 'rule'), ['not_writable', 'limits_wider', 'states_unknown']) !== [] : ! $case['valid'];
    $pointMapsBroken += $broken ? 1 : 0;
    $pointMapsStep('command-points.case-'.$i, $pointMapsAsha, 'POST', ($i % 2 ? $pointMapsAnnex : $pointMapsFloor).'/point-map/command-points', ['point_map' => $case['data']],
        $broken ? 422 : 200, $broken ? null : $pointMapsCheck($case['data']));
}
$pointMapsBase = $pointMapsCases[0]['data'];
$pointMapsWith = static function (array $changes) use ($pointMapsBase): array {
    return array_replace_recursive($pointMapsBase, $changes);
};
foreach ([
    'not-a-map' => ['point_map' => 'map'],
    'none' => [],
    'list' => ['point_map' => [1, 2]],
    'empty-readings' => ['point_map' => [...$pointMapsBase, 'readings' => [], 'equipment' => [], 'extra' => true]],
    'wrong-everything' => ['point_map' => ['version' => 2, 'protocol' => 'modbus', 'rhythm_seconds' => 59.5, 'readings' => [['key' => '9', 'name' => '', 'data_type' => 'x', 'unit' => 5,
        'report' => ['sample_ms' => 999, 'deadband' => ['kind' => 'percent', 'value' => -1]], 'address' => ['relative_path' => [['name' => 'n']]], 'command' => ['limits' => [1]]]],
        'equipment' => [['source_id' => ' ', 'display_name' => 'Box', 'address' => ['namespace_uri' => 'urn:x', 'path' => []], 'overrides' => ['1x' => []], 'missing' => ['a', 'a']]]]],
    'whole-floats' => ['point_map' => $pointMapsWith(['version' => 1.0, 'rhythm_seconds' => 300.0, 'readings' => [['report' => ['sample_ms' => 10000.0]]]])],
    'automatic-boolean' => ['point_map' => $pointMapsWith(['readings' => [['data_type' => 'boolean', 'scale' => 2, 'command' => ['state_key' => 'nobody', 'override' => ['automatic' => 1]]]]])],
] as $name => $body) {
    $pointMapsStep('command-points.'.$name, $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/command-points', $body, $name === 'whole-floats' ? 200 : 422,
        $name === 'whole-floats' ? $pointMapsCheck($pointMapsBase) : null);
}
$pointMapsStep('command-points.reason', $pointMapsAsha, 'POST', $pointMapsFloor.'/point-map/command-points', ['point_map' => $pointMapsBase], 422,
    [$pointMapsAnswers(['reason' => 'timeout', 'message' => 'The server took too long.', 'fix' => null])]);
$pointMapsStep('command-points.paused', $pointMapsAsha, 'POST', $pointMapsPaused.'/point-map/command-points', ['point_map' => $pointMapsBase], 409);
$pointMapsStep('command-points.paused-invalid', $pointMapsAsha, 'POST', $pointMapsPaused.'/point-map/command-points', ['point_map' => ['version' => 1]], 422);
$pointMapsStep('viewer.command-points', $pointMapsVik, 'POST', $pointMapsFloor.'/point-map/command-points', ['point_map' => $pointMapsBase], 403);

/* A device type made from a map's readings: a number with a percentage command, a
   state with the server's names, a true-or-false command, text marked as a command (no
   command then), a name taken twice and one with no letters; refused input. */

$pointMapsTypes = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/point-map/device-type';
$pointMapsMade = [];
$pointMapsType = static function (string $name, object $who, ?array $body, int $status) use ($pointMapsStep, $pointMapsTypes, &$examples, &$pointMapsMade): void {
    $pointMapsStep('device-type.'.$name, $who, 'POST', $pointMapsTypes, $body, $status);
    if ($status === 200) {
        $examples['point-maps.device-type.'.$name]['generated'] = ['data.artifact_uuid', 'data.profile_uuid'];
    }
};
$pointMapsReadings = [
    ['key' => 'damper', 'name' => 'Damper position', 'data_type' => 'number', 'unit' => '%', 'command' => ['state_key' => 'damper', 'limits' => [0, 100], 'override' => ['automatic' => 0]]],
    ['key' => 'mode', 'name' => 'Mode', 'data_type' => 'state', 'unit' => 'x', 'command' => ['state_key' => 'mode', 'states' => [0, 2, 5]], 'state_names' => ['  Auto  ', null, 'Manual', 'Off']],
    ['key' => 'enable', 'name' => str_repeat('Enable ', 17), 'data_type' => 'boolean', 'command' => ['state_key' => 'enable']],
    ['key' => 'note', 'name' => 'Note', 'data_type' => 'text', 'unit' => 'ignored', 'command' => ['state_key' => 'note']],
    ['key' => 'flow', 'name' => 'Flow', 'data_type' => 'number', 'unit' => 'L/s', 'command' => ['override' => ['automatic' => 1]]],
    ['key' => 'empty_states', 'name' => 'Empty', 'data_type' => 'state', 'command' => ['states' => []], 'state_names' => []],
];
$pointMapsType('made', $pointMapsAsha, ['name' => 'Floor 3 VAV', 'readings' => $pointMapsReadings], 200);
$pointMapsType('again', $pointMapsAsha, ['name' => 'Floor 3 VAV', 'readings' => [['key' => 'flow', 'name' => 'Flow', 'data_type' => 'number', 'unit' => null]]], 200);
$pointMapsType('no-letters', $pointMapsAsha, ['name' => '—— #', 'readings' => [['key' => 'flow', 'name' => 'Flow', 'data_type' => 'number']]], 200);
$pointMapsType('invalid', $pointMapsAsha, ['name' => '', 'readings' => [['key' => '9x', 'name' => '', 'data_type' => 'kelvin', 'unit' => str_repeat('u', 33),
    'command' => ['state_key' => 5, 'limits' => [1, 'a', 3], 'states' => [-1, 'b']], 'state_names' => [5]], ['key' => '9x', 'name' => 'Same']]], 422);
$pointMapsType('none', $pointMapsAsha, ['name' => 'Nothing', 'readings' => []], 422);
$pointMapsType('limits-reversed', $pointMapsAsha, ['name' => 'Reversed', 'readings' => [['key' => 'damper', 'name' => 'Damper', 'data_type' => 'number',
    'command' => ['state_key' => 'damper', 'limits' => [100, 0]]]]], 422);
$pointMapsStep('viewer.device-type', $pointMapsVik, 'POST', $pointMapsTypes, ['name' => 'Viewer type', 'readings' => [['key' => 'flow', 'name' => 'Flow', 'data_type' => 'number']]], 403);

$pointMapsEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('code', p.code, 'name', p.name, 'status', p.status, 'revision', p.revision, 'draft_revision', p.draft_revision,
            'category', p.category, 'by', p.created_by is not null,
            'parameters', (select json_agg(json_build_object('key', x.key, 'label', x.label, 'kind', x.kind, 'data_type', x.data_type, 'unit', x.unit,
                'reports_state', x.reports_state, 'accepts_command', x.accepts_command, 'sort_order', x.sort_order, 'display', x.display_config,
                'ingress', x.ingress_conversion, 'group', x.parameter_group_id) order by x.sort_order) from public.profile_parameters x where x.device_profile_id = p.id),
            'artifacts', (select json_agg(json_build_object('revision', a.revision, 'status', a.status, 'hash', a.definition_hash = p.definition_hash,
                'profile', (a.definition->'profile') - 'uuid', 'calculations', a.definition->'calculations',
                'parameters', (select json_agg(e - 'uuid' order by n) from jsonb_array_elements(a.definition->'parameters') with ordinality t(e, n))))
                from public.device_profile_artifacts a where a.device_profile_id = p.id)) order by p.id)
            from public.device_profiles p where p.name in ('Floor 3 VAV', '—— #', 'Reversed', 'Nothing')),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'properties', properties) order by id)
            from public.activity_log where event like 'device_profile.%' and subject_id in (select id from public.device_profiles where name in ('Floor 3 VAV', '—— #')))
    ) as effects
    SQL;
$examples['point-maps.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pointMapsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($pointMapsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

$examples['point-maps.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $pointMapsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$adaptersOn('false');
$app = $boot();
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
// The `opcua-browse` counts these requests left: adapter-servers.php, after this,
// records its rate-limit headers from a fresh minute.
foreach (['ad060', 'ad061', 'ad062', 'ad069'] as $pointMapsConnection) {
    RateLimiter::clear(md5('opcua-browse'.'opcua-browse-organization:'.$acme->uuid.':00000000-0000-4000-8000-0000000'.$pointMapsConnection));
}
// Taken away again: the device types made.
DB::table('activity_log')->where('event', 'like', 'device_profile.%')->whereIn('subject_id', DB::table('device_profiles')->whereIn('name', ['Floor 3 VAV', '—— #'])->select('id'))->delete();
foreach (['device_profile_artifacts', 'profile_parameters'] as $pointMapsTable) {
    DB::table($pointMapsTable)->whereIn('device_profile_id', DB::table('device_profiles')->whereIn('name', ['Floor 3 VAV', '—— #'])->select('id'))->delete();
}
DB::table('device_profiles')->whereIn('name', ['Floor 3 VAV', '—— #'])->delete();
DB::unprepared($adapterReadsCleanup);
