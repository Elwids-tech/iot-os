<?php

declare(strict_types=1);

namespace App\Domain\Assistant\Tools;

use App\Domain\Assistant\Models\AssistantRun;
use App\Domain\Assistant\Services\AssistantAccess;
use App\Domain\Assistant\Services\AssistantEvents;
use App\Domain\Assistant\Services\AssistantQuestions;
use App\Domain\Assistant\Services\FirmwareOffers;
use App\Domain\Assistant\Services\OnboardingProposals;
use App\Domain\DeviceAdapters\Http\AdapterConnectionController;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\AdapterDelivery;
use App\Domain\DeviceAdapters\Models\AdapterProposal;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Models\DeviceInstallation;
use App\Domain\DeviceAdapters\Services\AdapterDiagnostics;
use App\Domain\DeviceAdapters\Services\AdapterManager;
use App\Domain\DeviceAdapters\Services\Connections;
use App\Domain\DeviceAdapters\Services\PointMaps;
use App\Domain\DeviceAdapters\Services\PollingService;
use App\Domain\DeviceAdapters\Services\SourceSettings;
use App\Domain\DeviceProfiles\Models\DeviceProfileArtifact;
use App\Domain\DeviceProfiles\Support\CanonicalJson;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Devices\Services\DeviceAuthorization;
use Illuminate\Contracts\JsonSchema\JsonSchema;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Laravel\Ai\Contracts\Tool;
use Laravel\Ai\Tools\Request;
use Stringable;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The device onboarding assistant's tools (spec 020, FR-102 to FR-108). Every action
 * re-checks the run, the conversation and the person's permissions. Nothing here
 * saves an adapter, enters a credential, deploys or activates: changes are proposals a
 * person applies, and Fetch now only reads the vendor API.
 */
final class OnboardingTools implements Tool
{
    public function __construct(private readonly AssistantRun $run) {}

    public function description(): Stringable|string
    {
        return 'Device onboarding tools. Actions: find {kind: adapters|profiles, query?}; ask_questions {questions: [{id, prompt, required, options}]} (1-3); recommend_path {path: direct|gateway|adapter, source_type?: platform|vendor|webhook|poll, reason}; '
            .'propose_adapter {mode: reuse, adapter_uuid, artifact_uuid, source, summary} to continue on an existing ADAPTER from find adapters (only when its profile is the one these devices need and its source settings match theirs), or {mode: create, name, artifact_uuid, source, summary, code?, fixtures?} to create a new adapter for a published profile (artifact_uuid from find profiles; source holds non-secret settings such as {type: poll, request: {method, url, query}, credentials: {placement, name}, records, cursor}); status {}; samples {limit?}; fetch_now {}; '
            .'test_decoder {code, fixtures?: [{topic?, payload, source?}] (1-10 samples, such as the ones the person pasted), inputs?: fixtures|samples, artifact_uuid? (the profile to test against before an adapter is chosen)}; '
            .'propose_change {summary, evidence, code?, source?, fixtures?, remove_fixtures? (numbers n of saved samples from status, removed when applied)}; repropose {proposal_uuid} remakes an outdated change from pending_proposals against the current draft and retires the old card; next_step {step: credentials|secret|test|deploy|activate|cursor, message}; read_source {source_id}; '
            .'offer_firmware {profile_uuid (uuid from find profiles), target (a firmware target id such as linux or esp32-esp-idf), role: direct|gateway} shows the person a card that downloads a credential-free firmware starter for a published profile. '
            .'OPC UA (spec 038): opcua_browse {connection_uuid?, parent? (a node as nsu=<namespace URI>;<node id> from an earlier answer; none for the top), cursor?, search? (text to find below parent)} lists the saved connections when connection_uuid is left out and the conversation has no OPC UA data source; opcua_read {connection_uuid?, nodes: [nsu=...;...] (1-50)} reads current values with their quality; '
            .'propose_point_map {summary, point_map, connection_uuid?, mode?: change|create, name? and artifact_uuid? (for create: a new data source for a published device type from find profiles), evidence?} proposes collecting those points. connection_uuid defaults to the bound OPC UA data source\'s connection. '
            .'status, samples, fetch_now, propose_change and next_step need the conversation to be bound to an adapter (after a reuse or create proposal is applied). No action reveals credentials or secrets, accepts a certificate, deploys or activates.';
    }

    public function schema(JsonSchema $schema): array
    {
        return [
            'action' => $schema->string()->enum(['find', 'ask_questions', 'recommend_path', 'propose_adapter', 'status', 'samples', 'fetch_now', 'test_decoder', 'propose_change', 'repropose', 'next_step', 'read_source', 'offer_firmware', 'opcua_browse', 'opcua_read', 'propose_point_map'])->required(),
            'arguments_json' => $schema->string()->description('A JSON object with the action arguments. Use {} when there are none.')->required(),
        ];
    }

