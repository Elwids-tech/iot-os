<?php

declare(strict_types=1);

/*
 * A billing account's brand (spec 041, Part 13c): what its owners read and change on
 * the branding page, and what platform staff who manage organizations read and change
 * for any account. Run by record-examples.php, in its scope.
 *
 * The fixtures are SQL a test runs again (`brands.setup`): Asha also owns the cast's
 * Beacon Holdings, whose plan has no branding, and a new account of her own (984001)
 * that has branding and no brand yet. Every request is answered at a time of its own,
 * so the times it writes are the same in both builds. Platform staff are Mona, who
 * manages organizations and signs in with her second step, and Stef, who may not. A new image's address carries a
 * UUID made by the request and a hash of the picture as each build encodes it, so it
 * is compared by its shape. Everything is put back at the end.
 */

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;

$app = $boot();
$brandsStart = Carbon\Carbon::parse('2026-03-06 09:00:00', 'UTC');
$brandsClock = 0;
$brandsTick = static function () use ($brandsStart, &$brandsClock): void {
    $brandsClock += 5;
    Carbon\Carbon::setTestNow($brandsStart->copy()->addSeconds($brandsClock));
};
$brandsOrder = [];
$brandsStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$brandsOrder, $brandsTick, $expect): void {
    $brandsTick();
    $expect($who->send("brands.{$name}", $method, $path, $body), $status, "brands.{$name}");
    $brandsOrder[] = "brands.{$name}";
};
$brandsUpload = static function (object $who, string $name, string $path, array $fields, array $files, int $status) use (&$brandsOrder, $brandsTick, $expect): void {
    $brandsTick();
    $expect($who->sendMultipart("brands.{$name}", 'POST', $path, $fields, $files), $status, "brands.{$name}");
    $brandsOrder[] = "brands.{$name}";
};
$brandsPicture = static function (int $width, int $height, string $as): string {
    $image = imagecreatetruecolor($width, $height);
    imagesavealpha($image, true);
    imagefill($image, 0, 0, (int) imagecolorallocatealpha($image, 0, 0, 0, 127));
    imagefilledellipse($image, intdiv($width, 2), intdiv($height, 2), intdiv($width, 2), intdiv($height, 2), (int) imagecolorallocate($image, 200, 60, 30));
    ob_start();
    match ($as) {
        'png' => imagepng($image),
        'jpeg' => imagejpeg($image, null, 90),
    };

    return (string) ob_get_clean();
};

// What the cast's brands are, to put back at the end.
$brandsBefore = DB::table('brands')->whereIn('billing_account_id', [$branded->getKey(), $plain->getKey()])->get()->map(fn ($row) => (array) $row)->all();
$brandsAssetsBefore = DB::table('brand_assets')->whereIn('billing_account_id', [$branded->getKey(), $plain->getKey()])->pluck('id')->all();

