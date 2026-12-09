<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Services;

use App\Domain\DeviceAdapters\Casts\FixtureList;
use App\Domain\DeviceAdapters\Jobs\DeployAdapter;
use App\Domain\DeviceAdapters\Models\AdapterCandidate;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterCredential;
use App\Domain\DeviceAdapters\Models\AdapterOperation;
use App\Domain\DeviceAdapters\Models\AdapterRevision;
use App\Domain\DeviceAdapters\Models\AdapterTenant;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\DeviceProfiles\Support\CanonicalJson;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceOnboarding;
use App\Domain\Devices\Models\DiscoveryCandidate;
use App\Domain\Devices\Models\SparkplugConnection;
use App\Domain\Devices\Models\SparkplugGateway;
use App\Domain\Devices\Services\BrokerProvisioner;
use App\Domain\Devices\Services\DeviceAudit;
use App\Domain\Devices\Services\DeviceConfigurationService;
use App\Domain\Devices\Services\RetentionService;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

final class AdapterService
{
    public function artifact(int $organization, string $uuid): DeviceProfileArtifact
    {
        return DeviceProfileArtifact::where('uuid', $uuid)->whereHas('profile', fn ($q) => $q->where('organization_id', $organization))->firstOrFail();
    }

    public function fields(array $input): array
    {
        // An OPC UA source has a point map in place of a decoder and samples (spec 038).
        $opcua = ($input['source']['type'] ?? null) === 'opcua';
        if ($opcua) {
            $input['code'] ??= '';
            $input['fixtures'] ??= [];
        }
        $v = Validator::make($input, [
            'request_uuid' => 'sometimes|uuid', 'name' => 'required|string|max:255', 'artifact_uuid' => 'required|uuid', 'code' => $opcua ? 'nullable|string|max:0' : 'required|string|max:64000',
            'fixtures' => $opcua ? 'present|array|max:0' : 'present|array|max:10', 'fixtures.*.topic' => 'nullable|string|max:255', 'fixtures.*.payload' => 'nullable',
            'fixtures.*.payload_base64' => 'nullable|string|max:1398104', 'fixtures.*.expect_error' => 'sometimes|boolean', 'fixtures.*.expected' => 'sometimes|array',
            'fixtures.*.source' => 'sometimes|in:mqtt,webhook,poll', 'fixtures.*.received_at' => 'sometimes|nullable|date', 'fixtures.*.http' => 'sometimes|nullable|array', 'fixtures.*.poll' => 'sometimes|nullable|array', 'fixtures.*.truncated' => 'sometimes|boolean',
            'source' => 'required|array', 'source.type' => 'required|in:platform,vendor,webhook,poll,opcua',
            'secrets' => 'sometimes|array:username,password,ca_certificate,api_key,token', 'secrets.username' => 'nullable|string|max:255', 'secrets.password' => 'nullable|string|max:4096', 'secrets.ca_certificate' => 'nullable|string|max:16384',
            'secrets.api_key' => 'nullable|string|max:4096', 'secrets.token' => 'nullable|string|max:8192',
        ])->validate();
        // Validated data keeps only keys with rules; the source settings validate their own shape.
        $v['source'] = app(SourceSettings::class)->normalize($input['source']);
        $v['code'] ??= '';
        // Validation rebuilds the samples rule by rule and can reorder them (FixtureList).
        $v['fixtures'] = FixtureList::normalize($v['fixtures']);
        abort_if(strlen(json_encode($v['fixtures'])) > 6 * 1024 * 1024, 422, 'Test fixtures are too large.');
        foreach ($v['fixtures'] as $fixture) {
            abort_unless(array_key_exists('payload', $fixture) || filled($fixture['payload_base64'] ?? null), 422, 'Each fixture requires a payload.');
        }

        return $v;
    }

    public function save(Organization $organization, array $values, int $actor, ?DeviceAdapter $adapter = null, ?int $expected = null): DeviceAdapter
    {
        $v = $this->fields($values);
        $artifact = $this->artifact($organization->id, $v['artifact_uuid'])->ensureNotArchived();
        if ($v['source']['type'] === 'opcua') {
            $v['source'] = app(PointMaps::class)->source($organization, $v['source'], $artifact, $adapter);
            // A command point's parameter accepts commands: the device type gets a revision
            // with exactly that, published here, when it does not have one (spec 040 FR-005),
            // and a state's choices are labelled with the server's names for them.
            $pointMaps = app(PointMaps::class);
            $artifact = $pointMaps->deviceTypeFor($artifact, $v['source']['point_map'], User::findOrFail($actor), $pointMaps->connection($organization, $v['source']['connection_uuid']));
            $v['artifact_uuid'] = $artifact->uuid;
        }
        $saved = $this->persist($organization, $v, $actor, $adapter, $expected, $artifact);
        if ($saved->ingest_id) {
            app(WebhookRoutes::class)->syncLater($saved);
        }

        return $saved;
    }

