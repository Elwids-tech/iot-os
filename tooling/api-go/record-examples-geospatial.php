<?php

declare(strict_types=1);

/*
 * The portal's geofences, location bindings and map (spec 041, T056), required by
 * record-examples.php in its scope: the cast, $browser, $expect and the integration
 * geofence section's helpers ($compiled, $snapshot, $compiledFor, $fenceDevice,
 * $mapped, $mapAnswer, $mapTimes). Everything made here is taken away at the end.
 */

use App\Domain\Shared\Models\Organization;
use Illuminate\Support\Facades\DB;

$app = $boot();
// The activation items' ids, which their paths name: the Go test moves the sequence as the owner.
$lotSequence = "select setval('public.geofence_activation_items_id_seq', 991000)";
DB::statement($lotSequence);
$examples['fences.sequence'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $lotSequence, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
// Location bindings for Pump 01, Pump 02 and Meter 03; Truck 31, whose applied profile
// names a latitude, a longitude and an accuracy, with no binding yet; the Dock geofence
// over Meter 03 with what it saw; and a geofence of Harbour's.
$lotSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        admin bigint := (select id from public.users where email = 'admin@example.test');
        pump public.devices := (select d from public.devices d where d.code = 'pump-01' and d.organization_id = (select id from public.organizations where slug = 'acme-manufacturing'));
        truck bigint := nextval('public.devices_id_seq');
        meter3 bigint := (select id from public.devices where code = 'meter-03' and organization_id = acme);
        dock_workflow bigint;
        dock bigint;
    begin
        insert into public.devices select made.* from jsonb_populate_record(pump, jsonb_build_object('id', truck, 'uuid', '00000000-0000-4000-8000-0000000f7d01', 'code', 'truck-31',
            'name', 'Truck 31', 'device_discovery_candidate_id', null, 'reserved_source_uuid', null, 'limit_place_at', null, 'state_revision', 1,
            'applied_generation', null, 'deployment_generation', 3)) made;
        insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
            select v.uuid::uuid, truck, c.device_profile_artifact_id, v.n, repeat('f', 64), jsonb_build_object('profile_canonical_json',
                '{"parameters":[{"uuid":"00000000-0000-4000-8000-0000000f7e01","key":"lat"},{"uuid":"00000000-0000-4000-8000-0000000f7e02","key":"lon"},{"uuid":"00000000-0000-4000-8000-0000000f7e03","key":"acc"}]}'),
                '2026-01-10 09:00:00+00'
              from public.device_configurations c, (values (1, '00000000-0000-4000-8000-0000000f7c01'), (2, '00000000-0000-4000-8000-0000000f7c02')) as v(n, uuid)
              where c.uuid = pump.applied_configuration_uuid;
        update public.devices set applied_configuration_uuid = '00000000-0000-4000-8000-0000000f7c01', desired_configuration_uuid = '00000000-0000-4000-8000-0000000f7c01',
            last_applied_configuration_uuid = '00000000-0000-4000-8000-0000000f7c01' where id = truck;
        insert into public.device_location_bindings (uuid, organization_id, device_id, configuration_uuid, generation, latitude_parameter_uuid, longitude_parameter_uuid,
            accuracy_parameter_uuid, max_age_seconds, max_future_skew_seconds, allow_unknown_accuracy, revision, updated_by, created_at, updated_at)
          select ('00000000-0000-4000-8000-0000000f7b0' || v.n)::uuid, acme, d.id, coalesce(d.applied_configuration_uuid, '00000000-0000-4000-8000-0000000ab6c1'), 1,
              '00000000-0000-4000-8000-0000000abaa1', '00000000-0000-4000-8000-0000000abaa2', case when v.n = 1 then '00000000-0000-4000-8000-0000000abaa3'::uuid end,
              600, 30, v.n <> 1, v.n, admin, '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00'
            from (values (1, 'pump-01'), (2, 'pump-02'), (3, 'meter-03')) as v(n, code)
            join public.devices d on d.code = v.code and d.organization_id = acme
           -- The list answers them by id: without an order the join's plan picks it.
           order by v.n;
        insert into public.automation_workflows (uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, updated_by, created_at, updated_at,
            deployment_generation, deployment_status)
          values ('00000000-0000-4000-8000-0000000f7f01', acme, 'Dock — Meter 03', 1, '{"schema_version":"automation-workflow.v1","nodes":[],"edges":[]}', '{}', 'dock-hash',
              admin, '2026-01-09 08:00:00', '2026-01-09 08:00:00', 1, 'applied')
          returning id into dock_workflow;
        insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000f7a01', acme, 'Dock', '{"type":"Polygon","coordinates":[[[79.8,6.9],[79.9,6.9],[79.9,7],[79.8,6.9]]]}', 2, admin, admin,
              '2026-01-09 08:00:00+00', '2026-01-09 09:00:00+00')
          returning id into dock;
        insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000f7a09', harbour, 'Pier', '{"type":"Polygon","coordinates":[[[1,1],[2,1],[2,2],[1,1]]]}', 1, admin, admin,
              '2026-01-09 08:00:00+00', '2026-01-09 08:00:00+00');
        insert into public.geofence_assignments (uuid, organization_id, geofence_id, device_location_binding_id, automation_workflow_id, policy, desired_geofence_revision,
            applied_geofence_revision, status, created_at, updated_at)
          values ('00000000-0000-4000-8000-0000000f7a11', acme, dock, (select id from public.device_location_bindings where device_id = meter3), dock_workflow,
              '{"outside_for_seconds":60,"max_gap_seconds":300,"minimum_samples":2,"uncertainty_metres":25.5}', 2, 2, 'active', '2026-01-09 08:00:00+00', '2026-01-09 09:00:00+00');
        insert into public.geofence_events (uuid, organization_id, geofence_id, geofence_assignment_id, transition_id, type, source_event_uuid, snapshot, occurred_at, recorded_at)
          select ('00000000-0000-4000-8000-0000000f7a2' || n)::uuid, acme, dock, (select id from public.geofence_assignments where uuid = '00000000-0000-4000-8000-0000000f7a11'),
              'lot-transition-' || n, case when n = 2 then 'entered' else 'exited' end, null,
              ('{"type":"' || case when n = 2 then 'entered' else 'exited' end || '","n":' || n || ',"zone":"dock/é","at":"2026-01-10T0' || n || ':00:00Z","nested":{"b":1,"a":[2.50,"x"]}}')::json,
              ('2026-01-10 0' || n || ':00:00+00')::timestamptz, '2026-01-10 10:00:00+00'
            from generate_series(1, 3) as n;
    end $$;
    SQL;
