<?php

declare(strict_types=1);

/*
 * Records what the PHP application answers, for the Go application's tests to match
 * (spec 041, research R11): it puts a small cast of people and organizations in the
 * database it is pointed at, sends the PHP application real requests in this process,
 * and keeps each request with its answer in `api_go_test.examples`.
 *
 * tooling/api-go/prepare-test-db runs it on the template database, so every copy the
 * Go tests work on holds the cast and the answers together. It runs against no other
 * database: it refuses one that already has people in it.
 *
 *   DB_URL=postgres://... php tooling/api-go/record-examples.php
 */

use App\Domain\Administration\Services\OrganizationDefaultRoles;
use App\Domain\Administration\Services\OrganizationRoleManager;
use App\Domain\Authorization\Enums\OrganizationRoleName;
use App\Domain\Authorization\Models\PlatformRole;
use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\Billing\Models\BillingAccount;
use App\Domain\Branding\Models\Brand;
use App\Domain\Branding\Models\BrandAsset;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Foundation\Application;
use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Str;
use Spatie\Permission\Models\Permission;
use Spatie\Permission\PermissionRegistrar;

$api = dirname(__DIR__, 2).'/apps/api';
require $api.'/vendor/autoload.php';

// Everything the answers depend on is set here (not the `testing` environment: there
// Laravel skips the anti-forgery check), so a developer's own `.env` changes
// nothing; apps/api-go/tests/tests.go gives the Go application the same. Sessions and
// counted attempts are kept in the database, because every request below is answered
// by an application of its own, as a request to a server is.
foreach ([
    'APP_ENV' => 'local', 'APP_DEBUG' => 'false', 'APP_NAME' => 'Laravel', 'APP_URL' => 'http://localhost',
    'APP_KEY' => 'base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=', 'BCRYPT_ROUNDS' => '4',
    'DB_CONNECTION' => 'pgsql',
    'SESSION_DRIVER' => 'database', 'SESSION_COOKIE' => 'laravel-session', 'SESSION_DOMAIN' => '',
    'CACHE_STORE' => 'database', 'QUEUE_CONNECTION' => 'sync', 'MAIL_MAILER' => 'array',
    'FRONTEND_URL' => 'http://localhost:5173', 'ADMIN_FRONTEND_URL' => 'http://localhost:5174',
    'SANCTUM_STATEFUL_DOMAINS' => 'localhost:5173,localhost:5174', 'CORS_ALLOWED_ORIGINS' => 'http://localhost:5173,http://localhost:5174', 'PASSKEYS_RP_ID' => '', 'PASSKEYS_ALLOWED_ORIGINS' => '',
    'IOT_ADAPTERS_ENABLED' => 'false', 'IOT_AGENTS_ENABLED' => 'false', 'IOT_PARTNER_CONNECTIONS_ENABLED' => 'false',
    'IOT_OPS_ENABLED' => 'false', 'PORTAL_ADDRESSES' => 'off',
] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$boot = static function () use ($api): Application {
    $app = require $api.'/bootstrap/app.php';
    $app->make(ConsoleKernel::class)->bootstrap();

    return $app;
};
$app = $boot();

if (User::query()->exists()) {
    fwrite(STDERR, "record-examples: this database already has people in it; it runs on a freshly built template only\n");
    exit(1);
}

const ORIGIN = 'http://localhost:5173';
// What tells a browser whether a page on another origin may read the answer.
const CROSS_ORIGIN = [
    'Access-Control-Allow-Origin', 'Access-Control-Allow-Credentials', 'Access-Control-Allow-Methods',
    'Access-Control-Allow-Headers', 'Access-Control-Max-Age', 'Access-Control-Expose-Headers',
];
const PASSWORD = 'password';

/* ---------------------------------------------------------------- the cast */

$person = static function (string $name, string $email, array $more = []): User {
    $user = new User;
    $user->forceFill(['name' => $name, 'email' => $email, 'password' => Hash::make(PASSWORD), 'email_verified_at' => '2026-01-05 08:30:00', ...$more])->save();

    return $user;
};
$organization = static function (BillingAccount $account, string $name, string $slug, array $more = []): Organization {
    $created = new Organization(['name' => $name, 'slug' => $slug]);
    $created->forceFill(['billing_account_id' => $account->getKey(), ...$more])->save();
    app(OrganizationDefaultRoles::class)->ensure($created);

    return $created;
};
$join = static function (User $user, Organization $organization, OrganizationRoleName $role): void {
    $user->organizations()->attach($organization->getKey());
    $roleId = DB::table('roles')->where('organization_id', $organization->getKey())->where('name', $role->value)->value('id');
    app(OrganizationRoleManager::class)->syncMemberRoles($organization, $user, [(int) $roleId]);
};
$asset = static function (array $owner, string $role, int $width, int $height): BrandAsset {
    return BrandAsset::query()->create([
        ...$owner,
        'role' => $role,
        'content_hash' => hash('sha256', $role.json_encode($owner)),
        'variants' => ['logo' => ['path' => 'brand/'.Str::uuid().'.png', 'width' => $width, 'height' => $height, 'bytes' => 1024]],
    ]);
};

$admin = $person('Asha Admin', 'admin@example.test');
$viewer = $person('Vik Viewer', 'viewer@example.test', ['email_verified_at' => null]);
$nobody = $person('Nora Nobody', 'nobody@example.test');
$super = $person('Sam Super', 'super@example.test', ['is_super_admin' => true]);
$staff = $person('Stef Staff', 'staff@example.test');
$strict = $person('Rae Required', 'required@example.test');
$twoStep = $person('Tess Twostep', 'twostep@example.test');

// A billing account with a brand in effect, and one with nothing of its own.
$branded = BillingAccount::query()->create(['name' => 'Acme Group', 'contact_email' => 'billing@example.test']);
DB::table('billing_account_owners')->insert(['billing_account_id' => $branded->getKey(), 'user_id' => $admin->getKey(), 'added_by' => $admin->getKey(), 'created_at' => now()]);
DB::table('billing_allowance_overrides')->insert(['billing_account_id' => $branded->getKey(), 'kind' => 'branding', 'value' => 1, 'note' => 'recorded example', 'set_by' => $super->getKey(), 'created_at' => now(), 'updated_at' => now()]);
$brand = new Brand(['billing_account_id' => $branded->getKey()]);
$brand->forceFill([
    'product_name' => 'Acme Monitor',
    'logo_asset_id' => $asset(['billing_account_id' => $branded->getKey()], BrandAsset::LOGO, 320, 80)->getKey(),
    'logo_dark_asset_id' => $asset(['billing_account_id' => $branded->getKey()], BrandAsset::LOGO_DARK, 320, 80)->getKey(),
    'revision' => 1,
])->save();
$plain = BillingAccount::query()->create(['name' => 'Beacon Holdings']);
// A brand that is written but not allowed: it must not show.
(new Brand(['billing_account_id' => $plain->getKey()]))->forceFill(['product_name' => 'Beacon View', 'revision' => 1])->save();

$acme = $organization($branded, 'Acme Manufacturing', 'acme-manufacturing', ['agent_access_enabled' => true]);
$harbour = $organization($branded, 'Harbour Shop', 'harbour-shop');
$harbour->forceFill(['logo_asset_id' => $asset(['organization_id' => $harbour->getKey()], BrandAsset::LOGO, 200, 60)->getKey()])->save();
$beacon = $organization($plain, 'Beacon Labs', 'beacon-labs');
$vault = $organization($plain, 'Vault Works', 'vault-works', ['two_step_required' => true]);
// One nobody in the cast belongs to: only a super administrator sees it.
$organization($plain, 'Zenith Depot', 'zenith-depot');

$join($admin, $acme, OrganizationRoleName::ORGANIZATION_ADMIN);
$join($admin, $harbour, OrganizationRoleName::MODERATOR);
$join($viewer, $acme, OrganizationRoleName::MEMBER);
$join($viewer, $beacon, OrganizationRoleName::MODERATOR);
$join($strict, $vault, OrganizationRoleName::MEMBER);
$join($twoStep, $acme, OrganizationRoleName::MEMBER);

// A permission granted to the person directly, not through a role.
DB::table('model_has_permissions')->insert([
    'permission_id' => Permission::query()->where('name', 'Device.manage')->where('guard_name', 'web')->value('id'),
    'model_type' => $viewer->getMorphClass(),
    'model_id' => $viewer->getKey(),
    'organization_id' => $beacon->getKey(),
]);

// Platform staff who may open administration and nothing more.
$support = PlatformRole::query()->create(['key' => 'recorded-support', 'display_name' => 'Recorded support']);
$support->permissions()->attach(Permission::query()->where('name', PlatformAdministrationPermission::ACCESS->value)->value('id'));
$staff->platformRoles()->attach($support->getKey());

// Two-step sign-in set up and confirmed.
$twoStep->forceFill([
    'two_factor_secret' => encrypt('JBSWY3DPEHPK3PXP'),
    'two_factor_recovery_codes' => encrypt((string) json_encode(['aaaaaaaaaa-bbbbbbbbbb'])),
    'two_factor_confirmed_at' => now(),
])->save();

// Push turned on at a portal address, for `push_devices_elsewhere`.
$addressId = DB::table('portal_addresses')->insertGetId([
    'uuid' => (string) Str::uuid(), 'billing_account_id' => $branded->getKey(), 'kind' => 'name', 'host' => 'acme.portal.example.test',
    'state' => 'active', 'created_at' => now(), 'updated_at' => now(),
]);
DB::table('push_devices')->insert([
    'uuid' => (string) Str::uuid(), 'user_id' => $admin->getKey(), 'endpoint' => 'https://push.example.test/recorded',
    'endpoint_hash' => hash('sha256', 'https://push.example.test/recorded'), 'public_key' => 'recorded', 'auth_token' => 'recorded',
    'label' => 'Chrome on macOS', 'created_at' => now(), 'last_synced_at' => now(), 'portal_address_id' => $addressId,
]);

// A sign-up nobody confirmed yet.
DB::table('sign_ups')->insert([
    'uuid' => (string) Str::uuid(), 'name' => 'Pat Pending', 'email' => 'pending@example.test', 'organization_name' => 'Pending Works',
    'password' => Hash::make(PASSWORD), 'state' => 'waiting', 'token_hash' => hash('sha256', 'recorded'), 'token_expires_at' => now()->addDay(),
    'sends' => 1, 'last_sent_at' => now(), 'created_at' => now(), 'updated_at' => now(),
]);

app(PermissionRegistrar::class)->forgetCachedPermissions();

/* ------------------------------------------------------------ the requests */

$examples = [];

/**
 * A browser: it keeps the cookies it is given and sends the CSRF token back, as the
 * portal does.
 */
$browser = static function () use ($boot, &$examples): object {
    static $browsers = 0;
    $browsers++;

    $browser = new class($boot, $examples)
    {
        /** @var array<string, string> */
        public array $cookies = [];

        public bool $sendToken = true;

        public string $address = '198.51.100.10';

        public function __construct(private readonly Closure $boot, private array &$examples) {}

        /**
         * @param  array<string, mixed>|null  $body
         * @param  array<string, string>  $headers
         */
        public function send(string $name, string $method, string $path, ?array $body = null, array $headers = ['Origin' => ORIGIN]): int
        {
            $headers = ['Accept' => 'application/json', ...$headers];
            if ($body !== null) {
                $headers['Content-Type'] = 'application/json';
            }
            $server = ['REMOTE_ADDR' => $this->address];
            foreach ($headers as $header => $value) {
                $key = strtoupper(str_replace('-', '_', $header));
                $server[in_array($key, ['CONTENT_TYPE', 'CONTENT_LENGTH'], true) ? $key : 'HTTP_'.$key] = $value;
            }
            if ($this->sendToken && isset($this->cookies['XSRF-TOKEN']) && isset($headers['Origin'])) {
                $server['HTTP_X_XSRF_TOKEN'] = $this->cookies['XSRF-TOKEN'];
            }

            // An application of its own, so nothing of the request before carries over.
            $app = ($this->boot)();
            $kernel = $app->make(HttpKernel::class);
            $request = Request::create($path, $method, [], $this->cookies, [], $server, $body === null ? null : (string) json_encode($body));
            $response = $kernel->handle($request);
            $kernel->terminate($request, $response);
            $app->make('db')->disconnect();

            $cookies = [];
            $keptSignIn = null;
            foreach ($response->headers->getCookies() as $cookie) {
                $cookies[] = $cookie->getName();
                // What the browser now holds to stay signed in, as the server encrypted it.
                if ($cookie->getName() === 'iot_kept' && ! $cookie->isCleared()) {
                    $keptSignIn = (string) $cookie->getValue();
                }
                if ($cookie->isCleared()) {
                    unset($this->cookies[$cookie->getName()]);
                } else {
                    $this->cookies[$cookie->getName()] = (string) $cookie->getValue();
                }
            }
            sort($cookies);

            $kept = [];
            foreach (['Content-Type', 'Cache-Control', 'X-RateLimit-Limit', 'X-RateLimit-Remaining', 'X-RateLimit-Reset', 'Retry-After', 'Allow', 'Vary', ...CROSS_ORIGIN] as $header) {
                if ($response->headers->has($header)) {
                    $kept[$header] = (string) $response->headers->get($header);
                }
            }
            $content = (string) $response->getContent();
            $this->examples[$name] = [
                'request' => ['method' => $method, 'path' => $path, 'body' => $body, 'headers' => $headers],
                'response' => [
                    'status' => $response->getStatusCode(),
                    'headers' => $kept,
                    'cookies' => $cookies,
                    ...($keptSignIn === null ? [] : ['kept_sign_in' => $keptSignIn]),
                    'body' => $content === '' ? null : (json_validate($content) ? json_decode($content, false, 512, JSON_THROW_ON_ERROR) : $content),
                ],
            ];

            return $response->getStatusCode();
        }

        public function signIn(string $name, string $email, array $more = []): int
        {
            $this->send($name.'.csrf-cookie', 'GET', '/sanctum/csrf-cookie');

            return $this->send($name, 'POST', '/api/v1/auth/login', ['email' => $email, 'password' => PASSWORD, ...$more]);
        }
    };
    // Each from an address of its own: sign-in attempts are counted per address.
    $browser->address = '198.51.100.'.$browsers;

    return $browser;
};
$login = '/api/v1/auth/login';
$expect = static function (int $got, int $want, string $what): void {
    if ($got !== $want) {
        fwrite(STDERR, "record-examples: {$what} answered {$got}, not {$want}\n");
        exit(1);
    }
};

// Nobody signed in.
$guest = $browser();
$expect($guest->send('csrf-cookie', 'GET', '/sanctum/csrf-cookie'), 204, 'the CSRF cookie route');
$expect($guest->send('me.guest', 'GET', '/api/v1/me'), 401, 'me for a guest');
$expect($guest->send('logout.guest', 'POST', '/api/v1/auth/logout'), 401, 'sign-out for a guest');
$expect($guest->send('login.empty', 'POST', $login, []), 422, 'an empty sign-in');
$expect($guest->send('login.invalid', 'POST', $login, ['email' => 'not an address', 'password' => ['a'], 'remember' => 'perhaps']), 422, 'an invalid sign-in');
$expect($guest->send('login.unknown', 'POST', $login, ['email' => 'stranger@example.test', 'password' => PASSWORD]), 422, 'an unknown address');
$expect($guest->send('login.wrong-password', 'POST', $login, ['email' => 'admin@example.test', 'password' => 'not-the-password']), 422, 'a wrong password');
$expect($guest->send('login.method', 'GET', $login), 405, 'a GET of sign-in');

// Another origin's page: the browser asks first, and reads the answer only when told it may.
$asks = ['Access-Control-Request-Method' => 'POST', 'Access-Control-Request-Headers' => 'content-type,x-xsrf-token'];
$expect($guest->send('cors.preflight', 'OPTIONS', $login, null, ['Origin' => ORIGIN, ...$asks]), 204, 'a preflight from the portal');
$expect($guest->send('cors.preflight.stranger', 'OPTIONS', $login, null, ['Origin' => 'https://elsewhere.example.com', ...$asks]), 204, 'a preflight from elsewhere');
$expect($guest->send('cors.stranger', 'GET', '/api/v1/me', null, ['Origin' => 'https://elsewhere.example.com']), 401, 'me from elsewhere');

// The browser's token left out: the request is refused before anything is read.
$forged = $browser();
$forged->send('forged.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$forged->sendToken = false;
$expect($forged->send('login.no-token', 'POST', $login, ['email' => 'admin@example.test', 'password' => PASSWORD]), 419, 'a sign-in without the token');

// Not from a page of ours: no session, so no token is asked for.
$script = $browser();
$expect($script->send('login.no-origin.wrong-password', 'POST', $login, ['email' => 'admin@example.test', 'password' => 'not-the-password'], []), 422, 'a wrong password without an origin');
$expect($script->send('me.no-origin', 'GET', '/api/v1/me', null, []), 401, 'me without an origin');
$expect($script->send('me.bearer', 'GET', '/api/v1/me', null, ['Authorization' => 'Bearer 1|not-a-token']), 401, 'me with a bearer token');

// People who sign in with a password alone.
foreach (['admin' => $admin, 'viewer' => $viewer, 'nobody' => $nobody] as $who => $user) {
    $session = $browser();
    $expect($session->signIn("login.{$who}", $user->email), 200, "sign-in for {$who}");
    $expect($session->send("me.{$who}", 'GET', '/api/v1/me'), 200, "me for {$who}");
    $expect($session->send("logout.{$who}", 'POST', '/api/v1/auth/logout'), 200, "sign-out for {$who}");
    $expect($session->send("me.{$who}.signed-out", 'GET', '/api/v1/me'), 401, "me after sign-out for {$who}");
}

// The space around an address is dropped; its case is not changed.
$typed = $browser();
$expect($typed->signIn('login.admin.spaces', '  admin@example.test '), 200, 'sign-in with space around the address');
$typed = $browser();
$expect($typed->signIn('login.admin.case', 'Admin@Example.TEST'), 422, 'sign-in with the address in another case');

// People for whom the password is not the whole sign-in, or who must set more up.
$session = $browser();
$expect($session->signIn('login.twostep', $twoStep->email), 202, 'sign-in with two-step on');
foreach (['super' => $super, 'staff' => $staff, 'required' => $strict] as $who => $user) {
    $session = $browser();
    $expect($session->signIn("login.{$who}", $user->email), 200, "sign-in for {$who}");
    $expect($session->send("me.{$who}", 'GET', '/api/v1/me'), 200, "me for {$who}");
}

// Keep me signed in, and a sign-up nobody confirmed.
$session = $browser();
$expect($session->signIn('login.remember', $admin->email, ['remember' => true]), 200, 'a kept sign-in');
$session = $browser();
$expect($session->signIn('login.pending', 'pending@example.test'), 403, 'sign-in to an unconfirmed sign-up');

// Guessing: the sixth try for one account from one address is refused.
$guesser = $browser();
$guesser->address = '203.0.113.7';
foreach (range(1, 5) as $try) {
    $expect($guesser->send("throttle.{$try}", 'POST', $login, ['email' => 'viewer@example.test', 'password' => 'guess'], []), 422, "guess {$try}");
}
$expect($guesser->send('throttle.6', 'POST', $login, ['email' => ' Viewer@example.test', 'password' => 'guess'], []), 429, 'the sixth guess');

/* ------------------------------------------------------------- keeping them */

$app = $boot();
DB::statement('create schema if not exists api_go_test');
DB::statement('create table api_go_test.examples (name text primary key, example jsonb not null)');
foreach ($examples as $name => $example) {
    DB::table('api_go_test.examples')->insert(['name' => $name, 'example' => json_encode($example, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)]);
}
// The cast's sessions and guesses belong to the recording, not to the tests.
DB::table('sessions')->delete();
DB::table('cache')->delete();
// The kept sign-in stays: a test ends it with the cookie recorded beside it.

echo 'recorded '.count($examples)." examples\n";