    public function handle(Request $request): Stringable|string
    {
        try {
            $run = $this->run->fresh();
            abort_unless($run !== null && $run->status === 'running', 409, 'This assistant run is no longer active.');
            $conversation = $run->conversation;
            app(AssistantAccess::class)->conversation($conversation->user, $conversation->organization, $conversation);
            abort_unless($conversation->scope === 'onboarding', 422);
            abort_if(strlen($request['arguments_json']) > 128000, 422, 'Arguments are too large.');
            $args = json_decode($request['arguments_json'], true, 64, JSON_THROW_ON_ERROR);
            abort_unless(is_array($args), 422, 'Arguments must be an object.');
            $result = match ($request['action']) {
                'find' => $this->find($args),
                'ask_questions' => app(AssistantQuestions::class)->ask($run, $args),
                'recommend_path' => $this->recommend($run, $args),
                'propose_adapter' => $this->proposeAdapter($run, $args),
                'status' => $this->status(),
                'samples' => $this->samples((int) ($args['limit'] ?? 5)),
                'fetch_now' => $this->fetch($run),
                'test_decoder' => $this->test($run, $args),
                'propose_change' => $this->proposeChange($run, $args),
                'repropose' => $this->repropose($run, (string) ($args['proposal_uuid'] ?? $args['uuid'] ?? '')),
                'next_step' => $this->nextStep($run, $args),
                'read_source' => $this->source((string) ($args['source_id'] ?? '')),
                'offer_firmware' => app(FirmwareOffers::class)->offer($run, $args),
                'opcua_browse' => $this->opcuaBrowse($args),
                'opcua_read' => $this->opcuaRead($args),
                'propose_point_map' => $this->proposePointMap($run, $args),
            };
            $encoded = json_encode($result, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);

            return strlen($encoded) > config('assistant.max_context_characters') ? json_encode(['error' => 'The result is too large. Ask for fewer samples or a smaller page.']) : $encoded;
        } catch (Throwable $exception) {
            $reason = match (true) {
                $exception instanceof ModelNotFoundException => 'Nothing with that uuid exists here. Use uuids exactly as find returned them: adapter_uuid for an existing adapter (mode reuse), artifact_uuid of a published profile (mode create).',
                $exception instanceof HttpExceptionInterface => $exception->getMessage(),
                default => null,
            };

            return json_encode(['error' => 'The onboarding action did not complete.', 'reason' => $reason,
                'details' => $exception instanceof ValidationException ? $exception->errors() : []], JSON_THROW_ON_ERROR);
        }
    }

    // OPC UA (spec 038 US5, T082): browsing, reading and proposing a point map --------------

    /**
     * The connection to browse: the one named, or the bound OPC UA data source's. The
     * person must be allowed to manage devices, as on the connection's own routes, and
     * browsing is held to the same per-connection rate.
     */
    private function opcuaConnection(array $args): ?AdapterConnection
    {
        $conversation = $this->conversation();
        $uuid = $args['connection_uuid'] ?? null;
        if (! $uuid && ($conversation->adapter?->source['type'] ?? null) === 'opcua') {
            $uuid = $conversation->adapter->source['connection_uuid'] ?? null;
        }
        app(DeviceAuthorization::class)->authorize($conversation->user, DevicePermission::MANAGE, $conversation->organization);
        if (! $uuid) {
            return null;
        }
        abort_unless(Str::isUuid((string) $uuid), 422, 'connection_uuid must be a uuid from the list of connections.');
        $connection = AdapterConnection::where('organization_id', $conversation->organization_id)->where('uuid', $uuid)->firstOrFail();
        $allowed = RateLimiter::attempt('opcua-assistant:'.$connection->uuid, (int) config('adapters.opcua.browse_per_minute'), fn () => true);
        abort_unless($allowed, 429, 'The server is being browsed too often. Wait a minute, then browse less widely: search instead of opening every folder.');

        return $connection;
    }

    private function opcuaBrowse(array $args): array
    {
        $v = Validator::make($args, ['connection_uuid' => 'nullable|string', 'parent' => 'nullable|string|max:4200', 'cursor' => 'nullable|string|max:4096', 'search' => 'nullable|string|min:1|max:120'])->validate();
        $connection = $this->opcuaConnection($v);
        if (! $connection) {
            $connections = AdapterConnection::where('organization_id', $this->conversation()->organization_id)->orderBy('name')->get();

            return ['connections' => $connections->map(fn (AdapterConnection $c) => ['uuid' => $c->uuid, 'name' => $c->name, 'endpoint_url' => $c->endpoint_url, 'state' => $c->state,
                'certificate_to_review' => $c->pending_server_certificate !== null])->all(),
                'note' => $connections->isEmpty() ? 'No connection is saved. The person creates one on a new data source: Source, then OPC UA server. Certificates and passwords are entered there, never in the chat.' : 'Browse one with connection_uuid.'];
        }
        $parent = AdapterConnectionController::address($v['parent'] ?? null);
        $connections = app(Connections::class);
        $result = filled($v['search'] ?? null) ? $connections->search($connection, $parent, $v['search']) : $connections->browse($connection, $parent, $v['cursor'] ?? null);

        return self::trimmed(['connection' => ['uuid' => $connection->uuid, 'name' => $connection->name], ...$result]);
    }

    private function opcuaRead(array $args): array
    {
        $v = Validator::make($args, ['connection_uuid' => 'nullable|string', 'nodes' => 'required|array|min:1|max:50', 'nodes.*' => 'required|string|max:4200'])->validate();
        $connection = $this->opcuaConnection($v);
        abort_unless($connection, 422, 'Name the connection with connection_uuid; opcua_browse {} lists them.');

        return self::trimmed(['connection' => ['uuid' => $connection->uuid, 'name' => $connection->name],
            ...app(Connections::class)->read($connection, array_map(fn ($node) => AdapterConnectionController::address($node), $v['nodes']))]);
    }

