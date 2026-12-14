<?php

declare(strict_types=1);

/*
 * Mail about an organization in its billing account's brand (spec 041, Part 17b; spec
 * 036, research R11). Run by record-examples.php in its scope. Asha invites people into
 * Acme Manufacturing, whose account Acme Group has the brand "Acme Monitor" in effect,
 * and Nora accepts an invitation there; each mail PHP sent is kept with its sender,
 * subject, HTML and text (`branded-mail.mails.*`), for the Go tests to compare theirs
 * with. The brand is set as `branded-mail.setup` writes it, so the Go tests start from
 * the same; the account's own portal addresses are released there, so the Go tests may
 * run with portal addresses on throughout. Each step changes one thing:
 *
 * - `store`: the brand's logo and support link, on the platform's portal;
 * - `resend`: an expired invitation sent again;
 * - `own-logo`: the organization's own logo heads the mail instead of the brand's;
 * - `no-logo`: a brand with neither logo nor support link: its name heads the mail;
 * - `address`: portal addresses on, the account's name serving in place of its own
 *   (`address-on`): links open there, the logo still comes from the platform's API host;
 * - `domain`: its custom domain serving too (`domain-on`): links and the logo there;
 *   both are released again after (`addresses-off`);
 * - `plain`: the brand's allowance off (`brand-off`): the platform's mail again;
 * - `accept`: Nora joins and is welcomed in the brand.
 *
 * Everything is put back afterwards.
 */

use App\Domain\Administration\Notifications\OrganizationWelcomeNotification;
use Illuminate\Mail\Markdown;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;

$app = $boot();
$brandedBefore = [
    'override' => DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', 'branding')->value('value'),
    'brand' => (array) DB::table('brands')->where('billing_account_id', $branded->getKey())->first(['product_name', 'logo_asset_id', 'support_url']),
    'logo' => DB::table('organizations')->where('id', $acme->getKey())->value('logo_asset_id'),
    'invitations' => (int) DB::table('organization_invitations')->max('id'),
    'jobs' => (int) DB::table('jobs')->max('id'),
    'eve' => (array) DB::table('organization_invitations')->where('uuid', $eve)->first(['token_hash', 'expires_at', 'updated_at']),
    'addresses' => DB::table('portal_addresses')->where('billing_account_id', $branded->getKey())->pluck('state', 'id')->all(),
    'domains' => DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', 'custom_domain')->value('value'),
];
$brandedStep = static function (string $name, string $sql) use (&$examples): void {
    DB::unprepared($sql);
    $examples['branded-mail.'.$name] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
};
$brandedStep('setup', <<<SQL
    insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
        values ({$branded->getKey()}, 'branding', 1, 'recorded example', {$super->getKey()}, '2026-01-02 09:00:00', '2026-01-02 09:00:00')
        on conflict (billing_account_id, kind) do update set value = 1;
    insert into public.brand_assets (uuid, billing_account_id, organization_id, role, content_hash, variants, created_at, updated_at) values
        ('0b0e0000-0000-4000-8000-00000000b001', {$branded->getKey()}, null, 'logo', repeat('ab', 32),
            '{"logo": {"path": "brand/branded-mail-brand.png", "width": 320, "height": 80, "bytes": 1024}}', '2026-01-02 09:00:00', '2026-01-02 09:00:00'),
        ('0b0e0000-0000-4000-8000-00000000b002', null, {$acme->getKey()}, 'logo', repeat('cd', 32),
            '{"logo": {"path": "brand/branded-mail-own.png", "width": 200, "height": 60, "bytes": 1024}}', '2026-01-02 09:00:00', '2026-01-02 09:00:00');
    update public.brands set product_name = 'Acme Monitor', support_url = 'https://help.example.test/acme?from=mail&topic=(invites)',
        logo_asset_id = (select id from public.brand_assets where uuid = '0b0e0000-0000-4000-8000-00000000b001')
        where billing_account_id = {$branded->getKey()};
    update public.organizations set logo_asset_id = null where id = {$acme->getKey()};
    update public.portal_addresses set state = 'released' where billing_account_id = {$branded->getKey()} and state not in ('released', 'lapsed');
    insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
        values ('0b0e0000-0000-4000-8000-000000000041', {$acme->getKey()}, 'nobody@example.test', '[{$memberRole}]', encode(sha256('invitation-41'), 'hex'),
            {$admin->getKey()}, '2099-01-01 00:00:00', false, '2026-01-11 09:00:00', '2026-01-11 09:00:00');
    SQL);
