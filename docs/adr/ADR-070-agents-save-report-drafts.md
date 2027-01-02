# ADR-070: AI Drafts Reports, and Only a Person Issues Them

**Status:** Accepted; amended by [ADR-082](ADR-082-reports-may-send-themselves.md)
**Date:** 2026-12-24
**Amends:** [ADR-064](ADR-064-agents-save-dashboards.md),
[ADR-069](ADR-069-assistant-drafts-dashboards.md) and constitution principle V

## Context

[Spec 046](../../specs/046-management-reports/spec.md) adds reports for management. The owner
wants people to make them with their own AI agent as well as with the portal's assistant,
because an organization may keep readings from the assistant and still allow agents.

Principle V says that what an AI writes is a proposal a person reviews, with one exception: a
person's own agent may save a dashboard (ADR-064). A report is not a dashboard, so today an
agent may not save one.

## Decision

- **An own agent saves a report draft directly**, in the person's name, private to them until
  they share it. The rules are those of ADR-064: the person's permissions, the same check as a
  save in the portal, refused when the report changed since it was read, and every save a version
  the person can undo.
- **The portal's assistant drafts, and the person saves**, as for dashboards (ADR-069).
- **Only a person issues an edition.** No AI tool issues, sends, shares, schedules or deletes one.
  A draft is seen by nobody but those who may edit the report.
- **No AI supplies a figure.** The tools name readings and limits. A value sent for a figure or a
  chart is refused.
- **A number in an AI's text is checked.** From the assistant, a sentence with a number that
  matches no calculated figure does not reach the draft. From an own agent it is marked, because
  the platform cannot see what the person told the agent, and a person confirms it before issuing.
- **Two settings stay separate.** The reading data setting (ADR-068) covers the assistant. The
  organization's agent access covers own agents, and the portal says that what they read goes to
  the person's own AI provider.

## Consequences

- Principle V's exception covers a dashboard and a report draft, and "issue" and "send" join what
  AI must not do. The constitution moves to 2.2.0.
- A draft needs no review before it exists: issuing is the review.
- A person can still issue a wrong sentence. The history keeps who drafted it.
