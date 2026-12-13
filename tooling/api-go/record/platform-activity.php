<?php

declare(strict_types=1);

/*
 * The platform's activity feed (spec 041, Part 13e; spec 024 US1, US2): what people did,
 * newest first, 50 a page, by person, organization or both, paged by cursor. Run by
 * record-examples.php, in its scope.
 *
 * The events are the section's own, numbered above any the recorder makes, so they are
 * the newest: fifty-five site edits in Activity Works (a deleted organization), then
 * one event of each shape the feed writes. Avery Activity acted; one actor was
 * deleted. Everything is removed at the end.
 */

use Illuminate\Support\Facades\DB;

$billingSQL('platform-activity.setup', <<<'SQL'
    do $$
    declare
        long_text text := repeat('long words ', 25);
    begin
        insert into public.billing_accounts (id, uuid, name, created_at, updated_at) values
            (9801, '0b1a0000-0000-4000-8000-000000009801', 'Fixture Account', '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at, deleted_at) values
            (9801, '0b1a0000-0000-4000-8000-000000009811', 'Activity Works', 'activity-works', 9801,
             '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00', '2026-01-20 09:00:00+00');
        insert into public.users (id, name, email, password, email_verified_at, created_at, updated_at)
            select 9801, 'Avery Activity', 'avery@example.test', password, email_verified_at, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00'
            from public.users where email = 'admin@example.test';
        insert into public.roles (id, organization_id, name, guard_name, display_name, is_default, created_at, updated_at) values
            (9801, 9801, 'custom-activity', 'web', 'Fixture Role', false, '2026-01-02 09:00:00+00', '2026-01-02 09:00:00+00');

        insert into public.activity_log (id, log_name, description, event, subject_type, subject_id, subject_uuid, subject_name,
                causer_type, causer_id, organization_id, attribute_changes, properties, created_at, updated_at)
            select 9000000 + n, 'audit', 'site.updated', 'site.updated', null, null, '0b1a0000-0000-4000-8000-000000009821', 'Yard ' || n,
                'App\Domain\Shared\Models\User', 9801, 9801, null, '{"name": "Yard"}'::jsonb,
                '2026-01-03 10:00:00+00'::timestamptz + n * interval '1 minute', '2026-01-03 10:00:00+00'
            from generate_series(1, 55) n;

        insert into public.activity_log (id, log_name, description, event, subject_type, subject_id, subject_uuid, subject_name,
                causer_type, causer_id, organization_id, attribute_changes, properties, created_at, updated_at) values
            (9000101, 'audit', 'billing_account.updated', 'billing_account.updated', null, null, '0b1a0000-0000-4000-8000-000000009801', 'Old Account Name',
                'App\Domain\Shared\Models\User', 9801, null,
                '{"attributes": {"name": "Fixture Account", "enabled": false, "roles": ["x", "y"]}, "old": {"name": "Old Account Name"}}',
                '{"name": "Fixture Account", "changed": ["name", "notes"], "account_uuid": "x", "note": null, "flag": true, "count": 3, "tags": ["a", "b"], "nested": {"k": "v/w"}}',
                '2026-01-05 10:00:00+00', '2026-01-05 10:00:00+00'),
            (9000102, 'audit', 'device.adapter.cursor.reset.extra', null, null, null, '0b1a0000-0000-4000-8000-000000009822', 'Gone adapter',
                'App\Domain\Shared\Models\User', 9899, 9801, null, '{"source_id": 4, "why": "Stuck"}', '2026-01-05 10:01:00+00', '2026-01-05 10:01:00+00'),
            (9000103, 'audit', 'device_profile.draft_changed', 'device_profile.draft_changed', null, null, null, 'Pump profile',
                'App\Domain\Shared\Models\User', 9801, 9801, null, '{"change": "parameter.created", "item": "Flow"}', '2026-01-05 10:02:00+00', '2026-01-05 10:02:00+00'),
            (9000104, 'audit', 'organization.member.roles_changed', 'organization.member.roles_changed', 'App\Domain\Shared\Models\User', 9801, null, 'Old Name',
                'App\Domain\Shared\Models\User', 9801, 9801, null, '{"roles": []}', '2026-01-05 10:03:00+00', '2026-01-05 10:03:00+00'),
            (9000105, 'audit', 'organization.role.updated', 'organization.role.updated', 'App\Domain\Authorization\Models\Role', 9801, null, 'Old role',
                'App\Domain\Shared\Models\User', 9801, 9801, null, '{"permissions": ["Device.view", "Entity.view"]}', '2026-01-05 10:04:00+00', '2026-01-05 10:04:00+00'),
            (9000106, 'audit', 'person.passkey_added', 'person.passkey_added', null, null, null, null,
                'App\Domain\Shared\Models\User', 9801, null, null, null, '2026-01-05 10:05:00+00', '2026-01-05 10:05:00+00'),
            (9000107, 'audit', 'sign_up.completed', 'sign_up.completed', null, null, '0b1a0000-0000-4000-8000-000000009811', 'Activity Works Old',
                'App\Domain\Shared\Models\User', 9801, 9801, null, jsonb_build_object('story', long_text, 'ratio', 2.5, 'id', 7),
                '2026-01-05 10:06:00+00', '2026-01-05 10:06:00+00'),
            (9000108, 'audit', 'mystery_thing.happened', 'mystery_thing.happened', null, null, '0b1a0000-0000-4000-8000-000000009823', 'Mystery',
                'App\Domain\Shared\Models\User', 9801, null, null, '[]', '2026-01-05 10:07:00+00', '2026-01-05 10:07:00+00'),
            (9000109, 'audit', 'workflow.draft_saved', 'workflow.draft_saved', null, null, '0b1a0000-0000-4000-8000-000000009824', 'Night pumps',
                'App\Domain\Shared\Models\User', 9801, 9801,
                jsonb_build_object('attributes', jsonb_build_object('graph', jsonb_build_object('a', jsonb_build_object('b', 1)), 'note', long_text, 'mixed', jsonb_build_array(1, jsonb_build_object('c', 2)))),
                '{"changed": "not a list"}', '2026-01-05 10:08:00+00', '2026-01-05 10:08:00+00'),
            (9000110, 'audit', 'organization.created', 'organization.created', 'App\Domain\Shared\Models\Organization', 9801, '0b1a0000-0000-4000-8000-000000009811', 'Activity Works',
                'App\Domain\Shared\Models\User', 9801, 9801, null, '{"slug": "activity-works", "billing_account": {"uuid": "0b1a0000-0000-4000-8000-000000009801", "name": "Fixture Account"}}',
                '2026-01-05 10:09:00+00', '2026-01-05 10:09:00+00');
    end
    $$
    SQL);
[$activityGuest, $activityAsha, $activityMona] = $billingPeople('platform-activity');
$activityWorks = '0b1a0000-0000-4000-8000-000000009811';
$activity = static fn (string $query = ''): string => '/api/v1/admin/activity'.$query;
$billingStep('platform-activity', 'platform-activity.guest', $activityGuest, 'GET', $activity(), null, 401);
$billingStep('platform-activity', 'platform-activity.admin', $activityAsha, 'GET', $activity(), null, 403);
$billingStep('platform-activity', 'platform-activity.admin.invalid', $activityAsha, 'GET', $activity('?user_id=abc'), null, 403);
foreach ([
    'user-text' => '?user_id=abc',
    'user-unknown' => '?user_id=99999999',
    'user-list' => '?user_id[]=9801',
    'user-empty' => '?user_id=',
    'organization-text' => '?organization=nope',
    'organization-unknown' => '?organization='.BILLING_NOBODY,
    'cursor-long' => '?cursor='.str_repeat('x', 513),
    'all' => '?user_id=1.5&organization=nope&cursor[]=a',
] as $case => $query) {
    $billingStep('platform-activity', "platform-activity.check.{$case}", $activityMona, 'GET', $activity($query), null, 422);
}
$billingStep('platform-activity', 'platform-activity.index', $activityMona, 'GET', $activity(), null, 200);
$billingStep('platform-activity', 'platform-activity.garbage-cursor', $activityMona, 'GET', $activity('?cursor=garbage!'), null, 200);
$billingStep('platform-activity', 'platform-activity.organization', $activityMona, 'GET', $activity('?organization='.$activityWorks.'&extra=yes'), null, 200);
$activityNext = (string) $examples['platform-activity.organization']['response']['body']->meta->next_cursor;
$billingStep('platform-activity', 'platform-activity.organization.next', $activityMona, 'GET', $activity('?organization='.$activityWorks.'&extra=yes&cursor='.$activityNext), null, 200);
$activityPrevious = (string) $examples['platform-activity.organization.next']['response']['body']->meta->prev_cursor;
$billingStep('platform-activity', 'platform-activity.organization.previous', $activityMona, 'GET', $activity('?organization='.$activityWorks.'&cursor='.$activityPrevious), null, 200);
$billingStep('platform-activity', 'platform-activity.user', $activityMona, 'GET', $activity('?user_id=9801'), null, 200);
$billingStep('platform-activity', 'platform-activity.both', $activityMona, 'GET', $activity('?user_id=9801&organization='.$activityWorks), null, 200);
$billingStep('platform-activity', 'platform-activity.nobody', $activityMona, 'GET', $activity('?user_id='.(int) DB::table('users')->where('email', 'viewer@example.test')->value('id').'&organization='.$activityWorks), null, 200);
// Reading the feed changes nothing.
$billingEffects('platform-activity.effects', <<<'SQL'
    select json_build_object('events', (select count(*) from public.activity_log where id > 9000000))::text as effects
    SQL);
$billingKeepOrder('platform-activity');
DB::unprepared(<<<'SQL'
    delete from public.activity_log where id between 9000001 and 9000200;
    delete from public.roles where id = 9801;
    delete from public.users where id = 9801;
    delete from public.organizations where id = 9801;
    delete from public.billing_accounts where id = 9801;
    SQL);
