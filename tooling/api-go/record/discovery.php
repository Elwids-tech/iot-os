<?php

declare(strict_types=1);

/*
 * What a person reads of discovery (spec 041, T065): an organization's Sparkplug
 * connections, its gateways and the sources they reported, each a page a search and
 * filters narrow, one source, and a source's review. Run by record-examples.php, in
 * its scope, over the cast's gateways and sources.
 *
 * The fixtures are SQL a test runs again (`discovery.setup`): more sources on the line
 * gateway in each review state, a node-level source, a firmware choice on the yard
 * gateway, and a gateway of Harbour Shop's. `discovery.effects` is what the reviews
 * left. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$discoverySetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        line bigint := (select id from public.sparkplug_gateways where edge_node_id = 'line-1' and organization_id = acme);
        building bigint := (select id from public.sparkplug_gateways where edge_node_id = 'building-1' and organization_id = acme);
        profile text := (select uuid::text from public.device_profiles where organization_id = acme order by id limit 1);
    begin
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence,
                session_id, birth_revision, metrics, last_seen_at, created_at, updated_at) values
            (975001, '00000000-0000-4000-8000-0000000d5001', acme, line, 'src-spare-01', 'pending', 'online', 's-1', 3,
                '[{"name": "level", "datatype": "Double"}]', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (975002, '00000000-0000-4000-8000-0000000d5002', acme, line, 'src-rejected-02', 'rejected', 'offline', null, 1,
                '[]', null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (975003, '00000000-0000-4000-8000-0000000d5003', acme, line, 'src-approved-03', 'approved', 'unseen', null, 0,
                '[{"name": "flow"}]', null, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            -- The line gateway's own metrics, and the building publisher's, which is no device.
            (975004, '00000000-0000-4000-8000-0000000d5004', acme, line, '', 'pending', 'online', 's-node', 1,
                '[{"name": "Node Control/Rebirth", "datatype": "Boolean"}]', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (975005, '00000000-0000-4000-8000-0000000d5005', acme, building, '', 'pending', 'online', 's-pub', 1,
                '[]', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        update public.sparkplug_gateways set firmware_selection = json_build_object('format', 1, 'target', 'esp32',
                'node_profile_uuid', profile, 'device_profile_uuids', json_build_array(profile, '00000000-0000-4000-8000-0000000d5fff'))
            where edge_node_id = 'yard-1' and organization_id = acme;
        update public.sparkplug_gateways set firmware_selection = '{"format": 2, "target": "nxp"}'
            where edge_node_id = 'setup-1' and organization_id = acme;

        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, diagnostic, created_at, updated_at) values
            (975011, '00000000-0000-4000-8000-0000000d5011', harbour, 'Harbour broker', 'harbour', 'harbour-host', 'harbour-user', 'sealed', 'failed',
                'Provisioning failed.', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name, presence, created_at, updated_at) values
            (975021, '00000000-0000-4000-8000-0000000d5021', harbour, 975011, 'till-gw', 'Till gateway', 'unseen', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence,
                birth_revision, metrics, created_at, updated_at) values
            (975031, '00000000-0000-4000-8000-0000000d5031', harbour, 975021, 'src-harbour-01', 'pending', 'unseen', 0, '[]',
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end
    $$;
    SQL;
DB::unprepared($discoverySetup);
$examples['discovery.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $discoverySetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$discoveryOrder = [];
$discoveryStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$discoveryOrder, $expect): void {
    $expect($who->send("discovery.{$name}", $method, $path, $body), $status, "discovery.{$name}");
    $discoveryOrder[] = "discovery.{$name}";
};
$discoveryIn = static fn (object $organization, string $rest): string => '/api/v1/organizations/'.$organization->uuid.'/'.$rest;
$connections = $discoveryIn($acme, 'sparkplug-connections');
$gateways = $discoveryIn($acme, 'gateways');
$candidates = $discoveryIn($acme, 'discovery-candidates');
$candidate = static fn (string $uuid): string => $candidates.'/'.$uuid;
$sourceUuid = static fn (string $id): string => (string) DB::table('device_discovery_candidates')->where('source_device_id', $id)->value('uuid');

$discoveryGuest = $browser();
$discoveryGuest->send('discovery.guest.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$discoveryAsha = $browser();
$discoveryAsha->signIn('discovery.login', $admin->email);
$discoveryVik = $browser();
$discoveryVik->signIn('discovery.login.viewer', $viewer->email);
$discoveryNora = $browser();
$discoveryNora->signIn('discovery.login.nobody', $nobody->email);

/* ------------------------------------------------------------- the directories */

