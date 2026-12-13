<?php

declare(strict_types=1);

/*
 * An account's monthly usage (spec 041, Part 13e; spec 028 FR-020 to FR-022, spec 029
 * FR-024): for platform staff in any month, for the account's owners, and an
 * organization's own share for its managers. Run by record-examples.php, in its scope.
 *
 * Acme Group, which Asha owns, is on Metered (100 alerts, 10 texts, 5 devices). This
 * month it sent 40 alerts and 3 texts and stored 2,000 data points; Acme Manufacturing's
 * share of the alerts is 25. Last month it went 20 alerts over and peaked at 4 devices.
 * The runtime last reported long ago, so the data points are stale. Ivory Ltd has no
 * owner. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;

$usageWatermarks = DB::table('billing_usage_watermarks')->get()->map(fn ($row): array => (array) $row)->all();
$billingSQL('billing-usage.setup', <<<'SQL'
    do $$
    declare
        acme_group bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
        this_month date := date_trunc('month', now() at time zone 'UTC')::date;
        last_month date := (date_trunc('month', now() at time zone 'UTC') - interval '1 month')::date;
    begin
        insert into public.billing_accounts (id, uuid, name, created_at, updated_at) values
            (9701, '0b1a0000-0000-4000-8000-000000009701', 'Ivory Ltd', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9721, '0b1a0000-0000-4000-8000-000000009721', 'Metered', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00');
        insert into public.billing_plan_allowances (billing_plan_id, kind, value) values
            (9721, 'alerts', 100), (9721, 'sms', 10), (9721, 'devices', 5), (9721, 'data_points', 1000000);
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at) values
            ('0b1a0000-0000-4000-8000-000000009731', acme_group, 9721, 'paid', '2026-01-05 08:00:00+00');
        insert into public.billing_usage (billing_account_id, kind, month, count, overage, updated_at) values
            (acme_group, 'alerts', this_month, 40, 0, '2026-01-05 08:00:00+00'),
            (acme_group, 'sms', this_month, 3, 0, '2026-01-05 08:00:00+00'),
            (acme_group, 'data_points', this_month, 2000, 0, '2026-01-05 08:00:00+00'),
            (acme_group, 'alerts', last_month, 120, 20, '2026-01-05 08:00:00+00'),
            (9701, 'alerts', this_month, 7, 0, '2026-01-05 08:00:00+00');
        insert into public.billing_usage_shares (billing_account_id, kind, month, organization_uuid, organization_id, organization_name, count)
            select acme_group, 'alerts', this_month, uuid, id, name, case when slug = 'acme-manufacturing' then 25 else 15 end
            from public.organizations where billing_account_id = acme_group;
        insert into public.billing_usage_shares (billing_account_id, kind, month, organization_uuid, organization_id, organization_name, count)
            select acme_group, 'sms', this_month, uuid, id, name, 3 from public.organizations where slug = 'acme-manufacturing';
        insert into public.billing_device_peaks (billing_account_id, month, peak) values (acme_group, last_month, 4);
        delete from public.billing_usage_watermarks;
        insert into public.billing_usage_watermarks (source, final_through, reported_at) values
            ('runtime', '2026-01-01 00:00:00+00', '2026-01-15 10:00:00+00');
    end
    $$
    SQL);
$usageAcme = (string) DB::table('billing_accounts')->where('id', DB::table('organizations')->where('slug', 'acme-manufacturing')->value('billing_account_id'))->value('uuid');
$usageAcmeOrganization = (string) DB::table('organizations')->where('slug', 'acme-manufacturing')->value('uuid');
$usageIvory = '0b1a0000-0000-4000-8000-000000009701';
$usageLastMonth = \Carbon\CarbonImmutable::now('UTC')->startOfMonth()->subMonthNoOverflow()->format('Y-m');
[$usageGuest, $usageAsha, $usageMona] = $billingPeople('billing-usage');
$usagePlatform = static fn (string $uuid, string $query = ''): string => '/api/v1/admin/billing-accounts/'.$uuid.'/usage'.$query;
$usageOwned = static fn (string $uuid, string $query = ''): string => '/api/v1/billing-accounts/'.$uuid.'/usage'.$query;
$billingStep('billing-usage', 'billing-usage.platform.guest', $usageGuest, 'GET', $usagePlatform($usageAcme), null, 401);
$billingStep('billing-usage', 'billing-usage.platform.admin', $usageAsha, 'GET', $usagePlatform($usageAcme), null, 403);
$billingStep('billing-usage', 'billing-usage.platform.admin.invalid', $usageAsha, 'GET', $usagePlatform($usageAcme, '?month=nope'), null, 403);
$billingStep('billing-usage', 'billing-usage.platform.unknown', $usageMona, 'GET', $usagePlatform(BILLING_NOBODY), null, 404);
foreach (['text' => '?month=nope', 'thirteen' => '?month=2026-13', 'day' => '?month=2026-01-01', 'list' => '?month[]=2026-01'] as $case => $query) {
    $billingStep('billing-usage', "billing-usage.platform.check.{$case}", $usageMona, 'GET', $usagePlatform($usageAcme, $query), null, 422);
}
$billingStep('billing-usage', 'billing-usage.platform', $usageMona, 'GET', $usagePlatform($usageAcme), null, 200);
$billingStep('billing-usage', 'billing-usage.platform.empty-month', $usageMona, 'GET', $usagePlatform($usageAcme, '?month='), null, 200);
$billingStep('billing-usage', 'billing-usage.platform.earlier', $usageMona, 'GET', $usagePlatform($usageAcme, '?month='.$usageLastMonth), null, 200);
$billingStep('billing-usage', 'billing-usage.platform.long-ago', $usageMona, 'GET', $usagePlatform($usageAcme, '?month=2020-02'), null, 200);
$billingStep('billing-usage', 'billing-usage.platform.ivory', $usageMona, 'GET', $usagePlatform($usageIvory), null, 200);
$billingStep('billing-usage', 'billing-usage.owned.guest', $usageGuest, 'GET', $usageOwned($usageAcme), null, 401);
$billingStep('billing-usage', 'billing-usage.owned.admin', $usageAsha, 'GET', $usageOwned($usageAcme), null, 200);
$billingStep('billing-usage', 'billing-usage.owned.admin.earlier', $usageAsha, 'GET', $usageOwned($usageAcme, '?month='.$usageLastMonth), null, 200);
$billingStep('billing-usage', 'billing-usage.owned.admin.check', $usageAsha, 'GET', $usageOwned($usageIvory, '?month=2026-1'), null, 422);
$billingStep('billing-usage', 'billing-usage.owned.admin.not-owner', $usageAsha, 'GET', $usageOwned($usageIvory), null, 404);
$billingStep('billing-usage', 'billing-usage.owned.admin.unknown', $usageAsha, 'GET', $usageOwned(BILLING_NOBODY), null, 404);
$billingStep('billing-usage', 'billing-usage.owned.not-owner', $usageMona, 'GET', $usageOwned($usageAcme), null, 404);
$billingStep('billing-usage', 'billing-usage.organization.guest', $usageGuest, 'GET', '/api/v1/organizations/'.$usageAcmeOrganization.'/usage', null, 401);
$billingStep('billing-usage', 'billing-usage.organization.admin', $usageAsha, 'GET', '/api/v1/organizations/'.$usageAcmeOrganization.'/usage', null, 200);
$billingEffects('billing-usage.effects', <<<'SQL'
    select json_build_object(
        'usage', (select count(*) from public.billing_usage),
        'peaks', (select count(*) from public.billing_device_peaks)
    )::text as effects
    SQL);
$billingKeepOrder('billing-usage');
DB::table('billing_plan_assignments')->where('billing_plan_id', 9721)->delete();
DB::table('billing_plans')->where('id', 9721)->delete();
DB::table('billing_usage_shares')->delete();
DB::table('billing_usage')->delete();
DB::table('billing_device_peaks')->delete();
DB::table('billing_accounts')->where('id', 9701)->delete();
DB::table('billing_usage_watermarks')->delete();
DB::table('billing_usage_watermarks')->insert($usageWatermarks);
DB::table('sessions')->whereIn('user_id', DB::table('users')->whereIn('email', ['admin@example.test', 'manager@example.test'])->select('id'))->delete();
