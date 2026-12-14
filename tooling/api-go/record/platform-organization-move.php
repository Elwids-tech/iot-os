<?php

declare(strict_types=1);

/*
 * Platform staff move an organization to another billing account (spec 041, Part 13e;
 * spec 023, spec 029 US4, spec 031 FR-061). Run by record-examples.php, in its scope.
 *
 * Mover Works and Stuck Works are on Move From; Stuck Works has a move still stopping
 * with Acme Manufacturing, so it cannot leave. Move To is on Tiny, which keeps ten
 * days of telemetry, and has a portal address; Move Calm is on no plan. Mover Works
 * goes to Move To (after confirming the shorter retention), then to Move Calm, which
 * leaves Move To with no organization. Everything is removed at the end.
 */

use Illuminate\Support\Facades\DB;

$billingSQL('platform-organization-move.setup', <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        manager bigint := (select id from public.users where email = 'manager@example.test');
        device bigint := (select min(id) from public.devices where organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
    begin
        insert into public.billing_accounts (id, uuid, name, created_at, updated_at) values
            (9811, '0b1a0000-0000-4000-8000-000000009911', 'Move From', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9812, '0b1a0000-0000-4000-8000-000000009912', 'Move To', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9813, '0b1a0000-0000-4000-8000-000000009913', 'Move Calm', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.billing_plans (id, uuid, name, description, archived_at, created_at, updated_at) values
            (9811, '0b1a0000-0000-4000-8000-000000009914', 'Tiny', null, null, '2026-01-03 10:00:00+00', '2026-01-03 10:00:00+00');
        insert into public.billing_plan_allowances (billing_plan_id, kind, value) values (9811, 'retention_days', 10), (9811, 'devices', 2);
        insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at) values
            ('0b1a0000-0000-4000-8000-000000009915', 9812, 9811, 'paid', '2026-01-05 08:00:00+00');
        insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, created_at, updated_at) values
            ('0b1a0000-0000-4000-8000-000000009916', 9812, 'name', 'move-to.example.test', 'active', '2026-01-05 08:00:00+00', '2026-01-05 08:00:00+00');
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at) values
            (9811, '0b1a0000-0000-4000-8000-000000009917', 'Mover Works', 'mover-works', 9811, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'),
            (9812, '0b1a0000-0000-4000-8000-000000009918', 'Stuck Works', 'stuck-works', 9811, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.billing_account_assignments (billing_account_id, organization_id, organization_uuid, organization_name, started_at) values
            (9811, 9811, '0b1a0000-0000-4000-8000-000000009917', 'Mover Works', '2026-01-02 09:00:00+00'),
            (9811, 9812, '0b1a0000-0000-4000-8000-000000009918', 'Stuck Works', '2026-01-02 09:00:00+00');
        insert into public.device_moves (id, uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id,
                mover_id, origin, status, review, confirmed_at, created_at, updated_at) values
            (9811, '0b1a0000-0000-4000-8000-000000009919', '0b1a0000-0000-4000-8000-000000009920', repeat('a', 64), 9812, acme, 9811,
                manager, 'devices', 'stopping', '{}', '2026-01-06 08:00:00+00', '2026-01-06 08:00:00+00', '2026-01-06 08:00:00+00');
        insert into public.device_move_devices (device_move_id, predecessor_device_id, name, code, was_active, arrives_active, state, created_at, updated_at) values
            (9811, device, 'Moving pump', 'moving-pump', true, true, 'stopping', '2026-01-06 08:00:00+00', '2026-01-06 08:00:00+00');
    end
    $$
    SQL);
[$moveGuest, $moveAsha, $moveMona] = $billingPeople('platform-organization-move');
$movePath = static fn (string $organization): string => '/api/v1/admin/organizations/'.$organization.'/billing-account';
$mover = '0b1a0000-0000-4000-8000-000000009917';
$stuck = '0b1a0000-0000-4000-8000-000000009918';
$moveStep = static fn (string $name, object $session, string $organization, ?array $body, int $status) => $billingStep('platform-organization-move', $name, $session, 'PUT', $movePath($organization), $body, $status);
$moveStep('platform-organization-move.guest', $moveGuest, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009913'], 419);
$moveStep('platform-organization-move.admin', $moveAsha, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009913'], 403);
$moveStep('platform-organization-move.admin.invalid', $moveAsha, $mover, [], 403);
$moveStep('platform-organization-move.unknown', $moveMona, BILLING_NOBODY, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009913'], 404);
foreach ([
    'empty' => [],
    'text' => ['billing_account_uuid' => 'nope', 'confirm_retention' => 'maybe'],
    'unknown' => ['billing_account_uuid' => BILLING_NOBODY],
] as $case => $body) {
    $moveStep("platform-organization-move.check.{$case}", $moveMona, $mover, $body, 422);
}
$moveStep('platform-organization-move.stuck', $moveMona, $stuck, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009913'], 409);
$moveStep('platform-organization-move.same', $moveMona, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009911'], 204);
$moveStep('platform-organization-move.shorter', $moveMona, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009912'], 409);
$moveStep('platform-organization-move.confirmed', $moveMona, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009912', 'confirm_retention' => true], 204);
$moveStep('platform-organization-move.calm', $moveMona, $mover, ['billing_account_uuid' => '0b1a0000-0000-4000-8000-000000009913'], 204);
$billingEffects('platform-organization-move.effects', <<<'SQL'
    select json_build_object(
        'organizations', (select json_agg(json_build_object('slug', slug, 'account', (select name from public.billing_accounts where id = billing_account_id)) order by slug)
            from public.organizations where id in (9811, 9812)),
        'assignments', (select json_agg(json_build_object('account', (select name from public.billing_accounts where id = billing_account_id),
            'organization', organization_name, 'ended', ended_at is not null, 'by', (select email from public.users where id = coalesce(ended_by, assigned_by)),
            'same_instant', ended_at is null or exists (select 1 from public.billing_account_assignments later where later.organization_id = a.organization_id and later.started_at = a.ended_at))
            order by organization_id, id) from public.billing_account_assignments a where organization_id in (9811, 9812)),
        'addresses', (select json_agg(json_build_object('host', host, 'state', state, 'released', released_at is not null)) from public.portal_addresses where billing_account_id = 9812),
        'floors', (select coalesce(json_agg(json_build_object('days', days, 'reason', reason, 'until', until::date - current_date) order by id), '[]')
            from public.telemetry_retention_floors where organization_id = 9811),
        'peaks', (select coalesce(json_agg(json_build_object('account', billing_account_id, 'peak', peak) order by billing_account_id), '[]')
            from public.billing_device_peaks where billing_account_id between 9811 and 9813),
        'events', (select coalesce(json_agg(json_build_object('action', event, 'by', (select email from public.users where id = causer_id),
            'organization', (select slug from public.organizations where id = organization_id), 'subject', subject_uuid, 'details', properties) order by id), '[]')
            from public.activity_log where organization_id in (9811, 9812) or subject_uuid in (select uuid from public.billing_accounts where id between 9811 and 9813))
    )::text as effects
    SQL);
$billingKeepOrder('platform-organization-move');
DB::unprepared(<<<'SQL'
    delete from public.activity_log where organization_id in (9811, 9812)
        or subject_uuid in (select uuid from public.billing_accounts where id between 9811 and 9813);
    delete from public.device_move_devices where device_move_id = 9811;
    delete from public.device_moves where id = 9811;
    delete from public.telemetry_retention_floors where organization_id in (9811, 9812);
    delete from public.billing_account_assignments where organization_id in (9811, 9812);
    delete from public.organizations where id in (9811, 9812);
    delete from public.portal_addresses where billing_account_id = 9812;
    delete from public.billing_plan_assignments where billing_plan_id = 9811;
    delete from public.billing_plan_allowances where billing_plan_id = 9811;
    delete from public.billing_plans where id = 9811;
    delete from public.billing_device_peaks where billing_account_id between 9811 and 9813;
    delete from public.billing_notices where billing_account_id between 9811 and 9813;
    delete from public.billing_accounts where id between 9811 and 9813;
    SQL);
