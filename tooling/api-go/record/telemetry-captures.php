<?php

declare(strict_types=1);

/*
 * Spec 041, T065: the telemetry captures an organization's managers take from a
 * gateway. Each asks the runtime; each request below is given the runtime's answer
 * it meets.
 *
 * Run by record-examples.php in its scope: $browser, $expect, $examples, $boot and the
 * cast ($acme, $beacon, $harbour, $plant, $yard, $pump) are its.
 */

use App\Domain\Devices\Models\Device;
use App\Domain\Shared\Models\Organization;
use Illuminate\Support\Facades\DB;

$app = $boot();
$captureOrder = [];
$captureIn = static fn (Organization $organization, string $rest): string => '/api/v1/organizations/'.$organization->uuid.'/'.$rest;
$captureStep = static function (string $name, object $session, string $method, string $path, ?array $body, int $status, ?array $runtime = null) use (&$captureOrder, $expect): void {
    if ($runtime !== null) {
        $session->runtimeAnswers = $runtime;
    }
    try {
        $expect($session->send('captures.'.$name, $method, $path, $body), $status, 'captures.'.$name);
    } finally {
        $session->runtimeAnswers = [];
    }
    $captureOrder[] = 'captures.'.$name;
};
$runtimeSays = static fn (array|string $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES)];

