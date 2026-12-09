<?php

declare(strict_types=1);

namespace App\Domain\Devices\Services;

use App\Domain\Billing\Services\DeviceLimit;
use App\Domain\DeviceAdapters\Models\AdapterCandidate;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\DeviceProfiles\Services\IngressConversion;
use App\Domain\DeviceProfiles\Support\CanonicalJson;
use App\Domain\Devices\Models\Device;
use App\Domain\Devices\Models\DeviceMoveDevice;
use App\Domain\Devices\Models\DiscoveryCandidate;
use App\Domain\Shared\Models\Organization;
use Carbon\CarbonImmutable;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

final class DeviceConfigurationService
{
    /** Why a device in a move takes no other change until the move ends (spec 031). */
    public const MOVING = 'This device is being moved to another organization. Wait for the move to finish.';

    public function __construct(private readonly RuntimeClient $runtime, private readonly CanonicalJson $canonical, private readonly DeviceLimit $limit) {}

    public function locked(Device $device, int $revision, callable $action): mixed
    {
        return DB::transaction(function () use ($device, $revision, $action) {
            $locked = Device::query()->lockForUpdate()->findOrFail($device->id);
            abort_unless($locked->draft_revision === $revision, 409, 'The device changed. Refresh and review the latest revision.');
            abort_if($locked->lifecycle === 'archived', 422, 'Archived devices are read-only.');
            abort_if(DeviceMoveDevice::where('outstanding_key', $locked->id)->exists(), 409, self::MOVING);

            return $action($locked);
        });
    }

    public function artifact(Device $device, string $uuid): DeviceProfileArtifact
    {
        return DeviceProfileArtifact::query()->where('uuid', $uuid)->whereHas('profile', fn ($q) => $q->where('organization_id', $device->organization_id))->firstOrFail();
    }

    public function saveDraft(Device $device, array $draft, int $revision, int $actor): Device
    {
        return $this->locked($device, $revision, function (Device $locked) use ($draft, $actor) {
            $artifact = $this->artifact($locked, $draft['artifact_uuid'])->ensureNotArchived();
            $previous = $locked->configurations()->first();
            if ($previous) {
                abort_unless($previous->artifact->device_profile_id === $artifact->device_profile_id, 422, 'Choose a revision of the device’s existing profile.');
            }
            if ($draft['candidate_uuid'] ?? null) {
                // Its own organization's source, or the hosted source it already holds (spec 031).
                $candidate = app(Pipes::class)->allowsSource($locked, $draft['candidate_uuid']);
                abort_if($candidate->status === 'rejected', 422, 'Restore this discovery candidate before using it.');
                $this->ensureNotAdapterSource($locked, $candidate);
                abort_if(Device::query()->where('reserved_source_uuid', $candidate->uuid)->whereKeyNot($locked->id)->exists(), 409, 'This source is already assigned to another device.');
                $claimant = $candidate->setupDevice();
                abort_if($claimant && $claimant->id !== $locked->id, 409, 'This source is being set up as another device.');
                if ($locked->applied_configuration_uuid) {
                    abort_unless($locked->reserved_source_uuid === $candidate->uuid, 422, 'Deactivate before selecting a different source.');
                }
                $locked->device_discovery_candidate_id = $candidate->id;
                $locked->reserved_source_uuid = $candidate->uuid;
            }
            $locked->forceFill(['draft' => $draft, 'draft_revision' => $locked->draft_revision + 1, 'updated_by' => $actor])->save();
            DeviceAudit::record('device.configuration.saved', $locked->organization_id, $actor, $locked->uuid, ['draft_revision' => $locked->draft_revision]);

            return $locked->fresh();
        });
    }

    /**
     * A source an adapter's gateway reported belongs to the device activated through
     * that adapter, so its readings keep their installation and revision. Devices that
     * already hold the source keep working.
     */
    private function ensureNotAdapterSource(Device $device, DiscoveryCandidate $candidate): void
    {
        $adapter = DeviceAdapter::where('sparkplug_gateway_id', $candidate->sparkplug_gateway_id)->first();
        if (! $adapter || $device->reserved_source_uuid === $candidate->uuid) {
            return;
        }
        $installed = DeviceInstallation::where('device_id', $device->id)->whereNull('ended_at')
            ->whereIn('device_adapter_candidate_id', AdapterCandidate::where('device_adapter_id', $adapter->id)->where('sparkplug_device_id', $candidate->source_device_id)->select('id'))->exists();
        abort_unless($installed, 422, 'This source comes through the adapter "'.$adapter->name.'". Activate it from the adapter, which sets the device up in one step.');
    }

