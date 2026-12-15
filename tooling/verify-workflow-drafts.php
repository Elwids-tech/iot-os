<?php

// Run inside the rebuilt local API container:
// rtk proxy docker exec -i iot-os-dev-api-1 php < tooling/verify-workflow-drafts.php
// Add -e VERIFY_API_URL=http://api:8000 to check the API that serves the stack: the records
// are then written to a temporary organization and removed again.
// All database changes are rolled back otherwise; outbound calls use the real Go runtime.
declare(strict_types=1);

use App\Domain\DeviceProfiles\Models\DeviceProfile;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceConfiguration;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;

require '/var/www/html/vendor/autoload.php';
$app = require '/var/www/html/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
set_exception_handler(static function (Throwable $exception): void {
    file_put_contents('php://stderr', 'FAIL '.$exception->getMessage().PHP_EOL);
    exit(1);
});
if (! $app->environment('local', 'testing')) {
    throw new RuntimeException('This verification is for a local/test API container only.');
}
$check = static function (bool $condition, string $message): void {
    if (! $condition) {
        throw new RuntimeException($message);
    }
};
$fixture = static fn (string $file): array => json_decode(file_get_contents('/var/contracts/rules/v1/'.$file), true, 512, JSON_THROW_ON_ERROR);
// VERIFY_API_URL sends every request over HTTP to the API at that address, signed in by
// session as a temporary person, so the build that serves the stack is what is checked
// (the Laravel Go build included, spec 041). Without it the requests run in this process.
$apiUrl = rtrim((string) getenv('VERIFY_API_URL'), '/');
$overHttp = static function (string $email, string $password) use ($apiUrl, $check): Closure {
    $jar = tempnam(sys_get_temp_dir(), 'verify');
    $send = static function (string $method, string $path, ?array $body) use ($apiUrl, $jar): array {
        $token = preg_match('/\tXSRF-TOKEN\t(\S+)/', (string) file_get_contents($jar), $found) ? rawurldecode($found[1]) : '';
        $curl = curl_init($apiUrl.$path);
        curl_setopt_array($curl, [CURLOPT_CUSTOMREQUEST => $method, CURLOPT_RETURNTRANSFER => true, CURLOPT_COOKIEFILE => $jar, CURLOPT_COOKIEJAR => $jar, CURLOPT_TIMEOUT => 60,
            CURLOPT_HTTPHEADER => ['Accept: application/json', 'Content-Type: application/json', 'Origin: http://localhost:5173', 'Referer: http://localhost:5173/', 'X-XSRF-TOKEN: '.$token]]);
        if ($body !== null && $method !== 'GET') {
            curl_setopt($curl, CURLOPT_POSTFIELDS, json_encode($body, JSON_THROW_ON_ERROR));
        }
        $content = curl_exec($curl);
        $status = curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
        unset($curl);

        return [$status, (string) $content];
    };
    $send('GET', '/sanctum/csrf-cookie', null);
    [$status, $content] = $send('POST', '/api/v1/auth/login', ['email' => $email, 'password' => $password]);
    $check($status === 200, 'The temporary person could not sign in: '.$status.' '.$content);

    return $send;
};
// A person of both temporary organizations who may do everything in them.
$member = static function (Organization $org, Organization $elsewhere, string $password): User {
    $person = User::create(['name' => 'Temporary workflow verifier', 'email' => 'verifier-'.Str::uuid().'@example.test', 'password' => $password]);
    $person->forceFill(['email_verified_at' => now()])->save();
    $registrar = app(Spatie\Permission\PermissionRegistrar::class);
    $previous = $registrar->getPermissionsTeamId();
    foreach ([$org, $elsewhere] as $organization) {
        $person->organizations()->attach($organization->id);
        $registrar->setPermissionsTeamId($organization->id);
        $person->unsetRelation('permissions')->givePermissionTo(Spatie\Permission\Models\Permission::where('guard_name', 'web')->get());
    }
    $registrar->setPermissionsTeamId($previous);

    return $person;
};
$before = DB::table('automation_workflows')->count();
$org = null;
$elsewhere = null;
$verifier = null;
$send = null;
if ($apiUrl === '') {
    DB::beginTransaction();
}
try {
    $org = $apiUrl === '' ? Organization::where('slug', 'acme-manufacturing')->firstOrFail()
        : Organization::create(['name' => 'Temporary workflow draft check', 'slug' => 'workflow-check-'.Str::uuid()]);
    $actor = User::where('is_super_admin', true)->firstOrFail();
    // The portal API signs people in by session (Sanctum's web guard); a token from
    // createToken() is a Passport token for /mcp only. In-process, act as the person on
    // the web guard, as Laravel's actingAs() does.
    $call = static function (string $method, string $path, array $body, int $expected, bool $authenticated = true) use ($app, $actor, $check, $apiUrl, &$send): array {
        if ($send) {
            // Signed out, the same request without the session's cookies.
            if (! $authenticated) {
                $curl = curl_init($apiUrl.$path);
                curl_setopt_array($curl, [CURLOPT_CUSTOMREQUEST => $method, CURLOPT_RETURNTRANSFER => true, CURLOPT_HTTPHEADER => ['Accept: application/json']]);
                $content = (string) curl_exec($curl);
                $status = curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
            } else {
                [$status, $content] = $send($method, $path, $body);
            }
            $check($status === $expected, $method.' '.$path.' returned '.$status.': '.$content);

            return json_decode($content, true, 512, JSON_THROW_ON_ERROR);
        }
        Auth::forgetGuards();
        if ($authenticated) {
            Auth::guard('web')->setUser($actor);
        }
        $server = ['HTTP_ACCEPT' => 'application/json', 'CONTENT_TYPE' => 'application/json'];
        $request = Request::create($path, $method, [], [], [], $server, json_encode($body, JSON_THROW_ON_ERROR));
        $kernel = $app->make(Kernel::class);
        $response = $kernel->handle($request);
        $kernel->terminate($request, $response);
        $check($response->getStatusCode() === $expected, $method.' '.$path.' returned '.$response->getStatusCode().': '.$response->getContent());

        return json_decode($response->getContent(), true, 512, JSON_THROW_ON_ERROR);
    };
    if ($apiUrl !== '') {
        $password = Str::random(40);
        $elsewhere = Organization::create(['name' => 'Temporary second organization', 'slug' => 'workflow-check-'.Str::uuid()]);
        $verifier = $member($org, $elsewhere, $password);
        $send = $overHttp($verifier->email, $password);
    }
    $suffix = (string) Str::uuid();
    $device = Device::create(['organization_id' => $org->id, 'name' => 'Temporary workflow verification', 'code' => $suffix]);
    $profile = DeviceProfile::create(['organization_id' => $org->id, 'code' => $suffix, 'name' => 'Temporary GPS profile']);
    $artifact = DeviceProfileArtifact::create(['device_profile_id' => $profile->id, 'revision' => 1, 'definition' => [], 'definition_hash' => str_repeat('a', 64), 'status' => 'active', 'compiled_at' => now(), 'compiled_by' => $actor->id]);
    $configuration = DeviceConfiguration::create(['device_id' => $device->id, 'device_profile_artifact_id' => $artifact->id, 'revision' => 1, 'definition_hash' => str_repeat('b', 64), 'definition' => [], 'created_at' => now()]);
    $graph = $fixture('workflow.fixture.json');
    $binding = $graph['nodes'][0]['config']['binding'];
    $binding['organization_uuid'] = $org->uuid;
    $binding['device_uuid'] = $device->uuid;
    $binding['configuration_uuid'] = $configuration->uuid;
    $graph['nodes'][0]['config']['binding'] = $binding;
    $base = '/api/v1/organizations/'.$org->uuid.'/workflows';
    $call('GET', $base, [], 401, false);
    $check(count($call('GET', $base.'/node-types', [], 200)['data']) === 4, 'registry mismatch');
    $malformed = $graph;
    $malformed['nodes'][0]['config']['binding']['device_uuid'] = 'invalid';
    $call('POST', $base, ['name' => 'Malformed binding', 'workflow' => $malformed], 422);
    $draft = $call('POST', $base, ['name' => 'Temporary paddock', 'workflow' => $graph], 201)['data'];
    $url = $base.'/'.$draft['uuid'];
    $check($call('GET', $url, [], 200)['data']['status'] === 'draft', 'draft status');
    $steps = $fixture('simulation.fixture.json')['steps'];
    foreach ($steps as &$step) {
        if (($step['event'] ?? null) !== null) {
            foreach (['organization_uuid', 'device_uuid', 'configuration_uuid'] as $key) {
                $step['event'][$key] = $binding[$key];
            }
        }
    }
    unset($step);
    // On a running stack others write to the outbox, so only this organization's events count.
    $events = static fn (): int => DB::table('device_outbox')->when($apiUrl !== '', fn ($query) => $query->whereRaw("payload->>'organization_uuid' = ?", [$org->uuid]))->count();
    $outboxBefore = $events();
    $result = $call('POST', $url.'/simulate', ['draft_revision' => 1, 'steps' => $steps], 200);
    $expected = $fixture('simulation.expected.json');
    $check(count($result['results']) === count($expected), 'simulation length mismatch');
    foreach ($expected as $i => $want) {
        $actual = $result['results'][$i];
        foreach (['condition', 'active'] as $key) {
            $check($actual['state'][$key] === $want[$key], 'state mismatch at step '.$i);
        }
        $check($actual['reason'] === $want['reason'], 'reason mismatch at step '.$i);
        $check(($actual['transition']['type'] ?? null) === $want['transition'], 'transition mismatch at step '.$i);
    }
    $bad = $graph;
    $bad['edges'][2]['target'] = '0';
    $call('PUT', $url, ['name' => 'Invalid', 'workflow' => $bad, 'draft_revision' => 1], 422);
    $updated = $call('PUT', $url, ['name' => 'Revised', 'workflow' => $draft['workflow'], 'draft_revision' => 1], 200)['data'];
    $check($updated['draft_revision'] === 2, 'revision did not advance');
    $call('PUT', $url, ['name' => 'Stale', 'workflow' => $graph, 'draft_revision' => 1], 409);
    $call('POST', $url.'/simulate', ['draft_revision' => 1, 'steps' => $steps], 409);
    // The person may open the other organization, so only the workflow is missing there.
    $other = $elsewhere ?? Organization::where('id', '!=', $org->id)->firstOrFail();
    $call('GET', '/api/v1/organizations/'.$other->uuid.'/workflows/'.$draft['uuid'], [], 404);
    $check($events() === $outboxBefore, 'draft operations emitted live control events');
    echo "PASS real API/runtime draft create/read/update, 13 simulation steps, graph/binding rejection, auth, tenant isolation, stale revisions and no live control events\n";
} finally {
    if ($apiUrl === '') {
        DB::rollBack();
    } elseif ($org) {
        DB::transaction(function () use ($org, $elsewhere, $verifier): void {
            $workflows = DB::table('automation_workflows')->where('organization_id', $org->id)->pluck('id');
            DB::table('automation_workflow_revisions')->whereIn('automation_workflow_id', $workflows)->delete();
            DB::table('automation_workflows')->whereIn('id', $workflows)->delete();
            DB::table('activity_log')->where('organization_id', $org->id)->delete();
            $devices = DB::table('devices')->where('organization_id', $org->id)->pluck('id');
            DB::table('device_configurations')->whereIn('device_id', $devices)->delete();
            DB::table('devices')->whereIn('id', $devices)->delete();
            $profiles = DB::table('device_profiles')->where('organization_id', $org->id)->pluck('id');
            DB::table('device_profile_artifacts')->whereIn('device_profile_id', $profiles)->delete();
            DB::table('device_profiles')->whereIn('id', $profiles)->delete();
            $organizations = array_filter([$org->id, $elsewhere?->id]);
            DB::table('organization_user')->whereIn('organization_id', $organizations)->delete();
            if ($verifier) {
                DB::table('model_has_permissions')->where('model_id', $verifier->id)->where('model_type', User::class)->delete();
                DB::table('users')->where('id', $verifier->id)->delete();
            }
            DB::table('organizations')->whereIn('id', $organizations)->delete();
        });
    }
}
$check(DB::table('automation_workflows')->count() === $before, 'verification did not roll back');
echo "PASS temporary verification records removed\n";
