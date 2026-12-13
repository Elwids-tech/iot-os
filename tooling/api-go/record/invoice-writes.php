<?php

declare(strict_types=1);

/*
 * Platform staff drafting, recalculating and adjusting invoices, and recording a
 * payment made another way (spec 041, Part 13g; spec 029 FR-031 to FR-034, FR-044).
 * Run by record-examples.php, in its scope.
 *
 * Writes Works (owned by Asha, GST 10%) was on a trial of Mid Writes until noon on
 * 10 January 2026 and has paid for it since; January has overage on both and usage in
 * two organizations, and the account has credit left from an overpaid invoice.
 * February is a draft with a stale line and two adjustments, March a draft with one
 * line, December 2025 issued, unpaid and past its due date. Usage is final through
 * January. Everything is removed at the end.
 */

use Illuminate\Support\Facades\DB;

$writesWatermark = DB::table('billing_usage_watermarks')->where('source', 'runtime')->first();
$writesJobsBefore = (int) DB::table('jobs')->where('queue', 'alerts')->max('id');
$billingSQL('invoice-writes.setup', <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-02-01 00:00:00+00', '2026-02-01 00:05:00+00')
            on conflict (source) do update set final_through = excluded.final_through, reported_at = excluded.reported_at;
        insert into public.billing_tax_rates (id, uuid, name, basis_points, archived_at, created_at, updated_at) values
            (9861, '0b1a0000-0000-4000-8000-000000a86190', 'GST Writes', 1000, null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00');
        insert into public.billing_accounts (id, uuid, name, contact_email, billing_tax_rate_id, past_due_since, created_at, updated_at) values
            (9861, '0b1a0000-0000-4000-8000-000000a86100', 'Writes Works', 'writes@example.test', 9861, '2026-02-01 00:00:00+00', '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values (9861, asha, null, '2025-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9861, '0b1a0000-0000-4000-8000-000000a86180', 'Mid Writes', null, null, '2025-01-03 10:00:00+00', '2025-01-03 10:00:00+00');
        insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at) values
            (9861, '2025-01-01', 3100, 10, 200, 1000000, '2025-01-03 10:00:00+00');
        insert into public.billing_plan_assignments (id, uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at) values
            (98611, '0b1a0000-0000-4000-8000-000000a86101', 9861, 9861, 'trial', '2026-01-01 00:00:00+00', '2026-01-10 12:00:00+00'),
            (98612, '0b1a0000-0000-4000-8000-000000a86102', 9861, 9861, 'paid', '2026-01-10 12:00:00+00', null);
        insert into public.billing_overage (billing_account_id, kind, month, plan_assignment_id, quantity) values
            (9861, 'data_points', '2026-01-01', 98612, 2500001), (9861, 'alerts', '2026-01-01', 98612, 3),
            (9861, 'alerts', '2026-01-01', 98611, 1), (9861, 'sms', '2026-01-01', 98612, 9), (9861, 'alerts', '2026-01-01', null, 5);
        insert into public.billing_usage_shares (billing_account_id, organization_uuid, organization_name, kind, month, count) values
            (9861, '0b1a0000-0000-4000-8000-000000a86111', 'Writes Plant B', 'alerts', '2026-01-01', 4),
            (9861, '0b1a0000-0000-4000-8000-000000a86112', 'Writes Plant A', 'data_points', '2026-01-01', 2500001),
            (9861, '0b1a0000-0000-4000-8000-000000a86112', 'Writes Plant A', 'alerts', '2026-02-01', 7);
        insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, usage_incomplete, draft_note, currency,
                subtotal, tax, total, credit_applied, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at) values
            (9861, '0b1a0000-0000-4000-8000-000000a86121', 9861, '2025-12-01', 'issued', 'INV-W9861', false, null, 'USD',
                1000, 0, 1000, 0, 1000, '2026-01-31 00:00:00+00', 'pending', '2026-01-01 01:00:00+00', '2026-01-02 09:30:00+00', '2026-01-01 01:00:00+00', '2026-01-02 09:30:00+00'),
            (9862, '0b1a0000-0000-4000-8000-000000a86122', 9861, '2026-02-01', 'draft', null, true, 'Early', 'USD',
                1299, 0, 1299, 0, 1299, null, 'pending', '2026-02-10 01:00:00+00', null, '2026-02-10 01:00:00+00', '2026-02-10 01:00:00+00'),
            (9863, '0b1a0000-0000-4000-8000-000000a86123', 9861, '2025-11-01', 'issued', 'INV-W9863', false, null, 'USD',
                800, 0, 800, 0, 800, '2025-12-31 00:00:00+00', 'paid', '2025-12-01 01:00:00+00', '2025-12-02 09:30:00+00', '2025-12-01 01:00:00+00', '2025-12-02 09:30:00+00'),
            (9864, '0b1a0000-0000-4000-8000-000000a86124', 9861, '2026-03-01', 'draft', null, true, null, 'USD',
                3100, 0, 3100, 0, 3100, null, 'pending', '2026-03-10 01:00:00+00', null, '2026-03-10 01:00:00+00', '2026-03-10 01:00:00+00');
        insert into public.billing_invoice_lines (id, invoice_id, position, kind, description, quantity, unit_price, amount, note, created_by) values
            (986101, 9861, 1, 'base_price', 'Mid Writes, December 2025', 1, null, 900, null, null),
            (986102, 9861, 2, 'adjustment', 'Late fee', 1, 100, 100, 'Asked', asha),
            (986201, 9862, 1, 'base_price', 'Stale line', 1, null, 999, null, null),
            (986202, 9862, 2, 'adjustment', '+Goodwill, "sorry"', 1, -200, -200, 'Outage', asha),
            (986203, 9862, 3, 'adjustment', 'Setup fee', 1, 500, 500, 'Once', null),
            (986401, 9864, 1, 'base_price', 'Mid Writes, March 2026', 31, null, 3100, null, null);
        insert into public.billing_payments (uuid, invoice_id, amount, method, attempt, status, note, status_at, created_at, updated_at) values
            ('0b1a0000-0000-4000-8000-000000a86131', 9863, 1050, 'outside', 0, 'succeeded', 'Paid twice', '2025-12-20 10:00:00+00', '2025-12-20 10:00:00+00', '2025-12-20 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000a86132', 9861, 200, 'card', 1, 'failed', null, '2026-01-02 10:00:00+00', '2026-01-02 10:00:00+00', '2026-01-02 10:00:00+00');
        insert into public.billing_account_credits (billing_account_id, amount, credit_note_id, invoice_id, created_at) values
            (9861, 250, null, 9863, '2025-12-20 10:00:00+00'), (9861, 100, null, null, '2025-12-21 10:00:00+00'), (9861, -50, null, null, '2025-12-22 10:00:00+00');
    end
    $$
    SQL);