// Each person may send 20 a minute and each organization 200 a day: counted afresh here.
RateLimiter::clear(md5('organization-invitations'.'invitations-user:'.$admin->getKey()));
RateLimiter::clear(md5('organization-invitations'.'invitations-organization:'.$acme->getKey()));

// The mails the last request sent, as the PHP application sent them.
$brandedMails = static function (string $name) use (&$examples): void {
    $transport = app('mail.manager')->mailer('array')->getSymfonyTransport();
    $examples['branded-mail.mails.'.$name] = ['request' => ['method' => 'MAILS', 'path' => '', 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $transport->messages()->map(static function ($sent): array {
            $email = $sent->getOriginalMessage();

            return [
                'from' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getFrom()),
                'to' => array_map(fn ($a) => ['email' => $a->getAddress(), 'name' => $a->getName()], $email->getTo()),
                'subject' => $email->getSubject(),
                'html' => $email->getHtmlBody(),
                'text' => $email->getTextBody(),
            ];
        })->values()->all()]];
    $transport->flush();
};
$brandedInvite = '/api/v1/organizations/'.$acme->uuid.'/invitations';
$brandedSend = static function (string $name, string $email) use ($expect, &$examples, $brandedMails, $brandedInvite, &$brandedSession, $memberRole): void {
    $expect($brandedSession->send('branded-mail.'.$name, 'POST', $brandedInvite, ['email' => $email, 'role_ids' => [$memberRole]]), 201, 'a branded invitation: '.$name);
    $examples['branded-mail.'.$name]['moments'] = ['data.expires_at'];
    $examples['branded-mail.'.$name]['generated'] = ['data.uuid'];
    $brandedMails($name);
};

$brandedSession = $browser();
$brandedSession->signIn('branded-mail.login.admin', $admin->email);
$brandedSend('store', 'branded.person@example.test');
$expect($brandedSession->send('branded-mail.resend', 'POST', $brandedInvite.'/'.$eve.'/resend'), 200, 'a branded invitation sent again');
$examples['branded-mail.resend']['moments'] = ['data.expires_at'];
$brandedMails('resend');

