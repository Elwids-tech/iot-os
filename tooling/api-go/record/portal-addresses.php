<?php

declare(strict_types=1);

/*
 * A billing account's portal addresses (spec 041, Part 13d): the names and custom
 * domains its owners claim, check and give up, and what platform staff list, suspend,
 * restore and change for any account. Run by record-examples.php, in its scope.
 *
 * Portal addresses are on for this section only, under `portal.example.test`, with the
 * DNS check off as in development: a domain's record is taken as found. The fixtures
 * are SQL a test runs again (`addresses.setup`): three accounts Asha owns (Elm with a
 * custom domain allowed, Fir with branding only, Gum with both and nothing claimed),
 * and addresses in every state (985xxx). Every request is answered at a time of its
 * own. A new address's UUID and its claim token are made by the request, so they are
 * compared by their shape. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$addressesEnv = static function (array $values): void {
    foreach ($values as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$addressesEnv(['PORTAL_ADDRESSES' => 'on', 'PORTAL_ADDRESSES_DOMAIN' => 'portal.example.test', 'PORTAL_ADDRESSES_DNS_CHECK' => 'off',
    'PORTAL_ADDRESSES_CERTIFICATE_PROBE' => '']);
$addressesStart = Carbon\Carbon::parse('2026-03-07 09:00:00', 'UTC');
$addressesClock = 0;
$addressesTick = static function () use ($addressesStart, &$addressesClock): void {
    $addressesClock += 5;
    Carbon\Carbon::setTestNow($addressesStart->copy()->addSeconds($addressesClock));
};
$addressesOrder = [];
$addressesStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$addressesOrder, $addressesTick, $expect): void {
    $addressesTick();
    $expect($who->send("addresses.{$name}", $method, $path, $body), $status, "addresses.{$name}");
    $addressesOrder[] = "addresses.{$name}";
};

$addressesSetup = <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
        sam bigint := (select id from public.users where email = 'super@example.test');
        acme bigint := (select id from public.billing_accounts where name = 'Acme Group');
        beacon bigint := (select id from public.billing_accounts where name = 'Beacon Holdings');
    begin
        insert into public.billing_accounts (id, uuid, name, contact_email, created_at, updated_at) values
            (985001, '00000000-0000-4000-8000-000000985001', 'Elm Group', 'elm@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985002, '00000000-0000-4000-8000-000000985002', 'Fir Group', 'fir@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985003, '00000000-0000-4000-8000-000000985003', 'Gum Group', 'gum@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at) values
            (985001, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985001, 'custom_domain', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985002, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985003, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (985003, 'custom_domain', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values
            (985001, asha, asha, '2026-03-01 10:00:00'), (985002, asha, asha, '2026-03-01 10:00:00'),
            (985003, asha, asha, '2026-03-01 10:00:00'), (beacon, asha, sam, '2026-03-01 10:00:00');
        insert into public.portal_addresses (id, uuid, billing_account_id, kind, host, state, claim_token, claimed_by, suspended_by,
                claimed_at, activated_at, last_checked_at, last_reachable_at, failed_checks, unreachable_since, suspended_at, released_at,
                certificate_expires_at, allowance_off_since, created_at, updated_at) values
            (985011, '00000000-0000-4000-8000-000000985011', beacon, 'name', 'taken.portal.example.test', 'active', null, asha, null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, null, 0, null, null, null, null, null, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (985012, '00000000-0000-4000-8000-000000985012', acme, 'name', 'held.portal.example.test', 'released', null, asha, null,
                '2026-01-01 10:00:00', '2026-01-01 10:00:00', null, null, 0, null, null, '2026-02-25 10:00:00', null, null, '2026-01-01 10:00:00', '2026-02-25 10:00:00'),
            (985013, '00000000-0000-4000-8000-000000985013', acme, 'name', 'old.portal.example.test', 'released', null, asha, null,
                '2026-01-01 10:00:00', '2026-01-01 10:00:00', null, null, 0, null, null, '2026-01-20 10:00:00', null, null, '2026-01-01 10:00:00', '2026-01-20 10:00:00'),
            (985014, '00000000-0000-4000-8000-000000985014', acme, 'domain', 'shop.example.com', 'active', 'aaaaaaaaaaaaaaaaaaaa', asha, null,
                '2026-02-01 10:00:00', '2026-02-01 11:00:00', '2026-03-06 10:00:00', '2026-03-06 10:00:00', 0, null, null, null, null, null,
                '2026-02-01 10:00:00', '2026-03-06 10:00:00'),
            (985015, '00000000-0000-4000-8000-000000985015', beacon, 'domain', 'recent.example.com', 'released', 'bbbbbbbbbbbbbbbbbbbb', asha, null,
                '2026-02-01 10:00:00', '2026-02-01 11:00:00', null, null, 0, null, null, '2026-03-02 10:00:00', null, null, '2026-02-01 10:00:00', '2026-03-02 10:00:00'),
            (985017, '00000000-0000-4000-8000-000000985017', 985002, 'name', 'paused.portal.example.test', 'suspended', null, asha, sam,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, null, 0, null, '2026-03-01 10:00:00', null, null, null, '2026-02-01 10:00:00', '2026-03-01 10:00:00'),
            (985018, '00000000-0000-4000-8000-000000985018', 985001, 'domain', 'gone.example.net', 'lapsed', 'cccccccccccccccccccc', asha, null,
                '2026-02-01 10:00:00', null, '2026-02-08 10:00:00', null, 0, null, null, '2026-02-08 10:00:00', null, null, '2026-02-01 10:00:00', '2026-02-08 10:00:00'),
            (985019, '00000000-0000-4000-8000-000000985019', beacon, 'domain', 'beacon.example.org', 'unreachable', 'dddddddddddddddddddd', asha, null,
                '2026-02-01 10:00:00', '2026-02-01 11:00:00', '2026-03-06 10:00:00', '2026-03-05 09:00:00', 3, '2026-03-05 10:00:00', null, null,
                '2026-03-10 00:00:00', '2026-03-01 00:00:00', '2026-02-01 10:00:00', '2026-03-06 10:00:00'),
            (985020, '00000000-0000-4000-8000-000000985020', 985001, 'domain', 'portal.elm.example.org', 'waiting_dns', 'eeeeeeeeeeeeeeeeeeee', asha, null,
                '2026-03-06 10:00:00', null, null, null, 0, null, null, null, null, null, '2026-03-06 10:00:00', '2026-03-06 10:00:00'),
            (985021, '00000000-0000-4000-8000-000000985021', null, 'domain', 'orphan.example.net', 'suspended', 'ffffffffffffffffffff', null, sam,
                '2026-01-01 10:00:00', '2026-01-01 11:00:00', null, null, 0, null, '2026-02-01 10:00:00', null, null, null, '2026-01-01 10:00:00', '2026-02-01 10:00:00');
    end
    $$;
    SQL;
DB::unprepared($addressesSetup);
$examples['addresses.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $addressesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Each person's count of `throttle:30,1`, and each address's check, starts again here.
foreach (['admin@example.test', 'viewer@example.test', 'manager@example.test', 'staff@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::table('cache')->where('key', 'like', '%portal-address%')->delete();

$addressesVik = $browser();
$addressesVik->stamp = true;
$addressesTick();
$expect($addressesVik->signIn('addresses.login.viewer', 'viewer@example.test'), 200, 'addresses.login.viewer');
$addressesStef = $browser();
$addressesStef->stamp = true;
$addressesTick();
$expect($addressesStef->signIn('addresses.login.staff', 'staff@example.test'), 200, 'addresses.login.staff');
$addressesMona = $browser();
$addressesMona->stamp = true;
$addressesTick();
$expect($addressesMona->signIn('addresses.login.manager', 'manager@example.test'), 202, 'addresses.login.manager');
// Platform staff pass their second step before administration opens.
DB::table('cache')->where('key', 'like', '%two_step.used_codes%')->delete();
$expect($addressesMona->send('addresses.login.manager.two-step', 'POST', '/api/v1/auth/two-step', ['code' => $authenticator->getCurrentOtp('GEZDGNBVGY3TQOJQ')]), 200, 'addresses.login.manager.two-step');
$addressesAsha = $browser();
$addressesAsha->stamp = true;
$addressesAsha->keep = ['Retry-After'];
$addressesTick();
$expect($addressesAsha->signIn('addresses.login', 'admin@example.test'), 200, 'addresses.login');

$fixture = static fn (string $last): string => '00000000-0000-4000-8000-000000985'.$last;
$elm = $fixture('001');
$fir = $fixture('002');
$gum = $fixture('003');

/* Platform staff: the list, suspensions. */