    /**
     * Keys of the readings an adapter publishes under `$from` that `$to` does not keep with
     * the same parameter, data type and unit. Empty when `$to` only adds or relabels.
     *
     * @return list<string>
     */
    public static function droppedReadings(DeviceProfileArtifact $from, DeviceProfileArtifact $to): array
    {
        $published = fn (DeviceProfileArtifact $artifact) => collect($artifact->definition['parameters'] ?? [])
            ->filter(fn ($p) => ($p['reports_state'] ?? true) !== false && ($p['kind'] ?? null) !== 'derived')
            ->keyBy('key');
        $next = $published($to);

        return $published($from)
            ->reject(fn ($p, $key) => ($n = $next->get($key)) !== null
                && ($n['uuid'] ?? null) === ($p['uuid'] ?? null)
                && ($n['data_type'] ?? null) === ($p['data_type'] ?? null)
                && ($n['unit'] ?? null) === ($p['unit'] ?? null))
            ->keys()->values()->all();
    }

    private function persist(Organization $organization, array $v, int $actor, ?DeviceAdapter $adapter, ?int $expected, DeviceProfileArtifact $artifact): DeviceAdapter
    {
        return DB::transaction(function () use ($organization, $v, $actor, $adapter, $expected, $artifact) {
            Organization::whereKey($organization->id)->lockForUpdate()->firstOrFail();
            if ($adapter) {
                $adapter = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
                abort_unless($adapter->organization_id === $organization->id, 404);
                abort_unless($adapter->draft_revision === $expected, 409, 'The adapter changed. Refresh before saving.');
                abort_if($adapter->status === 'pending', 409, 'Wait for the current deployment.');
                $draft = $this->current($adapter);
            } else {
                $adapter = new DeviceAdapter(['uuid' => $v['request_uuid'] ?? (string) Str::uuid(), 'organization_id' => $organization->id, 'created_by' => $actor]);
                $draft = null;
            }
            // Active installations keep their configured profile revision. The adapter may move
            // to another revision of the same profile that keeps every reading it publishes, so
            // the active devices' mappings still match; new readings wait for each device's upgrade.
            if ($adapter->exists && $adapter->device_profile_artifact_id !== $artifact->id
                && DeviceInstallation::whereIn('device_adapter_candidate_id', $adapter->candidates()->select('id'))->whereNull('ended_at')->exists()) {
                $current = $adapter->artifact;
                abort_unless($current->device_profile_id === $artifact->device_profile_id, 422, 'Create a separate adapter for a different profile while devices are active.');
                $missing = self::droppedReadings($current, $artifact);
                abort_if($missing !== [], 422, 'Active devices use '.implode(', ', $missing).', which this revision drops or changes. Choose a revision that keeps them, or create a separate adapter.');
            }
            $previousType = $adapter->source['type'] ?? null;
            // Credentials belong to one kind of source; a broker password never becomes an API key.
            $secrets = $previousType === $v['source']['type'] ? ($adapter->secrets ?? []) : [];
            if (isset($v['secrets'])) {
                foreach ($v['secrets'] as $key => $value) {
                    if ($value !== null && $value !== '') {
                        $secrets[$key] = $value;
                    }
                }
            }
            if (in_array($v['source']['type'], ['platform', 'webhook'], true)) {
                $secrets = ['password' => $previousType === $v['source']['type'] ? ($secrets['password'] ?? Str::random(48)) : Str::random(48)];
            } elseif ($v['source']['type'] === 'poll') {
                $secrets = array_intersect_key($secrets, array_flip(['api_key', 'token', 'username', 'password', 'ca_certificate']));
            } elseif ($v['source']['type'] === 'opcua') {
                // The connection keeps its own secrets; each revision snapshots them below.
                $secrets = [];
            } else {
                $secrets = array_intersect_key($secrets, array_flip(['username', 'password', 'ca_certificate']));
            }
            if ($v['source']['type'] === 'webhook' && ! $adapter->ingest_id) {
                $adapter->ingest_id = Str::random(32);
            }
            // draft_revision counts saves, so a stale page or proposal is refused. The revision
            // row is the draft: it is edited in place until a deployment uses it, and only then
            // does the next save open a new numbered revision (ADR-055).
            $adapter->fill(['name' => $v['name'], 'device_profile_artifact_id' => $artifact->id, 'draft_revision' => ($adapter->draft_revision ?? 0) + 1, 'code' => $v['code'], 'fixtures' => $v['fixtures'], 'source' => $v['source'], 'secrets' => $secrets])->save();
            $definition = ['name' => $v['name'], 'code' => $v['code'], 'fixtures' => $v['fixtures'], 'source' => $v['source'], 'artifact_uuid' => $artifact->uuid, 'profile_hash' => $artifact->definition_hash];
            $snapshot = $secrets;
            if ($v['source']['type'] === 'opcua') {
                // A revision carries the connection as it was saved: its settings in the
                // definition (so a changed certificate makes a new revision) and its secrets
                // in the encrypted snapshot (spec 038 T049).
                $connection = AdapterConnection::where('organization_id', $organization->id)->where('uuid', $v['source']['connection_uuid'])->firstOrFail();
                $payload = app(Connections::class)->payload($connection);
                $definition['connection'] = $payload['connection'];
                $snapshot = $payload['secrets'];
                $adapter->adapter_connection_id = $connection->id;
            } else {
                $adapter->adapter_connection_id = null;
            }
            $adapter->save();
            $hash = hash('sha256', app(CanonicalJson::class)->encode($definition));
            if ($draft && ! $this->deployed($adapter, $draft)) {
                // The same content keeps its test result; anything else must be tested again.
                $draft->update(['content_hash' => $hash, 'definition' => $definition, 'secret_snapshot' => $snapshot,
                    ...($draft->content_hash === $hash ? [] : ['test_result' => null, 'tested_at' => null])]);
            } else {
                $draft = AdapterRevision::create(['device_adapter_id' => $adapter->id, 'revision' => ($draft?->revision ?? 0) + 1, 'content_hash' => $hash, 'definition' => $definition, 'secret_snapshot' => $snapshot, 'created_by' => $actor]);
            }
            DeviceAudit::record('device.adapter.draft.saved', $organization->id, $actor, $adapter->uuid, ['draft_revision' => $adapter->draft_revision, 'revision' => $draft->revision]);

            return $adapter->fresh();
        });
    }