$brandedStep('own-logo.on', "update public.organizations set logo_asset_id = (select id from public.brand_assets where uuid = '0b0e0000-0000-4000-8000-00000000b002') where id = {$acme->getKey()}");
$brandedSend('own-logo', 'own.logo@example.test');
$brandedStep('no-logo.on', "update public.organizations set logo_asset_id = null where id = {$acme->getKey()};
    update public.brands set logo_asset_id = null, support_url = null where billing_account_id = {$branded->getKey()}");
$brandedSend('no-logo', 'no.logo@example.test');
$brandedStep('address-on', "update public.brands set support_url = 'mailto:help@example.test',
        logo_asset_id = (select id from public.brand_assets where uuid = '0b0e0000-0000-4000-8000-00000000b001') where billing_account_id = {$branded->getKey()};
    insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, created_at, updated_at)
        values ('0b0e0000-0000-4000-8000-00000000b011', {$branded->getKey()}, 'name', 'acme-mail.portal.example.test', 'active', '2026-01-02 09:00:00', '2026-01-02 09:00:00')");
$addresses('on', 'portal.example.test');
$brandedSend('address', 'address.person@example.test');
$brandedStep('domain-on', "insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
        values ({$branded->getKey()}, 'custom_domain', 1, 'recorded example', {$super->getKey()}, '2026-01-02 09:00:00', '2026-01-02 09:00:00')
        on conflict (billing_account_id, kind) do update set value = 1;
    insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, created_at, updated_at)
        values ('0b0e0000-0000-4000-8000-00000000b012', {$branded->getKey()}, 'domain', 'mail.acme.example.test', 'active', '2026-01-02 09:00:00', '2026-01-02 09:00:00')");
$brandedSend('domain', 'domain.person@example.test');
$addresses('off', '');
$brandedStep('addresses-off', "update public.portal_addresses set state = 'released'
    where uuid in ('0b0e0000-0000-4000-8000-00000000b011', '0b0e0000-0000-4000-8000-00000000b012')");
$brandedStep('brand-off', "update public.billing_allowance_overrides set value = 0 where billing_account_id = {$branded->getKey()} and kind = 'branding'");
$brandedSend('plain', 'plain.person@example.test');
$brandedStep('brand-on', "update public.billing_allowance_overrides set value = 1 where billing_account_id = {$branded->getKey()} and kind = 'branding'");

// Nora joins Acme; PHP queues her welcome, which is written here as its worker sends it.
$brandedNora = $browser();
$brandedNora->signIn('branded-mail.login.nora', $nobody->email);
$expect($brandedNora->send('branded-mail.accept', 'POST', '/api/v1/invitations/invitation-41/accept'), 200, 'a branded invitation accepted');
$welcomes = [];
foreach (DB::table('jobs')->where('id', '>', $brandedBefore['jobs'])->orderBy('id')->get() as $job) {
    $command = unserialize(json_decode($job->payload, true, 512, JSON_THROW_ON_ERROR)['data']['command']);
    if (! $command->notification instanceof OrganizationWelcomeNotification) {
        continue;
    }
    foreach ($command->notifiables as $notifiable) {
        $message = $command->notification->toMail($notifiable);
        $markdown = app(Markdown::class);
        $welcomes[] = [
            'from' => $message->from === [] ? [] : [['email' => $message->from[0], 'name' => $message->from[1]]],
            'to' => [['email' => $notifiable->email, 'name' => '']],
            'subject' => $message->subject,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];
    }
}
$examples['branded-mail.mails.accept'] = ['request' => ['method' => 'MAILS', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $welcomes]];

// Back as they were.
DB::table('jobs')->where('id', '>', $brandedBefore['jobs'])->delete();
DB::table('organization_user')->where('user_id', $nobody->getKey())->where('organization_id', $acme->getKey())->delete();
DB::table('model_has_roles')->where('model_id', $nobody->getKey())->where('organization_id', $acme->getKey())->delete();
DB::table('organization_invitations')->where('id', '>', $brandedBefore['invitations'])->delete();
DB::table('organization_invitations')->where('uuid', $eve)->update($brandedBefore['eve']);
DB::table('activity_log')->where('event', 'like', 'organization.invitation.%')->delete();
DB::table('portal_addresses')->whereIn('uuid', ['0b0e0000-0000-4000-8000-00000000b011', '0b0e0000-0000-4000-8000-00000000b012'])->delete();
foreach ($brandedBefore['addresses'] as $id => $state) {
    DB::table('portal_addresses')->where('id', $id)->update(['state' => $state]);
}
foreach (['custom_domain' => $brandedBefore['domains'], 'branding' => $brandedBefore['override']] as $kind => $value) {
    $override = DB::table('billing_allowance_overrides')->where('billing_account_id', $branded->getKey())->where('kind', $kind);
    $value === null ? $override->delete() : $override->update(['value' => $value]);
}
DB::table('brands')->where('billing_account_id', $branded->getKey())->update($brandedBefore['brand']);
DB::table('organizations')->where('id', $acme->getKey())->update(['logo_asset_id' => $brandedBefore['logo']]);
DB::table('brand_assets')->whereIn('uuid', ['0b0e0000-0000-4000-8000-00000000b001', '0b0e0000-0000-4000-8000-00000000b002'])->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $nobody->getKey()])->delete();
RateLimiter::clear(md5('organization-invitations'.'invitations-user:'.$admin->getKey()));
RateLimiter::clear(md5('organization-invitations'.'invitations-organization:'.$acme->getKey()));