$staffList = '/api/v1/admin/portal-addresses';
$addressesStep($addressesStef, 'platform.staff.index', 'GET', $staffList, null, 403);
$addressesStep($addressesStef, 'platform.staff.suspend', 'POST', $staffList.'/'.$fixture('011').'/suspend', null, 403);
$addressesStep($addressesStef, 'platform.staff.suspend.unknown', 'POST', $staffList.'/'.$fixture('0ff').'/suspend', null, 403);
$addressesStep($addressesStef, 'platform.staff.name', 'PUT', '/api/v1/admin/billing-accounts/'.$fir.'/addresses/name', ['name' => 'fir'], 403);
$addressesStep($addressesMona, 'platform.index', 'GET', $staffList, null, 200);
$addressesStep($addressesMona, 'platform.index.suspended', 'GET', $staffList.'?state=suspended', null, 200);
$addressesStep($addressesMona, 'platform.index.search', 'GET', $staffList.'?search=EXAMPLE.ORG', null, 200);
$addressesStep($addressesMona, 'platform.index.account', 'GET', $staffList.'?search=elm%20gr', null, 200);
$addressesStep($addressesMona, 'platform.index.page', 'GET', $staffList.'?per_page=2&page=2', null, 200);
$addressesStep($addressesMona, 'platform.index.all-states', 'GET', $staffList.'?state=&search=&per_page=500', null, 200);
$addressesStep($addressesMona, 'platform.index.invalid', 'GET', $staffList.'?state=released&per_page=many', null, 422);
$addressesStep($addressesMona, 'platform.suspend', 'POST', $staffList.'/'.$fixture('011').'/suspend', null, 200);
$addressesStep($addressesMona, 'platform.suspend.again', 'POST', $staffList.'/'.$fixture('011').'/suspend', null, 200);
$addressesStep($addressesMona, 'platform.suspend.released', 'POST', $staffList.'/'.$fixture('012').'/suspend', null, 404);
$addressesStep($addressesMona, 'platform.suspend.unknown', 'POST', $staffList.'/'.$fixture('0ff').'/suspend', null, 404);
$addressesStep($addressesMona, 'platform.suspend.malformed', 'POST', $staffList.'/taken/suspend', null, 404);
$addressesStep($addressesMona, 'platform.restore', 'POST', $staffList.'/'.$fixture('011').'/restore', null, 200);
$addressesStep($addressesMona, 'platform.restore.not-suspended', 'POST', $staffList.'/'.$fixture('014').'/restore', null, 200);
$addressesStep($addressesMona, 'platform.restore.orphan', 'POST', $staffList.'/'.$fixture('021').'/restore', null, 200);
$addressesStep($addressesMona, 'platform.restore.lapsed', 'POST', $staffList.'/'.$fixture('018').'/restore', null, 404);