[$writesGuest, $writesAsha, $writesMona] = $billingPeople('invoice-writes');
$writesStep = static fn (string $name, object $session, string $method, string $path, ?array $body, int $status) => $billingStep('invoice-writes', $name, $session, $method, $path, $body, $status);
$writesDraft = '/api/v1/admin/billing-accounts/0b1a0000-0000-4000-8000-000000a86100/invoices';
$writesInvoices = '/api/v1/admin/billing/invoices/';
$writesIssued = $writesInvoices.'0b1a0000-0000-4000-8000-000000a86121';
$writesFebruary = $writesInvoices.'0b1a0000-0000-4000-8000-000000a86122';
$writesMarch = $writesInvoices.'0b1a0000-0000-4000-8000-000000a86124';

/* drafting a month */
$writesStep('invoice-writes.show.guest', $writesGuest, 'GET', $writesFebruary, null, 401);
$writesStep('invoice-writes.draft.guest', $writesGuest, 'POST', $writesDraft, ['month' => '2026-01', 'note' => 'x'], 401);
$writesStep('invoice-writes.draft.admin.check', $writesAsha, 'POST', $writesDraft, [], 403);
$writesStep('invoice-writes.draft.admin', $writesAsha, 'POST', $writesDraft, ['month' => '2026-01', 'note' => 'x'], 403);
$writesStep('invoice-writes.draft.unknown', $writesMona, 'POST', '/api/v1/admin/billing-accounts/'.BILLING_NOBODY.'/invoices', ['month' => '2026-01', 'note' => 'x'], 404);
$writesStep('invoice-writes.draft.unknown.admin', $writesAsha, 'POST', '/api/v1/admin/billing-accounts/'.BILLING_NOBODY.'/invoices', [], 404);
$writesStep('invoice-writes.draft.garbage', $writesMona, 'POST', '/api/v1/admin/billing-accounts/nope/invoices', ['month' => '2026-01', 'note' => 'x'], 404);
foreach ([
    'empty' => [],
    'types' => ['month' => 202601, 'note' => ['x']],
    'shapes' => ['month' => '2026-1', 'note' => str_repeat('n', 1001)],
    'future' => ['month' => '2099-01', 'note' => 'Too soon'],
    'no-plan' => ['month' => '2025-06', 'note' => 'Nothing then'],
] as $case => $body) {
    $writesStep("invoice-writes.draft.check.{$case}", $writesMona, 'POST', $writesDraft, $body, 422);
}
$writesStep('invoice-writes.draft.taken', $writesMona, 'POST', $writesDraft, ['month' => '2026-02', 'note' => 'Again'], 409);
$writesStep('invoice-writes.draft.january', $writesMona, 'POST', $writesDraft, ['month' => '2026-01', 'note' => 'Before the month is billed'], 201);