    /** The newest revision: the draft, or the deployed revision when nothing was saved since. */
    public function current(DeviceAdapter $adapter): AdapterRevision
    {
        return $adapter->revisions()->orderByDesc('revision')->firstOrFail();
    }

    /** A revision a deployment has used (or is using) stays as it was deployed. */
    public function deployed(DeviceAdapter $adapter, AdapterRevision $revision): bool
    {
        return in_array($revision->uuid, [$adapter->applied_revision_uuid, $adapter->desired_revision_uuid], true)
            || AdapterOperation::where('revision_uuid', $revision->uuid)->exists();
    }

    public function tenant(Organization $organization): AdapterTenant
    {
        return DB::transaction(function () use ($organization) {
            DB::table('organizations')->orderBy('id')->lockForUpdate()->get(['id']);
            if ($tenant = AdapterTenant::where('organization_id', $organization->id)->first()) {
                return $tenant;
            }
            $port = max((int) config('adapters.port_base'), (AdapterTenant::max('listen_port') ?? (int) config('adapters.port_base') - 1) + 1);
            abort_if($port > (int) config('adapters.port_limit'), 503, 'Tenant MQTT endpoint capacity reached.');

            return AdapterTenant::create(['organization_id' => $organization->id, 'listen_port' => $port, 'runtime_token' => Str::random(64), 'ingress_admin_password' => Str::random(64)]);
        });
    }

    public function tenantPayload(AdapterTenant $tenant): array
    {
        return [...$tenant->only(['uuid', 'listen_port']), 'runtime_token' => $tenant->runtime_token, 'ingress_admin_password' => $tenant->ingress_admin_password];
    }

    public function test(DeviceAdapter $adapter, int $expected): array
    {
        abort_unless($adapter->draft_revision === $expected, 409, 'Save and test the latest draft.');
        $revision = $this->current($adapter);
        $hash = $revision->content_hash;
        $source = $revision->definition['source'];
        // An OPC UA source is tested by its review check: every point found and read once.
        $result = $source['type'] === 'opcua'
            ? app(PointMaps::class)->check($adapter, $source)
            : app(AdapterManager::class)->request('/test', ['code' => $revision->definition['code'], 'fixtures' => FixtureList::normalize($revision->definition['fixtures'] ?? []), 'profile' => $adapter->artifact->definition]);
        DB::transaction(function () use ($adapter, $revision, $result, $expected, $hash) {
            $locked = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
            abort_unless($locked->draft_revision === $expected && $revision->fresh()->content_hash === $hash, 409, 'The draft changed while tests ran.');
            $revision->update(['test_result' => $result, 'tested_at' => now()]);
        });

        return $result;
    }

