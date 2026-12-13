<?php

declare(strict_types=1);

/*
 * What platform staff change on a billing account (spec 041, Part 13d; spec 028 US2,
 * 029 US4 and US6): its plan, allowance and price overrides, and billing details. Run
 * by record-examples.php, in its scope, after the billing catalog's sections.
 *
 * Acme Group, whose owner is Asha, is on a trial of Scale (365 days, 50 devices) with
 * four devices holding a place. Moving it to Short (30 days, 3 devices) ends the trial
 * and shortens both organizations' retention: she hears of the trial, each reduction
 * and the device limit, once the change commits. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;

// Only this section's emails are sent below.
$billingChangesJobsBefore = (int) DB::table('jobs')->where('queue', 'alerts')->max('id');
// Acme Group's own overrides (its brand is switched on), put back at the end.
$changesOverridesBefore = DB::table('billing_allowance_overrides')
    ->where('billing_account_id', DB::table('organizations')->where('slug', 'acme-manufacturing')->value('billing_account_id'))
    ->get()->map(fn ($row): array => (array) $row)->all();

$billingSQL('billing-changes.setup', <<<'SQL'
    do $$
    declare
        acme_group bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
    begin
        insert into public.billing_tax_rates (id, uuid, name, basis_points, archived_at, created_at, updated_at) values
            (9631, '0b1a0000-0000-4000-8000-000000009631', 'VAT', 1500, null, '2026-01-02 10:00:00+00', '2026-01-02 10:00:00+00'),
            (9632, '0b1a0000-0000-4000-8000-000000009632', 'Old VAT', 1200, '2026-01-03 10:00:00+00', '2026-01-02 10:00:00+00', '2026-01-03 10:00:00+00');
        insert into public.billing_accounts (id, uuid, name, contact_email, notes, created_at, updated_at, billing_address, tax_number, billing_tax_rate_id) values
            (9601, '0b1a0000-0000-4000-8000-000000009601', 'Cobalt Partners', null, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', 'Old Road', 'CB-1', 9632);
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9621, '0b1a0000-0000-4000-8000-000000009621', 'Scale', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            (9622, '0b1a0000-0000-4000-8000-000000009622', 'Short', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            (9623, '0b1a0000-0000-4000-8000-000000009623', 'Retired', null, '2026-02-01 00:00:00+00', '2026-01-03 10:00:00+00', '2026-02-01 00:00:00+00');
        insert into public.billing_plan_allowances (billing_plan_id, kind, value) values
            (9621, 'devices', 50), (9621, 'retention_days', 365), (9622, 'devices', 3), (9622, 'retention_days', 30), (9622, 'alerts', 10);
        insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at) values
            (9621, '2026-01-01', 9900, 3, 100, 1000000, '2026-01-03 10:00:00+00');
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at, end_reason, trial_ends_at) values
            ('0b1a0000-0000-4000-8000-000000009641', acme_group, 9621, 'trial', '2026-01-05 08:00:00+00', null, null, '2027-06-01 00:00:00+00');
        -- Trials (spec 029 US8): Dune pays for Scale, Ember's trial of Short ended without a card,
        -- Fjord's trial of Scale has a card saved and Grove's has none. Asha owns all four.
        insert into public.billing_accounts (id, uuid, name, created_at, updated_at, pm_type, pm_last_four, pm_saved_at) values
            (9602, '0b1a0000-0000-4000-8000-000000009602', 'Dune Trading', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', null, null, null),
            (9603, '0b1a0000-0000-4000-8000-000000009603', 'Ember Ltd', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', null, null, null),
            (9604, '0b1a0000-0000-4000-8000-000000009604', 'Fjord AS', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', 'visa', '4242', '2026-01-03 09:00:00+00'),
            (9605, '0b1a0000-0000-4000-8000-000000009605', 'Grove Farms', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', null, null, null);
        insert into public.billing_account_owners (billing_account_id, user_id, created_at)
            select account, (select id from public.users where email = 'admin@example.test'), '2026-01-02 09:00:00+00'
            from unnest(array[9602, 9603, 9604, 9605]) account;
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at, end_reason, trial_ends_at) values
            ('0b1a0000-0000-4000-8000-000000009642', 9602, 9621, 'paid', '2026-01-05 08:00:00+00', null, null, null),
            ('0b1a0000-0000-4000-8000-000000009643', 9603, 9622, 'trial_unpaid', '2026-01-05 08:00:00+00', null, null, null),
            ('0b1a0000-0000-4000-8000-000000009644', 9604, 9621, 'trial', '2026-01-05 08:00:00+00', null, null, '2027-06-01 00:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000009645', 9605, 9622, 'trial', '2026-01-05 08:00:00+00', null, null, null);
        update public.devices set limit_place_at = '2026-01-05 08:00:00+00' where id in (select device.id from public.devices device
            join public.organizations organization on organization.id = device.organization_id
            where organization.billing_account_id = acme_group order by device.id limit 4);
    end
    $$
    SQL);
$changesAcme = (string) DB::table('billing_accounts')->where('id', DB::table('organizations')->where('slug', 'acme-manufacturing')->value('billing_account_id'))->value('uuid');
$changesCobalt = '0b1a0000-0000-4000-8000-000000009601';
$changesAccount = static fn (string $uuid, string $more): string => '/api/v1/admin/billing-accounts/'.$uuid.$more;
[, $changesAsha, $changesMona] = $billingPeople('billing-changes');
$changesScale = '0b1a0000-0000-4000-8000-000000009621';
$changesShort = '0b1a0000-0000-4000-8000-000000009622';
$changesPlan = $changesAccount($changesAcme, '/plan');
$billingStep('billing-changes', 'billing-changes.plan.admin', $changesAsha, 'PUT', $changesPlan, ['plan_uuid' => $changesShort], 403);
// The platform's permission is checked before the request's rules.
$billingStep('billing-changes', 'billing-changes.plan.admin.invalid', $changesAsha, 'PUT', $changesPlan, ['plan_uuid' => 'nope'], 403);
$billingStep('billing-changes', 'billing-changes.accounts.store.admin.invalid', $changesAsha, 'POST', '/api/v1/admin/billing-accounts', ['name' => ''], 403);
$billingStep('billing-changes', 'billing-changes.accounts.update.admin.invalid', $changesAsha, 'PATCH', $changesAccount($changesCobalt, ''), ['name' => ''], 403);
$billingStep('billing-changes', 'billing-changes.plan.unknown-account', $changesMona, 'PUT', $changesAccount(BILLING_NOBODY, '/plan'), ['plan_uuid' => $changesShort], 404);
foreach (['empty' => [], 'unknown' => ['plan_uuid' => BILLING_NOBODY], 'confirm' => ['plan_uuid' => $changesShort, 'confirm_retention' => 'maybe'],
    'archived' => ['plan_uuid' => '0b1a0000-0000-4000-8000-000000009623']] as $case => $body) {
    $billingStep('billing-changes', "billing-changes.plan.check.{$case}", $changesMona, 'PUT', $changesPlan, $body, 422);
}
$billingStep('billing-changes', 'billing-changes.plan.shorter', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => $changesShort], 409);
$billingStep('billing-changes', 'billing-changes.plan.confirmed', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => $changesShort, 'confirm_retention' => true], 200);
$billingStep('billing-changes', 'billing-changes.plan.same', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => $changesShort], 200);
$billingStep('billing-changes', 'billing-changes.plan.longer', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => $changesScale], 200);
$billingStep('billing-changes', 'billing-changes.plan.removed', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => null], 200);
$billingStep('billing-changes', 'billing-changes.plan.removed.again', $changesMona, 'PUT', $changesPlan, ['plan_uuid' => null], 200);
$changesAllowance = static fn (string $kind, string $uuid = '') => $changesAccount($uuid === '' ? $changesAcme : $uuid, '/allowances/'.$kind);
foreach ([
    'empty' => ['devices', []], 'switch' => ['branding', ['value' => 2, 'note' => 'On']], 'switch.null' => ['custom_domain', ['value' => null, 'note' => 'On']],
    'retention' => ['retention_days', ['value' => null, 'note' => 'Forever']], 'retention.zero' => ['retention_days', ['value' => 0, 'note' => 'None']],
    'organizations' => ['organizations', ['value' => 200000, 'note' => 'Many']], 'negative' => ['alerts', ['value' => -1, 'note' => 'Less']],
    'text' => ['alerts', ['value' => 'many', 'note' => ['a']]], 'note' => ['alerts', ['value' => 5, 'note' => str_repeat('n', 1001)]],
] as $case => [$kind, $body]) {
    $billingStep('billing-changes', "billing-changes.allowances.check.{$case}", $changesMona, 'PUT', $changesAllowance($kind), $body, 422);
}
$billingStep('billing-changes', 'billing-changes.allowances.bogus', $changesMona, 'PUT', $changesAllowance('bogus'), ['value' => 1, 'note' => 'x'], 404);
$billingStep('billing-changes', 'billing-changes.allowances.admin', $changesAsha, 'PUT', $changesAllowance('alerts'), ['value' => 1, 'note' => 'x'], 403);
$billingStep('billing-changes', 'billing-changes.allowances.devices', $changesMona, 'PUT', $changesAllowance('devices'), ['value' => 2, 'note' => ' Tight '], 200);
$billingStep('billing-changes', 'billing-changes.allowances.retention', $changesMona, 'PUT', $changesAllowance('retention_days'), ['value' => 10, 'note' => 'Short'], 409);
$billingStep('billing-changes', 'billing-changes.allowances.retention.confirmed', $changesMona, 'PUT', $changesAllowance('retention_days'), ['value' => 10, 'note' => 'Short', 'confirm_retention' => 1], 200);
$billingStep('billing-changes', 'billing-changes.allowances.branding', $changesMona, 'PUT', $changesAllowance('branding'), ['value' => 1, 'note' => 'Agreed'], 200);
$billingStep('billing-changes', 'billing-changes.allowances.sms', $changesMona, 'PUT', $changesAllowance('sms'), ['value' => null, 'note' => 'Unlimited'], 200);
$billingStep('billing-changes', 'billing-changes.allowances.sms.again', $changesMona, 'PUT', $changesAllowance('sms'), ['value' => 40, 'note' => 'Fewer'], 200);
$billingStep('billing-changes', 'billing-changes.allowances.destroy.check', $changesMona, 'DELETE', $changesAllowance('devices').'?confirm_retention=maybe', null, 422);
$billingStep('billing-changes', 'billing-changes.allowances.destroy.admin', $changesAsha, 'DELETE', $changesAllowance('devices'), null, 403);
$billingStep('billing-changes', 'billing-changes.allowances.destroy', $changesMona, 'DELETE', $changesAllowance('devices'), null, 200);
$billingStep('billing-changes', 'billing-changes.allowances.destroy.again', $changesMona, 'DELETE', $changesAllowance('devices'), null, 200);
$billingStep('billing-changes', 'billing-changes.allowances.destroy.retention', $changesMona, 'DELETE', $changesAllowance('retention_days').'?confirm_retention=1', null, 200);
$changesPrice = static fn (string $kind) => $changesAccount($changesAcme, '/prices/'.$kind);
foreach (['empty' => [], 'text' => ['value' => 'x'], 'note' => ['value' => 5], 'big' => ['value' => 10000000000000, 'note' => 'Big'],
    'long' => ['value' => 5, 'note' => str_repeat('n', 1001)]] as $case => $body) {
    $billingStep('billing-changes', "billing-changes.prices.check.{$case}", $changesMona, 'PUT', $changesPrice('base_price'), $body, 422);
}
$billingStep('billing-changes', 'billing-changes.prices.bogus', $changesMona, 'PUT', $changesPrice('data_point_block_size'), ['value' => 1, 'note' => 'x'], 404);
$billingStep('billing-changes', 'billing-changes.prices.admin', $changesAsha, 'PUT', $changesPrice('base_price'), ['value' => 1, 'note' => 'x'], 403);
$billingStep('billing-changes', 'billing-changes.prices.base', $changesMona, 'PUT', $changesPrice('base_price'), ['value' => 4500, 'note' => 'Deal'], 200);
$billingStep('billing-changes', 'billing-changes.prices.base.again', $changesMona, 'PUT', $changesPrice('base_price'), ['value' => 4000, 'note' => 'Better deal'], 200);
$billingStep('billing-changes', 'billing-changes.prices.check.no-note', $changesMona, 'PUT', $changesPrice('alert_overage_price'), ['value' => 0, 'note' => null], 422);
$billingStep('billing-changes', 'billing-changes.prices.alerts', $changesMona, 'PUT', $changesPrice('alert_overage_price'), ['value' => 0, 'note' => 'Free alerts'], 200);
$billingStep('billing-changes', 'billing-changes.prices.base.removed', $changesMona, 'PUT', $changesPrice('base_price'), ['value' => null], 200);
$changesDetails = static fn (string $uuid) => $changesAccount($uuid, '/billing-details');
foreach (['empty' => [], 'unknown' => ['billing_address' => null, 'tax_number' => null, 'tax_rate_uuid' => BILLING_NOBODY],
    'long' => ['billing_address' => str_repeat('a', 2001), 'tax_number' => str_repeat('t', 65), 'tax_rate_uuid' => null],
    'archived' => ['billing_address' => null, 'tax_number' => null, 'tax_rate_uuid' => '0b1a0000-0000-4000-8000-000000009632']] as $case => $body) {
    $billingStep('billing-changes', "billing-changes.details.check.{$case}", $changesMona, 'PATCH', $changesDetails($changesAcme), $body, 422);
}
$billingStep('billing-changes', 'billing-changes.details.admin', $changesAsha, 'PATCH', $changesDetails($changesAcme), ['billing_address' => null, 'tax_number' => null, 'tax_rate_uuid' => null], 403);
$billingStep('billing-changes', 'billing-changes.details', $changesMona, 'PATCH', $changesDetails($changesAcme),
    ['billing_address' => "1 Acme Way\nExample City", 'tax_number' => ' AC-9 ', 'tax_rate_uuid' => '0b1a0000-0000-4000-8000-000000009631'], 200);
$billingStep('billing-changes', 'billing-changes.details.same', $changesMona, 'PATCH', $changesDetails($changesAcme),
    ['billing_address' => "1 Acme Way\nExample City", 'tax_number' => 'AC-9', 'tax_rate_uuid' => '0b1a0000-0000-4000-8000-000000009631'], 200);
$billingStep('billing-changes', 'billing-changes.details.keep-archived', $changesMona, 'PATCH', $changesDetails($changesCobalt),
    ['billing_address' => '', 'tax_number' => 'CB-2', 'tax_rate_uuid' => '0b1a0000-0000-4000-8000-000000009632'], 200);
$billingStep('billing-changes', 'billing-changes.details.cleared', $changesMona, 'PATCH', $changesDetails($changesCobalt),
    ['billing_address' => null, 'tax_number' => null, 'tax_rate_uuid' => null], 200);
$changesTrial = static fn (string $uuid, string $more = '') => $changesAccount($uuid, '/trial'.$more);
$changesDune = '0b1a0000-0000-4000-8000-000000009602';
$changesRetired = '0b1a0000-0000-4000-8000-000000009623';
$billingStep('billing-changes', 'billing-changes.trial.store.admin', $changesAsha, 'POST', $changesTrial($changesDune), ['ends_at' => null], 403);
$billingStep('billing-changes', 'billing-changes.trial.store.unknown', $changesMona, 'POST', $changesTrial(BILLING_NOBODY), ['ends_at' => null], 404);
foreach (['empty' => [], 'past' => ['ends_at' => '2020-01-01T00:00:00Z'], 'text' => ['ends_at' => 'soon', 'plan_uuid' => 'nope', 'confirm_retention' => 'maybe'],
    'plan' => ['ends_at' => null, 'plan_uuid' => BILLING_NOBODY]] as $case => $body) {
    $billingStep('billing-changes', "billing-changes.trial.store.check.{$case}", $changesMona, 'POST', $changesTrial($changesDune), $body, 422);
}
$billingStep('billing-changes', 'billing-changes.trial.store.no-plan', $changesMona, 'POST', $changesTrial($changesCobalt), ['ends_at' => null], 422);
$billingStep('billing-changes', 'billing-changes.trial.store.archived', $changesMona, 'POST', $changesTrial($changesCobalt), ['ends_at' => null, 'plan_uuid' => $changesRetired], 422);
$billingStep('billing-changes', 'billing-changes.trial.store', $changesMona, 'POST', $changesTrial($changesDune), ['ends_at' => '2027-03-01T00:00:00Z'], 200);
$billingStep('billing-changes', 'billing-changes.trial.store.again', $changesMona, 'POST', $changesTrial($changesDune), ['ends_at' => null], 409);
$billingStep('billing-changes', 'billing-changes.trial.store.unpaid', $changesMona, 'POST', $changesTrial('0b1a0000-0000-4000-8000-000000009603'),
    ['ends_at' => null, 'plan_uuid' => $changesScale], 200);
$billingStep('billing-changes', 'billing-changes.trial.update.admin', $changesAsha, 'PATCH', $changesTrial($changesDune), ['ends_at' => null], 403);
$billingStep('billing-changes', 'billing-changes.trial.update.none', $changesMona, 'PATCH', $changesTrial($changesCobalt), ['ends_at' => null], 409);
$billingStep('billing-changes', 'billing-changes.trial.update.check', $changesMona, 'PATCH', $changesTrial($changesDune), ['ends_at' => '2020-01-01'], 422);
$billingStep('billing-changes', 'billing-changes.trial.update.archived', $changesMona, 'PATCH', $changesTrial($changesDune), ['ends_at' => null, 'plan_uuid' => $changesRetired], 422);
$billingStep('billing-changes', 'billing-changes.trial.update', $changesMona, 'PATCH', $changesTrial($changesDune), ['ends_at' => '2027-04-01 12:00:00'], 200);
$billingStep('billing-changes', 'billing-changes.trial.update.same-plan', $changesMona, 'PATCH', $changesTrial($changesDune), ['ends_at' => '2027-05-01T00:00:00+02:00', 'plan_uuid' => $changesScale], 200);
$billingStep('billing-changes', 'billing-changes.trial.update.plan', $changesMona, 'PATCH', $changesTrial($changesDune), ['ends_at' => null, 'plan_uuid' => $changesShort], 200);
$billingStep('billing-changes', 'billing-changes.trial.end.admin', $changesAsha, 'POST', $changesTrial($changesDune, '/end'), null, 403);
$billingStep('billing-changes', 'billing-changes.trial.end.none', $changesMona, 'POST', $changesTrial($changesCobalt, '/end'), null, 409);
$billingStep('billing-changes', 'billing-changes.trial.end.card', $changesMona, 'POST', $changesTrial('0b1a0000-0000-4000-8000-000000009604', '/end'), null, 200);
$billingStep('billing-changes', 'billing-changes.trial.end.no-card', $changesMona, 'POST', $changesTrial('0b1a0000-0000-4000-8000-000000009605', '/end'), null, 200);
$billingStep('billing-changes', 'billing-changes.trial.convert.admin', $changesAsha, 'POST', $changesTrial($changesDune, '/convert'), null, 403);
$billingStep('billing-changes', 'billing-changes.trial.convert.none', $changesMona, 'POST', $changesTrial($changesCobalt, '/convert'), null, 409);
$billingStep('billing-changes', 'billing-changes.trial.convert', $changesMona, 'POST', $changesTrial($changesDune, '/convert'), null, 200);
$billingStep('billing-changes', 'billing-changes.trial.convert.unpaid', $changesMona, 'POST', $changesTrial('0b1a0000-0000-4000-8000-000000009605', '/convert'), null, 200);
$billingStep('billing-changes', 'billing-changes.trial.convert.again', $changesMona, 'POST', $changesTrial($changesDune, '/convert'), null, 409);
// The plan assignments a change opened have UUIDs of their own.
foreach ($billingOrders['billing-changes'] as $changesName) {
    $changesBody = $examples[$changesName]['response']['body'] ?? null;
    $changesMade = is_object($changesBody) ? ($changesBody->data->plan_assignment->uuid ?? null) : null;
    if (is_string($changesMade) && ! str_starts_with($changesMade, '0b1a0000-')) {
        $examples[$changesName]['generated'] = [...($examples[$changesName]['generated'] ?? []), 'data.plan_assignment.uuid'];
    }
}
$billingEffects('billing-changes.effects', <<<'SQL'
    select json_build_object(
        'assignments', (select coalesce(json_agg(json_build_object('plan', (select name from public.billing_plans where id = billing_plan_id), 'kind', kind,
            'ended', ended_at is not null, 'reason', end_reason, 'by', (select email from public.users where id = coalesce(ended_by, assigned_by)),
            'same_instant', ended_at is null or end_reason = 'removed' or exists (select 1 from public.billing_plan_assignments later where later.billing_account_id = a.billing_account_id and later.started_at = a.ended_at))
            order by started_at, id), '[]') from public.billing_plan_assignments a where billing_plan_id in (9621, 9622)),
        'allowances', (select coalesce(json_agg(json_build_object('kind', kind, 'value', value, 'note', note, 'by', (select email from public.users where id = set_by)) order by kind), '[]')
            from public.billing_allowance_overrides where billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')),
        'prices', (select coalesce(json_agg(json_build_object('price', price, 'next_month', effective_from = (date_trunc('month', now() at time zone 'UTC') + interval '1 month')::date,
            'value', value, 'note', note) order by price, effective_from), '[]')
            from public.billing_price_overrides where billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')),
        'details', (select json_agg(json_build_object('name', name, 'address', billing_address, 'tax_number', tax_number,
            'rate', (select name from public.billing_tax_rates where id = billing_tax_rate_id)) order by name) from public.billing_accounts where id = 9601
            or id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing')),
        'activity', (select coalesce(json_agg(json_build_object('event', event, 'subject_type', subject_type, 'subject', (select name from public.billing_accounts where uuid = subject_uuid),
            'causer', (select email from public.users where id = causer_id), 'properties', properties - 'at' - 'effective_from') order by id), '[]')
            from public.activity_log where event like 'billing_account.%'),
        'floors', (select coalesce(json_agg(json_build_object('organization', (select slug from public.organizations where id = organization_id), 'days', days,
            'reason', reason, 'until', until::date - current_date) order by days, (select slug from public.organizations where id = organization_id)), '[]')
            from public.telemetry_retention_floors),
        'notices', (select coalesce(json_agg(json_build_object('kind', kind, 'key', key) order by kind, key), '[]') from (select kind,
            regexp_replace(regexp_replace(regexp_replace(regexp_replace(key, ':floor:[0-9]+$', ':floor:'), ':[0-9]{4}-[0-9]{2}:', ':month:'), '^[0-9a-f-]{36}', '<uuid>'),
                '^trial:(?!0b1a0000)[0-9a-f-]{36}:', 'trial:<made>:') as key from public.billing_notices) notice),
        'trials', (select coalesce(json_agg(json_build_object('account', (select name from public.billing_accounts where id = billing_account_id),
            'plan', (select name from public.billing_plans where id = billing_plan_id), 'kind', kind, 'ended', ended_at is not null, 'reason', end_reason,
            'ends', trial_ends_at, 'assigned_by', (select email from public.users where id = assigned_by), 'ended_by', (select email from public.users where id = ended_by),
            'same_instant', ended_at is null or end_reason = 'removed' or exists (select 1 from public.billing_plan_assignments later where later.billing_account_id = a.billing_account_id and later.started_at = a.ended_at))
            order by billing_account_id, started_at, id), '[]') from public.billing_plan_assignments a where billing_account_id between 9602 and 9605),
        'peaks', (select coalesce(json_agg(peak order by billing_account_id), '[]') from public.billing_device_peaks)
    )::text as effects
    SQL);
$billingKeepOrder('billing-changes');
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
foreach (DB::table('jobs')->where('queue', 'alerts')->where('id', '>', $billingChangesJobsBefore)->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['billing-changes.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => app('mail.manager')->mailer('array')->getSymfonyTransport()->messages()
        ->map(function ($sent): array {
            $email = $sent->getOriginalMessage();

            return [
                'from' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getFrom()),
                'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getTo()),
                'subject' => $email->getSubject(),
                'text' => $email->getTextBody(),
            ];
        })->values()->all()]];
config(['mail.default' => 'log']);
app('mail.manager')->forgetMailers();
$changesAcmeId = (int) DB::table('organizations')->where('slug', 'acme-manufacturing')->value('billing_account_id');
DB::table('billing_plan_assignments')->whereIn('billing_plan_id', [9621, 9622, 9623])->delete();
DB::table('billing_plan_prices')->whereIn('billing_plan_id', [9621, 9622, 9623])->delete();
DB::table('billing_plans')->whereIn('id', [9621, 9622, 9623])->delete();
DB::table('billing_allowance_overrides')->where('billing_account_id', $changesAcmeId)->delete();
DB::table('billing_allowance_overrides')->insert($changesOverridesBefore);
DB::table('billing_price_overrides')->where('billing_account_id', $changesAcmeId)->delete();
DB::table('billing_accounts')->where('id', $changesAcmeId)->update(['billing_address' => null, 'tax_number' => null, 'billing_tax_rate_id' => null]);
DB::table('billing_plan_assignments')->whereBetween('billing_account_id', [9602, 9605])->delete();
DB::table('billing_account_owners')->whereBetween('billing_account_id', [9602, 9605])->delete();
DB::table('billing_accounts')->whereBetween('id', [9601, 9605])->delete();
DB::table('billing_tax_rates')->whereIn('id', [9631, 9632])->delete();
DB::table('devices')->where('limit_place_at', '2026-01-05 08:00:00+00')->update(['limit_place_at' => null]);
DB::table('telemetry_retention_floors')->delete();
DB::table('billing_device_peaks')->delete();
DB::table('billing_notices')->delete();
DB::table('activity_log')->where('event', 'like', 'billing_account.%')->delete();
DB::table('sessions')->whereIn('user_id', DB::table('users')->whereIn('email', ['admin@example.test', 'manager@example.test'])->select('id'))->delete();