DB::unprepared($lotSetup);
$examples['fences.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $lotSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$portal = static fn (Organization $organization, string $more): string => "/api/v1/organizations/{$organization->uuid}/{$more}";
$dock = '00000000-0000-4000-8000-0000000f7a01';
$pier = '00000000-0000-4000-8000-0000000f7a09';

$guest = $browser();
$guest->send('fences.csrf-cookie', 'GET', '/sanctum/csrf-cookie');
$expect($guest->send('fences.index.guest', 'GET', $portal($acme, 'geofences')), 401, 'geofences for a guest');
$nora = $browser();
$nora->signIn('fences.login.nobody', $nobody->email);
$expect($nora->send('fences.index.nobody', 'GET', $portal($acme, 'geofences')), 403, 'geofences of an organization she is not in');
$vik = $browser();
$vik->signIn('fences.login.viewer', $viewer->email);
$expect($vik->send('fences.index.viewer', 'GET', $portal($acme, 'geofences')), 200, 'the geofences he may see');
$expect($vik->send('fences.store.viewer', 'POST', $portal($acme, 'geofences'), ['name' => 'x']), 403, 'a geofence without the permission');
$expect($vik->send('fences.bindings.viewer', 'GET', $portal($acme, 'location-bindings')), 200, 'the location bindings he may see');
$expect($vik->send('fences.binding.viewer', 'PUT', $portal($acme, 'location-bindings/00000000-0000-4000-8000-0000000f7d01'), []), 403, 'a binding without the permission');

$asha = $browser();
$asha->signIn('fences.login.admin', $admin->email);
$fences = static function (string $name, string $method, string $more, ?array $body, int $status, string $what, array $answers = []) use ($asha, $expect, $portal, $acme): void {
    $asha->runtimeAnswers = $answers;
    $expect($asha->send('fences.'.$name, $method, $portal($acme, $more), $body), $status, $what);
    $asha->runtimeAnswers = [];
};
$fences('index.search', 'GET', 'geofences?search=%20OC%20', null, 200, 'geofences whose name holds the text, whatever its case');
$fences('index.zero', 'GET', 'geofences?search=0&per_page=1&page=1', null, 200, 'a search of 0, which filters nothing');
$fences('index.page', 'GET', 'geofences?per_page=1&page=2', null, 200, 'a page past the geofences');
$fences('index.invalid', 'GET', 'geofences?per_page=101&page=0&search[]=x', null, 422, 'a list of the wrong shape');
$fences('show', 'GET', 'geofences/'.$dock, null, 200, 'one geofence');
$fences('show.elsewhere', 'GET', 'geofences/'.$pier, null, 404, "Harbour's geofence");
$fences('show.unknown', 'GET', 'geofences/00000000-0000-4000-8000-0000000f7a0f', null, 404, 'a geofence that is not there');
$fences('show.not-a-uuid', 'GET', 'geofences/dock', null, 404, 'a name where the UUID goes');
$fences('events', 'GET', 'geofences/'.$dock.'/events?per_page=2', null, 200, 'what the geofence saw, newest first');
$fences('events.page', 'GET', 'geofences/'.$dock.'/events?per_page=2&page=2', null, 200, 'the second page of it');
$fences('events.invalid', 'GET', 'geofences/'.$dock.'/events?per_page=0&page=x', null, 422, 'events of the wrong shape');
$fences('events.elsewhere', 'GET', 'geofences/'.$pier.'/events', null, 404, "what Harbour's geofence saw");

// Saving one: each assignment and its policy kept as sent, fields in the order they came.
$policy = ['outside_for_seconds' => 120, 'max_gap_seconds' => 600, 'minimum_samples' => 3, 'uncertainty_metres' => 2.5];
$lotBody = static fn (array $more = []): array => ['operation_uuid' => '00000000-0000-4000-8000-0000000f7ae1', 'name' => 'Lot / é',
    'geometry' => ['coordinates' => [[['79.85', '6.92'], [79.86, 6.92], [79.86, 6.93], ['79.85', 6.92]]], 'type' => 'Polygon'],
    'assignments' => [['policy' => ['uncertainty_metres' => '2.50', 'minimum_samples' => '3', 'max_gap_seconds' => 600, 'outside_for_seconds' => '120'],
        'device_uuid' => $fenceDevice('pump-01')->uuid], ['device_uuid' => $fenceDevice('pump-02')->uuid, 'policy' => $policy]], ...$more];
$fences('store.invalid', 'POST', 'geofences', [], 422, 'a geofence without anything');
$fences('store.invalid.shape', 'POST', 'geofences', ['operation_uuid' => 'op', 'expected_revision' => -1, 'name' => str_repeat('n', 256),
    'geometry' => ['type' => 'Point', 'coordinates' => [[[200, 80], [1]], []], 'crs' => 'x'],
    'assignments' => [['device_uuid' => 'pump-01', 'note' => 'x', 'policy' => ['outside_for_seconds' => 90000, 'max_gap_seconds' => 0, 'minimum_samples' => 'many', 'uncertainty_metres' => -1, 'extra' => 1]],
        ['device_uuid' => 'pump-01'], 'loose']], 422, 'a geofence of the wrong shape');
$fences('store.no-binding', 'POST', 'geofences', $lotBody(['assignments' => [['device_uuid' => $fenceDevice('fan-06')->uuid, 'policy' => $policy]]]), 404, 'a device whose location is not bound');
$fences('store.rejected', 'POST', 'geofences', $lotBody(), 422, 'a geofence the runtime rejects', [['status' => 200, 'body' => '{"valid":false,"diagnostics":[]}']]);
$compiledFor('fences.store.rejected');
$fences('store.revision', 'POST', 'geofences', $lotBody(['expected_revision' => 3]), 409, 'a new geofence that does not start at revision zero',
    [$compiled('pump-01', 'lot-pump-1'), $compiled('pump-02', 'lot-pump-2')]);
$compiledFor('fences.store.revision');
$fences('store', 'POST', 'geofences', $lotBody(), 202, 'a geofence saved and turned on: Pump 01 asked of the runtime, Pump 02 refused',
    [$compiled('pump-01', 'lot-pump-1'), $compiled('pump-02', 'lot-pump-2'), $snapshot('lot-snapshot-1')]);
$compiledFor('fences.store');
$examples['fences.store']['generated'] = ['data.uuid', 'data.assignments.0.uuid', 'data.assignments.0.workflow_uuid', 'data.assignments.1.uuid', 'data.assignments.1.workflow_uuid',
    'activation.items.0.assignment_uuid', 'activation.items.0.operation_uuid', 'activation.items.1.assignment_uuid', 'activation.items.1.operation_uuid'];
$examples['fences.store']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
$examples['fences.store']['unordered'] = ['data.assignments'];
$lot = (string) DB::table('geofences')->where('name', 'Lot / é')->value('uuid');
$lotBatch = '00000000-0000-4000-8000-0000000f7ae1';
$fences('store.again', 'POST', 'geofences', $lotBody(), 202, 'the same request again answers what it made');
$examples['fences.store.again']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
$examples['fences.store.again']['unordered'] = ['data.assignments'];
$fences('store.reused', 'POST', 'geofences', $lotBody(['name' => 'Another lot']), 409, 'the operation UUID again for another geofence',
    [$compiled('pump-01', 'lot-pump-1'), $compiled('pump-02', 'lot-pump-2')]);
$compiledFor('fences.store.reused');
$lotActivation = static fn (string $fence, string $batch, string $more = ''): string => 'geofences/'.$fence.'/activations/'.$batch.$more;
$fences('activation.pending', 'GET', $lotActivation($lot, $lotBatch), null, 200, "an activation the runtime has not answered, Pump 02's failed");
$examples['fences.activation.pending']['moments'] = ['data.created_at', 'data.updated_at'];
$lotApplied = <<<'SQL'
    update public.automation_deployments set status = 'succeeded', completed_at = '2026-01-10 08:00:00+00'
     where uuid in (select operation_uuid from public.geofence_activation_items where status = 'pending' and target = 'active');
    update public.automation_workflows set pending_operation_uuid = null, applied_deployment_uuid = desired_deployment_uuid, deployment_status = 'applied'
     where pending_operation_uuid in (select uuid from public.automation_deployments where status = 'succeeded');
    SQL;
DB::unprepared($lotApplied);
$examples['fences.applied'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $lotApplied, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];
$fences('activation', 'GET', $lotActivation($lot, $lotBatch), null, 200, 'the activation once the runtime applied Pump 01');
$examples['fences.activation']['moments'] = ['data.created_at', 'data.updated_at'];
$fences('activation.other-fence', 'GET', $lotActivation($dock, $lotBatch), null, 404, "another geofence's activation");
$fences('activation.unknown', 'GET', $lotActivation($lot, '00000000-0000-4000-8000-0000000f7aef'), null, 404, 'an activation that is not there');
$vik->runtimeAnswers = [];
$expect($vik->send('fences.retry.viewer', 'POST', $portal($acme, $lotActivation($lot, $lotBatch, '/items/991002/retry'))), 403, 'retrying without the permission');
$fences('retry.succeeded', 'POST', $lotActivation($lot, $lotBatch, '/items/991001/retry'), null, 409, 'retrying an activation that succeeded');
$fences('retry', 'POST', $lotActivation($lot, $lotBatch, '/items/991002/retry'), null, 200, 'retrying the failed one, which fails again');
$examples['fences.retry']['moments'] = ['data.created_at', 'data.updated_at'];
$examples['fences.retry']['generated'] = ['data.items.1.operation_uuid'];
$fences('retry.unknown', 'POST', $lotActivation($lot, $lotBatch, '/items/991999/retry'), null, 404, 'an item that is not there');
$fences('retry.not-a-number', 'POST', $lotActivation($lot, $lotBatch, '/items/two/retry'), null, 404, 'an item that is no number');
// Saving it again: Pump 02 dropped, Meter 03 added, Pump 01 kept.
$lotUpdate = static fn (array $more = []): array => ['operation_uuid' => '00000000-0000-4000-8000-0000000f7ae2', 'expected_revision' => 1, 'name' => 'Lot 2',
    'geometry' => ['type' => 'Polygon', 'coordinates' => [[[79.85, 6.92], [79.86, 6.92], [79.86, 6.93], [79.85, 6.92]]]],
    'assignments' => [['device_uuid' => $fenceDevice('pump-01')->uuid, 'policy' => $policy], ['device_uuid' => $fenceDevice('meter-03')->uuid, 'policy' => [...$policy, 'uncertainty_metres' => 10]]], ...$more];
$fences('update.elsewhere', 'PUT', 'geofences/'.$pier, $lotUpdate(), 404, "saving Harbour's geofence");
$fences('update.invalid', 'PUT', 'geofences/'.$lot, ['expected_revision' => 'one'], 422, 'a geofence saved without anything');
$fences('update.stale', 'PUT', 'geofences/'.$lot, $lotUpdate(['operation_uuid' => '00000000-0000-4000-8000-0000000f7ae3', 'expected_revision' => 0,
    'assignments' => [['device_uuid' => $fenceDevice('pump-01')->uuid, 'policy' => $policy]]]), 409, 'saving over an old revision', [$compiled('pump-01', 'lot-pump-1b')]);
$compiledFor('fences.update.stale');
$fences('update', 'PUT', 'geofences/'.$lot, $lotUpdate(), 202, 'saved again: Pump 01 and Meter 03 turned on, Pump 02 turned off',
    [$compiled('pump-01', 'lot-pump-1c'), $compiled('meter-03', 'lot-meter-3'), $snapshot('lot-snapshot-2'), $snapshot('lot-snapshot-3')]);
$compiledFor('fences.update');
$examples['fences.update']['generated'] = ['data.assignments.0.uuid', 'data.assignments.0.workflow_uuid', 'data.assignments.1.uuid', 'data.assignments.1.workflow_uuid',
    'data.assignments.2.uuid', 'data.assignments.2.workflow_uuid', 'activation.items.0.assignment_uuid', 'activation.items.0.operation_uuid', 'activation.items.1.assignment_uuid',
    'activation.items.1.operation_uuid', 'activation.items.2.assignment_uuid', 'activation.items.2.operation_uuid'];
$examples['fences.update']['moments'] = ['data.created_at', 'data.updated_at', 'activation.created_at', 'activation.updated_at'];
$examples['fences.update']['unordered'] = ['data.assignments'];
$fences('index', 'GET', 'geofences', null, 200, 'every geofence of the organization, by name');
$examples['fences.index']['moments'] = ['data.1.created_at', 'data.1.updated_at'];
$examples['fences.index']['unordered'] = ['data.1.assignments'];
$examples['fences.index']['generated'] = ['data.1.assignments.0.uuid', 'data.1.assignments.0.workflow_uuid', 'data.1.assignments.1.uuid', 'data.1.assignments.1.workflow_uuid',
    'data.1.assignments.2.uuid', 'data.1.assignments.2.workflow_uuid'];

// Location bindings: which parameters of a device's applied profile carry its location.
$truck = 'location-bindings/00000000-0000-4000-8000-0000000f7d01';
$bound = static fn (array $more = []): array => ['configuration_uuid' => '00000000-0000-4000-8000-0000000f7c01', 'latitude_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e01',
    'longitude_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e02', 'max_age_seconds' => 120, 'max_future_skew_seconds' => '30', 'allow_unknown_accuracy' => true, ...$more];
$fences('bindings', 'GET', 'location-bindings', null, 200, "the organization's location bindings, as they were made");
$fences('binding.invalid', 'PUT', $truck, [], 422, 'a binding without anything');
$fences('binding.invalid.shape', 'PUT', $truck, ['revision' => -1, 'configuration_uuid' => 'x', 'latitude_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e01',
    'longitude_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e01', 'accuracy_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e01',
    'max_age_seconds' => 0, 'max_future_skew_seconds' => 301, 'allow_unknown_accuracy' => 'maybe'], 422, 'a binding of the wrong shape');
$fences('binding.elsewhere', 'PUT', 'location-bindings/'.DB::table('devices')->where('code', 'till-01')->value('uuid'), $bound(), 404, "a binding for Harbour's device");
$fences('binding.unknown-configuration', 'PUT', $truck, $bound(['configuration_uuid' => '00000000-0000-4000-8000-0000000f7c0f']), 404, 'a configuration the truck never had');
$fences('binding.old-configuration', 'PUT', $truck, $bound(['configuration_uuid' => '00000000-0000-4000-8000-0000000f7c02']), 422, 'a configuration the truck does not run');
$fences('binding.foreign-parameter', 'PUT', $truck, $bound(['accuracy_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e0f']), 422, 'a parameter outside the profile');
$fences('binding.stale', 'PUT', $truck, $bound(['revision' => 2]), 409, 'saving over a binding that is not there yet');
$fences('binding.created', 'PUT', $truck, $bound(), 200, "the truck's first binding");
$examples['fences.binding.created']['generated'] = ['data.uuid'];
$fences('binding.saved', 'PUT', $truck, $bound(['revision' => '1', 'accuracy_parameter_uuid' => '00000000-0000-4000-8000-0000000f7e03', 'allow_unknown_accuracy' => '0']), 200, 'saved again');
$examples['fences.binding.saved']['generated'] = ['data.uuid'];

// The map.
$fences('map.invalid', 'POST', 'location-map/query', [], 422, 'a map without anything');
$fences('map.unknown', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-01')->uuid, DB::table('devices')->where('code', 'till-01')->value('uuid')],
    'trail_window' => '1h', 'include_trails' => false], 404, "a device of Harbour's on the map");
