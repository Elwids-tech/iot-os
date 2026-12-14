<?php

declare(strict_types=1);

/*
 * Stopping the readings from before a move being shared (spec 031; spec 041, Part 13j):
 * Acme's devices that moved on, to Harbour Shop, to a deleted organization and without
 * their history, one that moved in and one that never moved. Run by record-examples.php
 * in its scope; its fixtures (`device-links.setup`) are taken away again at the end.
 */

use Illuminate\Support\Facades\DB;

$app = $boot();
$deviceLinksSetup = <<<'SQL'
    do $$
    declare
        acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
        harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
        account bigint := (select billing_account_id from public.organizations where slug = 'acme-manufacturing');
        asha bigint := (select id from public.users where email = 'admin@example.test');
        p text := '00000000-0000-4000-8000-000000996';
    begin
        insert into public.organizations (id, uuid, name, slug, billing_account_id, created_at, updated_at, deleted_at) values
            (996001, (p || '001')::uuid, 'Closed Yard', 'closed-yard-996', account, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00', '2026-02-10 09:00:00+00');
        insert into public.devices (id, uuid, organization_id, code, name, lifecycle, presence, deployment_status, draft_revision, deployment_generation, state_revision, created_by, created_at, updated_at) values
            (996101, (p || '101')::uuid, acme, 'moved-996', 'Moved Pump 996', 'archived', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (996102, (p || '102')::uuid, acme, 'closed-996', 'Closed Pump 996', 'archived', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (996103, (p || '103')::uuid, acme, 'kept-996', 'Kept Pump 996', 'archived', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (996104, (p || '104')::uuid, acme, 'arrived-996', 'Arrived Pump 996', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (996105, (p || '105')::uuid, acme, 'still-996', 'Still Pump 996', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-10 09:00:00+00', '2026-01-10 09:00:00+00'),
            (996201, (p || '201')::uuid, harbour, 'moved-996', 'Moved Pump 996', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996202, (p || '202')::uuid, 996001, 'closed-996', 'Closed Pump 996', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996203, (p || '203')::uuid, harbour, 'kept-996', 'Kept Pump 996', 'registered', 'unseen', 'inactive', 1, 0, 0, asha, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996204, (p || '204')::uuid, harbour, 'arrived-996', 'Arrived Pump 996', 'archived', 'unseen', 'inactive', 1, 0, 0, asha, '2026-01-01 09:00:00+00', '2026-01-01 09:00:00+00');
        insert into public.device_links (id, uuid, predecessor_device_id, successor_device_id, source_organization_id, target_organization_id, cutover_at, history_included, created_at, updated_at) values
            (996301, (p || '301')::uuid, 996101, 996201, acme, harbour, '2026-02-01 09:00:00+00', true, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996302, (p || '302')::uuid, 996102, 996202, acme, 996001, '2026-02-01 09:00:00+00', true, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996303, (p || '303')::uuid, 996103, 996203, acme, harbour, '2026-02-01 09:00:00+00', false, '2026-02-01 09:00:00+00', '2026-02-01 09:00:00+00'),
            (996304, (p || '304')::uuid, 996204, 996104, harbour, acme, '2026-01-05 09:00:00+00', true, '2026-01-05 09:00:00+00', '2026-01-05 09:00:00+00');
    end $$;
    SQL;
DB::unprepared($deviceLinksSetup);
$examples['device-links.setup'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deviceLinksSetup, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$deviceLinksOrder = [];
$deviceLinksStep = static function (string $name, object $who, string $device, ?array $body, int $status) use (&$deviceLinksOrder, $expect, $acme, &$examples): void {
    $expect($who->send('device-links.'.$name, 'POST', '/api/v1/organizations/'.$acme->uuid.'/devices/00000000-0000-4000-8000-000000996'.$device.'/link/history', $body), $status, 'device-links.'.$name);
    if ($status === 200) {
        $examples['device-links.'.$name]['moments'] = ['data.history.stopped_at'];
    }
    $deviceLinksOrder[] = 'device-links.'.$name;
};

$deviceLinksAsha = $browser();
$deviceLinksAsha->signIn('device-links.login.admin', $admin->email);
$deviceLinksVik = $browser();
$deviceLinksVik->signIn('device-links.login.viewer', $viewer->email);

$deviceLinksStep('turned-on', $deviceLinksAsha, '101', ['enabled' => true], 422);
$deviceLinksStep('not-boolean', $deviceLinksAsha, '101', ['enabled' => 'x'], 422);
$deviceLinksStep('no', $deviceLinksAsha, '101', ['enabled' => 'no'], 422);
$deviceLinksStep('missing', $deviceLinksAsha, '101', [], 422);
$deviceLinksStep('stopped', $deviceLinksAsha, '101', ['enabled' => false], 200);
$deviceLinksStep('again', $deviceLinksAsha, '101', ['enabled' => '0'], 200);
$deviceLinksStep('closed-target', $deviceLinksAsha, '102', ['enabled' => 0], 200);
$deviceLinksStep('not-shared', $deviceLinksAsha, '103', ['enabled' => false], 409);
$deviceLinksStep('moved-in', $deviceLinksAsha, '104', ['enabled' => false], 404);
$deviceLinksStep('never-moved', $deviceLinksAsha, '105', ['enabled' => false], 404);
$deviceLinksStep('viewer.stopped', $deviceLinksVik, '103', ['enabled' => false], 403);
$deviceLinksStep('unknown', $deviceLinksAsha, '999', ['enabled' => false], 404);

$examples['device-links.order'] = ['request' => ['method' => 'ORDER', 'path' => '', 'body' => $deviceLinksOrder, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => null]];

$deviceLinksEffects = <<<'SQL'
    select json_build_object(
        'links', (select json_agg(json_build_object('id', id, 'stopped', history_stopped_at is not null, 'by', history_stopped_by is not null,
            'reason', history_stopped_reason, 'updated', updated_at > '2026-03-01') order by id) from public.device_links where id between 996301 and 996304),
        'events', (select json_agg(json_build_object('event', event, 'organization', organization_id, 'by', causer_id is not null, 'subject', subject_uuid,
            'subject_name', subject_name, 'subject_type', subject_type, 'properties', properties) order by id)
            from public.activity_log where event = 'device_link.history_stopped')
    ) as effects
    SQL;
$examples['device-links.effects'] = ['request' => ['method' => 'SQL', 'path' => '', 'body' => $deviceLinksEffects, 'headers' => new stdClass],
    'response' => ['status' => 200, 'headers' => new stdClass, 'cookies' => [], 'body' => json_decode((string) DB::selectOne($deviceLinksEffects)->effects, false, 512, JSON_THROW_ON_ERROR)]];

// Taken away again.
DB::table('activity_log')->where('event', 'device_link.history_stopped')->delete();
DB::table('device_links')->whereBetween('id', [996301, 996304])->delete();
DB::table('devices')->whereBetween('id', [996101, 996204])->delete();
DB::table('organizations')->where('id', 996001)->delete();
