<?php

declare(strict_types=1);

/*
 * What a portal address is given before the app starts (spec 041, Part 13e):
 * `runtime-config.js`, the web app manifest and the icons, asked for by the portal's
 * proxy with the address's host; and whether a host is in use, which the proxy asks
 * with its token before it gets the host a certificate (Part 13g-3). Run by
 * record-examples.php, in its scope.
 *
 * Portal addresses are on for this section only, under `portal.example.test`, and the
 * platform names its site (`PLATFORM_URL`), which the **Powered by** line links to. The
 * fixtures are SQL a test runs again (`bootstrap.setup`), with the brand's icon files
 * kept on the disk as `bootstrap.file.*`:
 * - Oak (986001) has branding and a custom domain, a brand whose name needs escaping in
 *   a script, a logo, and an icon with two of its sizes on the disk;
 * - Pine (986002) has branding without the platform's name, and a brand with a short
 *   name and no pictures;
 * - Birch (986003) has branding and no brand;
 * - addresses that serve, a name renamed two days ago and one renamed long ago, and a
 *   suspended one (Rowan, 986004).
 * Nothing in this section changes anything.
 */

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;

$bootstrapEnv = static function (array $values): void {
    foreach ($values as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$bootstrapEnv(['PORTAL_ADDRESSES' => 'on', 'PORTAL_ADDRESSES_DOMAIN' => 'portal.example.test', 'PORTAL_ADDRESSES_TOKEN' => 'recorded-ask-token-0123456789abcdef',
    'PLATFORM_URL' => 'https://platform.example.test']);
$app = $boot();
$bootstrapStart = Carbon\Carbon::parse('2026-03-09 09:00:00', 'UTC');
$bootstrapClock = 0;
$bootstrapOrder = [];
$bootstrapGuest = $browser();
$bootstrapGuest->stamp = true;
$bootstrapGuest->keep = ['X-Accel-Redirect', 'X-Content-Type-Options', 'Content-Disposition', 'Content-Length', 'Content-Security-Policy'];
$bootstrapStep = static function (string $host, string $name, string $path, int $status) use (&$bootstrapOrder, &$bootstrapClock, $bootstrapStart, $bootstrapGuest, $expect): void {
    $bootstrapClock += 5;
    Carbon\Carbon::setTestNow($bootstrapStart->copy()->addSeconds($bootstrapClock));
    $expect($bootstrapGuest->send("bootstrap.{$name}", 'GET', $path, null, ['Host' => $host]), $status, "bootstrap.{$name}");
    $bootstrapOrder[] = "bootstrap.{$name}";
};

$bootstrapSetup = <<<'SQL'
    do $$
    declare
        sam bigint := (select id from public.users where email = 'super@example.test');
    begin
        insert into public.billing_accounts (id, uuid, name, contact_email, created_at, updated_at) values
            (986001, '00000000-0000-4000-8000-000000986001', 'Oak Group', 'oak@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986002, '00000000-0000-4000-8000-000000986002', 'Pine Group', 'pine@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986003, '00000000-0000-4000-8000-000000986003', 'Birch Group', 'birch@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986004, '00000000-0000-4000-8000-000000986004', 'Rowan Group', 'rowan@example.test', '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at) values
            (986001, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986001, 'custom_domain', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986002, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986002, 'hide_powered_by', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986003, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986004, 'branding', 1, 'recorded example', sam, '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.brand_assets (id, uuid, billing_account_id, role, content_hash, variants, created_at, updated_at) values
            (986021, '00000000-0000-4000-8000-000000986021', 986001, 'logo', '1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef',
                '{"logo": {"path": "branding/00000000-0000-4000-8000-000000986021/logo.png", "width": 1, "height": 1, "bytes": 70}}',
                '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986022, '00000000-0000-4000-8000-000000986022', 986001, 'icon', 'fedcba0987654321fedcba0987654321fedcba0987654321fedcba0987654321',
                '{"512": {"path": "branding/00000000-0000-4000-8000-000000986022/512.png", "width": 512, "height": 512, "bytes": 70},
                  "192": {"path": "branding/00000000-0000-4000-8000-000000986022/192.png", "width": 192, "height": 192, "bytes": 70},
                  "180": {"path": "branding/00000000-0000-4000-8000-000000986022/180.png", "width": 180, "height": 180, "bytes": 70},
                  "maskable": {"path": "branding/00000000-0000-4000-8000-000000986022/maskable.png", "width": 512, "height": 512, "bytes": 70}}',
                '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.brands (id, uuid, billing_account_id, product_name, short_name, support_url, logo_asset_id, icon_asset_id, created_at, updated_at) values
            (986031, '00000000-0000-4000-8000-000000986031', 986001, 'Oak <Works> & ''Co'' "Ltd"', null, 'https://help.oak.example.org/start?a=1&b=2',
                986021, 986022, '2026-03-01 10:00:00', '2026-03-01 10:00:00'),
            (986032, '00000000-0000-4000-8000-000000986032', 986002, 'Pine Portal for Plants', 'Pine', null, null, null,
                '2026-03-01 10:00:00', '2026-03-01 10:00:00');
        insert into public.portal_addresses (id, uuid, billing_account_id, kind, host, state, claim_token, claimed_at, activated_at,
                released_at, suspended_at, redirect_to_id, failed_checks, created_at, updated_at) values
            (986041, '00000000-0000-4000-8000-000000986041', 986001, 'name', 'oak.portal.example.test', 'active', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, null, null, 0, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (986042, '00000000-0000-4000-8000-000000986042', 986001, 'domain', 'portal.oak.example.org', 'active', 'gggggggggggggggggggg',
                '2026-02-01 10:00:00', '2026-02-01 11:00:00', null, null, null, 0, '2026-02-01 10:00:00', '2026-02-01 11:00:00'),
            (986043, '00000000-0000-4000-8000-000000986043', 986002, 'name', 'pine.portal.example.test', 'active', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, null, null, 0, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (986044, '00000000-0000-4000-8000-000000986044', 986003, 'name', 'birch.portal.example.test', 'unreachable', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, null, null, 0, '2026-02-01 10:00:00', '2026-02-01 10:00:00'),
            (986045, '00000000-0000-4000-8000-000000986045', 986001, 'name', 'acorn.portal.example.test', 'released', null,
                '2026-01-01 10:00:00', '2026-01-01 10:00:00', '2026-03-07 10:00:00', null, 986041, 0, '2026-01-01 10:00:00', '2026-03-07 10:00:00'),
            (986046, '00000000-0000-4000-8000-000000986046', 986001, 'name', 'sapling.portal.example.test', 'released', null,
                '2025-12-01 10:00:00', '2025-12-01 10:00:00', '2026-01-01 10:00:00', null, 986041, 0, '2025-12-01 10:00:00', '2026-01-01 10:00:00'),
            (986047, '00000000-0000-4000-8000-000000986047', 986004, 'name', 'resting.portal.example.test', 'suspended', null,
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', null, '2026-03-01 10:00:00', null, 0, '2026-02-01 10:00:00', '2026-03-01 10:00:00');
    end
    $$;
    SQL;
DB::unprepared($bootstrapSetup);
$examples['bootstrap.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $bootstrapSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// Two of the icon's sizes are on the disk; the others are listed but missing.
$bootstrapFiles = [
    'branding/00000000-0000-4000-8000-000000986022/192.png' => base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='),
    'branding/00000000-0000-4000-8000-000000986022/maskable.png' => base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg=='),
];
foreach (array_values(array_keys($bootstrapFiles)) as $i => $path) {
    Storage::disk('local')->put($path, $bootstrapFiles[$path]);
    $examples["bootstrap.file.{$i}"] = ['request' => ['method' => 'FILE', 'path' => $path, 'body' => base64_encode($bootstrapFiles[$path]), 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
}
DB::table('cache')->where('key', 'like', '%portal-address%')->delete();

$runtime = '/api/v1/portal/runtime-config.js';
$manifest = '/api/v1/portal/manifest.webmanifest';
$icons = '/api/v1/portal/icons/';

/* The settings and brand the portal starts with. */

$bootstrapStep('oak.portal.example.test', 'runtime.name', $runtime, 200);
$bootstrapStep('portal.oak.example.org', 'runtime.domain', $runtime, 200);
$bootstrapStep('PORTAL.OAK.EXAMPLE.ORG.', 'runtime.domain.written-otherwise', $runtime, 200);
$bootstrapStep('pine.portal.example.test', 'runtime.unbranded-platform', $runtime, 200);
$bootstrapStep('birch.portal.example.test', 'runtime.no-brand', $runtime, 200);
$bootstrapStep('acorn.portal.example.test', 'runtime.moved', $runtime, 200);
$bootstrapStep('sapling.portal.example.test', 'runtime.moved-long-ago', $runtime, 200);
$bootstrapStep('resting.portal.example.test', 'runtime.suspended', $runtime, 200);
$bootstrapStep('nobody.portal.example.test', 'runtime.unclaimed', $runtime, 200);
$bootstrapStep('localhost', 'runtime.platform', $runtime, 200);

/* The installed app's manifest. */

$bootstrapStep('oak.portal.example.test', 'manifest', $manifest, 200);
$bootstrapStep('pine.portal.example.test', 'manifest.short-name', $manifest, 200);
$bootstrapStep('birch.portal.example.test', 'manifest.no-brand', $manifest, 200);
$bootstrapStep('resting.portal.example.test', 'manifest.suspended', $manifest, 404);
$bootstrapStep('localhost', 'manifest.platform', $manifest, 404);

/* The icons: the brand's, else the platform's own file through the proxy. */

$bootstrapStep('oak.portal.example.test', 'icon', $icons.'pwa-192x192.png', 200);
$bootstrapStep('portal.oak.example.org', 'icon.maskable', $icons.'maskable-icon-512x512.png', 200);
$bootstrapStep('oak.portal.example.test', 'icon.size-missing', $icons.'pwa-64x64.png', 204);
$bootstrapStep('oak.portal.example.test', 'icon.file-missing', $icons.'pwa-512x512.png', 204);
$bootstrapStep('pine.portal.example.test', 'icon.no-icon', $icons.'apple-touch-icon-180x180.png', 204);
$bootstrapStep('resting.portal.example.test', 'icon.suspended', $icons.'pwa-192x192.png', 404);
$bootstrapStep('oak.portal.example.test', 'icon.unknown-name', $icons.'favicon.ico', 404);

/* Whether a host is in use, as the proxy asks before it gets a certificate. */

$ask = static fn (array $query): string => '/api/internal/portal-addresses/ask?'.http_build_query($query);
$askToken = 'recorded-ask-token-0123456789abcdef';
$bootstrapStep('localhost', 'ask.name', $ask(['domain' => 'oak.portal.example.test', 'token' => $askToken]), 200);
$bootstrapStep('localhost', 'ask.domain', $ask(['domain' => 'PORTAL.OAK.EXAMPLE.ORG.:443', 'token' => $askToken]), 200);
$bootstrapStep('localhost', 'ask.moved', $ask(['domain' => 'acorn.portal.example.test', 'token' => $askToken]), 200);
$bootstrapStep('localhost', 'ask.moved-long-ago', $ask(['domain' => 'sapling.portal.example.test', 'token' => $askToken]), 404);
$bootstrapStep('localhost', 'ask.suspended', $ask(['domain' => 'resting.portal.example.test', 'token' => $askToken]), 404);
$bootstrapStep('localhost', 'ask.unclaimed', $ask(['domain' => 'nobody.portal.example.test', 'token' => $askToken]), 404);
$bootstrapStep('localhost', 'ask.no-domain', $ask(['domain' => '  ', 'token' => $askToken]), 404);
$bootstrapStep('localhost', 'ask.wrong-token', $ask(['domain' => 'oak.portal.example.test', 'token' => $askToken.'x']), 401);
$bootstrapStep('localhost', 'ask.no-token', $ask(['domain' => 'oak.portal.example.test']), 401);
Carbon\Carbon::setTestNow();

$examples['bootstrap.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $bootstrapOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$bootstrapEnv(['PORTAL_ADDRESSES' => 'off', 'PORTAL_ADDRESSES_DOMAIN' => '', 'PORTAL_ADDRESSES_TOKEN' => '', 'PLATFORM_URL' => '']);
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.portal_addresses where id between 986000 and 986999;
    delete from public.brands where id between 986000 and 986999;
    delete from public.brand_assets where id between 986000 and 986999;
    delete from public.billing_allowance_overrides where billing_account_id between 986000 and 986999;
    delete from public.billing_accounts where id between 986000 and 986999;
    SQL);
Storage::disk('local')->deleteDirectory('branding/00000000-0000-4000-8000-000000986022');
DB::table('cache')->where('key', 'like', '%portal-address%')->delete();