    /**
     * A point map as a proposal: a change to the bound OPC UA data source, or a new data
     * source for a published device type. It is checked like a saved one (the contract,
     * the device type's readings, the organization's limit); the person applies it, reviews
     * it against the server and deploys it.
     */
    private function proposePointMap(AssistantRun $run, array $args): array
    {
        $conversation = $run->conversation;
        $args['evidence'] = $this->evidence($args['evidence'] ?? null);
        $v = Validator::make($args, ['summary' => 'required|string|max:1000', 'point_map' => 'required|array', 'connection_uuid' => 'nullable|string', 'mode' => 'nullable|in:change,create',
            'name' => 'required_if:mode,create|nullable|string|max:255', 'artifact_uuid' => 'required_if:mode,create|nullable|uuid', 'evidence' => 'present|array|max:20'])->validate();
        $connection = $this->opcuaConnection($v);
        abort_unless($connection, 422, 'Name the connection with connection_uuid; opcua_browse {} lists them.');
        $proposals = app(OnboardingProposals::class);
        $pointMaps = app(PointMaps::class);
        $organization = $conversation->organization;
        $bound = $conversation->adapter;
        $change = ($v['mode'] ?? null) !== 'create' && ($bound?->source['type'] ?? null) === 'opcua';
        if ($change) {
            app(DeviceAuthorization::class)->authorize($conversation->user, DevicePermission::MANAGE, $organization, $bound);
            abort_if($bound->applied_revision_uuid !== null && ($bound->source['connection_uuid'] ?? null) !== $connection->uuid, 422,
                "{$bound->name} is live and reads through another connection. Propose mode create for a data source on this one.");
            $source = $pointMaps->source($organization, ['connection_uuid' => $connection->uuid, 'point_map' => $v['point_map']], $bound->artifact, $bound);
            $proposal = $proposals->propose($run, ['kind' => 'change', 'device_adapter_id' => $bound->id, 'draft_revision' => $bound->draft_revision, 'code' => null, 'source' => $source,
                'fixtures' => null, 'removed_fixtures' => null, 'summary' => $v['summary'], 'evidence' => $v['evidence'] ?: [['origin' => 'suggested', 'note' => 'Review the points against the server before deploying.']]]);
        } else {
            abort_unless(filled($v['name'] ?? null) && filled($v['artifact_uuid'] ?? null), 422, 'A new data source needs a name and the artifact_uuid of a published device type (find profiles). Each data source collects one device type.');
            $artifact = DeviceProfileArtifact::where('uuid', $v['artifact_uuid'])->whereHas('profile', fn ($q) => $q->where('organization_id', $conversation->organization_id))->firstOrFail()->ensureNotArchived();
            $source = $pointMaps->source($organization, ['connection_uuid' => $connection->uuid, 'point_map' => $v['point_map']], $artifact);
            $proposal = $proposals->propose($run, ['kind' => 'create', 'name' => $v['name'], 'artifact_uuid' => $artifact->uuid, 'source' => $source, 'code' => null,
                'fixtures' => null, 'summary' => $v['summary'], 'evidence' => $v['evidence'] ?: [['origin' => 'suggested', 'note' => 'Review the points against the server before deploying.']]]);
        }
        $points = PointMaps::pointCount($v['point_map']);

        return [...$proposals->view($proposal), 'points' => $points,
            'note' => 'Shown to the person for review. Applying it saves a draft; the review check against the server, deployment and activation stay with them.'];
    }

    /** A browse answer cut to fit the assistant's context, saying so. */
    private static function trimmed(array $result): array
    {
        $limit = (int) config('assistant.max_context_characters') - 2000;
        foreach (['items', 'matches', 'points', 'results'] as $list) {
            while (isset($result[$list]) && is_array($result[$list]) && count($result[$list]) > 1 && strlen(json_encode($result, JSON_UNESCAPED_SLASHES)) > $limit) {
                $result[$list] = array_slice($result[$list], 0, intdiv(count($result[$list]), 2));
                $result['truncated'] = true;
            }
        }
        if ($result['truncated'] ?? false) {
            $result['note'] = 'Only part of the answer fits. Search for what you need, or browse one folder deeper.';
        }

        return $result;
    }

    private function conversation()
    {
        return $this->run->fresh()->conversation;
    }

    private function adapter(): DeviceAdapter
    {
        $adapter = $this->conversation()->adapter;
        abort_unless($adapter, 422, 'No adapter is chosen yet. Propose reusing or creating one first.');

        return $adapter;
    }

