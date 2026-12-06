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
 * Every field of a message but `intro` and `outro` may be left out. A message may
 * instead name one of the application's notifications, rendered for a person:
 *
 *   {"security_changed": {"event": "person.recovery_code_used", "details": {"remaining": 2}},
 *    "person": {"name": "...", "email": "..."}}
 *   {"password_reset": {"token": "..."}, "person": {"name": "...", "email": "..."}}
 *
 * `app.portal` is FRONTEND_URL. No database is needed: nothing here reads one.
 */

use App\Domain\Authentication\Notifications\PasswordResetNotification;
use App\Domain\Authentication\Notifications\SecurityChanged;
use App\Domain\Shared\Models\User;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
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

$rendered = [];
foreach ($input['messages'] as $spec) {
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
    $markdown = $app->make(Markdown::class);
    $rendered[] = [
        'html' => (string) $markdown->render($message->markdown, $message->data()),
        'text' => (string) $markdown->renderText($message->markdown, $message->data()),
    ];
}

echo json_encode($rendered, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
