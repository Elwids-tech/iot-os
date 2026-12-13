<?php

declare(strict_types=1);

/*
 * An organization's settings (spec 041, Part 13b): its required two-step sign-in, its
 * own logos, the brand images the sign-in page shows, and groupings across its tree
 * (entity memberships). Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`org-settings.setup`): a few entities with
 * ids and UUIDs of their own (983xxx), and a brand image whose file the test puts on
 * its own disk (`org-settings.asset`). Every request is answered at a time of its own
 * (`at`), so the times it writes are the same in both builds. A logo's address carries
 * a UUID made by the request and a hash of the picture as each build encodes it, so it
 * is compared by its shape. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;

$app = $boot();
$orgSettingsStart = Carbon\Carbon::parse('2026-03-05 09:00:00', 'UTC');
$orgSettingsClock = 0;
$orgSettingsTick = static function () use ($orgSettingsStart, &$orgSettingsClock): void {
    $orgSettingsClock += 5;
    Carbon\Carbon::setTestNow($orgSettingsStart->copy()->addSeconds($orgSettingsClock));
};
$orgSettingsOrder = [];
$orgSettingsStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$orgSettingsOrder, $orgSettingsTick, $expect): void {
    $orgSettingsTick();
    $expect($who->send("org-settings.{$name}", $method, $path, $body), $status, "org-settings.{$name}");
    $orgSettingsOrder[] = "org-settings.{$name}";
};
$orgSettingsUpload = static function (object $who, string $name, string $path, array $fields, array $files, int $status) use (&$orgSettingsOrder, $orgSettingsTick, $expect): void {
    $orgSettingsTick();
    $expect($who->sendMultipart("org-settings.{$name}", 'POST', $path, $fields, $files), $status, "org-settings.{$name}");
    $orgSettingsOrder[] = "org-settings.{$name}";
};

// The asset served by the public route: a picture of one pixel, stored as the PHP
// application stores one.
$orgSettingsPixel = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==');
$orgSettingsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
    begin
        insert into public.entity_types (id, uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices,
                carries_timezone, carries_location, preset_keys, created_at, updated_at) values
            (983001, '00000000-0000-4000-8000-000000983001', acme, 'division', 'Division', true, '["division"]', '["feeder"]', false, false, false, '[]',
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983002, '00000000-0000-4000-8000-000000983002', acme, 'feeder', 'Feeder', true, '[]', '[]', true, false, false, '[]',
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983003, '00000000-0000-4000-8000-000000983003', beacon, 'division', 'Division', true, '[]', '["feeder"]', false, false, false, '[]',
                '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, archived_at, created_at, updated_at) values
            (983011, '00000000-0000-4000-8000-000000983011', acme, 983001, null, 'East division', 'EastDivision', 0, 'EastDivision', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983012, '00000000-0000-4000-8000-000000983012', acme, 983001, null, 'West division', 'WestDivision', 0, 'WestDivision', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983013, '00000000-0000-4000-8000-000000983013', acme, 983001, 983011, 'Inner division', 'InnerDivision', 1, 'EastDivision.InnerDivision', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983014, '00000000-0000-4000-8000-000000983014', acme, 983002, null, 'Feeder 12', 'Feeder12', 0, 'Feeder12', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983015, '00000000-0000-4000-8000-000000983015', acme, 983002, null, 'Feeder 14', 'Feeder14', 0, 'Feeder14', '2026-02-02 10:00:00',
                '2026-02-01 10:00:00', '2026-02-02 10:00:00'),
            (983016, '00000000-0000-4000-8000-000000983016', acme, 983002, null, 'Feeder 16', 'Feeder16', 0, 'Feeder16', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (983019, '00000000-0000-4000-8000-000000983019', beacon, 983003, null, 'Beacon division', 'BeaconDivision', 0, 'BeaconDivision', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values
            (983011, 983011, 0), (983012, 983012, 0), (983013, 983013, 0), (983011, 983013, 1), (983014, 983014, 0),
            (983015, 983015, 0), (983016, 983016, 0), (983019, 983019, 0);
        -- Feeder 16 has been in the West division since February, which the history shows.
        insert into public.entity_memberships (id, organization_id, member_id, group_id, group_type_id, started_at, ended_at, end_reason) values
            (983021, acme, 983016, 983012, 983001, '2026-02-03 10:00:00', null, null),
            (983022, acme, 983016, 983011, 983001, '2026-02-02 10:00:00', '2026-02-03 10:00:00', 'replaced');

        -- A brand image the sign-in page shows: its logo is on the disk, its 512 is not.
        insert into public.brand_assets (id, uuid, organization_id, role, content_hash, variants, created_at, updated_at) values
            (983031, '00000000-0000-4000-8000-000000983031', acme, 'logo', 'abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789',
                '{"logo": {"path": "branding/00000000-0000-4000-8000-000000983031/logo.png", "width": 1, "height": 1, "bytes": 70},
                  "512": {"path": "branding/00000000-0000-4000-8000-000000983031/512.png", "width": 1, "height": 1, "bytes": 70}}',
                '2026-02-01 10:00:00', '2026-02-01 10:00:00');
    end
    $$;
    SQL;
DB::unprepared($orgSettingsSetup);
Storage::disk('local')->put('branding/00000000-0000-4000-8000-000000983031/logo.png', $orgSettingsPixel);
$examples['org-settings.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $orgSettingsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$examples['org-settings.asset-file'] = ['request' => ['method' => 'FILE', 'path' => 'branding/00000000-0000-4000-8000-000000983031/logo.png',
    'body' => base64_encode($orgSettingsPixel), 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Each person's count of `throttle:30,1` starts again here, as a test's browser does.
foreach (['admin@example.test', 'viewer@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}

$orgSettingsVik = $browser();
$orgSettingsVik->stamp = true;
$orgSettingsTick();
$expect($orgSettingsVik->signIn('org-settings.login.viewer', 'viewer@example.test'), 200, 'org-settings.login.viewer');
$orgSettingsNora = $browser();
$orgSettingsNora->stamp = true;
$orgSettingsTick();
$expect($orgSettingsNora->signIn('org-settings.login.nobody', 'nobody@example.test'), 200, 'org-settings.login.nobody');
$orgSettingsAsha = $browser();
$orgSettingsAsha->stamp = true;
$orgSettingsAsha->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options', 'Content-Security-Policy'];
$orgSettingsTick();
$expect($orgSettingsAsha->signIn('org-settings.login', 'admin@example.test'), 200, 'org-settings.login');
$orgSettingsGuest = $browser();
$orgSettingsGuest->stamp = true;
$orgSettingsGuest->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options', 'Content-Security-Policy'];

/* Groupings across the tree. */

