<?php

declare(strict_types=1);

/*
 * Platform staff issuing invoices and credit notes (spec 041, T079; spec 029 FR-034 to
 * FR-038). Run by record-examples.php, in its scope.
 *
 * Issue Works (owned by Asha, with a billing contact of its own, GST 10%) has credit
 * and drafts of December 2025 to February 2026 and of a month to come; Same Address has
 * Asha as its owner and its contact; Nobody There has no one to email. Two issued
 * invoices take credit notes: one unpaid, one paid in part and past due. Usage is final
 * through January. Card payments are on and only Issue Works has a saved card; charges are
 * queued and never made. Everything is removed at the end.
 */

use App\Domain\Billing\Jobs\ChargeInvoice;
use Illuminate\Support\Facades\DB;

$issuingWatermark = DB::table('billing_usage_watermarks')->where('source', 'runtime')->first();
$issuingSettings = DB::table('billing_settings')->where('id', 1)->first();
$issuingSequences = DB::table('billing_number_sequences')->get();
$issuingJobsBefore = (int) DB::table('jobs')->where('queue', 'alerts')->max('id');
$billingSQL('invoice-issuing.setup', <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.billing_usage_watermarks (source, final_through, reported_at) values ('runtime', '2026-02-01 00:00:00+00', '2026-02-01 00:05:00+00')
            on conflict (source) do update set final_through = excluded.final_through, reported_at = excluded.reported_at;
        update public.billing_settings set legal_name = 'Example Operations Ltd', address = E'12 Harbour Road\nExampleville', tax_registration_number = 'OP-778-221',
            invoice_footer = 'Thank you', invoice_prefix = 'IS/', credit_note_prefix = 'IC-' where id = 1;
        update public.billing_number_sequences set next = case name when 'invoice' then 41 else 9999 end;
        insert into public.billing_tax_rates (id, uuid, name, basis_points, archived_at, created_at, updated_at) values
            (9881, '0b1a0000-0000-4000-8000-000000a88190', 'GST Issue', 1000, null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00');
        insert into public.billing_accounts (id, uuid, name, contact_email, billing_address, tax_number, billing_tax_rate_id, past_due_since, created_at, updated_at) values
            (9881, '0b1a0000-0000-4000-8000-000000a88100', 'Issue Works', 'issue-contact@example.test', E'1 Mill Lane\nSampletown', 'TX-9881', 9881, null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00'),
            (9882, '0b1a0000-0000-4000-8000-000000a88200', 'Same Address', 'Admin@Example.test', null, null, null, '2026-02-01 00:00:00+00', '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00'),
            (9883, '0b1a0000-0000-4000-8000-000000a88300', 'Nobody There', null, null, null, null, null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00');
        update public.billing_accounts set pm_type = 'visa', pm_last_four = '4242' where id = 9881;
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values (9881, asha, null, '2025-01-02 09:00:00+00'), (9882, asha, null, '2025-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9881, '0b1a0000-0000-4000-8000-000000a88180', 'Issue Plan', null, null, '2025-01-03 10:00:00+00', '2025-01-03 10:00:00+00');
        insert into public.billing_plan_prices (billing_plan_id, effective_from, base_price, alert_overage_price, data_point_overage_price, data_point_block_size, created_at) values
            (9881, '2025-01-01', 3100, 10, 200, 1000000, '2025-01-03 10:00:00+00');
        insert into public.billing_plan_assignments (id, uuid, billing_account_id, billing_plan_id, kind, started_at) values
            (98811, '0b1a0000-0000-4000-8000-000000a88101', 9881, 9881, 'paid', '2025-12-16 00:00:00+00'),
            (98831, '0b1a0000-0000-4000-8000-000000a88301', 9883, 9881, 'paid', '2026-01-01 00:00:00+00');
        insert into public.billing_overage (billing_account_id, kind, month, plan_assignment_id, quantity) values (9881, 'alerts', '2026-01-01', 98811, 3);
        insert into public.billing_usage_shares (billing_account_id, organization_uuid, organization_name, kind, month, count) values
            (9881, '0b1a0000-0000-4000-8000-000000a88111', 'Issue Plant', 'alerts', '2026-01-01', 1053);
        insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, usage_incomplete, draft_note, currency,
                subtotal, tax, total, credit_applied, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at) values
            (9881, '0b1a0000-0000-4000-8000-000000a88121', 9881, '2025-12-01', 'draft', null, false, null, 'USD',
                999, 0, 999, 0, 999, null, 'pending', '2026-01-01 01:00:00+00', null, '2026-01-01 01:00:00+00', '2026-01-01 01:00:00+00'),
            (9882, '0b1a0000-0000-4000-8000-000000a88122', 9881, '2026-01-01', 'draft', null, true, 'Early', 'USD',
                3130, 0, 3130, 0, 3130, null, 'pending', '2026-01-10 01:00:00+00', null, '2026-01-10 01:00:00+00', '2026-01-10 01:00:00+00'),
            (9883, '0b1a0000-0000-4000-8000-000000a88123', 9881, '2026-02-01', 'draft', null, true, 'Usage late', 'USD',
                3100, 0, 3100, 0, 3100, null, 'pending', '2026-03-01 01:00:00+00', null, '2026-03-01 01:00:00+00', '2026-03-01 01:00:00+00'),
            (9884, '0b1a0000-0000-4000-8000-000000a88124', 9881, '2099-01-01', 'draft', null, true, 'Preview', 'USD',
                3100, 0, 3100, 0, 3100, null, 'pending', '2026-03-01 01:00:00+00', null, '2026-03-01 01:00:00+00', '2026-03-01 01:00:00+00'),
            (9885, '0b1a0000-0000-4000-8000-000000a88221', 9882, '2025-11-01', 'issued', 'IS/0031', false, null, 'USD',
                1000, 0, 1000, 0, 1000, '2025-12-31 00:00:00+00', 'failed', '2025-12-01 01:00:00+00', '2025-12-02 09:30:00+00', '2025-12-01 01:00:00+00', '2025-12-02 09:30:00+00'),
            (9886, '0b1a0000-0000-4000-8000-000000a88321', 9883, '2026-01-01', 'draft', null, false, null, 'USD',
                3100, 0, 3100, 0, 3100, null, 'pending', '2026-02-01 01:00:00+00', null, '2026-02-01 01:00:00+00', '2026-02-01 01:00:00+00');
        insert into public.billing_invoice_lines (id, invoice_id, position, kind, description, quantity, unit_price, amount, period_start, period_end, plan_assignment_id, note) values
            (988101, 9881, 1, 'base_price', 'Stale line', 1, null, 999, null, null, null, null),
            (988201, 9882, 1, 'base_price', 'Early line', 1, null, 3130, null, null, null, null),
            (988401, 9884, 1, 'base_price', 'Preview line', 31, null, 3100, null, null, null, null),
            (988501, 9885, 1, 'base_price', 'November', 1, 1000, 1000, null, null, null, null);
        insert into public.billing_payments (uuid, invoice_id, amount, method, attempt, status, note, status_at, created_at, updated_at) values
            ('0b1a0000-0000-4000-8000-000000a88231', 9885, 200, 'outside', 0, 'succeeded', 'Part', '2025-12-20 10:00:00+00', '2025-12-20 10:00:00+00', '2025-12-20 10:00:00+00');
        insert into public.billing_account_credits (billing_account_id, amount, credit_note_id, invoice_id, created_at) values (9881, 2000, null, null, '2025-12-20 10:00:00+00');
    end
    $$
    SQL);
$issuingStripeBefore = ['STRIPE_SECRET' => getenv('STRIPE_SECRET'), 'STRIPE_WEBHOOK_SECRET' => getenv('STRIPE_WEBHOOK_SECRET')];
$issuingStripe = static function (array $values): void {
    foreach ($values as $name => $value) {
        putenv($value === false ? $name : "{$name}={$value}");
        unset($_ENV[$name], $_SERVER[$name]);
        if ($value !== false) {
            $_ENV[$name] = $_SERVER[$name] = $value;
        }
    }
};
$issuingStripe(['STRIPE_SECRET' => 'sk_test_issuing', 'STRIPE_WEBHOOK_SECRET' => 'whsec_issuing']);
$issuingChargesBefore = (int) DB::table('jobs')->where('queue', 'default')->max('id');
[$issuingGuest, $issuingAsha, $issuingMona] = $billingPeople('invoice-issuing');
// The emails and PDFs say the day, so each request is replayed at the time it was made.
$issuingMona->stamp = true;
$issuingStep = static fn (string $name, object $session, string $path, ?array $body, int $status) => $billingStep('invoice-issuing', 'invoice-issuing.'.$name, $session, 'POST', '/api/v1/admin/billing/invoices/'.$path, $body, $status);
$issuingDecember = '0b1a0000-0000-4000-8000-000000a88121';
$issuingJanuary = '0b1a0000-0000-4000-8000-000000a88122';
$issuingFebruary = '0b1a0000-0000-4000-8000-000000a88123';
$issuingNovember = '0b1a0000-0000-4000-8000-000000a88221';

// A page's first read gives a visitor their CSRF cookie.
$billingStep('invoice-issuing', 'invoice-issuing.show.guest', $issuingGuest, 'GET', '/api/v1/admin/billing/invoices/'.$issuingJanuary, null, 401);

/* issuing */
$issuingStep('issue.guest', $issuingGuest, $issuingJanuary.'/issue', null, 401);
$issuingStep('issue.admin', $issuingAsha, $issuingJanuary.'/issue', null, 403);
$issuingStep('issue.unknown', $issuingMona, BILLING_NOBODY.'/issue', null, 404);
$issuingStep('issue.unknown.admin', $issuingAsha, BILLING_NOBODY.'/issue', null, 404);
$issuingStep('issue.garbage', $issuingMona, 'nope/issue', null, 404);
$issuingStep('issue.issued', $issuingMona, $issuingNovember.'/issue', null, 409);
$issuingStep('issue.preview', $issuingMona, '0b1a0000-0000-4000-8000-000000a88124/issue', null, 409);
$issuingStep('issue.usage-final', $issuingMona, $issuingJanuary.'/issue', null, 409);
$issuingStep('issue.stale', $issuingMona, $issuingDecember.'/issue', null, 409);
$issuingStep('recalculate.december', $issuingMona, $issuingDecember.'/recalculate', null, 200);
$issuingStep('adjust.below-zero', $issuingMona, $issuingDecember.'/adjustments', ['description' => 'Too generous', 'amount' => -5000, 'note' => 'Oops'], 200);
$issuingStep('issue.below-zero', $issuingMona, $issuingDecember.'/issue', null, 422);
$issuingStep('adjust.back', $issuingMona, $issuingDecember.'/adjustments', ['description' => 'Put back', 'amount' => 4500, 'note' => 'Fixed'], 200);
// 2000 of credit covers December in full: nothing to pay, so it is paid.
$issuingStep('issue.covered', $issuingMona, $issuingDecember.'/issue', null, 200);
$issuingStep('issue.covered.again', $issuingMona, $issuingDecember.'/issue', null, 409);
// The rest of it comes off January.
$issuingStep('recalculate.january', $issuingMona, $issuingJanuary.'/recalculate', null, 200);
$issuingStep('issue.january', $issuingMona, $issuingJanuary.'/issue', null, 200);
// February's usage is not final: it goes out saying so.
$issuingStep('recalculate.february', $issuingMona, $issuingFebruary.'/recalculate', null, 200);
$issuingStep('issue.february', $issuingMona, $issuingFebruary.'/issue', null, 200);
$issuingStep('recalculate.nobody', $issuingMona, '0b1a0000-0000-4000-8000-000000a88321/recalculate', null, 200);
$issuingStep('issue.nobody', $issuingMona, '0b1a0000-0000-4000-8000-000000a88321/issue', null, 200);

/* credit notes */
$issuingNote = ['amount' => 500, 'reason' => 'Outage on the 3rd'];
$issuingStep('credit.guest', $issuingGuest, $issuingJanuary.'/credit-notes', $issuingNote, 401);
$issuingStep('credit.admin.check', $issuingAsha, $issuingJanuary.'/credit-notes', [], 403);
$issuingStep('credit.unknown', $issuingMona, BILLING_NOBODY.'/credit-notes', [], 404);
foreach ([
    'empty' => [],
    'zero' => ['amount' => 0, 'reason' => 'n'],
    'types' => ['amount' => '1.5', 'reason' => ['x']],
    'long' => ['amount' => 5, 'reason' => str_repeat('n', 1001)],
    'too-much' => ['amount' => 100000, 'reason' => 'Too much'],
] as $case => $body) {
    $issuingStep("credit.check.{$case}", $issuingMona, $issuingJanuary.'/credit-notes', $body, 422);
}
$issuingStep('credit.draft', $issuingMona, '0b1a0000-0000-4000-8000-000000a88124/credit-notes', $issuingNote, 409);
$issuingStep('credit.part', $issuingMona, $issuingJanuary.'/credit-notes', $issuingNote, 201);
// November owes 800 of 1000: 100 of this becomes credit, and it is settled and no longer past due.
$issuingStep('credit.over', $issuingMona, $issuingNovember.'/credit-notes', ['amount' => '900', 'reason' => 'Billed twice'], 201);
$issuingStep('credit.settled', $issuingMona, $issuingNovember.'/credit-notes', ['amount' => 100, 'reason' => 'The rest'], 201);
$issuingStep('credit.nothing-left', $issuingMona, $issuingNovember.'/credit-notes', ['amount' => 1, 'reason' => 'More'], 422);
$issuingStep('credit.nobody', $issuingMona, '0b1a0000-0000-4000-8000-000000a88321/credit-notes', ['amount' => 3100, 'reason' => 'All of it'], 201);
foreach (['recalculate.december', 'adjust.below-zero', 'adjust.back', 'issue.covered', 'recalculate.january', 'issue.january', 'recalculate.february', 'issue.february',
    'recalculate.nobody', 'issue.nobody'] as $issuingMade) {
    $examples['invoice-issuing.'.$issuingMade]['numbered'] = ['data.lines.*.id'];
}
$billingEffects('invoice-issuing.effects', <<<'SQL'
    select json_build_object(
        'invoices', (select json_agg(json_build_object('month', i.month, 'status', i.status, 'number', i.number, 'incomplete', i.usage_incomplete,
            'totals', json_build_array(i.subtotal, i.tax, i.total, i.credit_applied, i.amount_due), 'tax', json_build_array(i.tax_rate_name, i.tax_basis_points),
            'operator', i.operator_details::text, 'account', i.account_details::text, 'by', (select email from public.users where id = i.issued_by),
            'due', i.due_at - i.issued_at, 'payment_status', i.payment_status,
            'lines', (select json_agg(json_build_array(l.position, l.kind, l.description, l.quantity, l.unit_price, l.amount) order by l.position) from public.billing_invoice_lines l where l.invoice_id = i.id),
            'notes', (select json_agg(json_build_object('number', n.number, 'amount', n.amount, 'applied', n.applied, 'reason', n.reason,
                'by', (select email from public.users where id = n.issued_by)) order by n.id) from public.billing_credit_notes n where n.invoice_id = i.id))
            order by i.id) from public.billing_invoices i where i.billing_account_id between 9881 and 9883),
        'sequences', (select json_object_agg(name, next order by name) from public.billing_number_sequences),
        'past_due', (select json_agg(past_due_since is not null order by id) from public.billing_accounts where id between 9881 and 9883),
        'credits', (select json_agg(json_build_array(c.billing_account_id, c.amount, (select number from public.billing_credit_notes where id = c.credit_note_id),
            (select number from public.billing_invoices where id = c.invoice_id)) order by c.id) from public.billing_account_credits c where c.billing_account_id between 9881 and 9883),
        'notices', (select json_agg(json_build_object('account', billing_account_id, 'kind', kind, 'key', split_part(key, ':', 1), 'sent', sent_at is not null) order by billing_account_id, kind, sent_at, key)
            from public.billing_notices where billing_account_id between 9881 and 9883),
        'events', (select json_agg(json_build_object('action', a.event, 'by', (select email from public.users where id = a.causer_id), 'subject', a.subject_type,
            'name', a.subject_name, 'details', a.properties::jsonb - 'line_id') order by a.id)
            from public.activity_log a where a.subject_uuid in (select uuid from public.billing_invoices where billing_account_id between 9881 and 9883
                union select n.uuid from public.billing_credit_notes n join public.billing_invoices i on i.id = n.invoice_id where i.billing_account_id between 9881 and 9883))
    )::text as effects
    SQL);
$billingKeepOrder('invoice-issuing');
$issuingStripe($issuingStripeBefore);
// Attempt 1 for each invoice with something to pay and a card to charge.
$issuingCharges = DB::table('jobs')->where('queue', 'default')->where('id', '>', $issuingChargesBefore)->orderBy('id')->get()
    ->map(static fn (object $row): object => unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command))
    ->filter(static fn (object $job): bool => $job instanceof ChargeInvoice);
DB::table('jobs')->where('queue', 'default')->where('id', '>', $issuingChargesBefore)->delete();
$examples['invoice-issuing.charges'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [],
        'body' => $issuingCharges->map(static fn (ChargeInvoice $job): array => [$job->invoiceId, $job->attempt])->values()->all()]];
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
foreach (DB::table('jobs')->where('queue', 'alerts')->where('id', '>', $issuingJobsBefore)->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['invoice-issuing.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => app('mail.manager')->mailer('array')->getSymfonyTransport()->messages()
        ->map(function ($sent): array {
            $email = $sent->getOriginalMessage();

            return [
                'from' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getFrom()),
                'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getTo()),
                'subject' => $email->getSubject(),
                'text' => $email->getTextBody(),
                'attachments' => array_map(fn ($part) => ['name' => $part->getFilename(), 'type' => $part->getContentType(), 'content' => base64_encode($part->getBody())], $email->getAttachments()),
            ];
        })->values()->all()]];