/* An owner's addresses. */

$owned = static fn (string $account, string $rest): string => '/api/v1/billing-accounts/'.$account.'/addresses'.$rest;
$addressesStep($addressesVik, 'owned.viewer.name', 'PUT', $owned($elm, '/name'), ['name' => 'vik'], 404);
$addressesStep($addressesVik, 'owned.viewer.check', 'POST', $owned($elm, '/'.$fixture('020').'/check'), null, 404);
$addressesStep($addressesAsha, 'owned.name.not-allowed', 'PUT', $owned((string) $plain->uuid, '/name'), ['name' => 'beacon'], 403);
$addressesStep($addressesAsha, 'owned.name.empty', 'PUT', $owned($elm, '/name'), [], 422);
$addressesStep($addressesAsha, 'owned.name.long', 'PUT', $owned($elm, '/name'), ['name' => str_repeat('e', 64)], 422);
$addressesStep($addressesAsha, 'owned.name.short', 'PUT', $owned($elm, '/name'), ['name' => 'el'], 422);
$addressesStep($addressesAsha, 'owned.name.hyphens', 'PUT', $owned($elm, '/name'), ['name' => 'elm--group'], 422);
$addressesStep($addressesAsha, 'owned.name.reserved', 'PUT', $owned($elm, '/name'), ['name' => 'Admin'], 409);
$addressesStep($addressesAsha, 'owned.name.claim-shaped', 'PUT', $owned($elm, '/name'), ['name' => 'c-elm'], 409);
$addressesStep($addressesAsha, 'owned.name.taken', 'PUT', $owned($elm, '/name'), ['name' => 'taken'], 409);
$addressesStep($addressesAsha, 'owned.name.held', 'PUT', $owned($elm, '/name'), ['name' => 'held'], 409);
$addressesStep($addressesAsha, 'owned.name', 'PUT', $owned($elm, '/name'), ['name' => ' Old '], 200);
$addressesStep($addressesAsha, 'owned.name.same', 'PUT', $owned($elm, '/name'), ['name' => 'old'], 200);
$addressesStep($addressesAsha, 'owned.name.rename', 'PUT', $owned($elm, '/name'), ['name' => 'elm-group'], 200);
$addressesStep($addressesAsha, 'owned.name.back', 'PUT', $owned($elm, '/name'), ['name' => 'old'], 200);
$addressesStep($addressesAsha, 'owned.name.suspended', 'PUT', $owned($fir, '/name'), ['name' => 'fir'], 409);
$addressesStep($addressesAsha, 'owned.domain.not-allowed', 'PUT', $owned($fir, '/domain'), ['host' => 'portal.fir.example.org'], 403);
$addressesStep($addressesAsha, 'owned.domain.empty', 'PUT', $owned($gum, '/domain'), ['host' => ''], 422);
$addressesStep($addressesAsha, 'owned.domain.long', 'PUT', $owned($gum, '/domain'), ['host' => str_repeat('a', 261)], 422);
$addressesStep($addressesAsha, 'owned.domain.invalid', 'PUT', $owned($gum, '/domain'), ['host' => 'not a domain'], 422);
$addressesStep($addressesAsha, 'owned.domain.address', 'PUT', $owned($gum, '/domain'), ['host' => '192.0.2.10'], 422);
$addressesStep($addressesAsha, 'owned.domain.numeric', 'PUT', $owned($gum, '/domain'), ['host' => 'portal.example.123'], 422);
$addressesStep($addressesAsha, 'owned.domain.bare', 'PUT', $owned($gum, '/domain'), ['host' => 'Example.org.'], 422);
$addressesStep($addressesAsha, 'owned.domain.platform', 'PUT', $owned($gum, '/domain'), ['host' => 'gum.portal.example.test'], 422);
$addressesStep($addressesAsha, 'owned.domain.platform-itself', 'PUT', $owned($gum, '/domain'), ['host' => 'portal.example.test'], 422);
$addressesStep($addressesAsha, 'owned.domain.taken', 'PUT', $owned($gum, '/domain'), ['host' => 'shop.example.com'], 409);
$addressesStep($addressesAsha, 'owned.domain.held', 'PUT', $owned($gum, '/domain'), ['host' => 'recent.example.com'], 409);
$addressesStep($addressesAsha, 'owned.domain', 'PUT', $owned($gum, '/domain'), ['host' => 'https://Portal.Gum.Example.org:8443/start'], 200);
$addressesStep($addressesAsha, 'owned.domain.same', 'PUT', $owned($gum, '/domain'), ['host' => 'portal.gum.example.org'], 200);
$addressesStep($addressesAsha, 'owned.domain.another', 'PUT', $owned($gum, '/domain'), ['host' => 'other.gum.example.org'], 409);
$addressesStep($addressesAsha, 'owned.check', 'POST', $owned($elm, '/'.$fixture('020').'/check'), null, 200);
$addressesStep($addressesAsha, 'owned.check.again', 'POST', $owned($elm, '/'.$fixture('020').'/check'), null, 429);
$addressesStep($addressesAsha, 'owned.check.lapsed', 'POST', $owned($elm, '/'.$fixture('018').'/check'), null, 404);
$addressesStep($addressesAsha, 'owned.check.other-account', 'POST', $owned($elm, '/'.$fixture('014').'/check'), null, 404);
$addressesStep($addressesAsha, 'owned.destroy.suspended', 'DELETE', $owned($fir, '/'.$fixture('017')), null, 409);
$addressesStep($addressesAsha, 'owned.destroy.unknown', 'DELETE', $owned($elm, '/'.$fixture('0ff')), null, 404);
$addressesStep($addressesAsha, 'owned.destroy', 'DELETE', $owned($elm, '/'.$fixture('020')), null, 204);
$addressesStep($addressesAsha, 'owned.destroy.again', 'DELETE', $owned($elm, '/'.$fixture('020')), null, 404);
$addressesStep($addressesAsha, 'owned.domain.after', 'PUT', $owned($elm, '/domain'), ['host' => 'gone.example.net'], 200);