$orgEntity = static fn (string $last, string $rest = ''): string => '/api/v1/organizations/'.$acme->uuid.'/entities/00000000-0000-4000-8000-000000983'.$last.$rest;
$feeder = $orgEntity('014', '/memberships');
$orgSettingsStep($orgSettingsVik, 'memberships.viewer.index', 'GET', $orgEntity('016', '/memberships'), null, 200);
$orgSettingsStep($orgSettingsVik, 'memberships.viewer.store', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 403);
$orgSettingsStep($orgSettingsVik, 'memberships.viewer.destroy', 'DELETE', $orgEntity('016', '/memberships/00000000-0000-4000-8000-000000983012'), null, 403);
$orgSettingsStep($orgSettingsAsha, 'memberships.index.none', 'GET', $feeder, null, 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.index.elsewhere', 'GET', '/api/v1/organizations/'.$acme->uuid.'/entities/00000000-0000-4000-8000-000000983019/memberships', null, 404);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.empty', 'POST', $feeder, [], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.invalid', 'POST', $feeder, ['group_uuid' => 'east'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.unknown', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-0000009830ff'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.other-organization', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-000000983019'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.itself', 'POST', $orgEntity('011', '/memberships'), ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.archived', 'POST', $orgEntity('015', '/memberships'), ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.related', 'POST', $orgEntity('013', '/memberships'), ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.related-inside', 'POST', $orgEntity('011', '/memberships'), ['group_uuid' => '00000000-0000-4000-8000-000000983013'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.member-type', 'POST', $orgEntity('012', '/memberships'), ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 422);
$orgSettingsStep($orgSettingsAsha, 'memberships.store', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.again', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-000000983011'], 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.store.replace', 'POST', $feeder, ['group_uuid' => '00000000-0000-4000-8000-000000983012'], 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.index', 'GET', $feeder, null, 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.index.group', 'GET', $orgEntity('012', '/memberships'), null, 200);
$orgSettingsStep($orgSettingsAsha, 'memberships.destroy.unknown', 'DELETE', $feeder.'/00000000-0000-4000-8000-0000009830ff', null, 404);
$orgSettingsStep($orgSettingsAsha, 'memberships.destroy.other-organization', 'DELETE', $feeder.'/00000000-0000-4000-8000-000000983019', null, 404);
$orgSettingsStep($orgSettingsAsha, 'memberships.destroy.malformed', 'DELETE', $feeder.'/west', null, 404);
$orgSettingsStep($orgSettingsAsha, 'memberships.destroy', 'DELETE', $feeder.'/00000000-0000-4000-8000-000000983012', null, 204);
$orgSettingsStep($orgSettingsAsha, 'memberships.destroy.again', 'DELETE', $feeder.'/00000000-0000-4000-8000-000000983012', null, 204);
$orgSettingsStep($orgSettingsAsha, 'memberships.index.after', 'GET', $feeder, null, 200);