/* recalculating a draft */
$writesStep('invoice-writes.recalculate.guest', $writesGuest, 'POST', $writesFebruary.'/recalculate', null, 401);
$writesStep('invoice-writes.recalculate.admin', $writesAsha, 'POST', $writesFebruary.'/recalculate', null, 403);
$writesStep('invoice-writes.recalculate.unknown', $writesMona, 'POST', $writesInvoices.BILLING_NOBODY.'/recalculate', null, 404);
$writesStep('invoice-writes.recalculate.issued', $writesMona, 'POST', $writesIssued.'/recalculate', null, 409);
$writesStep('invoice-writes.recalculate.february', $writesMona, 'POST', $writesFebruary.'/recalculate', null, 200);

/* adjustments */
$writesAdjustment = ['description' => 'Extra "site" visit', 'amount' => 750, 'note' => 'Asked on the phone'];
$writesStep('invoice-writes.adjust.guest', $writesGuest, 'POST', $writesFebruary.'/adjustments', $writesAdjustment, 401);
$writesStep('invoice-writes.adjust.admin.check', $writesAsha, 'POST', $writesFebruary.'/adjustments', [], 403);
$writesStep('invoice-writes.adjust.admin', $writesAsha, 'POST', $writesFebruary.'/adjustments', $writesAdjustment, 403);
$writesStep('invoice-writes.adjust.unknown', $writesMona, 'POST', $writesInvoices.BILLING_NOBODY.'/adjustments', $writesAdjustment, 404);
foreach ([
    'empty' => [],
    'zero' => ['description' => 'Nothing', 'amount' => 0, 'note' => 'n'],
    'zero-text' => ['description' => 'Nothing', 'amount' => '0', 'note' => 'n'],
    'types' => ['description' => ['x'], 'amount' => 'x', 'note' => 12],
    'fraction' => ['description' => 'Half', 'amount' => 1.5, 'note' => 'n'],
    'big' => ['description' => str_repeat('d', 256), 'amount' => 1000000000001, 'note' => str_repeat('n', 1001)],
] as $case => $body) {
    $writesStep("invoice-writes.adjust.check.{$case}", $writesMona, 'POST', $writesFebruary.'/adjustments', $body, 422);
}
$writesStep('invoice-writes.adjust.issued', $writesMona, 'POST', $writesIssued.'/adjustments', $writesAdjustment, 409);
$writesStep('invoice-writes.adjust.charge', $writesMona, 'POST', $writesFebruary.'/adjustments', $writesAdjustment, 200);
$writesStep('invoice-writes.adjust.credit', $writesMona, 'POST', $writesFebruary.'/adjustments', ['description' => 'Big credit', 'amount' => '-100000', 'note' => 'Over the top'], 200);
$writesStep('invoice-writes.remove.guest', $writesGuest, 'DELETE', $writesFebruary.'/adjustments/986203', null, 401);
$writesStep('invoice-writes.remove.admin', $writesAsha, 'DELETE', $writesFebruary.'/adjustments/986203', null, 403);
$writesStep('invoice-writes.remove.elsewhere', $writesMona, 'DELETE', $writesFebruary.'/adjustments/986102', null, 404);
$writesStep('invoice-writes.remove.garbage', $writesMona, 'DELETE', $writesFebruary.'/adjustments/x1', null, 404);
$writesStep('invoice-writes.remove.not-adjustment', $writesMona, 'DELETE', $writesMarch.'/adjustments/986401', null, 404);
$writesStep('invoice-writes.remove.issued', $writesMona, 'DELETE', $writesIssued.'/adjustments/986102', null, 409);
$writesStep('invoice-writes.remove.setup-fee', $writesMona, 'DELETE', $writesFebruary.'/adjustments/986203', null, 200);

