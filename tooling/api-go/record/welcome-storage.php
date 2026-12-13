<?php

declare(strict_types=1);

/*
 * The last routes outside the contract (spec 041, Part 13g-5): the welcome page at `/`,
 * and the local disk's signed URLs Laravel serves files at and takes uploads at
 * (`storage.local`, `storage.local.upload`). Run by record-examples.php, in its scope.
 *
 * The files are kept on the disk as `storage.file.*`; the URLs are signed, with the
 * application's key, at the recorded time, ten minutes ahead, as `temporaryUrl()` and
 * `temporaryUploadUrl()` sign them. A refused signature is 403 here, as anywhere but
 * production; production's 404 is `storage.production`.
 */

use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\URL;

$storageStart = Carbon\Carbon::parse('2026-03-11 09:00:00', 'UTC');
Carbon\Carbon::setTestNow($storageStart);
$storageOrder = [];
$storageGuest = $browser();
$storageGuest->address = '203.0.113.71';
$storageGuest->stamp = true;
$storageGuest->keep = ['Content-Disposition', 'Content-Length', 'Content-Security-Policy'];
$page = ['Accept' => 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8'];
$storageStep = static function (string $name, string $method, string $path, int $status, ?string $raw = null) use (&$storageOrder, $storageGuest, $expect, $page): void {
    $code = $raw === null
        ? $storageGuest->send($name, $method, $path, null, $page)
        : $storageGuest->sendForm($name, $method, $path, $raw, ['Content-Type' => 'text/plain', ...$page]);
    $expect($code, $status, $name);
    $storageOrder[] = $name;
};

/* The welcome page. */

$storageStep('welcome', 'GET', '/', 200);

/* The files, and the URLs that serve them. */

$storageFiles = [
    'recorded-storage/pixel.png' => base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='),
    'recorded-storage/notes/hello world.txt' => "Hello from the disk.\n",
    'recorded-storage/notes/résumé.csv' => "name,role\nQuinn,engineer\n",
];
foreach (array_keys($storageFiles) as $i => $path) {
    Storage::disk('local')->put($path, $storageFiles[$path]);
    $examples["storage.file.{$i}"] = ['request' => ['method' => 'FILE', 'path' => $path, 'body' => base64_encode($storageFiles[$path]), 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
}
$signed = static fn (string $path, array $more = []): string => URL::temporarySignedRoute('storage.local', $storageStart->copy()->addMinutes(10), ['path' => $path, ...$more], absolute: false);
$signedUpload = static fn (string $path): string => URL::temporarySignedRoute('storage.local.upload', $storageStart->copy()->addMinutes(10), ['path' => $path, 'upload' => true], absolute: false);

$storageStep('storage.image', 'GET', $signed('recorded-storage/pixel.png'), 200);
$storageStep('storage.text', 'GET', $signed('recorded-storage/notes/hello world.txt'), 200);
$storageStep('storage.unicode-name', 'GET', $signed('recorded-storage/notes/résumé.csv'), 200);
$storageStep('storage.missing', 'GET', $signed('recorded-storage/nothing.txt'), 404);
// A path that climbs out of the disk, written with backslashes, which Flysystem reads as
// slashes: `..` itself is cleaned out of a path before any route sees it.
$storageStep('storage.climbing', 'GET', $signed('recorded-storage\\..\\..\\..\\.env'), 404);
$storageStep('storage.unsigned', 'GET', '/storage/recorded-storage/pixel.png', 403);
$storageStep('storage.wrong-signature', 'GET', $signed('recorded-storage/pixel.png').'0', 403);
$storageStep('storage.other-path', 'GET', str_replace('pixel.png', 'notes/hello%20world.txt', $signed('recorded-storage/pixel.png')), 403);
$storageStep('storage.upload-url', 'GET', $signedUpload('recorded-storage/pixel.png'), 403);
Carbon\Carbon::setTestNow($storageStart->copy()->addMinutes(11));
$storageStep('storage.expired', 'GET', $signed('recorded-storage/pixel.png'), 403);
Carbon\Carbon::setTestNow($storageStart);

/* Uploads. */

$storageStep('storage.upload', 'PUT', $signedUpload('recorded-storage/uploads/new note.txt'), 204, "An uploaded note.\n");
$storageStep('storage.uploaded', 'GET', $signed('recorded-storage/uploads/new note.txt'), 200);
$storageStep('storage.upload.again', 'PUT', $signedUpload('recorded-storage/uploads/new note.txt'), 204, 'Written over.');
$storageStep('storage.uploaded.again', 'GET', $signed('recorded-storage/uploads/new note.txt'), 200);
$storageStep('storage.upload.unsigned', 'PUT', '/storage/recorded-storage/uploads/sneaky.txt?upload=1', 403, 'no');
$storageStep('storage.upload.download-url', 'PUT', $signed('recorded-storage/uploads/sneaky.txt'), 403, 'no');
$storageStep('storage.upload.climbing', 'PUT', $signedUpload('recorded-storage\\..\\..\\sneaky.txt'), 404, 'no');
$storageStep('storage.missing-after', 'GET', $signed('recorded-storage/uploads/sneaky.txt'), 404);

/* In production a refused signature is no file at all. */

putenv('APP_ENV=production');
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'production';
$storageStep('storage.production', 'GET', '/storage/recorded-storage/pixel.png', 404);
putenv('APP_ENV=local');
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'local';
Carbon\Carbon::setTestNow();

$examples['storage.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $storageOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
Storage::disk('local')->deleteDirectory('recorded-storage');
$app = $boot();
