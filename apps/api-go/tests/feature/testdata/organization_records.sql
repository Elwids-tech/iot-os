-- One record of every kind an operation's path names, in one organization, for
-- organization_isolation_test.go. {org} is the organization's id, {n} a number of the set's
-- own, {mark} the text its names carry, {person} the email address of who made them,
-- {sealed} an empty JSON object as the application encrypts it, {file} a file on its disk,
-- and every other name in braces a UUID.
do $$
declare
	org bigint := {org};
	person bigint := (select id from public.users where email = '{person}');
	i_profile bigint; i_artifact bigint; i_device bigint; i_configuration bigint; i_connection bigint; i_gateway bigint; i_workflow bigint; i_deployment bigint; i_alert bigint;
	i_application bigint; i_webhook bigint; i_event bigint; i_ticket bigint; i_message bigint; i_adapter bigint; i_type bigint; i_site bigint; i_entity bigint; i_grouptype bigint;
	i_geofence bigint; i_location bigint; i_batch bigint; i_review bigint; i_sequence bigint;
begin
	insert into public.users (id, name, email, password, created_at, updated_at) values ({n}, '{mark} member', 'member-{n}@example.test', 'x', now(), now());
	insert into public.organization_user (organization_id, user_id) values (org, {n});

	insert into public.device_profiles (uuid, organization_id, code, name, revision, created_at, updated_at) values ({profile}, org, 'isolation-{n}', '{mark} profile', 1, now(), now()) returning id into i_profile;
	insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at, created_at, updated_at)
		values ({artifact}, i_profile, 1, repeat('a', 64), '{"parameters":[],"name":"{mark}"}', now(), now(), now()) returning id into i_artifact;
	insert into public.profile_parameter_groups (uuid, device_profile_id, code, label, created_at, updated_at) values ({group}, i_profile, 'readings', '{mark} group', now(), now());
	insert into public.profile_parameters (uuid, device_profile_id, key, label, kind, data_type, created_at, updated_at) values ({parameter}, i_profile, 'level', '{mark} level', 'telemetry', 'float', now(), now());
	insert into public.transport_bindings (uuid, device_profile_id, adapter_key, name, created_at, updated_at) values ({binding}, i_profile, 'sparkplug-b', '{mark} binding', now(), now());
	insert into public.device_profile_migrations (uuid, organization_id, device_profile_id, device_profile_artifact_id, target_revision, from_revisions, request_hash, created_by, created_at, updated_at)
		values ({migration}, org, i_profile, i_artifact, 1, '[]', repeat('a', 64), person, now(), now());

	insert into public.devices (uuid, organization_id, code, name, deployment_generation, created_at, updated_at) values ({device}, org, 'isolation-{n}', '{mark} device', 1, now(), now()) returning id into i_device;
	insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
		values ({configuration}, i_device, i_artifact, 1, repeat('a', 64), '{"parameters":[],"profile_canonical_json":"{\"parameters\":[]}","mappings":[]}', now()) returning id into i_configuration;
	update public.devices set applied_configuration_uuid = {configuration} where id = i_device;
	insert into public.overrides (uuid, organization_id, device_id, parameter_uuid, parameter_key, value, automatic, started_at, released_at, ended, created_at, updated_at)
		values ({override}, org, i_device, {parameter}, 'level', '1', '0', now(), now(), 'released', now(), now());
	insert into public.device_commands (uuid, device_id, device_configuration_id, parameter_uuid, idempotency_key, value, created_by, expires_at, created_at, updated_at)
		values ({command}, i_device, i_configuration, {parameter}, {key}, '1', person, now() + interval '5 minutes', now(), now());
	insert into public.device_operations (uuid, device_id, target_state, kind, expected_generation, generation, created_at) values ({operation}, i_device, 'active', 'activate', 0, 1, now());
	insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
		values ({connection}, org, '{mark} connection', 'isolation-{n}', 'isolation-{n}', 'isolation-{n}', '{sealed}', now(), now()) returning id into i_connection;
	insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, edge_node_id, name, created_at, updated_at)
		values ({gateway}, org, i_connection, 'edge', '{mark} gateway', now(), now()) returning id into i_gateway;
	insert into public.device_onboardings (uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id, mode, source_device_id, request_hash, created_at, updated_at)
		values ({onboarded}, org, i_device, i_gateway, i_artifact, 'device', '{mark}', repeat('a', 64), now(), now());
	insert into public.device_discovery_candidates (uuid, organization_id, sparkplug_gateway_id, source_device_id, metrics, created_at, updated_at) values ({discovered}, org, i_gateway, '{mark}', '[]', now(), now());
	insert into public.device_bulk_onboardings (uuid, organization_id, sparkplug_gateway_id, device_profile_artifact_id, name_pattern, request_hash, created_by, created_at, updated_at)
		values ({onboarding}, org, i_gateway, i_artifact, '{mark}', repeat('a', 64), person, now(), now());

	insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, created_at, updated_at)
		values ({workflow}, org, '{mark} automation', '{"schema_version":"automation-workflow.v2","nodes":[],"edges":[]}', '{"schema_version":"automation-workflow.v2","nodes":[],"edges":[]}', repeat('a', 64), now(), now()) returning id into i_workflow;
	insert into public.automation_deployments (uuid, automation_workflow_id, generation, draft_revision, target, definition, created_at)
		values ({deployment}, i_workflow, 1, 1, 'active', json_build_object('binding', json_build_object('device_uuid', {device})), now()) returning id into i_deployment;
	insert into public.automation_scenarios (uuid, automation_workflow_id, name, revision, draft_revision, definition, created_at, updated_at) values ({scenario}, i_workflow, '{mark} scenario', 1, 1, '{}', now(), now());
	insert into public.automation_alerts (uuid, organization_id, automation_workflow_id, automation_deployment_id, episode, activated_at, created_at, updated_at)
		values ({alert}, org, i_workflow, i_deployment, 1, now(), now(), now()) returning id into i_alert;
	insert into public.automation_alert_deliveries (uuid, automation_alert_id, recipient_id, type, status, created_at, updated_at) values ({delivery}, i_alert, person, 'activated', 'failed', now(), now());
	insert into public.notifications (id, type, notifiable_type, notifiable_id, data, created_at, updated_at)
		select {notification}, 'alert', 'App\Domain\Shared\Models\User', person, json_build_object('organization_uuid', uuid, 'alert_uuid', {alert}, 'episode', 1, 'transition', 'activated',
			'occurred_at', now(), 'workflow_uuid', {workflow}, 'workflow_name', '{mark} automation'), now(), now() from public.organizations where id = org;
	insert into public.dashboards (uuid, organization_id, name, created_by, created_at, updated_at) values ({dashboard}, org, '{mark} dashboard', person, now(), now());
	insert into public.dashboard_revisions (dashboard_id, revision, name, widgets, layouts, tags, created_at, updated_at)
		select id, 1, name, widgets, layouts, tags, now(), now() from public.dashboards where uuid = {dashboard};
	insert into public.reports (uuid, organization_id, title, definition, created_by, created_at, updated_at)
		select {report}, org, '{mark} report', json_build_object('title', '{mark} report', 'subtitle', null, 'audience', null, 'timezone', 'UTC', 'period', json_build_object('unit', 'month', 'comparison', 'none'),
			'measures', json_build_array(json_build_object('id', 'level', 'name', '{mark} level', 'readings', json_build_array(json_build_object('device_uuid', {device}, 'parameter_uuid', {parameter})), 'limit', null, 'price', null)), 'groups', '[]'::json, 'targets', '[]'::json, 'pages', '[{"id":"about","component":"about"}]'::json), person, now(), now();
	insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, texts, created_by, created_at, updated_at)
		select {edition}, id, org, '2026-11-01', '2026-11-30', 'UTC', '{"about":{"body":{"text":"{mark} text","by":"person","based_on":null,"unmatched":[]}}}', person, now(), now() from public.reports where uuid = {report};
	insert into public.report_recipients (report_id, email, added_by, created_at) select id, '{mark}@example.com', person, now() from public.reports where uuid = {report};
	insert into public.report_revisions (report_id, revision, definition, edition_id, texts, created_by, created_at)
		select r.id, 1, r.definition, e.id, e.texts, person, now() from public.reports r join public.report_editions e on e.report_id = r.id where r.uuid = {report};
	insert into public.report_calculations (id, organization_id, user_id, definition, starts_on, ends_on, timezone, counted_until, status, texts, created_at)
		select {calculation}, org, person, r.definition, '2026-11-01', '2026-11-30', 'UTC', now(), 'ready', e.texts, now() from public.reports r join public.report_editions e on e.report_id = r.id where r.uuid = {report};
	insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, kind, definition, created_at, updated_at) values ({set}, org, i_profile, {parameter}, 'numeric', '{"ranges":[{"from":10,"to":null,"label":"High","level":"warning","alert":false}]}', now(), now());
	insert into public.connectivity_mutes (uuid, organization_id, target_type, target_id, until, reason, created_by, created_at, updated_at) values ({mute}, org, 'device', i_device, now() + interval '30 days', '{mark} mute', person, now(), now());

	insert into public.oauth_clients (id, name, redirect_uris, grant_types, revoked, created_at, updated_at) values ({client}, '{mark} client', '[]', '[]', false, now(), now());
	insert into public.oauth_clients (id, name, secret, redirect_uris, grant_types, revoked, created_at, updated_at) values ({signInClient}, '{mark} sign-in', 'x', '["https://app.example.test/callback"]', '["authorization_code"]', false, now(), now());
	insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, created_at, updated_at) values ({signIn}, org, '{mark} sign-in', {signInClient}, now(), now());
	insert into public.integration_applications (uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
		values ({application}, org, '{mark} application', '[]', to_json(array[{device}]), now(), now()) returning id into i_application;
	insert into public.integration_webhooks (uuid, integration_application_id, url, secret, grant_revision, created_at, updated_at)
		values ({webhook}, i_application, 'https://hooks.example.test/{mark}', '{sealed}', 1, now(), now()) returning id into i_webhook;
	insert into public.integration_streams as stream (organization_id, sequence) values (org, 1)
		on conflict (organization_id) do update set sequence = stream.sequence + 1 returning sequence into i_sequence;
	insert into public.integration_events (uuid, organization_id, sequence, device_uuid, resource_uuid, type, snapshot, occurred_at, recorded_at)
		values ({event}, org, i_sequence, {device}, {command}, 'command.status.v1', json_build_object('command_uuid', {command}, 'device_uuid', {device}, 'parameter_uuid', {parameter},
			'value', 1, 'status', 'failed', 'diagnostic', '{mark}', 'reason', null, 'application_uuid', null), now(), now()) returning id into i_event;
	insert into public.integration_webhook_deliveries (uuid, integration_webhook_id, integration_event_id, webhook_revision, body, status, next_attempt_at, expires_at, created_at, updated_at)
		values ({hookDelivery}, i_webhook, i_event, 1, '{}', 'failed', now(), now() + interval '1 day', now(), now());

	insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, last_activity_at, last_public_activity_at, created_at, updated_at)
		values ({ticket}, org, person, {ticket}, 'bug', '{mark} ticket', now(), now(), now(), now()) returning id into i_ticket;
	insert into public.support_ticket_messages (uuid, ticket_id, author_id, body, client_id, created_at) values ({message}, i_ticket, person, '{mark} message', {ticket}, now()) returning id into i_message;
	insert into public.support_ticket_participants (ticket_id, user_id, created_at) values (i_ticket, {n}, now());
	insert into public.support_ticket_attachments (uuid, ticket_id, message_id, name, mime, size, path, created_at) values ({attachment}, i_ticket, i_message, '{mark}.txt', 'text/plain', 1, '{file}', now());

	insert into public.device_adapters (uuid, organization_id, device_profile_artifact_id, name, code, fixtures, source, created_by, created_at, updated_at)
		values ({adapter}, org, i_artifact, '{mark} adapter', '', '[]', '{"type":"webhook","auth":{"mode":"header","header":"X-Token"}}', person, now(), now()) returning id into i_adapter;
	insert into public.device_adapter_revisions (uuid, device_adapter_id, revision, content_hash, definition, secret_snapshot, created_by, created_at, updated_at)
		values ({revision}, i_adapter, 1, repeat('a', 64), '{"source":{"type":"webhook"}}', '{sealed}', person, now(), now());
	insert into public.device_adapter_webhook_secrets (uuid, organization_id, device_adapter_id, label, origin, secret, created_at, updated_at) values ({secret}, org, i_adapter, '{mark} secret', 'generated', '{sealed}', now(), now());
	insert into public.device_adapter_credentials (uuid, organization_id, device_adapter_id, name, username, password, created_by, created_at, updated_at)
		values ({credential}, org, i_adapter, '{mark} credential', 'isolation-{n}', '{sealed}', person, now(), now());
	insert into public.device_adapter_candidates (uuid, organization_id, device_adapter_id, source_device_id, sparkplug_device_id, preview, last_seen_at, created_at, updated_at)
		values ({candidate}, org, i_adapter, '{mark}', 'isolation', '{}', now(), now(), now());
	insert into public.adapter_connections (uuid, organization_id, name, endpoint_url, secrets, client_certificate, client_certificate_expires_at, created_at, updated_at)
		values ({server}, org, '{mark} server {n}', 'opc.tcp://192.0.2.1:4840', '{sealed}', '', now() + interval '1 year', now(), now());

	insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at) values ({conversation}, org, person, '{mark} conversation', 'onboarding', now(), now());
	insert into public.assistant_subjects (id, conversation_id, kind, device_adapter_id, last_used_at, created_at, updated_at) values ({conversation}, {conversation}, 'onboarding', i_adapter, now(), now(), now());
	insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, created_at, updated_at) values ({source}, {conversation}, '{mark}.txt', 'text/plain', '{file}', 1, repeat('a', 64), now(), now());
	insert into public.assistant_runs (id, conversation_id, request_id, status, prompt, created_at, updated_at) values ({run}, {conversation}, {run}, 'completed', '{mark}', now(), now());
	insert into public.assistant_proposals (id, conversation_id, section, summary, content_hash, changes, before, created_at, updated_at) values ({proposal}, {conversation}, 'profile', '{mark}', repeat('a', 64), '[]', '[]', now(), now());
	insert into public.device_adapter_proposals (uuid, device_adapter_id, conversation_id, user_id, draft_revision, code, summary, evidence, content_hash, organization_id, created_at, updated_at)
		values ({adapterProposal}, i_adapter, {conversation}, person, 1, '', '{mark}', '[]', repeat('a', 64), org, now(), now());

	insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, preset_keys, created_at, updated_at)
		values ({type}, org, 'isolation_{n}', '{mark} type {n}', true, '[]', '["site"]', true, '[]', now(), now()) returning id into i_grouptype;
	select id into i_type from public.entity_types where organization_id = org and key = 'site';
	if i_type is null then
		insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, carries_timezone, carries_location, preset_keys, created_at, updated_at)
			values (gen_random_uuid(), org, 'site', 'Site', true, '[]', '[]', true, true, true, '[]', now(), now()) returning id into i_type;
	end if;
	insert into public.entities (uuid, organization_id, entity_type_id, name, path_name, depth, path, timezone, created_at, updated_at) values ({site}, org, i_type, '{mark} site {n}', '{mark} site {n}', 0, '/', 'UTC', now(), now()) returning id into i_site;
	insert into public.entities (uuid, organization_id, entity_type_id, name, path_name, depth, path, created_at, updated_at) values ({memberGroup}, org, i_grouptype, '{mark} group {n}', '{mark} group {n}', 0, '/', now(), now()) returning id into i_entity;
	update public.entities set path = '/' || id || '/' where id in (i_site, i_entity);
	update public.devices set entity_id = i_site where id = i_device;
	insert into public.entity_dashboards (entity_id, dashboard_id, created_at) select e.id, d.id, now() from public.entities e, public.dashboards d where e.uuid in ({site}, {memberGroup}) and d.uuid = {dashboard};
	insert into public.entity_closure (ancestor_id, descendant_id, depth) values (i_site, i_site, 0), (i_entity, i_entity, 0);
	insert into public.entity_memberships (organization_id, member_id, group_id, group_type_id, started_at) values (org, i_site, i_entity, i_grouptype, now());

	insert into public.geofences (uuid, organization_id, name, geometry, created_at, updated_at) values ({geofence}, org, '{mark} geofence', '{"type":"Polygon","coordinates":[[[-114.01,50.99],[-113.99,50.99],[-113.99,51.01],[-114.01,50.99]]]}', now(), now()) returning id into i_geofence;
	insert into public.device_location_bindings (uuid, organization_id, device_id, configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid, updated_by, created_at, updated_at)
		values ({location}, org, i_device, {configuration}, 1, {parameter}, {parameter}, person, now(), now()) returning id into i_location;
	insert into public.geofence_assignments (uuid, organization_id, geofence_id, device_location_binding_id, automation_workflow_id, policy, desired_geofence_revision, created_at, updated_at)
		values ({assignment}, org, i_geofence, i_location, i_workflow, '{"outside_for_seconds":60,"max_gap_seconds":120,"minimum_samples":2,"uncertainty_metres":25}', 1, now(), now());
	insert into public.geofence_activation_batches (uuid, organization_id, geofence_id, geofence_revision, request_hash, created_at, updated_at) values ({batch}, org, i_geofence, 1, repeat('a', 64), now(), now()) returning id into i_batch;
	insert into public.geofence_activation_items (id, geofence_activation_batch_id, assignment_uuid, device_uuid, operation_uuid, status, created_at, updated_at)
		values ({n}, i_batch, {assignment}, {device}, {assignment}, 'failed', now(), now());

	insert into public.agent_connections (uuid, user_id, organization_id, oauth_client_id, access_level, expires_at, created_at, updated_at) values ({agent}, person, org, {client}, 'read', now() + interval '1 year', now(), now());
	insert into public.agent_proposal_groups (uuid, organization_id, user_id, title, created_at, updated_at) values ({review}, org, person, '{mark} review', now(), now()) returning id into i_review;
	insert into public.agent_proposals (uuid, agent_proposal_group_id, kind, summary, payload, content_hash, expires_at, created_at, updated_at)
		values ({reviewProposal}, i_review, 'dashboard', '{mark} proposal', '{"name":"{mark} proposal"}', repeat('a', 64), now() + interval '1 year', now(), now());

	insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, expires_at, created_at, updated_at) values ({invitation}, org, '{mark}-{n}@example.test', '[]', md5('{n}') || md5('{n}'), now() + interval '1 year', now(), now());
	insert into public.device_moves (uuid, operation_uuid, request_hash, source_organization_id, target_organization_id, billing_account_id, mover_id, origin, status, review, confirmed_at, created_at, updated_at)
		select {move}, {move}, repeat('a', 64), org, org, billing_account_id, person, 'devices', 'completed', '{}', now(), now(), now() from public.organizations where id = org;
	insert into public.roles (id, name, display_name, guard_name, organization_id, created_at, updated_at) values ({n}, '{mark} role {n}', '{mark} role {n}', 'web', org, now(), now());
end $$;