    public function compile(Device $device): array
    {
        $draft = $device->draft ?? [];
        abort_unless(! empty($draft['artifact_uuid']), 422, 'Select a published profile revision before validating or activating.');
        $artifact = $this->artifact($device, $draft['artifact_uuid']);
        $candidate = $device->candidate;
        abort_unless($candidate && $candidate->uuid === ($draft['candidate_uuid'] ?? null), 422, 'Select a discovered source.');
        abort_unless($candidate->birth_revision === ($draft['birth_revision'] ?? null), 409, 'The source has a new birth certificate. Review its metrics before activating.');
        $parameters = collect($artifact->definition['parameters'])->keyBy('uuid');
        $metrics = collect($candidate->metrics)->keyBy('name');
        $gateway = $candidate->gateway;
        $installation = DeviceInstallation::where('device_id', $device->id)->whereNull('ended_at')->first();
        $mappings = [];
        $used = [];
        $errors = [];
        foreach ($draft['mappings'] ?? [] as $i => $mapping) {
            $parameter = $parameters->get($mapping['parameter_uuid']);
            $metric = $metrics->get($mapping['metric']);
            if (! $parameter || ! $parameter['reports_state'] || $parameter['kind'] === 'derived') {
                $errors["mappings.$i"] = 'A mapping points to a parameter this profile revision does not report. Choose another parameter or remove the mapping.';

                continue;
            }
            if (! $metric) {
                // One problem per parameter: a mapping to a missing metric is not also "unmapped".
                $used[$parameter['uuid']] = true;
                $errors["mappings.$i"] = $parameter['label'].' is mapped to '.$mapping['metric'].', which this source has not reported.';

                continue;
            }
            if (isset($used[$parameter['uuid']])) {
                $errors["mappings.$i"] = 'Each parameter can have only one input mapping.';
            }
            $used[$parameter['uuid']] = true;
            $conversion = app(IngressConversion::class)->resolve($parameter, $mapping, "mappings.$i");
            $allowed = self::acceptedDatatypes($parameter['data_type'], $conversion['ingress_conversion'] !== null);
            if (! in_array($metric['datatype'], $allowed, true)) {
                $errors["mappings.$i"] = $parameter['label'].' expects '.$parameter['data_type'].', but this source reports '.$metric['name'].' as '.$metric['datatype'].'.';
            }
            $commandMetric = $mapping['command_metric'] ?? null;
            if ($commandMetric && (! $parameter['accepts_command'] || ! isset($metrics[$commandMetric]) || ! in_array($metrics[$commandMetric]['datatype'], $allowed, true))) {
                $errors["mappings.$i.command_metric"] = 'Commands require a writable profile parameter and a compatible discovered target metric.';
            }
            $mappings[] = $conversion + ['parameter_uuid' => $parameter['uuid'], 'metric' => $metric['name'], 'datatype' => $metric['datatype'],
                // A command metric the source never reported is refused above, not read.
                'command_metric' => $commandMetric, 'command_datatype' => $commandMetric && isset($metrics[$commandMetric]) ? $metrics[$commandMetric]['datatype'] : null];
        }
        foreach ($parameters as $parameter) {
            if (! $parameter['reports_state'] || $parameter['kind'] === 'derived' || isset($used[$parameter['uuid']])) {
                continue;
            }
            // An adapter announces only the fields its decoder has seen, so a reading this
            // source has not reported yet (a tracker without the IO harness never reports
            // its inputs) stays unmapped until the device's configuration is upgraded.
            if ($installation && ! $metrics->has($parameter['key'])) {
                continue;
            }
            $errors['mappings.'.$parameter['uuid']] = 'Map '.$parameter['label'].' to one of this source\'s metrics before activation.';
        }
        if ($errors) {
            throw ValidationException::withMessages($errors);
        }
        $binding = null;
        if ($installation) {
            $physical = AdapterCandidate::findOrFail($installation->device_adapter_candidate_id);
            abort_unless($physical->sparkplug_device_id === $candidate->source_device_id && $physical->adapter->sparkplug_gateway_id === $gateway->id, 422, 'The selected source differs from the active hardware installation.');
            $binding = ['installation_uuid' => $installation->uuid, 'adapter_uuid' => $physical->adapter->uuid, 'manufacturer_serial' => $installation->manufacturer_serial];
        }

        return [
            ...($binding ? ['adapter' => $binding] : []),
            'schema_version' => 'device-configuration.v2', 'device_uuid' => $device->uuid,
            'organization_uuid' => $device->organization->uuid, 'profile_artifact_uuid' => $artifact->uuid,
            'profile_hash' => $artifact->definition_hash, 'profile_canonical_json' => $this->canonical->encode($artifact->definition),
            'source' => ['connection_uuid' => $gateway->connection->uuid, 'candidate_uuid' => $candidate->uuid,
                'group_id' => $gateway->connection->group_id, 'edge_node_id' => $gateway->edge_node_id, 'device_id' => $candidate->source_device_id],
            'birth_revision' => $candidate->birth_revision, 'mappings' => $mappings,
        ];
    }

