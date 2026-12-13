<?php

declare(strict_types=1);

/*
 * A super administrator acting as someone else (spec 041, Part 13e): Cara, the cast's
 * super administrator with a second step, starts and leaves impersonation from the
 * admin app. While she acts as a person, what they do is recorded as hers too, and the
 * person's required two-step sign-in is not asked of her. Run by record-examples.php,
 * in its scope.
 *
 * Steps that change the cast between requests are SQL a test runs at the same place
 * in the order: Asha gets a second step so Acme can require one, and Cara loses her
 * super administrator access while she acts as Vik. Every request is answered at a time
 * of its own. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$impersonationStart = Carbon\Carbon::parse('2026-03-08 09:00:00', 'UTC');
$impersonationClock = 0;
$impersonationTick = static function () use ($impersonationStart, &$impersonationClock): void {
    $impersonationClock += 5;
    Carbon\Carbon::setTestNow($impersonationStart->copy()->addSeconds($impersonationClock));
};
$impersonationOrder = [];
$impersonationStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$impersonationOrder, $impersonationTick, $expect): void {
    $impersonationTick();
    $expect($who->send("impersonation.{$name}", $method, $path, $body), $status, "impersonation.{$name}");
    $impersonationOrder[] = "impersonation.{$name}";
};
$impersonationSQL = static function (string $name, string $sql) use (&$examples, &$impersonationOrder): void {
    DB::unprepared($sql);
    $examples["impersonation.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $impersonationOrder[] = "impersonation.{$name}";
};

// What the steps change, to put back at the end.
$impersonationAsha = DB::table('users')->where('email', 'admin@example.test')->first(['two_factor_secret', 'two_factor_confirmed_at']);
$impersonationAcme = DB::table('organizations')->where('slug', 'acme-manufacturing')->value('two_step_required');

// Each person's count of `throttle:30,1`, and the second steps used, start again here.
foreach (['chief@example.test', 'viewer@example.test', 'manager@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%two_step.used_codes%')->delete();

$impersonationVik = $browser();
$impersonationVik->stamp = true;
$impersonationTick();
$expect($impersonationVik->signIn('impersonation.login.viewer', 'viewer@example.test'), 200, 'impersonation.login.viewer');
$impersonationMona = $browser();
$impersonationMona->stamp = true;
$impersonationTick();
$expect($impersonationMona->signIn('impersonation.login.manager', 'manager@example.test'), 202, 'impersonation.login.manager');
$expect($impersonationMona->send('impersonation.login.manager.two-step', 'POST', '/api/v1/auth/two-step', ['code' => $authenticator->getCurrentOtp('GEZDGNBVGY3TQOJQ')]), 200, 'impersonation.login.manager.two-step');
$impersonationCara = $browser();
$impersonationCara->stamp = true;
$impersonationTick();
$expect($impersonationCara->signIn('impersonation.login.chief', 'chief@example.test'), 202, 'impersonation.login.chief');
$expect($impersonationCara->send('impersonation.login.chief.two-step', 'POST', '/api/v1/auth/two-step', ['code' => $authenticator->getCurrentOtp($chiefSecret)]), 200, 'impersonation.login.chief.two-step');

$userId = static fn (string $email): int => (int) DB::table('users')->where('email', $email)->value('id');
$impersonate = static fn (string $email): string => '/api/v1/admin/users/'.$userId($email).'/impersonation';
$leave = '/api/v1/auth/impersonation';
$acmeSecurity = '/api/v1/organizations/'.$acme->uuid.'/security';

/* Who may start, and whom. */

$impersonationStep($impersonationVik, 'viewer.store', 'POST', $impersonate('admin@example.test'), [], 403);
$impersonationStep($impersonationMona, 'manager.store', 'POST', $impersonate('admin@example.test'), [], 403);
$impersonationStep($impersonationMona, 'manager.leave', 'DELETE', $leave, null, 422);
$impersonationStep($impersonationCara, 'store.unknown', 'POST', '/api/v1/admin/users/99999999/impersonation', [], 404);
$impersonationStep($impersonationCara, 'store.self', 'POST', $impersonate('chief@example.test'), [], 422);
$impersonationStep($impersonationCara, 'store.super', 'POST', $impersonate('super@example.test'), [], 422);
$impersonationStep($impersonationCara, 'store.return-number', 'POST', $impersonate('admin@example.test'), ['return_url' => 12], 422);
$impersonationStep($impersonationCara, 'store.return-long', 'POST', $impersonate('admin@example.test'), ['return_url' => 'http://localhost:5174/'.str_repeat('a', 2030)], 422);
$impersonationStep($impersonationCara, 'leave.none', 'DELETE', $leave, null, 422);

