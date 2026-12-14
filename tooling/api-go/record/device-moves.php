<?php

declare(strict_types=1);

/*
 * Moving devices to another organization of the billing account (spec 041, Part 13h;
 * spec 031): where a person may move an organization's devices, the review of a move
 * (refusals, blockers, codes, places, history, the dashboards and automations that
 * come along with each choice), and a move as its mover, another member and a
 * stranger see it. Run by record-examples.php, in its scope. The fixtures are SQL a Go
 * test runs again (`device-moves.setup`), and so are the grants made between requests;
 * everything made here goes at the end.
 */

use Illuminate\Support\Facades\DB;
use Spatie\Permission\PermissionRegistrar;

$deviceMovesSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        account bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        vik bigint := (select id from public.users where email = 'viewer@example.test');
        acme_site_type bigint := (select id from public.entity_types where organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and key = 'site');
        acme_member_role bigint := (select id from public.roles where organization_id = (select id from public.organizations where slug = 'acme-manufacturing') and name = 'member');
        move_permission bigint := (select id from public.permissions where name = 'Device.move' and guard_name = 'web');
        p text := '00000000-0000-4000-8000-000000994';
    begin
        -- Two more organizations of the account: one Asha belongs to without moving devices there, one she doesn't.
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at) values
            (994001, (p || '001')::uuid, 'Moves Annex', 'moves-annex-994', account, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994002, (p || '002')::uuid, 'Moves Depot', 'moves-depot-994', account, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.organization_user (organization_id, user_id, created_at, updated_at) values (994001, asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        -- Asha may move devices into Harbour Shop, where she is a moderator.
        insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id) values (move_permission, 'App\Domain\Shared\Models\User', asha, harbour);

        -- Harbour Shop's places: a yard (a site), a cold room in it that takes devices, a roof zone that takes none; a plot of Acme's.
        insert into public.entity_types (id, uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone, carries_location, preset_keys, created_at, updated_at) values
            (994011, (p || '011')::uuid, harbour, 'site', 'Site', true, '[]', '[]', true, true, true, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994012, (p || '012')::uuid, harbour, 'zone994', 'Zone', true, '[]', '[]', false, false, false, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994013, (p || '013')::uuid, harbour, 'room994', 'Room', false, '["site"]', '[]', true, false, false, '[]', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at) values
            (994021, (p || '021')::uuid, harbour, 994011, null, 'Harbour Yard', 'HarbourYard', 0, 'HarbourYard', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994022, (p || '022')::uuid, harbour, 994013, 994021, 'Cold Room', 'ColdRoom', 1, 'HarbourYard/ColdRoom', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994023, (p || '023')::uuid, harbour, 994012, null, 'Roof Zone', 'RoofZone', 0, 'RoofZone', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994024, (p || '024')::uuid, acme, acme_site_type, null, 'Acme Plot', 'AcmePlot', 0, 'AcmePlot', '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.entity_closure (ancestor_id, descendant_id, depth) values
            (994021, 994021, 0), (994022, 994022, 0), (994021, 994022, 1), (994023, 994023, 0), (994024, 994024, 0);

        -- Profiles: a cooler with two versions, the second already copied to Harbour Shop; a gauge whose code Harbour Shop already uses.
        insert into public.device_profiles (id, uuid, organization_id, code, name, category, status, revision, draft_revision, created_at, updated_at) values
            (994031, (p || '031')::uuid, acme, 'cooler-994', 'Cooler 994', 'hvac', 'published', 2, 3, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994035, (p || '035')::uuid, acme, 'gauge-994', 'Gauge 994', 'meters', 'published', 1, 2, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994037, (p || '037')::uuid, harbour, 'cooler-994', 'Cooler 994', 'hvac', 'published', 1, 2, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994039, (p || '039')::uuid, harbour, 'gauge-994', 'Harbour gauge', 'meters', 'draft', 0, 1, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_profile_artifacts (id, uuid, device_profile_id, revision, definition_hash, definition, status, compiled_at, created_at, updated_at) values
            (994032, (p || '032')::uuid, 994031, 1, repeat('1', 64), ('{"profile": {"code": "cooler-994", "name": "Cooler 994", "category": "hvac"}, "parameters": [{"uuid": "' || p || '041", "key": "temp"}, {"uuid": "' || p || '042", "key": "fan"}]}')::jsonb,
                'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994033, (p || '033')::uuid, 994031, 2, repeat('2', 64), ('{"profile": {"code": "cooler-994", "name": "Cooler 994", "category": "hvac"}, "parameters": [{"uuid": "' || p || '041", "key": "temp"}]}')::jsonb,
                'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994036, (p || '036')::uuid, 994035, 1, repeat('3', 64), ('{"profile": {"code": "gauge-994", "name": "Gauge 994", "category": "meters"}, "parameters": [{"uuid": "' || p || '043", "key": "level"}]}')::jsonb,
                'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994038, (p || '038')::uuid, 994037, 1, repeat('4', 64), '{"profile": {"code": "cooler-994", "name": "Cooler 994", "category": "hvac"}, "parameters": []}',
                'active', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_profile_copies (id, source_profile_id, source_artifact_id, target_organization_id, target_profile_id, target_artifact_id, parameter_map, created_at, updated_at) values
            (994040, 994031, 994033, harbour, 994037, 994038, '{}', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');

        -- What brings the messages in: a gateway of Acme's, an onboarding gateway (a directly connected device), an adapter.
        insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at) values
            (994160, (p || '160')::uuid, acme, 'Plant broker 994', 'plant-994', 'plant-994-host', 'plant-994-user', 'sealed', 'ready', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994163, (p || '163')::uuid, acme, 'Onboarding broker 994', 'onboarding-994', 'onboarding-994-host', 'onboarding-994-user', 'sealed', 'ready', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.sparkplug_gateways (id, uuid, organization_id, sparkplug_connection_id, edge_node_id, name, presence, created_at, updated_at) values
            (994161, (p || '161')::uuid, acme, 994160, 'line-994', 'Line gateway 994', 'online', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994162, (p || '162')::uuid, acme, 994163, 'bench-994', 'Bench node 994', 'unseen', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_discovery_candidates (id, uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence, birth_revision, metrics, created_at, updated_at) values
            (994171, (p || '171')::uuid, acme, 994161, 'gauge-src', 'claimed', 'online', 1, '[]', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994172, (p || '172')::uuid, acme, 994162, '', 'claimed', 'unseen', 1, '[]', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_adapters (id, uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, status, created_by, created_at, updated_at) values
            (994151, (p || '151')::uuid, acme, 994032, 'Meter decoder 994', 'export default () => ({})', '[]', '{"type": "platform"}', 'running', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');
        insert into public.device_adapter_candidates (id, uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, status, created_at, updated_at) values
            (994152, (p || '152')::uuid, acme, 994151, 'meter-src', 'meter-994', '{}', '2026-01-10 09:00:00', 'claimed', '2026-01-10 09:00:00', '2026-01-10 09:00:00');

        -- Acme's devices: an adapter-fed meter, a gauge behind the gateway, a directly connected node, an archived one, one
        -- waiting for the runtime, a sensor whose code Harbour Shop uses, one that came from Harbour Shop, one that stays,
        -- one already being moved, and the fan a finished move took.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision,
            draft, device_discovery_candidate_id, applied_configuration_uuid, last_applied_configuration_uuid, created_by, created_at, updated_at) values
            (994101, (p || '101')::uuid, acme, 'meter-994', 'Mover Meter 994', 'active', 'online', 'applied', 2, 3, 0, null, null, (p || '111')::uuid, (p || '111')::uuid, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994102, (p || '102')::uuid, acme, 'gauge-994', 'Mover Gauge 994', 'registered', 'unseen', 'inactive', 4, 0, 0,
                ('{"artifact_uuid": "' || p || '036", "candidate_uuid": "' || p || '171", "birth_revision": 1, "mappings": []}')::jsonb, 994171, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994103, (p || '103')::uuid, acme, 'node-994', 'Bench Node 994', 'registered', 'unseen', 'inactive', 1, 0, 0, null, 994172, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994104, (p || '104')::uuid, acme, 'retired-994', 'Retired 994', 'archived', 'unseen', 'inactive', 1, 0, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994105, (p || '105')::uuid, acme, 'waiting-994', 'Waiting 994', 'active', 'online', 'pending', 1, 2, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994106, (p || '106')::uuid, acme, 'sensor-994', 'Sensor 994', 'registered', 'unseen', 'inactive', 1, 0, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994107, (p || '107')::uuid, acme, 'returned-994', 'Returned 994', 'registered', 'unseen', 'inactive', 1, 0, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994108, (p || '108')::uuid, acme, 'other-994', 'Pump Other 994', 'active', 'online', 'applied', 1, 1, 0, null, null, (p || '118')::uuid, (p || '118')::uuid, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994109, (p || '109')::uuid, acme, 'moving-994', 'Moving Already 994', 'registered', 'unseen', 'inactive', 1, 0, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994110, (p || '110')::uuid, acme, 'fan-994', 'Moved Fan 994', 'archived', 'unseen', 'inactive', 1, 1, 0, null, null, null, null, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.device_configurations (id, uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at) values
            (994111, (p || '111')::uuid, 994101, 994032, 1, repeat('5', 64), ('{"profile_artifact_uuid": "' || p || '032", "source": {"candidate_uuid": null}, "birth_revision": null, "mappings": []}')::jsonb, '2026-01-10 09:00:00+00'),
            (994118, (p || '118')::uuid, 994108, 994033, 1, repeat('6', 64), ('{"profile_artifact_uuid": "' || p || '033", "mappings": []}')::jsonb, '2026-01-10 09:00:00+00');
        insert into public.device_installations (id, uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid, manufacturer_serial, started_at, created_by, created_at, updated_at) values
            (994153, (p || '153')::uuid, acme, 994101, 994152, (p || '154')::uuid, 'SER-994', '2026-01-10 09:00:00', asha, '2026-01-10 09:00:00', '2026-01-10 09:00:00');

        -- Harbour Shop's devices: codes the move must avoid, the returned one's predecessor, the fan's successor.
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision, created_by, created_at, updated_at) values
            (994201, (p || '201')::uuid, harbour, 'sensor-994', 'Harbour Sensor', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994202, (p || '202')::uuid, harbour, 'sensor-994-2', 'Harbour Sensor 2', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994203, (p || '203')::uuid, harbour, 'returned-994', 'Returned 994', 'archived', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-01 09:00:00+00', '2026-01-01 09:00:00+00'),
            (994204, (p || '204')::uuid, harbour, 'fan-994', 'Moved Fan 994', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-02-01 10:05:00+00', '2026-02-01 10:05:00+00');
        insert into public.device_links (id, uuid, predecessor_device_id, successor_device_id, source_organization_id, target_organization_id, cutover_at, history_included, created_at, updated_at) values
            (994331, (p || '331')::uuid, 994203, 994107, harbour, acme, '2026-01-05 09:00:00+00', true, '2026-01-05 09:00:00+00', '2026-01-05 09:00:00+00');

        -- Automations: one on the meter (running, two recipients), one on the meter and the pump, one sending the gauge
        -- commands (running), an archived one; the fan's, moved by the finished move.
        insert into public.automation_workflows (id, uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, deployment_generation, deployment_status,
            desired_deployment_uuid, notification_settings, notification_revision, archived_at, created_at, updated_at) values
            (994401, (p || '401')::uuid, acme, 'Cooler watch 994', 3,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "temp", "device_uuid": "' || p || '101", "configuration_uuid": "' || p || '111", "generation": 3, "parameter_uuid": "' || p || '041"}], "nodes": [{"id": "n1", "type": "source.binding.v1", "config": {"role": "temp"}}], "edges": []}')::json,
                '{}', repeat('a', 64), 2, 'active', (p || '901')::uuid, json_build_object('enabled', true, 'recipient_ids', json_build_array(asha, vik)), 2, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994402, (p || '402')::uuid, acme, 'Pump pair 994', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "a", "device_uuid": "' || p || '101", "configuration_uuid": "' || p || '111", "generation": 3, "parameter_uuid": "' || p || '041"}, {"role": "b", "device_uuid": "' || p || '108", "configuration_uuid": "' || p || '118", "generation": 1, "parameter_uuid": "' || p || '041"}], "nodes": [], "edges": []}')::json,
                '{}', repeat('b', 64), 0, 'inactive', null, null, 0, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994403, (p || '403')::uuid, acme, 'Gauge command 994', 2,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "level", "device_uuid": "' || p || '102", "configuration_uuid": "00000000-0000-0000-0000-000000000000", "generation": 0, "parameter_uuid": "' || p || '043"}], "nodes": [{"id": "c1", "type": "action.command.v1", "config": {}}], "edges": []}')::json,
                '{}', repeat('c', 64), 1, 'active', (p || '903')::uuid, null, 0, null, '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994404, (p || '404')::uuid, acme, 'Old watch 994', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "temp", "device_uuid": "' || p || '101", "configuration_uuid": "' || p || '111", "generation": 3, "parameter_uuid": "' || p || '041"}], "nodes": [], "edges": []}')::json,
                '{}', repeat('d', 64), 0, 'inactive', null, null, 0, '2026-01-11 09:00:00+00', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994405, (p || '405')::uuid, acme, 'Fan watch 994', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "fan", "device_uuid": "' || p || '110", "configuration_uuid": "00000000-0000-0000-0000-000000000000", "generation": 0, "parameter_uuid": "' || p || '042"}], "nodes": [], "edges": []}')::json,
                '{}', repeat('e', 64), 1, 'inactive', null, null, 0, '2026-02-01 10:05:00+00', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994406, (p || '406')::uuid, harbour, 'Fan watch 994', 1,
                ('{"schema_version": "automation-workflow.v2", "bindings": [{"role": "fan", "device_uuid": "' || p || '204", "configuration_uuid": "00000000-0000-0000-0000-000000000000", "generation": 0, "parameter_uuid": "' || p || '042"}], "nodes": [], "edges": []}')::json,
                '{}', repeat('f', 64), 0, 'inactive', null, null, 0, null, '2026-02-01 10:05:00', '2026-02-01 10:05:00');

        -- Dashboards: one on the meter and the gauge, shared three ways; one on the meter and the pump, Vik's; an archived one;
        -- what the finished move kept and moved.
        insert into public.dashboards (id, uuid, organization_id, name, widgets, layouts, created_by, updated_by, revision, access, archived_at, created_at, updated_at) values
            (994501, (p || '501')::uuid, acme, 'Moves board 994', ('[{"id": "p1", "type": "line", "title": "Temperature", "config": {"sources": [{"device_uuid": "' || p || '101", "parameter_uuid": "' || p || '041"}, {"device_uuid": "' || p || '102", "parameter_uuid": "' || p || '043"}]}},'
                || '{"id": "p2", "type": "text", "title": "Notes", "config": {}}, {"id": "p3", "type": "device_health", "title": "Health", "config": {"devices": [{"device_uuid": "' || p || '101"}]}}]')::jsonb,
                '{"lg": [{"i": "p1", "x": 0, "y": 0, "w": 6, "h": 4}, {"i": "p2", "x": 6, "y": 0, "w": 6, "h": 4}, {"i": "p3", "x": 0, "y": 4, "w": 6, "h": 4}]}', asha, asha, 4, 'organization', null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994502, (p || '502')::uuid, acme, 'Plant board 994', ('[{"id": "q1", "type": "stat", "title": "Pump", "config": {"sources": [{"device_uuid": "' || p || '108", "parameter_uuid": "' || p || '041"}]}},'
                || '{"id": "q2", "type": "line", "title": "Mixed", "config": {"sources": [{"device_uuid": "' || p || '101", "parameter_uuid": "' || p || '041"}, {"device_uuid": "' || p || '108", "parameter_uuid": "' || p || '041"}]}},'
                || '{"id": "q3", "type": "alerts", "title": "Cooler alerts", "config": {"workflow_uuid": "' || p || '401"}},'
                || '{"id": "q4", "type": "location", "title": "Map", "config": {"location_device_uuids": ["' || p || '101"], "geofence_uuid": "' || p || '999"}},'
                || '{"id": "q5", "type": "text", "title": "Readme", "config": {}}]')::jsonb,
                '{"lg": [{"i": "q1"}, {"i": "q2"}, {"i": "q3"}, {"i": "q4"}, {"i": "q5"}]}', vik, vik, 2, 'restricted', null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994503, (p || '503')::uuid, acme, 'Old board 994', ('[{"id": "o1", "type": "line", "title": "Old", "config": {"sources": [{"device_uuid": "' || p || '101", "parameter_uuid": "' || p || '041"}]}}]')::jsonb,
                '{}', asha, asha, 1, 'organization', '2026-01-11 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994504, (p || '504')::uuid, acme, 'Kept board 994', '[]', '{}', asha, asha, 1, 'organization', null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994505, (p || '505')::uuid, harbour, 'Moved board 994', '[]', '{}', asha, asha, 1, 'organization', null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.dashboard_shares (id, dashboard_id, role_id, user_id, level, created_at, updated_at) values
            (994511, 994501, acme_member_role, null, 'view', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994512, 994501, null, vik, 'edit', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994513, 994501, null, asha, 'view', '2026-01-10 09:00:00', '2026-01-10 09:00:00'),
            (994514, 994502, null, asha, 'view', '2026-01-10 09:00:00', '2026-01-10 09:00:00');

        -- An application reading the meter, a revoked one; alerts that end with a move and one that stays open for the pump.
        insert into public.integration_applications (id, uuid, organization_id, name, abilities, device_uuids, revoked_at, created_at, updated_at) values
            (994601, (p || '601')::uuid, acme, 'Meter feed 994', '["telemetry:read"]', ('["' || p || '101", "' || p || '108"]')::json, null, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (994602, (p || '602')::uuid, acme, 'Gone feed 994', '["telemetry:read"]', ('["' || p || '101"]')::json, '2026-01-11 09:00:00+00', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00');
        insert into public.automation_deployments (id, uuid, automation_workflow_id, generation, draft_revision, target, definition, definition_hash, status, created_by, created_at, completed_at) values
            (994481, (p || '481')::uuid, 994403, 1, 1, 'active', '{}', 'deployed-994', 'succeeded', asha, '2026-01-12 08:00:00+00', '2026-01-12 08:00:01+00');
        insert into public.automation_alerts (id, uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, kind, subject_device_id, subject_gateway_id, activated_at, cleared_at, created_at, updated_at) values
            (994701, (p || '701')::uuid, acme, null, null, 1, 'device_offline', 994101, null, '2026-01-12 09:00:00+00', null, '2026-01-12 09:00:00+00', '2026-01-12 09:00:00+00'),
            (994702, (p || '702')::uuid, acme, null, null, 1, 'gateway_offline', null, 994161, '2026-01-12 09:00:00+00', null, '2026-01-12 09:00:00+00', '2026-01-12 09:00:00+00'),
            (994703, (p || '703')::uuid, acme, 994403, 994481, 1, 'workflow', null, null, '2026-01-12 09:00:00+00', null, '2026-01-12 09:00:00+00', '2026-01-12 09:00:00+00'),
            (994704, (p || '704')::uuid, acme, null, null, 2, 'device_offline', 994101, null, '2026-01-11 09:00:00+00', '2026-01-11 10:00:00+00', '2026-01-11 09:00:00+00', '2026-01-11 10:00:00+00');
        insert into public.automation_alert_devices (automation_alert_id, device_id) values (994702, 994102), (994702, 994108), (994703, 994102);

        -- A finished move of the fan, with an automation it moved and dashboards it kept and moved; one still stopping.
        insert into public.device_moves (id, uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review,
            confirmed_at, cutover_at, finished_at, created_at, updated_at) values
            (994301, (p || '301')::uuid, (p || '351')::uuid, repeat('a', 64), acme, harbour, account, asha, 'devices', 'completed', '{}',
                '2026-02-01 10:00:00+00', '2026-02-01 10:05:00+00', '2026-02-01 10:06:00+00', '2026-02-01 10:00:00+00', '2026-02-01 10:06:00+00'),
            (994302, (p || '302')::uuid, (p || '352')::uuid, repeat('b', 64), acme, harbour, account, asha, 'devices', 'stopping', '{}',
                '2026-02-02 10:00:00+00', null, null, '2026-02-02 10:00:00+00', '2026-02-02 10:00:00+00');
        insert into public.device_move_devices (id, device_move_id, predecessor_device_id, successor_device_id, name, code, was_active, arrives_active, state, outstanding_key, created_at, updated_at) values
            (994311, 994301, 994110, 994204, 'Moved Fan 994', 'fan-994', true, false, 'moved', null, '2026-02-01 10:00:00+00', '2026-02-01 10:05:00+00'),
            (994312, 994302, 994109, null, 'Moving Already 994', 'moving-994', false, false, 'stopping', 994109, '2026-02-02 10:00:00+00', '2026-02-02 10:00:00+00');
        insert into public.device_move_items (id, device_move_id, kind, source_item_id, uses_only_moving, action, omitted, target_item_id, arrives_running, attention, created_at, updated_at) values
            (994321, 994301, 'automation', 994405, true, 'move', '{}', 994406, false, null, '2026-02-01 10:00:00+00', '2026-02-01 10:05:00+00'),
            (994322, 994301, 'dashboard', 994504, false, 'keep', '{}', null, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:05:00+00'),
            (994323, 994301, 'dashboard', 994505, true, 'move', '{}', 994505, null, null, '2026-02-01 10:00:00+00', '2026-02-01 10:05:00+00');
        update public.automation_workflows set archived_by_move_id = 994301 where id = 994405;
    end
    $$;
    SQL;

DB::unprepared($deviceMovesSetup);
app(PermissionRegistrar::class)->forgetCachedPermissions();
$examples['device-moves.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deviceMovesSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// The people's rate limits start afresh: the review counts on the one counter each has.
foreach ([$admin, $viewer, $nobody] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}

$deviceMovesOrder = [];
$deviceMovesBase = '/api/v1/organizations/'.$acme->uuid;
$deviceMovesUuid = static fn (string $n): string => '00000000-0000-4000-8000-000000994'.$n;
$deviceMovesCall = static function (object $who, string $name, string $method, string $path, ?array $body, int $status) use (&$deviceMovesOrder, &$examples, $expect): void {
    $got = $who->send("device-moves.{$name}", $method, $path, $body);
    if ($got !== $status) {
        fwrite(STDERR, json_encode($examples["device-moves.{$name}"]['response']['body'], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
    }
    $expect($got, $status, "device-moves.{$name}");
    $deviceMovesOrder[] = "device-moves.{$name}";
};
$deviceMovesSql = static function (string $name, string $sql) use (&$examples, &$deviceMovesOrder): void {
    DB::unprepared($sql);
    app(PermissionRegistrar::class)->forgetCachedPermissions();
    $examples["device-moves.{$name}"] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $sql, 'headers' => new stdClass],
        'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
    $deviceMovesOrder[] = "device-moves.{$name}";
};
$deviceMovesGrant = static fn (string $email, string $organization, array $permissions): string => "insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
    select p.id, 'App\\Domain\\Shared\\Models\\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
     where p.guard_name = 'web' and p.name in ('".implode("', '", $permissions)."') and u.email = '{$email}' and o.slug = '{$organization}'";

$deviceMovesAsha = $browser();
$deviceMovesAsha->signIn('device-moves.login', $admin->email);
$deviceMovesVik = $browser();
$deviceMovesVik->signIn('device-moves.login.viewer', $viewer->email);
$deviceMovesNora = $browser();
$deviceMovesNora->signIn('device-moves.login.nobody', $nobody->email);

$deviceMovesPreview = $deviceMovesBase.'/device-moves/preview';
$deviceMovesHarbour = $harbour->uuid;
$deviceMovesMeter = $deviceMovesUuid('101');
$deviceMovesGauge = $deviceMovesUuid('102');

// Where Asha may move Acme's devices: Harbour Shop, not the annex where she may not
// move devices, nor the depot she doesn't belong to; a new organization only once the
// account has room for one.
$deviceMovesCall($deviceMovesAsha, 'targets', 'GET', $deviceMovesBase.'/device-move-targets', null, 200);
$deviceMovesSql('unlimited', "insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, created_at, updated_at)
    select billing_account_id, 'organizations', null, 'recorded example', '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00' from public.organizations where slug = 'acme-manufacturing'");
$deviceMovesCall($deviceMovesAsha, 'targets.new-organization', 'GET', $deviceMovesBase.'/device-move-targets', null, 200);
$deviceMovesCall($deviceMovesAsha, 'targets.harbour', 'GET', '/api/v1/organizations/'.$deviceMovesHarbour.'/device-move-targets', null, 200);
$deviceMovesCall($deviceMovesVik, 'viewer.targets', 'GET', $deviceMovesBase.'/device-move-targets', null, 403);
$deviceMovesCall($deviceMovesNora, 'nobody.targets', 'GET', $deviceMovesBase.'/device-move-targets', null, 403);

// What a review must be sent.
$deviceMovesCall($deviceMovesAsha, 'preview.empty', 'POST', $deviceMovesPreview, [], 422);
$deviceMovesCall($deviceMovesAsha, 'preview.too-many', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour,
    'device_uuids' => array_map(static fn (int $i): string => sprintf('00000000-0000-4000-8000-%012d', 995000 + $i), range(1, 101))], 422);
$deviceMovesCall($deviceMovesAsha, 'preview.invalid', 'POST', $deviceMovesPreview, ['target_organization_uuid' => 'nope', 'device_uuids' => [$deviceMovesMeter, $deviceMovesMeter, 'x'],
    'devices' => [['uuid' => $deviceMovesMeter, 'colour' => 'red'], ['uuid' => 'bad', 'code' => 'bad code!', 'name' => 123, 'site_uuid' => 'here']],
    'items' => [['kind' => 'widget', 'uuid' => 'x', 'action' => 'drop'], 'loose'], 'include_history' => 'maybe', 'turn_on_automations' => 'yes'], 422);
$deviceMovesCall($deviceMovesAsha, 'preview.types', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => 'all', 'devices' => 'none', 'items' => 'some'], 422);
// Where the devices may not go.
foreach ([
    'other-account' => $beacon->uuid,
    'not-member' => $deviceMovesUuid('002'),
    'same' => $acme->uuid,
    'unknown' => $deviceMovesUuid('998'),
] as $case => $target) {
    $deviceMovesCall($deviceMovesAsha, "preview.{$case}", 'POST', $deviceMovesPreview, ['target_organization_uuid' => $target, 'device_uuids' => [$deviceMovesMeter]], 404);
}
$deviceMovesCall($deviceMovesAsha, 'preview.no-permission', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesUuid('001'), 'device_uuids' => [$deviceMovesMeter]], 403);
$deviceMovesCall($deviceMovesAsha, 'preview.unknown-device', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesUuid('201')]], 404);
$deviceMovesCall($deviceMovesVik, 'viewer.preview', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter]], 403);
// Where the successors would go.
$deviceMovesCall($deviceMovesAsha, 'preview.override-outside', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter],
    'devices' => [['uuid' => $deviceMovesGauge], ['uuid' => $deviceMovesMeter, 'site_uuid' => $deviceMovesUuid('021'), 'entity_uuid' => $deviceMovesUuid('022')]]], 422);
