<?php

declare(strict_types=1);

/*
 * What a person reads of an organization's data sources (spec 041, T065): the adapter
 * list and each adapter, the device types to build one from, its credentials, the
 * assistant's proposals, poll runs, a webhook source's secrets and deliveries, and the
 * OPC UA connections with the platform's certificate. Run by record-examples.php, in
 * its scope.
 *
 * The fixtures are SQL a test runs again (`adapter-reads.setup`), with ids of their own
 * so the answers name the same rows, and times either fixed or counted from the moment
 * the SQL runs. They are taken away again at the end.
 */

use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

// A certificate of the platform's own for the connection, as the PHP application makes
// one: the answer names its fingerprint and hands it out as PEM and DER.
$certificateKey = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
$certificateRequest = openssl_csr_new(['commonName' => 'iot-os recorded connection'], $certificateKey);
openssl_x509_export(openssl_csr_sign($certificateRequest, null, $certificateKey, 3650, [], 1), $clientPem);

$sealed = static fn (array|string $value): string => Crypt::encryptString(is_array($value) ? (string) json_encode($value) : $value);
$adapterReadsSetup = strtr(<<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        beacon bigint := (select id from public.organizations where slug = 'beacon-labs');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        quiet bigint := (select id from public.devices where code = 'quiet-10');
        moment timestamp := clock_timestamp() at time zone 'UTC';
    begin
        -- Device types: one to build from, one archived (never offered), one in Beacon Labs.
        insert into public.device_profiles (id, uuid, organization_id, code, name, status, revision, created_at, updated_at) values
            (970001, '00000000-0000-4000-8000-0000000ad001', acme, 'flow-meter', 'Flow meter', 'published', 2, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (970002, '00000000-0000-4000-8000-0000000ad003', acme, 'old-meter', 'Old meter', 'archived', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (970003, '00000000-0000-4000-8000-0000000ad081', beacon, 'beacon-meter', 'Beacon meter', 'published', 1, '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (970011, '00000000-0000-4000-8000-0000000ad002', 970001, 2, repeat('d', 64),
                '{"parameters": [{"key": "flow", "uuid": "00000000-0000-4000-8000-0000000ad0a1", "kind": "measured", "unit": "L/min", "label": "Flow", "data_type": "number", "reports_state": true}]}',
                'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (970012, '00000000-0000-4000-8000-0000000ad004', 970002, 1, repeat('e', 64), '{}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00'),
            (970013, '00000000-0000-4000-8000-0000000ad082', 970003, 1, repeat('f', 64), '{}', 'active', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:00:00+00');

        insert into public.device_adapter_tenants (id, uuid, organization_id, listen_port, runtime_token, ingress_admin_password, status, broker_url, created_at, updated_at)
            values (970021, '00000000-0000-4000-8000-0000000ad010', acme, 41901, ':token', ':token', 'ready', 'mqtts://adapters.example.test:41901', '2026-02-01 10:00:00', '2026-02-01 10:00:00');

        -- The OPC UA connections: one encrypted and connected, one a draft.
        insert into public.adapter_connections (id, uuid, organization_id, name, endpoint_url, security_policy, security_mode, identity, secrets, client_certificate,
                client_certificate_expires_at, server_certificate, pending_server_certificate, state, status, refused_points, certificate_notices, created_by, created_at, updated_at) values
            (970031, '00000000-0000-4000-8000-0000000ad060', acme, 'Floor 3 BMS', 'opc.tcp://bms.example.test:4840', 'Basic256Sha256', 'SignAndEncrypt', 'username', ':reader',
                ':pem', '2036-01-01 00:00:00',
                '{"fingerprint": "ab01", "subject": "CN=bms.example.test", "valid_to": "2030-01-01T00:00:00+00:00", "der": "MIIBrecorded"}',
                '{"fingerprint": "cd02", "subject": "CN=bms.example.test", "der": "MIIBrenewed"}', 'connected',
                '{"state": "connected", "since": "2026-02-01T10:00:00+00:00", "points_read": 12, "points_bad": 1, "problems": [{"at": "2026-02-01T09:00:00+00:00", "reason": "timeout"}],
                  "sources": {"00000000-0000-4000-8000-0000000ad050": {"points_read": 12, "points_bad": 1, "checked_at": "2099-01-01T00:00:00+00:00",
                    "minutes": {"2099-01-01T00:00:00+00:00": 5, "2026-01-01T00:00:00+00:00": 3}}}}',
                '[{"adapter_uuid": "00000000-0000-4000-8000-0000000ad050", "source_id": "L03/VAV-1/Bad", "key": "bad", "reason": "BadNodeIdUnknown"},
                  {"adapter_uuid": "00000000-0000-4000-8000-0000000ad0ff", "source_id": "L09/X", "key": "x", "reason": "BadNotReadable"}]',
                '[{"kind": "client_expiring", "days": 20}]', asha, '2026-02-01 10:00:00', '2026-02-01 11:00:00'),
            (970032, '00000000-0000-4000-8000-0000000ad061', acme, 'Annex BMS', 'opc.tcp://annex.example.test:4840', 'None', 'None', 'anonymous', ':empty',
                ':pem', '2036-01-01 00:00:00', null, null, 'draft', null, null, null, asha, '2026-02-02 10:00:00', '2026-02-02 10:00:00'),
            (970033, '00000000-0000-4000-8000-0000000ad062', harbour, 'Harbour BMS', 'opc.tcp://harbour.example.test:4840', 'None', 'None', 'anonymous', ':empty',
                ':pem', '2036-01-01 00:00:00', null, null, 'draft', null, null, null, asha, '2026-02-02 10:00:00', '2026-02-02 10:00:00');

        -- Data sources, one of each kind, each made at a time of its own.
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, draft_revision, code, fixtures, source, secrets,
                applied_revision_uuid, desired_revision_uuid, status, diagnostic, health, created_by, created_at, updated_at, ingest_id, poll_state, adapter_connection_id) values
            (970041, '00000000-0000-4000-8000-0000000ad020', acme, 970011, 'Line meters', 2, 'function decode(input) { return input; }',
                '[{"topic": "meters/1/live", "payload": {"flow": 12}}]', '{"type": "platform", "url": null, "topics": ["meters/+/live"]}', ':adapterPassword',
                '00000000-0000-4000-8000-0000000ad021', '00000000-0000-4000-8000-0000000ad021', 'running', null,
                '{"source_connected": true, "checked_at": "2099-01-01T00:00:00+00:00", "last_message_at": "2026-02-01T10:05:00+00:00"}', asha,
                '2026-02-01 10:00:00', '2026-02-01 10:30:00', null, null, null),
            (970042, '00000000-0000-4000-8000-0000000ad030', acme, 970011, 'Vendor hook', 1, 'function decode(input) { return input; }', '[]',
                '{"type": "webhook", "auth": {"mode": "hmac", "signature_header": "x-signature", "encoding": "hex", "prefix": null, "timestamp_header": null}}', ':adapterPassword',
                null, null, 'draft', null, json_build_object('last_delivery_at', to_char(moment - interval '3 hours', 'YYYY-MM-DD"T"HH24:MI:SS"+00:00"')), asha,
                '2026-02-02 10:00:00', '2026-02-02 10:00:00', 'recordedingest0123456789abcdefgh', null, null),
            (970043, '00000000-0000-4000-8000-0000000ad040', acme, 970011, 'Vendor API', 1, 'function decode(input) { return input; }', '[]',
                '{"type": "poll", "request": {"method": "GET", "url": "https://api.example.test/readings", "query": [], "headers": [], "body": null},
                  "credentials": {"placement": "header", "name": "X-Api-Key"}, "time_format": "iso", "interval_seconds": 300,
                  "page": {"size": null, "size_param": null, "more": "none", "max_pages": 20}, "records": "/data",
                  "cursor": {"kind": "timestamp", "pointer": "/next", "lag_seconds": null}, "initial_lookback_seconds": 3600}', ':apiKey',
                '00000000-0000-4000-8000-0000000ad041', '00000000-0000-4000-8000-0000000ad041', 'paused', null, '{"last_fetch": {"ok": true, "records": 3}}', asha,
                '2026-02-03 10:00:00', '2026-02-03 10:00:00', null,
                '{"state": "polling", "reason": null, "next_run_at": null, "last_run_at": "2026-02-03T10:00:00+00:00", "cursor": {"value": "abc"}}', null),
            (970044, '00000000-0000-4000-8000-0000000ad050', acme, 970011, 'Floor 3 server', 1, '', '[]',
                '{"type": "opcua", "connection_uuid": "00000000-0000-4000-8000-0000000ad060", "point_map": {"rhythm_seconds": 60,
                  "readings": [{"key": "flow"}], "equipment": [{"source_id": "L03/VAV-1", "display_name": "VAV 1"}, {"source_id": "L03/VAV-2", "display_name": "VAV 2"}]}}', ':empty',
                '00000000-0000-4000-8000-0000000ad051', '00000000-0000-4000-8000-0000000ad051', 'running', null,
                '{"source_connected": true, "checked_at": "2026-02-04T10:00:00+00:00"}', asha, '2026-02-04 10:00:00', '2026-02-04 10:00:00', null, null, 970031),
            (970045, '00000000-0000-4000-8000-0000000ad070', harbour, 970011, 'Harbour feed', 1, '', '[]', '{"type": "platform", "url": null, "topics": ["h/+"]}', null,
                null, null, 'draft', null, null, asha, '2026-02-05 10:00:00', '2026-02-05 10:00:00', null, null, null),
            (970046, '00000000-0000-4000-8000-0000000ad080', beacon, 970013, 'Beacon feed', 1, '', '[]', '{"type": "platform", "url": null, "topics": ["b/+"]}', null,
                null, null, 'failed', 'The runtime refused the revision.', null, asha, '2026-02-05 10:00:00', '2026-02-05 10:00:00', null, null, null);

        insert into public.device_adapter_revisions (id, uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, test_result, tested_at, created_by, created_at, updated_at) values
            (970051, '00000000-0000-4000-8000-0000000ad021', 970041, 1, repeat('1', 64), '{"name": "Line meters", "source": {"type": "platform", "url": null, "topics": ["meters/+/live"]}}', ':empty',
                '{"valid": true, "results": [{"passed": true, "output": {"sourceDeviceId": "M-1"}}]}', '2026-02-01 10:10:00', asha, '2026-02-01 10:00:00', '2026-02-01 10:10:00'),
            (970052, '00000000-0000-4000-8000-0000000ad022', 970041, 2, repeat('2', 64), '{"name": "Line meters", "source": {"type": "platform", "url": null, "topics": ["meters/+/live"]}}', ':empty',
                '{"valid": false, "results": [{"passed": false, "error": "flow missing"}]}', '2026-02-01 10:20:00', asha, '2026-02-01 10:15:00', '2026-02-01 10:20:00'),
            (970053, '00000000-0000-4000-8000-0000000ad031', 970042, 1, repeat('3', 64), '{"name": "Vendor hook", "source": {"type": "webhook"}}', ':empty', null, null, asha, '2026-02-02 10:00:00', '2026-02-02 10:00:00'),
            (970054, '00000000-0000-4000-8000-0000000ad041', 970043, 1, repeat('4', 64), '{"name": "Vendor API", "source": {"type": "poll"}}', ':empty',
                '{"valid": true, "results": []}', '2026-02-03 10:00:00', asha, '2026-02-03 10:00:00', '2026-02-03 10:00:00'),
            (970055, '00000000-0000-4000-8000-0000000ad051', 970044, 1, repeat('5', 64), '{"name": "Floor 3 server", "source": {"type": "opcua"}}', ':empty',
                '{"valid": true, "problems": []}', '2026-02-04 10:00:00', asha, '2026-02-04 10:00:00', '2026-02-04 10:00:00'),
            (970056, '00000000-0000-4000-8000-0000000ad071', 970045, 1, repeat('6', 64), '{}', ':empty', null, null, asha, '2026-02-05 10:00:00', '2026-02-05 10:00:00'),
            (970057, '00000000-0000-4000-8000-0000000ad083', 970046, 1, repeat('7', 64), '{}', ':empty', null, null, asha, '2026-02-05 10:00:00', '2026-02-05 10:00:00');

        insert into public.device_adapter_operations (id, uuid, organization_id, device_adapter_id, revision_uuid, action, status, diagnostic, created_by, created_at, updated_at) values
            (970061, '00000000-0000-4000-8000-0000000ad023', acme, 970041, '00000000-0000-4000-8000-0000000ad021', 'deploy', 'applied', null, asha, '2026-02-01 10:11:00', '2026-02-01 10:12:00'),
            (970062, '00000000-0000-4000-8000-0000000ad024', acme, 970041, '00000000-0000-4000-8000-0000000ad021', 'pause', 'failed', 'The runtime is unavailable.', asha, '2026-02-01 10:13:00', '2026-02-01 10:14:00');

        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (970071, '00000000-0000-4000-8000-0000000ad025', acme, 970041, 'M-1', 'src-m1', '{"metrics": [{"name": "flow", "value": 12}]}', '2026-02-01 10:05:00', 'activated', '2026-02-01 10:05:00', '2026-02-01 10:05:00'),
            (970072, '00000000-0000-4000-8000-0000000ad026', acme, 970041, 'M-2', 'src-m2', '{}', '2026-02-01 10:06:00', 'discovered', '2026-02-01 10:06:00', '2026-02-01 10:06:00');
        insert into public.device_installations (id, uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at)
            values (970081, '00000000-0000-4000-8000-0000000ad027', acme, quiet, 970071, '00000000-0000-4000-8000-0000000ad021', 'M-1', '2026-02-01 10:07:00', asha, '2026-02-01 10:07:00', '2026-02-01 10:07:00');

        insert into public.device_adapter_credentials (id, uuid, organization_id, device_adapter_id, name, username, password, revoked_at, created_by, created_at, updated_at) values
            (970091, '00000000-0000-4000-8000-0000000ad028', acme, 970041, 'Gateway A', 'device-recorded-a', ':password', null, asha, '2026-02-01 10:20:00', '2026-02-01 10:20:00'),
            (970092, '00000000-0000-4000-8000-0000000ad029', acme, 970041, 'Gateway B', 'device-recorded-b', ':password', '2026-02-01 10:40:00', asha, '2026-02-01 10:30:00', '2026-02-01 10:40:00'),
            (970093, '00000000-0000-4000-8000-0000000ad02a', acme, 970041, 'Gateway C', 'device-recorded-c', ':password', null, asha, '2026-02-01 10:30:00', '2026-02-01 10:30:00');

        insert into public.device_adapter_proposals (id, uuid, device_adapter_id, conversation_id, user_id, draft_revision, code, summary, evidence, content_hash, status,
                created_at, updated_at, organization_id, kind, name, artifact_uuid, source, fixtures, removed_fixtures) values
            (970101, '00000000-0000-4000-8000-0000000ad02b', 970041, '00000000-0000-4000-8000-0000000ad0c1', asha, 2, 'function decode(input) { return {}; }', 'Read the flow in litres.',
                '{"samples": 1}', repeat('8', 64), 'pending', '2026-02-01 11:00:00', '2026-02-01 11:00:00', null, 'change', null, null, null, '[{"payload": {"flow": 1}}]', '[]'),
            (970102, '00000000-0000-4000-8000-0000000ad02c', 970041, '00000000-0000-4000-8000-0000000ad0c1', asha, 1, null, 'Rename the source.',
                '{}', repeat('9', 64), 'applied', '2026-02-01 11:00:00', '2026-02-01 11:05:00', acme, 'change', 'Line meters', '00000000-0000-4000-8000-0000000ad002',
                '{"type": "platform", "url": null, "topics": ["meters/+/live"]}', null, null),
            (970103, '00000000-0000-4000-8000-0000000ad02d', 970041, '00000000-0000-4000-8000-0000000ad0c2', vik, 2, null, 'Somebody else''s.', '{}', repeat('a', 64), 'pending',
                '2026-02-01 11:00:00', '2026-02-01 11:00:00', acme, 'change', null, null, null, null, null);

        -- A webhook's secrets (one revoked, one expired by nobody now here) and what it received.
        insert into public.device_adapter_webhook_secrets (id, uuid, organization_id, device_adapter_id, label, origin, secret, created_by, last_used_at, expires_at, revoked_at, created_at, updated_at) values
            (970111, '00000000-0000-4000-8000-0000000ad032', acme, 970042, 'Vendor console', 'generated', ':password', asha, '2026-02-02 12:00:00', null, null, '2026-02-02 10:00:00', '2026-02-02 12:00:00'),
            (970112, '00000000-0000-4000-8000-0000000ad033', acme, 970042, 'Old console', 'vendor', ':password', asha, null, null, '2026-02-02 11:00:00', '2026-02-02 10:00:00', '2026-02-02 11:00:00'),
            (970113, '00000000-0000-4000-8000-0000000ad034', acme, 970042, 'Rotated', 'generated', ':password', null, null, '2026-02-03 00:00:00', null, '2026-02-02 10:00:00', '2026-02-02 10:00:00'),
            (970114, '00000000-0000-4000-8000-0000000ad035', acme, 970042, 'Spare', 'generated', ':password', asha, null, '2099-01-01 00:00:00', null, '2026-02-02 09:00:00', '2026-02-02 09:00:00');
        insert into public.device_adapter_deliveries (id, uuid, organization_id, device_adapter_id, kind, reason, source, received_at, source_address, path, content_type, size, delivery_id, error, input, report_id, created_at) values
            (970121, '00000000-0000-4000-8000-0000000ad036', acme, 970042, 'sample', null, 'webhook', moment - interval '2 hours', '192.0.2.10', '/w/recordedingest', 'application/json', 14, 'd-1', null,
                '{"payload": {"flow": 12}}', null, moment - interval '2 hours'),
            (970122, '00000000-0000-4000-8000-0000000ad037', acme, 970042, 'rejected', 'unauthenticated', 'webhook', moment - interval '150 minutes', '192.0.2.11', '/w/recordedingest', 'application/json', 9, null, null,
                null, null, moment - interval '150 minutes'),
            (970123, '00000000-0000-4000-8000-0000000ad038', acme, 970042, 'failed', 'decode_failed', 'webhook', moment - interval '1 day', null, null, null, 3, 'd-2', 'flow is not a number',
                '{"payload": {"flow": "x"}}', 'runtime:recorded', moment - interval '1 day'),
            (970124, '00000000-0000-4000-8000-0000000ad039', acme, 970042, 'sample', null, 'webhook', moment - interval '10 days', null, null, null, 2, null, null, '{}', null, moment - interval '10 days');
        insert into public.device_adapter_outcome_counts (device_adapter_id, organization_id, bucket, outcome, count) values
            (970042, acme, date_trunc('hour', moment - interval '2 hours'), 'accepted', 5),
            (970042, acme, date_trunc('hour', moment - interval '2 hours'), 'decoded', 4),
            (970042, acme, date_trunc('hour', moment - interval '3 days'), 'accepted', 7),
            (970042, acme, date_trunc('hour', moment - interval '30 days'), 'accepted', 100);

        -- A polling source's runs: more than the twenty listed.
        insert into public.device_adapter_poll_runs (id, uuid, organization_id, device_adapter_id, run_id, revision_uuid, started_at, finished_at, outcome, http_status, pages, records,
                published, failed, duplicates, cursor_before, cursor_after, error, next_attempt_at, created_at, updated_at)
            select 970130 + n, ('00000000-0000-4000-8000-0000000ae' || lpad(to_hex(n), 3, '0'))::uuid, acme, 970043, 'run-' || n, '00000000-0000-4000-8000-0000000ad041',
                timestamp '2026-02-03 10:00:00' + n * interval '5 minutes', timestamp '2026-02-03 10:00:30' + n * interval '5 minutes',
                case when n % 5 = 0 then 'retrying' else 'ok' end, case when n % 5 = 0 then 503 else 200 end, 1, n, n, 0, 0, 'c' || (n - 1), 'c' || n,
                case when n % 5 = 0 then 'The vendor API is unavailable.' end, case when n % 5 = 0 then timestamp '2026-02-03 11:00:00' end,
                '2026-02-03 10:00:00', '2026-02-03 10:00:00'
            from generate_series(1, 22) n;

        -- What the data sources discovered (spec 038): the line's sources newest first, one that reported
        -- nothing, one active in Beacon Labs, one seen in the same second as another; the server's
        -- equipment by the names a person reads; and births the line's gateway stored.
        update public.device_adapters set sparkplug_gateway_id = (select id from public.sparkplug_gateways where organization_id = acme and edge_node_id = 'line-1')
            where id = 970041;
        update public.device_adapter_candidates set last_seen_at = moment - interval '1 hour',
                preview = '{"metrics": [{"name": "flow", "value": 12, "datatype": "Double"}, {"name": "noise", "value": 3, "datatype": "Double"}]}'
            where id = 970071;
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (970201, '00000000-0000-4000-8000-0000000ad0c1', acme, 970041, 'M-3', 'src-m3', '{}', '2026-02-01 10:05:00', 'discovered', '2026-02-01 10:05:00', '2026-02-01 10:05:00'),
            (970202, '00000000-0000-4000-8000-0000000ad0c2', acme, 970041, 'M-4', 'src-m4', '{"retained": true, "metrics": [{"name": "flow", "value": 40, "datatype": "Double"}]}',
                '2026-02-01 10:06:00', 'activated', '2026-02-01 10:06:00', '2026-02-01 10:06:00'),
            (970203, '00000000-0000-4000-8000-0000000ad0c3', acme, 970044, 'L03/VAV-1', 'L03/VAV-1', '{}', '2026-02-04 10:01:00', 'discovered', '2026-02-04 10:01:00', '2026-02-04 10:01:00'),
            (970204, '00000000-0000-4000-8000-0000000ad0c4', acme, 970044, 'L03/VAV-9', 'L03/VAV-9', '{}', '2026-02-04 10:02:00', 'discovered', '2026-02-04 10:02:00', '2026-02-04 10:02:00');
        insert into public.device_installations (id, uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at)
            values (970205, '00000000-0000-4000-8000-0000000ad0c5', beacon, (select id from public.devices where organization_id = beacon and code = 'pump-01'), 970202,
                '00000000-0000-4000-8000-0000000ad021', 'M-4', '2026-02-01 10:07:00', asha, '2026-02-01 10:07:00', '2026-02-01 10:07:00');
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, last_seen_at, created_at, updated_at)
            select 970206 + n, ('00000000-0000-4000-8000-0000000ad0d' || n)::uuid, acme, gateway.id, 'src-m' || (n + 1), 'pending', 'online', 1,
                json_build_array(json_build_object('name', 'flow', 'value', 9 + n, 'datatype', 'Double',
                    'timestamp', to_char(moment - interval '5 days', 'YYYY-MM-DD"T"HH24:MI:SS".000Z"'))),
                '2026-02-01 10:00:00', '2026-02-01 10:00:00', '2026-02-01 10:00:00'
            from (select id from public.sparkplug_gateways where organization_id = acme and edge_node_id = 'line-1') gateway, unnest(array[0, 1, 3]) n;
    end
    $$
    SQL, [
    ':token' => $sealed('recorded-adapter-reads-token'),
    ':password' => $sealed('recorded-password-0123456789'),
    ':adapterPassword' => $sealed(['password' => 'recorded-password-0123456789']),
    ':apiKey' => $sealed(['api_key' => 'recorded-api-key']),
    ':reader' => $sealed(['username' => 'reader', 'password' => 'recorded-reader-password']),
    ':empty' => $sealed([]),
    ':pem' => $clientPem,
]);
DB::unprepared($adapterReadsSetup);
$examples['adapter-reads.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $adapterReadsSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$adapterReadsOrder = [];
$adaptersOn('true');
putenv('IOT_WEBHOOK_PUBLIC_URL=https://hooks.example.test');
$_ENV['IOT_WEBHOOK_PUBLIC_URL'] = $_SERVER['IOT_WEBHOOK_PUBLIC_URL'] = 'https://hooks.example.test';

$readsPrefix = '/api/v1/organizations/'.$acme->uuid;
$adapterPaths = [
    'line' => $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad020',
    'hook' => $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad030',
    'api' => $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad040',
    'server' => $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad050',
];
$adapterRead = static function (object $who, string $name, string $path, int $status) use (&$adapterReadsOrder, $expect): void {
    $expect($who->send("adapter-reads.{$name}", 'GET', $path), $status, "adapter-reads.{$name}");
    $adapterReadsOrder[] = "adapter-reads.{$name}";
};

$readsGuest = $browser();
$adapterRead($readsGuest, 'index.guest', $readsPrefix.'/device-adapters', 401);

$readsAsha = $browser();
$readsAsha->signIn('adapter-reads.login.admin', $admin->email);
$adapterRead($readsAsha, 'index', $readsPrefix.'/device-adapters', 200);
$adapterRead($readsAsha, 'profiles', $readsPrefix.'/device-adapter-profiles', 200);
foreach ($adapterPaths as $which => $path) {
    $adapterRead($readsAsha, "show.{$which}", $path, 200);
}
// A data source with no revision at all, one of another organization, one nobody has, and no UUID.
$adapterRead($readsAsha, 'show.no-revision', $readsPrefix.'/device-adapters/'.DB::table('device_adapters')->where('organization_id', $acme->getKey())->where('name', 'Building server')->value('uuid'), 404);
$adapterRead($readsAsha, 'show.elsewhere', $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad070', 404);
$adapterRead($readsAsha, 'show.unknown', $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000adfff', 404);
$adapterRead($readsAsha, 'show.not-a-uuid', $readsPrefix.'/device-adapters/line-meters', 404);
$adapterRead($readsAsha, 'candidates', $adapterPaths['line'].'/candidates', 200);
$adapterRead($readsAsha, 'candidates.server', $adapterPaths['server'].'/candidates', 200);
$adapterRead($readsAsha, 'candidates.none', $adapterPaths['hook'].'/candidates', 200);
$adapterRead($readsAsha, 'candidates.elsewhere', $readsPrefix.'/device-adapters/00000000-0000-4000-8000-0000000ad070/candidates', 404);
// What activating a source would keep: its preview, a stored birth, nothing, a retained preview.
foreach (['m1' => 'ad025', 'm2' => 'ad026', 'm3' => 'ad0c1', 'm4' => 'ad0c2'] as $readsSource => $readsCandidate) {
    $adapterRead($readsAsha, "last-report.{$readsSource}", $adapterPaths['line'].'/candidates/00000000-0000-4000-8000-0000000'.$readsCandidate.'/last-report', 200);
}
$adapterRead($readsAsha, 'last-report.other-adapter', $adapterPaths['server'].'/candidates/00000000-0000-4000-8000-0000000ad025/last-report', 404);
$adapterRead($readsAsha, 'last-report.unknown', $adapterPaths['line'].'/candidates/00000000-0000-4000-8000-0000000adfff/last-report', 404);
$adapterRead($readsAsha, 'last-report.not-a-uuid', $adapterPaths['line'].'/candidates/m-1/last-report', 404);
$adapterRead($readsAsha, 'credentials', $adapterPaths['line'].'/credentials', 200);
$adapterRead($readsAsha, 'credentials.none', $adapterPaths['hook'].'/credentials', 200);
$adapterRead($readsAsha, 'proposals', $adapterPaths['line'].'/proposals', 200);
$adapterRead($readsAsha, 'runs', $adapterPaths['api'].'/poll-runs', 200);
$adapterRead($readsAsha, 'runs.not-polling', $adapterPaths['line'].'/poll-runs', 200);
$adapterRead($readsAsha, 'webhook', $adapterPaths['hook'].'/webhook', 200);
$adapterRead($readsAsha, 'webhook.not-a-webhook', $adapterPaths['line'].'/webhook', 404);
$adapterRead($readsAsha, 'deliveries', $adapterPaths['hook'].'/deliveries', 200);
$adapterRead($readsAsha, 'deliveries.rejected', $adapterPaths['hook'].'/deliveries?kind=rejected', 200);
$adapterRead($readsAsha, 'deliveries.unknown-kind', $adapterPaths['hook'].'/deliveries?kind=bounced', 422);
$adapterRead($readsAsha, 'deliveries.not-a-webhook', $adapterPaths['line'].'/deliveries', 200);
$adapterRead($readsAsha, 'connections', $readsPrefix.'/adapter-connections', 200);
$adapterRead($readsAsha, 'connection', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad060', 200);
$adapterRead($readsAsha, 'connection.draft', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad061', 200);
$adapterRead($readsAsha, 'connection.elsewhere', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad062', 404);
$adapterRead($readsAsha, 'connection.unknown', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000adfff', 404);
$adapterRead($readsAsha, 'certificate.pem', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad060/client-certificate?format=pem', 200);
$adapterRead($readsAsha, 'certificate.der', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad060/client-certificate', 200);
// DER is no text: the recording keeps it as base64, and the test compares that.
// The recorder keeps a body that is not text in `body_base64`; this test reads it from `body`.
$examples['adapter-reads.certificate.der']['response']['body'] = $examples['adapter-reads.certificate.der']['response']['body_base64']
    ?? base64_encode((string) $examples['adapter-reads.certificate.der']['response']['body']);
unset($examples['adapter-reads.certificate.der']['response']['body_base64']);
$adapterRead($readsAsha, 'certificate.unknown-format', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad060/client-certificate?format=crt', 422);
$adapterRead($readsAsha, 'certificate.elsewhere', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad062/client-certificate', 404);

// Vik sees Acme's devices and does nothing more with them; in Beacon Labs Vik manages
// devices without their connections.
$readsVik = $browser();
$readsVik->signIn('adapter-reads.login.viewer', $viewer->email);
$adapterRead($readsVik, 'viewer.index', $readsPrefix.'/device-adapters', 200);
$adapterRead($readsVik, 'viewer.profiles', $readsPrefix.'/device-adapter-profiles', 200);
$adapterRead($readsVik, 'viewer.show', $adapterPaths['line'], 200);
$adapterRead($readsVik, 'viewer.credentials', $adapterPaths['line'].'/credentials', 403);
$adapterRead($readsVik, 'viewer.candidates', $adapterPaths['line'].'/candidates', 200);
$adapterRead($readsVik, 'viewer.last-report', $adapterPaths['line'].'/candidates/00000000-0000-4000-8000-0000000ad025/last-report', 403);
$adapterRead($readsVik, 'viewer.proposals', $adapterPaths['line'].'/proposals', 403);
$adapterRead($readsVik, 'viewer.runs', $adapterPaths['api'].'/poll-runs', 200);
$adapterRead($readsVik, 'viewer.webhook', $adapterPaths['hook'].'/webhook', 200);
$adapterRead($readsVik, 'viewer.deliveries', $adapterPaths['hook'].'/deliveries', 200);
$adapterRead($readsVik, 'viewer.connections', $readsPrefix.'/adapter-connections', 403);
$adapterRead($readsVik, 'viewer.certificate', $readsPrefix.'/adapter-connections/00000000-0000-4000-8000-0000000ad060/client-certificate', 403);
$beaconAdapter = '/api/v1/organizations/'.$beacon->uuid.'/device-adapters/00000000-0000-4000-8000-0000000ad080';
$adapterRead($readsVik, 'manager.index', '/api/v1/organizations/'.$beacon->uuid.'/device-adapters', 200);
$adapterRead($readsVik, 'manager.credentials', $beaconAdapter.'/credentials', 403);
$adapterRead($readsVik, 'manager.proposals', $beaconAdapter.'/proposals', 200);
$adapterRead($readsVik, 'manager.candidates', $beaconAdapter.'/candidates', 200);
$adapterRead($readsVik, 'manager.connections', '/api/v1/organizations/'.$beacon->uuid.'/adapter-connections', 200);

// Nora belongs to no organization of these; Sam is a super administrator who owes a
// second step, and is refused until it is set up.
$readsNora = $browser();
$readsNora->signIn('adapter-reads.login.nobody', $nobody->email);
$adapterRead($readsNora, 'nobody.index', $readsPrefix.'/device-adapters', 403);
$readsSam = $browser();
$readsSam->signIn('adapter-reads.login.super', $super->email);
$adapterRead($readsSam, 'super.index', $readsPrefix.'/device-adapters', 403);

// Where webhooks are not offered, and where adapters are off.
putenv('IOT_WEBHOOK_PUBLIC_URL');
unset($_ENV['IOT_WEBHOOK_PUBLIC_URL'], $_SERVER['IOT_WEBHOOK_PUBLIC_URL']);
$adapterRead($readsAsha, 'no-webhooks.index', $readsPrefix.'/device-adapters', 200);
$adapterRead($readsAsha, 'no-webhooks.show', $adapterPaths['hook'], 200);
$adapterRead($readsAsha, 'no-webhooks.webhook', $adapterPaths['hook'].'/webhook', 200);
$adaptersOn('false');
foreach (['index' => $readsPrefix.'/device-adapters', 'profiles' => $readsPrefix.'/device-adapter-profiles', 'show' => $adapterPaths['line'],
    'connections' => $readsPrefix.'/adapter-connections', 'runs' => $adapterPaths['api'].'/poll-runs', 'webhook' => $adapterPaths['hook'].'/webhook'] as $which => $path) {
    $adapterRead($readsAsha, "off.{$which}", $path, 404);
}
// A delivery's moment counts from when the fixtures were made: any time will do there.
foreach (['index', 'viewer.index', 'no-webhooks.index'] as $readsName) {
    $examples['adapter-reads.'.$readsName]['moments'] = ['data.2.health.last_delivery_at'];
}
foreach (['show.hook', 'no-webhooks.show'] as $readsName) {
    $examples['adapter-reads.'.$readsName]['moments'] = ['data.health.last_delivery_at', 'data.webhook.last_delivery_at'];
}
foreach (['deliveries', 'deliveries.rejected', 'viewer.deliveries'] as $readsName) {
    $examples['adapter-reads.'.$readsName]['moments'] = ['data.*.received_at'];
}

foreach (['candidates', 'viewer.candidates'] as $readsName) {
    $examples['adapter-reads.'.$readsName]['moments'] = ['data.0.last_seen_at'];
}
$examples['adapter-reads.last-report.m1']['moments'] = ['data.observed_at', 'data.readings.0.observed_at'];
foreach (['m2', 'm4'] as $readsSource) {
    $examples['adapter-reads.last-report.'.$readsSource]['moments'] = ['data.observed_at', 'data.readings.0.observed_at'];
}

$examples['adapter-reads.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $adapterReadsOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
$adapterReadsCleanup = <<<'SQL'
    delete from public.device_adapter_outcome_counts where device_adapter_id between 970000 and 979999;
    delete from public.device_adapter_poll_runs where id between 970000 and 979999;
    delete from public.device_adapter_deliveries where id between 970000 and 979999;
    delete from public.device_adapter_webhook_secrets where id between 970000 and 979999;
    delete from public.device_adapter_proposals where id between 970000 and 979999;
    delete from public.device_adapter_credentials where id between 970000 and 979999;
    delete from public.device_installations where id between 970000 and 979999;
    delete from public.device_discovery_candidates where id between 970000 and 979999;
    delete from public.device_adapter_candidates where id between 970000 and 979999;
    delete from public.device_adapter_operations where id between 970000 and 979999;
    delete from public.device_adapter_revisions where id between 970000 and 979999;
    delete from public.device_adapters where id between 970000 and 979999;
    delete from public.adapter_connections where id between 970000 and 979999;
    delete from public.device_adapter_tenants where id between 970000 and 979999;
    delete from public.device_profile_artifacts where id between 970000 and 979999;
    delete from public.device_profiles where id between 970000 and 979999;
    SQL;
DB::unprepared($adapterReadsCleanup);
