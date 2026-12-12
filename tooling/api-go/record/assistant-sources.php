<?php

declare(strict_types=1);

/*
 * The assistant's sources (spec 041, T077, Part 12k): uploading a file to a profile
 * conversation, and downloading it again. Run by record-examples.php, in its scope; it
 * leaves the tables and files as it found them.
 *
 * `assistant-sources.setup` is the SQL both builds start from;
 * `assistant-sources.order` lists the requests in the order they were made, and
 * `assistant-sources.effects` is what they changed. `assistant-sources.types` is what
 * PHP's finfo calls each of a set of contents, which decides whether an upload is
 * taken: the Go build's own reading of a file's type is checked against it.
 */

$sourcesEnv = static function (array $variables): void {
    foreach ($variables as $variable => $value) {
        if ($value === null) {
            putenv($variable);
            unset($_ENV[$variable], $_SERVER[$variable]);

            continue;
        }
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
};
$sourcesEnv(['IOT_ASSISTANT_ENABLED' => 'true', 'IOT_HELP_AI_ENABLED' => 'true', 'IOT_ASSISTANT_PROVIDER' => 'openai',
    'OPENAI_API_KEY' => 'sk-recorded-environment-openai-0001']);
$app = $boot();
$sourcesAutomation = DB::table('automation_settings')->where('organization_id', $acme->getKey())->first();

// c1 the administrator's profile conversation, c2 their Help, c3 an automation, c4 a
// second profile conversation, c5 the member's profile conversation. c2 holds a source
// of its own, which is never read.
$sourcesSetup = <<<'SQL'
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.assistant_conversations;
insert into public.automation_settings (organization_id, enabled, stopped, revision)
    select id, true, false, 1 from public.organizations where slug = 'acme-manufacturing'
    on conflict (organization_id) do update set enabled = true;
insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at)
select c.id::uuid, o.id, u.id, c.title, c.scope, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
from (values
    ('c5c0ffee-0000-4000-8000-0000000000c1', 'admin@example.test', 'Meter', 'profile'),
    ('c5c0ffee-0000-4000-8000-0000000000c2', 'admin@example.test', 'Help conversation', 'help'),
    ('c5c0ffee-0000-4000-8000-0000000000c3', 'admin@example.test', 'Pump watch', 'automation'),
    ('c5c0ffee-0000-4000-8000-0000000000c4', 'admin@example.test', 'Gauge', 'profile'),
    ('c5c0ffee-0000-4000-8000-0000000000c5', 'viewer@example.test', 'Vik''s profile', 'profile')
) as c (id, email, title, scope)
join public.users u on u.email = c.email
join public.organizations o on o.slug = 'acme-manufacturing';
insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, pages, created_at, updated_at) values
    ('c5c0ffee-0000-4000-8000-0000000000d2', 'c5c0ffee-0000-4000-8000-0000000000c2', 'notes.txt', 'text/plain', 'assistant/c5c0ffee-0000-4000-8000-0000000000c2/notes.txt', 12, repeat('f', 64), null, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
SQL;
DB::unprepared($sourcesSetup);
$examples['assistant-sources.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sourcesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

// A PDF of a number of pages that pdfinfo reads.
$sourcesPdf = static function (int $pages): string {
    $objects = ['<< /Type /Catalog /Pages 2 0 R >>'];
    $kids = implode(' ', array_map(static fn (int $page): string => (3 + $page).' 0 R', range(0, $pages - 1)));
    $objects[] = "<< /Type /Pages /Kids [{$kids}] /Count {$pages} >>";
    $objects[] = '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>';
    for ($page = 0; $page < $pages; $page++) {
        $objects[] = '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 3 0 R >> >> >>';
    }
    $pdf = "%PDF-1.4\n";
    $offsets = [];
    foreach ($objects as $index => $object) {
        $offsets[] = strlen($pdf);
        $pdf .= ($index + 1)." 0 obj\n{$object}\nendobj\n";
    }
    $xref = strlen($pdf);
    $pdf .= 'xref'."\n0 ".(count($objects) + 1)."\n0000000000 65535 f \n";
    foreach ($offsets as $offset) {
        $pdf .= sprintf("%010d 00000 n \n", $offset);
    }

    return $pdf.'trailer'."\n<< /Size ".(count($objects) + 1)." /Root 1 0 R >>\nstartxref\n{$xref}\n%%EOF\n";
};
$sourcesPng = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', true);
$sourcesJpeg = "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xd9";
$sourcesWebp = "RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00\x2f\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00";

// What finfo calls each content: the cases that decide whether an upload is taken.
$sourcesTypes = [];
foreach ([
    'hello world'."\n", "# Title\n\nSome *text*.\n", '{"a": 1, "b": [1,2]}'."\n", '[1, 2, 3]', '{"a": 1', "a,b,c\n1,2,3\n4,5,6\n", "name,value\n",
    "a,b\n1,2,3\n", "x;y\n1;2\n", "\"a, b\",c\n\"1\",2\n", "\xef\xbb\xbfhello\n", "caf\xc3\xa9\n", "caf\xe9\n", '', "line\r\nline2\r\n", "\x00\x01\x02binary",
    '<html><body>x</body></html>', "#!/bin/sh\necho hi\n", '<?xml version="1.0"?><a/>', "{\n  \"nested\": {\"x\": [true, null, 1.5]}\n}\n", "\xff\xd8\xff\xe0", 'GIF89a',
    "%PDF-1.4\n", "just some prose, with a comma\nand another line\n", '"str"', '1', 'true', '{}', '[]', "{\"a\":1}\n{\"a\":2}\n", "  {\"a\":1}  \n\n", '{"a":1} x',
    "\xff\xfeh\x00i\x00", '<!DOCTYPE html><p>x', '<p>hello</p>', '<svg xmlns="http://www.w3.org/2000/svg"/>', "#!/usr/bin/env python3\nprint(1)\n", "%!PS-Adobe-3.0\n",
    '{\rtf1 x}', "From: a@example.test\nSubject: x\n\nbody\n", "a,b\n1,2\n3,4\n5,6\n7,8\n9,10\n11,12\n13,14\n15,16\n17,18\n19,20,21\n", "a,b\n1,2", "a,b\r\n1,2\r\n", ",\n,\n",
    "temp,unit\n21.5,\"C\"\n", "# Heading\n- item\n- item, two\n", "diff --git a/x b/x\n", "BEGIN:VCARD\nEND:VCARD\n", "hello\x00world", "\x1b[31mred\n",
    "RIFF\x00\x00\x00\x00WEBPVP8 ", "\x89PNG\r\n\x1a\n\x00", "\xff\xd8\xff\xdb", '%PDF-', '  %PDF-1.4', '<?php echo 1;', 'import os'."\n",
    '{"a":[1,2,{"b":"c"}],"d":null,"e":-1.5e3}', '[1,2,]', 'hello %PDF-1.4', "\n\n%PDF-1.4", str_repeat(' ', 1100).'%PDF-1.4', "\xef\xbb\xbf%PDF-1.4", "\t%PDF-",
    "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR", "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dCgBI", "\xff\xd8\xff", "\xff\xd8", "RIFF\x10\x00\x00\x00WEBP", "RIFF\x10\x00\x00\x00WEBX",
    "na\xefve caf\xe9\n", "日本語のテキスト\n", "\xfe\xff\x00h\x00i", str_repeat('x', 5000)."\n", "a\x80b\n", '{"a":"é"}', "\"a\",\"b\"\n\"1\",\"2\"\n",
    "a,\"b\nc\",d\n1,2,3\n", '<html>', '<HTML>', '  <html>', '<head>', '<!-- c -->', '<?xml', '#!', '#! /bin/bash', '%!', "Received: x\n",
    'hello <html> x', "line\n<table>\n", 'text <a href="x">', 'x <script>', 'x <title>t', 'x <style>', 'x <body>', 'x <head>', 'x <!doctype html>', 'x <?xml version',
    'x <svg', '<svg', str_repeat('x', 5000).'<html>', 'x <br>', 'x <div>', 'x <h1>', 'x <html', 'x<html lang="en">', "x <head\n", 'x <!DOCTYPE note>', 'x <script src=a>',
    'x <TABLE >', 'x <tablex>', 'x <a  href=', 'x <A HREF=', $sourcesPng, $sourcesJpeg, $sourcesWebp, $sourcesPdf(1),
] as $content) {
    $sourcesTypes[] = [base64_encode($content), (new finfo(FILEINFO_MIME_TYPE))->buffer($content)];
}
$examples['assistant-sources.types'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => null, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $sourcesTypes]];

$sourcesOrder = [];
$sourcesPath = static fn (string $n, string $more = ''): string => '/api/v1/organizations/'.$acme->uuid.'/assistant/conversations/c5c0ffee-0000-4000-8000-0000000000c'.$n.'/sources'.$more;
$sourcesIds = [];
// An upload made just now has an id made while answering.
$sourcesUpload = static function ($browser, string $name, string $n, array $fields, array $files, int $status, string $what)
    use (&$sourcesOrder, &$sourcesIds, &$examples, $expect, $sourcesPath): void {
    $expect($browser->sendMultipart($name, 'POST', $sourcesPath($n), $fields, $files), $status, $what);
    $data = $examples[$name]['response']['body']->data ?? null;
    if (is_object($data) && isset($data->id)) {
        $examples[$name]['generated'] = ['data.id'];
        $sourcesIds[$name] = $data->id;
    }
    $sourcesOrder[] = $name;
};
$sourcesGet = static function ($browser, string $name, string $path, int $status, string $what) use (&$sourcesOrder, $expect): void {
    $expect($browser->send($name, 'GET', $path), $status, $what);
    $sourcesOrder[] = $name;
};

$sourcesAsha = $browser();
$sourcesAsha->signIn('assistant-sources.login.admin', $admin->email);
$sourcesOrder[] = 'assistant-sources.login.admin.csrf-cookie';
$sourcesOrder[] = 'assistant-sources.login.admin';
$sourcesAsha->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options'];

// What an upload must be.
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.empty', '1', [], [], 422, 'an upload without a file');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.text', '1', [['file', 'not a file']], [], 422, 'an upload whose file is text');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.help', '2', [], [['file', 'notes.txt', "notes\n"]], 422, 'a source for Help');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.automation', '3', [], [['file', 'notes.txt', "notes\n"]], 422, 'a source for an automation');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.exe', '1', [], [['file', 'setup.exe', "MZ\x90\x00"]], 422, 'a program');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.disguised', '1', [], [['file', 'sheet.png', "not an image\n"]], 422, 'text named as an image');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.html', '1', [], [['file', 'page.txt', "<html><body>x</body></html>\n"]], 422, 'a web page named as text');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.empty-file', '1', [], [['file', 'empty.txt', '']], 422, 'an empty file');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.broken-pdf', '1', [], [['file', 'broken.pdf', "%PDF-1.4\nnothing here\n"]], 422, 'a PDF pdfinfo cannot read');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.long-pdf', '1', [], [['file', 'manual.pdf', $sourcesPdf(101)]], 422, 'a PDF over 100 pages');