/* Acting as Asha: what she does is Cara's too, and leaving returns to the admin page. */

$impersonationSQL('asha-two-step', "update public.users set two_factor_secret = 'recorded-secret', two_factor_confirmed_at = '2026-03-05 09:00:00' where email = 'admin@example.test'");
$impersonationStep($impersonationCara, 'store', 'POST', $impersonate('admin@example.test'), ['return_url' => 'http://localhost:5174/users?search=asha'], 204);
$impersonationStep($impersonationCara, 'me.as-asha', 'GET', '/api/v1/me', null, 200);
$impersonationStep($impersonationCara, 'store.again', 'POST', $impersonate('viewer@example.test'), [], 403);
$impersonationStep($impersonationCara, 'security.as-asha', 'PUT', $acmeSecurity, ['two_step_required' => true], 200);
$impersonationStep($impersonationCara, 'leave', 'DELETE', $leave, null, 200);
$impersonationStep($impersonationCara, 'me.back', 'GET', '/api/v1/me', null, 200);
$impersonationStep($impersonationCara, 'leave.again', 'DELETE', $leave, null, 422);

/* Acting as Vik, whom Acme now asks for a second step he has not set up. */

$impersonationStep($impersonationVik, 'viewer.security', 'GET', $acmeSecurity, null, 403);
$impersonationStep($impersonationCara, 'store.vik', 'POST', $impersonate('viewer@example.test'), ['return_url' => 'https://elsewhere.example.com/users'], 204);
$impersonationStep($impersonationCara, 'me.as-vik', 'GET', '/api/v1/me', null, 200);
$impersonationStep($impersonationCara, 'security.as-vik', 'GET', $acmeSecurity, null, 403);
$impersonationStep($impersonationCara, 'leave.vik', 'DELETE', $leave, null, 200);

/* Acting as Asha again, to turn the requirement off; with no page to go back to. */

$impersonationStep($impersonationCara, 'store.asha-again', 'POST', $impersonate('admin@example.test'), [], 204);
$impersonationStep($impersonationCara, 'security.off', 'PUT', $acmeSecurity, ['two_step_required' => false], 200);
$impersonationStep($impersonationCara, 'leave.asha-again', 'DELETE', $leave, null, 200);

/* Her super administrator access goes while she acts as Vik: leaving signs her out. */

$impersonationStep($impersonationCara, 'store.before-demotion', 'POST', $impersonate('viewer@example.test'), [], 204);
$impersonationSQL('demote', "update public.users set is_super_admin = false where email = 'chief@example.test'");
$impersonationStep($impersonationCara, 'leave.demoted', 'DELETE', $leave, null, 200);
$impersonationStep($impersonationCara, 'me.demoted', 'GET', '/api/v1/me', null, 401);
$impersonationSQL('restore', "update public.users set is_super_admin = true where email = 'chief@example.test'");
Carbon\Carbon::setTestNow();

$impersonationEffects = <<<'SQL'
    select json_build_object(
        'acme', (select o.two_step_required from public.organizations o where o.slug = 'acme-manufacturing'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', (select u.email from public.users u where u.id = l.causer_id), 'causer_type', l.causer_type,
            'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb - 'impersonated_by' - 'user_id',
            'impersonated_by', (select u.email from public.users u where u.id = (l.properties->>'impersonated_by')::bigint),
            'user', (select u.email from public.users u where u.id = (l.properties->>'user_id')::bigint),
            'changes', l.attribute_changes::jsonb, 'created_at', l.created_at) order by l.id)
            from public.activity_log l where l.created_at >= '2026-03-08 09:00:00' and l.created_at < '2026-03-09'
                and (l.event like 'user.impersonation_%' or l.event = 'organization.two_step_required_changed'))
    )::text as effects
    SQL;
$examples['impersonation.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $impersonationEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($impersonationEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['impersonation.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $impersonationOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
DB::table('users')->where('email', 'admin@example.test')->update((array) $impersonationAsha);
DB::table('organizations')->where('slug', 'acme-manufacturing')->update(['two_step_required' => $impersonationAcme]);
DB::unprepared(<<<'SQL'
    delete from public.activity_log where created_at >= '2026-03-08 09:00:00' and created_at < '2026-03-09'
        and (event like 'user.impersonation_%' or event = 'organization.two_step_required_changed');
    SQL);
foreach (['chief@example.test', 'viewer@example.test', 'manager@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%two_step.used_codes%')->delete();
