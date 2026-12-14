<?php

declare(strict_types=1);

/*
 * The public site's form asking for access (spec 041, Part 13g-4): mailed to the
 * platform's people, answered as sent to a bot that filled the hidden field, five an
 * hour from one address. Run by record-examples.php, in its scope.
 *
 * Three settings, one browser of its own each, replayed by a Go test with the same:
 * - `access.closed.*`: no address to mail them to, so the form is not there;
 * - `access.json.*`: an address and no page to go back to, so every answer is JSON,
 *   the limit included;
 * - `access.site.*`: a page to go back to, which a browser posting the form is sent
 *   to with `sent=1` or `error=1`, and a script asking for JSON is not;
 *   `access.site.plain` one with no query, from a fourth browser.
 * The mails each setting queued are kept as `access.mails.*`, then taken off the queue.
 */

use App\Domain\SignUp\Notifications\AccessRequested;
use Illuminate\Support\Facades\DB;

$accessEnv = static function (array $values) use ($boot) {
    foreach ($values as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }

    return $boot();
};
$accessPath = '/api/site/access-requests';
$accessSite = 'https://site.example.test';
$accessPage = ['Accept' => 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8', 'Origin' => $accessSite];
$accessScript = ['Origin' => $accessSite];
$accessAsked = [
    'name' => '  Quinn Quay ', 'email' => 'quinn@example.test', 'company' => 'Quay Labs', 'phone' => '+1 555 0100',
    'message' => "We have forty meters.\nCan we try it?", 'website' => '',
];
// The mails queued since the last look, as the PHP application would send them; then
// taken off the queue.
$accessMails = static function (string $name) use (&$examples): void {
    $mails = [];
    foreach (DB::table('jobs')->where('queue', 'alerts')->where('payload', 'like', '%AccessRequested%')->orderBy('id')->get() as $job) {
        $command = unserialize(json_decode($job->payload, true, 512, JSON_THROW_ON_ERROR)['data']['command']);
        $notification = $command->notification;
        if (! $notification instanceof AccessRequested) {
            continue;
        }
        foreach ($command->notifiables as $notifiable) {
            $message = $notification->toMail($notifiable);
            $mails[] = ['to' => $notifiable->routes['mail'], 'subject' => $message->subject,
                'reply_to' => $message->replyTo, 'lines' => $message->introLines];
        }
        DB::table('jobs')->where('id', $job->id)->delete();
    }
    $examples[$name] = ['request' => ['method' => 'MAILS', 'path' => '', 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $mails]];
};

/* Nowhere to mail them: the form is not there, once it is valid. */

$app = $accessEnv(['ACCESS_REQUEST_EMAIL' => '', 'ACCESS_REQUEST_RETURN_URL' => '']);
$asker = $browser();
$asker->address = '203.0.113.61';
$expect($asker->send('access.closed.invalid', 'POST', $accessPath, ['name' => ''], $accessScript), 422, 'an invalid access request, closed');
$expect($asker->send('access.closed', 'POST', $accessPath, $accessAsked, $accessScript), 404, 'an access request, closed');

/* An address and no page: every answer is JSON. */

$app = $accessEnv(['ACCESS_REQUEST_EMAIL' => 'access@example.test', 'ACCESS_REQUEST_RETURN_URL' => '']);
Carbon\Carbon::setTestNow('2026-03-10 10:00:00');
$asker = $browser();
$asker->address = '203.0.113.62';
$asker->stamp = true;
$expect($asker->send('access.json.invalid', 'POST', $accessPath, [
    'name' => str_repeat('n', 121), 'email' => 'not an address', 'company' => ['Quay'], 'phone' => str_repeat('5', 41),
    'message' => str_repeat('m', 2001), 'website' => str_repeat('w', 501),
], $accessScript), 422, 'an invalid access request');
$expect($asker->send('access.json.missing', 'POST', $accessPath, ['name' => '   ', 'email' => ['quinn@example.test']], $accessScript), 422, 'an access request without a name');
$expect($asker->send('access.json', 'POST', $accessPath, $accessAsked, $accessScript), 202, 'an access request');
$expect($asker->send('access.json.bot', 'POST', $accessPath, [...$accessAsked, 'website' => 'https://spam.example.test'], $accessScript), 202, "a bot's access request");
$expect($asker->sendForm('access.json.page', 'POST', $accessPath, http_build_query(['name' => 'Pat Page', 'email' => 'pat@example.test']), $accessPage), 202, 'the form, with no page to go back to');
$expect($asker->send('access.json.too-many', 'POST', $accessPath, $accessAsked, $accessScript), 429, 'a sixth access request in the hour');
Carbon\Carbon::setTestNow();
$accessMails('access.mails.json');

/* A page to go back to. */

$app = $accessEnv(['ACCESS_REQUEST_EMAIL' => 'access@example.test', 'ACCESS_REQUEST_RETURN_URL' => $accessSite.'/access?from=form']);
$asker = $browser();
$asker->address = '203.0.113.63';
$expect($asker->sendForm('access.site', 'POST', $accessPath, http_build_query([...$accessAsked, 'company' => '', 'phone' => ' ']), $accessPage), 303, 'the form, posted');
$expect($asker->sendForm('access.site.invalid', 'POST', $accessPath, http_build_query(['name' => 'Pat Page', 'email' => 'not an address']), $accessPage), 303, 'the form, posted wrong');
$expect($asker->sendForm('access.site.bot', 'POST', $accessPath, http_build_query([...$accessAsked, 'website' => 'spam']), $accessPage), 303, "a bot's form");
$expect($asker->send('access.site.script', 'POST', $accessPath, ['name' => 'Sam Script', 'email' => 'sam@example.test'], $accessScript), 202, 'a script asking for JSON');
$expect($asker->send('access.site.script.invalid', 'POST', $accessPath, ['name' => 'Sam Script'], $accessScript), 422, 'a script asking for JSON, wrong');
// A page with no query of its own, from another address: this one has had its five.
$app = $accessEnv(['ACCESS_REQUEST_RETURN_URL' => $accessSite.'/access']);
$asker = $browser();
$asker->address = '203.0.113.64';
$expect($asker->sendForm('access.site.plain', 'POST', $accessPath, http_build_query(['name' => 'Pat Page', 'email' => 'pat@example.test']), $accessPage), 303, 'the form, back to a page with no query');
$accessMails('access.mails.site');

// Put back what was there.
$app = $accessEnv(['ACCESS_REQUEST_EMAIL' => '', 'ACCESS_REQUEST_RETURN_URL' => '']);