    public function gateway(DeviceAdapter $adapter): SparkplugGateway
    {
        $gateway = DB::transaction(function () use ($adapter) {
            Organization::whereKey($adapter->organization_id)->lockForUpdate()->firstOrFail();
            if ($adapter->fresh()->sparkplug_gateway_id) {
                return $adapter->fresh()->gateway;
            }
            $organization = Organization::findOrFail($adapter->organization_id);
            $connection = SparkplugConnection::firstOrCreate(['group_id' => 'adapters-'.$organization->uuid], ['organization_id' => $organization->id, 'name' => 'Device adapter connections', 'host_id' => 'adapter-host-'.$organization->uuid, 'username' => 'host-'.Str::uuid(), 'password' => Str::random(48)]);
            $gateway = SparkplugGateway::create(['organization_id' => $organization->id, 'sparkplug_connection_id' => $connection->id, 'name' => $adapter->name, 'edge_node_id' => 'adapter-'.$adapter->uuid, 'username' => 'edge-'.Str::uuid(), 'password' => Str::random(48)]);
            $adapter->update(['sparkplug_gateway_id' => $gateway->id]);

            return $gateway;
        });
        $provisioner = app(BrokerProvisioner::class);
        if ($gateway->connection->status !== 'ready') {
            $provisioner->connection($gateway->connection);
        }$provisioner->gateway($gateway);

        return $gateway->fresh();
    }

    public function deploy(AdapterOperation $operation): void
    {
        $adapter = $operation->adapter;
        $organization = Organization::findOrFail($adapter->organization_id);
        $tenant = $this->tenant($organization);
        $revision = $adapter->revisions()->where('uuid', $operation->revision_uuid)->firstOrFail();
        abort_unless($revision->tested_at && ($revision->test_result['valid'] ?? false), 422, 'This revision has not passed decoder tests.');
        $gateway = $this->gateway($adapter);
        $source = [...$revision->definition['source'], ...($revision->secret_snapshot ?? [])];
        if ($revision->definition['source']['type'] === 'opcua') {
            // The connection as this revision saved it, with its secrets, and the
            // organization's private ranges as they are now (spec 038 PR 5).
            $connection = AdapterConnection::findOrFail($adapter->adapter_connection_id);
            $current = app(Connections::class)->payload($connection);
            $saved = $revision->definition['connection'];
            // Trusting a server's certificate is a person's decision recorded on the
            // connection, not part of the point map: the revision runs with the certificate
            // accepted last for the same address, so accepting a renewed one redeploys the
            // applied revision as it is (FR-012, T078).
            if ($current['connection']['endpoint_url'] === $saved['endpoint_url'] && filled($current['connection']['server_fingerprint'])) {
                $saved['server_fingerprint'] = $current['connection']['server_fingerprint'];
            }
            // Writing is a person's decision recorded on the connection too: the write
            // sign-in travels only while every switch is on, as it is now (spec 040).
            $writing = app(BuildingWrites::class)->deployment($connection, $revision->definition['source']['point_map']);
            $source = ['type' => 'opcua', 'point_map' => $revision->definition['source']['point_map'], 'connection' => $saved,
                'secrets' => [...($revision->secret_snapshot ?? []), ...($writing['secrets'] ?? [])], 'private_ranges' => $current['private_ranges'], 'platform_ranges' => $current['platform_ranges'],
                ...(isset($writing['write']) ? ['write' => $writing['write']] : [])];
        }
        $artifact = $this->artifact($adapter->organization_id, $revision->definition['artifact_uuid']);
        if ($source['type'] === 'vendor' && $operation->action !== 'pause') {
            app(AdapterManager::class)->request('/connection-test', $source);
        }
        $extra = ['retention_days' => (int) app(RetentionService::class)->effective($organization)['days']];
        if ($source['type'] === 'poll') {
            $extra['cursor'] = ['generation' => $adapter->cursor_generation, 'start_at' => $adapter->cursor_start?->toIso8601String(), 'fallback' => $adapter->poll_state['cursor']['value'] ?? null];
        }
        $ca = config('devices.ca_file');
        $upstream = ['url' => config('devices.broker_url'), 'username' => $gateway->username, 'password' => $gateway->password, 'ca_certificate' => $ca && is_file($ca) ? file_get_contents($ca) : null, 'group_id' => $gateway->connection->group_id, 'host_id' => $gateway->connection->host_id, 'edge_node_id' => $gateway->edge_node_id];
        $bindings = DeviceInstallation::whereIn('device_adapter_candidate_id', $adapter->candidates()->select('id'))->whereNull('ended_at')->get()->map(function ($binding) {
            $candidate = AdapterCandidate::findOrFail($binding->device_adapter_candidate_id);

            return ['installation_uuid' => $binding->uuid, 'source_device_id' => $candidate->source_device_id, 'virtual_device_uuid' => $binding->device->uuid];
        })->all();
        $credentials = AdapterCredential::where('device_adapter_id', $adapter->id)->whereNull('revoked_at')->get()->map(fn ($credential) => ['username' => $credential->username, 'password' => $credential->password])->all();
        $result = app(AdapterManager::class)->request('/deploy', ['tenant' => $this->tenantPayload($tenant), 'action' => $operation->action, 'adapter_uuid' => $adapter->uuid, 'name' => $adapter->name, 'revision_uuid' => $revision->uuid, 'code' => $revision->definition['code'], 'source' => $source, 'profile' => $artifact->definition, 'upstream' => $upstream, 'bindings' => $bindings, 'hardware_credentials' => $source['type'] === 'platform' ? $credentials : [], ...$extra]);
        abort_unless($result['applied'] ?? false, 503, 'The runtime has not acknowledged the revision.');
        DB::transaction(function () use ($adapter, $tenant, $operation, $revision, $result) {
            $locked = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
            abort_unless($locked->desired_revision_uuid === $revision->uuid, 409, 'Deployment was superseded.');
            $locked->update(['applied_revision_uuid' => $revision->uuid, 'status' => $operation->action === 'pause' ? 'paused' : 'running', 'diagnostic' => null]);
            $tenant->update(['status' => 'ready', 'ca_certificate' => $result['ca_certificate'], 'broker_url' => $result['broker_url'], 'diagnostic' => null]);
            $operation->update(['status' => 'applied', 'diagnostic' => null]);
        });
        if ($adapter->fresh()->ingest_id) {
            app(WebhookRoutes::class)->sync($adapter->fresh());
        }
        if ($revision->definition['source']['type'] === 'opcua' && $operation->action === 'deploy') {
            // The devices already collected follow the revision's command points (spec 040).
            // The deployment stands whatever happens here; a device left behind is logged.
            try {
                app(PointMaps::class)->carryCommands($adapter->fresh(), $revision, (int) $operation->created_by);
            } catch (\Throwable $exception) {
                Log::warning('Command points were not carried to the collected devices.', ['adapter_uuid' => $adapter->uuid, 'reason' => $exception->getMessage()]);
            }
        }
    }

