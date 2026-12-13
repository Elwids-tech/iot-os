<?php

declare(strict_types=1);

/*
 * What an owner sees and does with the billing accounts they own (spec 041, Part 13f;
 * spec 023 US3, spec 029 FR-030 to FR-049). Run by record-examples.php, in its scope.
 *
 * Asha owns Acme Group, Owned Extra and Owned Roomy. Owned Extra is on Tiny (with prices), allows one
 * organization and has one, a saved card, and three invoices: October issued with a
 * credit note and three payments (one still processing), November issued and paid with
 * no stored account details, December a draft. Not Yours has an issued invoice Asha may
 * not see. Owned Roomy allows any number of organizations; Asha adds two to it. Everything is removed at the end.
 */

use Illuminate\Support\Facades\DB;

$billingSQL('owned-billing.setup', <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
        manager bigint := (select id from public.users where email = 'manager@example.test');
    begin
        insert into public.billing_accounts (id, uuid, name, contact_email, billing_address, tax_number, pm_type, pm_last_four, pm_expires, past_due_since, created_at, updated_at) values
            (9851, '0b1a0000-0000-4000-8000-000000009851', 'Owned Extra', 'extra@example.test', '1 Extra Road', 'TX-9851', 'visa', '4242', '2030-04', '2026-11-20 00:00:00+00', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9852, '0b1a0000-0000-4000-8000-000000009852', 'Not Yours', null, null, null, null, null, null, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9853, '0b1a0000-0000-4000-8000-000000009858', 'Owned Roomy', null, null, null, null, null, null, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values
            (9851, asha, null, '2026-01-02 09:00:00+00'), (9853, asha, null, '2026-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9851, '0b1a0000-0000-4000-8000-000000009853', 'Tiny Owned', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00');
        insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (9851, 'alerts', 50), (9851, 'devices', 2);
        insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at) values
            (9851, '2026-01-01', 1500, 10, 200, 1000000, '2026-01-03 10:00:00+00');
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at) values
            ('0b1a0000-0000-4000-8000-000000009854', 9851, 9851, 'paid', '2026-01-05 08:00:00+00');
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at) values
            (9851, 'organizations', 1, 'One only', '2026-01-05 08:00:00+00'), (9853, 'organizations', null, 'Any number', '2026-01-05 08:00:00+00');
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at) values
            (9851, '0b1a0000-0000-4000-8000-000000009855', 'Extra Works', 'extra-works', 9851, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9852, '0b1a0000-0000-4000-8000-000000009856', 'Elsewhere Works', 'elsewhere-works', 9852, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.organization_user (organization_id, user_id) values (9851, asha);
        insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, usage_incomplete, draft_note, currency, operator_details, account_details,
                tax_rate_name, tax_basis_points, subtotal, tax, total, credit_applied, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at) values
            (9851, '0b1a0000-0000-4000-8000-000000009861', 9851, '2026-10-01', 'issued', 'INV-9851', true, 'Early for audit', 'USD',
                '{"legal_name": "Operator Ltd", "address": "9 Main St/Unit 2", "tax_registration_number": "OP-1", "invoice_footer": "Thanks — paid in 30 days"}',
                '{"name": "Owned Extra", "contact_email": "extra@example.test", "billing_address": "1 Extra Road", "tax_number": "TX-9851"}',
                'GST', 1000, 2050, 205, 2255, 100, 2155, '2026-11-30 00:00:00+00', 'pending', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00'),
            (9852, '0b1a0000-0000-4000-8000-000000009862', 9851, '2026-11-01', 'issued', 'INV-9852', false, null, 'USD', null, null,
                null, null, 1500, 0, 1500, 0, 1500, '2026-12-31 00:00:00+00', 'paid', '2026-12-01 01:00:00+00', '2026-12-02 09:30:00+00', '2026-12-01 01:00:00+00', '2026-12-02 09:30:00+00'),
            (9853, '0b1a0000-0000-4000-8000-000000009863', 9851, '2026-12-01', 'draft', null, false, null, 'USD', null, null,
                null, null, 1500, 0, 1500, 0, 1500, null, 'pending', '2026-12-10 01:00:00+00', null, '2026-12-10 01:00:00+00', '2026-12-10 01:00:00+00'),
            (9854, '0b1a0000-0000-4000-8000-000000009864', 9852, '2026-10-01', 'issued', 'INV-9854', false, null, 'USD', null, null,
                null, null, 900, 0, 900, 0, 900, '2026-11-30 00:00:00+00', 'pending', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00');
        insert into public.billing_invoice_lines (id, invoice_id, position, kind, description, quantity, unit_price, amount, period_start, period_end, note) values
            (985101, 9851, 1, 'base_price', 'Tiny Owned, October 2026', 1, 1500, 1500, '2026-10-01', '2026-10-31', 'Full month'),
            (985102, 9851, 2, 'alert_overage', 'Alerts over 50, "extra"', 2.5, 10, 25, null, null, null),
            (985103, 9851, 3, 'adjustment', '=Goodwill, sorry', 1, null, 525, null, null, 'Asked by support'),
            (985104, 9851, 4, 'credit', 'Credit from CN-0001', 1, null, -100, null, null, null),
            (985105, 9852, 1, 'base_price', 'Tiny Owned, November 2026', 1, 1500, 1500, '2026-11-01', '2026-11-30', null),
            (985106, 9854, 1, 'base_price', 'Somewhere else', 1, 900, 900, null, null, null);
        insert into public.billing_invoice_usage (invoice_id, organization_uuid, organization_name, kind, count) values
            (9851, '0b1a0000-0000-4000-8000-000000009855', 'Extra Works', 'data_points', 120000),
            (9851, '0b1a0000-0000-4000-8000-000000009855', 'Extra Works', 'alerts', 52),
            (9851, '0b1a0000-0000-4000-8000-000000009857', '+Gone Works', 'alerts', 3);
        insert into public.billing_credit_notes (id, uuid, invoice_id, number, amount, applied, reason, issued_by, issued_at) values
            (9851, '0b1a0000-0000-4000-8000-000000009871', 9851, 'CN-9851', 300, 200, 'Outage on "the" 3rd, sorry', null, '2026-11-10 10:00:00+00'),
            (9852, '0b1a0000-0000-4000-8000-000000009872', 9852, 'CN-9852', 100, 100, 'Rounding', null, '2026-12-05 10:00:00+00'),
            (9853, '0b1a0000-0000-4000-8000-000000009873', 9854, 'CN-9853', 50, 50, 'Not yours', null, '2026-12-05 10:00:00+00');
        insert into public.billing_payments (uuid, invoice_id, amount, method, attempt, status, failure_reason, note, status_at, created_at, updated_at) values
            ('0b1a0000-0000-4000-8000-000000009881', 9851, 500, 'card', 1, 'failed', 'Card declined', null, '2026-11-15 10:00:00+00', '2026-11-15 09:00:00+00', '2026-11-15 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000009882', 9851, 400, 'outside', 0, 'succeeded', null, 'Wire, ref 77', '2026-11-16 10:00:00+00', '2026-11-16 09:00:00+00', '2026-11-16 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000009883', 9851, 300, 'checkout', 1, 'pending', null, null, '2026-11-17 10:00:00+00', '2026-11-17 09:00:00+00', '2026-11-17 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000009884', 9852, 1500, 'card', 1, 'succeeded', null, null, '2026-12-02 10:00:00+00', '2026-12-02 09:00:00+00', '2026-12-02 10:00:00+00');
        insert into public.activity_log (id, log_name, description, event, subject_uuid, causer_type, causer_id, properties, created_at, updated_at) values
            (9985101, 'default', 'billing_invoice.drafted', 'billing_invoice.drafted', '0b1a0000-0000-4000-8000-000000009861', null, null,
                '{"month": "2026-10", "note": "Early for audit"}', '2026-11-01 01:00:00+00', '2026-11-01 01:00:00+00'),
            (9985102, 'default', 'billing_invoice.adjusted', 'billing_invoice.adjusted', '0b1a0000-0000-4000-8000-000000009861', 'App\Domain\Shared\Models\User', manager,
                '{"change": "adjustment_added", "description": "=Goodwill, sorry", "amount": 525, "note": "Asked by support"}', '2026-11-01 05:00:00+00', '2026-11-01 05:00:00+00'),
            (9985103, 'default', 'billing_invoice.adjusted', 'billing_invoice.adjusted', '0b1a0000-0000-4000-8000-000000009861', 'App\Domain\Shared\Models\User', manager,
                '{"change": "recalculated"}', '2026-11-01 06:00:00+00', '2026-11-01 06:00:00+00'),
            (9985104, 'default', 'billing_invoice.issued', 'billing_invoice.issued', '0b1a0000-0000-4000-8000-000000009861', 'App\Domain\Shared\Models\User', manager,
                '{"number": "INV-9851", "amount": "2155"}', '2026-11-02 09:30:00+00', '2026-11-02 09:30:00+00'),
            (9985105, 'default', 'billing_credit_note.issued', 'billing_credit_note.issued', '0b1a0000-0000-4000-8000-000000009871', 'App\Domain\Shared\Models\User', manager,
                '{"amount": 300, "reason": "Outage"}', '2026-11-10 10:00:00+00', '2026-11-10 10:00:00+00'),
            (9985106, 'default', 'billing_invoice.payment_failed', 'billing_invoice.payment_failed', '0b1a0000-0000-4000-8000-000000009861', null, null,
                '{"amount": 500.0, "reason": "Card declined"}', '2026-11-15 10:00:00+00', '2026-11-15 10:00:00+00'),
            (9985107, 'default', 'billing_invoice.overpaid', 'billing_invoice.overpaid', '0b1a0000-0000-4000-8000-000000009861', null, null,
                '{"received": 9999, "note": true}', '2026-11-15 10:00:00+00', '2026-11-15 10:00:00+00'),
            (9985108, 'default', 'billing_invoice.issued', 'billing_invoice.issued', '0b1a0000-0000-4000-8000-000000009862', null, null,
                '{"number": "INV-9852"}', '2026-12-02 09:30:00+00', '2026-12-02 09:30:00+00');
    end
    $$
    SQL);
[$ownedGuest, $ownedAsha, $ownedMona] = $billingPeople('owned-billing');
$ownedStep = static fn (string $name, object $session, string $method, string $path, ?array $body, int $status) => $billingStep('owned-billing', $name, $session, $method, $path, $body, $status);
$ownedExtra = '/api/v1/billing-accounts/0b1a0000-0000-4000-8000-000000009851';
$ownedOther = '/api/v1/billing-accounts/0b1a0000-0000-4000-8000-000000009852';

$ownedStep('owned-billing.index.guest', $ownedGuest, 'GET', '/api/v1/billing-accounts', null, 401);
$ownedStep('owned-billing.index.admin', $ownedAsha, 'GET', '/api/v1/billing-accounts', null, 200);
$ownedStep('owned-billing.index.manager', $ownedMona, 'GET', '/api/v1/billing-accounts', null, 200);

$ownedStep('owned-billing.invoices.guest', $ownedGuest, 'GET', $ownedExtra.'/invoices', null, 401);
$ownedStep('owned-billing.invoices.admin', $ownedAsha, 'GET', $ownedExtra.'/invoices', null, 200);
$ownedStep('owned-billing.invoices.admin.other', $ownedAsha, 'GET', $ownedOther.'/invoices', null, 404);
$ownedStep('owned-billing.invoices.admin.garbage', $ownedAsha, 'GET', '/api/v1/billing-accounts/nope/invoices', null, 404);
$ownedStep('owned-billing.invoices.manager', $ownedMona, 'GET', $ownedExtra.'/invoices', null, 404);
$ownedStep('owned-billing.invoice.admin', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009861', null, 200);
$ownedStep('owned-billing.invoice.admin.live-details', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009862', null, 200);
$ownedStep('owned-billing.invoice.admin.draft', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009863', null, 404);
$ownedStep('owned-billing.invoice.admin.elsewhere', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009864', null, 404);
$ownedStep('owned-billing.invoice.admin.garbage', $ownedAsha, 'GET', $ownedExtra.'/invoices/nope', null, 404);
$ownedStep('owned-billing.invoice.admin.other', $ownedAsha, 'GET', $ownedOther.'/invoices/0b1a0000-0000-4000-8000-000000009864', null, 404);
$ownedStep('owned-billing.csv.admin', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009861.csv', null, 200);
$ownedStep('owned-billing.csv.admin.paid', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009862.csv', null, 200);
$ownedStep('owned-billing.csv.admin.draft', $ownedAsha, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009863.csv', null, 404);
$ownedStep('owned-billing.csv.guest', $ownedGuest, 'GET', $ownedExtra.'/invoices/0b1a0000-0000-4000-8000-000000009861.csv', null, 401);
$ownedStep('owned-billing.credit-note-csv.admin', $ownedAsha, 'GET', $ownedExtra.'/credit-notes/0b1a0000-0000-4000-8000-000000009871.csv', null, 200);
$ownedStep('owned-billing.credit-note-csv.admin.elsewhere', $ownedAsha, 'GET', $ownedExtra.'/credit-notes/0b1a0000-0000-4000-8000-000000009873.csv', null, 404);
$ownedStep('owned-billing.credit-note-csv.admin.garbage', $ownedAsha, 'GET', $ownedExtra.'/credit-notes/nope.csv', null, 404);

$ownedOrganizations = '/api/v1/billing-accounts/0b1a0000-0000-4000-8000-000000009858/organizations';
$ownedStep('owned-billing.organizations.guest', $ownedGuest, 'POST', $ownedOrganizations, ['name' => 'Nope'], 401);
foreach ([
    'empty' => [],
    'types' => ['name' => ['x'], 'slug' => 12],
    'long' => ['name' => str_repeat('n', 256), 'slug' => str_repeat('s', 256).' x'],
    'taken' => ['name' => 'Taken', 'slug' => 'acme-manufacturing'],
] as $case => $body) {
    $ownedStep("owned-billing.organizations.admin.check.{$case}", $ownedAsha, 'POST', $ownedOrganizations, $body, 422);
}
$ownedStep('owned-billing.organizations.admin.other', $ownedAsha, 'POST', $ownedOther.'/organizations', ['name' => 'Sneaky'], 404);
$ownedStep('owned-billing.organizations.admin.garbage', $ownedAsha, 'POST', '/api/v1/billing-accounts/nope/organizations', ['name' => 'Sneaky'], 404);
$ownedStep('owned-billing.organizations.admin.full', $ownedAsha, 'POST', $ownedExtra.'/organizations', ['name' => 'One Too Many'], 422);
$ownedStep('owned-billing.organizations.manager', $ownedMona, 'POST', $ownedOrganizations, ['name' => 'Not Mona'], 404);
$ownedStep('owned-billing.organizations.admin.free-slug', $ownedAsha, 'POST', $ownedOrganizations, ['name' => 'Acme Manufacturing', 'slug' => ''], 201);
$ownedStep('owned-billing.organizations.admin.slug', $ownedAsha, 'POST', $ownedOrganizations, ['name' => 'Owned New Works', 'slug' => 'owned_new-works'], 201);
$adminInvoices = '/api/v1/admin/billing/invoices';
$ownedStep('owned-billing.platform.guest', $ownedGuest, 'GET', $adminInvoices, null, 401);
$ownedStep('owned-billing.platform.admin', $ownedAsha, 'GET', $adminInvoices.'?status=nope', null, 403);
$ownedStep('owned-billing.platform.check', $ownedMona, 'GET', $adminInvoices.'?status=nope&month=2026-1&account=x&payment_status=gone&unpaid=maybe', null, 422);
foreach ([
    'all' => '?per_page=2',
    'page' => '?per_page=2&page=2&status=issued',
    'drafts' => '?status=draft&account=0b1a0000-0000-4000-8000-000000009851',
    'month' => '?month=2026-10&account=0b1a0000-0000-4000-8000-000000009851',
    'paid' => '?payment_status=paid',
    'unpaid' => '?unpaid=1&month=2026-10',
] as $case => $query) {
    $ownedStep("owned-billing.platform.{$case}", $ownedMona, 'GET', $adminInvoices.$query, null, 200);
}
$ownedStep('owned-billing.platform.waiting.admin', $ownedAsha, 'GET', $adminInvoices.'/waiting', null, 403);
$ownedStep('owned-billing.platform.waiting.check', $ownedMona, 'GET', $adminInvoices.'/waiting?month=13', null, 422);
$ownedStep('owned-billing.platform.waiting.month', $ownedMona, 'GET', $adminInvoices.'/waiting?month=2026-11', null, 200);
$ownedStep('owned-billing.platform.waiting.future', $ownedMona, 'GET', $adminInvoices.'/waiting?month=2099-01', null, 200);
$ownedStep('owned-billing.platform.show', $ownedMona, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009861', null, 200);
$ownedStep('owned-billing.platform.show.draft', $ownedMona, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009863', null, 200);
$ownedStep('owned-billing.platform.show.admin', $ownedAsha, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009861', null, 403);
$ownedStep('owned-billing.platform.show.unknown', $ownedMona, 'GET', $adminInvoices.'/'.BILLING_NOBODY, null, 404);
$ownedStep('owned-billing.platform.show.unknown.admin', $ownedAsha, 'GET', $adminInvoices.'/'.BILLING_NOBODY, null, 404);
$ownedStep('owned-billing.platform.show.garbage', $ownedMona, 'GET', $adminInvoices.'/nope', null, 404);
$ownedStep('owned-billing.platform.csv', $ownedMona, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009861.csv', null, 200);
$ownedStep('owned-billing.platform.csv.draft', $ownedMona, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009863.csv', null, 200);
$ownedStep('owned-billing.platform.csv.admin', $ownedAsha, 'GET', $adminInvoices.'/0b1a0000-0000-4000-8000-000000009861.csv', null, 403);
$ownedStep('owned-billing.platform.csv.unknown', $ownedMona, 'GET', $adminInvoices.'/'.BILLING_NOBODY.'.csv', null, 404);
$ownedStep('owned-billing.platform.credit-note-csv', $ownedMona, 'GET', '/api/v1/admin/billing/credit-notes/0b1a0000-0000-4000-8000-000000009873.csv', null, 200);
$ownedStep('owned-billing.platform.credit-note-csv.admin', $ownedAsha, 'GET', '/api/v1/admin/billing/credit-notes/0b1a0000-0000-4000-8000-000000009873.csv', null, 403);
$ownedStep('owned-billing.platform.credit-note-csv.unknown', $ownedMona, 'GET', '/api/v1/admin/billing/credit-notes/'.BILLING_NOBODY.'.csv', null, 404);
$billingEffects('owned-billing.effects', <<<'SQL'
    select json_build_object(
        'organizations', (select json_agg(json_build_object('name', o.name, 'slug', o.slug, 'account', (select name from public.billing_accounts where id = o.billing_account_id),
            'members', (select json_agg(u.email order by u.email) from public.organization_user ou join public.users u on u.id = ou.user_id where ou.organization_id = o.id),
            'roles', (select json_agg(json_build_object('name', r.name, 'display', r.display_name, 'default', r.is_default,
                'permissions', (select count(*) from public.role_has_permissions rp where rp.role_id = r.id),
                'holders', (select json_agg(u.email order by u.email) from public.model_has_roles mr join public.users u on u.id = mr.model_id where mr.role_id = r.id))
                order by r.name) from public.roles r where r.organization_id = o.id),
            'assignments', (select json_agg(json_build_object('account', (select name from public.billing_accounts where id = a.billing_account_id),
                'name', a.organization_name, 'by', (select email from public.users where id = a.assigned_by), 'same_instant', a.started_at = o.created_at))
                from public.billing_account_assignments a where a.organization_id = o.id))
            order by o.slug) from public.organizations o where o.slug in ('acme-manufacturing-2', 'owned_new-works')),
        'events', (select coalesce(json_agg(json_build_object('action', event, 'by', (select email from public.users where id = causer_id),
            'organization', (select slug from public.organizations where id = organization_id), 'details', properties) order by id), '[]')
            from public.activity_log where organization_id in (select id from public.organizations where slug in ('acme-manufacturing-2', 'owned_new-works')))
    )::text as effects
    SQL);
$billingKeepOrder('owned-billing');
DB::unprepared(<<<'SQL'
    do $$
    declare
        made bigint[] := array(select id from public.organizations where slug in ('acme-manufacturing-2', 'owned_new-works'));
    begin
        delete from public.activity_log where organization_id = any(made);
        delete from public.model_has_roles where organization_id = any(made);
        delete from public.role_has_permissions where role_id in (select id from public.roles where organization_id = any(made));
        delete from public.roles where organization_id = any(made);
        delete from public.organization_user where organization_id = any(made) or organization_id in (9851, 9852);
        delete from public.billing_account_assignments where organization_id = any(made) or organization_id in (9851, 9852);
        delete from public.organizations where id = any(made) or id in (9851, 9852);
        delete from public.activity_log where id between 9985101 and 9985108;
        delete from public.billing_payments where invoice_id between 9851 and 9854;
        delete from public.billing_credit_notes where invoice_id between 9851 and 9854;
        delete from public.billing_invoice_usage where invoice_id between 9851 and 9854;
        delete from public.billing_invoice_lines where invoice_id between 9851 and 9854;
        delete from public.billing_invoices where id between 9851 and 9854;
        delete from public.billing_allowance_overrides where billing_account_id in (9851, 9853);
        delete from public.billing_plan_assignments where billing_plan_id = 9851;
        delete from public.billing_plan_prices where billing_plan_id = 9851;
        delete from public.billing_plan_allowances where billing_plan_id = 9851;
        delete from public.billing_plans where id = 9851;
        delete from public.billing_account_owners where billing_account_id in (9851, 9852, 9853);
        delete from public.billing_accounts where id in (9851, 9852, 9853);
    end
    $$
    SQL);