config(['mail.default' => 'log']);
app('mail.manager')->forgetMailers();
DB::unprepared(<<<'SQL'
    do $$
    declare
        made bigint[] := array(select id from public.billing_invoices where billing_account_id between 9881 and 9883);
    begin
        delete from public.activity_log where subject_uuid in (select uuid from public.billing_invoices where id = any(made)
            union select uuid from public.billing_credit_notes where invoice_id = any(made));
        delete from public.billing_notices where billing_account_id between 9881 and 9883;
        delete from public.billing_account_credits where billing_account_id between 9881 and 9883;
        delete from public.billing_credit_notes where invoice_id = any(made);
        delete from public.billing_payments where invoice_id = any(made);
        delete from public.billing_invoice_usage where invoice_id = any(made);
        delete from public.billing_invoice_lines where invoice_id = any(made);
        delete from public.billing_invoices where id = any(made);
        delete from public.billing_usage_shares where billing_account_id between 9881 and 9883;
        delete from public.billing_overage where billing_account_id between 9881 and 9883;
        delete from public.billing_plan_assignments where billing_account_id between 9881 and 9883;
        delete from public.billing_plan_prices where billing_plan_id = 9881;
        delete from public.billing_plans where id = 9881;
        delete from public.billing_account_owners where billing_account_id between 9881 and 9883;
        delete from public.billing_accounts where id between 9881 and 9883;
        delete from public.billing_tax_rates where id = 9881;
        delete from public.billing_usage_watermarks where source = 'runtime';
    end
    $$
    SQL);
DB::table('billing_settings')->where('id', 1)->update((array) $issuingSettings);
foreach ($issuingSequences as $issuingSequence) {
    DB::table('billing_number_sequences')->where('name', $issuingSequence->name)->update(['next' => $issuingSequence->next]);
}
if ($issuingWatermark !== null) {
    DB::table('billing_usage_watermarks')->insert((array) $issuingWatermark);
}
