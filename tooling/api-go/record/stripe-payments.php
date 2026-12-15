<?php

declare(strict_types=1);

/*
 * Card payments through Stripe (spec 041, Part 13k; spec 029 US7, FR-040 to FR-045): an
 * owner's card and online payments, Stripe's signed events, the charge job and Check with
 * Stripe. Run by record-examples.php, in its scope.
 *
 * Stripe is a fake: each step's example keeps, in order, what PHP asked it and what it
 * answered (`stripe`), so the Go test's fake answers the same and compares what it is
 * asked. A signed event says how many seconds ago it was signed (`signed`), because a
 * signature holds only near its time and for exactly the bytes sent.
 *
 * Two groups from the same rows: `stripe-off` with no Stripe keys, then
 * `stripe-payments`. Card Works (owned by Asha) has an invoice for each case and is past
 * due for one of them; Other Card Works is nobody's; Trial Card Works, Asha's too, has a
 * trial that ended without a card. Everything is removed at the end.
 */

use App\Domain\Billing\Jobs\ChargeInvoice;
use Illuminate\Support\Facades\DB;
use Stripe\ApiRequestor;
use Stripe\Exception\ApiConnectionException;
use Stripe\HttpClient\ClientInterface;
use Stripe\Util\Util;

const STRIPE_RECORDED_SECRET = 'whsec_recorded_only';
const STRIPE_CARD_WORKS = '0b1a0000-0000-4000-8000-000000097501';
const STRIPE_OTHER_WORKS = '0b1a0000-0000-4000-8000-000000097502';
const STRIPE_TRIAL_WORKS = '0b1a0000-0000-4000-8000-000000097503';