$discoveryStep($discoveryGuest, 'guest.connections', 'GET', $connections, null, 401);
$discoveryStep($discoveryNora, 'nobody.connections', 'GET', $discoveryIn($harbour, 'sparkplug-connections'), null, 403);
$discoveryStep($discoveryNora, 'nobody.connections.elsewhere', 'GET', $connections, null, 403);
$discoveryStep($discoveryAsha, 'connections', 'GET', $connections, null, 200);
$discoveryStep($discoveryVik, 'viewer.connections', 'GET', $connections, null, 200);
$discoveryStep($discoveryAsha, 'connections.search', 'GET', $connections.'?search=YARD', null, 200);
$discoveryStep($discoveryAsha, 'connections.search-group', 'GET', $connections.'?search=adapters-', null, 200);
$discoveryStep($discoveryAsha, 'connections.page', 'GET', $connections.'?per_page=2&page=2', null, 200);
$discoveryStep($discoveryAsha, 'connections.past', 'GET', $connections.'?per_page=2&page=9', null, 200);
$discoveryStep($discoveryAsha, 'connections.none', 'GET', $connections.'?search=nothing-like-it', null, 200);
$discoveryStep($discoveryAsha, 'connections.zero', 'GET', $connections.'?search=0', null, 200);
$discoveryStep($discoveryAsha, 'connections.invalid', 'GET', $connections.'?per_page=0&page=first&status=lost&gateway_uuid=line&unassigned=maybe&search[]=a', null, 422);
$discoveryStep($discoveryAsha, 'connections.too-many', 'GET', $connections.'?per_page=101&search='.str_repeat('s', 256), null, 422);
$discoveryStep($discoveryAsha, 'connections.harbour', 'GET', $discoveryIn($harbour, 'sparkplug-connections'), null, 200);

$discoveryStep($discoveryGuest, 'guest.gateways', 'GET', $gateways, null, 401);
$discoveryStep($discoveryAsha, 'gateways', 'GET', $gateways, null, 200);
$discoveryStep($discoveryVik, 'viewer.gateways', 'GET', $gateways, null, 200);
$discoveryStep($discoveryAsha, 'gateways.people', 'GET', $gateways.'?kind=gateway', null, 200);
$discoveryStep($discoveryAsha, 'gateways.adapters', 'GET', $gateways.'?kind=adapter&search=BUILDING', null, 200);
$discoveryStep($discoveryAsha, 'gateways.kind', 'GET', $gateways.'?kind=robot&per_page=0', null, 422);
$discoveryStep($discoveryAsha, 'gateways.invalid', 'GET', $gateways.'?kind=gateway&per_page=0', null, 422);
$discoveryStep($discoveryAsha, 'gateways.search', 'GET', $gateways.'?search=line-1', null, 200);
$discoveryStep($discoveryAsha, 'gateways.page', 'GET', $gateways.'?per_page=2&page=2', null, 200);
$discoveryStep($discoveryAsha, 'gateways.harbour', 'GET', $discoveryIn($harbour, 'gateways'), null, 200);

$discoveryStep($discoveryGuest, 'guest.candidates', 'GET', $candidates, null, 401);
$discoveryStep($discoveryAsha, 'candidates', 'GET', $candidates, null, 200);
$discoveryStep($discoveryVik, 'viewer.candidates', 'GET', $candidates, null, 200);
foreach ([
    'search' => 'search=PUMP', 'search-gateway' => 'search=yard', 'search-serial' => 'search=l03/', 'gateway' => 'gateway_uuid='.$plant->uuid,
    'gateway-unknown' => 'gateway_uuid=00000000-0000-4000-8000-0000000d5fff', 'available' => 'available=1', 'available-yes' => 'available=YES',
    'available-no' => 'available=no', 'pending' => 'status=pending', 'unassigned' => 'unassigned=1', 'unassigned-true' => 'unassigned=true',
    'unassigned-false' => 'unassigned=false', 'page' => 'per_page=3&page=2', 'mixed' => 'status=pending&unassigned=1&search=src',
] as $case => $query) {
    $discoveryStep($discoveryAsha, "candidates.{$case}", 'GET', $candidates.'?'.$query, null, 200);
}
$discoveryStep($discoveryAsha, 'candidates.invalid', 'GET', $candidates.'?status=lost&unassigned=yes&gateway_uuid=plant', null, 422);
$discoveryStep($discoveryAsha, 'candidates.harbour', 'GET', $discoveryIn($harbour, 'discovery-candidates'), null, 200);

/* ---------------------------------------------------------------- one source */

