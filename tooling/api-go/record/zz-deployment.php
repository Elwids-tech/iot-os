<?php

declare(strict_types=1);

/*
 * The deployment and fixture commands the release tooling runs (spec 041, T083):
 * deployment:administrator, deployment:staging, deployment:activate-staging,
 * deployment:quarantine-restore, devices:prepare-simulator and the two example
 * profiles. Run by record-examples.php, in its scope; it leaves the tables as it found
 * them.
 *
 * Each run is `deployment.<key>.*`: `.env` the deployment it runs in, `.setup` the SQL
 * both builds start from, `.output` the command line (its `{dir}` an empty folder of its
 * own) with what it said and its exit code as the status, `.left` what `.setup`'s
 * companion query reads afterwards, `.files` the files it wrote in the folder, and
 * `.broker` what it asked broker-admin. Passwords are random, so files and broker-admin
 * requests keep only their length; UUIDs a command makes are read as `UUID`. Each runs
 * in a transaction that is rolled back. The Go test is
 * apps/api-go/tests/feature/deployment_commands_test.go.
 */

use Illuminate\Http\Client\Request as BrokerRequest;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

// A password keeps its length only; every other value is kept.
$deploymentHidden = static function (mixed $value) use (&$deploymentHidden): mixed {
    if (! is_array($value)) {
        return $value;
    }
    foreach ($value as $key => $item) {
        $value[$key] = $key === 'password' && is_string($item) ? 'password of '.strlen($item) : $deploymentHidden($item);
    }

    return $value;
};

