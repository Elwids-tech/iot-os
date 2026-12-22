# MCP changes (spec 044)

A connection with reach `organization` answers exactly as today: same tool list, input
schemas, results and instructions (SC-004).

On a connection with reach `member` or `platform`:

## Instructions

> You are connected to *{app}* as *{person}*, with *{Read / Read and drafts}* access, in
> every organization this person can open that allows agents. Call `list_organizations`
> first, and name the organization (`organization_uuid`) in every other call. Results from
> different organizations belong to different customers: never mix them in one change.

The rest (untrusted data, no live actions, review URLs) is unchanged.

## `list_organizations` (new, `contracts/agents/go-tools.json`, level `read`)

Input: none. Listed only on wider connections.

```jsonc
{ "data": {
    "organizations": [{ "uuid": "…", "name": "…", "time_zone": "…" | null, "access": ["Device.view", …] }],
    "switched_off": [{ "uuid": "…", "name": "…" }]  // organizations the person can open with agent access off
} }
```

`access` names the tool permissions the person holds there, so the agent knows where it
may save dashboards (ADR-064).

## Every other tool

- `inputSchema.properties.organization_uuid` (`string`, `format: uuid`) is added when the
  tools are listed. It is never required in the schema, because one reachable
  organization may be used without it.
- The organization is taken out of the arguments before the tool's own validation.
- Refusals:
  - `organization_required`: several organizations are reachable and none was named.
    `details.organizations` lists them as `{ uuid, name }`.
  - `not_found`: the organization does not exist or this connection may not reach it now.
- Results add `organization: { uuid, name }` beside `data` and `untrusted`.
- `portal_url` (and `review_url`, on reviews) already carry the organization in their path.
