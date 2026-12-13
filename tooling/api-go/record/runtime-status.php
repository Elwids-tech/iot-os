<?php

declare(strict_types=1);

/*
 * Spec 041, T065: the shared device runtime's health as a portal reads it
 * (RuntimeStatusController, RuntimeStatus::current), for every answer the runtime may
 * give. Any member may read it; it is kept for ten seconds.
 *
 * Run by record-examples.php in its scope: $browser, $expect, $examples, $boot and the
 * cast ($acme, $harbour, $admin, $viewer, $nobody) are its.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$statusOrder = [];
$statusPath = static fn (object $organization): string => '/api/v1/organizations/'.$organization->uuid.'/runtime-status';
$statusStep = static function (string $name, object $session, string $path, int $status, ?array $runtime = null) use (&$statusOrder, $expect): void {
    $session->runtimeAnswers = $runtime ?? [];
    try {
        $expect($session->send('runtime-status.'.$name, 'GET', $path), $status, 'runtime-status.'.$name);
    } finally {
        $session->runtimeAnswers = [];
    }
    $statusOrder[] = 'runtime-status.'.$name;
};
$runtimeSaysStatus = static fn (array|string $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES)];
// The status is kept for ten seconds: each case below asks the runtime afresh.
$forgetStatus = static function (): void {
    DB::table('cache')->where('key', 'like', '%devices.runtime-status')->delete();
};

$statusAsha = $browser();
$statusAsha->signIn('runtime-status.login.admin', $admin->email);
$statusVik = $browser();
$statusVik->signIn('runtime-status.login.viewer', $viewer->email);
$statusNora = $browser();
$statusNora->signIn('runtime-status.login.nobody', $nobody->email);
$statusGuest = $browser();

$running = ['storage' => 'ok', 'messaging' => 'ok', 'workflows' => ['state' => 'running']];
$statusCases = [
    'operational' => [$runtimeSaysStatus($running), 200],
    'paused' => [$runtimeSaysStatus(['storage' => 'ok', 'messaging' => 'ok', 'workflows' => ['state' => 'paused',
        'fault' => ['code' => 'checkpoint_gap', 'since' => '2026-01-10T09:00:00Z', 'message' => 'internal detail']]]), 200],
    'delayed' => [$runtimeSaysStatus(['storage' => 'ok', 'messaging' => 'ok', 'workflows' => ['state' => 'delayed', 'fault' => ['code' => 7, 'since' => ['not' => 'text']]]]), 200],
    'messaging-down' => [$runtimeSaysStatus(['storage' => 'ok', 'messaging' => 'down', 'workflows' => ['state' => 'running']]), 200],
    'storage-down' => [$runtimeSaysStatus(['storage' => 'down', 'messaging' => 'ok', 'workflows' => ['state' => 'running']]), 200],
    'unknown-state' => [$runtimeSaysStatus(['storage' => 'ok', 'messaging' => 'ok', 'workflows' => ['state' => 'starting', 'fault' => 'text']]), 200],
    'workflows-text' => [$runtimeSaysStatus(['storage' => 'ok', 'messaging' => 'ok', 'workflows' => 'running']), 200],
    'empty' => [$runtimeSaysStatus(''), 200],
    'null' => [$runtimeSaysStatus('null'), 200],
    'list' => [$runtimeSaysStatus('[1,2]'), 200],
    // What the runtime refuses is unavailable; what it rejects as invalid is passed on.
    'runtime-503' => [$runtimeSaysStatus(['message' => 'starting'], 503), 200],
    'runtime-500' => [$runtimeSaysStatus('oops', 500), 200],
    'runtime-422' => [$runtimeSaysStatus(['message' => 'Not now.'], 422), 422],
    'runtime-refused' => [['refuse' => true], 200],
];
foreach ($statusCases as $case => [$given, $code]) {
    $forgetStatus();
    $statusStep('case.'.$case, $statusAsha, $statusPath($acme), $code, [$given]);
    if ($code === 200) {
        $examples['runtime-status.case.'.$case]['moments'] = ['data.checked_at'];
    }
}

// Asked again within ten seconds: the answer kept, without asking the runtime.
$forgetStatus();
$statusStep('kept.first', $statusAsha, $statusPath($acme), 200, [$runtimeSaysStatus($running)]);
$statusStep('kept.again', $statusVik, $statusPath($acme), 200);
$examples['runtime-status.kept.first']['moments'] = ['data.checked_at'];
$examples['runtime-status.kept.again']['moments'] = ['data.checked_at'];

// Any member may read it, in any organization they belong to; others may not.
$forgetStatus();
$statusStep('nobody.member', $statusNora, $statusPath($harbour), 200, [$runtimeSaysStatus($running)]);
$examples['runtime-status.nobody.member']['moments'] = ['data.checked_at'];
$statusStep('nobody.elsewhere', $statusNora, $statusPath($acme), 403);
$statusStep('guest', $statusGuest, $statusPath($acme), 401);

// No runtime configured: unavailable, without asking.
$forgetStatus();
$statusAsha->runtime = null;
$statusStep('not-configured', $statusAsha, $statusPath($acme), 200);
$examples['runtime-status.not-configured']['moments'] = ['data.checked_at'];
$statusAsha->runtime = ['status' => 500, 'body' => '{"message":"no answer was set for this request"}'];
$forgetStatus();

$examples['runtime-status.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $statusOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