$deviceMovesCall($deviceMovesAsha, 'preview.override-places', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge, $deviceMovesUuid('108')],
    'devices' => [['uuid' => $deviceMovesMeter, 'site_uuid' => $deviceMovesUuid('024')], ['uuid' => $deviceMovesGauge, 'entity_uuid' => $deviceMovesUuid('023')], ['uuid' => $deviceMovesUuid('108'), 'entity_uuid' => $deviceMovesUuid('997')]]], 422);

// Reviews: the meter alone; the meter and the gauge with choices and the history; what
// blocks a move; codes taken in Harbour Shop and a device returning there; places.
$deviceMovesCall($deviceMovesAsha, 'preview', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter]], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.pair', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesGauge, $deviceMovesMeter], 'include_history' => true,
    'items' => [['kind' => 'dashboard', 'uuid' => $deviceMovesUuid('501'), 'action' => 'archive'], ['kind' => 'dashboard', 'uuid' => $deviceMovesUuid('502'), 'action' => 'keep'],
        ['kind' => 'automation', 'uuid' => $deviceMovesUuid('401'), 'action' => 'archive'], ['kind' => 'automation', 'uuid' => $deviceMovesUuid('403'), 'action' => 'move'],
        ['kind' => 'automation', 'uuid' => $deviceMovesUuid('499'), 'action' => 'move']]], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.blocked', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour,
    'device_uuids' => [$deviceMovesUuid('103'), $deviceMovesUuid('104'), $deviceMovesUuid('105'), $deviceMovesUuid('109'), $deviceMovesUuid('106')],
    'devices' => [['uuid' => $deviceMovesUuid('104'), 'code' => 'shared-994'], ['uuid' => $deviceMovesUuid('105'), 'code' => 'SHARED-994'], ['uuid' => $deviceMovesUuid('106'), 'code' => 'sensor-994']]], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.codes', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesUuid('106'), $deviceMovesUuid('107')], 'include_history' => '1'], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.places', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge],
    'devices' => [['uuid' => $deviceMovesMeter, 'site_uuid' => $deviceMovesUuid('021'), 'name' => '  Renamed meter  '], ['uuid' => $deviceMovesGauge, 'entity_uuid' => $deviceMovesUuid('022'), 'code' => 'gauge-new', 'site_uuid' => null]],
    'include_history' => false], 200);