    /**
     * Sparkplug datatypes that can feed a profile parameter type. A conversion lets
     * floats feed integers.
     *
     * @return list<string>
     */
    public static function acceptedDatatypes(string $dataType, bool $converted = false): array
    {
        $allowed = match ($dataType) {
            'boolean' => ['Boolean'], 'integer' => ['Int8', 'Int16', 'Int32', 'Int64', 'UInt8', 'UInt16', 'UInt32', 'UInt64'],
            'number' => ['Float', 'Double', 'Int8', 'Int16', 'Int32', 'Int64', 'UInt8', 'UInt16', 'UInt32', 'UInt64'],
            'enum', 'string' => ['String', 'Text', 'UUID'], 'timestamp' => ['DateTime'], 'bytes' => ['Bytes'], default => [],
        };

        return $converted && $dataType === 'integer' ? [...$allowed, 'Float', 'Double'] : $allowed;
    }

    /**
     * The platform's own adapter announces an adapter-fed source and defines its metrics,
     * so the runtime checks such a configuration against the source's last stored birth
     * when the source has not announced itself since the adapter restarted (ADR-027).
     * Devices that announce their own births still need a live one, so they get nothing.
     */
    public static function storedBirth(array $definition, ?DiscoveryCandidate $candidate): array
    {
        if (! isset($definition['adapter']) || ! $candidate?->metrics) {
            return [];
        }

        $kept = self::keptValues($definition['adapter']['installation_uuid'] ?? null, $candidate);

        return ['birth_metrics' => array_map(fn (array $metric) => ['name' => $metric['name'], 'datatype' => $metric['datatype'], ...($kept[$metric['name']] ?? [])], array_values($candidate->metrics))];
    }

    /**
     * The values a source reported before its device's first activation, when whoever
     * activated it chose to keep them, stamped with the installation so the runtime
     * stores them as its first readings. Keyed by metric name.
     *
     * @return array<string, array<string, mixed>>
     */
    private static function keptValues(?string $installationUuid, DiscoveryCandidate $birth): array
    {
        $installation = $installationUuid ? DeviceInstallation::with(['device.organization', 'candidate'])->where('uuid', $installationUuid)->first() : null;
        if (! $installation?->keeps_last_readings || ! $installation->candidate || $installation->device->last_applied_configuration_uuid) {
            return [];
        }

        return collect(self::lastReport($installation->candidate, $birth, $installation->device->organization))
            ->map(fn (array $metric) => [...Arr::only($metric, ['value', 'timestamp', 'timestamp_source']), 'installation_uuid' => $installation->uuid, 'adapter_revision_uuid' => $installation->adapter_revision_uuid])
            ->all();
    }

    /**
     * What an adapter source last reported that its activation can keep, keyed by metric
     * name. The adapter announces a source again only when its metric set changes, so the
     * stored birth can hold an older value than the latest decoded sample (the preview).
     * Each metric takes whichever of the two the source observed later: a preview without
     * its own observed time was received when the candidate was last seen, and a
     * historical backfill decoded last does not replace a newer birth value. Retained
     * previews are never readings, values without one are left out, and so is anything
     * the organization's retention has passed.
     *
     * @return array<string, array{name: string, datatype: string, value: mixed, timestamp: string, timestamp_source: string}>
     */
    public static function lastReport(AdapterCandidate $candidate, ?DiscoveryCandidate $birth, Organization $organization): array
    {
        $report = [];
        foreach ($birth?->metrics ?? [] as $m) {
            if (isset($m['value'], $m['timestamp'])) {
                $report[$m['name']] = ['name' => $m['name'], 'datatype' => $m['datatype'], 'value' => $m['value'], 'timestamp' => CarbonImmutable::parse($m['timestamp']), 'timestamp_source' => $m['timestamp_source'] ?? 'source'];
            }
        }
        $preview = $candidate->preview ?? [];
        if (! ($preview['retained'] ?? false) && $candidate->last_seen_at) {
            $observed = isset($preview['observedAt']) ? CarbonImmutable::parse($preview['observedAt']) : CarbonImmutable::parse($candidate->last_seen_at);
            foreach ($preview['metrics'] ?? [] as $m) {
                $earlier = $report[$m['name'] ?? ''] ?? null;
                if (isset($m['name'], $m['value'], $m['datatype']) && (! $earlier || $observed->greaterThanOrEqualTo($earlier['timestamp']))) {
                    $report[$m['name']] = ['name' => $m['name'], 'datatype' => $m['datatype'], 'value' => $m['value'], 'timestamp' => $observed, 'timestamp_source' => isset($preview['observedAt']) ? 'source' : 'receipt'];
                }
            }
        }
        $cutoff = now()->subDays(app(RetentionService::class)->effective($organization)['days']);

        return collect($report)
            ->filter(fn (array $m) => $m['timestamp']->greaterThanOrEqualTo($cutoff))
            ->map(fn (array $m) => [...$m, 'timestamp' => $m['timestamp']->utc()->format('Y-m-d\\TH:i:s.v\\Z')])
            ->all();
    }

