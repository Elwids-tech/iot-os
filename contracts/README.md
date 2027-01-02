# Contracts

Cross-language contracts: JSON Schemas with golden fixtures, the pinned Sparkplug
protobuf, and shared catalogues. Go, TypeScript and Python tests read these
files directly; there is no generated `packages/contracts` package. Each schema sits
beside a `.fixture.json` that must validate against it (a schema holding only shared
`$defs` needs none), and new or corrected contracts also have a `.cases.json` file of
valid and invalid examples.

| Directory | Contract | Used by |
| --- | --- | --- |
| [`devices/v1`](devices/v1) | Activation, command, telemetry and configuration v1 schemas; expression-evaluator parity cases | Runtime contract tests, API/runtime parity tests |
| [`devices/v2`](devices/v2) | `device-configuration.v2` (adds incoming conversions); conversion parity cases | API configuration snapshots, runtime |
| [`events/v1`](events/README.md) | `telemetry.committed.v1` | Runtime committed-telemetry feed and its consumers |
| [`rules/v1`](rules/v1) | Workflow v1, `geofence-rule.v1` definition, state, transition, deployment, simulation request and expected trace | Geofence rules |
| [`rules/v2`](rules/v2) | `automation-workflow.v2` DAG schema and a reference graph; `alert-limits`: golden graphs with the alert limits read from each, tested by the API's automation limits and probed on the runtime's evaluator (spec 037) | DAG automation, alert limits |
| [`analytics/v1`](analytics/v1) | `activities.json`: what the portal may send as product analytics, each activity with its module and the details it needs or may have, and each detail with its kind and allowed words (spec 055, [ADR-085](../docs/adr/ADR-085-product-analytics-through-the-api.md)) | `domain/analytics` in `apps/api-go`, whose copy a test keeps equal; the portal's typed list |
| [`dashboards/v1`](dashboards/v1) | Panel suggestion parity cases: the **Add panel** ranking with its reasons, every panel type's incompatibility, new-source defaults, panel placement and the band colours for named tones | `suggest.test.ts` and `model.test.ts` (portal) |
| [`reports/v1`](reports/v1) | `report-content`: one period of a management report as it is shown, with every text ready to print (spec 046). `fixtures/` holds seven documents that every drawing is tested with; the API writes them (`UPDATE_CONTRACTS=1 go test ./domain/reports`) and its tests keep them what it would write now | `domain/reports` in `apps/api-go`, `@iot-os/api-client`; the portal's pages and the PDF as they are added |
| [`push/v1`](push/v1) | `alert-push.v1`: the encrypted body of every push alert (spec 033) | The alerts worker's tests in the API, the portal's service worker formatter |
| [`push/v2`](push/v2) | `alert-push.v2`: as v1, with `escalated` and who is told next (spec 053). The service worker reads both; nothing sends it yet | The portal's service worker formatter |
| [`location/v1`](location/v1) | `location-binding.v1`, `location-fix.v1`, 30 location scenarios | Location resolver, geofences, integration API |
| [`adapters/v1`](adapters/v1) | Decoder input/output, adapter source settings, webhook routing file, receiver reports, tenant runtime events, Fetch now results (spec 020); the OPC UA connector's requests and answers (spec 038); `command-result.v1`, what an adapter answers for a device command it was asked to write to a building's server, carried as the body of a Sparkplug data message (spec 040) | Adapter services tests, API adapter tests |
| [`pointmaps/v1`](pointmaps/v1) | `point-map.v1`: for one device type, which point feeds each reading and which equipment it applies to; OPC UA addresses by namespace URI and path of names (spec 038). `point-map.v1.rules.json` holds the rules no schema states (unique keys and source ids, overrides and missing naming readings of the map, one way of addressing), checked by `tooling/verify-devices-contracts.py`, the connector library and `domain/adapters/pointmapcheck.go` in the API. A reading may carry `command` (spec 040, ADR-056): limits or states, the reading that shows its state, and an override's automatic value; its rule cases may name what the `server` says about a point (writable, range, states), since a command is refused on a point the server does not mark writable and with limits wider than the server's | `services/adapters/lib/opcua`, `domain/adapters` in `apps/api-go`, the portal's point map editor |
| [`ingestion/v1`](ingestion/v1) | Canonical telemetry envelope family (`telemetry.envelope.v1`, `source.presence.v1`, `source.announcement.v1`, `ingestion.rejection.v1`), read strictly. Only the empty catalogue exists so far | Reference reader in the runtime, not wired into any live path |
| [`internal`](internal) | Control-plane and runtime protocol: control messages, runtime events, delivery wrappers and the `/state` snapshot, read tolerantly. The catalogue and its schema exist; entries are added with each contract | The API and the runtime ([ADR-014](../docs/adr/ADR-014-control-plane-data-plane-http-integration.md)) |
| [`definitions/device-profiles`](definitions/README.md) | Example compiled profile definitions | Simulator preparation, seeders, tests |
| [`units/v1`](units/v1) | Unit catalogue (`units.json`) | Profile authoring (`GET /api/v1/units`) |
| [`openapi`](openapi) | `openapi.json`, the OpenAPI 3.1 description of `/api/v1` and `/api/integration/v1`, edited by hand; `unlisted-routes.json`, the routes it leaves out and why ([the rules](#the-openapi-contract), [API surface](../docs/reference/api.md#contract)) | The API's conformance gate, the docs site, the SDK and client-library types |
| [`agents`](agents) | `tools.json`, the tools an AI agent finds at `/mcp`, `go-tools.json`, those declared outside it, both edited by hand, and `assistant-tools.json`, those of the portal's assistant, written by its test (`UPDATE_CONTRACTS=1`) | The API's agent tests, the docs site |
| [`firmware/v1`](firmware/v1) | Device brief and starter manifest, with the fixture profiles and settings that starters are built from (specs 026, 027) | API firmware tests, `tooling/firmware` |
| [`sparkplug`](sparkplug) | Eclipse Tahu `sparkplug_b.proto` pinned in `upstream.json`, binary fixtures with `expected.json` | Runtime decoder, simulators ([Sparkplug](../docs/reference/sparkplug.md)) |

Check them with `.local/devices/python/bin/python tooling/verify-devices-contracts.py`
plus the Go test suites ([testing](../docs/dev/testing.md)). The checker
walks every `*.schema.json` under a `v<N>/` directory or `internal/`, so a new
contract directory needs no script change. It skips `openapi/`, which
has [its own check](#the-openapi-contract). The rules below are recorded in
[ADR-015](../docs/adr/ADR-015-internal-contract-validation.md).

## Rules

- Additive fields stay within a major version; removing or renaming a field,
  adding a required field, removing an enum value, changing a type or `const`, or
  tightening a limit needs a new version (`…v2`). Producers state their version,
  and consumers reject versions they do not support instead of guessing.
- Identity and tenancy never come from a device payload. Contracts carry
  organization, device, configuration and generation identities assigned by the
  platform. User references are the integer `user_id`.
- A change to a contract changes its fixture and cases in the same commit and
  keeps every consumer's tests green.

### Files and naming

| Thing | Rule | Example |
| --- | --- | --- |
| Contract id | Control messages and runtime events: the wire `type`. Wrappers and the snapshot: `internal.<name>.v<major>`. Envelope family: the `schema_version` value | `device.applied.v1`, `internal.control-state.v1`, `telemetry.envelope.v1` |
| File stem under `internal/` and `ingestion/` | The contract id | `internal/events/device.applied.v1.schema.json` |
| Golden example | `<stem>.fixture.json`, one realistic valid instance | `internal/events/device.applied.v1.fixture.json` |
| Cases | `<stem>.cases.json`, valid and invalid cases | `internal/events/device.applied.v1.cases.json` |
| `$id` | `https://iot-os.local/contracts/<path from contracts/>`; the checker assumes it when a schema has none | `https://iot-os.local/contracts/internal/events/device.applied.v1.schema.json` |
| Dialect | `"$schema": "https://json-schema.org/draft/2020-12/schema"` | |
| Field names | `snake_case`; platform identities end in `_uuid` | `organization_uuid` |

Existing schemas keep their paths (`devices/v1/activation.schema.json` is
`device.activate.v1`) and new message schemas reference them with `$ref` instead of
copying them.

### Reading: closed schemas, tolerant internal readers, strict envelope readers

- Every object schema sets `additionalProperties: false`, and producers are tested
  against the schema as written, so they never send an undeclared field.
- Consumers of internal messages (`internal/` and the schemas they reference) read
  tolerantly: they ignore fields they do not know, and validators drop
  `additionalProperties` and `unevaluatedProperties` errors.
- Readers of the canonical envelope family (`ingestion/`) are strict: they reject
  any field their supported version does not define, so readers ship support for a
  new optional field before any producer sends it.
- `oneOf` branches are told apart by a `const` property that every branch requires
  (for example `schema_version` or `type`), or by disjoint JSON types (an object or
  `null`), never by `additionalProperties`. Tolerant filtering then cannot change
  which branch matches. The checker enforces this after resolving `$ref`.
- Limits (`maxItems`, `maxLength`, numeric ranges) are part of the contract. Limits
  JSON Schema cannot express are listed in the schema `description` and enforced by
  the reader.
- A message schema's `description` names its producers, consumers, delivery
  guarantee (at least once), deduplication key and fencing fields, matching its
  catalogue entry.

### Secret fields

Mark a property that carries a credential with `"$comment": "secret"`. Every
example value at that location (fixture and cases) must be a string starting with
`placeholder-`, or `null`; the checker fails on anything else and never prints the
value. Real credentials never enter git.

### Cases files

A cases file is an array in the JSON-Schema-Test-Suite shape:

```json
[
  { "description": "applied with a v2 configuration", "valid": true, "data": {} },
  {
    "description": "missing generation",
    "valid": false,
    "error": { "keyword": "required", "instance_location": "/payload" },
    "data": {}
  },
  {
    "description": "a field added by a newer producer",
    "valid": false,
    "tolerant_valid": true,
    "error": { "keyword": "additionalProperties", "instance_location": "/payload" },
    "data": {}
  }
]
```

- `valid` cases must validate against the closed schema.
- Every invalid case names the `keyword` and `instance_location` (a JSON Pointer,
  `""` for the root) it fails on. The checker accepts it only when every error it
  produces is that one (or contains it, for `oneOf` and similar), so a case cannot
  pass for another reason.
- `tolerant_valid: true` marks an unknown-field case: invalid for producers
  (closed), valid for tolerant consumers. Its keyword must be
  `additionalProperties` or `unevaluatedProperties`, and it must pass once those
  errors are dropped. Every other invalid case of a tolerant contract must still
  fail in tolerant mode, so an unknown-field case there must be marked.
- Envelope-family cases may instead name a reader code
  (`"error": {"code": "duplicate_value"}`) for a rule JSON Schema cannot express.
  The checker requires such a case to be valid against the schema; only the
  reference reader evaluates the code.
- Schemas no catalogue lists are judged as tolerant, except under `ingestion/`,
  which is strict.

### Catalogues

[`internal/catalogue.json`](internal/catalogue.json) lists every internal message
contract and [`ingestion/v1/catalogue.json`](ingestion/v1/catalogue.json) the
envelope family. Both follow
[`internal/catalogue.schema.json`](internal/catalogue.schema.json):

| Field | Meaning |
| --- | --- |
| `id` | Contract id, unique across both catalogues |
| `group` | `control`, `event`, `wrapper` or `state` for internal messages; `envelope` for the envelope family |
| `schema` | Path under `contracts/` |
| `producer`, `consumer` | `control_plane` or `runtime`; `adapter` and `ingestion` for the envelope family |
| `dedup` | The field consumers deduplicate on, or `none` |
| `fences` | Fields consumers compare to drop stale messages (generation, operation, session) |
| `reading` | `tolerant` for internal messages, `strict` for the envelope family |
| `live_check` | Where the running system checks it (`<side>:<location>`), or `none` |
| `producer_tests`, `consumer_tests` | Test files, from the repository root, that exercise the contract on each side |

The checker fails when an entry's schema, fixture or cases file is missing, when
the cases lack a valid or an invalid example (a `tolerant_valid` case does not count
as invalid), or when a listed test file does not exist or does not mention the id. Envelope-family entries may leave
`producer_tests` empty while no component produces the envelope.

## Validators in the services

The runtime holds a registry of these contracts; the control plane compiles the one it
checks at run time, a saved point map ([ADR-015](../docs/adr/ADR-015-internal-contract-validation.md)):

| Side | Code | Library | Contracts root |
| --- | --- | --- | --- |
| Runtime | [`internal/contracts`](../services/runtime/internal/contracts/registry.go) | `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3 | `IOT_CONTRACTS_PATH`, default `/contracts` (the runtime image copies `contracts/` there) |
| Control plane | [`support/contracts`](../apps/api-go/support/contracts/contracts.go) | the same | `IOT_CONTRACTS_PATH`: the checkout locally, `/var/contracts` in images |

- The runtime loads the two catalogues and the same schemas as the checker (every
  `*.schema.json` under a `v<N>/` directory or `internal/`, never `openapi/`), and
  resolves `$ref` across files by `$id`. A schema without `$id` gets its path.
- A contract is named by its catalogue id, its schema path under `contracts/`, or
  its `$id`. `reading` comes from the catalogue; a schema no catalogue lists is read
  strictly under `ingestion/` and tolerantly elsewhere.
- **Strict** validates the schema as written. **Tolerant** validates copies of the
  schemas without `additionalProperties: false` and `unevaluatedProperties: false`,
  so `oneOf`, `anyOf`, `not` and `if` are evaluated again without the unknown-field
  rules (a `oneOf` branch that failed only on an unknown field matches), as the
  checker's tolerant mode does. Filtering those errors out of a strict result would
  leave the `oneOf` failure behind.
- A result is a list of `{keyword, instance_location}` pairs, plus the `missing`
  property names of a `required` failure, taken from the schema. It never carries
  values. `date`, `date-time` and `uuid` formats are asserted; the checker in CI
  asserts `date` and `uuid` only, so a case that must fail on a malformed time uses
  a `pattern`.
- A missing contracts root gives a disabled registry instead of an error. The
  runtime compiles every schema once at load and disables the registry, with the
  reason, if one fails.
- Test helpers: `contractstest.AssertProduced` and `contractstest.Cases` in the
  runtime, `tests.SharedSchema` and `tests.AssertConforms` in the API ([testing](../docs/dev/testing.md#contract-assertions)).
  Nothing in the running runtime calls the registry yet; the live
  log-and-count checks come with spec 002 PR 9.

## The OpenAPI contract

`openapi/openapi.json` is written by hand, in the change that alters an operation.
[`check-openapi.mjs`](../tooling/contracts/check-openapi.mjs) checks it:

```sh
node tooling/contracts/check-openapi.mjs                      # valid, in order, every rule below
node tooling/contracts/check-openapi.mjs --write              # put the files in order first
node tooling/contracts/check-openapi.mjs --base origin/main   # and compare with a commit
```

- The API's tests hold every answer they receive to it, and
  `node tooling/api-conformance.mjs` fails unless each operation has been seen to
  succeed and to refuse
  ([conformance](../specs/041-laravel-go-api/contracts/conformance.md)).
- **Versions.** The integration API is `1.MINOR.PATCH`. The pull request that changes
  an integration operation raises it: a new operation, field or value is a minor
  version, a corrected description a patch. Nothing is removed or narrowed within v1,
  so its answers allow properties a client does not know yet. Portal operations have no
  such promise.
- `x-schema-status: pending` marks an answer whose schema is not written. `--base`
  refuses a new one; the list may only shrink.
- `x-runtime-shaped` marks an answer the runtime writes and the API passes on as it is.
- A request body may be at most 26 MiB; larger ones are refused with 413 before the
  application sees them.

## Not contracts here

- **Canonical ingestion.** No canonical telemetry envelope or native JSON ingestion
  was built; the runtime ingests Sparkplug B only, and adapters translate vendor
  payloads into Sparkplug ([overview](../docs/architecture/overview.md#what-was-not-built)).
- **Definition activation.** There is no `definition.activated.v1` event; device
  configurations and workflow deployments carry their definitions inline through the
  API's outbox ([ADR-014](../docs/adr/ADR-014-control-plane-data-plane-http-integration.md)).
- **Integration events.** `integration-event.v1` is defined by the API's journal and
  the SDK's validators ([events](../docs/reference/events.md#integration-events)).