$asha = $browser();
$asha->signIn('captures.signin', 'admin@example.test');
$vik = $browser();
$vik->signIn('captures.vik.signin', 'viewer@example.test');
$nora = $browser();
$nora->signIn('captures.nora.signin', 'nobody@example.test');
$captureGuest = $browser();
$captureGuest->send('captures.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

/* ------------------------------------------------------- telemetry captures */

$captures = $captureIn($acme, 'telemetry-captures');
$capture = static fn (string $n): string => sprintf('00000000-0000-4000-8000-00000000c5%s', $n);
$session = static fn (string $n, array $more = []): array => ['data' => ['id' => $capture($n), 'state' => 'running', 'suspended' => false,
    'scope' => ['gateway_uuid' => 'g', 'device_uuid' => 'd-'.$n], 'samples' => [], ...$more]];
$list = ['data' => [['id' => $capture('01'), 'state' => 'running'], ['id' => $capture('02'), 'state' => 'stopped']], 'limits' => ['max_sessions' => 3]];

$captureStep('guest.index', $captureGuest, 'GET', $captures, null, 401);
$captureStep('index', $asha, 'GET', $captures, null, 200, [$runtimeSays($list)]);
$captureStep('index.empty', $asha, 'GET', $captures, null, 200, [$runtimeSays('')]);
$captureStep('index.runtime-503', $asha, 'GET', $captures, null, 503, [$runtimeSays(['message' => 'down'], 503)]);
$captureStep('index.runtime-refused', $asha, 'GET', $captures, null, 503, [['refuse' => true]]);
// A member who may only view devices, and one with no role at all.
$captureStep('vik.index', $vik, 'GET', $captures, null, 403);
$captureStep('nora.index', $nora, 'GET', $captureIn($harbour, 'telemetry-captures'), null, 403);
$captureStep('nora.index.elsewhere', $nora, 'GET', $captures, null, 403);
// Beacon's moderator holds Device.manage of their own: they may.
$captureStep('vik.index.beacon', $vik, 'GET', $captureIn($beacon, 'telemetry-captures'), null, 200, [$runtimeSays(['data' => []])]);

$captureStep('show', $asha, 'GET', $captures.'/'.$capture('01'), null, 200, [$runtimeSays($session('01'))]);
// The path names a capture by its UUID, in either case; anything else is no route.
$captureStep('show.upper', $asha, 'GET', $captures.'/'.strtoupper($capture('0a')), null, 200, [$runtimeSays($session('0a'))]);
$captureStep('show.not-a-uuid', $asha, 'GET', $captures.'/cap-one', null, 404);
$captureStep('show.runtime-404', $asha, 'GET', $captures.'/'.$capture('03'), null, 503, [$runtimeSays(['message' => 'No such capture.'], 404)]);
$captureStep('show.runtime-422', $asha, 'GET', $captures.'/'.$capture('03'), null, 422, [$runtimeSays(['message' => 'Expired.'], 422)]);
$captureStep('vik.show', $vik, 'GET', $captures.'/'.$capture('01'), null, 403);

$gatewayUuid = $plant->uuid;
$storeCases = [
    'empty' => [[], 422],
    'text' => [['gateway_uuid' => 'plant', 'device_uuid' => 'pump', 'duration_seconds' => 'ten'], 422],
    'short' => [['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 59], 422],
    'long' => [['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 601], 422],
    'fraction' => [['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 120.5], 422],
    'gateway-array' => [['gateway_uuid' => [$gatewayUuid], 'device_uuid' => ['x'], 'duration_seconds' => [60]], 422],
    'unknown-gateway' => [['gateway_uuid' => '00000000-0000-4000-8000-00000000c5ff', 'duration_seconds' => 60], 404],
    'unknown-device' => [['gateway_uuid' => $gatewayUuid, 'device_uuid' => '00000000-0000-4000-8000-00000000c5fe', 'duration_seconds' => 60], 404],
    'other-gateway' => [['gateway_uuid' => $gatewayUuid, 'device_uuid' => Device::where('code', 'meter-04')->value('uuid'), 'duration_seconds' => 60], 422],
    'no-source' => [['gateway_uuid' => $gatewayUuid, 'device_uuid' => Device::where('code', 'meter-03')->value('uuid'), 'duration_seconds' => 60], 422],
    'beacon-device' => [['gateway_uuid' => $gatewayUuid, 'device_uuid' => Device::where('organization_id', $beacon->getKey())->value('uuid'), 'duration_seconds' => 60], 404],
];
foreach ($storeCases as $case => [$body, $code]) {
    $captureStep('store.'.$case, $asha, 'POST', $captures, $body, $code);
}
// Another organization's gateway is not found from Harbour's path.
$captureStep('store.elsewhere', $asha, 'POST', $captureIn($harbour, 'telemetry-captures'), ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 403);
$captureStep('vik.store', $vik, 'POST', $captures, ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 403);
$captureStep('vik.store.beacon', $vik, 'POST', $captureIn($beacon, 'telemetry-captures'), ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 404);
// The whole gateway, then one device on it, with its duration written as text.
$captureStep('store.gateway', $asha, 'POST', $captures, ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 201, [$runtimeSays(['data' => ['id' => $capture('11'), 'state' => 'running', 'expires_at' => '2026-01-10T09:01:00Z']])]);
$captureStep('store.device', $asha, 'POST', $captures, ['gateway_uuid' => strtoupper($gatewayUuid), 'device_uuid' => $pump->uuid, 'duration_seconds' => '600'], 201,
    [$runtimeSays(['data' => ['id' => $capture('12'), 'state' => 'running'], 'note' => 'kept'])]);
$captureStep('store.null-device', $asha, 'POST', $captures, ['gateway_uuid' => $gatewayUuid, 'device_uuid' => null, 'duration_seconds' => 300], 201, [$runtimeSays(['data' => ['id' => $capture('13')]])]);
$captureStep('store.runtime-422', $asha, 'POST', $captures, ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 422, [$runtimeSays(['message' => 'Too many captures.'], 422)]);
$captureStep('store.runtime-refused', $asha, 'POST', $captures, ['gateway_uuid' => $gatewayUuid, 'duration_seconds' => 60], 503, [['refuse' => true]]);

$update = static fn (string $n): string => $captures.'/'.$capture($n);
$updateChecks = [
    'empty' => [[], 422],
    'unknown' => [['action' => 'pause'], 422],
    'suspend-unconfirmed' => [['action' => 'suspend'], 422],
    'suspend-declined' => [['action' => 'suspend', 'confirm' => 'no'], 422],
    'array' => [['action' => ['stop']], 422],
];
foreach ($updateChecks as $case => [$body, $code]) {
    $captureStep('update.'.$case, $asha, 'POST', $update('01'), $body, $code);
}
$captureStep('vik.update', $vik, 'POST', $update('01'), ['action' => 'stop'], 403);
$captureStep('update.stop', $asha, 'POST', $update('01'), ['action' => 'stop'], 200, [$runtimeSays($session('01')), $runtimeSays(['data' => ['id' => $capture('01'), 'state' => 'stopped']])]);
$captureStep('update.delete', $asha, 'POST', $update('02'), ['action' => 'delete', 'confirm' => 'whatever'], 200, [$runtimeSays($session('02', ['scope' => []])), $runtimeSays(['deleted' => true])]);
$captureStep('update.suspend', $asha, 'POST', $update('03'), ['action' => 'suspend', 'confirm' => 'yes'], 200, [$runtimeSays($session('03')), $runtimeSays(['data' => ['suspended' => true]])]);
$captureStep('update.resume', $asha, 'POST', $update('03'), ['action' => 'resume'], 200, [$runtimeSays($session('03', ['suspended' => true])), $runtimeSays(['data' => ['suspended' => false]])]);
$captureStep('update.show-503', $asha, 'POST', $update('04'), ['action' => 'stop'], 503, [$runtimeSays(['message' => 'gone'], 404)]);
$captureStep('update.runtime-422', $asha, 'POST', $update('04'), ['action' => 'stop'], 422, [$runtimeSays($session('04')), $runtimeSays(['message' => 'Already stopped.'], 422)]);
// Beacon's moderator manages devices but may not activate them: no suspending, resuming,
// or touching a suspended capture.
$beaconCapture = static fn (string $n): string => $captureIn($beacon, 'telemetry-captures/'.$capture($n));
$captureStep('vik.beacon.stop', $vik, 'POST', $beaconCapture('21'), ['action' => 'stop'], 200, [$runtimeSays($session('21')), $runtimeSays(['data' => ['state' => 'stopped']])]);
$captureStep('vik.beacon.suspend', $vik, 'POST', $beaconCapture('22'), ['action' => 'suspend', 'confirm' => true], 403, [$runtimeSays($session('22'))]);
$captureStep('vik.beacon.resume', $vik, 'POST', $beaconCapture('22'), ['action' => 'resume'], 403, [$runtimeSays($session('22', ['suspended' => true]))]);
$captureStep('vik.beacon.stop-suspended', $vik, 'POST', $beaconCapture('23'), ['action' => 'stop'], 403, [$runtimeSays($session('23', ['suspended' => 'yes']))]);

$captureEffects = <<<'SQL'
    select json_build_object(
        'activity', (select json_agg(json_build_object('event', l.event, 'description', l.description, 'log', l.log_name, 'by', u.email,
                'organization', (select slug from public.organizations o where o.id = l.organization_id), 'subject', l.subject_uuid, 'subject_type', l.subject_type,
                'causer_type', l.causer_type, 'properties', l.properties) order by l.id)
            from public.activity_log l left join public.users u on u.id = l.causer_id where l.event like 'telemetry.capture.%')
    )::text as effects
    SQL;
$examples['captures.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $captureEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($captureEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['captures.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $captureOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::table('activity_log')->where('event', 'like', 'telemetry.capture.%')->delete();