    public function operation(DeviceAdapter $adapter, string $action, int $actor, ?string $revisionUuid = null, ?string $requestUuid = null): AdapterOperation
    {
        return DB::transaction(function () use ($adapter, $action, $actor, $revisionUuid, $requestUuid) {
            $locked = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
            $revision = $revisionUuid ? $locked->revisions()->where('uuid', $revisionUuid)->firstOrFail() : $this->current($locked);
            if ($requestUuid && ($existing = AdapterOperation::where('uuid', $requestUuid)->first())) {
                abort_unless($existing->device_adapter_id === $locked->id && $existing->created_by === $actor, 404);
                abort_unless($existing->action === $action && $existing->revision_uuid === $revision->uuid, 409, 'This operation request was already used.');

                return $existing;
            }
            abort_if($locked->status === 'pending', 409, 'Wait for the current deployment.');
            abort_unless($revision->tested_at && ($revision->test_result['valid'] ?? false), 422, 'Test this exact revision before deployment.');
            if (($revision->definition['source']['type'] ?? null) === 'opcua' && $action !== 'pause') {
                $state = AdapterConnection::whereKey($locked->adapter_connection_id)->value('state');
                abort_if($state === 'paused', 409, 'The connection is paused. Resume it before collecting.');
                // The organization's point limit (FR-037), counted when a new map goes live;
                // redeploying what already runs is never refused.
                if ($revision->uuid !== $locked->applied_revision_uuid) {
                    $limit = app(PointMaps::class)->limit(Organization::findOrFail($locked->organization_id), $revision->definition['source']['point_map'] ?? [], $locked);
                    abort_if($limit['over'] > 0, 422, "This point map is {$limit['over']} ".Str::plural('point', $limit['over'])." over this organization's limit of {$limit['max']}. Remove points or ask the platform operator for a higher limit.");
                }
            }
            $operation = AdapterOperation::create(['uuid' => $requestUuid ?? (string) Str::uuid(), 'organization_id' => $locked->organization_id, 'device_adapter_id' => $locked->id, 'revision_uuid' => $revision->uuid, 'action' => $action, 'status' => 'queued', 'created_by' => $actor]);
            $locked->update(['desired_revision_uuid' => $revision->uuid, 'status' => 'pending']);
            DeviceAudit::record('device.adapter.'.$action.'.requested', $locked->organization_id, $actor, $locked->uuid, ['operation_uuid' => $operation->uuid, 'revision_uuid' => $revision->uuid]);

            return $operation;
        });
    }

