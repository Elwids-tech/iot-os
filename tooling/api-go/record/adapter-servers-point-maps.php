<?php

declare(strict_types=1);

/*
 * Building a point map (spec 041, Part 13j): equipment like one mapped, and readings
 * suggested from the server's points, with the adapter manager faked. Run by
 * record-examples.php after adapter-reads.php, in its scope: its fixtures
 * (`adapter-reads.setup`) are put back first, with "Annex BMS" paused
 * (`point-maps.setup`), and taken away again at the end.
 */

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$pointMapsSetup = <<<'SQL'
    update public.adapter_connections set state = 'paused' where uuid = '00000000-0000-4000-8000-0000000ad061'
    SQL;
DB::unprepared($pointMapsSetup);
$examples['point-maps.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $pointMapsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$adaptersOn('true');

$pointMapsOrder = [];
$pointMapsPrefix = '/api/v1/organizations/'.$acme->uuid.'/adapter-connections';
$pointMapsFloor = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad060';
$pointMapsAnnex = $pointMapsPrefix.'/00000000-0000-4000-8000-0000000ad061';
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
$pointMapsStep('similar.paused', $pointMapsAsha, 'POST', $pointMapsAnnex.'/nodes/similar', [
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
$pointMapsStep('suggest.paused', $pointMapsAsha, 'POST', $pointMapsAnnex.'/point-map/suggest', ['points' => [['node' => 'nsu=urn:example:bms;s=X', 'name' => 'X']]], 409);
$pointMapsStep('viewer.suggest', $pointMapsVik, 'POST', $pointMapsFloor.'/point-map/suggest', ['points' => [['node' => 'nsu=urn:example:bms;s=X', 'name' => 'X']]], 403);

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
foreach (['ad060', 'ad061', 'ad062'] as $pointMapsConnection) {
    RateLimiter::clear(md5('opcua-browse'.'opcua-browse-organization:'.$acme->uuid.':00000000-0000-4000-8000-0000000'.$pointMapsConnection));
}
DB::unprepared($adapterReadsCleanup);