// Taken: each type, as finfo reads it.
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.pdf', '1', [], [['file', 'datasheet.pdf', $sourcesPdf(3)]], 201, 'a PDF');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.png', '1', [], [['file', '../../wiring/Diagram.PNG', $sourcesPng]], 201, 'a picture, named with folders');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.jpeg', '1', [], [['file', 'photo.jpeg', $sourcesJpeg]], 201, 'a JPEG');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.webp', '1', [], [['file', 'label.webp', $sourcesWebp]], 201, 'a WebP');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.markdown', '1', [], [['file', 'café notes.md', "# Notes\n\nRange 0 to 100.\n"]], 201, 'Markdown with a name in another alphabet');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.json', '1', [], [['file', 'registers.json', '{"registers": [{"address": 40001, "name": "temperature"}]}']], 201, 'JSON');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.csv', '4', [], [['file', 'points.csv', "name,unit\ntemperature,C\nhumidity,%\n"]], 201, 'CSV');
$sourcesUpload($sourcesAsha, 'assistant-sources.upload.long-name', '4', [], [['file', str_repeat('n', 300).'.txt', "notes\n"]], 201, 'a name over 255 characters');

// Downloads.
$sourcesGet($sourcesAsha, 'assistant-sources.download.pdf', $sourcesPath('1', '/'.$sourcesIds['assistant-sources.upload.pdf']), 200, 'the PDF again');
$sourcesGet($sourcesAsha, 'assistant-sources.download.png', $sourcesPath('1', '/'.$sourcesIds['assistant-sources.upload.png']), 200, 'the picture again');
$sourcesGet($sourcesAsha, 'assistant-sources.download.markdown', $sourcesPath('1', '/'.$sourcesIds['assistant-sources.upload.markdown']), 200, 'the Markdown again');
$sourcesGet($sourcesAsha, 'assistant-sources.download.json', $sourcesPath('1', '/'.$sourcesIds['assistant-sources.upload.json']), 200, 'the JSON again');
$sourcesGet($sourcesAsha, 'assistant-sources.download.csv', $sourcesPath('4', '/'.$sourcesIds['assistant-sources.upload.csv']), 200, 'the CSV again');
$sourcesGet($sourcesAsha, 'assistant-sources.download.elsewhere', $sourcesPath('4', '/'.$sourcesIds['assistant-sources.upload.pdf']), 404, 'a source of another conversation');
$sourcesGet($sourcesAsha, 'assistant-sources.download.missing', $sourcesPath('1', '/c5c0ffee-0000-4000-8000-0000000000d9'), 404, 'no source');
$sourcesGet($sourcesAsha, 'assistant-sources.download.help', $sourcesPath('2', '/c5c0ffee-0000-4000-8000-0000000000d2'), 422, 'a source of Help');