    /**
     * Activates a source. $redeploy false leaves the redeployment to the caller, which
     * activates several and redeploys once (spec 038, research R14).
     */
    public function activate(AdapterCandidate $candidate, ?string $deviceUuid, string $name, int $actor, bool $keepLastReadings = false, bool $redeploy = true): DeviceInstallation
    {
        if ($candidate->installation) {
            $this->ensureHere($candidate);
            abort_unless(! $deviceUuid || $candidate->installation->device->uuid === $deviceUuid, 409, 'This physical source already has an installation.');

            return $candidate->installation;
        }
        $adapter = $candidate->adapter;
        abort_unless($adapter->status === 'running' && $adapter->applied_revision_uuid, 422, 'Deploy the adapter before activating devices.');
        $birth = DiscoveryCandidate::where('sparkplug_gateway_id', $adapter->sparkplug_gateway_id)->where('source_device_id', $candidate->sparkplug_device_id)->first();
        abort_unless($birth, 422, 'Wait for a live Sparkplug birth message. Retained previews cannot activate a device.');

        return DB::transaction(function () use ($candidate, $adapter, $birth, $deviceUuid, $name, $actor, $keepLastReadings, $redeploy) {
            $adapter = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
            $candidate = AdapterCandidate::whereKey($candidate->id)->lockForUpdate()->firstOrFail();
            if ($candidate->installation) {
                $this->ensureHere($candidate);
                abort_unless(! $deviceUuid || $candidate->installation->device->uuid === $deviceUuid, 409, 'This physical source already has an installation.');

                return $candidate->installation;
            }
            abort_unless($adapter->status === 'running', 409, 'Wait for the current adapter deployment.');
            $device = $deviceUuid ? Device::where('organization_id', $adapter->organization_id)->where('uuid', $deviceUuid)->lockForUpdate()->firstOrFail() : Device::create(['organization_id' => $adapter->organization_id, 'name' => $name, 'code' => 'device-'.Str::uuid(), 'created_by' => $actor, 'updated_by' => $actor]);
            $device = $device->fresh();
            abort_if($device->lifecycle === 'archived' || $device->applied_configuration_uuid || $device->desired_configuration_uuid || $device->last_applied_configuration_uuid, 422, 'Select an inactive virtual device. Replacement with counter adjustments is a separate workflow.');
            $installation = $this->install($candidate, $adapter, $device, $actor, $keepLastReadings);
            // Only the readings this source has reported: the adapter announces the fields its
            // decoder has seen, and the rest join when the device's configuration is upgraded.
            $reported = collect($birth->metrics)->pluck('name');
            $mappings = PointMaps::mappings($adapter->artifact, $reported, PointMaps::appliedMap($adapter));
            abort_if($mappings === [], 422, $candidate->source_device_id.' has not reported any reading of '.$adapter->name.'’s profile yet. Activate it once it reports.');
            $service = app(DeviceConfigurationService::class);
            $device = $service->saveDraft($device, ['artifact_uuid' => $adapter->artifact->uuid, 'candidate_uuid' => $birth->uuid, 'birth_revision' => $birth->birth_revision, 'mappings' => $mappings], $device->draft_revision, $actor);
            $service->activate($device, $device->draft_revision, $actor);
            $candidate->update(['status' => 'activated']);
            if ($redeploy) {
                $operation = $this->operation($adapter->fresh(), 'deploy', $actor, $adapter->applied_revision_uuid);
                DeployAdapter::dispatch($operation->id)->afterCommit();
            }

            return $installation;
        });
    }