$discoveryStep($discoveryGuest, 'guest.candidate', 'GET', $candidate('00000000-0000-4000-8000-0000000d5001'), null, 401);
$discoveryStep($discoveryAsha, 'candidate', 'GET', $candidate('00000000-0000-4000-8000-0000000d5001'), null, 200);
$discoveryStep($discoveryAsha, 'candidate.held', 'GET', $candidate($sourceUuid('src-pump-01')), null, 200);
$discoveryStep($discoveryAsha, 'candidate.elsewhere', 'GET', $candidate($sourceUuid('src-till-01')), null, 200);
$discoveryStep($discoveryAsha, 'candidate.setup', 'GET', $candidate($sourceUuid('src-new-17')), null, 200);
$discoveryStep($discoveryAsha, 'candidate.adapter', 'GET', $candidate($sourceUuid('vav-a')), null, 200);
$discoveryStep($discoveryVik, 'viewer.candidate', 'GET', $candidate(strtoupper('00000000-0000-4000-8000-0000000d5003')), null, 200);
$discoveryStep($discoveryAsha, 'candidate.harbour', 'GET', $candidate('00000000-0000-4000-8000-0000000d5031'), null, 404);
$discoveryStep($discoveryNora, 'nobody.candidate.harbour', 'GET', $discoveryIn($harbour, 'discovery-candidates/00000000-0000-4000-8000-0000000d5031'), null, 403);
$discoveryStep($discoveryAsha, 'candidate.unknown', 'GET', $candidate('00000000-0000-4000-8000-0000000d5fff'), null, 404);
$discoveryStep($discoveryAsha, 'candidate.not-a-uuid', 'GET', $candidate('src-spare-01'), null, 404);

/* -------------------------------------------------------------------- review */

$review = $candidate('00000000-0000-4000-8000-0000000d5001');
$discoveryStep($discoveryGuest, 'guest.review', 'PATCH', $review, ['status' => 'approved', 'birth_revision' => 3], 401);
$discoveryStep($discoveryVik, 'viewer.review', 'PATCH', $review, ['status' => 'approved', 'birth_revision' => 3], 403);
$discoveryStep($discoveryVik, 'viewer.review.invalid', 'PATCH', $review, [], 403);
$discoveryStep($discoveryAsha, 'review.empty', 'PATCH', $review, [], 422);
$discoveryStep($discoveryAsha, 'review.invalid', 'PATCH', $review, ['status' => 'assigned', 'birth_revision' => -1], 422);
$discoveryStep($discoveryAsha, 'review.text', 'PATCH', $review, ['status' => ['approved'], 'birth_revision' => 'three'], 422);
$discoveryStep($discoveryAsha, 'review.changed', 'PATCH', $review, ['status' => 'approved', 'birth_revision' => 2], 409);
$discoveryStep($discoveryAsha, 'review.harbour', 'PATCH', $candidate('00000000-0000-4000-8000-0000000d5031'), ['status' => 'approved', 'birth_revision' => 0], 404);
$discoveryStep($discoveryAsha, 'review.held', 'PATCH', $candidate($sourceUuid('src-pump-01')), ['status' => 'approved', 'birth_revision' => 1], 422);
$discoveryStep($discoveryAsha, 'review.setup', 'PATCH', $candidate($sourceUuid('src-new-17')), ['status' => 'rejected', 'birth_revision' => 1], 422);
// The revision is compared strictly: the same number written as text has changed.
$discoveryStep($discoveryAsha, 'review.text-revision', 'PATCH', $candidate($sourceUuid('src-new-17')), ['status' => 'approved', 'birth_revision' => '1'], 409);
$discoveryStep($discoveryAsha, 'review.setup-approved', 'PATCH', $candidate($sourceUuid('src-new-17')), ['status' => 'approved', 'birth_revision' => 1], 200);
$discoveryStep($discoveryAsha, 'review.approve', 'PATCH', $review, ['status' => 'approved', 'birth_revision' => 3], 200);
$discoveryStep($discoveryAsha, 'review.again', 'PATCH', $review, ['status' => 'approved', 'birth_revision' => 3], 200);
$discoveryStep($discoveryAsha, 'review.reject', 'PATCH', $candidate('00000000-0000-4000-8000-0000000d5003'), ['status' => 'rejected', 'birth_revision' => 0], 200);
$discoveryStep($discoveryAsha, 'review.pending', 'PATCH', $candidate('00000000-0000-4000-8000-0000000d5002'), ['status' => 'pending', 'birth_revision' => 1], 200);

$discoveryEffects = <<<'SQL'
    select json_build_object(
        'sources', (select json_agg(json_build_object('source', c.source_device_id, 'status', c.status, 'touched', c.updated_at > '2026-02-02') order by c.id)
            from public.device_discovery_candidates c
            where c.id between 975000 and 975999 or c.source_device_id = 'src-new-17'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject', l.subject_uuid::text,
            'causer', l.causer_id, 'causer_type', l.causer_type, 'organization', l.organization_id, 'log', l.log_name, 'description', l.description,
            'properties', l.properties::jsonb) order by l.id)
            from public.activity_log l where l.event like 'discovery.%')
    )::text as effects
    SQL;
$examples['discovery.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $discoveryEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($discoveryEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['discovery.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $discoveryOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'discovery.%';
    update public.device_discovery_candidates set status = 'pending' where source_device_id = 'src-new-17';
    update public.sparkplug_gateways set firmware_selection = null where edge_node_id in ('yard-1', 'setup-1');
    delete from public.device_discovery_candidates where id between 975000 and 975999;
    delete from public.sparkplug_gateways where id between 975000 and 975999;
    delete from public.sparkplug_connections where id between 975000 and 975999;
    SQL);