/* payments made another way */
$writesStep('invoice-writes.pay.guest', $writesGuest, 'POST', $writesIssued.'/payments', ['amount' => 400, 'note' => 'x'], 401);
$writesStep('invoice-writes.pay.admin.check', $writesAsha, 'POST', $writesIssued.'/payments', [], 403);
$writesStep('invoice-writes.pay.admin', $writesAsha, 'POST', $writesIssued.'/payments', ['amount' => 400, 'note' => 'x'], 403);
$writesStep('invoice-writes.pay.unknown', $writesMona, 'POST', $writesInvoices.BILLING_NOBODY.'/payments', ['amount' => 400, 'note' => 'x'], 404);
foreach ([
    'empty' => [],
    'zero' => ['amount' => 0, 'note' => 'n'],
    'types' => ['amount' => '1.5', 'note' => ['x']],
    'long' => ['amount' => 5, 'note' => str_repeat('n', 1001)],
    'too-much' => ['amount' => 1001, 'note' => 'Too much'],
] as $case => $body) {
    $writesStep("invoice-writes.pay.check.{$case}", $writesMona, 'POST', $writesIssued.'/payments', $body, 422);
}
$writesStep('invoice-writes.pay.draft', $writesMona, 'POST', $writesFebruary.'/payments', ['amount' => 5, 'note' => 'Early'], 409);
$writesStep('invoice-writes.pay.part', $writesMona, 'POST', $writesIssued.'/payments', ['amount' => 400, 'note' => 'Wire, ref 1'], 201);
$writesStep('invoice-writes.pay.rest', $writesMona, 'POST', $writesIssued.'/payments', ['amount' => '600', 'note' => 'Wire, ref 2'], 201);
$writesStep('invoice-writes.pay.nothing-owed', $writesMona, 'POST', $writesIssued.'/payments', ['amount' => 1, 'note' => 'Once more'], 422);
// New lines take the next id the sequence gives, and payments a new UUID.
foreach (['draft.january', 'recalculate.february', 'adjust.charge', 'adjust.credit', 'remove.setup-fee', 'pay.part', 'pay.rest'] as $writesMade) {
    $examples['invoice-writes.'.$writesMade]['numbered'] = ['data.lines.*.id'];
}
foreach (['invoice-writes.pay.part', 'invoice-writes.pay.rest'] as $writesPaid) {
    $examples[$writesPaid]['generated'] = [...($examples[$writesPaid]['generated'] ?? []), 'data.payments.*.uuid'];
}
$billingEffects('invoice-writes.effects', <<<'SQL'
    select json_build_object(
        'invoices', (select json_agg(json_build_object('month', i.month, 'status', i.status, 'number', i.number, 'usage_incomplete', i.usage_incomplete,
            'draft_note', i.draft_note, 'currency', i.currency, 'drafted_by', (select email from public.users where id = i.drafted_by),
            'tax', json_build_array(i.tax_rate_name, i.tax_basis_points), 'totals', json_build_array(i.subtotal, i.tax, i.total, i.credit_applied, i.amount_due),
            'payment_status', i.payment_status,
            'lines', (select json_agg(json_build_object('fixture', l.id between 986100 and 986499, 'position', l.position, 'kind', l.kind, 'description', l.description, 'quantity', l.quantity,
                'unit_price', l.unit_price, 'amount', l.amount, 'period', json_build_array(l.period_start, l.period_end),
                'assignment', (select uuid from public.billing_plan_assignments where id = l.plan_assignment_id), 'note', l.note,
                'by', (select email from public.users where id = l.created_by)) order by l.position) from public.billing_invoice_lines l where l.invoice_id = i.id),
            'usage', (select json_agg(json_build_object('organization', u.organization_name, 'uuid', u.organization_uuid, 'kind', u.kind, 'count', u.count)
                order by u.organization_name, u.kind) from public.billing_invoice_usage u where u.invoice_id = i.id),
            'payments', (select json_agg(json_build_object('amount', p.amount, 'method', p.method, 'attempt', p.attempt, 'status', p.status, 'note', p.note,
                'by', (select email from public.users where id = p.recorded_by)) order by p.id) from public.billing_payments p where p.invoice_id = i.id))
            order by i.month) from public.billing_invoices i where i.billing_account_id = 9861),
        'past_due', (select past_due_since is not null from public.billing_accounts where id = 9861),
        'credits', (select json_agg(amount order by id) from public.billing_account_credits where billing_account_id = 9861),
        'notices', (select coalesce(json_agg(json_build_object('kind', kind, 'payment', key like 'payment:%', 'sent', sent_at is not null) order by key), '[]')
            from public.billing_notices where billing_account_id = 9861),
        'events', (select coalesce(json_agg(json_build_object('action', a.event, 'by', (select email from public.users where id = a.causer_id),
            'subject', a.subject_type, 'invoice', (select coalesce(i.number, i.month::text) from public.billing_invoices i where i.uuid = a.subject_uuid),
            'name', a.subject_name, 'details', a.properties::jsonb - 'line_id', 'line', jsonb_exists(a.properties::jsonb, 'line_id')) order by a.id), '[]')
            from public.activity_log a where a.subject_uuid in (select uuid from public.billing_invoices where billing_account_id = 9861))
    )::text as effects
    SQL);