    /**
     * Each source's name for people: for an OPC UA data source its equipment's display
     * name, with the names of its parents added until it is unique within the data source
     * ("L03-Z2 / L03-VAV-2"); the path stays the source id (spec 038 T071). Other sources
     * are named by their source id.
     *
     * @return array<string, string> source id => name
     */
    public static function sourceNames(DeviceAdapter $adapter): array
    {
        $equipment = ($adapter->source['type'] ?? null) === 'opcua' ? ($adapter->source['point_map']['equipment'] ?? []) : [];
        $paths = [];
        foreach ($equipment as $e) {
            $segments = array_values(array_filter(explode('/', (string) $e['source_id']), 'strlen'));
            $paths[$e['source_id']] = [($e['display_name'] ?? '') !== '' ? $e['display_name'] : (end($segments) ?: $e['source_id']), array_slice($segments, 0, -1)];
        }
        $depth = array_fill_keys(array_keys($paths), 0);
        for (; ;) {
            $names = [];
            foreach ($paths as $id => [$display, $parents]) {
                $names[$id] = implode(' / ', [...array_slice($parents, count($parents) - $depth[$id]), $display]);
            }
            $counts = array_count_values($names);
            $changed = false;
            foreach ($names as $id => $name) {
                if ($counts[$name] > 1 && $depth[$id] < count($paths[$id][1])) {
                    $depth[$id]++;
                    $changed = true;
                }
            }
            if (! $changed) {
                return array_map('strval', $names);
            }
        }
    }

    /** A source in use in another organization names it and shows nothing of its device (spec 031). */
    private function ensureHere(AdapterCandidate $candidate): void
    {
        $device = $candidate->installation->device;
        abort_if($device->organization_id !== $candidate->adapter->organization_id, 409, 'This source is in use in '.Organization::withTrashed()->whereKey($device->organization_id)->value('name').'.');
    }

    /**
     * Installs a device on an adapter source: the adapter's publisher stamps its readings
     * with this installation once the adapter is next deployed. The installation belongs
     * to the adapter's organization, wherever the device is (spec 031, research R3).
     */
    public function install(AdapterCandidate $candidate, DeviceAdapter $adapter, Device $device, int $actor, bool $keepsLastReadings = false): DeviceInstallation
    {
        abort_if(DeviceInstallation::where('device_id', $device->id)->whereNull('ended_at')->exists(), 409, 'The virtual device already has an active physical installation.');

        return DeviceInstallation::create(['organization_id' => $adapter->organization_id, 'device_id' => $device->id, 'device_adapter_candidate_id' => $candidate->id, 'adapter_revision_uuid' => $adapter->applied_revision_uuid, 'manufacturer_serial' => $candidate->source_device_id, 'started_at' => now(), 'keeps_last_readings' => $keepsLastReadings, 'created_by' => $actor]);
    }

    /**
     * Redeploys each adapter once with its running revision, so its publisher stamps the
     * installations a move ended and started (spec 031, research R3). A paused adapter
     * stays paused. Called after commit; an adapter that is mid-deployment or not running
     * takes the new installations with its next deployment.
     *
     * @param  list<int>  $adapterIds
     */
    public function redeployOnce(array $adapterIds, int $actor): void
    {
        foreach (DeviceAdapter::whereIn('id', array_values(array_unique($adapterIds)))->get() as $adapter) {
            // A failed or never deployed adapter sends nothing; a pending one is refused below and logged.
            if ($adapter->status === 'failed' || ! $adapter->applied_revision_uuid) {
                continue;
            }
            try {
                $operation = $this->operation($adapter, $adapter->status === 'paused' ? 'pause' : 'deploy', $actor, $adapter->applied_revision_uuid);
                DeployAdapter::dispatch($operation->id)->afterCommit();
            } catch (HttpExceptionInterface $exception) {
                Log::warning('An adapter was not redeployed.', ['adapter_uuid' => $adapter->uuid, 'reason' => $exception->getMessage()]);
            }
        }
    }

    /**
     * Why the adapter cannot be deleted, or null when nothing uses it. A device activated
     * through it keeps its history tied to the adapter, and devices or onboardings may
     * use sources its managed gateway reported.
     */
    public function inUse(DeviceAdapter $adapter): ?string
    {
        $devices = DeviceInstallation::whereIn('device_adapter_candidate_id', $adapter->candidates()->select('id'))->count();
        if ($devices) {
            return $devices === 1 ? 'A device was activated through this adapter.' : $devices.' devices were activated through this adapter.';
        }
        $gateway = $adapter->sparkplug_gateway_id;
        if ($gateway && (DeviceOnboarding::where('sparkplug_gateway_id', $gateway)->exists()
            || Device::whereIn('device_discovery_candidate_id', DiscoveryCandidate::where('sparkplug_gateway_id', $gateway)->select('id'))->exists())) {
            return 'Devices were added from sources this adapter reported.';
        }

        return null;
    }