$stripeSetup = <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.billing_accounts (id, uuid, name, contact_email, stripe_id, past_due_since, created_at, updated_at) values
            (9751, '0b1a0000-0000-4000-8000-000000097501', 'Card Works & Sons', 'card@example.test', null, '2026-02-01 00:00:00+00', '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00'),
            (9752, '0b1a0000-0000-4000-8000-000000097502', 'Other Card Works', null, 'cus_other', null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00'),
            (9753, '0b1a0000-0000-4000-8000-000000097503', 'Trial Card Works', null, null, null, '2025-01-02 09:00:00+00', '2025-01-02 09:00:00+00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values
            (9751, asha, null, '2025-01-02 09:00:00+00'), (9753, asha, null, '2025-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9751, '0b1a0000-0000-4000-8000-000000097580', 'Card Plan', null, null, '2025-01-03 10:00:00+00', '2025-01-03 10:00:00+00');
        insert into public.billing_plan_assignments (id, uuid, billing_account_id, billing_plan_id, kind, started_at, ended_at) values
            (97511, '0b1a0000-0000-4000-8000-000000097581', 9753, 9751, 'trial_unpaid', '2026-01-05 08:00:00+00', null);
        insert into public.billing_invoices (id, uuid, billing_account_id, month, status, number, usage_incomplete, currency,
                subtotal, tax, total, credit_applied, amount_due, due_at, payment_status, drafted_at, issued_at, created_at, updated_at)
            select 97500 + n, ('0b1a0000-0000-4000-8000-0000000976' || n)::uuid, account, make_date(2020 + n / 12, n % 12 + 1, 1), state, number, false, 'USD',
                due, 0, due, 0, due, due_at::timestamptz, payment, '2026-01-01 01:00:00+00', case when state = 'issued' then '2026-01-02 09:30:00+00'::timestamptz end,
                '2026-01-01 01:00:00+00', '2026-01-02 09:30:00+00'
            from (values
                (11, 9751, 'issued', 'CARD-11', 5000, '2099-01-31', 'pending'),
                (12, 9751, 'draft', null, 100, null, 'pending'),
                (13, 9751, 'issued', 'CARD-13', 49, '2099-01-31', 'pending'),
                (14, 9751, 'issued', 'CARD-14', 900, '2099-01-31', 'pending'),
                (15, 9751, 'issued', 'CARD-15', 300, '2099-01-31', 'paid'),
                (16, 9751, 'issued', 'CARD-16', 70000, '2026-01-31', 'pending'),
                (17, 9751, 'issued', 'CARD-17', 800, '2099-01-31', 'pending'),
                (18, 9751, 'issued', 'CARD-18', 600, '2099-01-31', 'pending'),
                (19, 9751, 'issued', 'CARD-19', 650, '2099-01-31', 'pending'),
                (20, 9751, 'issued', 'CARD-20', 500, '2099-01-31', 'pending'),
                (21, 9751, 'issued', 'CARD-21', 400, '2099-01-31', 'pending'),
                (22, 9751, 'issued', 'CARD-22', 450, '2099-01-31', 'pending'),
                (23, 9751, 'issued', 'CARD-23', 460, '2099-01-31', 'pending'),
                (24, 9751, 'issued', 'CARD-24', 470, '2099-01-31', 'pending'),
                (25, 9751, 'issued', 'CARD-25', 480, '2099-01-31', 'pending'),
                (31, 9752, 'issued', 'CARD-31', 300, '2099-01-31', 'pending')
            ) as invoice (n, account, state, number, due, due_at, payment);
        insert into public.billing_payments (uuid, invoice_id, amount, method, provider_reference, attempt, status, status_at, created_at, updated_at) values
            ('0b1a0000-0000-4000-8000-000000097714', 97514, 900, 'checkout', 'pi_slow', 0, 'pending', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000097715', 97515, 300, 'outside', null, 0, 'succeeded', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000097718', 97518, 600, 'card', null, 1, 'pending', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000097719', 97519, 650, 'card', null, 1, 'pending', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
            ('0b1a0000-0000-4000-8000-000000097720', 97520, 500, 'card', null, 1, 'pending', now(), now(), now());
    end
    $$
    SQL;
$stripeRemove = static function (): void {
    DB::unprepared(<<<'SQL'
        do $$
        begin
            delete from public.activity_log where subject_uuid in (select uuid from public.billing_invoices where billing_account_id between 9751 and 9753
                union all select uuid from public.billing_accounts where id between 9751 and 9753);
            delete from public.billing_provider_events where provider_event_id like 'evt_recorded_%';
            delete from public.billing_notices where billing_account_id between 9751 and 9753;
            delete from public.billing_account_credits where billing_account_id between 9751 and 9753;
            delete from public.billing_payments where invoice_id between 97500 and 97599;
            delete from public.billing_invoices where billing_account_id between 9751 and 9753;
            delete from public.billing_plan_assignments where billing_account_id between 9751 and 9753;
            delete from public.billing_plans where id = 9751;
            delete from public.billing_account_owners where billing_account_id between 9751 and 9753;
            delete from public.billing_accounts where id between 9751 and 9753;
        end
        $$
        SQL);
};

/* Stripe, faked: the route's answer, or Stripe's 404; a status of 0 is no answer at all. */
$stripeFake = new class implements ClientInterface
{
    /** @var list<array<string, mixed>> */
    public array $asked = [];

    /** @var array<string, array{0: mixed, 1: int}> */
    private array $routes = [];

    public function on(string $route, mixed $answer, int $status = 200): void
    {
        $this->routes[$route] = [$answer, $status];
    }

    public function request($method, $absUrl, $headers, $params, $hasFile, $apiMode = 'v1', $maxNetworkRetries = null)
    {
        $path = (string) parse_url($absUrl, PHP_URL_PATH);
        [$answer, $status] = $this->routes[strtoupper($method).' '.$path]
            ?? [['error' => ['type' => 'invalid_request_error', 'message' => "No fake for {$method} {$path}"]], 404];
        $key = null;
        foreach ($headers as $header) {
            if (str_starts_with(strtolower($header), 'idempotency-key:')) {
                $key = trim(substr($header, strlen('idempotency-key:')));
            }
        }
        $body = is_string($answer) ? $answer : (string) json_encode($answer);
        $this->asked[] = ['method' => strtoupper($method), 'path' => $path, 'params' => Util::encodeParameters($params ?? []), 'key' => $key, 'status' => $status, 'body' => $body];
        if ($status === 0) {
            throw new ApiConnectionException('Could not connect to Stripe.');
        }

        return [$body, $status, ['request-id' => 'req_recorded']];
    }
};
ApiRequestor::setHttpClient($stripeFake);
$stripeEnv = static function (array $values): void {
    foreach (['STRIPE_SECRET', 'STRIPE_WEBHOOK_SECRET'] as $name) {
        if (isset($values[$name])) {
            putenv("{$name}={$values[$name]}");
            $_ENV[$name] = $_SERVER[$name] = $values[$name];
        } else {
            putenv($name);
            unset($_ENV[$name], $_SERVER[$name]);
        }
    }
};
$stripeEnvBefore = array_filter(['STRIPE_SECRET' => $_ENV['STRIPE_SECRET'] ?? null, 'STRIPE_WEBHOOK_SECRET' => $_ENV['STRIPE_WEBHOOK_SECRET'] ?? null]);
$stripeGroup = 'stripe-off';
$stripeStep = static function (string $name, object $session, string $method, string $path, ?array $body, int $status) use (&$stripeGroup, $billingStep, $stripeFake, &$examples): void {
    $stripeFake->asked = [];
    $name = $stripeGroup.'.'.$name;
    $billingStep($stripeGroup, $name, $session, $method, $path, $body, $status);
    if ($stripeFake->asked !== []) {
        $examples[$name]['stripe'] = $stripeFake->asked;
    }
};
// An event as Stripe sends it, signed `$ago` seconds ago; null: with `$header` as it is, or none.
$stripeEvent = static function (string $name, array $event, int $status, ?int $ago = 0, ?string $header = null) use (&$stripeGroup, $billingStep, $browser, $stripeFake, &$examples): void {
    $stripeFake->asked = [];
    $name = $stripeGroup.'.webhook.'.$name;
    if ($ago !== null) {
        $at = time() - $ago;
        $header = "t={$at},v1=".hash_hmac('sha256', $at.'.'.json_encode($event), STRIPE_RECORDED_SECRET);
    }
    $stripe = $browser();
    $asked = new class($stripe, $header)
    {
        public function __construct(private object $stripe, private ?string $header) {}

        public function send(string $name, string $method, string $path, ?array $body): int
        {
            return $this->stripe->send($name, $method, $path, $body, $this->header === null ? [] : ['Stripe-Signature' => $this->header]);
        }
    };
    $billingStep($stripeGroup, $name, $asked, 'POST', '/api/stripe/webhook', $event, $status);
    if ($ago !== null) {
        $examples[$name]['signed'] = $ago;
    }
    if ($stripeFake->asked !== []) {
        $examples[$name]['stripe'] = $stripeFake->asked;
    }
};
// The charge job, run as the worker runs it once: whether it failed, for the queue to try again.
$stripeCharge = static function (string $name, int $invoice, int $attempt, bool $fails) use (&$stripeGroup, &$billingOrders, $stripeFake, &$examples): void {
    $stripeFake->asked = [];
    $failed = false;
    try {
        app()->call([new ChargeInvoice($invoice, $attempt), 'handle']);
    } catch (Stripe\Exception\ApiErrorException) {
        $failed = true;
    }
    if ($failed !== $fails) {
        throw new RuntimeException("The charge {$name} ".($failed ? 'failed' : 'did not fail'));
    }
    $name = $stripeGroup.'.charge.'.$name;
    $billingOrders[$stripeGroup][] = $name;
    $examples[$name] = ['request' => ['method' => 'JOB', 'path' => '', 'body' => ['invoice' => $invoice, 'attempt' => $attempt], 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => ['failed' => $failed]],
        ...($stripeFake->asked === [] ? [] : ['stripe' => $stripeFake->asked])];
};
$stripeOwned = static fn (string $account, string $more): string => '/api/v1/billing-accounts/'.$account.$more;
$stripeInvoice = static fn (int $n): string => '0b1a0000-0000-4000-8000-0000000976'.$n;
$stripePay = static fn (int $n, string $more = ''): string => '/api/v1/billing-accounts/'.STRIPE_CARD_WORKS.'/invoices/0b1a0000-0000-4000-8000-0000000976'.$n.'/checkout'.$more;
$stripeReconcile = static fn (int $n): string => '/api/v1/admin/billing/invoices/0b1a0000-0000-4000-8000-0000000976'.$n.'/reconcile';
$stripeEventBody = static fn (string $id, string $type, array $object, array $previous = []): array => ['id' => 'evt_recorded_'.$id, 'object' => 'event', 'type' => $type,
    'data' => ['object' => $object] + ($previous === [] ? [] : ['previous_attributes' => $previous])];
$stripeIntent = static fn (string $id, string $status, ?int $invoice, int $amount, array $metadata = [], ?string $error = null): array => [
    'id' => $id, 'object' => 'payment_intent', 'status' => $status, 'amount' => $amount, 'amount_received' => $status === 'succeeded' ? $amount : 0, 'currency' => 'usd',
    'metadata' => ($invoice === null ? [] : ['invoice_uuid' => $stripeInvoice($invoice), 'method' => 'card', 'attempt' => '1']) + $metadata,
    'last_payment_error' => $error === null ? null : ['message' => $error],
];
$stripeEffects = <<<'SQL'
    select json_build_object(
        'accounts', (select json_agg(json_build_object('name', name, 'stripe_id', stripe_id, 'card', json_build_array(pm_type, pm_last_four, pm_expires), 'saved', pm_saved_at is not null,
            'past_due', past_due_since is not null) order by id) from public.billing_accounts where id between 9751 and 9753),
        'invoices', (select json_agg(json_build_object('number', number, 'payment_status', payment_status) order by id) from public.billing_invoices where id between 97500 and 97599),
        'payments', (select json_agg(json_build_object('invoice', i.number, 'amount', p.amount, 'method', p.method, 'reference', p.provider_reference, 'attempt', p.attempt,
            'status', p.status, 'reason', p.failure_reason, 'new', p.uuid::text not like '0b1a0000%', 'just_now', p.status_at > now() - interval '1 hour') order by i.id, p.id)
            from public.billing_payments p join public.billing_invoices i on i.id = p.invoice_id where i.id between 97500 and 97599),
        'credits', (select coalesce(json_agg(json_build_object('account', billing_account_id, 'amount', amount, 'invoice', invoice_id) order by id), '[]')
            from public.billing_account_credits where billing_account_id between 9751 and 9753),
        'plans', (select json_agg(json_build_object('kind', kind, 'open', ended_at is null) order by id) from public.billing_plan_assignments where billing_account_id = 9753),
        'notices', (select coalesce(json_agg(json_build_object('kind', n.kind, 'invoice', (select i.number from public.billing_payments p join public.billing_invoices i on i.id = p.invoice_id
            where n.key = 'payment:' || p.uuid), 'sent', n.sent_at is not null) order by n.id), '[]') from public.billing_notices n where n.billing_account_id between 9751 and 9753),
        'stripe_events', (select coalesce(json_agg(json_build_array(provider_event_id, type) order by provider_event_id collate "C"), '[]')
            from public.billing_provider_events where provider_event_id like 'evt_recorded_%'),
        'activity', (select coalesce(json_agg(json_build_object('event', a.event, 'by', (select email from public.users where id = a.causer_id), 'organization', a.organization_id,
            'subject', a.subject_type, 'name', a.subject_name, 'details', a.properties::jsonb - 'at') order by a.id), '[]') from public.activity_log a
            where a.subject_uuid in (select uuid from public.billing_invoices where id between 97500 and 97599 union all select uuid from public.billing_accounts where id between 9751 and 9753))
    )::text as effects
    SQL;

/* ------------------------------------------------------------ payments off */

$stripeEnv([]);
$billingSQL('stripe-off.setup', $stripeSetup);
[$stripeGuest, $stripeAsha, $stripeMona] = $billingPeople('stripe-off');
$stripeStep('card.admin', $stripeAsha, 'POST', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method/checkout'), null, 404);
$stripeStep('remove.admin', $stripeAsha, 'DELETE', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method'), null, 404);
$stripeStep('pay.admin', $stripeAsha, 'POST', $stripePay(11), null, 404);
$stripeStep('returned.admin', $stripeAsha, 'POST', $stripePay(11, '/returned'), ['session' => 'cs_1'], 404);
$stripeStep('returned.admin.check', $stripeAsha, 'POST', $stripePay(11, '/returned'), [], 422);
$stripeStep('reconcile.manager', $stripeMona, 'POST', $stripeReconcile(14), null, 404);
$stripeEvent('unsigned', $stripeEventBody('off', 'payment_intent.succeeded', $stripeIntent('pi_off', 'succeeded', 11, 5000)), 404, null);
$billingEffects('stripe-off.effects', $stripeEffects);
$billingKeepOrder('stripe-off');
$stripeRemove();

/* ------------------------------------------------------------- payments on */

$stripeJobsBefore = (int) DB::table('jobs')->max('id');
$stripeEnv(['STRIPE_SECRET' => 'sk_test_recorded_only', 'STRIPE_WEBHOOK_SECRET' => STRIPE_RECORDED_SECRET]);
$stripeGroup = 'stripe-payments';
$billingSQL('stripe-payments.setup', $stripeSetup);
[$stripeGuest, $stripeAsha, $stripeMona] = $billingPeople('stripe-payments');

$stripeStep('page.guest', $stripeGuest, 'GET', '/sanctum/csrf-cookie', null, 204);

/* Who may: an owner, and nobody else, platform staff included. */
foreach (['guest' => [$stripeGuest, STRIPE_CARD_WORKS, 401], 'manager' => [$stripeMona, STRIPE_CARD_WORKS, 404], 'admin.other' => [$stripeAsha, STRIPE_OTHER_WORKS, 404],
    'admin.unknown' => [$stripeAsha, BILLING_NOBODY, 404], 'admin.garbage' => [$stripeAsha, 'nope', 404]] as $case => [$session, $account, $status]) {
    $stripeStep("card.{$case}", $session, 'POST', $stripeOwned($account, '/payment-method/checkout'), null, $status);
    $stripeStep("remove.{$case}", $session, 'DELETE', $stripeOwned($account, '/payment-method'), null, $status);
    $stripeStep("pay.{$case}", $session, 'POST', $stripeOwned($account, '/invoices/'.$stripeInvoice($case === 'admin.other' ? 31 : 11).'/checkout'), null, $status);
    $stripeStep("returned.{$case}", $session, 'POST', $stripeOwned($account, '/invoices/'.$stripeInvoice($case === 'admin.other' ? 31 : 11).'/checkout/returned'), ['session' => 'cs_1'], $status);
}
$stripeStep('returned.guest.check', $stripeGuest, 'POST', $stripePay(11, '/returned'), [], 401);
$stripeStep('returned.manager.check', $stripeMona, 'POST', $stripePay(11, '/returned'), [], 422);

/* Saving a card: Stripe's customer the first time, then the page. */
$stripeStep('remove.admin.no-customer', $stripeAsha, 'DELETE', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method'), null, 204);
$stripeFake->on('POST /v1/customers', ['error' => ['type' => 'api_error', 'message' => 'Stripe is down.']], 500);
$stripeStep('card.admin.stripe-down', $stripeAsha, 'POST', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method/checkout'), null, 500);
$stripeFake->on('POST /v1/customers', ['id' => 'cus_card', 'object' => 'customer']);
$stripeFake->on('POST /v1/checkout/sessions', ['id' => 'cs_setup', 'object' => 'checkout.session', 'url' => 'https://checkout.stripe.test/c/cs_setup#a/b']);
$stripeStep('card.admin.first', $stripeAsha, 'POST', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method/checkout'), null, 200);
$stripeFake->on('GET /v1/customers/cus_card', ['id' => 'cus_card', 'object' => 'customer', 'invoice_settings' => ['default_payment_method' => 'pm_old']]);
$stripeStep('card.admin.again', $stripeAsha, 'POST', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method/checkout'), null, 200);
$stripeFake->on('POST /v1/customers', ['id' => 'cus_trial', 'object' => 'customer']);
$stripeStep('card.admin.no-contact', $stripeAsha, 'POST', $stripeOwned(STRIPE_TRIAL_WORKS, '/payment-method/checkout'), null, 200);

/* Signatures. */
$stripeForged = $stripeEventBody('forged', 'payment_intent.succeeded', $stripeIntent('pi_forged', 'succeeded', 11, 5000));
$stripeEvent('unsigned', $stripeForged, 403, null);
$stripeEvent('no-time', $stripeForged, 403, null, 'v1=abc');
$stripeEvent('no-signature', $stripeForged, 403, null, 't='.time().',v0=abc');
$stripeEvent('wrong-signature', $stripeForged, 403, null, 't='.time().',v1=0000');
$stripeEvent('too-old', $stripeForged, 403, 1000);
$stripeEvent('too-new', $stripeForged, 403, -1000);

/* A card saved on Stripe's page. */
$stripeSaved = static fn (string $id, string $account, string $customer, ?string $setup): array => $stripeEventBody($id, 'checkout.session.completed', [
    'id' => 'cs_setup', 'object' => 'checkout.session', 'mode' => 'setup', 'customer' => $customer, 'setup_intent' => $setup, 'metadata' => ['billing_account_uuid' => $account]]);
$stripeFake->on('GET /v1/setup_intents/seti_card', ['error' => ['type' => 'api_error', 'message' => 'Stripe is down.']], 503);
$stripeEvent('setup.stripe-down', $stripeSaved('setup', STRIPE_CARD_WORKS, 'cus_card', 'seti_card'), 500);
$stripeFake->on('GET /v1/setup_intents/seti_card', ['id' => 'seti_card', 'object' => 'setup_intent', 'payment_method' => ['id' => 'pm_card', 'object' => 'payment_method', 'type' => 'card',
    'card' => ['brand' => 'visa', 'last4' => '4242', 'exp_month' => 3, 'exp_year' => 2031]]]);
$stripeFake->on('POST /v1/customers/cus_card', ['id' => 'cus_card', 'object' => 'customer']);
$stripeFake->on('POST /v1/payment_methods/pm_old/detach', ['id' => 'pm_old', 'object' => 'payment_method']);
$stripeEvent('setup', $stripeSaved('setup', STRIPE_CARD_WORKS, 'cus_card', 'seti_card'), 200);
$stripeEvent('setup.duplicate', $stripeSaved('setup', STRIPE_CARD_WORKS, 'cus_card', 'seti_card'), 200);
$stripeEvent('setup.unknown-account', $stripeSaved('setup_unknown', BILLING_NOBODY, 'cus_card', 'seti_card'), 200);
$stripeEvent('setup.no-setup-intent', $stripeSaved('setup_bare', STRIPE_CARD_WORKS, 'cus_card', null), 200);
$stripeFake->on('GET /v1/customers/cus_trial', ['id' => 'cus_trial', 'object' => 'customer', 'invoice_settings' => ['default_payment_method' => null]]);
$stripeFake->on('POST /v1/customers/cus_trial', ['id' => 'cus_trial', 'object' => 'customer']);
$stripeFake->on('GET /v1/setup_intents/seti_link', ['id' => 'seti_link', 'object' => 'setup_intent', 'payment_method' => ['id' => 'pm_link', 'object' => 'payment_method', 'type' => 'link']]);
$stripeEvent('setup.trial-unpaid', $stripeSaved('setup_trial', STRIPE_TRIAL_WORKS, 'cus_trial', 'seti_link'), 200);
$stripeFake->on('GET /v1/customers/cus_card', ['id' => 'cus_card', 'object' => 'customer', 'invoice_settings' => ['default_payment_method' => ['id' => 'pm_card', 'object' => 'payment_method']]]);

/* Events that change nothing. */
$stripeEvent('ignored', $stripeEventBody('ignored', 'charge.refunded', ['id' => 'ch_1']), 200);
foreach (['customer.subscription.created', 'customer.subscription.updated', 'customer.subscription.deleted', 'customer.updated', 'customer.deleted',
    'payment_method.automatically_updated', 'invoice.payment_action_required', 'invoice.payment_succeeded'] as $type) {
    $stripeEvent('handled.'.$type, $stripeEventBody('handled', $type, ['id' => 'x_1', 'object' => 'thing', 'customer' => 'cus_card', 'invoice_settings' => ['default_payment_method' => null]]), 200);
}
$stripeEvent('not-ours', $stripeEventBody('not_ours', 'payment_intent.succeeded', $stripeIntent('pi_not_ours', 'succeeded', null, 500)), 200);
$stripeEvent('draft', $stripeEventBody('draft', 'payment_intent.succeeded', $stripeIntent('pi_draft', 'succeeded', 12, 100)), 200);
$stripeEvent('detached.still-default', $stripeEventBody('detached_still', 'payment_method.detached', ['id' => 'pm_other', 'object' => 'payment_method', 'customer' => null], ['customer' => 'cus_card']), 200);
$stripeEvent('detached.unknown-customer', $stripeEventBody('detached_unknown', 'payment_method.detached', ['id' => 'pm_other', 'object' => 'payment_method', 'customer' => 'cus_nobody']), 200);
$stripeEvent('detached.trial', $stripeEventBody('detached_trial', 'payment_method.detached', ['id' => 'pm_link', 'object' => 'payment_method', 'customer' => null], ['customer' => 'cus_trial']), 200);

/* Stripe's page for an invoice. */
$stripeStep('pay.admin.draft', $stripeAsha, 'POST', $stripePay(12), null, 404);
$stripeStep('pay.admin.elsewhere', $stripeAsha, 'POST', $stripePay(31), null, 404);
$stripeStep('pay.admin.small', $stripeAsha, 'POST', $stripePay(13), null, 409);
$stripeStep('pay.admin.processing', $stripeAsha, 'POST', $stripePay(14), null, 409);
$stripeStep('pay.admin.paid', $stripeAsha, 'POST', $stripePay(15), null, 409);
$stripeFake->on('POST /v1/checkout/sessions', ['error' => ['type' => 'invalid_request_error', 'message' => 'No such customer.']], 400);
$stripeStep('pay.admin.refused', $stripeAsha, 'POST', $stripePay(11), null, 500);
$stripeFake->on('POST /v1/checkout/sessions', ['id' => 'cs_pay', 'object' => 'checkout.session', 'url' => 'https://checkout.stripe.test/c/cs_pay']);
$stripeStep('pay.admin.page', $stripeAsha, 'POST', $stripePay(11), null, 200);

/* Back from it. */
foreach (['empty' => [], 'other' => ['session' => 'pi_1'], 'type' => ['session' => ['cs_1']], 'long' => ['session' => 'cs_'.str_repeat('x', 253)]] as $case => $body) {
    $stripeStep("returned.admin.check.{$case}", $stripeAsha, 'POST', $stripePay(11, '/returned'), $body, 422);
}
$stripeStep('returned.admin.draft', $stripeAsha, 'POST', $stripePay(12, '/returned'), ['session' => 'cs_pay'], 404);
$stripeStep('returned.admin.unknown-session', $stripeAsha, 'POST', $stripePay(11, '/returned'), ['session' => 'cs_unknown'], 204);
$stripeBack = static fn (int $invoice, string $customer, mixed $intent): array => ['id' => 'cs_pay', 'object' => 'checkout.session', 'customer' => $customer,
    'metadata' => ['invoice_uuid' => $stripeInvoice($invoice)], 'payment_intent' => $intent];
$stripeOnPage = ['invoice_uuid' => $stripeInvoice(11), 'method' => 'checkout'];
foreach (['other-invoice' => $stripeBack(17, 'cus_card', $stripeIntent('pi_page', 'succeeded', 17, 800)), 'other-customer' => $stripeBack(11, 'cus_other', $stripeIntent('pi_page', 'succeeded', 11, 5000)),
    'not-started' => $stripeBack(11, 'cus_card', null), 'processing' => $stripeBack(11, 'cus_card', $stripeIntent('pi_page', 'processing', null, 5000, $stripeOnPage)),
    'failed' => $stripeBack(11, 'cus_card', $stripeIntent('pi_page', 'requires_payment_method', null, 5000, $stripeOnPage, 'Your card has insufficient funds.')),
    'paid' => $stripeBack(11, 'cus_card', $stripeIntent('pi_page', 'succeeded', null, 5000, $stripeOnPage))] as $case => $answer) {
    $stripeFake->on('GET /v1/checkout/sessions/cs_pay', $answer);
    if ($case === 'paid') {
        $stripeFake->on('GET /v1/checkout/sessions', ['object' => 'list', 'url' => '/v1/checkout/sessions', 'has_more' => false, 'data' => [
            ['id' => 'cs_elsewhere', 'object' => 'checkout.session', 'status' => 'open', 'metadata' => ['invoice_uuid' => $stripeInvoice(17)]],
            ['id' => 'cs_open', 'object' => 'checkout.session', 'status' => 'open', 'metadata' => ['invoice_uuid' => $stripeInvoice(11)]],
            ['id' => 'cs_bare', 'object' => 'checkout.session', 'status' => 'open', 'metadata' => []],
        ]]);
        $stripeFake->on('POST /v1/checkout/sessions/cs_open/expire', ['id' => 'cs_open', 'object' => 'checkout.session', 'status' => 'expired']);
    }
    $stripeStep("returned.admin.{$case}", $stripeAsha, 'POST', $stripePay(11, '/returned'), ['session' => 'cs_pay'], 204);
    if ($case === 'processing') {
        $stripeStep('pay.admin.just-started', $stripeAsha, 'POST', $stripePay(11), null, 409);
    }
}
$stripeEvent('page.after-returned', $stripeEventBody('page', 'payment_intent.succeeded', $stripeIntent('pi_page', 'succeeded', null, 5000, $stripeOnPage)), 200);
$stripeEvent('page.too-late', $stripeEventBody('page_late', 'payment_intent.payment_failed', $stripeIntent('pi_page', 'requires_payment_method', null, 5000, $stripeOnPage, 'Too late')), 200);
$stripeFake->on('GET /v1/checkout/sessions', ['object' => 'list', 'url' => '/v1/checkout/sessions', 'has_more' => false, 'data' => []]);

/* Paid on two pages: the second payment becomes account credit. */
$stripePaid = static fn (string $id, string $intent, int $invoice, int $total, string $status = 'paid'): array => $stripeEventBody($id, 'checkout.session.completed', ['id' => 'cs_'.$intent,
    'object' => 'checkout.session', 'mode' => 'payment', 'payment_status' => $status, 'payment_intent' => $intent, 'amount_total' => $total, 'metadata' => ['invoice_uuid' => $stripeInvoice($invoice)]]);
$stripeEvent('paid.not-yet', $stripePaid('unpaid', 'pi_first', 21, 400, 'unpaid'), 200);
$stripeEvent('paid.part', $stripePaid('part', 'pi_part', 21, 150), 200);
$stripeEvent('paid.rest', $stripePaid('first', 'pi_first', 21, 400), 200);
$stripeFake->on('GET /v1/checkout/sessions', ['error' => ['type' => 'api_error', 'message' => 'Stripe is down.']], 500);
$stripeEvent('paid.twice', $stripePaid('second', 'pi_second', 21, 400), 200);
$stripeFake->on('GET /v1/checkout/sessions', ['object' => 'list', 'url' => '/v1/checkout/sessions', 'has_more' => false, 'data' => []]);
// Another sum than the payment's is kept as received.
$stripeEvent('lost-charge-found', $stripeEventBody('found', 'payment_intent.succeeded', ['amount_received' => 480] + $stripeIntent('pi_found', 'succeeded', 20, 500,
    ['payment_uuid' => '0b1a0000-0000-4000-8000-000000097720'])), 200);

/* The charge job. */
$stripeCharge('nothing-owed', 97515, 1, false);
$stripeCharge('draft', 97512, 1, false);
$stripeCharge('small', 97513, 1, false);
$stripeCharge('processing', 97514, 1, false);
$stripeCharge('no-card', 97531, 1, false);
$stripeCharge('gone', 97599, 1, false);
$stripeDeclined = static fn (string $intent, int $invoice, int $attempt, int $amount): array => ['error' => ['type' => 'card_error', 'code' => 'card_declined', 'message' => 'Your card was declined.',
    'payment_intent' => ['metadata' => ['attempt' => (string) $attempt]] + $stripeIntent($intent, 'requires_payment_method', $invoice, $amount, [], 'Your card was declined.')]];
$stripeFake->on('POST /v1/payment_intents', $stripeDeclined('pi_16_1', 16, 1, 70000), 402);
$stripeCharge('declined', 97516, 1, false);
$stripeEvent('declined.event', $stripeEventBody('declined', 'payment_intent.payment_failed', $stripeIntent('pi_16_1', 'requires_payment_method', 16, 70000, [], 'Your card was declined.')), 200);
$stripeCharge('declined.again', 97516, 1, false);
$stripeFake->on('POST /v1/payment_intents', $stripeIntent('pi_16_2', 'succeeded', 16, 70000));
$stripeCharge('second-attempt', 97516, 2, false);
$stripeCharge('second-attempt.again', 97516, 2, false);
$stripeFake->on('POST /v1/payment_intents', ['error' => ['type' => 'api_error', 'message' => 'The answer was lost.']], 500);
$stripeCharge('lost', 97517, 1, true);
$stripeCharge('lost.next-attempt', 97517, 2, false);
$stripeFake->on('POST /v1/payment_intents', $stripeIntent('pi_17', 'processing', 17, 800));
$stripeCharge('lost.retried', 97517, 1, false);
$stripeEvent('lost.paid', $stripeEventBody('lost_paid', 'payment_intent.succeeded', $stripeIntent('pi_17', 'succeeded', 17, 800)), 200);
$stripeFake->on('POST /v1/payment_intents', ['error' => ['type' => 'invalid_request_error', 'code' => 'resource_missing', 'message' => 'No such PaymentMethod: pm_card']], 400);
$stripeCharge('refused', 97522, 1, false);
$stripeFake->on('POST /v1/payment_intents', '', 0);
$stripeCharge('no-answer', 97523, 1, true);
$stripeFake->on('POST /v1/payment_intents', ['error' => ['type' => 'card_error', 'message' => 'Your card was declined.']], 402);
$stripeCharge('declined-without-intent', 97524, 1, true);
$stripeFake->on('POST /v1/payment_intents', ['error' => ['type' => 'rate_limit_error', 'message' => 'Too many requests.']], 429);
$stripeCharge('rate-limited', 97525, 1, true);

/* Check with Stripe. */
$stripeStep('reconcile.guest', $stripeGuest, 'POST', $stripeReconcile(14), null, 401);
$stripeStep('reconcile.admin', $stripeAsha, 'POST', $stripeReconcile(14), null, 403);
$stripeStep('reconcile.manager.unknown', $stripeMona, 'POST', '/api/v1/admin/billing/invoices/'.BILLING_NOBODY.'/reconcile', null, 404);
$stripeStep('reconcile.manager.nothing-pending', $stripeMona, 'POST', $stripeReconcile(15), null, 200);
$stripeFake->on('GET /v1/payment_intents/pi_slow', ['error' => ['type' => 'api_error', 'message' => 'Stripe is down.']], 500);
$stripeStep('reconcile.manager.stripe-down', $stripeMona, 'POST', $stripeReconcile(14), null, 500);
$stripeFake->on('GET /v1/payment_intents/pi_slow', $stripeIntent('pi_slow', 'processing', 14, 900));
$stripeStep('reconcile.manager.still-processing', $stripeMona, 'POST', $stripeReconcile(14), null, 200);
$stripeFake->on('GET /v1/payment_intents/pi_slow', $stripeIntent('pi_slow', 'canceled', 14, 900));
$stripeStep('reconcile.manager.canceled', $stripeMona, 'POST', $stripeReconcile(14), null, 200);
$stripeSearch = static fn (array $found): array => ['object' => 'search_result', 'url' => '/v1/payment_intents/search', 'has_more' => false, 'data' => $found];
$stripeFake->on('GET /v1/payment_intents/search', $stripeSearch([$stripeIntent('pi_19', 'succeeded', 19, 650, ['payment_uuid' => '0b1a0000-0000-4000-8000-000000097719'])]));
$stripeStep('reconcile.manager.found', $stripeMona, 'POST', $stripeReconcile(19), null, 200);
$stripeFake->on('GET /v1/payment_intents/search', $stripeSearch([]));
$stripeStep('reconcile.manager.never-charged', $stripeMona, 'POST', $stripeReconcile(18), null, 200);
$stripeStep('reconcile.manager.not-searchable-yet', $stripeMona, 'POST', $stripeReconcile(23), null, 200);
foreach (['nothing-pending', 'still-processing', 'canceled', 'found', 'never-charged', 'not-searchable-yet'] as $case) {
    foreach ($examples["stripe-payments.reconcile.manager.{$case}"]['response']['body']->data->payments as $index => $payment) {
        if (! str_starts_with($payment->uuid, '0b1a0000')) {
            $examples["stripe-payments.reconcile.manager.{$case}"]['generated'][] = "data.payments.{$index}.uuid";
        }
    }
}

/* The card removed, here and at Stripe. */
$stripeFake->on('POST /v1/payment_methods/pm_card/detach', ['error' => ['type' => 'api_error', 'message' => 'Stripe is down.']], 500);
$stripeStep('remove.admin.stripe-down', $stripeAsha, 'DELETE', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method'), null, 500);
$stripeFake->on('POST /v1/payment_methods/pm_card/detach', ['id' => 'pm_card', 'object' => 'payment_method']);
$stripeStep('remove.admin.card', $stripeAsha, 'DELETE', $stripeOwned(STRIPE_CARD_WORKS, '/payment-method'), null, 204);
$stripeEvent('detached.already-forgotten', $stripeEventBody('detached_forgotten', 'payment_method.detached', ['id' => 'pm_card', 'object' => 'payment_method', 'customer' => null], ['customer' => 'cus_card']), 200);
$billingEffects('stripe-payments.effects', $stripeEffects);
$billingKeepOrder('stripe-payments');

/* What the owner was emailed. */
config(['mail.default' => 'array']);
app('mail.manager')->forgetMailers();
foreach (DB::table('jobs')->where('queue', 'alerts')->where('id', '>', $stripeJobsBefore)->orderBy('id')->get() as $row) {
    DB::table('jobs')->where('id', $row->id)->delete();
    app()->call([unserialize(json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR)->data->command), 'handle']);
}
$examples['stripe-payments.mails'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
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
$stripeRemove();
$stripeEnv($stripeEnvBefore);
ApiRequestor::setHttpClient(null);