/* Its own logos. */

$picture = static function (int $width, int $height, string $as): string {
    $image = imagecreatetruecolor($width, $height);
    imagesavealpha($image, true);
    imagefill($image, 0, 0, (int) imagecolorallocatealpha($image, 0, 0, 0, 127));
    imagefilledrectangle($image, intdiv($width, 4), intdiv($height, 4), intdiv($width * 3, 4), intdiv($height * 3, 4), (int) imagecolorallocate($image, 20, 90, 200));
    ob_start();
    match ($as) {
        'png' => imagepng($image),
        'jpeg' => imagejpeg($image, null, 90),
        'webp' => imagewebp($image, null, 90),
    };

    return (string) ob_get_clean();
};
$logoPath = '/api/v1/organizations/'.$acme->uuid.'/logo';
$orgSettingsUpload($orgSettingsVik, 'logo.viewer', $logoPath, [], [['image', 'logo.png', $picture(600, 200, 'png')]], 403);
$orgSettingsUpload($orgSettingsAsha, 'logo.empty', $logoPath, [], [], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo.text', $logoPath, [['image', 'a logo']], [], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo.svg', $logoPath, [], [['image', 'logo.png', '<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>']], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo.large-file', $logoPath, [], [['image', 'logo.png', str_repeat('a', 1048577)]], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo.large-picture', $logoPath, [], [['image', 'logo.png', $picture(2001, 20, 'png')]], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo.broken', $logoPath, [], [['image', 'logo.png', substr($picture(600, 200, 'png'), 0, 80)]], 422);
$orgSettingsUpload($orgSettingsAsha, 'logo', $logoPath, [], [['image', 'logo.png', $picture(600, 200, 'png')]], 200);
$orgSettingsUpload($orgSettingsAsha, 'logo.dark', $logoPath.'/dark', [], [['image', 'logo-dark.jpg', $picture(300, 100, 'jpeg')]], 200);
$orgSettingsUpload($orgSettingsAsha, 'logo.replace', $logoPath, [], [['image', 'logo.webp', $picture(900, 150, 'webp')]], 200);
$orgSettingsStep($orgSettingsVik, 'logo.viewer.destroy', 'DELETE', $logoPath, null, 403);
$orgSettingsStep($orgSettingsAsha, 'logo.dark.destroy', 'DELETE', $logoPath.'/dark', null, 200);
$orgSettingsStep($orgSettingsAsha, 'logo.dark.destroy.again', 'DELETE', $logoPath.'/dark', null, 200);
$orgSettingsStep($orgSettingsAsha, 'logo.destroy', 'DELETE', $logoPath, null, 200);
$logoShape = '^http://localhost/api/v1/brand-assets/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}[0-9a-f]{12}/logo$';
$examples['org-settings.logo']['patterned'] = ['data.logo.url' => $logoShape, 'data.brand.logo.url' => $logoShape];
$examples['org-settings.logo.dark']['patterned'] = ['data.logo.url' => $logoShape, 'data.logo_dark.url' => $logoShape,
    'data.brand.logo.url' => $logoShape, 'data.brand.logo_dark.url' => $logoShape];
$examples['org-settings.logo.replace']['patterned'] = $examples['org-settings.logo.dark']['patterned'];
$examples['org-settings.logo.dark.destroy']['patterned'] = ['data.logo.url' => $logoShape, 'data.brand.logo.url' => $logoShape];
$examples['org-settings.logo.dark.destroy.again']['patterned'] = $examples['org-settings.logo.dark.destroy']['patterned'];

/* The brand images the sign-in page shows, to anyone. */

$assetPath = '/api/v1/brand-assets/00000000-0000-4000-8000-000000983031abcdef012345';
$orgSettingsStep($orgSettingsGuest, 'asset', 'GET', $assetPath.'/logo', null, 200);
$orgSettingsStep($orgSettingsGuest, 'asset.other-hash', 'GET', '/api/v1/brand-assets/00000000-0000-4000-8000-000000983031abcdef012346/logo', null, 404);
$orgSettingsStep($orgSettingsGuest, 'asset.unknown', 'GET', '/api/v1/brand-assets/00000000-0000-4000-8000-0000009830ffabcdef012345/logo', null, 404);
$orgSettingsStep($orgSettingsGuest, 'asset.no-variant', 'GET', $assetPath.'/192', null, 404);
$orgSettingsStep($orgSettingsGuest, 'asset.no-file', 'GET', $assetPath.'/512', null, 404);
$orgSettingsStep($orgSettingsGuest, 'asset.malformed', 'GET', '/api/v1/brand-assets/00000000-0000-4000-8000-000000983031/logo', null, 404);
$orgSettingsStep($orgSettingsGuest, 'asset.variant-shape', 'GET', $assetPath.'/Logo', null, 404);

/* Required two-step sign-in. */

$security = '/api/v1/organizations/'.$acme->uuid.'/security';
$orgSettingsStep($orgSettingsNora, 'security.outsider', 'GET', $security, null, 404);
$orgSettingsStep($orgSettingsNora, 'security.outsider.update', 'PUT', $security, ['two_step_required' => true], 404);
$orgSettingsStep($orgSettingsVik, 'security.viewer', 'GET', $security, null, 403);
$orgSettingsStep($orgSettingsVik, 'security.viewer.update', 'PUT', $security, [], 403);
$orgSettingsStep($orgSettingsAsha, 'security.show', 'GET', $security, null, 200);
$orgSettingsStep($orgSettingsAsha, 'security.update.empty', 'PUT', $security, [], 422);
$orgSettingsStep($orgSettingsAsha, 'security.update.invalid', 'PUT', $security, ['two_step_required' => 'yes'], 422);
$orgSettingsStep($orgSettingsAsha, 'security.update.no-second-step', 'PUT', $security, ['two_step_required' => true], 409);
// Asha sets her own second step up, as she would on her security page.
$orgSettingsTwoStep = "update public.users set two_factor_secret = 'recorded-secret', two_factor_confirmed_at = '2026-03-05 09:00:00' where email = 'admin@example.test'";
DB::unprepared($orgSettingsTwoStep);
$examples['org-settings.two-step'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $orgSettingsTwoStep, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$orgSettingsOrder[] = 'org-settings.two-step';
$orgSettingsStep($orgSettingsAsha, 'security.show.can-change', 'GET', $security, null, 200);
$orgSettingsStep($orgSettingsAsha, 'security.update', 'PUT', $security, ['two_step_required' => true], 200);
$orgSettingsStep($orgSettingsAsha, 'security.update.same', 'PUT', $security, ['two_step_required' => '1'], 200);
$orgSettingsStep($orgSettingsAsha, 'security.update.off', 'PUT', $security, ['two_step_required' => 0], 200);
Carbon\Carbon::setTestNow();

$orgSettingsEffects = <<<'SQL'
    select json_build_object(
        'memberships', (select json_agg(json_build_object('member', m.member_id, 'group', m.group_id, 'group_type', m.group_type_id,
            'started_at', m.started_at, 'ended_at', m.ended_at, 'end_reason', m.end_reason,
            'started_by', m.started_by, 'ended_by', m.ended_by) order by m.member_id, m.started_at, m.group_id)
            from public.entity_memberships m where m.member_id between 983000 and 983999),
        'organization', (select json_build_object('two_step_required', o.two_step_required, 'logo', o.logo_asset_id is not null,
            'logo_dark', o.logo_dark_asset_id is not null, 'updated_at', o.updated_at)
            from public.organizations o where o.slug = 'acme-manufacturing'),
        'assets', (select json_agg(json_build_object('role', a.role, 'organization', a.organization_id, 'account', a.billing_account_id,
            'uploaded_by', a.uploaded_by, 'replaced_at', a.replaced_at, 'in_use', exists (select 1 from public.organizations o
                where o.logo_asset_id = a.id or o.logo_dark_asset_id = a.id),
            'variants', (select json_agg(json_build_object('name', v.key, 'width', v.value->'width', 'height', v.value->'height',
                'path', v.value->>'path' = 'branding/' || a.uuid || '/' || v.key || '.png') order by v.key)
                from jsonb_each(a.variants::jsonb) v),
            'created_at', a.created_at) order by a.created_at, a.role)
            from public.brand_assets a where a.id <> 983031 and a.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb, 'created_at', l.created_at) order by l.id)
            from public.activity_log l where l.event in ('entity.membership_started', 'entity.membership_ended', 'organization.logo_changed',
                'organization.two_step_required_changed'))
    )::text as effects
    SQL;
$examples['org-settings.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $orgSettingsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($orgSettingsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['org-settings.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $orgSettingsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
foreach (DB::table('brand_assets')->where('organization_id', $acme->getKey())->pluck('uuid') as $uuid) {
    Storage::disk('local')->deleteDirectory('branding/'.$uuid);
}
DB::unprepared(<<<'SQL'
    update public.organizations set two_step_required = false, logo_asset_id = null, logo_dark_asset_id = null where slug = 'acme-manufacturing';
    update public.users set two_factor_secret = null, two_factor_confirmed_at = null where email = 'admin@example.test';
    delete from public.brand_assets where organization_id = (select id from public.organizations where slug = 'acme-manufacturing');
    delete from public.activity_log where event in ('entity.membership_started', 'entity.membership_ended', 'organization.logo_changed',
        'organization.two_step_required_changed');
    delete from public.entity_memberships where member_id between 983000 and 983999;
    delete from public.entity_closure where descendant_id between 983000 and 983999;
    delete from public.entities where id between 983000 and 983999;
    delete from public.entity_types where id between 983000 and 983999;
    SQL);
foreach (['admin@example.test', 'viewer@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
