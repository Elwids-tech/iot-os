# ADR-064: Agents Save Dashboards Directly, Private Until Shared

**Status:** Proposed
**Date:** 2026-12-22
**Amends:** [constitution](../../.specify/memory/constitution.md) principle V, and
[spec 004](../../specs/004-ai-agent-access/spec.md) User Story 5 (FR-026, FR-026a and
FR-028 for dashboards)

## Context

Spec 004 made every agent write a proposal: the agent prepares a dashboard, the person
opens a review link, previews it and applies it. The first real use (20 gauges for a
refrigeration demo, 2026-12-22) showed the cost: the person had to open a review, preview
it and press Apply before they could see what they asked for, and every follow-up edit
went through another review.

A dashboard only reads data the person may already see. Pressing a control on it is
still the person's own action, checked against their command grants. A bad dashboard is
undone by restoring a revision, which the portal already keeps for every save.

On 2026-12-22 the owner decided that agents should save dashboards directly: the person
gets a link, opens it, and asks for edits that the agent makes. Asked whether a dashboard
an agent saves should be visible to the organization at once, the owner chose "private
until shared".

## Decision

- **Agents save dashboards.** On a **Read and drafts** connection, with the person's
  `Dashboard.create` (new dashboards) or edit ability on the dashboard (changes), an agent
  saves a dashboard in the person's name. The save is checked exactly as a portal save is.
  A save that fails the check changes nothing and answers what failed.
  - `save_dashboard` creates a dashboard, or saves a change to one at the revision the
    agent read; a dashboard that has moved on is refused with a conflict.
  - `copy_dashboard` saves copies of a one-device dashboard onto up to 100 devices.
    Copies that fail the check are skipped and reported; the rest are saved.
  - The prepare tools (`prepare_dashboard`, `prepare_dashboard_copies`) and
    `get_review_status` leave the catalogue.
- **Private until shared.** A dashboard an agent creates starts with restricted access and
  no shares, so only the person (its owner) and those who manage dashboards can open it.
  Sharing stays the person's: agents still cannot change access or sharing. Changing an
  existing dashboard leaves its access as it was.
- **Every agent save is a revision.** Each save records the agent origin on its revision
  and in the activity log, and the connection's activity lists the call. The person
  restores an earlier revision from the dashboard's history to undo it.
- **Agents still cannot delete** dashboards, publish them to kiosks or public links, or
  send device commands.
- **Reviews stay for other work.** The review page and proposal storage remain for the
  drafts spec 004 still plans (device onboarding, User Story 4). Open dashboard reviews
  prepared before this change can still be applied until they expire.
- **Go build only**, as ADR-060 requires for new work. The PHP build has no dashboard
  tools.

## Consequences

- What the person asked for exists when the agent answers, and edits are one message.
- Mistakes land in the person's own private dashboard and are undone by restoring a
  revision rather than prevented by a review.
- Constitution principle V gains its first exception to "writes are proposals"; the
  constitution moves to 2.0.0.
- The **Read and drafts** level now also means "saves dashboards", and the portal says so
  where a person picks it.
- Agent clients holding the old tool names see them disappear; the server announces its
  tools on connect, so a reconnect is not needed.
