# ADR-068: Stored Readings Reach the AI Provider Only When an Organization Allows It, and the Assistant Saves Dashboards

**Status:** Proposed
**Date:** 2026-12-23
**Amends:** [ADR-064](ADR-064-agents-save-dashboards.md) and principle V of the
[constitution](../../.specify/memory/constitution.md) (who the dashboard exception covers)

## Context

The portal's assistant has never looked up stored readings, states or alerts. Spec 045 lets
it, to answer questions and compare devices, and what it reads is sent to the AI provider the
platform chose. An organization may not want that. A person's own agent already reads the
same data, and an administrator has to turn that on.

ADR-064 lets "an agent" save dashboards for a person. It was written for agents connected
from outside.

## Decision

- **An organization's switch, off by default.** While it is off, the assistant looks up no
  stored reading, state or alert. Those who may update the organization change it, the page
  names the provider first, and each change is audited. The owner chose "off" on 2026-12-23.
- **It does not cover what a person hands over:** attached files, samples used to set up an
  adapter, a captured sample or an automation run they ask about. Those work as before.
- **Reads are the person's own**, checked at each call, with the same functions as the agent
  tools, so both give one answer.
- **Figures come from the platform.** The model receives calculated figures and does not
  calculate them.
- **ADR-064's exception covers the portal's assistant.** It saves a dashboard in the person's
  name, private until shared, each save a version they can restore. One rule is stricter: a
  change to a dashboard that others can open is saved only after the person confirms.

## Consequences

- Comparison does nothing for an organization until its administrator turns the switch on.
  The assistant says so when asked.
- The switch is one per organization. It does not choose devices or readings.
- What was sent before it was turned off has left the platform. Provider retention is the
  provider's.
- The constitution moves to 2.1.1: wording only, since the exception and its limits stay.
