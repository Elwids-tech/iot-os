# HTTP contract changes (spec 044)

Operations the PHP build already serves keep their paths and request bodies. New
operations are Go only, under `go_operations` in `contracts/openapi/supplements/agents.yaml`
(ADR-060). `packages/api-client` changes in the same pull request.

## Changed: connection rows

`GET /v1/me/agent-connections` (`connection.mine`) and
`GET /v1/organizations/{organization}/agent-connections` (`connection.index`):

```jsonc
{
  "uuid": "…",
  "agent": { "name": "Claude", "redirect_host": "claude.ai" },
  "reach": "organization" | "member" | "platform",   // new
  "organization": { "uuid": "…", "name": "…" } | null, // null when reach is not organization (mine)
  "stopped_in": [{ "uuid": "…", "name": "…" }],        // new; mine only, always [] from PHP
  "access_level": "read" | "draft" | "operate",
  "last_used_at": "…",                                 // index: the last call in this organization
  "state": "active" | "expired" | "revoked" | "unavailable",
  …                                                    // unchanged fields
}
```

- In `connection.index`, a wider connection appears when its person is a member of the
  organization or it has a call recorded there. `organization` is this organization,
  `last_used_at` is its last call here, and `state` is `revoked` once stopped here.
- PHP returns `reach` and `stopped_in: []` and accepts a null `organization`. It never
  lists another organization's wider connections.

## Changed behaviour, same shape

- `GET /v1/agent-authorizations/current`: `organizations` lists every organization the
  person can open (every organization for a super administrator), each with
  `available`, `reason` and `can_manage` as before.
- `DELETE /v1/organizations/{organization}/agent-connections/{connection}`: for a wider
  connection, records a stop for this organization (`agents.connection_revoked` in its
  activity log, with `stopped_here_only: true`) and does not revoke it.
- `GET /v1/organizations/{organization}/agent-connections/{connection}/activity`: only
  calls recorded in this organization; a wider connection is found as in the index.

## New (Go only)

### `POST /v1/agent-authorizations/approve-all` (`consent.approveAll`)

Body `{ "auth_token": string, "access_level": "read" | "draft" }`. It connects the
pending request with reach `platform` when the person is a super administrator and
`member` otherwise, replacing the person's earlier connection for the client. It answers
`{ "data": { "redirect_to": string } }`.

- 403 when the request is a partner application's (they connect one organization).
- 404 or 409 as `consent.approve` for a missing or expired request.
- 422 for another access level.

### `GET /v1/me/agent-connections/{connection}/activity` (`connection.activityMine`)

The person's own connection's calls in every organization, newest first, paged as
`connection.activity`. Each entry adds `organization: { uuid, name } | null`.