    /**
     * Deletes an adapter that nothing uses. The runtime goes first, so nothing keeps
     * running for a deleted adapter: its flow, broker identities, webhook route and
     * runtime state, then its gateway's platform broker identity. The records follow
     * in one transaction; revisions, samples, secrets, deliveries and runs cascade.
     */
    public function delete(DeviceAdapter $adapter, int $actor): void
    {
        abort_if($adapter->status === 'pending', 409, 'Wait for the current deployment to finish.');
        if ($reason = $this->inUse($adapter)) {
            abort(409, $reason.' Adapters in use cannot be deleted.');
        }
        $tenant = AdapterTenant::where('organization_id', $adapter->organization_id)->first();
        $usernames = AdapterCredential::where('device_adapter_id', $adapter->id)->pluck('username')->all();
        if ($tenant && ($adapter->applied_revision_uuid || $adapter->ingest_id || $usernames)) {
            app(AdapterManager::class)->request('/remove', ['tenant' => $this->tenantPayload($tenant), 'adapter_uuid' => $adapter->uuid, 'usernames' => $usernames]);
        }
        $gateway = $adapter->gateway;
        if ($gateway) {
            app(BrokerProvisioner::class)->revoke($gateway);
        }
        DB::transaction(function () use ($adapter, $gateway, $actor) {
            $locked = DeviceAdapter::whereKey($adapter->id)->lockForUpdate()->firstOrFail();
            abort_if($locked->status === 'pending' || $this->inUse($locked), 409, 'The adapter changed while it was being deleted. Reload and try again.');
            $locked->delete();
            if ($gateway) {
                DiscoveryCandidate::where('sparkplug_gateway_id', $gateway->id)->delete();
                $gateway->delete();
            }
            DeviceAudit::record('device.adapter.deleted', $locked->organization_id, $actor, $locked->uuid, ['name' => $locked->name]);
        });
    }

    public function view(DeviceAdapter $adapter): array
    {
        $current = $this->current($adapter);
        $inUse = $this->inUse($adapter);

        return [...$adapter->only(['uuid', 'name', 'code', 'fixtures', 'source', 'draft_revision', 'status', 'diagnostic', 'health', 'applied_revision_uuid', 'desired_revision_uuid']),
            'artifact_uuid' => $adapter->artifact->uuid, 'profile_name' => $adapter->artifact->profile->name, 'profile' => $adapter->artifact->definition,
            'credentials_configured' => collect($adapter->secrets ?? [])->filter(fn ($value, $key) => $key !== 'ca_certificate' && filled($value))->isNotEmpty(),
            'saved_secrets' => collect(['api_key', 'token', 'username', 'password', 'ca_certificate'])->mapWithKeys(fn ($key) => [$key => filled($adapter->secrets[$key] ?? null)])->all(),
            ...app(AdapterDiagnostics::class)->summary($adapter),
            'revision' => $current->only(['uuid', 'revision', 'content_hash', 'tested_at', 'test_result']),
            'revisions' => $adapter->revisions()->latest('revision')->limit(30)->get()->map(fn ($r) => $r->only(['uuid', 'revision', 'content_hash', 'tested_at', 'test_result'])),
            'operations' => AdapterOperation::where('device_adapter_id', $adapter->id)->latest()->latest('id')->limit(10)->get()->map(fn ($o) => $o->only(['uuid', 'action', 'status', 'diagnostic', 'revision_uuid', 'created_at'])),
            'deletion' => ['allowed' => $inUse === null, 'reason' => $inUse],
            'opcua' => $this->opcuaView($adapter)];
    }

    /**
     * An OPC UA data source's connection as its overview shows it (spec 038 US5, T081):
     * the connection's state and the last problems, this source's counts and refused
     * points, a certificate waiting for review and certificates about to expire. No secrets.
     */
    private function opcuaView(DeviceAdapter $adapter): ?array
    {
        if (($adapter->source['type'] ?? null) !== 'opcua' || ! $adapter->adapter_connection_id) {
            return null;
        }
        $connection = AdapterConnection::find($adapter->adapter_connection_id);
        if (! $connection) {
            return null;
        }
        $view = $connection->view();

        return [
            'connection' => [
                ...array_intersect_key($view, array_flip(['uuid', 'name', 'endpoint_url', 'security_label', 'state', 'status', 'server_certificate', 'pending_server_certificate', 'client_certificate', 'certificate_notices'])),
                // The data sources collecting through it; drafts nobody deployed are not counted.
                'data_sources' => DeviceAdapter::where('adapter_connection_id', $connection->id)->whereNotNull('applied_revision_uuid')->count(),
            ],
            'source' => app(ConnectionStatus::class)->forSource($connection, $adapter->uuid),
        ];
    }
}
