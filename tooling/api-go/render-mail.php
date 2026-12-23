<?php

declare(strict_types=1);

/*
 * Renders notification mails the way the PHP application does, for the Go
 * application's tests to compare with (spec 041, T047, research R14). It reads a JSON
 * object on standard input and writes each message's HTML and text as JSON:
 *
 *   {"app": {"name": "Laravel", "url": "http://localhost"},
 *    "messages": [{"subject": "...", "greeting": "...", "intro": ["..."],
 *                  "action": {"text": "...", "url": "..."}, "outro": ["..."],
 *                  "salutation": "..."}]}
 *
 * Every field of a message but `intro` and `outro` may be left out. A message may carry
 * the brand it goes out in (spec 036, research R11), which writes it in the brand's
 * template and signs it with the brand's name; `name` and `home_url` are needed:
 *
 *   {"brand": {"name": "...", "logo_url": "...", "support_url": "...", "home_url": "..."}, ...}
 *
 * A message may
 * instead name one of the application's notifications, rendered for a person:
 *
 *   {"security_changed": {"event": "person.recovery_code_used", "details": {"remaining": 2}},
 *    "person": {"name": "...", "email": "..."}}
 *   {"password_reset": {"token": "..."}, "person": {"name": "...", "email": "..."}}
 *   {"organization_invitation": {"organization": "...", "token": "...", "expires_at": "2026-01-10 09:00:00"}}
 *   {"organization_invitation": {"super": true, "token": "...", "expires_at": "2026-01-10 09:00:00"}}
 *   {"organization_welcome": {"organization": "...", "uuid": "...", "permissions": ["Device.view"]},
 *    "person": {"name": "...", "email": "..."}}
 *   {"sign_up_confirmation": {"name": "...", "token": "..."}}
 *   {"sign_up_account_exists": {}, "person": {"name": "...", "email": "..."}}
 *   {"sign_up_welcome": {"organization": "...", "uuid": "...", "free_beta": true},
 *    "person": {"name": "...", "email": "..."}}
 *   {"access_requested": {"name": "...", "email": "...", "company": null, "phone": null, "message": null}}
 *   {"certificate_expiring": {"organization": "...", "uuid": "...", "connection": "...",
 *    "certificate": "server", "expires_at": "2026-12-24T10:00:00+00:00", "adapter": null}}
 *    (with `brand` too, for the organization's brand)
 *
 * `now` (UTC) is the time it renders at, the clock's when left out.
 *
 * `app.portal` is FRONTEND_URL. The database is SQLite in memory: the welcome mail
 * reads the permissions the person holds, which are written there first.
 */

use App\Domain\Administration\Models\OrganizationInvitation;
use App\Domain\Administration\Notifications\OrganizationInvitationNotification;
use App\Domain\Administration\Notifications\OrganizationWelcomeNotification;
use App\Domain\Authentication\Notifications\PasswordResetNotification;
use App\Domain\DeviceAdapters\Notifications\CertificateExpiringNotification;
use App\Domain\Authentication\Notifications\SecurityChanged;
use App\Domain\Branding\Services\MailBrand;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use App\Domain\SignUp\Notifications\AccessRequested;
use App\Domain\SignUp\Notifications\SignUpAccountExists;
use App\Domain\SignUp\Notifications\SignUpConfirmation;
use App\Domain\SignUp\Notifications\SignUpWelcome;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Illuminate\Mail\Markdown;
use Illuminate\Notifications\Messages\MailMessage;