$billingKeepOrder('invoice-writes');
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
foreach (DB::table('jobs')->where('queue', 'alerts')->where('id', '>', $writesJobsBefore)->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['invoice-writes.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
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
DB::unprepared(<<<'SQL'
    do $$
    begin
        delete from public.activity_log where subject_uuid in (select uuid from public.billing_invoices where billing_account_id = 9861);
        delete from public.billing_notices where billing_account_id = 9861;
        delete from public.billing_account_credits where billing_account_id = 9861;
        delete from public.billing_payments where invoice_id in (select id from public.billing_invoices where billing_account_id = 9861);
        delete from public.billing_invoice_usage where invoice_id in (select id from public.billing_invoices where billing_account_id = 9861);
        delete from public.billing_invoice_lines where invoice_id in (select id from public.billing_invoices where billing_account_id = 9861);
        delete from public.billing_invoices where billing_account_id = 9861;
        delete from public.billing_usage_shares where billing_account_id = 9861;
        delete from public.billing_overage where billing_account_id = 9861;
        delete from public.billing_plan_assignments where billing_account_id = 9861;
        delete from public.billing_plan_prices where billing_plan_id = 9861;
        delete from public.billing_plans where id = 9861;
        delete from public.billing_account_owners where billing_account_id = 9861;
        delete from public.billing_accounts where id = 9861;
        delete from public.billing_tax_rates where id = 9861;
        delete from public.billing_usage_watermarks where source = 'runtime';
    end
    $$
    SQL);
if ($writesWatermark !== null) {
    DB::table('billing_usage_watermarks')->insert((array) $writesWatermark);
}
