# Contract: Build Information and the Claim

> The PHP application was removed on 2026-12-22
> ([ADR-065](../../../docs/adr/ADR-065-php-retired.md)). The claim now only takes over a
> database it left; the rest here is the port's design.

Lands in Phase 1 as `contracts/internal/build/api.build.v1.schema.json` with a fixture
and cases, registered in `contracts/internal/catalogue.json` (producer: either API;
consumers: stack tooling and the progress check).

## `GET /health/build`

Served by both applications, without sign-in, beside `/health/ready`.

```json
{
  "implementation": "go",
  "owner": "go",
  "schema": "2026_12_17_000100_example_migration",
  "contract": "sha256:…",
  "operations": { "open": 3, "total": 555 }
}
```

| Field | Meaning |
| --- | --- |
| `implementation` | `php` or `go`: the application answering |
| `owner` | The `implementation` in `api_build`. When it differs, the API answers 503 here and on its readiness probe, and exits |
| `schema` | The newest PHP migration the application was built for |
| `contract` | Hash of the `contracts/openapi/openapi.json` it was built with |
| `operations.open` | How many operations and routes it serves; for PHP always the total |

The response names no operation and carries nothing a signed-out visitor could not
read in the public contract.

## `api:claim` (both applications)

| Call | Result |
| --- | --- |
| `api:claim` | Makes this application the owner. Exit 0 and a line naming the previous owner |
| Already the owner | Exit 0, "already claimed" |
| The other application has a fresh heartbeat | Exit 1, naming the process seen and when |
| The other application has unfinished queued work | Exit 1, with counts per queue |
| `api:claim --clear` | As above, but discards the other application's queued work after listing it, then claims |
| `api:claim --status` | Prints the row; changes nothing |

A successful claim deletes the other application's sessions and records `claimed_at`,
`claimed_by` and `previous`.

## Process guard

- API: checks at boot and on each readiness probe.
- Queue workers and long-running commands: each loop.
- Scheduler: each tick.

A process that does not own the database logs one line (`this database is claimed by
<owner>; run api:claim to change it`) and exits non-zero.