$deploymentRun = static function (string $key, array $env, string $setup, string $line, string $left, int $repeat = 1)
    use (&$examples, $boot, $deploymentHidden): void {
    $defaults = ['APP_ENV' => 'local', 'IOT_STAGING_DEMO_ENABLED' => '', 'IOT_RECOVERY_MODE' => '',
        'DEVICE_BROKER_ADMIN_URL' => 'http://broker-admin.test:8082', 'DEVICE_BROKER_ADMIN_TOKEN' => 'recorded-broker-token-0123456789'];
    foreach ($env + $defaults as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
    $boot();
    $dir = sys_get_temp_dir().'/record-deployment-'.bin2hex(random_bytes(6));
    mkdir($dir, 0700);
    $asked = [];
    Http::fake(static function (BrokerRequest $request) use (&$asked) {
        $asked[] = ['method' => $request->method(), 'path' => parse_url($request->url(), PHP_URL_PATH), 'body' => $request->data()];

        return Http::response(['status' => 'ok']);
    });
    $examples["deployment.{$key}.env"] = ['request' => ['method' => 'ENV', 'path' => '', 'body' => (object) $env, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    DB::beginTransaction();
    DB::unprepared($setup);
    $examples["deployment.{$key}.setup"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $setup, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $said = [];
    $codes = [];
    for ($run = 0; $run < $repeat; $run++) {
        $codes[] = Artisan::call(str_replace(['{dir}', '{run}'], [$dir, (string) $run], $line));
        $said[] = str_replace($dir, '{dir}', Artisan::output());
    }
    $examples["deployment.{$key}.output"] = ['request' => ['method' => 'COMMAND', 'path' => $line, 'body' => $repeat, 'headers' => new stdClass],
        'response' => ['status' => $codes[0], 'headers' => new stdClass, 'cookies' => [], 'body' => ['codes' => $codes, 'said' => $said]]];
    $files = [];
    foreach (glob($dir.'/*') ?: [] as $file) {
        $text = (string) file_get_contents($file);
        $decoded = json_decode($text, true);
        $files[basename($file)] = [
            'mode' => sprintf('%o', fileperms($file) & 0777),
            'json' => $deploymentHidden($decoded),
            // The bytes, with each password the same length of `x`.
            'text' => preg_replace_callback('/"password": ?"([^"]*)"/', static fn (array $m): string => str_replace($m[1], str_repeat('x', strlen($m[1])), $m[0]), $text),
        ];
    }
    $examples["deployment.{$key}.files"] = ['request' => ['method' => 'FILES', 'path' => '', 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => (object) $files]];
    $examples["deployment.{$key}.broker"] = ['request' => ['method' => 'BROKER', 'path' => '', 'body' => null, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => $deploymentHidden($asked)]];
    $examples["deployment.{$key}.left"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $left, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($left)->left, false, 512, JSON_THROW_ON_ERROR)]];
    DB::rollBack();
    Http::fake();
    Illuminate\Support\Facades\File::deleteDirectory($dir);
    foreach ($defaults as $variable => $value) {
        putenv("{$variable}={$value}");
        $_ENV[$variable] = $_SERVER[$variable] = $value;
    }
    putenv('APP_ENV=local');
    $_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'local';
    $boot();
};

// What is new since the setup marked where the logs stood: the activity and the
// runtime's messages, UUIDs read as `UUID`.
$deploymentMark = <<<'SQL'
    create temporary table deployment_mark as
        select (select coalesce(max(id), 0) from public.activity_log) as activity, (select coalesce(max(id), 0) from public.device_outbox) as outbox;
    SQL;
$deploymentUuid = "'[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}'";
// Made UUIDs, and the hashes of documents that hold them, differ between runs.
$deploymentMade = static fn (string $column): string => "regexp_replace(regexp_replace({$column}, {$deploymentUuid}, 'UUID', 'g'), '[0-9a-f]{64}', 'HASH', 'g')";
$deploymentLogs = <<<SQL
    'activity', (select json_agg(json_build_array(a.event, a.description, a.subject_type,
            (select email from public.users where id = a.causer_id), (select slug from public.organizations where id = a.organization_id),
            regexp_replace(a.properties::text, {$deploymentUuid}, 'UUID', 'g')) order by a.id)
        from public.activity_log a where a.id > (select activity from deployment_mark)),
    'outbox', (select json_agg(json_build_array(o.type, regexp_replace(o.payload::text, {$deploymentUuid}, 'UUID', 'g')) order by o.id)
        from public.device_outbox o where o.id > (select outbox from deployment_mark))
    SQL;

// deployment:quarantine-restore refuses outside an isolated recovery job, and on one
// cancels what would reach the outside world.
$deploymentRun('quarantine-refused', [], 'select 1', 'deployment:quarantine-restore', "select '[]' as left");
$deploymentRun('quarantine', ['IOT_RECOVERY_MODE' => 'true'], <<<'SQL'
    insert into public.jobs (id, queue, payload, attempts, available_at, created_at) values (990101, 'default', '{}', 0, 0, 0);
    insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, expires_at, status, outstanding_key, created_at, updated_at)
        values ('00000000-0000-4000-8000-0000000d0e01', 1, 1, '00000000-0000-4000-8000-0000000d0e02', '00000000-0000-4000-8000-0000000d0e03', '1', '2030-01-01 00:00:00+00', 'sent', 1, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
               ('00000000-0000-4000-8000-0000000d0e04', 1, 1, '00000000-0000-4000-8000-0000000d0e02', '00000000-0000-4000-8000-0000000d0e05', '1', '2030-01-01 00:00:00+00', 'succeeded', null, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.device_outbox (uuid, type, payload, created_at) values
        ('00000000-0000-4000-8000-0000000d0e06', 'device.command.v1', '{}', '2026-01-01 00:00:00+00'),
        ('00000000-0000-4000-8000-0000000d0e07', 'device.changed.v1', '{}', '2026-01-01 00:00:00+00');
    insert into public.push_summaries (uuid, user_id, organization_id, window_started_at, window_ends_at, status, created_at, updated_at)
        values ('00000000-0000-4000-8000-0000000d0e08', (select min(id) from public.users), 1, '2026-01-01 00:00:00+00', '2026-01-01 00:05:00+00', 'pending', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, status, created_at, updated_at)
        values ('00000000-0000-4000-8000-0000000d0e09', (select min(id) from public.automation_alerts), (select min(id) from public.users), 'mail', 'pending', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.integration_applications (id, uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
        values (990102, '00000000-0000-4000-8000-0000000d0e0a', 1, 'Restore check', '[]', '[]', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.integration_webhooks (id, uuid, integration_application_id, url, secret, grant_revision, enabled, created_at, updated_at)
        values (990103, '00000000-0000-4000-8000-0000000d0e0b', 990102, 'https://hooks.example.com/restore', 'secret', 1, true, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.integration_events (id, uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
        values (990104, '00000000-0000-4000-8000-0000000d0e0c', 1, 990104, '00000000-0000-4000-8000-0000000d0e0d', '00000000-0000-4000-8000-0000000d0e0d', 'device.changed', '{}', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.integration_webhook_deliveries (uuid, integration_webhook_id, integration_event_id, webhook_revision, body, next_attempt_at, expires_at, status, created_at, updated_at)
        values ('00000000-0000-4000-8000-0000000d0e0e', 990103, 990104, 1, '{}', '2026-01-01 00:00:00+00', '2030-01-01 00:00:00+00', 'pending', '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    -- The runtime's migrations run after the recorder: its table, as they make it, for the recording only.
    do $made$ begin
        if to_regclass('device_runtime.commands') is null then
            create schema if not exists device_runtime;
            create table device_runtime.commands (command_uuid uuid primary key, organization_uuid uuid not null, device_uuid uuid not null,
                parameter_uuid uuid not null, configuration_uuid uuid not null, request jsonb not null, status text not null, sent_at timestamptz,
                expires_at timestamptz not null, diagnostic text, updated_at timestamptz not null default now());
        end if;
    end $made$;
    -- The Go build's queue: its migration (queue.CreateTables) makes it only on a database a Go
    -- build has run on, so for the recording only. A job ready, one delayed, one reserved.
    do $made$ begin
        if to_regclass('api_go.jobs') is null then
            create table api_go.jobs (id bigserial primary key, queue varchar(255) not null, payload text not null,
                attempts integer not null default 0, reserved_at timestamp(0) without time zone, available_at timestamp(0) without time zone not null,
                created_at timestamp(0) without time zone not null);
        end if;
    end $made$;
    insert into api_go.jobs (queue, payload, reserved_at, available_at, created_at) values
        ('default', '{}', null, '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
        ('mail', '{}', null, '2030-01-01 00:00:00', '2026-01-01 00:00:00'),
        ('default', '{}', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
    insert into device_runtime.commands (command_uuid, organization_uuid, device_uuid, parameter_uuid, configuration_uuid, request, status, expires_at, updated_at)
        values ('00000000-0000-4000-8000-0000000d0e0f', '00000000-0000-4000-8000-0000000d0e10', '00000000-0000-4000-8000-0000000d0e11', '00000000-0000-4000-8000-0000000d0e12',
                '00000000-0000-4000-8000-0000000d0e13', '{}', 'sent', '2030-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
               ('00000000-0000-4000-8000-0000000d0e14', '00000000-0000-4000-8000-0000000d0e10', '00000000-0000-4000-8000-0000000d0e11', '00000000-0000-4000-8000-0000000d0e12',
                '00000000-0000-4000-8000-0000000d0e13', '{}', 'succeeded', '2030-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    SQL, 'deployment:quarantine-restore', <<<'SQL'
    select json_build_object(
        'jobs', (select count(*) from public.jobs),
        'go_jobs', (select count(*) from api_go.jobs),
        'commands', (select json_agg(json_build_array(uuid, status, outstanding_key, diagnostic, completed_at is not null, expires_at < '2030-01-01') order by uuid)
            from public.device_commands where uuid::text like '00000000-0000-4000-8000-0000000d0e%'),
        'outbox', (select json_agg(json_build_array(uuid, published_at is not null) order by uuid) from public.device_outbox where uuid::text like '00000000-0000-4000-8000-0000000d0e%'),
        'push_summaries', (select json_agg(json_build_array(status, diagnostic)) from public.push_summaries where uuid = '00000000-0000-4000-8000-0000000d0e08'),
        'alert_deliveries', (select json_agg(json_build_array(status, diagnostic)) from public.automation_alert_deliveries where uuid = '00000000-0000-4000-8000-0000000d0e09'),
        'push_devices', (select count(*) from public.push_devices),
        'webhooks', (select json_agg(enabled) from public.integration_webhooks),
        'webhook_deliveries', (select json_agg(json_build_array(status, diagnostic)) from public.integration_webhook_deliveries),
        'runtime', (select json_agg(json_build_array(command_uuid, status, diagnostic, expires_at < '2030-01-01') order by command_uuid)
            from device_runtime.commands where command_uuid::text like '00000000-0000-4000-8000-0000000d0e%')
    )::text as left
    SQL);

// deployment:administrator: once a super administrator exists it changes nothing; the
// first one gets a password only the new private file holds.
$deploymentRun('administrator-taken', [], 'select 1', 'deployment:administrator first@example.test --output={dir}/admin.json', "select '[]' as left");
$deploymentRun('administrator-invalid', [], 'update public.users set is_super_admin = false', 'deployment:administrator not-an-address --output={dir}/admin.json', "select '[]' as left");
$deploymentRun('administrator', [], 'update public.users set is_super_admin = false', 'deployment:administrator first@example.test --output={dir}/admin.json', <<<'SQL'
    select json_build_object(
        'users', (select json_agg(json_build_array(name, email, is_super_admin, email_verified_at is not null, password like '$2y$%') order by id)
            from public.users where is_super_admin or email = 'first@example.test')
    )::text as left
    SQL);

// deployment:staging: only on a staging deployment with its demo enabled. Twice in a
// row, the second run makes nothing and writes an empty list. Acme Manufacturing is
// given another slug so both organizations are made.
$deploymentRun('staging-refused', [], 'select 1', 'deployment:staging --output={dir}/accounts.json', "select '[]' as left");
$deploymentStaging = <<<'SQL'
    select json_build_object(
        'users', (select json_agg(json_build_array(name, email, is_super_admin, email_verified_at is not null) order by email)
            from public.users where email like 'staging-admin@%' or email like 'acme-manufacturing.%' or email like 'northstar-utilities.%'),
        'organizations', (select json_agg(json_build_array(o.slug, o.name, b.name,
                (select json_agg(json_build_array(organization_name, assigned_by)) from public.billing_account_assignments where organization_id = o.id),
                (select json_agg(json_build_array(r.name, r.display_name, r.is_default,
                    (select count(*) from public.role_has_permissions rp where rp.role_id = r.id)) order by r.name) from public.roles r where r.organization_id = o.id),
                (select json_agg(json_build_array(u.email, r.name) order by u.email) from public.model_has_roles m
                    join public.users u on u.id = m.model_id join public.roles r on r.id = m.role_id where m.organization_id = o.id),
                (select json_agg(u.email order by u.email) from public.organization_user ou join public.users u on u.id = ou.user_id where ou.organization_id = o.id),
                (select json_agg(json_build_array(s.days, s.revision, (select email from public.users where id = s.updated_by)))
                    from public.telemetry_retention_settings s where s.organization_id = o.id))
            order by o.slug) from public.organizations o join public.billing_accounts b on b.id = o.billing_account_id
            where o.slug in ('acme-manufacturing', 'northstar-utilities')),
    SQL.$deploymentLogs.<<<'SQL'
    )::text as left
    SQL;
$deploymentRun('staging', ['APP_ENV' => 'staging', 'IOT_STAGING_DEMO_ENABLED' => 'true'],
    $deploymentMark."\nupdate public.organizations set slug = 'acme-manufacturing-before' where slug = 'acme-manufacturing';",
    'deployment:staging --output={dir}/accounts.json', $deploymentStaging);
$deploymentRun('staging-again', ['APP_ENV' => 'staging', 'IOT_STAGING_DEMO_ENABLED' => 'true'],
    $deploymentMark."\nupdate public.organizations set slug = 'acme-manufacturing-before' where slug = 'acme-manufacturing';",
    'deployment:staging --output={dir}/accounts-{run}.json', $deploymentStaging, 2);

// The example profiles: made once, published, and named by their UUID.
$deploymentProfiles = static fn (string $codes): string => <<<SQL
    select json_build_object(
        'profiles', (select json_agg(json_build_object('code', p.code, 'name', p.name, 'category', p.category, 'description', p.description,
                'status', p.status, 'revision', p.revision, 'draft_revision', p.draft_revision, 'published', p.published_at is not null,
                'parameters', (select json_agg(json_build_array(x.key, x.label, x.kind, x.data_type, x.format, x.unit, x.reports_state, x.accepts_command,
                        x.validation_logic, x.display_config, x.reporting_config, x.counter_config, x.ingress_conversion, x.sort_order) order by x.sort_order, x.key)
                    from public.profile_parameters x where x.device_profile_id = p.id),
                'calculations', (select json_agg(json_build_array((select key from public.profile_parameters where id = c.target_profile_parameter_id),
                        c.engine, regexp_replace(c.expression::text, {$deploymentUuid}, 'UUID', 'g'), c.trigger, c.failure_policy,
                        (select json_agg(json_build_array(i.alias, (select key from public.profile_parameters where id = i.profile_parameter_id)) order by i.alias)
                            from public.profile_calculation_inputs i where i.profile_calculation_id = c.id)) order by c.id)
                    from public.profile_calculations c where c.device_profile_id = p.id),
                'artifacts', (select json_agg(json_build_array(a.revision, a.status, regexp_replace(a.definition::text, {$deploymentUuid}, 'UUID', 'g')) order by a.revision)
                    from public.device_profile_artifacts a where a.device_profile_id = p.id)) order by p.code)
            from public.device_profiles p where p.organization_id = 1 and p.code in ({$codes})),
        {$deploymentLogs}
    )::text as left
    SQL;
$deploymentRun('water-meter', [], $deploymentMark, 'devices:prepare-water-meter-profile', $deploymentProfiles("'water-meter-onboarding-example'"), 2);
$deploymentRun('environment-sensor', [], $deploymentMark, 'devices:prepare-environment-sensor-profile', $deploymentProfiles("'vendor-environment-sensor-example'"), 2);
$deploymentRun('example-refused', ['APP_ENV' => 'production'], 'select 1', 'devices:prepare-water-meter-profile', "select '[]' as left");

// devices:prepare-simulator: the profiles, the connection and a gateway each, given
// their broker access, and the gateway's private configuration.
$deploymentSimulator = $deploymentProfiles("'simulator-three-phase-energy-meter', 'simulator-rgb-light', 'simulator-rgb-light-v2', 'simulator-gps-tracker'");
$deploymentSparkplug = <<<SQL
    select json_build_object(
        'connections', (select json_agg(json_build_array(c.name, c.group_id, c.host_id, c.username, c.status, c.diagnostic, c.organization_id) order by c.id)
            from public.sparkplug_connections c where c.group_id like 'simulator-%'),
        'gateways', (select json_agg(json_build_array(g.name, g.edge_node_id, g.username, g.organization_id) order by g.id)
            from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where c.group_id like 'simulator-%'),
        'candidates', (select json_agg(json_build_array(d.uuid, d.source_device_id, d.status, d.presence, d.birth_revision, d.metrics, g.edge_node_id) order by d.uuid)
            from public.device_discovery_candidates d join public.sparkplug_gateways g on g.id = d.sparkplug_gateway_id where g.edge_node_id like 'simulator-%'),
        'devices', (select json_agg(json_build_array(d.uuid, d.code, d.name, d.serial_number, d.description, d.lifecycle, d.presence, d.deployment_status,
                d.deployment_generation, d.draft_revision, d.reserved_source_uuid, d.last_applied_configuration_uuid) order by d.uuid)
            from public.devices d where d.code like 'gps-demo-tracker%'),
        'configurations', (select json_agg(json_build_array(c.uuid, c.revision, {$deploymentMade('c.definition::text')},
                (select code from public.devices where id = c.device_id)) order by c.uuid)
            from public.device_configurations c where c.uuid::text like '30000000-%'),
        'workflows', (select json_agg(json_build_array(w.uuid, w.name, {$deploymentMade('w.workflow::text')}, {$deploymentMade('w.definition::text')}, w.deployment_status,
                (select json_agg(json_build_array(r.revision, {$deploymentMade('r.snapshot::text')})) from public.automation_workflow_revisions r where r.automation_workflow_id = w.id)) order by w.uuid)
            from public.automation_workflows w where w.uuid::text like '30000000-%'),
        'bindings', (select json_agg(json_build_array(b.uuid, b.configuration_uuid, b.generation, b.max_age_seconds, b.max_future_skew_seconds,
                b.allow_unknown_accuracy, b.revision, (select code from public.devices where id = b.device_id)) order by b.uuid)
            from public.device_location_bindings b where b.uuid::text like '30000000-%'),
        'geofences', (select json_agg(json_build_array(f.uuid, f.name, f.geometry::text, f.revision,
                (select json_agg(json_build_array(b.uuid, w.uuid, a.policy::text, a.desired_geofence_revision, a.applied_geofence_revision, a.status) order by b.uuid)
                    from public.geofence_assignments a join public.device_location_bindings b on b.id = a.device_location_binding_id
                    join public.automation_workflows w on w.id = a.automation_workflow_id where a.geofence_id = f.id)) order by f.uuid)
            from public.geofences f where f.uuid::text like '30000000-%'),
        'dashboards', (select json_agg(json_build_array(d.uuid, d.name, regexp_replace(d.widgets::text, {$deploymentUuid}, 'UUID', 'g'), d.layouts, d.defaults::text, d.revision))
            from public.dashboards d where d.uuid = '30000000-0000-4000-8000-000000000300')
    )::text as left
    SQL;
$deploymentRun('simulator', [], $deploymentMark, 'devices:prepare-simulator --ca=/certs/ca.pem --output={dir}/meter.json', $deploymentSimulator);
$deploymentRun('simulator-sparkplug', [], $deploymentMark, 'devices:prepare-simulator --ca=/certs/ca.pem --output={dir}/meter.json', $deploymentSparkplug);
$deploymentRun('simulator-rgb', [], $deploymentMark, 'devices:prepare-simulator --rgb-controls --broker=ssl://mqtt.release.test:8883 --ca=/certs/ca.pem --output={dir}/rgb.json', $deploymentSparkplug);
$deploymentRun('simulator-gps', [], $deploymentMark, 'devices:prepare-simulator --gps --broker=ssl://mqtt.release.test:8883 --ca=/certs/ca.pem --output={dir}/gps.json', $deploymentSparkplug, 2);
$deploymentRun('simulator-gps-profiles', [], $deploymentMark, 'devices:prepare-simulator --gps --ca=/certs/ca.pem --output={dir}/gps.json', $deploymentSimulator);
$deploymentRun('simulator-refused', [], 'select 1', 'devices:prepare-simulator --gps --rgb-controls --ca=/certs/ca.pem --output={dir}/gps.json', "select '[]' as left");
$deploymentRun('simulator-paths', [], 'select 1', 'devices:prepare-simulator --ca=certs/ca.pem --output={dir}/meter.json', "select '[]' as left");

// deployment:activate-staging: only on enabled staging; with every fixture already
// active, and the geofence once activated, it changes nothing and says so.
$deploymentRun('activate-refused', [], 'select 1', 'deployment:activate-staging', "select '[]' as left");
$deploymentRun('activate-done', ['APP_ENV' => 'staging', 'IOT_STAGING_DEMO_ENABLED' => 'true'], $deploymentMark.<<<'SQL'

    insert into public.devices (uuid, organization_id, code, name, applied_configuration_uuid, deployment_status, lifecycle, deployment_generation, draft_revision, created_at, updated_at)
    values ('00000000-0000-4000-8000-0000000d0f01', 1, 'staging-meter', 'Staging meter', '00000000-0000-4000-8000-0000000d0f11', 'applied', 'active', 1, 2, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
           ('00000000-0000-4000-8000-0000000d0f02', 1, 'staging-rgb-light', 'Staging rgb-light', '00000000-0000-4000-8000-0000000d0f12', 'applied', 'active', 1, 2, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
           ('30000000-0000-4000-8000-000000000100', 1, 'gps-demo-tracker', 'GPS Demo Tracker', '00000000-0000-4000-8000-0000000d0f13', 'applied', 'active', 1, 1, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
           ('30000000-0000-4000-8000-000000000110', 1, 'gps-demo-tracker-2', 'GPS Demo Tracker 2', '00000000-0000-4000-8000-0000000d0f14', 'applied', 'active', 1, 1, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00'),
           ('30000000-0000-4000-8000-000000000120', 1, 'gps-demo-tracker-3', 'GPS Demo Tracker 3', '00000000-0000-4000-8000-0000000d0f15', 'applied', 'active', 1, 1, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    insert into public.geofences (uuid, organization_id, name, geometry, revision, created_at, updated_at)
    values ('30000000-0000-4000-8000-000000000200', 1, 'GPS Demo Boundary', '{"type":"Polygon","coordinates":[]}', 2, '2026-01-01 00:00:00+00', '2026-01-01 00:00:00+00');
    SQL, 'deployment:activate-staging', <<<SQL
    select json_build_object(
        'devices', (select json_agg(json_build_array(code, deployment_status, lifecycle, deployment_generation, draft_revision) order by code)
            from public.devices where uuid::text like '00000000-0000-4000-8000-0000000d0f%' or uuid::text like '30000000-%'),
        {$deploymentLogs}
    )::text as left
    SQL);