$brandsSetup = <<<'SQL'
    do $$
    declare
        asha bigint := (select id from public.users where email = 'admin@example.test');
        sam bigint := (select id from public.users where email = 'super@example.test');
    begin
        insert into public.billing_accounts (id, uuid, name, contact_email, created_at, updated_at) values
            (984001, '00000000-0000-4000-8000-000000984001', 'Cedar Group', 'cedar@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at) values
            (984001, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values
            (984001, asha, asha, '2026-03-01 10:00:00'),
            ((select id from public.billing_accounts where name = 'Beacon Holdings'), asha, sam, '2026-03-01 10:00:00');
    end
    $$;
    SQL;
DB::unprepared($brandsSetup);
$examples['brands.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $brandsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Each person's count of `throttle:30,1` starts again here, as a test's browser does.
foreach (['admin@example.test', 'viewer@example.test', 'manager@example.test', 'staff@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}

$brandsVik = $browser();
$brandsVik->stamp = true;
$brandsTick();
$expect($brandsVik->signIn('brands.login.viewer', 'viewer@example.test'), 200, 'brands.login.viewer');
$brandsStef = $browser();
$brandsStef->stamp = true;
$brandsTick();
$expect($brandsStef->signIn('brands.login.staff', 'staff@example.test'), 200, 'brands.login.staff');
$brandsMona = $browser();
$brandsMona->stamp = true;
$brandsTick();
$expect($brandsMona->signIn('brands.login.manager', 'manager@example.test'), 202, 'brands.login.manager');
// Platform staff pass their second step before administration opens.
DB::table('cache')->where('key', 'like', '%two_step.used_codes%')->delete();
$expect($brandsMona->send('brands.login.manager.two-step', 'POST', '/api/v1/auth/two-step', ['code' => $authenticator->getCurrentOtp('GEZDGNBVGY3TQOJQ')]), 200, 'brands.login.manager.two-step');
$brandsAsha = $browser();
$brandsAsha->stamp = true;
$brandsTick();
$expect($brandsAsha->signIn('brands.login', 'admin@example.test'), 200, 'brands.login');

/* An owner's branding page. */

$owned = static fn (string $account, string $rest): string => '/api/v1/billing-accounts/'.$account.$rest;
$cedar = '00000000-0000-4000-8000-000000984001';
$brandsStep($brandsVik, 'owned.viewer.show', 'GET', $owned($branded->uuid, '/branding'), null, 404);
$brandsStep($brandsVik, 'owned.viewer.update', 'PUT', $owned($branded->uuid, '/brand'), ['product_name' => 'Mine', 'short_name' => null, 'support_url' => null, 'revision' => 1], 404);
$brandsUpload($brandsVik, 'owned.viewer.image', $owned($branded->uuid, '/brand/images/logo'), [], [['image', 'logo.png', $brandsPicture(600, 200, 'png')]], 404);
$brandsStep($brandsVik, 'owned.viewer.destroy', 'DELETE', $owned($branded->uuid, '/brand/images/logo'), null, 404);
$brandsStep($brandsAsha, 'owned.show', 'GET', $owned($branded->uuid, '/branding'), null, 200);
$brandsStep($brandsAsha, 'owned.show.not-allowed', 'GET', $owned($plain->uuid, '/branding'), null, 200);
$brandsStep($brandsAsha, 'owned.show.unsaved', 'GET', $owned($cedar, '/branding'), null, 200);
$brandsStep($brandsAsha, 'owned.show.unknown', 'GET', $owned('00000000-0000-4000-8000-0000009840ff', '/branding'), null, 404);
$brandsStep($brandsAsha, 'owned.show.malformed', 'GET', $owned('cedar', '/branding'), null, 404);
$brandsStep($brandsAsha, 'owned.update.not-allowed', 'PUT', $owned($plain->uuid, '/brand'), ['product_name' => 'Beacon', 'short_name' => null, 'support_url' => null, 'revision' => 1], 403);
$brandsStep($brandsAsha, 'owned.update.empty', 'PUT', $owned($cedar, '/brand'), [], 422);
$brandsStep($brandsAsha, 'owned.update.long', 'PUT', $owned($cedar, '/brand'), ['product_name' => str_repeat('n', 41), 'short_name' => 'Cedar Monitor', 'support_url' => 'http://cedar.example.com', 'revision' => -1], 422);
$brandsStep($brandsAsha, 'owned.update.types', 'PUT', $owned($cedar, '/brand'), ['product_name' => 12, 'short_name' => ['Cedar'], 'support_url' => 'mailto:not an address', 'revision' => 'one'], 422);
$brandsStep($brandsAsha, 'owned.update.link', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar', 'short_name' => null, 'support_url' => 'https://', 'revision' => 0], 422);
$brandsStep($brandsAsha, 'owned.update.stale', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar', 'short_name' => null, 'support_url' => null, 'revision' => 3], 409);
$brandsStep($brandsAsha, 'owned.update.first', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar Monitor', 'short_name' => 'Cedar', 'support_url' => 'https://support.example.com/help', 'revision' => 0], 200);
$brandsStep($brandsAsha, 'owned.update.same', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar Monitor', 'short_name' => 'Cedar', 'support_url' => 'https://support.example.com/help', 'revision' => '1'], 200);
$brandsStep($brandsAsha, 'owned.update.again-stale', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar', 'short_name' => null, 'support_url' => null, 'revision' => 0], 409);
$brandsStep($brandsAsha, 'owned.update', 'PUT', $owned($cedar, '/brand'), ['product_name' => 'Cedar Works', 'short_name' => '', 'support_url' => 'mailto:help@example.com', 'revision' => 1], 200);
$brandsStep($brandsAsha, 'owned.update.branded', 'PUT', $owned($branded->uuid, '/brand'), ['product_name' => 'Acme Monitor', 'short_name' => 'Acme', 'support_url' => null, 'revision' => 1], 200);

$brandImages = static fn (string $account, string $role): string => '/api/v1/billing-accounts/'.$account.'/brand/images/'.$role;
$brandsUpload($brandsAsha, 'owned.image.not-allowed', $brandImages($plain->uuid, 'logo'), [], [['image', 'logo.png', $brandsPicture(600, 200, 'png')]], 403);
$brandsUpload($brandsAsha, 'owned.image.empty', $brandImages($cedar, 'logo'), [], [], 422);
$brandsUpload($brandsAsha, 'owned.image.svg', $brandImages($cedar, 'logo'), [], [['image', 'logo.svg', '<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>']], 422);
$brandsUpload($brandsAsha, 'owned.image.icon-not-square', $brandImages($cedar, 'icon'), [], [['image', 'icon.png', $brandsPicture(600, 500, 'png')]], 422);
$brandsUpload($brandsAsha, 'owned.image.icon-small', $brandImages($cedar, 'icon'), [], [['image', 'icon.png', $brandsPicture(256, 256, 'png')]], 422);
$brandsUpload($brandsAsha, 'owned.image.icon-large', $brandImages($cedar, 'icon'), [], [['image', 'icon.png', $brandsPicture(2049, 2049, 'png')]], 422);
$brandsUpload($brandsAsha, 'owned.image.logo', $brandImages($cedar, 'logo'), [], [['image', 'logo.png', $brandsPicture(600, 200, 'png')]], 200);
$brandsUpload($brandsAsha, 'owned.image.icon', $brandImages($cedar, 'icon'), [], [['image', 'icon.png', $brandsPicture(600, 600, 'png')]], 200);
$brandsUpload($brandsAsha, 'owned.image.logo-dark', $brandImages($cedar, 'logo_dark'), [], [['image', 'logo-dark.jpg', $brandsPicture(300, 100, 'jpeg')]], 200);
$brandsUpload($brandsAsha, 'owned.image.logo-replace', $brandImages($cedar, 'logo'), [], [['image', 'logo.png', $brandsPicture(400, 400, 'png')]], 200);
$brandsUpload($brandsAsha, 'owned.image.role', $brandImages($cedar, 'banner'), [], [['image', 'logo.png', $brandsPicture(600, 200, 'png')]], 404);
$brandsStep($brandsAsha, 'owned.destroy.not-allowed', 'DELETE', $brandImages($plain->uuid, 'logo'), null, 403);
$brandsStep($brandsAsha, 'owned.destroy.logo-dark', 'DELETE', $brandImages($cedar, 'logo_dark'), null, 200);
$brandsStep($brandsAsha, 'owned.destroy.logo-dark.again', 'DELETE', $brandImages($cedar, 'logo_dark'), null, 200);
$brandsStep($brandsAsha, 'owned.destroy.branded', 'DELETE', $brandImages($branded->uuid, 'logo_dark'), null, 200);
$brandsStep($brandsAsha, 'owned.destroy.role', 'DELETE', $brandImages($cedar, 'banner'), null, 404);
$brandsStep($brandsAsha, 'owned.show.after', 'GET', $owned($cedar, '/branding'), null, 200);

/* Platform staff, for any account. */

$platform = static fn (string $account, string $rest): string => '/api/v1/admin/billing-accounts/'.$account.$rest;
$brandsStep($brandsStef, 'platform.staff.show', 'GET', $platform($plain->uuid, '/branding'), null, 403);
$brandsStep($brandsStef, 'platform.staff.show.unknown', 'GET', $platform('00000000-0000-4000-8000-0000009840ff', '/branding'), null, 403);
$brandsStep($brandsStef, 'platform.staff.update', 'PUT', $platform($plain->uuid, '/brand'), [], 403);
$brandsUpload($brandsStef, 'platform.staff.image', $platform($plain->uuid, '/brand/images/icon'), [], [], 403);
$brandsStep($brandsStef, 'platform.staff.destroy', 'DELETE', $platform($plain->uuid, '/brand/images/icon'), null, 403);
$brandsStep($brandsAsha, 'platform.admin.show', 'GET', $platform($branded->uuid, '/branding'), null, 403);
$brandsStep($brandsMona, 'platform.show', 'GET', $platform($plain->uuid, '/branding'), null, 200);
$brandsStep($brandsMona, 'platform.show.branded', 'GET', $platform($branded->uuid, '/branding'), null, 200);
$brandsStep($brandsMona, 'platform.show.unknown', 'GET', $platform('00000000-0000-4000-8000-0000009840ff', '/branding'), null, 404);
$brandsStep($brandsMona, 'platform.show.malformed', 'GET', $platform('beacon', '/branding'), null, 404);
$brandsStep($brandsMona, 'platform.update.unknown', 'PUT', $platform('00000000-0000-4000-8000-0000009840ff', '/brand'), [], 404);
$brandsStep($brandsMona, 'platform.update.empty', 'PUT', $platform($plain->uuid, '/brand'), [], 422);
$brandsStep($brandsMona, 'platform.update.stale', 'PUT', $platform($plain->uuid, '/brand'), ['product_name' => 'Beacon', 'short_name' => null, 'support_url' => null, 'revision' => 0], 409);
$brandsStep($brandsMona, 'platform.update', 'PUT', $platform($plain->uuid, '/brand'), ['product_name' => 'Beacon Console', 'short_name' => 'Beacon', 'support_url' => null, 'revision' => 1], 200);
$brandsUpload($brandsMona, 'platform.image.unknown', $platform('00000000-0000-4000-8000-0000009840ff', '/brand/images/icon'), [], [], 404);
$brandsUpload($brandsMona, 'platform.image.empty', $platform($plain->uuid, '/brand/images/icon'), [], [], 422);
$brandsUpload($brandsMona, 'platform.image', $platform($plain->uuid, '/brand/images/icon'), [], [['image', 'icon.png', $brandsPicture(512, 512, 'png')]], 200);
$brandsStep($brandsMona, 'platform.destroy.unknown', 'DELETE', $platform('00000000-0000-4000-8000-0000009840ff', '/brand/images/icon'), null, 404);
$brandsStep($brandsMona, 'platform.destroy', 'DELETE', $platform($plain->uuid, '/brand/images/icon'), null, 200);
$brandsStep($brandsMona, 'platform.destroy.none', 'DELETE', $platform($plain->uuid, '/brand/images/logo'), null, 200);
$brandsStep($brandsMona, 'platform.destroy.branded', 'DELETE', $platform($branded->uuid, '/brand/images/logo'), null, 200);
Carbon\Carbon::setTestNow();

// A new image's address: a UUID the request made, then a hash of the picture.
$brandsShape = static fn (string $variant): string => '^http://localhost/api/v1/brand-assets/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}[0-9a-f]{12}/'.$variant.'$';
$brandsKnown = DB::table('brand_assets')->whereIn('id', $brandsAssetsBefore)->pluck('uuid')->map(fn ($uuid) => (string) $uuid)->all();
foreach ($brandsOrder as $name) {
    $data = $examples[$name]['response']['body']->data ?? null;
    $nested = isset($data->brand);
    $brand = $nested ? $data->brand : $data;
    $patterned = [];
    foreach (['logo' => 'logo', 'logo_dark' => 'logo', 'icon' => '512'] as $role => $variant) {
        $url = $brand->{$role}->url ?? null;
        if (is_string($url) && array_filter($brandsKnown, fn (string $uuid): bool => str_contains($url, $uuid)) === []) {
            $patterned[($nested ? 'data.brand.' : 'data.').$role.'.url'] = $brandsShape($variant);
        }
    }
    if ($patterned !== []) {
        $examples[$name]['patterned'] = $patterned;
    }
}

$brandsEffects = <<<'SQL'
    select json_build_object(
        'brands', (select json_agg(json_build_object('account', a.name, 'product_name', b.product_name, 'short_name', b.short_name,
            'support_url', b.support_url, 'logo', b.logo_asset_id is not null, 'logo_dark', b.logo_dark_asset_id is not null,
            'icon', b.icon_asset_id is not null, 'revision', b.revision, 'updated_by', b.updated_by,
            'updated_at', case when b.updated_at >= '2026-03-06' then b.updated_at end,
            'created_at', case when b.created_at >= '2026-03-06' then b.created_at end) order by a.name)
            from public.brands b join public.billing_accounts a on a.id = b.billing_account_id
            where a.name in ('Acme Group', 'Beacon Holdings', 'Cedar Group')),
        'assets', (select json_agg(json_build_object('account', ac.name, 'role', a.role, 'organization', a.organization_id,
            'uploaded_by', a.uploaded_by, 'replaced_at', a.replaced_at, 'new', a.created_at >= '2026-03-06',
            'in_use', exists (select 1 from public.brands b where a.id in (b.logo_asset_id, b.logo_dark_asset_id, b.icon_asset_id)),
            'variants', case when a.created_at >= '2026-03-06' then (select json_agg(json_build_object('name', v.key, 'width', v.value->'width',
                'height', v.value->'height', 'path', v.value->>'path' = 'branding/' || a.uuid || '/' || v.key || '.png') order by v.key)
                from jsonb_each(a.variants::jsonb) v) end,
            'created_at', case when a.created_at >= '2026-03-06' then a.created_at end) order by ac.name, a.created_at >= '2026-03-06', a.created_at, a.role)
            from public.brand_assets a join public.billing_accounts ac on ac.id = a.billing_account_id
            where ac.name in ('Acme Group', 'Beacon Holdings', 'Cedar Group')),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', l.subject_uuid::text, 'subject_id', l.subject_id,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes::jsonb, 'created_at', l.created_at) order by l.id)
            from public.activity_log l where l.event in ('brand.updated', 'brand.image_changed'))
    )::text as effects
    SQL;
$examples['brands.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $brandsEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($brandsEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['brands.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $brandsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
$brandsMade = DB::table('brand_assets')->whereIn('billing_account_id', [$branded->getKey(), $plain->getKey(), 984001])
    ->whereNotIn('id', $brandsAssetsBefore)->get(['id', 'uuid']);
DB::table('brands')->where('billing_account_id', 984001)->delete();
foreach ($brandsBefore as $row) {
    DB::table('brands')->where('id', $row['id'])->update($row);
}
DB::table('brand_assets')->whereIn('id', $brandsAssetsBefore)->update(['replaced_at' => null]);
DB::table('brand_assets')->whereIn('id', $brandsMade->pluck('id'))->delete();
foreach ($brandsMade as $made) {
    Storage::disk('local')->deleteDirectory('branding/'.$made->uuid);
}
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event in ('brand.updated', 'brand.image_changed');
    delete from public.billing_account_owners where billing_account_id = 984001
        or (billing_account_id = (select id from public.billing_accounts where name = 'Beacon Holdings')
            and user_id = (select id from public.users where email = 'admin@example.test'));
    delete from public.billing_allowance_overrides where billing_account_id = 984001;
    delete from public.billing_accounts where id = 984001;
    SQL);
foreach (['admin@example.test', 'viewer@example.test', 'manager@example.test', 'staff@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
