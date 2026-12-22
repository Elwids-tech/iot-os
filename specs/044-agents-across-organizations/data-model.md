# Data Model: Agent Connections Across Organizations (Spec 044)

All changes are in `public` and so are a PHP migration (ADR-060), with no PHP model.

## `agent_connections` (changed)

| Column | Change | Meaning |
| --- | --- | --- |
| `reach` | new, string(12), not null, default `organization` | `organization`, `member` or `platform` |
| `organization_id` | now nullable | Set only when `reach = organization` |

Constraints (PostgreSQL):

- `agent_connections_reach`: `reach in ('organization', 'member', 'platform')`, and
  `(reach = 'organization') = (organization_id is not null)`.
- `agent_connections_access_level` adds: `access_level = 'operate'` needs
  `reach = 'organization'`. A partner application stays in one organization.
- Index `(reach, user_id) where revoked_at is null`, used when an administrator lists the
  wider connections that concern their organization.

Existing rows become `reach = 'organization'` through the default. Nothing else moves.

## `agent_connection_stops` (new)

An organization administrator's disconnect of a wider connection.

| Column | Type | Meaning |
| --- | --- | --- |
| `id` | bigint | |
| `agent_connection_id` | foreign key, cascade on delete | |
| `organization_id` | foreign key, cascade on delete | Where it was stopped |
| `stopped_by_user_id` | foreign key to `users`, null on delete | |
| `created_at` | timestamp | |

Unique `(agent_connection_id, organization_id)`. A stop is final for that pair. The
person connects again to work there.

## `agent_activity` (changed)

`organization_id` becomes nullable. It is null for a call that named no organization or
that was refused before one was resolved. The index `(organization_id, created_at)`
stays, and administrators read only rows of their own organization.

## `agent_proposal_groups` (unchanged)

A review already belongs to one organization (`organization_id`, not null). On a wider
connection it takes the organization the call named.

## Reach, resolved on each call

```text
reachable(connection, person, organization) =
      organization exists and is not deleted
  and agent_access_enabled
  and no stop for (connection, organization)
  and case connection.reach
        organization: organization.id = connection.organization_id and person is a member
        member:       person is a member
        platform:     person is a super administrator now, or else person is a member
```

One query answers this for a named organization, and one lists the reachable
organizations for `list_organizations` and consent.