// The member's own profile conversation.
$sourcesVik = $browser();
$sourcesVik->signIn('assistant-sources.login.viewer', $viewer->email);
$sourcesOrder[] = 'assistant-sources.login.viewer.csrf-cookie';
$sourcesOrder[] = 'assistant-sources.login.viewer';
$sourcesVik->keep = ['Content-Disposition', 'Content-Length', 'X-Content-Type-Options'];
$sourcesUpload($sourcesVik, 'assistant-sources.viewer.upload', '5', [], [['file', 'notes.txt', "Vik's notes\n"]], 201, 'a member\'s source');
$sourcesUpload($sourcesVik, 'assistant-sources.viewer.upload.elsewhere', '1', [], [['file', 'notes.txt', "notes\n"]], 404, 'a source for someone else\'s conversation');
$sourcesGet($sourcesVik, 'assistant-sources.viewer.download.elsewhere', $sourcesPath('1', '/'.$sourcesIds['assistant-sources.upload.pdf']), 404, 'someone else\'s source');

// What the uploads kept: each source by its name, and its file.
$sourcesEffects = <<<'SQL'
select json_build_object(
    'sources', (select coalesce(json_agg(json_build_object('conversation', conversation_id, 'name', name, 'mime', mime, 'size', size, 'sha256', sha256, 'pages', pages,
        'path', regexp_replace(path, '/[0-9a-f-]{36}\.', '/<uuid>.')) order by conversation_id, name), '[]') from public.assistant_sources)
) as effects
SQL;
$examples['assistant-sources.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sourcesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($sourcesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['assistant-sources.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $sourcesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Leave the tables and files as they were found.
foreach (['c1', 'c2', 'c3', 'c4', 'c5'] as $n) {
    Storage::disk('local')->deleteDirectory('assistant/c5c0ffee-0000-4000-8000-0000000000'.$n);
}
DB::unprepared(<<<'SQL'
delete from public.assistant_sources;
delete from public.assistant_runs;
delete from public.assistant_conversations;
SQL);
if ($sourcesAutomation === null) {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->delete();
} else {
    DB::table('automation_settings')->where('organization_id', $acme->getKey())->update((array) $sourcesAutomation);
}
foreach ([$admin, $viewer] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
$sourcesEnv(['IOT_ASSISTANT_ENABLED' => null, 'IOT_HELP_AI_ENABLED' => null, 'IOT_ASSISTANT_PROVIDER' => null, 'OPENAI_API_KEY' => null]);
