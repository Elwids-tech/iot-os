# Data Model: A Laravel Go Build of the API

The feature adds one table and one schema. Every other table is the existing one,
unchanged.

## `public.api_build` (new, created by a PHP migration)

One row, always. It says which application owns the database.

| Column | Type | Notes |
| --- | --- | --- |
| `id` | smallint, primary key | Always 1 (check constraint) |
| `implementation` | text | `php` or `go` (check constraint); `php` when the migration runs |
| `claimed_at` | timestamptz | When the current owner claimed it |
| `claimed_by` | text, nullable | Free text from the claim command: who or what ran it |
| `previous` | text, nullable | The owner before this claim |

**Rules**

- Only `api:claim` writes it, in one transaction with the checks below.
- A claim is refused when the other application has a fresh heartbeat in
  `operation_heartbeats` (the table the scheduler already writes), or unfinished rows
  in its jobs table, unless the command is told to clear that work.
- A successful claim deletes the other application's sessions.
- Every process reads it and exits when `implementation` is not its own.

**States**: `php` → `go` → `php` … Each change is one claim.

## Schema `api_go` (new, created empty by a PHP migration)

Owned by the Go application's migrations. Its connection uses
`search_path = api_go, public`.

| Table | Purpose |
| --- | --- |
| `migrations` | The Go application's own migration records |
| `sessions` | Its sessions |
| `jobs`, `failed_jobs`, `job_batches` | Its queue |
| `cache`, `cache_locks` | Its cache and locks (rate limits, schedule overlap) |
| `workflow_*` | Created only if a phase adopts the framework's workflows |

The Go database role may create and alter tables in `api_go` only. In `public` and
`device_runtime` it has the rights the PHP application's role has on rows, and none on
structure.

## Carried-over data

Values whose stored form matters to both applications. Each row gets a check, in the
phase shown, that the Go application reads what PHP wrote and that PHP reads what
the Go application wrote.

| Data | Stored form | Phase | Spike |
| --- | --- | --- | --- |
| `users.password` | bcrypt, `$2y$`, cost 12 | 2 | Verified both ways |
| `encrypted` columns (adapter, connection, webhook and broker secrets, provider keys, push endpoints and keys) | AES-256-CBC with the application key, plain string or JSON inside | 7 to 12, with their domains | Verified both ways |
| `users.two_factor_secret`, `two_factor_recovery_codes` | The same encryption around a PHP-serialized string | 4 | Decrypts; the inner form needs the codec |
| `passkeys` | As the PHP passkeys package stores credentials | 4 | Not tested |
| `personal_access_tokens` | `id\|secret`, SHA-256 of the secret, JSON abilities | 2 | Hash verified |
| `oauth_*` tables and signing keys | As the PHP OAuth server stores them; access tokens are signed | 12 | Not tested |
| `model_has_roles`, `model_has_permissions`, `roles`, `permissions` | PHP class name in `model_type`; `organization_id` as the team | 3 | Verified |
| `activity_log` | PHP class names in `subject_type` and `causer_type`; JSON properties | 4 | Not tested |
| Billing tables | As the PHP billing package stores customers, subscriptions and items | 13 | Not tested |
| Sessions, kept sign-ins, cache, queued jobs | Each application's own | n/a | Not carried over, by decision |

## PHP class names

Polymorphic columns hold PHP class names, for example
`App\Domain\Shared\Models\User`. Each Go model that appears in such a column
declares that string as the name it is stored under, from one table in
`support/php/`, so every read and write of the column uses it. A test compares the
table with the distinct values found in the prepared test database.

## Gate list (`apps/api-go/conformance/ported.json`)

```json
{
  "version": 1,
  "operations": {
    "<operationId or route name>": {
      "contract": "<sha256 of the operation with every reference resolved>",
      "ported_in": "<pull request number>",
      "not_yet": { "<success status>": "<the part that is refused until it is ported>" }
    }
  }
}
```

- An operation is open when it is present and `contract` equals the hash computed from
  the committed contract at build time. Otherwise it is closed.
- `not_yet` is optional. It names a success status the open operation does not serve
  yet; the progress check then asks for a test of the refusal instead, and reports the
  operation as partly served ([contracts/conformance.md](contracts/conformance.md#a-part-not-served-yet)).
- Entries are added by the pull request that ports the operation and refreshed by the
  one that catches it up after a contract change.

## Operation state (the report)

One row per contract operation and per unlisted route. See
[contracts/conformance.md](contracts/conformance.md).

| State | Meaning |
| --- | --- |
| `correct` | Open, the route matches the contract, tests passed with validated responses |
| `wrong` | Open, and a static check or a test failed |
| `not_ported` | Never ported |
| `behind` | Ported, then closed because its contract changed (a kind of not ported) |

## Dependency review (`apps/api-go/DEPENDENCIES.md`)

One row per direct dependency: module, pinned version, maintainer, what it stores,
signs or sends, sensitive (yes or no), reviewed by and when, decision.

## Switch record (`switch-record.md`, Phase 14)

The conditions of FR-025, each with a link to its evidence and the date it was met,
and the owner's decision.

The release tooling reads it before it assembles or deploys a Go release
(`tooling/release/api_build.py`, T084), so its form is fixed:

```markdown
## Every operation correct
Evidence: [the conformance report](https://...)
Met: 2027-01-10

## Verification scripts and end-to-end suites on a Go build
## Cross-organization leak test
## Rehearsal of the switch and the way back
## Seven-day soak
(each with its own Evidence: and Met: lines)

## Decision
Decision: switch to the Go build
Decided by: the owner
Date: 2027-01-21
ADR: [ADR-0NN](../../docs/adr/ADR-0NN-....md)
```

Complete means every section is there; each condition has an `Evidence:` link and a
`Met:` date; the decision reads `switch to the Go build`, names who decided, is dated
no earlier than any condition, and links an ADR in `docs/adr` whose status is
Accepted (FR-026); and nothing is a placeholder (`TODO`, `TBD`, `FIXME`, `XXX`,
`YYYY`, `<...>`, `...`, `…`, an unticked `- [ ]`). The example above is not complete.

Before the soak, a `## Trial` section lets a deployment run the Go build for it
([ADR-059](../../docs/adr/ADR-059-go-build-trial-on-a-deployment.md)): `Trial: run the Go
build for the seven-day soak`, `Approved by:`, `Date:` and `Until:`. Every condition but
the soak must be met, and the deployment must set `API_GO_TRIAL=true`.
