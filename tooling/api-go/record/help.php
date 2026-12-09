<?php

declare(strict_types=1);

/*
 * The Help library (spec 041, T057): a section's page, the article list and search,
 * and each article, for an administrator and for a viewer who may not read every
 * article, with data sources switched off and on. Run by record-examples.php, in its
 * scope; it changes nothing.
 *
 * `help.order` lists the requests in the order they were made; a name under
 * `help.adapters.` was answered with data sources switched on.
 */

$app = $boot();
$helpOrder = [];
$helpPath = '/api/v1/organizations/'.$acme->uuid.'/help';
$helpContexts = array_keys(json_decode((string) file_get_contents(base_path('resources/help/contexts.json')), true, 512, JSON_THROW_ON_ERROR));
$helpSlugs = array_keys(app(App\Domain\Help\Services\HelpCatalog::class)->all());
$helpSend = static function ($browser, string $name, string $path) use (&$helpOrder): void {
    $browser->send($name, 'GET', $path);
    $helpOrder[] = $name;
};
$helpSignIn = static function ($browser, string $name, string $email) use (&$helpOrder): void {
    $browser->signIn($name, $email);
    $helpOrder[] = $name.'.csrf-cookie';
    $helpOrder[] = $name;
};
$helpJourney = static function (string $prefix, $browser) use ($helpSend, $helpPath, $helpContexts, $helpSlugs): void {
    foreach ($helpContexts as $context) {
        $helpSend($browser, $prefix.'page.'.$context, $helpPath.'/page?context='.urlencode($context));
    }
    $helpSend($browser, $prefix.'index', $helpPath.'/articles');
    foreach ($helpSlugs as $slug) {
        $helpSend($browser, $prefix.'show.'.$slug, $helpPath.'/articles/'.$slug);
    }
};

$helpAsha = $browser();
$helpSignIn($helpAsha, 'help.login.admin', $admin->email);
$helpJourney('help.admin.', $helpAsha);
// What a question finds, with and without the section the person is on.
foreach ([
    'search' => '?query='.urlencode('How do I register a device?'),
    'search.context' => '?query=alerts&context=alerts',
    'search.only-context' => '?context=devices',
    'search.none' => '?query=zzqx',
    'search.stop-words' => '?query='.urlencode('how do I do it'),
    'search.unicode' => '?query='.urlencode('Gerät · Wärme'),
    'search.blank' => '?query=%20%20&context=',
    'search.unknown-context' => '?context=nowhere',
    'search.invalid' => '?query[]=x&context='.str_repeat('c', 81),
    'search.long' => '?query='.str_repeat('q', 256),
] as $case => $query) {
    $helpSend($helpAsha, 'help.admin.'.$case, $helpPath.'/articles'.$query);
}
foreach ([
    'page.missing' => '/page',
    'page.blank' => '/page?context=',
    'page.long' => '/page?context='.str_repeat('c', 81),
    'page.list' => '/page?context[]=devices',
    'page.unknown' => '/page?context=nowhere',
    'show.missing' => '/articles/no-such-guide',
    'show.malformed' => '/articles/Not_A_Slug',
] as $case => $path) {
    $helpSend($helpAsha, 'help.admin.'.$case, $helpPath.$path);
}

$helpVik = $browser();
$helpSignIn($helpVik, 'help.login.viewer', $viewer->email);
$helpJourney('help.viewer.', $helpVik);
$helpSend($helpVik, 'help.viewer.search', $helpPath.'/articles?query=adapter');

// With data sources switched on, their guides are open to whoever manages devices.
$adaptersOn('true');
$helpOn = $browser();
$helpSignIn($helpOn, 'help.adapters.login.admin', $admin->email);
$helpJourney('help.adapters.admin.', $helpOn);
$helpSend($helpOn, 'help.adapters.admin.search', $helpPath.'/articles?query=adapter');
$adaptersOn('false');

$examples['help.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => $helpOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