    public function validate(Device $device, int $revision): array
    {
        return $this->locked($device, $revision, function (Device $locked) {
            $definition = $this->compile($locked);
            $preview = $this->runtime->request('POST', '/internal/validate', ['definition' => $definition, 'metrics' => $locked->candidate->metrics]);

            return ['draft_revision' => $locked->draft_revision, 'definition' => $definition, 'preview' => $preview];
        });
    }

    public function activate(Device $device, int $revision, int $actor, ?string $rollback = null): Device
    {
        return $this->locked($device, $revision, function (Device $locked) use ($actor, $rollback) {
            abort_if($locked->deployment_status === 'pending', 409, 'Wait for the pending deployment to finish.');
            abort_if($locked->commands()->whereNotNull('outstanding_key')->exists(), 409, 'Finish outstanding commands before changing configuration.');
            // A first activation or a reactivation needs a place in the billing account's
            // device limit; an active device keeps its own (spec 029 US2).
            $locked->lifecycle === 'active' ? $this->limit->retake($locked) : $this->limit->claim($locked);
            if ($rollback) {
                $old = $locked->configurations()->where('uuid', $rollback)->firstOrFail();
                $definition = $old->definition;
                abort_unless($locked->candidate && $definition['source']['candidate_uuid'] === $locked->candidate->uuid, 422, 'The rollback uses a different source.');
                $definition['birth_revision'] = $locked->candidate->birth_revision;
            } else {
                $definition = $this->compile($locked);
            }
            $this->runtime->request('POST', '/internal/validate', ['definition' => $definition, 'metrics' => $locked->candidate->metrics]);
            $artifact = $this->artifact($locked, $definition['profile_artifact_uuid']);
            $uuid = (string) Str::uuid();
            $definition['configuration_uuid'] = $uuid;
            $configuration = $locked->configurations()->create([
                'uuid' => $uuid, 'device_profile_artifact_id' => $artifact->id,
                'revision' => ($locked->configurations()->max('revision') ?? 0) + 1,
                'definition_hash' => hash('sha256', $this->canonical->encode($definition)), 'definition' => $definition,
                'created_by' => $actor, 'created_at' => now(),
            ]);
            $locked->deploymentRequested($uuid, ['draft_revision' => $locked->draft_revision + 1, 'diagnostic' => null, 'updated_by' => $actor]);
            $operation = DeviceLifecycleService::record($locked, $rollback ? 'rollback' : 'configure', $actor);
            $locked->candidate->update(['status' => 'approved']);
            DeviceAudit::enqueue('device.activate.v1', ['organization_uuid' => $locked->organization->uuid,
                'device_uuid' => $locked->uuid, 'generation' => $locked->deployment_generation, 'operation_uuid' => $operation->uuid, 'definition' => $configuration->definition,
                ...self::storedBirth($configuration->definition, $locked->candidate)]);
            DeviceAudit::record($rollback ? 'device.rollback.requested' : 'device.activation.requested', $locked->organization_id, $actor, $locked->uuid, ['configuration_uuid' => $uuid]);

            return $locked->fresh();
        });
    }

    /**
     * Requests the device's deactivation. A move keeps its device-limit place, which the
     * cutover hands to the successor (spec 031, research R4).
     */
    public function deactivate(Device $device, int $revision, int $actor, bool $keepPlace = false): Device
    {
        return $this->locked($device, $revision, function (Device $locked) use ($actor, $keepPlace) {
            abort_if($locked->deployment_status === 'pending', 409, 'Wait for the pending deployment to finish.');
            $locked->deploymentRequested(null, ['draft_revision' => $locked->draft_revision + 1]);
            $operation = DeviceLifecycleService::record($locked, 'deactivate', $actor);
            if (! $keepPlace) {
                $this->limit->release($locked);
            }
            DeviceAudit::enqueue('device.deactivate.v1', ['organization_uuid' => $locked->organization->uuid,
                'device_uuid' => $locked->uuid, 'generation' => $locked->deployment_generation, 'operation_uuid' => $operation->uuid]);
            DeviceAudit::record('device.deactivation.requested', $locked->organization_id, $actor, $locked->uuid);

            return $locked->fresh();
        });
    }
}