    private function find(array $args): array
    {
        $conversation = $this->conversation();
        $v = Validator::make($args, ['kind' => 'required|in:adapters,profiles', 'query' => 'nullable|string|max:200'])->validate();
        // Models search with several keywords; any word may match and more matches rank higher.
        $words = collect(preg_split('/[^\pL\pN]+/u', mb_strtolower((string) ($v['query'] ?? ''))))->filter(fn ($w) => mb_strlen($w) >= 3)->unique()->take(12)->values();
        $matching = fn ($query) => $words->isEmpty() ? $query : $query->where(fn ($q) => $words->each(fn ($w) => $q->orWhereRaw('lower(name) like ?', ['%'.addcslashes($w, '%_').'%'])));
        $score = fn (string $name) => $words->filter(fn ($w) => str_contains(mb_strtolower($name), $w))->count();
        if ($v['kind'] === 'adapters') {
            return ['adapters' => $matching(DeviceAdapter::where('organization_id', $conversation->organization_id))->latest()->limit(50)->get()->sortByDesc(fn ($a) => $score($a->name))->take(20)
                ->map(fn (DeviceAdapter $a) => ['uuid' => $a->uuid, 'name' => $a->name, 'source_type' => $a->source['type'] ?? null, 'source' => $this->endpoint($a->source ?? []), 'profile' => $a->artifact->profile->name, 'profile_uuid' => $a->artifact->profile->uuid, 'status' => $a->status, 'live' => $a->applied_revision_uuid !== null,
                    'devices' => DeviceInstallation::whereIn('device_adapter_candidate_id', $a->candidates()->select('id'))->whereNull('ended_at')->count()])->values()->all()];
        }
        $profiles = DeviceProfileArtifact::whereHas('profile', fn ($q) => $matching($q->where('organization_id', $conversation->organization_id)))->latest('revision')->limit(100)->get()
            ->unique(fn ($artifact) => $artifact->device_profile_id)->sortByDesc(fn ($artifact) => $score($artifact->profile->name))->take(20);

        return ['profiles' => $profiles->map(fn ($artifact) => ['uuid' => $artifact->profile->uuid, 'artifact_uuid' => $artifact->uuid, 'name' => $artifact->profile->name, 'revision' => $artifact->revision,
            'parameters' => collect($artifact->definition['parameters'] ?? [])->filter(fn ($p) => ($p['reports_state'] ?? false) && ($p['kind'] ?? null) !== 'derived')->take(60)->map(fn ($p) => ['key' => $p['key'], 'data_type' => $p['data_type'], 'unit' => $p['unit'] ?? null])->values()->all()])->values()->all(),
            'note' => 'Only published profiles are listed. To create an adapter for one, call propose_adapter with mode create and its artifact_uuid. Reuse an adapter only when its profile_uuid is this profile\'s uuid and its source matches the devices\' source.'];
    }

    private function recommend(AssistantRun $run, array $args): array
    {
        $v = Validator::make($args, ['path' => 'required|in:direct,gateway,adapter', 'source_type' => 'nullable|required_if:path,adapter|in:platform,vendor,webhook,poll', 'reason' => 'required|string|max:600'])->validate();
        $conversation = $run->conversation;
        $conversation->update(['onboarding_state' => [...($conversation->fresh()->onboarding_state ?? []), 'path' => $v['path'], 'source_type' => $v['source_type'] ?? null]]);
        app(AssistantEvents::class)->emit($conversation, $run, 'onboarding_path', $v);

        return ['shown' => true, ...$v, 'next' => $v['path'] === 'adapter' ? 'Find or propose the adapter.' : 'The person continues in the Add device form; nothing else is needed from you.'];
    }

    private function proposeAdapter(AssistantRun $run, array $args): array
    {
        $conversation = $run->conversation;
        $proposals = app(OnboardingProposals::class);
        $args['evidence'] = $this->evidence($args['evidence'] ?? null);
        $v = Validator::make($args, ['mode' => 'required|in:reuse,create', 'summary' => 'required|string|max:1000', 'adapter_uuid' => 'required_if:mode,reuse|nullable|uuid', 'name' => 'required_if:mode,create|nullable|string|max:255',
            'artifact_uuid' => 'required|uuid', 'source' => 'required|array', 'fixtures' => 'sometimes|array|max:10', 'code' => 'nullable|string|max:64000',
            'evidence' => 'sometimes|array|max:20'])->validate();
        $artifact = DeviceProfileArtifact::where('uuid', $v['artifact_uuid'])->whereHas('profile', fn ($q) => $q->where('organization_id', $conversation->organization_id))->firstOrFail()->ensureNotArchived();
        if ($v['mode'] === 'reuse') {
            $adapter = DeviceAdapter::where('organization_id', $conversation->organization_id)->where('uuid', $v['adapter_uuid'])->firstOrFail();
            app(DeviceAuthorization::class)->authorize($conversation->user, DevicePermission::MANAGE, $conversation->organization, $adapter);
            $mismatch = $this->reuseMismatch($adapter, $artifact, $v['source']);
            abort_if($mismatch !== null, 422, "Do not reuse {$adapter->name}: {$mismatch} Propose mode create with a new adapter for these devices instead.");
            $proposal = $proposals->propose($run, ['kind' => 'reuse', 'device_adapter_id' => $adapter->id, 'name' => $adapter->name, 'summary' => $v['summary'], 'evidence' => $v['evidence'] ?? []]);
        } else {
            if (isset($v['code'])) {
                $this->testedCode($v['code']);
            }
            $fixtures = isset($v['fixtures']) ? $proposals->fixtures($v['fixtures']) : (isset($v['code']) ? $this->tested(null, $artifact) : null);
            $proposal = $proposals->propose($run, ['kind' => 'create', 'name' => $v['name'], 'artifact_uuid' => $artifact->uuid, 'source' => $proposals->source($v['source']), 'code' => $v['code'] ?? null,
                'fixtures' => $fixtures ?: null, 'summary' => $v['summary'], 'evidence' => $v['evidence'] ?? []]);
        }

        return [...$proposals->view($proposal), 'note' => 'Shown to the person for review. Nothing is created until they apply it.'];
    }