// A move as each person sees it, while automations are off in Harbour Shop.
$deviceMovesMove = $deviceMovesBase.'/device-moves/'.$deviceMovesUuid('301');
$deviceMovesCall($deviceMovesAsha, 'show', 'GET', $deviceMovesMove, null, 200);
$deviceMovesCall($deviceMovesAsha, 'show.stopping', 'GET', $deviceMovesBase.'/device-moves/'.$deviceMovesUuid('302'), null, 200);
$deviceMovesCall($deviceMovesAsha, 'show.harbour', 'GET', '/api/v1/organizations/'.$deviceMovesHarbour.'/device-moves/'.$deviceMovesUuid('301'), null, 200);
$deviceMovesCall($deviceMovesAsha, 'show.unknown', 'GET', $deviceMovesBase.'/device-moves/'.$deviceMovesUuid('399'), null, 404);
$deviceMovesCall($deviceMovesVik, 'viewer.show.other-side', 'GET', '/api/v1/organizations/'.$beacon->uuid.'/device-moves/'.$deviceMovesUuid('301'), null, 404);
$deviceMovesCall($deviceMovesVik, 'viewer.show', 'GET', $deviceMovesMove, null, 403);
$deviceMovesCall($deviceMovesNora, 'nobody.show', 'GET', $deviceMovesMove, null, 403);
$deviceMovesSql('viewer-moves', $deviceMovesGrant('viewer@example.test', 'acme-manufacturing', ['Device.move']));
$deviceMovesCall($deviceMovesVik, 'viewer.show.permitted', 'GET', $deviceMovesMove, null, 200);

