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
 * Every field of a message but `intro` and `outro` may be left out. No database is
 * needed: nothing here reads one.
 */

use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Mail\Markdown;
use Illuminate\Notifications\Messages\MailMessage;

$input = json_decode((string) stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

$api = dirname(__DIR__, 2).'/apps/api';
require $api.'/vendor/autoload.php';
foreach ([
    'APP_ENV' => 'local', 'APP_DEBUG' => 'false', 'APP_NAME' => $input['app']['name'], 'APP_URL' => $input['app']['url'],
    'APP_KEY' => 'base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=',
    'DB_CONNECTION' => 'sqlite', 'DB_DATABASE' => ':memory:', 'CACHE_STORE' => 'array', 'MAIL_MAILER' => 'array',
] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = require $api.'/bootstrap/app.php';
$app->make(ConsoleKernel::class)->bootstrap();

$rendered = [];
foreach ($input['messages'] as $spec) {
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