    private function status(): array
    {
        $adapter = $this->adapter();
        $current = $adapter->revisions()->orderByDesc('revision')->first();

        return ['adapter' => ['uuid' => $adapter->uuid, 'name' => $adapter->name, 'draft_revision' => $adapter->draft_revision, 'revision' => $current?->revision, 'status' => $adapter->status, 'source_type' => $adapter->source['type'] ?? null,
            'fixtures' => count($adapter->fixtures ?? []), 'fixture_limit' => OnboardingProposals::MAX_FIXTURES, 'samples_saved' => app(OnboardingProposals::class)->savedSamples($adapter), 'credentials_saved' => in_array($adapter->source['type'] ?? null, ['platform', 'webhook'], true) ? [] : collect($adapter->secrets ?? [])->filter(fn ($value) => filled($value))->keys()->values()->all()],
            ...app(AdapterDiagnostics::class)->summary($adapter), 'counts' => app(AdapterDiagnostics::class)->counts($adapter),
            'last_test' => $current?->test_result ? ['valid' => $current->test_result['valid'] ?? false, 'tested_at' => $current->tested_at?->toIso8601String(), 'errors' => collect($current->test_result['results'] ?? [])->pluck('error')->filter()->take(5)->values()->all()] : null,
            'pending_proposals' => app(OnboardingProposals::class)->pending($this->conversation(), $adapter),
            'discovered' => $adapter->candidates()->latest('last_seen_at')->limit(20)->get(['source_device_id', 'status', 'last_seen_at'])->toArray()];
    }

    private function samples(int $limit): array
    {
        $adapter = $this->adapter();
        $excerpt = function (?array $input) {
            if (! $input) {
                return null;
            }
            $bytes = base64_decode($input['payload_base64'] ?? '', true) ?: '';

            return [...collect($input)->except('payload_base64')->all(), 'payload_text' => mb_substr($bytes, 0, 4096), 'truncated' => strlen($bytes) > 4096 || ($input['truncated'] ?? false)];
        };

        return ['samples' => AdapterDelivery::where('device_adapter_id', $adapter->id)->whereIn('kind', ['sample', 'failed'])->latest('received_at')->limit(max(1, min($limit, 10)))->get()
            ->map(fn ($d) => ['uuid' => $d->uuid, 'kind' => $d->kind, 'received_at' => $d->received_at?->toIso8601String(), 'error' => $d->error, 'input' => $excerpt($d->input)])->all(),
            'previews' => $adapter->candidates()->latest('last_seen_at')->limit(5)->get(['source_device_id', 'preview'])->toArray(),
            'fixtures' => array_slice($adapter->fixtures ?? [], 0, 3)];
    }

    private function fetch(AssistantRun $run): array
    {
        $adapter = $this->adapter();
        $conversation = $run->conversation;
        app(DeviceAuthorization::class)->authorize($conversation->user, DevicePermission::CONNECTIONS, $conversation->organization, $adapter);
        $result = app(PollingService::class)->fetch($adapter);
        $summary = ['adapter_uuid' => $adapter->uuid, 'status' => $result['status'] ?? null, 'record_count' => $result['record_count'] ?? 0, 'next_cursor' => $result['next_cursor'] ?? null, 'error' => $result['error'] ?? null, 'at' => now()->toIso8601String()];
        $conversation->update(['onboarding_state' => [...($conversation->fresh()->onboarding_state ?? []), 'last_fetch' => $summary]]);
        app(AssistantEvents::class)->emit($conversation, $run, 'fetch_now', $summary);

        return ['status' => $result['status'] ?? null, 'duration_ms' => $result['duration_ms'] ?? null, 'error' => $result['error'] ?? null, 'record_count' => $result['record_count'] ?? 0,
            'records' => array_slice($result['records'] ?? [], 0, 3), 'next_cursor' => $result['next_cursor'] ?? null, 'more' => $result['more'] ?? false,
            'excerpt' => mb_substr((string) ($result['excerpt'] ?? ''), 0, 4096), 'note' => 'Credentials are redacted. The stored cursor did not move. Use these records as fixtures in propose_change.'];
    }

