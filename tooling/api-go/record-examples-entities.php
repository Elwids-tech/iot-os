<?php

declare(strict_types=1);

/*
 * The hierarchy's types (spec 041, T055), required by record-examples.php in its
 * scope: the cast, $browser, $expect, $acme, $harbour. Everything made here is taken
 * away at the end.
 */

use App\Domain\Shared\Models\Organization;
use Illuminate\Support\Facades\DB;

$app = $boot();
$typesPath = static fn (Organization $organization, string $more = ''): string => "/api/v1/organizations/{$organization->uuid}/entity-types{$more}";
// Every type there was, put back as it was at the end.
$typesBefore = DB::table('entity_types')->get();
// A type Harbour keeps, a type in use (Line, with an entity of Acme's) and a type
// another type's rules name (Cell, a member of Line).
$typesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        site bigint := (select id from public.entity_types where organization_id = acme and key = 'site');
        line bigint;
    begin
        insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
            carries_location, naming_template, naming_example, naming_description, preset_keys, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7a01', acme, 'line', 'Line', false, '["site"]', '["cell"]', true, false, false, 'L<number>', 'L12', 'Lines by number', '[]',
              admin, admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into line;
        insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
            carries_location, preset_keys, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7a02', acme, 'cell', 'Cell', false, '[]', '[]', false, false, false, '[]', admin, admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00'),
                 ('00000000-0000-4000-8000-0000000e7a09', harbour, 'dock', 'Dock', true, '[]', '[]', true, false, false, '[]', admin, admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00');
    end $$;
    SQL;
DB::unprepared($typesSetup);
$examples['types.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $typesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// Line is in use: an entity of it under the Packaging hall.
$typesLine = "insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at)
    select '00000000-0000-4000-8000-0000000e7b01', o.id, t.id, e.id, 'Line 12', 'L12', 1, 'PackagingHall/L12', '2026-01-09 08:00:00', '2026-01-09 08:00:00'
      from public.organizations o join public.entity_types t on t.uuid = '00000000-0000-4000-8000-0000000e7a01' join public.entities e on e.organization_id = o.id and e.name = 'Packaging hall'
     where o.slug = 'acme-manufacturing'";
DB::unprepared($typesLine);
$examples['types.line'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $typesLine, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$guest = $browser();
$guest->send('types.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('types.index.guest', 'GET', $typesPath($acme)), 401, 'types for a guest');
$nora = $browser();
$nora->signIn('types.login.nobody', $nobody->email);
$expect($nora->send('types.index.nobody', 'GET', $typesPath($acme)), 403, 'types of an organization she is not in');
$vik = $browser();
$vik->signIn('types.login.viewer', $viewer->email);
$expect($vik->send('types.index.viewer', 'GET', $typesPath($acme)), 200, 'the types he may see');
$expect($vik->send('types.store.viewer', 'POST', $typesPath($acme), ['key' => 'x', 'name' => 'X']), 403, 'a type without the permission');
$expect($vik->send('types.update.viewer', 'PATCH', $typesPath($acme, '/00000000-0000-4000-8000-0000000e7a02'), ['name' => 'X']), 403, 'a type changed without the permission');
$expect($vik->send('types.destroy.viewer', 'DELETE', $typesPath($acme, '/00000000-0000-4000-8000-0000000e7a09')), 404, "Harbour's type, before his permission");

$asha = $browser();
$asha->signIn('types.login.admin', $admin->email);
$types = static function (string $name, string $method, string $more, ?array $body, int $status, string $what) use ($asha, $expect, $typesPath, $acme): void {
    $expect($asha->send('types.'.$name, $method, $typesPath($acme, $more), $body), $status, $what);
};
$types('index', 'GET', '', null, 200, 'every type, the Site type included, by name');
$types('store.invalid', 'POST', '', [], 422, 'a type without anything');
$types('store.invalid.shape', 'POST', '', ['key' => str_repeat('k', 41), 'name' => str_repeat('n', 81), 'top_level' => 'maybe', 'parent_type_keys' => 'site',
    'member_type_keys' => [1, ['x']], 'accepts_devices' => 2, 'naming_template' => str_repeat('t', 121), 'naming_example' => 5, 'naming_description' => ['x']], 422, 'a type of the wrong shape');
$types('store.key-shape', 'POST', '', ['key' => 'Bad key', 'name' => 'Bad'], 422, 'a key that is not lowercase letters, digits and underscores');
$types('store.key-taken', 'POST', '', ['key' => 'line', 'name' => 'Another line'], 422, 'a key another type has');
$types('store.name-blank', 'POST', '', ['key' => 'blank', 'name' => '   '], 422, 'a name of spaces');
$types('store.name-taken', 'POST', '', ['key' => 'line2', 'name' => ' LINE '], 422, 'a name another type has, whatever its case');
$types('store.unknown', 'POST', '', ['key' => 'bay', 'name' => 'Bay', 'parent_type_keys' => ['site', 'nope', 'zz', 'nope']], 422, 'a parent type nobody has');
$types('store.unknown-member', 'POST', '', ['key' => 'bay', 'name' => 'Bay', 'member_type_keys' => ['dock']], 422, "a member type only Harbour has");
$types('store.template', 'POST', '', ['key' => 'bay', 'name' => 'Bay', 'naming_template' => 'Bay <number>', 'naming_example' => 'Bay 1'], 422, 'a naming template with a space');
$types('store.example', 'POST', '', ['key' => 'bay', 'name' => 'Bay', 'naming_template' => 'B<number>', 'naming_example' => 'X1'], 422, 'an example that does not follow the template');
$types('store', 'POST', '', ['key' => 'bay', 'name' => ' Bay ', 'top_level' => 0, 'parent_type_keys' => ['line', 'line', 'site'], 'member_type_keys' => [],
    'accepts_devices' => '1', 'carries_timezone' => false, 'naming_template' => ' B<number> ', 'naming_example' => 'B7', 'naming_description' => ' Bays by number '], 201, 'a type with its rules');
$examples['types.store']['generated'] = ['data.uuid'];
$types('store.self', 'POST', '', ['key' => 'zone', 'name' => 'Zone', 'top_level' => true, 'member_type_keys' => ['zone'], 'naming_template' => null, 'naming_example' => 'Z1'], 201,
    'a type that holds its own kind, its example dropped without a template');
$examples['types.store.self']['generated'] = ['data.uuid'];
$bay = (string) DB::table('entity_types')->where('organization_id', $acme->getKey())->where('key', 'bay')->value('uuid');
$zone = (string) DB::table('entity_types')->where('organization_id', $acme->getKey())->where('key', 'zone')->value('uuid');
$site = (string) DB::table('entity_types')->where('organization_id', $acme->getKey())->where('key', 'site')->value('uuid');
$types('update.elsewhere', 'PATCH', '/00000000-0000-4000-8000-0000000e7a09', ['name' => 'Mine'], 404, "Harbour's type");
$types('update.unknown', 'PATCH', '/00000000-0000-4000-8000-0000000e7a0f', ['name' => 'Gone'], 404, 'a type that is not there');
$types('update.not-a-uuid', 'PATCH', '/line', ['name' => 'Line'], 404, 'a key where the UUID goes');
$types('update.invalid', 'PATCH', '/'.$bay, ['name' => '', 'top_level' => 'x', 'naming_example' => str_repeat('e', 65)], 422, 'a change of the wrong shape');
$types('update.site', 'PATCH', '/'.$site, ['top_level' => '0', 'name' => 'Site'], 422, 'the Site type off the top level');
$types('update.site.named', 'PATCH', '/'.$site, ['name' => 'Plant', 'top_level' => '1', 'carries_location' => 1], 200, 'the Site type renamed, its fixed rules sent as they are');
$types('update.same', 'PATCH', '/00000000-0000-4000-8000-0000000e7a01', ['name' => 'Line', 'parent_type_keys' => ['site']], 200, 'a change that changes nothing');
$types('update.taken', 'PATCH', '/'.$bay, ['name' => 'cell'], 422, 'a name another type has');
$types('update', 'PATCH', '/'.$bay, ['name' => 'Floor', 'naming_template' => null, 'member_type_keys' => ['zone'], 'carries_location' => true], 200,
    'a type renamed, its template dropped with its example and description');
$types('update.template', 'PATCH', '/00000000-0000-4000-8000-0000000e7a02', ['naming_template' => 'C<letter><number>', 'naming_example' => 'C-1'], 422,
    'an example a changed template does not take');
$types('destroy.elsewhere', 'DELETE', '/00000000-0000-4000-8000-0000000e7a09', null, 404, "Harbour's type");
$types('destroy.site', 'DELETE', '/'.$site, null, 422, 'the Site type');
$types('destroy.used', 'DELETE', '/00000000-0000-4000-8000-0000000e7a01', null, 422, 'a type in use');
$types('destroy.named', 'DELETE', '/'.$zone, null, 422, 'a type named in the rules of others');
$types('update.unname', 'PATCH', '/'.$bay, ['member_type_keys' => []], 200, 'the rule that named it taken away');
$types('destroy.cell', 'DELETE', '/00000000-0000-4000-8000-0000000e7a02', null, 422, 'a type named in the rules of Line');
$types('destroy', 'DELETE', '/'.$zone, null, 204, 'a type nothing uses');
$types('destroy.again', 'DELETE', '/'.$zone, null, 404, 'a type already gone');

// The built-in presets: what each would do, then applied (twice, the second changing
// nothing) and one that is not there.
$expect($vik->send('types.presets.viewer', 'GET', "/api/v1/organizations/{$acme->uuid}/entity-presets"), 200, 'the presets he may see');
$expect($vik->send('types.preset.viewer', 'POST', "/api/v1/organizations/{$acme->uuid}/entity-presets/buildings/apply"), 403, 'a preset applied without the permission');
$presets = static function (string $name, string $method, string $more, int $status, string $what) use ($asha, $expect, $acme): void {
    $expect($asha->send('types.'.$name, $method, "/api/v1/organizations/{$acme->uuid}/entity-presets{$more}"), $status, $what);
};
$presets('presets', 'GET', '', 200, 'each preset and what applying it would do here');
$presets('preset.unknown', 'POST', '/farming/apply', 404, 'a preset that is not there');
$presets('preset.not-a-key', 'POST', '/Farming-1/apply', 404, 'a name no preset could have');
$presets('preset', 'POST', '/manufacturing/apply', 200, 'a preset applied: Area and Asset added, Line and Cell combined');
$presets('preset.again', 'POST', '/manufacturing/apply', 200, 'the same preset again, which changes nothing');
$presets('preset.buildings', 'POST', '/buildings/apply', 200, 'another preset: its Floor named for it, as a type is called Floor already');
$presets('presets.after', 'GET', '', 200, 'the presets once applied');

$typesEffects = <<<'SQL'
    select json_build_object(
        'types', (select json_agg(json_build_object('uuid', case when t.uuid::text like '00000000-0000-4000-8000-0000000e7%' or t.key = 'site' then t.uuid::text else 'made' end,
            'organization', t.organization_id, 'key', t.key, 'name', t.name, 'top_level', t.top_level, 'parents', t.parent_type_keys::text, 'members', t.member_type_keys::text,
            'devices', t.accepts_devices, 'timezone', t.carries_timezone, 'location', t.carries_location, 'template', t.naming_template, 'example', t.naming_example,
            'description', t.naming_description, 'presets', t.preset_keys::text, 'created_by', t.created_by, 'updated_by', t.updated_by,
            'touched', t.updated_at > '2026-01-10') order by t.organization_id, t.key)
            from public.entity_types t),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000e7%' or l.subject_uuid in (select uuid from public.entity_types where key = 'site') then l.subject_uuid::text else 'made' end,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb, 'changes', l.attribute_changes) order by l.id)
            from public.activity_log l where l.event like 'entity_type.%')
    )::text as effects
    SQL;
$examples['types.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $typesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($typesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['types.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => array_values(array_filter(array_keys($examples),
    static fn (string $name): bool => str_starts_with($name, 'types.') && ! in_array($name, ['types.setup', 'types.line', 'types.effects'], true))),
    'headers' => new stdClass], 'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::table('entities')->where('uuid', '00000000-0000-4000-8000-0000000e7b01')->delete();
DB::table('entity_types')->whereNotIn('id', $typesBefore->pluck('id'))->delete();
foreach ($typesBefore as $kept) {
    DB::table('entity_types')->where('id', $kept->id)->update((array) $kept);
}
DB::table('activity_log')->where('event', 'like', 'entity_type.%')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();

/* ---------------------------------------------------------- reading the tree */

// A branch under the Packaging hall: an Area that keeps its type's rules, one under it
// that breaks both (an Area may only sit under a Site; `Mix` is no `A<number>`) and
// sets a time zone, one under that inheriting it, and an archived Area.
$app = $boot();
$readsSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        hall bigint := (select id from public.entities where organization_id = acme and name = 'Packaging hall');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        area bigint; quay bigint;
        a1 bigint; mix bigint; deep bigint; old bigint;
    begin
        insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
            carries_location, naming_template, naming_example, preset_keys, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c00', acme, 'area', 'Area', false, '["site"]', '[]', true, true, true, 'A<number>', 'A1', '[]',
              admin, admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into area;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, description, timezone, address, latitude, longitude,
            custom_attributes, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c01', acme, area, hall, 'Area 1', 'A1', 1, 'PackagingHall.A1', null, null, '1 Dock Road', 43.651070, -79.347015,
              '{"floor":2,"wet":true,"zone":"north"}', admin, admin, '2026-01-09 08:00:00', '2026-01-09 09:00:00')
          returning id into a1;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, description, timezone, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c02', acme, area, a1, 'Mixing bay 50%_off', 'Mix', 2, 'PackagingHall.A1.Mix', 'Where the batches are mixed', 'Europe/Paris',
              admin, admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into mix;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, custom_attributes, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c03', acme, area, mix, 'deep corner', 'A4', 3, 'PackagingHall.A1.Mix.A4', '[]', '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into deep;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, archived_at, archived_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c04', acme, area, hall, 'Old area', 'A9', 1, 'PackagingHall.A9', '2026-01-09 10:00:00', admin, '2026-01-09 08:00:00', '2026-01-09 10:00:00')
          returning id into old;
        insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
            carries_location, preset_keys, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c10', harbour, 'quay', 'Quay', true, '[]', '[]', true, true, true, '[]', '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into quay;
        insert into public.entities (uuid, organization_id, entity_type_id, name, path_name, depth, path, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c11', harbour, quay, 'North quay', 'NorthQuay', 0, 'NorthQuay', '2026-01-09 08:00:00', '2026-01-09 08:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth)
          select id, id, 0 from public.entities where uuid = '00000000-0000-4000-8000-0000000e7c11';
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values
            (a1, a1, 0), (hall, a1, 1), (mix, mix, 0), (a1, mix, 1), (hall, mix, 2),
            (deep, deep, 0), (mix, deep, 1), (a1, deep, 2), (hall, deep, 3), (old, old, 0), (hall, old, 1);
    end $$;
    SQL;
DB::unprepared($readsSetup);
$examples['entities.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $readsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$hallUuid = (string) DB::table('entities')->where('name', 'Packaging hall')->value('uuid');
$harbourEntity = '00000000-0000-4000-8000-0000000e7c11';
$entitiesPath = static fn (string $more = ''): string => "/api/v1/organizations/{$acme->uuid}/entities{$more}";
// Nothing earlier sections counted carries into this one: search's limit counts a
// person, whom they may have counted too.
DB::table('cache')->delete();

$guest = $browser();
$guest->send('entities.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('entities.index.guest', 'GET', $entitiesPath()), 401, 'the tree for a guest');
$nora = $browser();
$nora->signIn('entities.login.nobody', $nobody->email);
$expect($nora->send('entities.index.nobody', 'GET', $entitiesPath()), 403, 'the tree of an organization she is not in');
$expect($nora->send('entities.show.nobody', 'GET', $entitiesPath('/00000000-0000-4000-8000-0000000e7c01')), 403, 'an entity of an organization she is not in');
$vik = $browser();
$vik->signIn('entities.login.viewer', $viewer->email);
$expect($vik->send('entities.index.viewer', 'GET', $entitiesPath()), 200, 'the top level he may see');
$expect($vik->send('entities.show.viewer', 'GET', $entitiesPath('/00000000-0000-4000-8000-0000000e7c02')), 200, 'an entity he may see');
$expect($vik->send('entities.show.viewer.harbour', 'GET', $entitiesPath('/'.$harbourEntity)), 404, "Harbour's entity, not found");

$asha = $browser();
$asha->signIn('entities.login.admin', $admin->email);
$entities = static function (string $name, string $more, int $status, string $what) use ($asha, $expect, $entitiesPath): void {
    $expect($asha->send('entities.'.$name, 'GET', $entitiesPath($more)), $status, $what);
};
$entities('index', '', 200, 'the top level by name');
$entities('index.children', '?parent='.$hallUuid, 200, "the hall's active children");
$entities('index.archived-only', '?parent='.$hallUuid.'&archived=only', 200, "the hall's archived children");
$entities('index.archived-with', '?parent='.$hallUuid.'&archived=with', 200, "all the hall's children");
$entities('index.archived-empty', '?archived=', 200, 'an empty archived filter, which keeps archived ones out');
$entities('index.deeper', '?parent=00000000-0000-4000-8000-0000000e7c01', 200, 'a level further down');
$entities('index.page-2', '?parent='.$hallUuid.'&page=2', 200, 'a page past the end');
$entities('index.invalid', '?parent=hall&archived=all&page=0', 422, 'filters of the wrong shape');
$entities('index.unknown-parent', '?parent=00000000-0000-4000-8000-0000000e7cff', 404, 'a parent that is not there');
$entities('index.harbour-parent', '?parent='.$harbourEntity, 404, "a parent of Harbour's");
$entities('search.missing', '/search', 422, 'a search without text');
$entities('search.short', '/search?q=a', 422, 'a search of one character');
$entities('search', '/search?q=AREA', 200, 'names holding the text, whatever its case, shallowest first');
$entities('search.path', '/search?q=hall.a1.', 200, 'paths holding the text');
$entities('search.wildcards', '/search?q=50%25_', 200, 'percent and underscore taken as they are');
$entities('search.nothing', '/search?q=zz', 200, 'a search that finds nothing');
$entities('show', '/00000000-0000-4000-8000-0000000e7c01', 200, 'an entity with its attributes and location');
$entities('show.outside', '/00000000-0000-4000-8000-0000000e7c02', 200, 'an entity outside its type\'s rules, with its own time zone');
$entities('show.inherited', '/00000000-0000-4000-8000-0000000e7c03', 200, 'an entity taking its time zone from above');
$entities('show.archived', '/00000000-0000-4000-8000-0000000e7c04', 200, 'an archived entity');
$entities('show.site', '/'.$hallUuid, 200, 'a site');
$entities('show.harbour', '/'.$harbourEntity, 404, "Harbour's entity");
$entities('show.unknown', '/00000000-0000-4000-8000-0000000e7cff', 404, 'an entity that is not there');
$entities('show.not-a-uuid', '/hall', 404, 'a path no entity could have');
$entities('suggestion.missing', '/path-name-suggestion', 422, 'a suggestion without a name');
$entities('suggestion', '/path-name-suggestion?name='.rawurlencode('Filler pump P-201'), 200, 'a path name from a name');
$entities('suggestion.accents', '/path-name-suggestion?name='.rawurlencode('Crème brûlée étage 2'), 200, 'accents folded away');
$entities('suggestion.nothing', '/path-name-suggestion?name='.rawurlencode('!!! ¿?'), 200, 'nothing usable left');
$entities('suggestion.long', '/path-name-suggestion?name='.str_repeat('ab+', 40), 200, 'a suggestion cut to 64 characters');

/* ---------------------------------------------------------- changing the tree */

// For the writes: a Bin type that sits only under an Area and has no time zone or
// location; Sensor 61 placed in Area 1 with its flow (a point named `flow` there), its level
// placed on its own; Area
// 3, in an application's scope and a member of Area 1, to archive; Bay A5, holding a
// parameter placement; and an archived Area under the archived Old area.
$writesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        hall bigint := (select id from public.entities where organization_id = acme and name = 'Packaging hall');
        area bigint := (select id from public.entity_types where uuid = '00000000-0000-4000-8000-0000000e7c00');
        a1 bigint := (select id from public.entities where uuid = '00000000-0000-4000-8000-0000000e7c01');
        old bigint := (select id from public.entities where uuid = '00000000-0000-4000-8000-0000000e7c04');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
        artifact bigint := (select c.device_profile_artifact_id from public.device_configurations c where c.uuid = pump.applied_configuration_uuid);
        sensor bigint := nextval('public.devices_id_seq');
        a3 bigint; bay bigint; older bigint;
    begin
        insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone,
            carries_location, preset_keys, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c20', acme, 'bin', 'Bin', false, '["area"]', '[]', true, false, false, '[]', '2026-01-09 08:00:00', '2026-01-09 08:00:00');
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', sensor, 'uuid', '00000000-0000-4000-8000-0000000e7c31', 'code', 'sensor-61',
            'name', 'Sensor 61', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1, 'site_id', hall, 'entity_id', a1,
            'applied_configuration_uuid', '00000000-0000-4000-8000-0000000e7c32', 'desired_configuration_uuid', '00000000-0000-4000-8000-0000000e7c32',
            'last_applied_configuration_uuid', '00000000-0000-4000-8000-0000000e7c32')) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            ('00000000-0000-4000-8000-0000000e7c32', sensor, artifact, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json',
                '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000e7c33","key":"flow","label":"Flow rate","unit":"L/min","data_type":"number"},{"uuid":"00000000-0000-4000-8000-0000000e7c36","key":"level","data_type":"number"}]}'::jsonb, 'mappings', '[]'::jsonb),
                '2026-01-09 08:00:00+00');
        insert into public.entity_placements (uuid, organization_id, device_id, entity_id, started_at) values
            ('00000000-0000-4000-8000-0000000e7c34', acme, sensor, a1, '2026-01-09 08:00:00');
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c05', acme, area, hall, 'Area 3', 'A3', 1, 'PackagingHall/A3', '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into a3;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c07', acme, area, hall, 'Bay A5', 'A5', 1, 'PackagingHall/A5', '2026-01-09 08:00:00', '2026-01-09 08:00:00')
          returning id into bay;
        insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, archived_at, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000e7c06', acme, area, old, 'Older area', 'A8', 2, 'PackagingHall/A9/A8', '2026-01-09 10:00:00', '2026-01-09 08:00:00', '2026-01-09 10:00:00')
          returning id into older;
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values
            (a3, a3, 0), (hall, a3, 1), (bay, bay, 0), (hall, bay, 1), (older, older, 0), (old, older, 1), (hall, older, 2);
        insert into public.parameter_placements (uuid, organization_id, device_id, parameter_uuid, parameter_key, entity_id, leaf_name, started_at) values
            ('00000000-0000-4000-8000-0000000e7c35', acme, sensor, '00000000-0000-4000-8000-0000000e7c36', 'level', bay, 'Level', '2026-01-09 09:00:00');
        insert into public.entity_memberships (organization_id, member_id, group_id, group_type_id, started_at, started_by) values
            (acme, a3, a1, area, '2026-01-09 08:00:00', admin);
        insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, entity_uuids, revision, grant_revision, created_at, updated_at) values
            ('00000000-0000-4000-8000-0000000e7c40', acme, 'Area reader', '["devices:read"]', '[]',
                '["00000000-0000-4000-8000-0000000e7c05","00000000-0000-4000-8000-0000000e7c01"]', 2, 2, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'),
            ('00000000-0000-4000-8000-0000000e7c41', acme, 'Hall reader', '["devices:read"]', '[]',
                json_build_array((select uuid::text from public.entities where id = hall)), 1, 1, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
    end $$;
    SQL;
DB::unprepared($writesSetup);
// Entities the writes make have ids past every one there is now.
$entitiesMax = (int) DB::table('entities')->max('id');
$examples['entities.writes.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $writesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$write = static function (string $name, string $method, string $more, ?array $body, int $status, string $what) use ($asha, $expect, $entitiesPath): void {
    $expect($asha->send('entities.'.$name, $method, $entitiesPath($more), $body), $status, $what);
};
$e = static fn (string $n): string => '/00000000-0000-4000-8000-0000000e7c'.$n;
$expect($vik->send('entities.store.viewer', 'POST', $entitiesPath(), ['type_key' => 'area', 'name' => 'X']), 403, 'an entity made without the permission');
$expect($vik->send('entities.update.viewer', 'PATCH', $entitiesPath($e('01')), ['name' => 'X']), 403, 'an entity changed without the permission');
$expect($vik->send('entities.archive.viewer.harbour', 'POST', $entitiesPath('/'.$harbourEntity.'/archive')), 404, "Harbour's entity archived, before his permission");
$expect($nora->send('entities.destroy.nobody', 'DELETE', $entitiesPath($e('03'))), 403, 'an entity of an organization she is not in, deleted');

$write('store.invalid', 'POST', '', [], 422, 'an entity without anything');
$write('store.invalid.shape', 'POST', '', ['type_key' => str_repeat('k', 41), 'parent_uuid' => 'hall', 'name' => str_repeat('n', 121), 'path_name' => ['A1'],
    'description' => str_repeat('d', 2001), 'timezone' => 'Mars/Base', 'address' => 5, 'latitude' => 91, 'attributes' => ['big' => str_repeat('x', 501), 'list' => [1], 'fine' => 1.5]], 422, 'an entity of the wrong shape');
$write('store.timezone-case', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'timezone' => 'europe/paris', 'longitude' => 'east'], 422, 'a time zone in the wrong case and a longitude alone');
$write('store.attribute-name', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'timezone' => 'Mars/Base', 'attributes' => ['Floor' => 1]], 422, 'an attribute name not in lowercase, before any rule');
$write('store.attribute-number', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'attributes' => ['7' => 'x']], 422, 'an attribute named by a number');
$write('store.attribute-list', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'attributes' => ['x']], 422, 'attributes as a list');
$write('store.too-many-attributes', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'attributes' => array_combine(array_map(static fn (int $i): string => 'a'.$i, range(1, 31)), range(1, 31))], 422, 'more than 30 attributes');
$write('store.type-unknown', 'POST', '', ['type_key' => 'nope', 'name' => 'X'], 422, 'a type the organization does not have');
$write('store.parent-unknown', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7cff'], 422, 'a parent that is not there');
$write('store.parent-archived', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c04'], 422, 'an archived parent');
$write('store.parent-harbour', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'parent_uuid' => $harbourEntity], 422, "a parent of Harbour's");
$write('store.top-level', 'POST', '', ['type_key' => 'area', 'name' => 'X'], 422, 'an Area at the top level');
$write('store.wrong-parent', 'POST', '', ['type_key' => 'bin', 'name' => 'X', 'parent_uuid' => $hallUuid], 422, 'a Bin under a Site');
$write('store.path-name-shape', 'POST', '', ['type_key' => 'area', 'name' => 'X', 'parent_uuid' => $hallUuid, 'path_name' => 'A 1'], 422, 'a path name with a space');
$write('store.path-name-none', 'POST', '', ['type_key' => 'bin', 'name' => '¿?', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c01'], 422, 'a name nothing can be made of');
$write('store.naming', 'POST', '', ['type_key' => 'area', 'name' => 'Area X', 'parent_uuid' => $hallUuid], 422, 'a path name made from the name, not following the template');
$write('store.sibling', 'POST', '', ['type_key' => 'area', 'name' => 'Another', 'parent_uuid' => $hallUuid, 'path_name' => 'A3'], 422, "a sibling's path name");
$write('store.point', 'POST', '', ['type_key' => 'bin', 'name' => 'FLOW', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c01'], 422, 'the name of a point placed at the parent');
$write('store.timezone', 'POST', '', ['type_key' => 'bin', 'name' => 'Bin 1', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c01', 'timezone' => 'UTC'], 422, 'a time zone for a type without one');
$write('store.location', 'POST', '', ['type_key' => 'bin', 'name' => 'Bin 1', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c01', 'latitude' => '1', 'longitude' => 2], 422, 'a location for a type without one');
$write('store.site-zone', 'POST', '', ['type_key' => 'site', 'name' => 'Yard B'], 422, 'a site without a time zone');
$write('store', 'POST', '', ['type_key' => 'area', 'name' => '  Area 2 ', 'parent_uuid' => $hallUuid, 'path_name' => ' A2 ', 'description' => '  The second  ',
    'timezone' => 'Asia/Colombo', 'address' => ' 2 Dock Road ', 'latitude' => '6.9271', 'longitude' => 79.861243, 'attributes' => ['floor' => 1, 'wet' => false, 'note' => null, 'size' => 2.5]], 201, 'an Area under the hall');
$write('store.site', 'POST', '', ['type_key' => 'site', 'name' => 'Yard B', 'timezone' => 'America/Toronto', 'parent_uuid' => null, 'path_name' => null, 'attributes' => null], 201, 'a site at the top level, its path name made from its name');
$write('store.bin', 'POST', '', ['type_key' => 'bin', 'name' => 'Bin 1', 'parent_uuid' => '00000000-0000-4000-8000-0000000e7c01', 'description' => ''], 201, 'a Bin under Area 1');
$write('store.reused', 'POST', '', ['type_key' => 'area', 'name' => 'Area 9', 'parent_uuid' => $hallUuid, 'path_name' => 'A9'], 201, 'a path name an archived entity had');

$write('update.harbour', 'PATCH', '/'.$harbourEntity, ['name' => 'Mine'], 404, "Harbour's entity");
$write('update.archived', 'PATCH', $e('04'), ['name' => 'X'], 422, 'an archived entity');
$write('update.invalid', 'PATCH', $e('01'), ['name' => '', 'type_key' => 5, 'latitude' => 'north'], 422, 'changes of the wrong shape');
$write('update.coordinate-alone', 'PATCH', $e('01'), ['latitude' => 10], 422, 'a latitude without a longitude');
$write('update.type-unknown', 'PATCH', $e('01'), ['type_key' => 'nope'], 422, 'a type the organization does not have');
$write('update.retype-parent', 'PATCH', $e('01'), ['type_key' => 'bin'], 422, 'a type that may not sit under its parent');
$write('update.retype-children', 'PATCH', $e('02'), ['type_key' => 'bin'], 422, 'a type its children may not sit under');
$write('update.retype-zone', 'PATCH', $e('03'), ['type_key' => 'site'], 422, 'a type that may not sit there');
$write('update.naming', 'PATCH', $e('01'), ['path_name' => 'a1'], 422, 'a path name that breaks the template');
$write('update.sibling', 'PATCH', $e('05'), ['path_name' => 'A5'], 422, "a sibling's path name");
$write('update.site-zone', 'PATCH', '/'.$hallUuid, ['timezone' => null], 422, 'a site without a time zone');
$write('update.same', 'PATCH', $e('01'), ['name' => 'Area 1', 'path_name' => 'A1', 'address' => '1 Dock Road', 'latitude' => 43.65107, 'longitude' => '-79.347015',
    'attributes' => ['floor' => 2, 'wet' => true, 'zone' => 'north']], 200, 'nothing that changes anything');
$write('update', 'PATCH', $e('01'), ['name' => 'Area one', 'description' => 'First', 'latitude' => null, 'longitude' => null, 'attributes' => ['zone' => 'north', 'floor' => 2, 'wet' => true]], 200,
    'a name, description, location cleared and attributes in another order');
$write('update.rename', 'PATCH', $e('01'), ['path_name' => 'A11'], 200, 'a path name, renaming the branch');
$write('update.retype', 'PATCH', $e('03'), ['type_key' => 'bin', 'name' => 'Corner bin', 'path_name' => null], 200, 'a type, with the path name made from the name');
$write('show.renamed', 'GET', $e('03'), null, 200, 'the branch renamed and retyped');

$write('archive.harbour', 'POST', '/'.$harbourEntity.'/archive', null, 404, "Harbour's entity");
$write('archive.children', 'POST', $e('01').'/archive', null, 422, 'an entity with active children');
$write('archive.devices', 'POST', $e('07').'/archive', null, 422, 'an entity with a point placed');
$write('archive', 'POST', $e('05').'/archive', null, 200, "an entity, leaving an application's scope and a group");
$write('archive.again', 'POST', $e('05').'/archive', null, 200, 'an archived entity, which changes nothing');
$write('restore.active', 'POST', $e('01').'/restore', null, 200, 'an active entity, which changes nothing');
$write('restore.parent', 'POST', $e('06').'/restore', null, 422, 'an entity whose parent is archived');
$write('restore.taken', 'POST', $e('04').'/restore', ['path_name' => ''], 422, 'an entity whose path name was taken');
$write('restore.invalid', 'POST', $e('04').'/restore', ['path_name' => 'A 10'], 422, 'a new path name with a space');
$write('restore.naming', 'POST', $e('04').'/restore', ['path_name' => 'Old'], 422, 'a new path name breaking the template');
$write('restore', 'POST', $e('04').'/restore', ['path_name' => 'A10'], 200, 'an entity back under a new path name');
$write('restore.same', 'POST', $e('05').'/restore', [], 200, 'an entity back under its own path name');

$write('move-impact.harbour', 'GET', '/'.$harbourEntity.'/move-impact', null, 404, "Harbour's entity");
$write('move-impact.invalid', 'GET', $e('01').'/move-impact?parent=hall', null, 422, 'a parent that is no UUID');
$write('move-impact.unknown', 'GET', $e('01').'/move-impact?parent=00000000-0000-4000-8000-0000000e7cff', null, 422, 'a parent that is not there');
$write('move-impact.top', 'GET', $e('01').'/move-impact', null, 200, 'Area 1 to the top level: its device changes site and time zone, an application loses it');
$write('move-impact.bay', 'GET', $e('01').'/move-impact?parent=00000000-0000-4000-8000-0000000e7c07', null, 200, 'Area 1 under Bay A5, inside the hall still');
$write('move-impact.empty', 'GET', $e('07').'/move-impact?parent='.$hallUuid, null, 200, 'an entity with no devices, to where it is');
$expect($vik->send('entities.move-impact.viewer', 'GET', $entitiesPath($e('01').'/move-impact')), 200, 'what a move would change, for a viewer');
$expect($vik->send('entities.move.viewer', 'POST', $entitiesPath($e('01').'/move'), ['parent_uuid' => null]), 403, 'a move without the permission');
$write('move.harbour', 'POST', '/'.$harbourEntity.'/move', ['parent_uuid' => null], 404, "Harbour's entity");
$write('move.invalid', 'POST', $e('01').'/move', [], 422, 'a move without a parent');
$write('move.unknown', 'POST', $e('01').'/move', ['parent_uuid' => '00000000-0000-4000-8000-0000000e7cff'], 422, 'a parent that is not there');
$write('move.archived', 'POST', $e('06').'/move', ['parent_uuid' => $hallUuid], 422, 'an archived entity');
$write('move.archived-parent', 'POST', $e('07').'/move', ['parent_uuid' => '00000000-0000-4000-8000-0000000e7c06'], 422, 'under an archived parent');
$write('move.same', 'POST', $e('07').'/move', ['parent_uuid' => $hallUuid], 200, 'where it is, which changes nothing');
$write('move.cycle', 'POST', $e('01').'/move', ['parent_uuid' => '00000000-0000-4000-8000-0000000e7c02'], 422, 'under its own branch');
$write('move.placement', 'POST', $e('02').'/move', ['parent_uuid' => null], 422, 'an Area to the top level');
$write('move.sibling', 'POST', $e('05').'/move', ['parent_uuid' => '00000000-0000-4000-8000-0000000e7c01'], 422, 'an Area under an Area');
$write('move', 'POST', $e('02').'/move', ['parent_uuid' => $hallUuid], 200, 'a branch under the hall, its paths and depths rewritten');
$write('show.moved', 'GET', $e('03'), null, 200, 'an entity of the moved branch');
$write('destroy.harbour', 'DELETE', '/'.$harbourEntity, null, 404, "Harbour's entity");
$write('destroy.held', 'DELETE', $e('01'), null, 422, 'an entity that held others');
$write('destroy.placed', 'DELETE', $e('07'), null, 422, 'an entity that held a point');
$write('destroy.member', 'DELETE', $e('05'), null, 422, 'an entity that was a member');
$write('destroy', 'DELETE', $e('03'), null, 204, 'an entity that never held anything');
$write('show.destroyed', 'GET', $e('03'), null, 404, 'the entity deleted');

// The sites API: the organization's active Site entities, the old shape. Depot is made,
// refused a taken name, changed (a whole-number coordinate among them), then a second
// site whose suggested path name is taken is made and deleted; the hall holds entities.
$organizationBefore = (array) DB::table('organizations')->where('id', $acme->id)->first(['timezone', 'updated_at']);
$hallBefore = (array) DB::table('entities')->where('uuid', $hallUuid)->first(['name', 'timezone', 'address', 'latitude', 'longitude', 'updated_by', 'updated_at']);
$sitesPath = static fn (string $more = ''): string => "/api/v1/organizations/{$acme->uuid}/sites{$more}";
$zonePath = "/api/v1/organizations/{$acme->uuid}/settings/timezone";
$site = static function (string $name, string $method, string $more, ?array $body, int $status, string $what) use ($asha, $expect, $sitesPath): void {
    $expect($asha->send('entities.sites.'.$name, $method, $sitesPath($more), $body), $status, $what);
};
$expect($vik->send('entities.sites.index.viewer', 'GET', $sitesPath()), 200, 'the sites, for a viewer');
$expect($nora->send('entities.sites.index.nobody', 'GET', $sitesPath()), 403, 'the sites of an organization she is not in');
$expect($vik->send('entities.sites.store.viewer', 'POST', $sitesPath(), ['name' => 'X', 'timezone' => 'UTC']), 403, 'a site made without the permission');
$site('store.empty', 'POST', '', [], 422, 'a site without a name or time zone');
$site('store.invalid', 'POST', '', ['name' => ' packaging HALL ', 'timezone' => 'Mars/Base', 'latitude' => 95], 422, 'a taken name, no time zone, a coordinate alone and out of range');
$site('store', 'POST', '', ['name' => '  Depot  ', 'timezone' => 'Europe/Paris', 'address' => 'Quay 1', 'latitude' => 6.9, 'longitude' => 79.85], 201, 'a site, its name trimmed');
$site('store.again', 'POST', '', ['name' => 'Depot!', 'timezone' => 'UTC'], 201, 'a site whose suggested path name is taken');
$site('update.missing', 'PATCH', '/00000000-0000-4000-8000-0000000e7cff', ['name' => 'X'], 404, 'a site that is not there');
$site('update.area', 'PATCH', '/00000000-0000-4000-8000-0000000e7c01', ['name' => 'X'], 404, 'an entity that is no site');
$expect($vik->send('entities.sites.update.viewer', 'PATCH', $sitesPath('/'.$hallUuid), ['name' => 'X']), 403, 'a site changed without the permission');
$site('update.taken', 'PATCH', '/'.$hallUuid, ['name' => 'Depot'], 422, "another site's name");
$site('update.alone', 'PATCH', '/'.$hallUuid, ['latitude' => 10], 422, 'a coordinate alone');
$site('update.same', 'PATCH', '/'.$hallUuid, ['name' => 'Packaging hall'], 200, 'its own name, which changes nothing');
$site('update', 'PATCH', '/'.$hallUuid, ['address' => 'Dock road 4', 'latitude' => 7, 'longitude' => 80, 'timezone' => 'Asia/Colombo'], 200, 'the hall moved and its zone changed');
$site('destroy.held', 'DELETE', '/'.$hallUuid, null, 422, 'a site holding entities');
$expect($vik->send('entities.sites.destroy.viewer', 'DELETE', $sitesPath('/'.$hallUuid)), 403, 'a site deleted without the permission');
$site('destroy.missing', 'DELETE', '/00000000-0000-4000-8000-0000000e7cff', null, 404, 'a site that is not there');
$againUuid = (string) DB::table('entities')->where('name', 'Depot!')->value('uuid');
$expect($asha->send('entities.sites.destroy', 'DELETE', $sitesPath('/'.$againUuid)), 204, 'a site with nothing under it');
$site('destroy.again', 'DELETE', '/'.$againUuid, null, 404, 'a deleted site');
$site('index', 'GET', '', null, 200, 'the sites left, with their devices counted');
$expect($vik->send('entities.sites.zone.viewer', 'PUT', $zonePath, ['timezone' => 'UTC']), 403, 'the zone changed without the permission');
$expect($asha->send('entities.sites.zone.missing', 'PUT', $zonePath, []), 422, 'no zone sent');
$expect($asha->send('entities.sites.zone.invalid', 'PUT', $zonePath, ['timezone' => 'Nowhere']), 422, 'no zone');
$expect($asha->send('entities.sites.zone', 'PUT', $zonePath, ['timezone' => 'Asia/Colombo']), 200, "the organization's zone");
$expect($asha->send('entities.sites.zone.same', 'PUT', $zonePath, ['timezone' => 'Asia/Colombo']), 200, 'the same zone again');
$expect($asha->send('entities.sites.zone.none', 'PUT', $zonePath, ['timezone' => null]), 200, 'no zone at all');

$entitiesEffects = <<<'SQL'
    select json_build_object(
        'entities', (select json_agg(json_build_object('uuid', case when e.name in ('Area 2', 'Yard B', 'Bin 1', 'Area 9', 'Depot', 'Depot!') then 'made' else e.uuid::text end,
            'name', e.name, 'path_name', e.path_name, 'path', e.path, 'depth', e.depth, 'parent', p.name, 'type', t.key, 'description', e.description, 'timezone', e.timezone,
            'address', e.address, 'latitude', e.latitude, 'longitude', e.longitude, 'attributes', e.custom_attributes::text, 'archived', e.archived_at is not null,
            'archived_by', e.archived_by, 'created_by', e.created_by, 'updated_by', e.updated_by, 'touched', e.updated_at > '2026-01-10') order by e.path, e.archived_at nulls first)
            from public.entities e join public.entity_types t on t.id = e.entity_type_id left join public.entities p on p.id = e.parent_id),
        'closure', (select json_agg(json_build_object('ancestor', a.path, 'descendant', d.path, 'depth', c.depth) order by a.path, d.path)
            from public.entity_closure c join public.entities a on a.id = c.ancestor_id join public.entities d on d.id = c.descendant_id),
        'changes', (select json_agg(json_build_object('entity', e.name, 'kind', c.kind, 'old_parent', op.name, 'new_parent', np.name, 'old_path_name', c.old_path_name,
            'new_path_name', c.new_path_name, 'old_type', ot.key, 'new_type', nt.key, 'user', c.user_id) order by c.id)
            from public.entity_changes c join public.entities e on e.id = c.entity_id left join public.entities op on op.id = c.old_parent_id left join public.entities np on np.id = c.new_parent_id
            left join public.entity_types ot on ot.id = c.old_type_id left join public.entity_types nt on nt.id = c.new_type_id),
        'memberships', (select json_agg(json_build_object('member', e.uuid, 'ended', m.ended_at is not null, 'reason', m.end_reason, 'by', m.ended_by) order by m.id)
            from public.entity_memberships m join public.entities e on e.id = m.member_id),
        'applications', (select json_agg(json_build_object('scope', a.entity_uuids::text, 'revision', a.revision, 'grant_revision', a.grant_revision) order by a.id)
            from public.integration_applications a where a.uuid = '00000000-0000-4000-8000-0000000e7c40'),
        'sensor', (select json_build_object('site', s.uuid, 'entity', e.uuid) from public.devices d left join public.entities s on s.id = d.site_id
            left join public.entities e on e.id = d.entity_id where d.code = 'sensor-61'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'subject', case when l.subject_type not like '%Organization' and l.subject_name in ('Area 2', 'Yard B', 'Bin 1', 'Area 9', 'Depot', 'Depot!') then 'made' else l.subject_uuid::text end,
            'causer', l.causer_id, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description, 'properties', l.properties::jsonb, 'changes', l.attribute_changes) order by l.id)
            from public.activity_log l where l.event like 'entity.%' or l.event like 'site.%' or l.event in ('application.grants_updated', 'organization.timezone.updated')),
        'zone', (select timezone from public.organizations where slug = 'acme-manufacturing')
    )::text as effects
    SQL;
// What a write made or when it answered differs from build to build.
foreach (['sites.store', 'sites.store.again'] as $made) {
    $examples['entities.'.$made]['generated'] = ['data.uuid'];
}
foreach (['store', 'store.site', 'store.bin', 'store.reused'] as $made) {
    $examples['entities.'.$made]['generated'] = ['data.uuid'];
    $examples['entities.'.$made]['moments'] = ['data.created_at', 'data.updated_at'];
}
foreach (['update', 'update.rename', 'update.retype', 'show.renamed', 'restore.active', 'restore', 'restore.same', 'move.same', 'move', 'show.moved'] as $touched) {
    $examples['entities.'.$touched]['moments'] = ['data.updated_at'];
}
foreach (['archive', 'archive.again'] as $archived) {
    $examples['entities.'.$archived]['moments'] = ['data.archived_at', 'data.updated_at'];
}
$examples['entities.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $entitiesEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($entitiesEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

$examples['entities.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => array_values(array_filter(array_keys($examples),
    static fn (string $name): bool => str_starts_with($name, 'entities.') && ! in_array($name, ['entities.setup', 'entities.writes.setup', 'entities.effects'], true))),
    'headers' => new stdClass], 'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::table('integration_applications')->whereIn('uuid', ['00000000-0000-4000-8000-0000000e7c40', '00000000-0000-4000-8000-0000000e7c41'])->delete();
DB::table('entity_memberships')->whereIn('member_id', DB::table('entities')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000e7c%'")->select('id'))->delete();
DB::table('parameter_placements')->where('uuid', '00000000-0000-4000-8000-0000000e7c35')->delete();
DB::table('entity_placements')->where('uuid', '00000000-0000-4000-8000-0000000e7c34')->delete();
DB::table('devices')->where('uuid', '00000000-0000-4000-8000-0000000e7c31')->update(['applied_configuration_uuid' => null, 'desired_configuration_uuid' => null, 'last_applied_configuration_uuid' => null]);
DB::table('device_configurations')->where('uuid', '00000000-0000-4000-8000-0000000e7c32')->delete();
DB::table('devices')->where('uuid', '00000000-0000-4000-8000-0000000e7c31')->delete();
DB::table('entities')->where(static fn ($query) => $query->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000e7c%'")->orWhere('id', '>', $entitiesMax))
    ->orderByDesc('depth')->get(['id'])->each(static fn (object $row) => DB::table('entities')->where('id', $row->id)->delete());
DB::table('entity_types')->whereIn('uuid', ['00000000-0000-4000-8000-0000000e7c00', '00000000-0000-4000-8000-0000000e7c10', '00000000-0000-4000-8000-0000000e7c20'])->delete();
DB::table('activity_log')->where(static fn ($query) => $query->where('event', 'like', 'entity.%')->orWhere('event', 'like', 'site.%')
    ->orWhereIn('event', ['application.grants_updated', 'organization.timezone.updated']))->delete();
DB::table('organizations')->where('id', $acme->id)->update($organizationBefore);
DB::table('entities')->where('uuid', $hallUuid)->update($hallBefore);
DB::table('cache')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();
