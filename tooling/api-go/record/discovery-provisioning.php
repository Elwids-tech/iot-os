<?php

declare(strict_types=1);

/*
 * Discovery provisioning (spec 041, Part 13j): Sparkplug connections and gateways
 * registered and given their broker access, given it again, and the refusals on the
 * way. Run by record-examples.php, in its scope, before discovery.php, which finds
 * nothing of this left.
 *
 * Broker-admin is the faked runtime, answering what each step gives it. What it is sent
 * holds credentials made while answering, matched by their shape. The fixtures are SQL a
 * test runs again (`provisioning.setup`), with sealed passwords. Each request is a minute
 * after the one before. Everything is taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$provisioningStart = Carbon\Carbon::parse('2026-03-16 09:00:00', 'UTC');
$provisioningClock = 0;
$provisioningTick = static function () use ($provisioningStart, &$provisioningClock): void {
    $provisioningClock += 61;
    Carbon\Carbon::setTestNow($provisioningStart->copy()->addSeconds($provisioningClock));
};
$provisioningEnvironment = [
    'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789',
];
foreach ($provisioningEnvironment as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = $boot();

$provisioningSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
    begin
        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, diagnostic, created_at, updated_at) values
            (997101, '00000000-0000-4000-8000-0000000f9101', acme, 'Ready broker', 'prov-ready', 'prov-ready-host', 'prov-ready-user', ':connectionPassword', 'ready', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997102, '00000000-0000-4000-8000-0000000f9102', acme, 'Pending broker', 'prov-pending', 'prov-pending-host', 'prov-pending-user', ':connectionPassword', 'provisioning', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997103, '00000000-0000-4000-8000-0000000f9103', acme, 'Adapters broker', 'adapters-prov', 'prov-adapters-host', 'prov-adapters-user', ':connectionPassword', 'ready', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997104, '00000000-0000-4000-8000-0000000f9104', harbour, 'Harbour broker', 'prov-harbour', 'prov-harbour-host', 'prov-harbour-user', ':connectionPassword', 'ready', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997105, '00000000-0000-4000-8000-0000000f9105', acme, 'Failed broker', 'prov-failed', 'prov-failed-host', 'prov-failed-user', ':connectionPassword', 'failed',
                'Provisioning failed. Verify broker connectivity and management credentials, then retry.', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997106, '00000000-0000-4000-8000-0000000f9106', acme, 'Spare broker', 'prov-spare', 'prov-spare-host', 'prov-spare-user', ':connectionPassword', 'ready', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
        insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name, username, password, presence, last_seen_at, created_at, updated_at) values
            (997111, '00000000-0000-4000-8000-0000000f9111', acme, 997101, 'prov-gw-1', 'Press gateway', 'prov-gw-1-user', ':gatewayPassword', 'offline', '2026-03-02 10:00:00+00', '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997112, '00000000-0000-4000-8000-0000000f9112', acme, 997101, 'prov-gw-bare', 'Bare gateway', null, null, 'unseen', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00'),
            (997113, '00000000-0000-4000-8000-0000000f9113', harbour, 997104, 'prov-gw-harbour', 'Harbour gateway', 'prov-gw-harbour-user', ':gatewayPassword', 'unseen', null, '2026-03-01 10:00:00+00', '2026-03-01 10:00:00+00');
    end
    $$;
    SQL, [
    ':connectionPassword' => $sealed('recorded-connection-password'),
    ':gatewayPassword' => $sealed('recorded-gateway-password-0123'),
]);
DB::unprepared($provisioningSetup);
$examples['provisioning.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $provisioningSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$provisioningOrder = [];
$provisioningBroker = static fn (int $status = 200): array => [['status' => $status, 'body' => $status === 200 ? '{"ok":true}' : '{"error":"down"}']];
// What broker-admin is sent holds a client's username and password made while answering,
// and a connection's host identity, made from its UUID, in its state topic.
$provisioningShapes = static function (string $name, array $shape) use (&$examples): void {
    $examples[$name]['runtime']['request']['patterned'] = $shape;
};
$madeHost = ['username' => '^host-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$', 'rules.8.topic' => '^spBv1\.0/STATE/iot-host-[0-9a-f-]{36}$'];
$madeEdge = ['username' => '^edge-[0-9a-f-]{36}$', 'password' => '^[A-Za-z0-9]{48}$'];
$provisioningStep = static function (object $who, string $name, string $method, string $path, ?array $body, int $status, array $broker = []) use (&$provisioningOrder, $provisioningTick, $expect): void {
    $provisioningTick();
    $who->runtimeAnswers = $broker;
    try {
        $expect($who->send("provisioning.{$name}", $method, $path, $body), $status, "provisioning.{$name}");
    } finally {
        $who->runtimeAnswers = [];
    }
    $provisioningOrder[] = "provisioning.{$name}";
};

$provisioningAsha = $browser();
$provisioningAsha->stamp = true;
$provisioningTick();
$expect($provisioningAsha->signIn('provisioning.login.admin', $admin->email), 200, 'provisioning.login.admin');
$provisioningVik = $browser();
$provisioningVik->stamp = true;
$provisioningTick();
$expect($provisioningVik->signIn('provisioning.login.viewer', $viewer->email), 200, 'provisioning.login.viewer');

$provisioningPrefix = '/api/v1/organizations/'.$acme->uuid;
$connectionsPath = $provisioningPrefix.'/sparkplug-connections';
$gatewaysPath = $provisioningPrefix.'/gateways';
$fixture = static fn (string $suffix): string => '00000000-0000-4000-8000-0000000f9'.$suffix;
$madeConnection = static fn (string $group): string => (string) DB::table('sparkplug_connections')->where('group_id', $group)->value('uuid');
$madeGateway = static fn (string $edge): string => (string) DB::table('sparkplug_gateways')->where('edge_node_id', $edge)->value('uuid');

// Connections: refused input, a group already taken, one made and provisioned, one made
// whose access broker-admin refused, then provisioned again.
$provisioningStep($provisioningAsha, 'connection.invalid', 'POST', $connectionsPath, ['name' => str_repeat('n', 256), 'group_id' => 'bad group!'], 422);
$provisioningStep($provisioningAsha, 'connection.missing', 'POST', $connectionsPath, [], 422);
$provisioningStep($provisioningAsha, 'connection.taken', 'POST', $connectionsPath, ['name' => 'Taken', 'group_id' => 'prov-ready'], 422);
$provisioningStep($provisioningAsha, 'connection.taken-elsewhere', 'POST', $connectionsPath, ['name' => 'Taken', 'group_id' => 'prov-harbour'], 422);
$provisioningStep($provisioningAsha, 'connection.made', 'POST', $connectionsPath, ['name' => 'Line "two" broker ü', 'group_id' => 'prov-new'], 200, $provisioningBroker());
$provisioningShapes('provisioning.connection.made', $madeHost);
$examples['provisioning.connection.made']['generated'] = ['data.uuid'];
$provisioningStep($provisioningAsha, 'connection.made.down', 'POST', $connectionsPath, ['name' => 'Down broker', 'group_id' => 'prov-down'], 202, $provisioningBroker(500));
$provisioningShapes('provisioning.connection.made.down', $madeHost);
$examples['provisioning.connection.made.down']['generated'] = ['data.uuid'];
$provisioningStep($provisioningAsha, 'connection.provision.made', 'POST', $connectionsPath.'/'.$madeConnection('prov-down').'/provision', null, 200, $provisioningBroker());
$provisioningShapes('provisioning.connection.provision.made', $madeHost);
$provisioningStep($provisioningAsha, 'connection.provision.failed', 'POST', $connectionsPath.'/'.$fixture('105').'/provision', null, 200, $provisioningBroker());
$provisioningStep($provisioningAsha, 'connection.provision.ready', 'POST', $connectionsPath.'/'.$fixture('101').'/provision', null, 200, $provisioningBroker());
$provisioningStep($provisioningAsha, 'connection.provision.down', 'POST', $connectionsPath.'/'.$fixture('106').'/provision', null, 202, $provisioningBroker(500));
$provisioningStep($provisioningAsha, 'connection.provision.down.again', 'POST', $connectionsPath.'/'.$fixture('106').'/provision', null, 202, $provisioningBroker(500));
$provisioningStep($provisioningAsha, 'connection.provision.elsewhere', 'POST', $connectionsPath.'/'.$fixture('104').'/provision', null, 404);
$provisioningStep($provisioningAsha, 'connection.provision.unknown', 'POST', $connectionsPath.'/'.$fixture('199').'/provision', null, 404);
$provisioningStep($provisioningVik, 'viewer.connection.made', 'POST', $connectionsPath, ['name' => 'Viewer broker', 'group_id' => 'prov-viewer'], 403);
$provisioningStep($provisioningVik, 'viewer.connection.provision', 'POST', $connectionsPath.'/'.$fixture('101').'/provision', null, 403);
$provisioningStep($provisioningVik, 'viewer.connection.provision.elsewhere', 'POST', $connectionsPath.'/'.$fixture('104').'/provision', null, 404);

// Gateways: refused input and connections, an Edge Node already registered, two made
// (one on the connection made above), one broker-admin refused, then provisioned again.
$provisioningStep($provisioningAsha, 'gateway.invalid', 'POST', $gatewaysPath, ['connection_uuid' => 'nope', 'name' => '', 'edge_node_id' => 'bad id!'], 422);
$provisioningStep($provisioningAsha, 'gateway.unknown-connection', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('199'), 'name' => 'Lost', 'edge_node_id' => 'prov-gw-lost'], 404);
$provisioningStep($provisioningAsha, 'gateway.elsewhere-connection', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('104'), 'name' => 'Lost', 'edge_node_id' => 'prov-gw-lost'], 404);
$provisioningStep($provisioningAsha, 'gateway.pending', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('102'), 'name' => 'Early', 'edge_node_id' => 'prov-gw-early'], 422);
$provisioningStep($provisioningAsha, 'gateway.adapters', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('103'), 'name' => 'Adapter', 'edge_node_id' => 'prov-gw-adapter'], 422);
$provisioningStep($provisioningAsha, 'gateway.taken', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('101'), 'name' => 'Again', 'edge_node_id' => 'prov-gw-1'], 422);
$provisioningStep($provisioningAsha, 'gateway.made', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('101'), 'name' => 'Press "line" ü', 'edge_node_id' => 'prov-gw-new'], 201, $provisioningBroker());
$provisioningShapes('provisioning.gateway.made', $madeEdge);
$examples['provisioning.gateway.made']['generated'] = ['data.uuid'];
$provisioningStep($provisioningAsha, 'gateway.made.on-made', 'POST', $gatewaysPath, ['connection_uuid' => $madeConnection('prov-new'), 'name' => 'Second line', 'edge_node_id' => 'prov-gw-2'], 201, $provisioningBroker());
$madeEdgeOnMade = [...$madeEdge, 'rules.8.topic' => '^spBv1\.0/STATE/iot-host-[0-9a-f-]{36}$'];
$provisioningShapes('provisioning.gateway.made.on-made', $madeEdgeOnMade);
$examples['provisioning.gateway.made.on-made']['generated'] = ['data.uuid'];
$provisioningStep($provisioningAsha, 'gateway.made.down', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('101'), 'name' => 'Down gateway', 'edge_node_id' => 'prov-gw-down'], 503, $provisioningBroker(500));
$provisioningShapes('provisioning.gateway.made.down', $madeEdge);
$provisioningStep($provisioningAsha, 'gateway.provision', 'POST', $gatewaysPath.'/'.$fixture('111').'/provision', null, 200, $provisioningBroker());
$provisioningStep($provisioningAsha, 'gateway.provision.made', 'POST', $gatewaysPath.'/'.$madeGateway('prov-gw-new').'/provision', null, 200, $provisioningBroker());
$provisioningShapes('provisioning.gateway.provision.made', $madeEdge);
$provisioningStep($provisioningAsha, 'gateway.provision.down', 'POST', $gatewaysPath.'/'.$fixture('111').'/provision', null, 503, $provisioningBroker(500));
$provisioningStep($provisioningAsha, 'gateway.provision.bare', 'POST', $gatewaysPath.'/'.$fixture('112').'/provision', null, 422);
$provisioningStep($provisioningAsha, 'gateway.provision.elsewhere', 'POST', $gatewaysPath.'/'.$fixture('113').'/provision', null, 404);
$provisioningStep($provisioningAsha, 'gateway.provision.unknown', 'POST', $gatewaysPath.'/'.$fixture('199').'/provision', null, 404);
$provisioningStep($provisioningVik, 'viewer.gateway.made', 'POST', $gatewaysPath, ['connection_uuid' => $fixture('101'), 'name' => 'Viewer', 'edge_node_id' => 'prov-gw-viewer'], 403);
$provisioningStep($provisioningVik, 'viewer.gateway.provision', 'POST', $gatewaysPath.'/'.$fixture('111').'/provision', null, 403);

$provisioningEffects = <<<'SQL'
    select json_build_object(
        'connections', (select json_agg(json_build_object('name', name, 'group_id', group_id, 'organization', organization_id,
                'host_id', case when host_id ~ '^iot-host-[0-9a-f-]{36}$' then 'iot-host-' || (host_id = 'iot-host-' || uuid::text)::text else host_id end,
                'username', case when username ~ '^host-[0-9a-f-]{36}$' then 'host-' || (username = 'host-' || uuid::text)::text else username end,
                'status', status, 'diagnostic', diagnostic, 'created_at', created_at, 'updated_at', updated_at) order by group_id)
            from public.sparkplug_connections where group_id like 'prov-%' or group_id = 'adapters-prov'),
        'gateways', (select json_agg(json_build_object('name', gateway.name, 'edge_node_id', gateway.edge_node_id, 'connection', connection.group_id,
                'organization', gateway.organization_id,
                'username', case when gateway.username ~ '^edge-[0-9a-f-]{36}$' then 'edge-' || (gateway.username = 'edge-' || gateway.uuid::text)::text else gateway.username end,
                'password', gateway.password is not null, 'presence', gateway.presence, 'created_at', gateway.created_at, 'updated_at', gateway.updated_at) order by gateway.edge_node_id)
            from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
            where gateway.edge_node_id like 'prov-%'),
        'outbox', (select json_agg(json_build_object('type', outbox.type, 'connection', connection.group_id, 'created_at', outbox.created_at) order by outbox.id)
            from public.device_outbox outbox join public.sparkplug_connections connection on connection.uuid::text = outbox.payload->>'connection_uuid'
            where connection.group_id like 'prov-%'),
        'events', (select json_agg(json_build_object('event', event, 'organization', organization_id, 'causer', causer_id, 'causer_type', causer_type,
                'subject', coalesce((select group_id from public.sparkplug_connections where uuid = subject_uuid),
                    (select edge_node_id from public.sparkplug_gateways where uuid = subject_uuid), subject_uuid::text),
                'subject_name', subject_name, 'subject_type', subject_type, 'properties', properties::jsonb, 'log', log_name, 'description', description,
                'created_at', created_at) order by id)
            from public.activity_log where event in ('connection.provisioned', 'gateway.registered', 'gateway.provisioned'))
    )::text as effects
    SQL;
$examples['provisioning.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $provisioningEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($provisioningEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['provisioning.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $provisioningOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there, the environment included.
Carbon\Carbon::setTestNow();
foreach (array_keys($provisioningEnvironment) as $variable) {
    putenv($variable);
    unset($_ENV[$variable], $_SERVER[$variable]);
}
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.activity_log where event in ('connection.provisioned', 'gateway.registered', 'gateway.provisioned');
    delete from public.device_outbox where payload->>'connection_uuid' in (select uuid::text from public.sparkplug_connections where group_id like 'prov-%');
    delete from public.sparkplug_gateways where edge_node_id like 'prov-%';
    delete from public.sparkplug_connections where group_id like 'prov-%' or group_id = 'adapters-prov';
    SQL);