    /**
     * Runs a decoder against the adapter's fixtures, its captured samples, or samples given
     * inline, such as a message the person pasted. Inline samples are kept, so the next
     * decoder proposal adds them as fixtures and the person can rerun the same test.
     */
    private function test(AssistantRun $run, array $args): array
    {
        $conversation = $run->conversation;
        $adapter = $conversation->adapter;
        // Models put pasted samples under inputs as often as under fixtures.
        if (is_array($args['inputs'] ?? null)) {
            $args['fixtures'] ??= $args['inputs'];
            unset($args['inputs']);
        }
        abort_unless(is_string($args['code'] ?? null) && trim($args['code']) !== '', 422, 'Pass the complete decoder to test as code (the whole decode function), with the samples it must decode as fixtures.');
        $v = Validator::make($args, ['code' => 'required|string|max:64000', 'inputs' => 'nullable|in:fixtures,samples', 'fixtures' => 'nullable|array|min:1|max:10', 'artifact_uuid' => 'nullable|uuid'])->validate();
        $artifact = $adapter?->artifact ?? (isset($v['artifact_uuid'])
            ? DeviceProfileArtifact::where('uuid', $v['artifact_uuid'])->whereHas('profile', fn ($q) => $q->where('organization_id', $conversation->organization_id))->firstOrFail()
            : null);
        abort_unless($artifact, 422, 'No adapter is chosen yet. Pass the artifact_uuid of the published profile to test against.');
        if (isset($v['fixtures'])) {
            $fixtures = app(OnboardingProposals::class)->fixtures($v['fixtures']);
        } elseif (! $adapter) {
            abort(422, 'Pass the samples to test as fixtures, for example [{"topic": "meters/WM-1/telemetry", "payload": {...}}].');
        } else {
            $fixtures = ($v['inputs'] ?? 'fixtures') === 'samples'
                ? AdapterDelivery::where('device_adapter_id', $adapter->id)->whereIn('kind', ['sample', 'failed'])->whereNotNull('input')->latest('received_at')->limit(10)->get()->pluck('input')->filter(fn ($i) => ! ($i['truncated'] ?? false))->values()->all()
                : ($adapter->fixtures ?? []);
        }
        abort_if($fixtures === [], 422, 'There are no saved fixtures or captured samples yet. Pass the samples the person pasted as fixtures: [{"topic": "...", "payload": {...}}].');
        $result = app(AdapterManager::class)->request('/test', ['code' => $v['code'], 'fixtures' => array_slice($fixtures, 0, 10), 'profile' => $artifact->definition]);
        // A decoder is proposed only after this exact code passed a test (see testedCode).
        $conversation->update(['onboarding_state' => [...($conversation->fresh()->onboarding_state ?? []),
            'tested_code' => ['hash' => hash('sha256', $v['code']), 'valid' => ($result['valid'] ?? false) === true, 'artifact_uuid' => $artifact->uuid]]]);
        if (! isset($v['fixtures'])) {
            return $result;
        }
        $conversation->update(['onboarding_state' => [...($conversation->fresh()->onboarding_state ?? []), 'tested' => ['adapter_uuid' => $adapter?->uuid, 'artifact_uuid' => $artifact->uuid, 'fixtures' => $fixtures, 'at' => now()->toIso8601String()]]]);

        return [...$result, 'note' => 'Your next decoder proposal (propose_change, or propose_adapter create with code) adds these samples as fixtures unless you pass other fixtures.'];
    }

    /**
     * Makes an outdated change again against the current draft, in one step: the same decoder,
     * settings and samples (its code passed a test when first proposed), and retires the old card.
     */
    private function repropose(AssistantRun $run, string $uuid): array
    {
        $this->adapter();
        $old = AdapterProposal::where('conversation_id', $run->conversation_id)->where('uuid', $uuid)->where('status', 'pending')->where('kind', 'change')->first();
        abort_unless($old, 422, 'No pending change with that uuid in this conversation. Use a uuid from pending_proposals.');
        $proposals = app(OnboardingProposals::class);
        $proposal = $proposals->renew($old, $run);

        return [...$proposals->view($proposal), 'replaced' => $old->uuid,
            'note' => 'The outdated card is gone and this card replaces it, made against the current draft. Tell the person to review and apply the new card. If the draft changed the decoder in between, this card puts the proposed decoder back: say so.'];
    }

    /** Refuses a decoder that has not passed test_decoder in this conversation, so no card offers untested code. */
    private function testedCode(string $code): void
    {
        $tested = $this->conversation()->onboarding_state['tested_code'] ?? null;
        abort_unless(is_array($tested) && hash_equals((string) ($tested['hash'] ?? ''), hash('sha256', $code)), 422,
            'Run test_decoder with this exact code and the samples it must decode first; propose it only after every sample passes. Never tell the person what a decoder returns before a test showed it.');
        abort_unless($tested['valid'] ?? false, 422, 'The last test of this code failed. Fix the code, test it again until every sample passes, then propose it.');
    }

    /** The samples last tested inline for this adapter or profile, minus those it already keeps. */
    private function tested(?DeviceAdapter $adapter, DeviceProfileArtifact $artifact): ?array
    {
        $tested = $this->conversation()->onboarding_state['tested'] ?? null;
        if (! $tested || ($tested['adapter_uuid'] !== null && $tested['adapter_uuid'] !== $adapter?->uuid) || ($tested['adapter_uuid'] === null && $tested['artifact_uuid'] !== $artifact->uuid)) {
            return null;
        }
        $canonical = app(CanonicalJson::class);
        $kept = collect($adapter?->fixtures ?? [])->map(fn ($fixture) => $canonical->encode($fixture))->all();

        return collect($tested['fixtures'])->reject(fn ($fixture) => in_array($canonical->encode($fixture), $kept, true))->values()->all() ?: null;
    }

