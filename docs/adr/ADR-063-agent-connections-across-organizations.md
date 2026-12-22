# ADR-063: An Agent Connection May Cover Every Organization Its Person Can Open

**Status:** Proposed
**Date:** 2026-12-21
**Amends:** [ADR-018](ADR-018-agent-access-oauth.md) (decisions 3 and 4: one organization
per connection, members only)

## Context

ADR-018 binds each agent connection to one organization, chosen when the person approves
it, and [spec 004](../../specs/004-ai-agent-access/spec.md) keeps agents out of
organizations a platform administrator can open without being a member.

In practice:

- A hosted agent such as Claude holds one connection per server address. To work in
  another organization, the person disconnects and approves again.
- A super administrator who looks after customers' organizations in the portal cannot use
  an agent in any of them unless they are a member.

On 2026-12-21 the owner decided that a connection should reach every organization the
person can open, with the person's permissions in each, and that this includes everything
a super administrator can open.

## Decision

- **A connection has a reach.**
  - `organization`: one organization, as today.
  - `member`: the organizations the person belongs to, now or later.
  - `platform`: every organization, for a person who was a super administrator when they
    approved. While they are no longer one, it narrows to `member`.
  Existing connections keep `organization`. Partner applications (ADR-033) keep
  `organization` only.
- **Each call names one organization.** Every tool on a wider connection takes the
  organization it is for, and a `list_organizations` tool lists them. A call that names
  none is refused unless exactly one organization is reachable. Each result names the
  organization it came from.
- **Every call is decided when it is made.** The checks are, in order:
  1. the deployment's switch;
  2. the connection is live;
  3. the organization is in the reach and the person can open it now;
  4. the organization's agent access switch;
  5. no administrator of that organization has stopped the connection;
  6. the rate limit;
  7. the access level and the person's permissions there.
  An organization the connection may not reach gets the same answer as one that does not
  exist.
- **Organizations keep control without seeing each other.**
  - The agent access switch still binds everyone, super administrators included. It is
    each customer's consent.
  - An administrator sees a wider connection when its person is a member or it has
    worked in their organization. They see only their own organization's activity and
    last use.
  - Their disconnect becomes a **stop**: the connection ends in their organization only,
    and the stop is audited there. Only the person can end it everywhere.
- **Activity is recorded per organization.** A call that names no organization is
  recorded without one and shown only to the person.
- **Only the Go build serves wider connections** ([ADR-060](ADR-060-new-work-in-the-go-build.md)).
  The schema change is a PHP migration. The PHP build refuses a wider connection with a
  message saying so, and lists it, but never serves it.

## Consequences

- One approval covers a person's work across organizations, and joining or leaving an
  organization takes effect without reconnecting.
- A super administrator's agent can read any organization that switched agent access on.
  That is broad: the connect page says so plainly, and switching agent access off in an
  organization stops every agent there at its next call.
- One agent conversation may hold data from several customers. Agents still cannot
  publish, command or delete. Each proposal stays in one organization and is applied
  there by a person.
- Every tool call does one more lookup to resolve its organization. It is indexed and
  measured (spec 044, SC-005).
- Activity rows may have no organization, and connections may have none. Code that
  assumed both always do changes, PHP's listing included.
- Specified in [spec 044](../../specs/044-agents-across-organizations/spec.md).

## Alternatives considered

- **One connection per organization, several connections in the agent.** This is what
  the person does today. Hosted agents hold one connection per address, so it does not
  work.
- **A connector address per organization.** This puts the choice in the address. It
  needs an address for every organization, and the agent still cannot work across them.
- **Members only, also for super administrators.** This is safer, but the owner wants an
  agent to reach what the person can open, as the portal does.
- **Let the organization switch not bind super administrators.** That breaks each
  organization's consent to agents.