// Asha may now activate devices and manage and turn on automations in Harbour Shop,
// where automations are still off: she may turn them on with the move, or not.
$deviceMovesSql('grants', $deviceMovesGrant('admin@example.test', 'harbour-shop', ['Device.activate', 'Workflow.manage', 'Workflow.activate']));
$deviceMovesCall($deviceMovesAsha, 'preview.turn-on', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge], 'turn_on_automations' => true], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.automations-off', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge]], 200);
// Automations on there: everything on the meter, the gauge and the pump moves.
$deviceMovesSql('automations-on', "insert into public.automation_settings (organization_id, enabled, stopped, revision)
    select id, true, false, 1 from public.organizations where slug = 'harbour-shop' on conflict (organization_id) do update set enabled = true");
$deviceMovesCall($deviceMovesAsha, 'preview.automations-on', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge, $deviceMovesUuid('108')]], 200);
$deviceMovesCall($deviceMovesAsha, 'preview.chosen', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter, $deviceMovesGauge, $deviceMovesUuid('108')],
    'items' => [['kind' => 'automation', 'uuid' => $deviceMovesUuid('401'), 'action' => 'keep'], ['kind' => 'dashboard', 'uuid' => $deviceMovesUuid('502'), 'action' => 'archive'],
        ['kind' => 'automation', 'uuid' => $deviceMovesUuid('402'), 'action' => 'archive']]], 200);
