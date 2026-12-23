# Contract: The Conformance Gate

It began as the port's progress check. Since
[ADR-065](../../../docs/adr/ADR-065-php-retired.md) it is a gate: every operation must
be correct.

## Inputs

| File | Owner | Content |
| --- | --- | --- |
| `contracts/openapi/openapi.json` | Written by hand, checked by `tooling/contracts/check-openapi.mjs` | Every operation of the public contract |
| `contracts/openapi/unlisted-routes.json` | Written by hand | Every route the API serves that the document does not describe: id (the name, or methods and path), name, methods, path, parameter patterns, and whether it has a session (`web`) |
| `apps/api-go/conformance/ported.json` | The Go application | The gate list ([data-model](../data-model.md#gate-list-appsapi-goconformanceportedjson)) |
| `apps/api-go/storage/conformance/*.jsonl` | Written by the Go test client | One line per response: test, operation, status, and a result (below); and one line per test saying whether it failed |
| `apps/api-go/storage/conformance/routes.json` | Written by the Go tests from the built application's `route:list --json` | The routes the Go application serves, each with its middleware |
| `apps/api-go/storage/conformance/guards.json` | Written by the Go tests from the table the routes are registered from (`routes.Declared`) | For each route of the contract: method, path, `authentication` (`["session"]` or none), `abilities` and `rate_limits`, in the contract's own words |

A response's result is one of:

| Result | Meaning |
| --- | --- |
| `validated` | The status is documented and the body matches the schema |
| `violation` | It is not, with the detail. The test fails |
| `unchecked` | A route outside the contract: there is no schema |
| `matched` | The answer equals a recorded example, named in the detail |
| `refused` | The not-available response from an open operation, for a part not served |
| `server_error` | A `500` the test said it expected |

Only `validated` and `violation` count as a status of the contract's.

## `tooling/api-conformance.mjs`

| Call | Does |
| --- | --- |
| `--report` | Joins the inputs and writes `conformance-report.json` and a summary table. Exit 1 unless every operation is `correct` and every route the application serves is in the document or in `unlisted-routes.json` |
| `--report --against <ref>` | Also fails when an operation on the gate list at `<ref>` is no longer served and is not named in `--allow` |
| `--hash <id>...` | Prints the hash to write in the gate list |
| `--stack <url>` | Reads `/health/build`, then sends every read without credentials: none may answer the not-available response. Writes are counted and not sent |

## Report

```json
{
  "generated_at": "2026-12-02T00:00:00Z",
  "implementation": "go",
  "totals": { "correct": 3, "wrong": 0, "not_ported": 551, "behind": 1 },
  "stale": [],
  "operations": [
    {
      "id": "devices.index",
      "kind": "contract",
      "method": "GET",
      "path": "/v1/organizations/{organization}/devices",
      "domain": "Devices",
      "state": "correct",
      "evidence": { "route": "match", "statuses": { "200": "validated" } }
    }
  ]
}
```

`stale` lists gate-list entries for operations that no longer exist. `partial` lists
operations that are correct in what they serve and still refuse a part (the gate
list's `not_yet`). A `wrong` row also has `problems`, one line each. `kind` is
`contract` or `unlisted`. For an unlisted route there is no schema to validate
against, so `correct` means: open, the route matches by method and path, it has a
session exactly when `unlisted-routes.json` says `web`, and a test requested it.

## What makes an operation correct

1. It is on the gate list with the current contract hash.
2. The Go route for it has the contract's method and path, and the same
   authentication, abilities and rate limit as the contract states.
3. For each success status the contract documents, at least one test received that
   status and the body validated against the contract's schema.
4. No test for it failed.
5. For an operation of the integration API, a test also received its refusals: 401, 403
   and 404 where the contract documents them, and 422 where it takes input.

In 2, the Go application's side is `guards.json`, and the built application's route
list must carry the middleware it stands for: `app/domain/authentication.Required`
when the contract's `security` names `session`, `app/support/api.Throttle` when it
has `x-rate-limits`. Rate limits are compared whatever their order.

An operation the contract lists as pending (its body is not yet described) also needs
something to stand in for the schema: for each success status, a test must have received
an answer equal to a recorded example (`matched`). The examples are what the PHP
application answered, frozen in `apps/api-go/tests/template` and replayed by
`apps/api-go/tests/examples.go`. A new operation describes its body instead.

## A part not served

The gate list may name a success status an operation refuses with the not-available
response (`not_yet`), and the report then lists it under `partial`. The port used it;
`main` has none.
