<?php

declare(strict_types=1);

/*
 * A webhook source's signing secrets written (spec 041, T065): created, generated or
 * the vendor's, rotated and revoked, with the receiver told each change through the
 * adapter manager, and what happens when it cannot be told. Run by
 * record-examples.php after adapter-reads.php, in its scope: the same fixtures
 * (`adapter-reads.setup`) are put back first, and taken away again at the end.
 *
 * The webhook source starts with two active secrets ("Vendor console" and "Spare"),
 * so the first request below is refused.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
DB::unprepared($adapterReadsSetup);
$adaptersOn('true');
putenv('IOT_WEBHOOK_PUBLIC_URL=https://hooks.example.test');
$_ENV['IOT_WEBHOOK_PUBLIC_URL'] = $_SERVER['IOT_WEBHOOK_PUBLIC_URL'] = 'https://hooks.example.test';

$secretsOrder = [];
$secretsPrefix = '/api/v1/organizations/'.$acme->uuid.'/device-adapters/';
$hook = $secretsPrefix.'00000000-0000-4000-8000-0000000ad030/webhook/secrets';
$secretPath = static fn (string $uuid): string => $hook.'/'.$uuid.'/revoke';
$managerSays = static fn (array|string $body, int $status = 200): array => ['status' => $status, 'body' => is_string($body) ? $body : json_encode($body, JSON_UNESCAPED_SLASHES)];
$secretStep = static function (string $name, object $who, string $path, ?array $body, int $status, ?array $manager = null) use (&$secretsOrder, $expect): void {
    $who->runtimeAnswers = $manager ?? [];
    try {
        $expect($who->send('adapter-secrets.'.$name, 'POST', $path, $body), $status, 'adapter-secrets.'.$name);
    } finally {
        $who->runtimeAnswers = [];
    }
    $secretsOrder[] = 'adapter-secrets.'.$name;
};
$told = [$managerSays(['ok' => true])];

// Laravel's throttle counts a person's requests on every limited route under one key.
foreach ([$admin, $viewer] as $limited) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $limited->getKey()).'%')->delete();
}
$secretsAsha = $browser();
$secretsAsha->signIn('adapter-secrets.login.admin', $admin->email);
$secretsVik = $browser();
$secretsVik->signIn('adapter-secrets.login.viewer', $viewer->email);
$secretsGuest = $browser();
$secretsGuest->send('adapter-secrets.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

// Refused before anything is stored.
$secretStep('create.full', $secretsAsha, $hook, ['label' => 'Third'], 422);
$secretStep('create.invalid', $secretsAsha, $hook, ['label' => str_repeat('x', 81), 'value' => 'short'], 422);
$secretStep('create.missing', $secretsAsha, $hook, [], 422);
$secretStep('create.not-webhook', $secretsAsha, $secretsPrefix.'00000000-0000-4000-8000-0000000ad020/webhook/secrets', ['label' => 'Line'], 422);
$secretStep('viewer.create', $secretsVik, $hook, ['label' => 'Viewer'], 403);
$secretStep('guest.create', $secretsGuest, $hook, ['label' => 'Guest'], 401);
$secretStep('revoke.elsewhere', $secretsAsha, $secretsPrefix.'00000000-0000-4000-8000-0000000ad020/webhook/secrets/00000000-0000-4000-8000-0000000ad035/revoke', null, 404);
$secretStep('revoke.unknown', $secretsAsha, $secretPath('00000000-0000-4000-8000-0000000adfff'), null, 404);
$secretStep('viewer.revoke', $secretsVik, $secretPath('00000000-0000-4000-8000-0000000ad035'), null, 403);

// The spare revoked, then a generated secret made: a rotation, the console's secret
// given seven more days.
$secretStep('revoke.spare', $secretsAsha, $secretPath('00000000-0000-4000-8000-0000000ad035'), null, 200, $told);
$secretStep('create.generated', $secretsAsha, $hook, ['label' => 'New console'], 201, $told);
$examples['adapter-secrets.create.generated']['generated'] = ['data.secret.uuid'];
$examples['adapter-secrets.create.generated']['moments'] = ['data.secret.created_at'];
$examples['adapter-secrets.create.generated']['patterned'] = ['data.value' => '^[A-Za-z0-9_-]{43}$'];
$examples['adapter-secrets.create.generated']['runtime']['request']['moments'] = ['secrets.0.expires_at'];
$examples['adapter-secrets.create.generated']['runtime']['request']['generated'] = ['secrets.1.uuid'];
$examples['adapter-secrets.create.generated']['runtime']['request']['patterned'] = ['secrets.1.value' => '^[A-Za-z0-9_-]{43}$'];
$secretStep('create.full-again', $secretsAsha, $hook, ['label' => 'Fourth'], 422);

// Revoking one already revoked tells the receiver again and changes nothing.
$secretStep('revoke.again', $secretsAsha, $secretPath('00000000-0000-4000-8000-0000000ad033'), null, 200, $told);
$examples['adapter-secrets.revoke.again']['runtime']['request']['moments'] = ['secrets.0.expires_at'];
$examples['adapter-secrets.revoke.again']['runtime']['request']['generated'] = ['secrets.1.uuid'];
$examples['adapter-secrets.revoke.again']['runtime']['request']['patterned'] = ['secrets.1.value' => '^[A-Za-z0-9_-]{43}$'];

// The receiver does not answer: the revocation stays, and is told again later.
$secretStep('revoke.unconfirmed', $secretsAsha, $secretPath('00000000-0000-4000-8000-0000000ad032'), null, 503, [$managerSays(['message' => 'down'], 503)]);
$examples['adapter-secrets.revoke.unconfirmed']['runtime']['request']['generated'] = ['secrets.0.uuid'];
$examples['adapter-secrets.revoke.unconfirmed']['runtime']['request']['patterned'] = ['secrets.0.value' => '^[A-Za-z0-9_-]{43}$'];

// The vendor's own secret, now a rotation of the generated one. Made a second after it:
// the runtime is sent the active secrets oldest first, and two made in the same second
// would come in whatever order the table holds them.
sleep(1);
$secretStep('create.vendor', $secretsAsha, $hook, ['label' => 'Vendor issued', 'value' => 'vendor-signing-secret-0123'], 201, $told);
$examples['adapter-secrets.create.vendor']['generated'] = ['data.secret.uuid'];
$examples['adapter-secrets.create.vendor']['moments'] = ['data.secret.created_at'];
$examples['adapter-secrets.create.vendor']['runtime']['request']['generated'] = ['secrets.0.uuid', 'secrets.1.uuid'];
$examples['adapter-secrets.create.vendor']['runtime']['request']['moments'] = ['secrets.0.expires_at'];
$examples['adapter-secrets.create.vendor']['runtime']['request']['patterned'] = ['secrets.0.value' => '^[A-Za-z0-9_-]{43}$'];

// The receiver rejects the change: its answer is passed on, and the revocation stays.
$generated = (string) DB::table('device_adapter_webhook_secrets')->where('device_adapter_id', 970042)->where('label', 'New console')->value('uuid');
$secretStep('revoke.rejected', $secretsAsha, $secretPath($generated), null, 422, [$managerSays(['message' => 'no'], 422)]);
$examples['adapter-secrets.revoke.rejected']['request']['path'] = $secretPath('{generated}');
$examples['adapter-secrets.revoke.rejected']['runtime']['request']['generated'] = ['secrets.0.uuid'];
// The manager not reached at all: also saved, and told later.
$secretStep('revoke.refused', $secretsAsha, $secretPath('00000000-0000-4000-8000-0000000ad033'), null, 503, [['refuse' => true]]);
$examples['adapter-secrets.revoke.refused']['runtime']['request']['generated'] = ['secrets.0.uuid'];

$secretsEffects = <<<'SQL'
    select json_build_object(
        'secrets', (select json_agg(json_build_object('label', label, 'origin', origin, 'by', created_by is not null, 'revoked', revoked_at is not null,
            'expires', case when expires_at is null then 'never' when expires_at > now() + interval '1 year' then 'later' else 'soon' end) order by label)
            from public.device_adapter_webhook_secrets where device_adapter_id = 970042),
        'events', (select json_agg(json_build_object('event', event, 'by', causer_id is not null, 'organization', organization_id is not null,
            'label', properties->>'label', 'origin', properties->>'origin', 'secret', properties->>'secret_uuid' is not null) order by id)
            from public.activity_log where subject_uuid = '00000000-0000-4000-8000-0000000ad030' and event like 'device.adapter.webhook_secret.%')
    ) as effects
    SQL;
$examples['adapter-secrets.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $secretsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($secretsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
// The changes the receiver did not confirm, queued to tell it again (each build's worker
// reads its own queue).
$examples['adapter-secrets.retries'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => '', 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => DB::table('jobs')->where('queue', 'device-adapters')->count()]];
$examples['adapter-secrets.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $secretsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
putenv('IOT_WEBHOOK_PUBLIC_URL');
unset($_ENV['IOT_WEBHOOK_PUBLIC_URL'], $_SERVER['IOT_WEBHOOK_PUBLIC_URL']);
$adaptersOn('false');
$app = $boot();
DB::table('jobs')->where('queue', 'device-adapters')->delete();
DB::table('activity_log')->where('subject_uuid', '00000000-0000-4000-8000-0000000ad030')->delete();
DB::unprepared($adapterReadsCleanup);
