<?php

declare(strict_types=1);

/*
 * Platform staff create an organization (spec 041, Part 13e; spec 023, spec 028 FR-010,
 * spec 029 US8): on an existing billing account, or on a new one made with it, which
 * may start on a plan or a trial. Run by record-examples.php, in its scope.
 *
 * Starter is a live plan and Gone an archived one. Every organization made is called
 * "Made ..."; they, their accounts, roles and events are removed at the end.
 */

use Illuminate\Support\Facades\DB;

$billingSQL('platform-organization-store.setup', <<<'SQL'
    insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
        (9901, '0b1a0000-0000-4000-8000-000000009901', 'Starter', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00'),
        (9902, '0b1a0000-0000-4000-8000-000000009902', 'Gone', null, '2026-01-04 10:00:00+00', '2026-01-03 10:00:00+00', '2026-01-04 10:00:00+00');
    insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (9901, 'devices', 5), (9901, 'retention_days', 400);
    SQL);
[$storeGuest, $storeAsha, $storeMona] = $billingPeople('platform-organization-store');
$storeAcmeGroup = (string) DB::table('billing_accounts')->where('id', DB::table('organizations')->where('slug', 'acme-manufacturing')->value('billing_account_id'))->value('uuid');
$storeStarter = '0b1a0000-0000-4000-8000-000000009901';
$storeGone = '0b1a0000-0000-4000-8000-000000009902';
$storeStep = static function (string $name, object $session, ?array $body, int $status) use ($billingStep, &$examples): void {
    $billingStep('platform-organization-store', $name, $session, 'POST', '/api/v1/admin/organizations', $body, $status);
    if ($status === 201) {
        $examples[$name]['generated'][] = 'data.billing_account.uuid';
    }
};
$storeStep('platform-organization-store.guest', $storeGuest, ['name' => 'Made Guest', 'slug' => 'made-guest'], 419);
$storeStep('platform-organization-store.admin', $storeAsha, ['name' => 'Made Admin', 'slug' => 'made-admin'], 403);
$storeStep('platform-organization-store.admin.invalid', $storeAsha, [], 403);
foreach ([
    'empty' => [],
    'slug' => ['name' => str_repeat('n', 256), 'slug' => 'acme-manufacturing'],
    'slug-shape' => ['name' => 'Made Shape', 'slug' => 'made shape!'],
    'both-accounts' => ['name' => 'Made Both', 'slug' => 'made-both', 'billing_account_uuid' => 'nope', 'new_billing_account' => ['name' => 'Made Holdings']],
    'unknown-account' => ['name' => 'Made Unknown', 'slug' => 'made-unknown', 'billing_account_uuid' => BILLING_NOBODY],
    'account-text' => ['name' => 'Made Text', 'slug' => 'made-text', 'new_billing_account' => 'Made Holdings'],
    'account-keys' => ['name' => 'Made Keys', 'slug' => 'made-keys', 'new_billing_account' => ['name' => 'Made Holdings', 'phone' => '1']],
    'account-email' => ['name' => 'Made Email', 'slug' => 'made-email', 'new_billing_account' => ['contact_email' => 'not an address']],
    'plan-archived' => ['name' => 'Made Gone', 'slug' => 'made-gone', 'plan_uuid' => $storeGone],
    'plan-unknown' => ['name' => 'Made Nothing', 'slug' => 'made-nothing', 'plan_uuid' => BILLING_NOBODY],
    'plan-existing' => ['name' => 'Made Plan', 'slug' => 'made-plan', 'billing_account_uuid' => $storeAcmeGroup, 'plan_uuid' => $storeStarter],
    'trial-existing' => ['name' => 'Made Trial', 'slug' => 'made-trial', 'billing_account_uuid' => $storeAcmeGroup, 'trial' => ['plan_uuid' => $storeStarter]],
    'trial-and-plan' => ['name' => 'Made Trial', 'slug' => 'made-trial', 'plan_uuid' => $storeStarter, 'trial' => ['plan_uuid' => $storeStarter]],
    'trial-past' => ['name' => 'Made Trial', 'slug' => 'made-trial', 'trial' => ['ends_at' => '2020-01-01T00:00:00Z']],
    'trial-keys' => ['name' => 'Made Trial', 'slug' => 'made-trial', 'trial' => ['plan_uuid' => $storeGone, 'card' => true, 'ends_at' => 'soon']],
] as $case => $body) {
    $storeStep("platform-organization-store.check.{$case}", $storeMona, $body, 422);
}
$storeStep('platform-organization-store.default', $storeMona, ['name' => 'Made Default', 'slug' => 'made-default'], 201);
$storeStep('platform-organization-store.existing', $storeMona, ['name' => 'Made Branch', 'slug' => 'made-branch', 'billing_account_uuid' => $storeAcmeGroup, 'new_billing_account' => null], 201);
$storeStep('platform-organization-store.planned', $storeMona, ['name' => 'Made Plant', 'slug' => 'made-plant',
    'new_billing_account' => ['name' => 'Made Holdings', 'contact_email' => 'holdings@example.test'], 'plan_uuid' => $storeStarter], 201);
$storeStep('platform-organization-store.trial', $storeMona, ['name' => 'Made Pilot', 'slug' => 'made-pilot',
    'new_billing_account' => ['name' => 'Made Pilot Group'], 'trial' => ['plan_uuid' => $storeStarter, 'ends_at' => '2031-03-01T00:00:00Z']], 201);
$storeStep('platform-organization-store.open-trial', $storeMona, ['name' => 'Made Open', 'slug' => 'made-open', 'trial' => ['plan_uuid' => $storeStarter, 'ends_at' => null]], 201);
$storeStep('platform-organization-store.check.taken', $storeMona, ['name' => 'Made Default', 'slug' => 'made-default'], 422);
$billingEffects('platform-organization-store.effects', <<<'SQL'
    select json_build_object(
        'organizations', (select coalesce(json_agg(json_build_object('name', o.name, 'slug', o.slug, 'account', a.name, 'contact', a.contact_email,
            'roles', (select json_agg(json_build_object('name', r.name, 'display', r.display_name, 'default', r.is_default,
                'permissions', (select count(*) from public.role_has_permissions granted where granted.role_id = r.id)) order by r.name)
                from public.roles r where r.organization_id = o.id),
            'assigned', (select json_agg(json_build_object('by', (select email from public.users where id = x.assigned_by), 'name', x.organization_name,
                'ended', x.ended_at is not null, 'at_creation', x.started_at = o.created_at)) from public.billing_account_assignments x where x.organization_id = o.id),
            'plans', (select coalesce(json_agg(json_build_object('plan', p.name, 'kind', pa.kind, 'ends', pa.trial_ends_at, 'ended', pa.ended_at is not null,
                'by', (select email from public.users where id = pa.assigned_by)) order by pa.id), '[]')
                from public.billing_plan_assignments pa join public.billing_plans p on p.id = pa.billing_plan_id
                where pa.billing_account_id = a.id and p.id in (9901, 9902))) order by o.slug), '[]')
            from public.organizations o join public.billing_accounts a on a.id = o.billing_account_id where o.slug like 'made-%'),
        'events', (select coalesce(json_agg(json_build_object('action', event, 'by', (select email from public.users where id = causer_id),
            'organization', (select slug from public.organizations where id = organization_id), 'subject', subject_name,
            'details', properties #- '{billing_account,uuid}') order by id), '[]')
            from public.activity_log where organization_id in (select id from public.organizations where slug like 'made-%')
                or subject_uuid in (select uuid from public.billing_accounts where name like 'Made %'))
    )::text as effects
    SQL);
$billingKeepOrder('platform-organization-store');
DB::unprepared(<<<'SQL'
    do $$
    declare
        made bigint[] := array(select id from public.organizations where slug like 'made-%');
        accounts bigint[] := array(select id from public.billing_accounts where name like 'Made %');
    begin
        delete from public.activity_log where organization_id = any(made)
            or subject_uuid in (select uuid from public.billing_accounts where id = any(accounts));
        delete from public.role_has_permissions where role_id in (select id from public.roles where organization_id = any(made));
        delete from public.roles where organization_id = any(made);
        delete from public.billing_account_assignments where organization_id = any(made);
        delete from public.organizations where id = any(made);
        delete from public.billing_plan_assignments where billing_plan_id in (9901, 9902);
        delete from public.billing_device_peaks where billing_account_id = any(accounts);
        delete from public.billing_accounts where id = any(accounts);
        delete from public.billing_plan_allowances where billing_plan_id in (9901, 9902);
        delete from public.billing_plans where id in (9901, 9902);
    end
    $$;
    SQL);