    private function proposeChange(AssistantRun $run, array $args): array
    {
        $adapter = $this->adapter();
        $proposals = app(OnboardingProposals::class);
        $args['evidence'] = $this->evidence($args['evidence'] ?? null);
        $v = Validator::make($args, ['summary' => 'required|string|max:1000', 'code' => 'nullable|string|max:64000', 'source' => 'nullable|array', 'fixtures' => 'nullable|array|max:10', 'remove_fixtures' => 'nullable|array|max:10', 'remove_fixtures.*' => 'integer|min:1', 'evidence' => 'present|array'])->validate();
        abort_if(! isset($v['code']) && ! isset($v['source']) && ! isset($v['fixtures']) && ! isset($v['remove_fixtures']), 422, 'Propose a decoder, source settings or fixtures.');
        if (isset($v['code'])) {
            $this->testedCode($v['code']);
        }
        $saved = array_values($adapter->fixtures ?? []);
        $removed = null;
        if (isset($v['remove_fixtures'])) {
            $numbers = array_values(array_unique($v['remove_fixtures']));
            foreach ($numbers as $n) {
                abort_unless(isset($saved[$n - 1]), 422, "{$adapter->name} has no saved sample {$n}; it keeps ".count($saved).'. Use the numbers n from samples_saved in status.');
            }
            $removed = array_map(fn ($n) => $saved[$n - 1], $numbers);
        }
        foreach ($v['evidence'] ?? [] as $entry) {
            abort_if(isset($entry['source_id']) && ! $run->conversation->sources()->whereKey($entry['source_id'])->exists(), 422, 'The cited source is unavailable.');
        }
        $source = isset($v['source']) ? $proposals->source($v['source']) : null;
        abort_if($source && $source['type'] !== ($adapter->source['type'] ?? null), 422, 'Change the source type in the form; a proposal keeps the adapter\'s source type.');
        // A live adapter keeps reading where its devices are: another account or topic is another adapter.
        abort_if($source && $adapter->applied_revision_uuid !== null && ! $this->sourceCovers($source, $adapter->source ?? []), 422,
            "{$adapter->name} is live and its devices depend on where it reads. Do not repoint it; propose_adapter with mode create for the other account, endpoint or topics.");
        $kept = count($adapter->fixtures ?? []);
        $limit = OnboardingProposals::MAX_FIXTURES;
        $note = null;
        if (isset($v['fixtures'])) {
            $fixtures = $proposals->fixtures($v['fixtures']);
            // Applying merges these into the adapter's fixtures; refuse now rather than leave the person a proposal that cannot apply.
            $total = count($proposals->merged($adapter, $fixtures, $removed));
            abort_if($total > $limit, 422, "{$adapter->name} keeps {$kept} of at most {$limit} fixtures, and this change would leave {$total}. "
                .'Call propose_change again now, in this same turn, with remove_fixtures listing the numbers n of saved samples (status samples_saved) that the new ones make redundant, such as older samples of the same shape. Do not ask the person first: the card shows both lists and applying it is their approval. Then tell them which samples the card swaps and why. There is no admin action that raises the limit.');
        } else {
            $fixtures = isset($v['code']) ? $this->tested($adapter, $adapter->artifact) : null;
            // Samples carried over from an inline test are a convenience: leave them out when they would not fit.
            if ($fixtures && count($proposals->merged($adapter, $fixtures, $removed)) > $limit) {
                $fixtures = null;
                $note = "The tested samples were not added: {$adapter->name} keeps {$kept} of at most {$limit} fixtures. To keep them, propose again with these samples as fixtures and remove_fixtures naming saved samples they replace.";
            }
        }
        $proposal = $proposals->propose($run, ['kind' => 'change', 'device_adapter_id' => $adapter->id, 'draft_revision' => $adapter->draft_revision, 'code' => $v['code'] ?? null, 'source' => $source,
            'fixtures' => $fixtures ?: null, 'removed_fixtures' => $removed ?: null, 'summary' => $v['summary'], 'evidence' => $v['evidence'] ?: [['origin' => 'suggested', 'note' => 'Review against the vendor documentation and the samples.']]]);

        if ($removed) {
            $note = trim(($note ?? '').' The card swaps out saved samples '.implode(', ', array_map(fn ($fixture) => $fixture['topic'] ?? 'without a topic', $removed)).': name them to the person and say why.');
        }

        return [...$proposals->view($proposal), 'note' => trim('Shown to the person for review. Applying it saves a new draft revision; tests and deployment stay with them. '.($note ?? ''))];
    }

    /** Where a source reads from, without secrets: the topics, broker, endpoint and account it is tied to. */
    private function endpoint(array $source): array
    {
        $static = fn (array $pairs) => collect($pairs)->reject(fn ($pair) => preg_match('/\{('.implode('|', SourceSettings::PLACEHOLDERS).')\}/', (string) ($pair['value'] ?? '')))
            ->mapWithKeys(fn ($pair) => [strtolower((string) ($pair['name'] ?? '')) => (string) ($pair['value'] ?? '')])->sortKeys()->all();

        return match ($source['type'] ?? null) {
            'platform' => ['topics' => array_values($source['topics'] ?? [])],
            'vendor' => ['url' => rtrim(strtolower((string) ($source['url'] ?? '')), '/'), 'topics' => array_values($source['topics'] ?? [])],
            'webhook' => ['auth' => $source['auth']['mode'] ?? null, 'signature_header' => isset($source['auth']['signature_header']) ? strtolower($source['auth']['signature_header']) : null],
            'poll' => ['method' => strtoupper((string) ($source['request']['method'] ?? 'GET')), 'url' => rtrim((string) ($source['request']['url'] ?? ''), '/'),
                'query' => $static($source['request']['query'] ?? []), 'headers' => $static($source['request']['headers'] ?? [])],
            default => [],
        };
    }