$deviceMovesSql('stopped', "update public.automation_settings set stopped = true where organization_id = (select id from public.organizations where slug = 'harbour-shop')");
$deviceMovesCall($deviceMovesAsha, 'preview.stopped', 'POST', $deviceMovesPreview, ['target_organization_uuid' => $deviceMovesHarbour, 'device_uuids' => [$deviceMovesMeter]], 200);
$deviceMovesCall($deviceMovesAsha, 'show.later', 'GET', $deviceMovesMove, null, 200);

$examples['device-moves.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $deviceMovesOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there: nothing here changed a row the setup didn't make.
$app = $boot();
DB::unprepared(<<<'SQL'
    delete from public.automation_settings where organization_id = (select id from public.organizations where slug = 'harbour-shop');
    delete from public.billing_allowance_overrides where kind = 'organizations' and note = 'recorded example'
        and billing_account_id = (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
    delete from public.model_has_permissions where organization_id in (select id from public.organizations where slug in ('harbour-shop', 'acme-manufacturing'))
        and model_type = 'App\Domain\Shared\Models\User'
        and ((model_id = (select id from public.users where email = 'admin@example.test') and organization_id = (select id from public.organizations where slug = 'harbour-shop')
              and permission_id in (select id from public.permissions where guard_name = 'web' and name in ('Device.move', 'Device.activate', 'Workflow.manage', 'Workflow.activate')))
          or (model_id = (select id from public.users where email = 'viewer@example.test') and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')
              and permission_id = (select id from public.permissions where name = 'Device.move' and guard_name = 'web')));
    delete from public.device_move_items where id between 994321 and 994323;
    delete from public.device_move_devices where id between 994311 and 994312;
    update public.automation_workflows set archived_by_move_id = null where id = 994405;
    delete from public.device_moves where id between 994301 and 994302;
    delete from public.automation_alert_devices where automation_alert_id between 994701 and 994704;
    delete from public.automation_alerts where id between 994701 and 994704;
    delete from public.automation_deployments where id = 994481;
    delete from public.integration_applications where id between 994601 and 994602;
    delete from public.dashboard_shares where id between 994511 and 994514;
    delete from public.dashboards where id between 994501 and 994505;
    delete from public.automation_workflows where id between 994401 and 994406;
    delete from public.device_links where id = 994331;
    delete from public.device_installations where id = 994153;
    delete from public.device_configurations where id in (994111, 994118);
    delete from public.devices where id between 994101 and 994110 or id between 994201 and 994204;
    delete from public.device_adapter_candidates where id = 994152;
    delete from public.device_adapters where id = 994151;
    delete from public.device_discovery_candidates where id between 994171 and 994172;
    delete from public.sparkplug_gateways where id between 994161 and 994162;
    delete from public.sparkplug_connections where id in (994160, 994163);
    delete from public.device_profile_copies where id = 994040;
    delete from public.device_profile_artifacts where id between 994032 and 994038;
    delete from public.device_profiles where id between 994031 and 994039;
    delete from public.entity_closure where descendant_id between 994021 and 994024;
    delete from public.entities where id between 994021 and 994024;
    delete from public.entity_types where id between 994011 and 994013;
    delete from public.organization_user where organization_id in (994001, 994002);
    delete from public.organizations where id in (994001, 994002);
    SQL);
foreach ([$admin, $viewer, $nobody] as $person) {
    DB::table('cache')->where('key', 'like', '%'.sha1((string) $person->getKey()).'%')->delete();
}
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();
app(PermissionRegistrar::class)->forgetCachedPermissions();
