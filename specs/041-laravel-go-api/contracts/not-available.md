# Contract: The Not-Available Response

Lands in Phase 1 as `contracts/internal/build/api.not-available.v1.schema.json` with a
fixture and cases. Only a Go build ever sends it. It is not part of the public
contract: no release contains a build that can send it until every operation is open.

Sent for any request whose operation is closed (not ported, or ported against an older
contract), before authentication, validation or rate limiting.

```http
HTTP/1.1 501 Not Implemented
Content-Type: application/json
X-Api-Build: go
Cache-Control: no-store

{
  "message": "This operation is not available in this build of the API.",
  "code": "not_available_in_this_build",
  "operation": "devices.index",
  "reason": "not_ported"
}
```

| Field | Values |
| --- | --- |
| `code` | Always `not_available_in_this_build` |
| `operation` | The `operationId`, or the route name for a route outside the contract; `null` when the path matches no known route (those get the ordinary 404) |
| `reason` | `not_ported`, or `behind` when the operation was ported against an older contract |

Rules:

- The same response is used when an open operation meets a case it cannot serve yet,
  for example signing in a person who has two-step sign-in before Phase 4. `reason` is
  then `not_ported` and `operation` names the missing part.
- It is never cached and never sent with a partial body.
- Every response from a Go build carries `X-Api-Build: go`.