$fences('map', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('pump-01')->uuid, $fenceDevice('fan-06')->uuid], 'trail_window' => '24h', 'include_trails' => true],
    200, 'Pump 01 under the Lot geofence, and a device the runtime knows nothing more of',
    [$mapAnswer([$mapped('00000000-0000-4000-8000-0000000f7b01', 'pump-01'), $mapped('00000000-0000-4000-8000-0000000f7b0f', 'fan-06', ['latest' => null, 'condition' => 'unknown',
        'active' => false, 'geometry' => null, 'trail' => ['segments' => [], 'sampled' => false]])])]);
$mapTimes('fences.map');
// The deployment of the workflow the store made: a UUID of each build's own.
$examples['fences.map']['runtime']['request']['generated'] = ['items.0.operation_uuid'];
$fences('map.fence', 'POST', 'location-map/query', ['device_uuids' => [$fenceDevice('meter-03')->uuid], 'trail_window' => '1h', 'include_trails' => '0',
    'geofence_uuid' => $dock], 200, 'Meter 03 under the Dock geofence', [$mapAnswer([$mapped('00000000-0000-4000-8000-0000000f7b03', 'meter-03', ['condition' => 'inside', 'active' => false])])]);
$mapTimes('fences.map.fence');

$lotEffects = <<<'SQL'
    with made as (
        select uuid::text as uuid from public.geofences where uuid::text not like '00000000-0000-4000-8000-0000000f7%'
        union all select uuid::text from public.geofence_assignments where uuid::text not like '00000000-0000-4000-8000-0000000f7%'
        union all select uuid::text from public.automation_workflows where name like 'Lot%'
        union all select operation_uuid::text from public.geofence_activation_items)
    select json_build_object(
        'fences', (select json_agg(json_build_object('uuid', case when f.uuid::text like '00000000-0000-4000-8000-0000000f7%' then f.uuid::text else 'made' end,
            'name', f.name, 'geometry', f.geometry::text, 'revision', f.revision, 'created_by', f.created_by, 'updated_by', f.updated_by) order by f.name)
            from public.geofences f),
        'assignments', (select json_agg(json_build_object('fence', f.name, 'device', d.code, 'workflow', w.name, 'policy', a.policy::text,
            'desired', a.desired_geofence_revision, 'applied', a.applied_geofence_revision, 'status', a.status, 'diagnostic', a.diagnostic) order by f.name, d.code)
            from public.geofence_assignments a join public.geofences f on f.id = a.geofence_id join public.device_location_bindings b on b.id = a.device_location_binding_id
            join public.devices d on d.id = b.device_id join public.automation_workflows w on w.id = a.automation_workflow_id),
        'batches', (select json_agg(json_build_object('uuid', b.uuid, 'fence', f.name, 'revision', b.geofence_revision, 'request_hash', b.request_hash, 'status', b.status,
            'created_by', b.created_by, 'application', b.application_uuid) order by b.uuid)
            from public.geofence_activation_batches b join public.geofences f on f.id = b.geofence_id),
        'items', (select json_agg(json_build_object('id', i.id, 'batch', b.uuid, 'device', (select code from public.devices d where d.uuid = i.device_uuid),
            'assignment', i.geofence_assignment_id is not null, 'target', i.target, 'status', i.status, 'diagnostic', i.diagnostic) order by i.id)
            from public.geofence_activation_items i join public.geofence_activation_batches b on b.id = i.geofence_activation_batch_id),
        'workflows', (select json_agg(json_build_object('name', w.name, 'draft_revision', w.draft_revision,
            'workflow', regexp_replace(replace(w.workflow::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g'),
            'definition', w.definition::text, 'definition_hash', w.definition_hash, 'updated_by', w.updated_by, 'generation', w.deployment_generation,
            'status', w.deployment_status, 'pending', w.pending_operation_uuid is not null, 'desired', w.desired_deployment_uuid is not null,
            'applied', w.applied_deployment_uuid is not null) order by w.name)
            from public.automation_workflows w where w.name like 'Lot%' or w.name like 'Dock%'),
        'revisions', (select json_agg(json_build_object('workflow', w.name, 'revision', r.revision, 'by', r.created_by,
            'snapshot', regexp_replace(replace(r.snapshot::text, w.uuid::text, 'self'), '"version_uuid":"[0-9a-f-]{36}"', '"version_uuid":"made"', 'g')) order by w.name, r.revision)
            from public.automation_workflow_revisions r join public.automation_workflows w on w.id = r.automation_workflow_id where w.name like 'Lot%'),
        'deployments', (select json_agg(json_build_object('workflow', w.name, 'generation', p.generation, 'draft_revision', p.draft_revision, 'target', p.target,
            'definition', p.definition::text, 'definition_hash', p.definition_hash, 'status', p.status, 'created_by', p.created_by,
            'item', exists (select 1 from public.geofence_activation_items i where i.operation_uuid = p.uuid)) order by w.name, p.generation)
            from public.automation_deployments p join public.automation_workflows w on w.id = p.automation_workflow_id where w.name like 'Lot%'),
        'outbox', (select json_agg(json_build_object('type', o.type, 'payload', (o.payload - 'operation_uuid' - 'rule_uuid'),
            'ours', o.payload->>'rule_uuid' in (select uuid from made), 'operation', o.payload->>'operation_uuid' in (select uuid from made))
            order by (o.payload - 'operation_uuid' - 'rule_uuid')::text)
            from public.device_outbox o where o.type = 'workflow.deploy.v1' and o.payload->>'rule_uuid' in (select uuid::text from public.automation_workflows where name like 'Lot%')),
        'bindings', (select json_agg(json_build_object('device', d.code, 'configuration', b.configuration_uuid, 'generation', b.generation, 'latitude', b.latitude_parameter_uuid,
            'longitude', b.longitude_parameter_uuid, 'accuracy', b.accuracy_parameter_uuid, 'max_age', b.max_age_seconds, 'skew', b.max_future_skew_seconds,
            'unknown', b.allow_unknown_accuracy, 'revision', b.revision, 'by', b.updated_by, 'touched', b.updated_at > '2026-01-10') order by d.code)
            from public.device_location_bindings b join public.devices d on d.id = b.device_id),
        'activity', (select json_agg(json_build_object('event', l.event, 'subject', case when l.subject_uuid::text like '00000000-0000-4000-8000-0000000f%' then l.subject_uuid::text
                when l.subject_uuid::text in (select uuid from made) then 'made'
                when l.subject_uuid::text in (select uuid::text from public.device_location_bindings) then 'binding' else 'other' end, 'causer', l.causer_id,
            'organization', l.organization_id, 'properties', (l.properties::jsonb - 'operation_uuid'),
            'operation', coalesce(l.properties->>'operation_uuid' in (select uuid from made), l.properties->>'operation_uuid' like '00000000%'))
            order by l.event, (l.properties::jsonb - 'operation_uuid')::text)
            from public.activity_log l where l.event in ('geofence.saved_and_activated', 'location_binding.saved')
               or (l.event = 'workflow.deployment_requested' and l.subject_uuid::text in (select uuid::text from public.automation_workflows where name like 'Lot%')))
    )::text as effects
    SQL;
$examples['fences.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $lotEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($lotEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];
$examples['fences.order'] = ['request' => ['method' => 'LIST', 'path' => '', 'body' => array_values(array_filter(array_keys($examples),
    static fn (string $name): bool => str_starts_with($name, 'fences.') && ! in_array($name, ['fences.sequence', 'fences.setup', 'fences.applied', 'fences.effects'], true))),
    'headers' => new stdClass], 'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

// Put back what was there.
$app = $boot();
$lotWorkflows = DB::table('automation_workflows')->where('name', 'like', 'Lot%')->orWhere('name', 'like', 'Dock%')->pluck('id');
DB::table('geofence_events')->delete();
DB::table('geofence_activation_items')->delete();
DB::table('geofence_activation_batches')->delete();
DB::table('geofence_assignments')->delete();
DB::table('geofences')->delete();
DB::table('device_location_bindings')->delete();
DB::table('activity_log')->whereIn('event', ['geofence.saved_and_activated', 'location_binding.saved'])->delete();
DB::table('activity_log')->where('event', 'workflow.deployment_requested')->whereIn('subject_uuid', DB::table('automation_workflows')->whereIn('id', $lotWorkflows)->select('uuid'))->delete();
DB::table('device_outbox')->where('type', 'workflow.deploy.v1')->whereIn(DB::raw("payload->>'rule_uuid'"), DB::table('automation_workflows')->whereIn('id', $lotWorkflows)->selectRaw('uuid::text'))->delete();
DB::table('automation_workflow_revisions')->whereIn('automation_workflow_id', $lotWorkflows)->delete();
DB::table('automation_deployments')->whereIn('automation_workflow_id', $lotWorkflows)->delete();
DB::table('automation_workflows')->whereIn('id', $lotWorkflows)->delete();
DB::table('devices')->where('uuid', '00000000-0000-4000-8000-0000000f7d01')->update(['applied_configuration_uuid' => null, 'desired_configuration_uuid' => null, 'last_applied_configuration_uuid' => null]);
DB::table('device_configurations')->whereIn('uuid', ['00000000-0000-4000-8000-0000000f7c01', '00000000-0000-4000-8000-0000000f7c02'])->delete();
DB::table('devices')->where('uuid', '00000000-0000-4000-8000-0000000f7d01')->delete();
DB::table('sessions')->whereIn('user_id', [$admin->getKey(), $viewer->getKey(), $nobody->getKey()])->delete();
