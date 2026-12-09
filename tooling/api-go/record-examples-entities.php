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

$examples['entities.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => array_values(array_filter(array_keys($examples),
    static fn (string $name): bool => str_starts_with($name, 'entities.') && ! in_array($name, ['entities.setup'], true))),
    'headers' => new stdClass], 'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::table('entities')->whereRaw("uuid::text like '00000000-0000-4000-8000-0000000e7c%'")->orderByDesc('depth')->get(['id'])
    ->each(static fn (object $row) => DB::table('entities')->where('id', $row->id)->delete());
DB::table('entity_types')->whereIn('uuid', ['00000000-0000-4000-8000-0000000e7c00', '00000000-0000-4000-8000-0000000e7c10'])->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();
