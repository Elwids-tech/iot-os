<?php

declare(strict_types=1);

/*
 * Invoices and credit notes as PDF (spec 041, T079; spec 029 FR-032, FR-036). Run by
 * record-examples.php, in its scope.
 *
 * Paper Works (owned by Asha) has an issued invoice with everything a document can show,
 * a credit note on it, a bare issued invoice and its credit note, a draft that shows
 * today's details, a draft long enough for several pages, and one with text a page must
 * wrap or escape. Not Papers has an invoice Asha may not see. The PDFs themselves are
 * kept: the Go tests compare their text. Everything is removed at the end.
 */

use Illuminate\Support\Facades\DB;

$papersSettings = DB::table('billing_settings')->where('id', 1)->first();
$billingSQL('invoice-documents.setup', <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        update public.billing_settings set legal_name = 'Example Operations Ltd', address = E'12 Harbour Road\nUnit 4\nExampleville EX1 2AB',
            tax_registration_number = 'OP-778-221', invoice_footer = E'Pay by transfer to the account on file.\nQuestions: billing@example.com' where id = 1;
        insert into public.billing_accounts (id, uuid, name, contact_email, billing_address, tax_number, created_at, updated_at) values
            (9871, '0b1a0000-0000-4000-8000-000000a87100', 'Paper Works & Sons', 'accounts@example.test', E'1 Mill Lane\nSampletown ST3 4CD', 'TX-9871', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9872, '0b1a0000-0000-4000-8000-000000a87200', 'Not Papers', null, null, null, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values (9871, asha, null, '2026-01-02 09:00:00+00');
        insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, usage_incomplete, draft_note, currency, operator_details, account_details,
                tax_rate_name, tax_basis_points, subtotal, tax, total, credit_applied, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at) values
            (9871, '0b1a0000-0000-4000-8000-000000a87121', 9871, '2026-10-01', 'issued', 'INV-0042', false, null, 'USD',
                '{"legal_name": "Example Operations Ltd", "address": "12 Harbour Road\nUnit 4\nExampleville EX1 2AB", "tax_registration_number": "OP-778-221", "invoice_footer": "Pay by transfer to the account on file, with the invoice number as the reference.\nQuestions: billing@example.com"}',
                '{"name": "Paper Works & Sons", "contact_email": "accounts@example.test", "billing_address": "1 Mill Lane\nSampletown ST3 4CD", "tax_number": "TX-9871"}',
                'GST', 1250, 137400, 17175, 154575, 2500, 152075, '2026-11-16 00:00:00+00', 'pending', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00'),
            (9872, '0b1a0000-0000-4000-8000-000000a87122', 9871, '2026-09-01', 'issued', 'INV-0031', true, null, 'USD',
                '{"legal_name": null, "address": null, "tax_registration_number": null, "invoice_footer": null}', '{"name": "Paper Works & Sons", "contact_email": null, "billing_address": null, "tax_number": null}',
                null, null, 900, 0, 900, 0, 900, '2026-10-16 00:00:00+00', 'pending', '2026-10-01 01:00:00+00', '2026-10-02 09:30:00+00', '2026-10-01 01:00:00+00', '2026-10-02 09:30:00+00'),
            (9873, '0b1a0000-0000-4000-8000-000000a87123', 9871, '2026-11-01', 'draft', null, true, 'Early', 'USD', null, null,
                'VAT', 2000, -1234567, -246913, -1481480, 0, -1481480, null, 'pending', '2026-12-01 01:00:00+00', null, '2026-12-01 01:00:00+00', '2026-12-01 01:00:00+00'),
            (9874, '0b1a0000-0000-4000-8000-000000a87124', 9871, '2026-08-01', 'draft', null, false, null, 'USD', null, null,
                'GST', 1000, 60000, 6000, 66000, 100, 65900, null, 'pending', '2026-09-01 01:00:00+00', null, '2026-09-01 01:00:00+00', '2026-09-01 01:00:00+00'),
            (9875, '0b1a0000-0000-4000-8000-000000a87125', 9871, '2026-07-01', 'issued', 'INV-0011', false, null, 'EUR',
                '{"legal_name": "Überwachung <b>GmbH</b>", "address": "Straße 1\n\n  10115 Łódź", "tax_registration_number": "0", "invoice_footer": "Дякуємо · Ευχαριστούμε — “merci”"}',
                '{"name": "Café & Co", "contact_email": "0", "billing_address": "Línea 1\n日本 2", "tax_number": ""}',
                'Réduit', 550, 100, 6, 106, 10, 96, '2026-08-16 00:00:00+00', 'paid', '2026-08-01 01:00:00+00', '2026-08-02 23:59:59+00', '2026-08-01 01:00:00+00', '2026-08-02 23:59:59+00'),
            (9876, '0b1a0000-0000-4000-8000-000000a87221', 9872, '2026-10-01', 'issued', 'INV-0043', false, null, 'USD', null, null,
                null, null, 900, 0, 900, 0, 900, '2026-11-30 00:00:00+00', 'pending', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00', '2026-11-01 01:00:00+00', '2026-11-02 09:30:00+00');
        insert into public.billing_invoice_lines (id, invoice_id, position, kind, description, quantity, unit_price, amount, period_start, period_end, note) values
            (987101, 9871, 1, 'base_price', 'Professional plan, 1–12 Oct 2026', 12, null, 38400, '2026-10-01', '2026-10-12', '12 of 31 days'),
            (987102, 9871, 2, 'base_price', 'Professional plan, 13–31 Oct 2026', 19, null, 61000, '2026-10-13', '2026-10-31', '19 of 31 days'),
            (987103, 9871, 3, 'alert_overage', 'Alerts over the allowance', 1250, 10, 12500, null, null, null),
            (987104, 9871, 4, 'data_point_overage', 'Data points over the allowance, per 1,000,000', 14, 2000, 28000, null, null, null),
            (987105, 9871, 5, 'adjustment', 'Service credit for the maintenance window', 1, -2500, -2500, null, null, 'Agreed on a call'),
            (987106, 9871, 6, 'credit', 'Credit from credit notes', 1, null, -2500, null, null, null),
            (987201, 9872, 1, 'base_price', 'Starter plan, September 2026', 1, 900, 900, null, null, null),
            (987301, 9873, 1, 'adjustment', 'Credit beyond the bill', 1, -1234567, -1234567, null, null, 'Private'),
            (987501, 9875, 1, 'base_price', 'A description that is much longer than its column and so has to be broken into several lines of text, at the spaces between its words, without touching the amounts beside it', 2.5, 40, 100, null, null, 'A note with <i>markup</i> & an ampersand'),
            (987502, 9875, 2, 'credit', 'Guthaben "alt"', 1, null, -10, null, null, null);
        insert into public.billing_invoice_lines (invoice_id, position, kind, description, quantity, unit_price, amount, note)
            select 9874, n, 'base_price', 'Line '||n||' of a long invoice', n, 1000, 1000, case when n % 7 = 0 then 'Note '||n end from generate_series(1, 60) n;
        insert into public.billing_invoice_usage (invoice_id, organization_uuid, organization_name, kind, count) values
            (9871, '0b1a0000-0000-4000-8000-000000a87111', 'North Mill', 'alerts', 1904),
            (9871, '0b1a0000-0000-4000-8000-000000a87111', 'North Mill', 'data_points', 41250310),
            (9871, '0b1a0000-0000-4000-8000-000000a87111', 'North Mill', 'sms', 12),
            (9871, '0b1a0000-0000-4000-8000-000000a87112', 'South Depot', 'alerts', 346),
            (9871, '0b1a0000-0000-4000-8000-000000a87112', 'South Depot', 'data_points', 22004871);
        insert into public.billing_invoice_usage (invoice_id, organization_uuid, organization_name, kind, count)
            select 9874, ('0b1a0000-0000-4000-8000-'||lpad((874000 + n)::text, 12, '0'))::uuid, 'Plant '||lpad(n::text, 3, '0'), 'alerts', n * 1000 from generate_series(1, 70) n;
        insert into public.billing_credit_notes (id, uuid, invoice_id, number, amount, applied, reason, issued_by, issued_at) values
            (9871, '0b1a0000-0000-4000-8000-000000a87131', 9871, 'CN-0007', 20000, 15000, 'Readings were delayed for six hours on 14 October', null, '2026-11-10 10:00:00+00'),
            (9872, '0b1a0000-0000-4000-8000-000000a87132', 9872, 'CN-0008', 900, 900, 'Billed twice & <refunded>', null, '2026-11-11 10:00:00+00'),
            (9873, '0b1a0000-0000-4000-8000-000000a87231', 9876, 'CN-0009', 50, 50, 'Not yours', null, '2026-12-05 10:00:00+00');
    end
    $$
    SQL);
[$papersGuest, $papersAsha, $papersMona] = $billingPeople('invoice-documents');
$papersAsha->keep = $papersMona->keep = ['Content-Disposition', 'Content-Length', 'ETag'];
$papersStep = static fn (string $name, object $session, string $path, int $status) => $billingStep('invoice-documents', 'invoice-documents.'.$name, $session, 'GET', $path, null, $status);
$papersOwned = '/api/v1/billing-accounts/0b1a0000-0000-4000-8000-000000a87100';
$papersAdmin = '/api/v1/admin/billing';
$papersInvoice = static fn (string $end): string => '/invoices/0b1a0000-0000-4000-8000-000000'.$end.'.pdf';
$papersNote = static fn (string $end): string => '/credit-notes/0b1a0000-0000-4000-8000-000000'.$end.'.pdf';

foreach (['full' => 'a87121', 'bare' => 'a87122', 'draft' => 'a87123', 'long' => 'a87124', 'text' => 'a87125'] as $case => $end) {
    $papersStep("platform.invoice.{$case}", $papersMona, $papersAdmin.$papersInvoice($end), 200);
}
$papersStep('platform.invoice.guest', $papersGuest, $papersAdmin.$papersInvoice('a87121'), 401);
$papersStep('platform.invoice.admin', $papersAsha, $papersAdmin.$papersInvoice('a87121'), 403);
$papersStep('platform.invoice.unknown', $papersMona, $papersAdmin.'/invoices/'.BILLING_NOBODY.'.pdf', 404);
$papersStep('platform.invoice.unknown.admin', $papersAsha, $papersAdmin.'/invoices/'.BILLING_NOBODY.'.pdf', 404);
$papersStep('platform.invoice.garbage', $papersMona, $papersAdmin.'/invoices/nope.pdf', 404);
$papersStep('platform.credit-note.full', $papersMona, $papersAdmin.$papersNote('a87131'), 200);
$papersStep('platform.credit-note.bare', $papersMona, $papersAdmin.$papersNote('a87132'), 200);
$papersStep('platform.credit-note.guest', $papersGuest, $papersAdmin.$papersNote('a87131'), 401);
$papersStep('platform.credit-note.admin', $papersAsha, $papersAdmin.$papersNote('a87131'), 403);
$papersStep('platform.credit-note.unknown', $papersMona, $papersAdmin.'/credit-notes/'.BILLING_NOBODY.'.pdf', 404);
$papersStep('platform.credit-note.garbage', $papersMona, $papersAdmin.'/credit-notes/nope.pdf', 404);
$papersStep('owned.invoice.admin', $papersAsha, $papersOwned.$papersInvoice('a87121'), 200);
$papersStep('owned.invoice.guest', $papersGuest, $papersOwned.$papersInvoice('a87121'), 401);
$papersStep('owned.invoice.manager', $papersMona, $papersOwned.$papersInvoice('a87121'), 404);
$papersStep('owned.invoice.admin.draft', $papersAsha, $papersOwned.$papersInvoice('a87123'), 404);
$papersStep('owned.invoice.admin.elsewhere', $papersAsha, $papersOwned.$papersInvoice('a87221'), 404);
$papersStep('owned.invoice.admin.garbage', $papersAsha, $papersOwned.'/invoices/nope.pdf', 404);
$papersStep('owned.credit-note.admin', $papersAsha, $papersOwned.$papersNote('a87131'), 200);
$papersStep('owned.credit-note.guest', $papersGuest, $papersOwned.$papersNote('a87131'), 401);
$papersStep('owned.credit-note.manager', $papersMona, $papersOwned.$papersNote('a87131'), 404);
$papersStep('owned.credit-note.admin.elsewhere', $papersAsha, $papersOwned.$papersNote('a87231'), 404);
$papersStep('owned.credit-note.admin.garbage', $papersAsha, $papersOwned.'/credit-notes/nope.pdf', 404);
// Reading a document writes nothing.
$billingEffects('invoice-documents.effects', <<<'SQL'
    select json_build_object('settings', (select revision from public.billing_settings where id = 1),
        'invoices', (select json_agg(json_build_array(number, status, updated_at) order by id) from public.billing_invoices where id between 9871 and 9876),
        'events', (select count(*) from public.activity_log where subject_uuid in (select uuid from public.billing_invoices where id between 9871 and 9876)))::text as effects
    SQL);
$billingKeepOrder('invoice-documents');
DB::unprepared(<<<'SQL'
    delete from public.billing_credit_notes where invoice_id between 9871 and 9876;
    delete from public.billing_invoice_usage where invoice_id between 9871 and 9876;
    delete from public.billing_invoice_lines where invoice_id between 9871 and 9876;
    delete from public.billing_invoices where id between 9871 and 9876;
    delete from public.billing_account_owners where billing_account_id in (9871, 9872);
    delete from public.billing_accounts where id in (9871, 9872);
    SQL);
DB::table('billing_settings')->where('id', 1)->update((array) $papersSettings);
