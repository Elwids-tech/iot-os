<?php

declare(strict_types=1);

/*
 * Device onboarding (spec 041, Part 13g): setups of each kind and the refusals on the
 * way, a direct connection's broker access (refused, then given), its kit and the kit's
 * zip. Run by record-examples.php, in its scope.
 *
 * Broker-admin is the faked runtime. What it is sent holds credentials made while
 * answering, matched by their shape. A kit holds a gateway's password, so the kits
 * downloaded are a fixture's, whose password is sealed in the setup. Each request is a
 * minute after the one before, so the setups' throttles never answer 429. Everything is
 * taken away again at the end, the people's throttle counts included.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$onboardingStart = Carbon\Carbon::parse('2026-03-14 09:00:00', 'UTC');
$onboardingClock = 0;
$onboardingTick = static function () use ($onboardingStart, &$onboardingClock): void {
    $onboardingClock += 61;
    Carbon\Carbon::setTestNow($onboardingStart->copy()->addSeconds($onboardingClock));
};
$onboardingEnvironment = [
    'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789',
    'DEVICE_MQTT_PUBLIC_URL' => 'ssl://mqtt.example.test:8883', 'DEVICE_MQTT_CA_FILE' => dirname(__DIR__, 3).'/contracts/firmware/fixtures/settings/test-ca.crt',
];
foreach ($onboardingEnvironment as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = $boot();

$onboardingSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        line public.sparkplug_gateways := (select g from public.sparkplug_gateways g where g.edge_node_id = 'line-1' and g.organization_id = acme);
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = acme);
    begin
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, draft_revision, created_at, updated_at) values
            (993301, '00000000-0000-4000-8000-0000000f3301', acme, 'onb-meter', 'Onboarding meter', 'published', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (993302, '00000000-0000-4000-8000-0000000f3302', acme, 'onb-old', 'Old meter', 'archived', 1, 2, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (993311, '00000000-0000-4000-8000-0000000f3311', 993301, 1, repeat('6', 64), '{"profile": {"code": "onb-meter", "name": "Onboarding meter", "revision": 1}, "parameters": [
                {"key": "flow", "label": "Flow", "kind": "measurement", "data_type": "number", "unit": "m³/h", "reports_state": true, "accepts_command": false},
                {"key": "valve", "label": "Valve", "kind": "state", "data_type": "boolean", "unit": null, "reports_state": true, "accepts_command": true}]}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (993321, '00000000-0000-4000-8000-0000000f3321', 993302, 1, repeat('7', 64), '{"profile": {"code": "onb-old", "name": "Old meter", "revision": 1}, "parameters": []}',
                'active', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at) values
            (993351, '00000000-0000-4000-8000-0000000f3351', acme, 'Onboarding broker', 'onb-group', 'onb-host', 'onb-host-user', ':connectionPassword', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (993352, '00000000-0000-4000-8000-0000000f3352', acme, 'Unready broker', 'onb-failed', 'onb-failed-host', 'onb-failed-user', ':connectionPassword', 'failed', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (993353, '00000000-0000-4000-8000-0000000f3353', harbour, 'Harbour onboarding broker', 'harbour-onb', 'harbour-onb-host', 'harbour-onb-user', ':connectionPassword', 'ready', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');

        insert into public.sparkplug_gateways select made.*
            from (values
                (993361, '00000000-0000-4000-8000-0000000f3361', acme, 993351, 'onb-gw-1', 'Onboarding gateway', 'onb-gw-1-user', ':gatewayPassword'),
                (993362, '00000000-0000-4000-8000-0000000f3362', acme, 993352, 'onb-gw-2', 'Unready gateway', 'onb-gw-2-user', ':gatewayPassword'),
                (993363, '00000000-0000-4000-8000-0000000f3363', acme, 993351, 'onb-gw-3', 'Adapter gateway', 'onb-gw-3-user', ':gatewayPassword'),
                (993364, '00000000-0000-4000-8000-0000000f3364', acme, 993351, 'onb-direct-1', 'Bench node', 'onb-direct-1-user', ':directPassword'),
                (993365, '00000000-0000-4000-8000-0000000f3365', acme, 993351, 'onb-direct-2', 'Archived node', 'onb-direct-2-user', ':directPassword'),
                (993369, '00000000-0000-4000-8000-0000000f3369', harbour, 993353, 'harbour-onb-gw', 'Harbour gateway', 'harbour-onb-user', ':gatewayPassword')
            ) as g (id, uuid, organization, connection, edge, name, username, password)
            cross join lateral jsonb_populate_record(line, jsonb_build_object('id', g.id, 'uuid', g.uuid, 'organization_id', g.organization,
                'sparkplug_connection_id', g.connection, 'edge_node_id', g.edge, 'name', g.name, 'username', g.username, 'password', g.password,
                'firmware_selection', null, 'presence', 'unseen', 'last_seen_at', null, 'runtime_seen_at', null,
                'created_at', '2026-03-01 10:00:00+00', 'updated_at', '2026-03-01 10:00:00+00')) made;
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at, sparkplug_gateway_id)
            values (993391, '00000000-0000-4000-8000-0000000f3391', acme, 993311, 'Onboarding decoder', 'export default () => ({})', '[]', '{"type": "platform"}', asha,
                '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00', 993363);
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, last_seen_at, created_at, updated_at) values
            (993381, '00000000-0000-4000-8000-0000000f3381', acme, 993361, 'sensor-7', 'pending', 'online', 2,
                '[{"name": "flow", "datatype": "Float"}]', '2026-03-13 08:00:00+00', '2026-03-13 08:00:00+00', '2026-03-13 08:00:00+00'),
            (993382, '00000000-0000-4000-8000-0000000f3382', acme, 993361, 'sensor-8', 'pending', 'online', 1, '[]', '2026-03-13 08:00:00+00', '2026-03-13 08:00:00+00', '2026-03-13 08:00:00+00');

        insert into public.devices select made.*
            from (values
                (993371, '00000000-0000-4000-8000-0000000f3371', acme, 'onb-bench-1', 'Bench meter', 'active', null::uuid),
                (993372, '00000000-0000-4000-8000-0000000f3372', acme, 'onb-holder-2', 'Source holder', 'registered', '00000000-0000-4000-8000-0000000f3382'::uuid),
                (993373, '00000000-0000-4000-8000-0000000f3373', acme, 'onb-archived-3', 'Archived meter', 'archived', null::uuid),
                (993377, '00000000-0000-4000-8000-0000000f3377', harbour, 'onb-harbour-7', 'Harbour meter', 'active', null::uuid)
            ) as d (id, uuid, organization, code, name, lifecycle, reserved)
            cross join lateral jsonb_populate_record(pump, jsonb_build_object('id', d.id, 'uuid', d.uuid, 'organization_id', d.organization,
                'code', d.code, 'name', d.name, 'lifecycle', d.lifecycle, 'device_discovery_candidate_id', null, 'reserved_source_uuid', d.reserved, 'limit_place_at', null,
                'applied_configuration_uuid', null, 'desired_configuration_uuid', null, 'last_applied_configuration_uuid', null)) made;
        insert into public.device_onboardings (id, uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id, mode, request_hash, provisioned_at, created_at, updated_at) values
            (993401, '00000000-0000-4000-8000-0000000f3401', acme, 993371, 993364, 993311, 'direct', repeat('b', 64), '2026-03-02 12:00:00', '2026-03-02 12:00:00', '2026-03-02 12:00:00'),
            (993403, '00000000-0000-4000-8000-0000000f3403', acme, 993373, 993365, 993311, 'direct', repeat('d', 64), null, '2026-03-02 12:00:00', '2026-03-02 12:00:00');
    end
    $$;
    SQL, [
    ':connectionPassword' => $sealed('recorded-connection-password'),
    ':gatewayPassword' => $sealed('recorded-gateway-password-0123'),
    ':directPassword' => $sealed('recorded-direct-password-0123'),
]);
DB::unprepared($onboardingSetup);
$examples['onboarding.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $onboardingSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$onboardingOrder = [];
$onboardingBroker = static fn (int $status = 200): array => [['status' => $status, 'body' => $status === 200 ? '{"ok":true}' : '{"error":"down"}']];
// What broker-admin is sent holds a client's username and password made while answering.
$onboardingSecrets = static function (string $name, array $shapes) use (&$examples): void {
    foreach ($shapes as $i => $shape) {
        if (isset($examples[$name]['runtime']) && $i === 0) {
            $examples[$name]['runtime']['request']['patterned'] = $shape;
        } elseif (isset($examples[$name]['runtimes'][$i])) {
            $examples[$name]['runtimes'][$i]['request']['patterned'] = $shape;
        }
    }
};
$hostShape = ['username' => '^host-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'];
$edgeShape = ['username' => '^edge-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'];
$onboardingStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status, array $broker = []) use (&$onboardingOrder, $onboardingTick, $expect): void {
    $onboardingTick();
    $who->runtimeAnswers = $broker;
    try {
        $expect($who->send("onboarding.{$name}", $method, $path, $body), $status, "onboarding.{$name}");
    } finally {
        $who->runtimeAnswers = [];
    }
    $onboardingOrder[] = "onboarding.{$name}";
};
$onboardingPrefix = '/api/v1/organizations/'.$acme->uuid;
$onboardingDevice = static function (string $uuid, string $what = 'onboarding') use ($onboardingPrefix): string {
    return $onboardingPrefix.'/devices/'.$uuid.'/'.$what;
};
$fixture = static fn (string $suffix): string => '00000000-0000-4000-8000-0000000f3'.$suffix;
$setups = $onboardingPrefix.'/device-onboardings';
$madeDevice = static fn (string $request): string => (string) DB::table('device_onboardings')->join('devices', 'devices.id', '=', 'device_onboardings.device_id')
    ->where('device_onboardings.uuid', $request)->value('devices.uuid');

$onboardingAsha = $browser();
$onboardingAsha->stamp = true;
$onboardingTick();
$expect($onboardingAsha->signIn('onboarding.login.admin', $admin->email), 200, 'onboarding.login.admin');
$onboardingVik = $browser();
$onboardingVik->stamp = true;
$onboardingTick();
$expect($onboardingVik->signIn('onboarding.login.viewer', $viewer->email), 200, 'onboarding.login.viewer');

$direct = ['request_uuid' => $fixture('501'), 'name' => 'Bench "direct" meter ü', 'artifact_uuid' => $fixture('311'), 'mode' => 'direct'];
// A direct device: its own Edge Node on the organization's connection for direct devices.
$onboardingStep($onboardingAsha, 'store.direct', 'POST', $setups, $direct, 201);
$onboardingStep($onboardingAsha, 'store.direct.again', 'POST', $setups, $direct, 201);
$onboardingStep($onboardingAsha, 'store.direct.changed', 'POST', $setups, [...$direct, 'name' => 'Another name'], 409);
// Behind a gateway: a source it reported, and the gateway's own metrics.
$onboardingStep($onboardingAsha, 'store.gateway', 'POST', $setups, ['request_uuid' => $fixture('502'), 'name' => 'Sensor seven',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('361'), 'source_device_id' => 'sensor-7'], 201);
$onboardingStep($onboardingAsha, 'store.node', 'POST', $setups, ['request_uuid' => $fixture('503'), 'name' => 'Gateway metrics',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('361'), 'source' => 'node', 'source_device_id' => null], 201);
$onboardingStep($onboardingAsha, 'store.node.taken', 'POST', $setups, ['request_uuid' => $fixture('504'), 'name' => 'Gateway metrics again',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('361'), 'source' => 'node'], 409);
$onboardingStep($onboardingAsha, 'store.gateway.taken', 'POST', $setups, ['request_uuid' => $fixture('505'), 'name' => 'Sensor seven again',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('361'), 'source_device_id' => 'sensor-7'], 409);
$onboardingStep($onboardingAsha, 'store.gateway.reserved', 'POST', $setups, ['request_uuid' => $fixture('506'), 'name' => 'Sensor eight',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('361'), 'source_device_id' => 'sensor-8'], 409);
$onboardingStep($onboardingAsha, 'store.gateway.not-ready', 'POST', $setups, ['request_uuid' => $fixture('507'), 'name' => 'Unready',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('362'), 'source_device_id' => 'x1'], 422);
$onboardingStep($onboardingAsha, 'store.gateway.adapter', 'POST', $setups, ['request_uuid' => $fixture('508'), 'name' => 'Adapter',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('363'), 'source_device_id' => 'x1'], 422);
$onboardingStep($onboardingAsha, 'store.gateway.elsewhere', 'POST', $setups, ['request_uuid' => $fixture('509'), 'name' => 'Elsewhere',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway', 'gateway_uuid' => $fixture('369'), 'source_device_id' => 'x1'], 404);
$onboardingStep($onboardingAsha, 'store.archived-profile', 'POST', $setups, [...$direct, 'request_uuid' => $fixture('510'), 'artifact_uuid' => $fixture('321')], 422);
$onboardingStep($onboardingAsha, 'store.unknown-artifact', 'POST', $setups, [...$direct, 'request_uuid' => $fixture('511'), 'artifact_uuid' => $fixture('3ff')], 404);
$onboardingStep($onboardingAsha, 'store.invalid.empty', 'POST', $setups, [], 422);
$onboardingStep($onboardingAsha, 'store.invalid.direct-source', 'POST', $setups, [...$direct, 'request_uuid' => $fixture('512'), 'source' => 'node', 'source_device_id' => 'a'], 422);
$onboardingStep($onboardingAsha, 'store.invalid.no-source', 'POST', $setups, ['request_uuid' => $fixture('513'), 'name' => 'No source',
    'artifact_uuid' => $fixture('311'), 'mode' => 'gateway'], 422);
$onboardingStep($onboardingAsha, 'store.invalid.source-shape', 'POST', $setups, ['request_uuid' => 'not-a-uuid', 'name' => str_repeat('n', 256),
    'artifact_uuid' => $fixture('311'), 'mode' => 'serial', 'gateway_uuid' => $fixture('361'), 'source_device_id' => 'sensor 9', 'source' => 'gateway'], 422);
$onboardingStep($onboardingVik, 'viewer.store', 'POST', $setups, [...$direct, 'request_uuid' => $fixture('514')], 403);

$directDevice = $madeDevice($fixture('501'));
$gatewayDevice = $madeDevice($fixture('502'));
$nodeDevice = $madeDevice($fixture('503'));
// What a setup shows.
$onboardingStep($onboardingAsha, 'show.direct', 'GET', $onboardingDevice($directDevice), null, 200);
$onboardingStep($onboardingAsha, 'show.gateway', 'GET', $onboardingDevice($gatewayDevice), null, 200);
$onboardingStep($onboardingAsha, 'show.node', 'GET', $onboardingDevice($nodeDevice), null, 200);
$onboardingStep($onboardingAsha, 'show.none', 'GET', $onboardingDevice($fixture('372')), null, 200);
$onboardingStep($onboardingAsha, 'show.elsewhere', 'GET', $onboardingDevice($fixture('377')), null, 404);
$onboardingStep($onboardingVik, 'viewer.show', 'GET', $onboardingDevice($fixture('371')), null, 200);
// A direct connection's broker access: refused once, then given, then already given.
$onboardingStep($onboardingAsha, 'kit.unprovisioned', 'POST', $onboardingDevice($directDevice, 'connection-kit'), null, 422);
$onboardingStep($onboardingAsha, 'provision.broker-down', 'POST', $onboardingDevice($directDevice, 'onboarding/provision'), null, 202, $onboardingBroker(500));
$onboardingSecrets('onboarding.provision.broker-down', [$hostShape]);
$onboardingStep($onboardingAsha, 'provision', 'POST', $onboardingDevice($directDevice, 'onboarding/provision'), null, 200, $onboardingBroker());
$onboardingSecrets('onboarding.provision', [$hostShape, $edgeShape]);
$onboardingStep($onboardingAsha, 'provision.again', 'POST', $onboardingDevice($directDevice, 'onboarding/provision'), null, 200);
$onboardingStep($onboardingAsha, 'store.direct.second', 'POST', $setups, [...$direct, 'request_uuid' => $fixture('515'), 'name' => 'Second bench'], 201);
$onboardingStep($onboardingAsha, 'provision.second.broker-down', 'POST', $onboardingDevice($madeDevice($fixture('515')), 'onboarding/provision'), null, 202, $onboardingBroker(500));
$onboardingSecrets('onboarding.provision.second.broker-down', [$edgeShape]);
$onboardingStep($onboardingAsha, 'provision.gateway-mode', 'POST', $onboardingDevice($gatewayDevice, 'onboarding/provision'), null, 422);
$onboardingStep($onboardingAsha, 'provision.none', 'POST', $onboardingDevice($fixture('372'), 'onboarding/provision'), null, 404);
$onboardingStep($onboardingAsha, 'provision.archived', 'POST', $onboardingDevice($fixture('373'), 'onboarding/provision'), null, 422);
$onboardingStep($onboardingAsha, 'provision.elsewhere', 'POST', $onboardingDevice($fixture('377'), 'onboarding/provision'), null, 404);
// The kit of a direct connection already given its access, as JSON and as its zip.
$onboardingStep($onboardingAsha, 'kit', 'POST', $onboardingDevice($fixture('371'), 'connection-kit'), null, 200);
$examples['onboarding.kit']['patterned'] = ['data.archive_base64' => '^UEsDB[A-Za-z0-9+/=]+$'];
$onboardingStep($onboardingAsha, 'archive', 'GET', $onboardingDevice($fixture('371'), 'connection-kit/archive'), null, 200);
$examples['onboarding.archive']['response']['zipped'] = true;
$onboardingStep($onboardingAsha, 'kit.gateway-mode', 'POST', $onboardingDevice($gatewayDevice, 'connection-kit'), null, 422);
$onboardingStep($onboardingAsha, 'kit.archived', 'POST', $onboardingDevice($fixture('373'), 'connection-kit'), null, 422);
$onboardingStep($onboardingAsha, 'kit.none', 'POST', $onboardingDevice($fixture('372'), 'connection-kit'), null, 404);
$onboardingStep($onboardingAsha, 'archive.none', 'GET', $onboardingDevice($fixture('372'), 'connection-kit/archive'), null, 404);
$onboardingStep($onboardingVik, 'viewer.kit', 'POST', $onboardingDevice($fixture('371'), 'connection-kit'), null, 403);

$onboardingEffects = <<<'SQL'
    select json_build_object(
        'setups', (select json_agg(json_build_object('uuid', setup.uuid, 'mode', setup.mode, 'source_device_id', setup.source_device_id,
                'request_hash', setup.request_hash, 'provisioned_at', setup.provisioned_at, 'diagnostic', setup.diagnostic, 'artifact', setup.device_profile_artifact_id,
                'released_at', setup.released_at, 'created_at', setup.created_at, 'updated_at', setup.updated_at,
                'device', json_build_object('name', device.name, 'code', device.code, 'lifecycle', device.lifecycle, 'draft', device.draft,
                    'created_by', device.created_by, 'updated_by', device.updated_by, 'created_at', device.created_at),
                'gateway', json_build_object('name', gateway.name, 'edge_node_id', gateway.edge_node_id, 'username_shape', gateway.username ~ '^edge-[0-9a-f-]{36}$',
                    'connection', connection.group_id, 'created_at', gateway.created_at)) order by setup.uuid)
            from public.device_onboardings setup join public.devices device on device.id = setup.device_id
            join public.sparkplug_gateways gateway on gateway.id = setup.sparkplug_gateway_id
            join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
            where setup.uuid::text like '00000000-0000-4000-8000-0000000f35%'),
        'connections', (select json_agg(json_build_object('name', name, 'group_id', group_id, 'host_id', host_id, 'status', status, 'diagnostic', diagnostic,
                'username_shape', username ~ '^host-[0-9a-f-]{36}$', 'created_at', created_at, 'updated_at', updated_at) order by id)
            from public.sparkplug_connections where group_id = 'onboarding-' || (select uuid::text from public.organizations where slug = 'acme-manufacturing')),
        'outbox', (select json_agg(json_build_object('type', outbox.type, 'connection', connection.group_id, 'created_at', outbox.created_at) order by outbox.id)
            from public.device_outbox outbox join public.sparkplug_connections connection on connection.uuid::text = outbox.payload->>'connection_uuid'
            where connection.group_id = 'onboarding-' || (select uuid::text from public.organizations where slug = 'acme-manufacturing')),
        'events', (select json_agg(json_build_object('event', event, 'causer', causer_id, 'organization', organization_id, 'properties', properties::jsonb,
                'log', log_name, 'description', description, 'created_at', created_at) order by id)
            from public.activity_log where event in ('device.onboarding.started', 'device.onboarding.provisioned', 'device.connection-kit.downloaded'))
    )::text as effects
    SQL;
$examples['onboarding.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $onboardingEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($onboardingEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['onboarding.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $onboardingOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the people's throttle counts and the environment included.
Carbon\Carbon::setTestNow();
foreach (array_keys($onboardingEnvironment) as $variable) {
    putenv($variable);
    unset($_ENV[$variable], $_SERVER[$variable]);
}
$app = $boot();
foreach (['admin@example.test', 'viewer@example.test'] as $email) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) DB::table('users')->where('email', $email)->value('id')).'%')->delete();
}
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event in ('device.onboarding.started', 'device.onboarding.provisioned', 'device.connection-kit.downloaded');
    delete from public.device_outbox where payload->>'connection_uuid' in (select uuid::text from public.sparkplug_connections where group_id = 'onboarding-' || (select uuid::text from public.organizations where slug = 'acme-manufacturing'));
    create temporary table onboarding_made as select device_id, sparkplug_gateway_id from public.device_onboardings
        where uuid::text like '00000000-0000-4000-8000-0000000f35%' or id between 993400 and 993499;
    delete from public.device_onboardings where uuid::text like '00000000-0000-4000-8000-0000000f35%' or id between 993400 and 993499;
    delete from public.devices where id in (select device_id from onboarding_made) or id between 993300 and 993499;
    delete from public.device_discovery_candidates where id between 993300 and 993499;
    delete from public.device_adapters where id between 993300 and 993499;
    delete from public.sparkplug_gateways where id in (select sparkplug_gateway_id from onboarding_made where sparkplug_gateway_id not between 993300 and 993499) or id between 993300 and 993499;
    delete from public.sparkplug_connections where group_id = 'onboarding-' || (select uuid::text from public.organizations where slug = 'acme-manufacturing') or id between 993300 and 993499;
    delete from public.device_profile_artifacts where id between 993300 and 993499;
    delete from public.device_profiles where id between 993300 and 993499;
    drop table onboarding_made;
    SQL);