$input = json_decode((string) stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

$api = dirname(__DIR__, 2).'/apps/api';
require $api.'/vendor/autoload.php';
foreach ([
    'APP_ENV' => 'local', 'APP_DEBUG' => 'false', 'APP_NAME' => $input['app']['name'], 'APP_URL' => $input['app']['url'],
    'APP_KEY' => 'base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=', 'FRONTEND_URL' => $input['app']['portal'] ?? 'http://localhost:5173',
    'DB_CONNECTION' => 'sqlite', 'DB_DATABASE' => ':memory:', 'CACHE_STORE' => 'array', 'MAIL_MAILER' => 'array',
] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = require $api.'/bootstrap/app.php';
$app->make(ConsoleKernel::class)->bootstrap();
// The time the caller says it is: a mail carries the year, and what has expired.
if (isset($input['now'])) {
    Illuminate\Support\Carbon::setTestNow($input['now']);
}

// A message in the brand a spec names (`brand`), or as it is.
$branded = static function (MailMessage $message, array $spec): MailMessage {
    if (! isset($spec['brand'])) {
        return $message;
    }
    // MailBrand is made only from a billing account; the values are set on one directly.
    $brand = (new ReflectionClass(MailBrand::class))->newInstanceWithoutConstructor();
    (function (array $values): void {
        $this->name = $values['name'];
        $this->logoUrl = $values['logo_url'] ?? null;
        $this->supportUrl = $values['support_url'] ?? null;
        $this->homeUrl = $values['home_url'];
    })->call($brand, $spec['brand']);

    return $brand->apply($message);
};
$rendered = [];
foreach ($input['messages'] as $spec) {
    if (isset($spec['organization_invitation'])) {
        // An organization with no billing account: no brand, links on the platform's portal.
        // Or, with `super`, an invitation to become a super administrator.
        $super = (bool) ($spec['organization_invitation']['super'] ?? false);
        $organization = $super ? null : (new Organization)->forceFill(['name' => $spec['organization_invitation']['organization']])->setRelation('billingAccount', null);
        $invitation = (new OrganizationInvitation)->forceFill(['grants_super_admin' => $super, 'expires_at' => $spec['organization_invitation']['expires_at']])
            ->setRelation('organization', $organization);
        $message = (new OrganizationInvitationNotification($invitation, $spec['organization_invitation']['token']))
            ->toMail(new Illuminate\Notifications\AnonymousNotifiable);
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];

        continue;
    }
    if (isset($spec['organization_welcome'])) {
        // What the person holds in the organization, as granted directly.
        foreach (['permissions', 'model_has_permissions', 'model_has_roles', 'role_has_permissions'] as $table) {
            Schema::dropIfExists($table);
        }
        Schema::create('permissions', static function (Blueprint $table): void {
            $table->id();
            $table->string('name');
            $table->string('guard_name');
        });
        foreach (['model_has_permissions' => 'permission_id', 'model_has_roles' => 'role_id'] as $table => $key) {
            Schema::create($table, static function (Blueprint $table) use ($key): void {
                $table->unsignedBigInteger($key);
                $table->string('model_type');
                $table->unsignedBigInteger('model_id');
                $table->unsignedBigInteger('organization_id');
            });
        }
        Schema::create('role_has_permissions', static function (Blueprint $table): void {
            $table->unsignedBigInteger('permission_id');
            $table->unsignedBigInteger('role_id');
        });
        $person = (new User)->forceFill(['id' => 1, 'name' => $spec['person']['name'], 'email' => $spec['person']['email']]);
        foreach ($spec['organization_welcome']['permissions'] as $i => $name) {
            DB::table('permissions')->insert(['id' => $i + 1, 'name' => $name, 'guard_name' => 'web']);
            DB::table('model_has_permissions')->insert(['permission_id' => $i + 1, 'model_type' => $person->getMorphClass(), 'model_id' => 1, 'organization_id' => 1]);
        }
        $organization = (new Organization)->forceFill(['id' => 1, 'uuid' => $spec['organization_welcome']['uuid'], 'name' => $spec['organization_welcome']['organization']])
            ->setRelation('billingAccount', null);
        $message = (new OrganizationWelcomeNotification($organization))->toMail($person);
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];

        continue;
    }
    if (isset($spec['access_requested'])) {
        $message = (new AccessRequested($spec['access_requested']))->toMail(new Illuminate\Notifications\AnonymousNotifiable);
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'reply_to' => $message->replyTo,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];

        continue;
    }
    if (isset($spec['sign_up_confirmation']) || isset($spec['sign_up_account_exists']) || isset($spec['sign_up_welcome'])) {
        // The welcome reads whether the deployment is a free beta from the settings row.
        Schema::dropIfExists('sign_up_settings');
        Schema::create('sign_up_settings', static function (Blueprint $table): void {
            $table->id();
            $table->boolean('free_beta');
            $table->timestamp('updated_at')->nullable();
            $table->unsignedBigInteger('updated_by')->nullable();
        });
        DB::table('sign_up_settings')->insert(['id' => 1, 'free_beta' => (bool) ($spec['sign_up_welcome']['free_beta'] ?? true)]);
        $person = (new User)->forceFill(['name' => $spec['person']['name'] ?? '', 'email' => $spec['person']['email'] ?? '']);
        $message = match (true) {
            isset($spec['sign_up_confirmation']) => (new SignUpConfirmation($spec['sign_up_confirmation']['name'], $spec['sign_up_confirmation']['token']))
                ->toMail(new Illuminate\Notifications\AnonymousNotifiable),
            isset($spec['sign_up_account_exists']) => (new SignUpAccountExists)->toMail($person),
            default => (new SignUpWelcome((new Organization)->forceFill(['name' => $spec['sign_up_welcome']['organization'], 'uuid' => $spec['sign_up_welcome']['uuid']])
                ->setRelation('billingAccount', null)))->toMail($person),
        };
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];
        continue;
    }
    if (isset($spec['certificate_expiring'])) {
        // An organization with no billing account renders the platform's mail, with links
        // on the platform's portal; `brand` then applies a brand as MailBrand does.
        $certificate = $spec['certificate_expiring'];
        $organization = (new Organization)->forceFill(['name' => $certificate['organization'], 'uuid' => $certificate['uuid']])->setRelation('billingAccount', null);
        $message = $branded((new CertificateExpiringNotification($organization, $certificate['connection'], $certificate['certificate'],
            Carbon\CarbonImmutable::parse($certificate['expires_at']), $certificate['adapter']))->toMail(new Illuminate\Notifications\AnonymousNotifiable), $spec);
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'from' => $message->from,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];

        continue;
    }
    if (isset($spec['security_changed']) || isset($spec['password_reset'])) {
        $person = new User(['name' => $spec['person']['name'], 'email' => $spec['person']['email']]);
        $message = isset($spec['security_changed'])
            ? (new SecurityChanged($spec['security_changed']['event'], $spec['security_changed']['details'] ?? []))->toMail($person)
            : (new PasswordResetNotification($spec['password_reset']['token']))->toMail($person);
        $markdown = $app->make(Markdown::class);
        $rendered[] = [
            'subject' => $message->subject,
            'html' => (string) $markdown->render($message->markdown, $message->data()),
            'text' => (string) $markdown->renderText($message->markdown, $message->data()),
        ];

        continue;
    }
    $message = (new MailMessage)->subject($spec['subject'] ?? 'Subject');
    if (isset($spec['greeting'])) {
        $message->greeting($spec['greeting']);
    }
    foreach ($spec['intro'] as $line) {
        $message->line($line);
    }
    if (isset($spec['action'])) {
        $message->action($spec['action']['text'], $spec['action']['url']);
    }
    foreach ($spec['outro'] as $line) {
        $message->line($line);
    }
    if (isset($spec['salutation'])) {
        $message->salutation($spec['salutation']);
    }
    $message = $branded($message, $spec);
    $markdown = $app->make(Markdown::class);
    $rendered[] = [
        'from' => $message->from,
        'html' => (string) $markdown->render($message->markdown, $message->data()),
        'text' => (string) $markdown->renderText($message->markdown, $message->data()),
    ];
}

echo json_encode($rendered, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