/* Platform staff, for any account. */

$platform = static fn (string $account, string $rest): string => '/api/v1/admin/billing-accounts/'.$account.'/addresses'.$rest;
$addressesStep($addressesMona, 'platform.name.unknown', 'PUT', $platform($fixture('0ff'), '/name'), ['name' => 'fir'], 404);
$addressesStep($addressesMona, 'platform.name.suspended', 'PUT', $platform($fir, '/name'), ['name' => 'fir'], 409);
$addressesStep($addressesMona, 'platform.restore.fir', 'POST', $staffList.'/'.$fixture('017').'/restore', null, 200);
$addressesStep($addressesMona, 'platform.name.empty', 'PUT', $platform($fir, '/name'), [], 422);
$addressesStep($addressesMona, 'platform.name', 'PUT', $platform($fir, '/name'), ['name' => 'fir'], 200);
$addressesStep($addressesMona, 'platform.domain', 'PUT', $platform($fir, '/domain'), ['host' => 'shop.fir.example.org'], 200);
$addressesStep($addressesMona, 'platform.domain.unknown', 'PUT', $platform($fixture('0ff'), '/domain'), ['host' => 'shop.fir.example.org'], 404);
$addressesStep($addressesMona, 'platform.check', 'POST', $platform((string) $plain->uuid, '/'.$fixture('019').'/check'), null, 200);
$addressesStep($addressesMona, 'platform.check.unknown', 'POST', $platform((string) $plain->uuid, '/'.$fixture('0ff').'/check'), null, 404);
$addressesStep($addressesMona, 'platform.destroy', 'DELETE', $platform((string) $plain->uuid, '/'.$fixture('019')), null, 204);
$addressesStep($addressesMona, 'platform.destroy.again', 'DELETE', $platform((string) $plain->uuid, '/'.$fixture('019')), null, 404);
Carbon\Carbon::setTestNow();