    /** Whether $current already reads everything $wanted needs: the same broker, endpoint or signature, and every wanted topic. */
    private function sourceCovers(array $wanted, array $current): bool
    {
        if (($wanted['type'] ?? null) !== ($current['type'] ?? null)) {
            return false;
        }
        $have = $this->endpoint($current);
        $want = $this->endpoint($wanted);
        if (! in_array($current['type'], ['platform', 'vendor'], true)) {
            return $want === $have;
        }

        return ($want['url'] ?? null) === ($have['url'] ?? null) && $want['topics'] !== []
            && collect($want['topics'])->every(fn ($topic) => collect($have['topics'])->contains(fn ($filter) => self::topicMatches($filter, $topic)));
    }

    /** Why an adapter cannot take these devices, or null when its profile and source fit them. */
    private function reuseMismatch(DeviceAdapter $adapter, DeviceProfileArtifact $artifact, array $source): ?string
    {
        if ($adapter->artifact->device_profile_id !== $artifact->device_profile_id) {
            return "it decodes {$adapter->artifact->profile->name} devices, not {$artifact->profile->name}.";
        }
        if (($source['type'] ?? null) !== ($adapter->source['type'] ?? null)) {
            return 'it receives data another way ('.($adapter->source['type'] ?? 'unknown').', not '.$source['type'].').';
        }

        return $this->sourceCovers($source, $adapter->source ?? []) ? null : 'it reads from '.json_encode($this->endpoint($adapter->source ?? []), JSON_UNESCAPED_SLASHES).', not from where these devices send data.';
    }

    /** MQTT filter matching: + is one level, # the rest; a wanted filter matches only where it is no broader. */
    private static function topicMatches(string $filter, string $topic): bool
    {
        $filterLevels = explode('/', $filter);
        $topicLevels = explode('/', $topic);
        foreach ($filterLevels as $index => $level) {
            if ($level === '#') {
                return true;
            }
            if (! array_key_exists($index, $topicLevels) || $topicLevels[$index] === '#' || ($level !== '+' && $level !== $topicLevels[$index])) {
                return false;
            }
        }

        return count($filterLevels) === count($topicLevels);
    }

    /** Evidence as the review card shows it; models send strings or loose objects. */
    private function evidence(mixed $evidence): array
    {
        return collect(is_array($evidence) ? $evidence : ($evidence ? [$evidence] : []))->take(20)->map(function ($entry) {
            if (! is_array($entry)) {
                return ['origin' => 'suggested', 'note' => mb_substr(is_scalar($entry) ? (string) $entry : json_encode($entry), 0, 1000)];
            }
            $origin = in_array($entry['origin'] ?? null, ['source', 'user_stated', 'user_confirmed', 'suggested', 'unresolved'], true) ? $entry['origin'] : 'suggested';
            $note = $entry['note'] ?? $entry['text'] ?? $entry['description'] ?? null;

            return array_filter(['origin' => $origin, 'source_id' => is_string($entry['source_id'] ?? null) && Str::isUuid($entry['source_id']) ? $entry['source_id'] : null,
                'location' => isset($entry['location']) ? mb_substr((string) $entry['location'], 0, 200) : null, 'note' => $note !== null ? mb_substr(is_scalar($note) ? (string) $note : json_encode($note), 0, 1000) : null], fn ($value) => $value !== null);
        })->values()->all();
    }

    private function nextStep(AssistantRun $run, array $args): array
    {
        $adapter = $this->adapter();
        $v = Validator::make($args, ['step' => 'required|in:credentials,secret,test,deploy,activate,cursor', 'message' => 'required|string|max:300'])->validate();
        $conversation = $run->conversation;
        $step = [...$v, 'adapter_uuid' => $adapter->uuid, 'at' => now()->toIso8601String()];
        $conversation->update(['onboarding_state' => [...($conversation->fresh()->onboarding_state ?? []), 'next_step' => $step]]);
        app(AssistantEvents::class)->emit($conversation, $run, 'next_step', $step);

        return ['shown' => true, 'note' => 'The person sees a button that opens that step. Do not claim it is done until status says so.'];
    }

    private function source(string $id): array
    {
        $run = $this->run->fresh();
        $source = $run->conversation->sources()->whereKey($id)->firstOrFail();
        abort_unless(in_array($source->id, $run->source_ids ?? [], true), 422, 'Select this source in the current message.');

        return [...$source->only(['id', 'name', 'mime', 'pages']), 'text' => str_starts_with($source->mime, 'text/') || $source->mime === 'application/json' ? mb_substr(Storage::disk('local')->get($source->path), 0, 16000) : 'Inspect the selected image or PDF attachment supplied with this turn.'];
    }
}
