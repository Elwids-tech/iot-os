<?php

declare(strict_types=1);

/*
 * The gateway health profile (spec 041, Part 12l-3g): made and published from the
 * embedded SDK's health metrics the first time it is asked for, the same one after.
 * A deleted draft that still holds the code makes way. Run by record-examples.php, in
 * its scope.
 *
 * The profile, its parameters and its version get UUIDs of their own, so the effects
 * compare the definition without them.
 */

use Illuminate\Support\Facades\DB;

$profileGatewaySetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_by, updated_by,
                created_at, updated_at, deleted_at) values
            (986001, '00000000-0000-4000-8000-0000000b9001', acme, 'gateway-health', 'Old gateway health', 'draft', 0, 3, asha, asha,
                '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-02 10:00:00+00');
        insert into public.profile_parameters (id, uuid, device_profile_id, key, label, kind, data_type, sort_order, created_at, updated_at) values
            (986031, '00000000-0000-4000-8000-0000000b9031', 986001, 'uptime', 'Uptime', 'counter', 'integer', 0, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
    end $$;
    SQL;

DB::unprepared($profileGatewaySetup);
$examples['profile-gateway.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileGatewaySetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$profileGatewayOrder = [];
$gatewayCall = static function (object $who, string $name, int $status) use (&$profileGatewayOrder, $expect, $acme): void {
    $expect($who->send("profile-gateway.{$name}", 'POST', '/api/v1/organizations/'.$acme->uuid.'/device-profiles/gateway-health', null), $status, "profile-gateway.{$name}");
    $profileGatewayOrder[] = "profile-gateway.{$name}";
};

$gatewayVik = $browser();
$gatewayVik->signIn('profile-gateway.login.viewer', $viewer->email);
$gatewayCall($gatewayVik, 'viewer', 403);

$gatewayAsha = $browser();
$gatewayAsha->signIn('profile-gateway.login', $admin->email);
$gatewayCall($gatewayAsha, 'store', 201);
$gatewayCall($gatewayAsha, 'store.again', 200);
foreach (['store', 'store.again'] as $which) {
    $examples['profile-gateway.'.$which]['generated'] = ['data.profile_uuid', 'data.artifact_uuid'];
}

$profileGatewayEffects = <<<'SQL'
    select json_build_object(
        'profiles', (select json_agg(json_build_object('old', p.id = 986001, 'code', p.code, 'name', p.name, 'category', p.category,
            'description', p.description, 'status', p.status, 'revision', p.revision, 'draft_revision', p.draft_revision,
            'hashed', length(p.definition_hash) = 64, 'published', p.published_at is not null, 'created_by', p.created_by, 'updated_by', p.updated_by,
            'deleted', p.deleted_at is not null) order by p.id)
            from public.device_profiles p where p.code = 'gateway-health'),
        'parameters', (select json_agg(json_build_object('key', pp.key, 'label', pp.label, 'description', pp.description, 'kind', pp.kind,
            'data_type', pp.data_type, 'unit', pp.unit, 'reports_state', pp.reports_state, 'accepts_command', pp.accepts_command,
            'validation_logic', pp.validation_logic, 'reporting_config', pp.reporting_config, 'counter_config', pp.counter_config,
            'sort_order', pp.sort_order) order by pp.sort_order)
            from public.profile_parameters pp join public.device_profiles p on p.id = pp.device_profile_id where p.code = 'gateway-health'),
        'artifacts', (select json_agg(json_build_object('revision', a.revision, 'status', a.status, 'compiled_by', a.compiled_by,
            'hash_matches', a.definition_hash = p.definition_hash,
            'definition', a.definition - 'parameters' - 'profile',
            'profile', (a.definition->'profile') - 'uuid',
            'parameters', (select json_agg(e - 'uuid' order by ord) from jsonb_array_elements(a.definition->'parameters') with ordinality as x(e, ord)))
            order by a.revision)
            from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where p.code = 'gateway-health'),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject_type', l.subject_type, 'subject_name', l.subject_name,
            'causer', l.causer_id, 'organization', l.organization_id, 'properties', l.properties::jsonb) order by l.id)
            from public.activity_log l where l.event like 'device_profile.%')
    )::text as effects
    SQL;
$examples['profile-gateway.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $profileGatewayEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($profileGatewayEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['profile-gateway.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $profileGatewayOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event like 'device_profile.%';
    delete from public.device_profile_artifacts where device_profile_id in (select id from public.device_profiles where code = 'gateway-health');
    delete from public.device_profiles where code = 'gateway-health';
    SQL);
