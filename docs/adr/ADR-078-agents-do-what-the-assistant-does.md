# ADR-078: A Person's Own Agent Can Do What the Portal's Assistant Can

**Status:** Proposed
**Date:** 2026-12-25
**Builds on:** [ADR-018](ADR-018-agent-access-oauth.md),
[ADR-064](ADR-064-agents-save-dashboards.md) and
[ADR-069](ADR-069-assistant-drafts-dashboards.md); changes none of them

## Context

The portal's assistant and the tools at `/mcp` grew as two lists. The assistant could
prepare device profiles, data sources, automations and thresholds, and search the guides.
An agent connected from outside could not, although it acts for the same person with the
same permissions. On 2026-12-25 the owner asked that whatever the assistant can do, an MCP
client can do as well.

Spec 004 already lets a **Read and drafts** connection prepare proposals that a person
applies. What was missing were the tools, and a place for what they propose to wait.

## Decision

- **One list.** The assistant's tools are the list (`toolsFor`). Each is offered to agents
  too, and runs the same code, unless agents already have it or an exception says why not.
  A new tool therefore reaches both. A test fails when one does not.
- **Levels.** Tools that only read need `read`. The rest need `draft`. There is no new
  level.
- **Proposals wait in the portal's assistant.** Each connection has one conversation in each
  organization it works in, private to the person. What the agent proposes appears there
  as the same cards the assistant's proposals have.
- **Only the person applies.** No agent tool approves a proposal. The person decides in the
  portal, where their permission is checked again.
- **No AI of the platform's is used.** An agent's call reserves no budget and works while
  the assistant is off. After a decision the assistant does not go on; the agent reads
  the outcome.
- **Dashboards stay as they are.** Agents save them directly (ADR-064).

## Consequences

- Both lists stay equal without anyone remembering to do it. What is kept from agents is
  a short list with reasons, in
  [`outsidetools.go`](../../apps/api-go/domain/assistant/outsidetools.go).
- A change to a tool's wording or arguments changes what agents see. The contract file
  `contracts/agents/assistant-tools.json` shows it in review.
- Existing **Read and drafts** connections get the new tools without a new consent. They
  save nothing by themselves, and need the permissions the person already has.
- A person sees conversations they did not start, named after the agent.
- Neither the assistant nor an agent can register a device or a gateway. Spec 004 plans
  `prepare_device_registration`; built as a tool of the assistant, it would reach both.
