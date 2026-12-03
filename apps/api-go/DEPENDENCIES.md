# Dependencies of the Go API

One row per direct dependency in [`go.mod`](go.mod), added in the pull request that
needs the module (spec 041, FR-023 and FR-024;
[research R13](../../specs/041-laravel-go-api/research.md#r13-third-party-modules)).
Versions are exact, `go.sum` is committed, and CI runs `go mod verify` and
`govulncheck` on every change and every night
([`api-go.yml`](../../.github/workflows/api-go.yml)).

A module that touches sign-in, tokens, authorization, encryption or payments is
**sensitive**: its source is read for the paths we use before it is adopted, and the
row says who read it.

| Module | Version | Maintainer | Stores, signs or sends | Sensitive | Reviewed | Decision |
| --- | --- | --- | --- | --- | --- | --- |
| `go.laravel.com` | v0.1.1 | Laravel | The framework: HTTP server, router, database layer, queue, scheduler, sessions, cache, console. Phase 1 uses the server, the database layer, the scheduler and the console; nothing signs in yet | Yes, from the phase that ports sign-in | 2026-12-03, pull request 1b: the paths Phase 1 uses were read (boot, middleware order, `db`, migrations, ticks, the scheduler, `laraveltest`). Its sign-in, session and encryption code is read in the phase that first uses it | Adopted for the experiment (ADR-057). A 0.x release: pinned exactly, upgraded on purpose |
| `github.com/jackc/pgx/v5` | v5.12.0 | Jack Christensen | The PostgreSQL driver. The framework already needs it; the tests use it directly to prepare their database as a superuser | No | 2026-12-03, pull request 1b. The runtime uses the same driver | Adopted |
| `github.com/santhosh-tekuri/jsonschema/v6` | v6.0.3 | Santhosh Kumar Tekuri | JSON Schema validation of responses against `contracts/internal`. Tests only: nothing in the served binary imports it | No | 2026-12-03, pull request 1b | Adopted for tests |

The Go toolchain is pinned in `go.mod` too: `go 1.27.3` is the language version the
runtime also uses, and `toolchain go1.27.4` is what builds this application, because
`govulncheck` reports GO-2026-6859 in `net/http` of 1.27.3.