// A new address's UUID and claim token are the request's own: a fixture's token is
// one letter twenty times.
foreach ($addressesOrder as $name) {
    $data = $examples[$name]['response']['body']->data ?? null;
    if (! is_object($data) || ! isset($data->uuid)) {
        continue;
    }
    $patterned = [];
    if (! str_starts_with((string) $data->uuid, '00000000-0000-4000-8000-000000985')) {
        $patterned['data.uuid'] = '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
    }
    if (isset($data->record->value) && preg_match('/^c-(.)\1{19}\./', (string) $data->record->value) !== 1) {
        $patterned['data.record.value'] = '^c-[0-9a-f]{20}\.portal\.example\.test$';
    }
    if ($patterned !== []) {
        $examples[$name]['patterned'] = $patterned;
    }
}

$addressesEffects = <<<'SQL'
    select json_build_object(
        'addresses', (select json_agg(json_build_object('host', a.host, 'kind', a.kind, 'state', a.state, 'account', ac.name,
            'fixture', a.id between 985000 and 985999, 'token', case when a.claim_token ~ '^(.)\1{19}$' then a.claim_token else length(a.claim_token)::text end,
            'claimed_by', a.claimed_by, 'suspended_by', a.suspended_by, 'claimed_at', a.claimed_at, 'activated_at', a.activated_at,
            'last_checked_at', a.last_checked_at, 'last_reachable_at', a.last_reachable_at, 'failed_checks', a.failed_checks,
            'unreachable_since', a.unreachable_since, 'suspended_at', a.suspended_at, 'released_at', a.released_at,
            'redirect_to', (select r.host from public.portal_addresses r where r.id = a.redirect_to_id),
            'certificate_expires_at', a.certificate_expires_at, 'certificate_checked_at', a.certificate_checked_at,
            'allowance_off_since', a.allowance_off_since, 'created_at', case when a.id between 985000 and 985999 then null else a.created_at end,
            'updated_at', a.updated_at) order by a.host)
            from public.portal_addresses a left join public.billing_accounts ac on ac.id = a.billing_account_id
            where a.id between 985000 and 985999 or a.billing_account_id between 985000 and 985999
                or a.billing_account_id = (select id from public.billing_accounts where name = 'Beacon Holdings')),
        'notices', (select count(*) from public.billing_notices where kind like 'address_%'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb, 'created_at', l.created_at) order by l.id)
            from public.activity_log l where l.event like 'portal_address.%')
    )::text as effects
    SQL;
$examples['addresses.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $addressesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($addressesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['addresses.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $addressesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$addressesEnv(['PORTAL_ADDRESSES' => 'off', 'PORTAL_ADDRESSES_DOMAIN' => '', 'PORTAL_ADDRESSES_DNS_CHECK' => 'on']);
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.portal_addresses where id between 985000 and 985999 or billing_account_id between 985000 and 985999
        or billing_account_id = (select id from public.billing_accounts where name = 'Beacon Holdings');
    delete from public.activity_log where event like 'portal_address.%';
    delete from public.billing_notices where kind like 'address_%';
    delete from public.billing_account_owners where billing_account_id between 985000 and 985999
        or (billing_account_id = (select id from public.billing_accounts where name = 'Beacon Holdings')
            and user_id = (select id from public.users where email = 'admin@example.test'));
    delete from public.billing_allowance_overrides where billing_account_id between 985000 and 985999;
    delete from public.billing_accounts where id between 985000 and 985999;
    SQL);
DB::table('cache')->where('key', 'like', '%portal-address%')->delete();
foreach (['admin@example.test', 'viewer@example.test', 'manager@example.test', 'staff@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
