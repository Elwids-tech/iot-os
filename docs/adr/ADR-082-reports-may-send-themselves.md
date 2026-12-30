# ADR-082: A Report May Be Sent Without Review, If Its Author Chose That

**Status:** Proposed
**Date:** 2026-12-29
**Amends:** [ADR-070](ADR-070-agents-save-report-drafts.md),
[ADR-071](ADR-071-issued-reports-outlive-readings.md) and constitution principles V and VII

## Context

[Spec 046](../../specs/046-management-reports/spec.md) first said that a schedule prepares a draft
and a person issues it, and left a later choice open. On 2026-12-29 the owner asked for reports
that are made and emailed to chosen people by themselves, and decided that this is a choice on
each report.

Nobody looks at such a report before its readers do. A gap in the data, or text an AI wrote,
would reach them unseen.

## Decision

- **Review stays the default.** A person who may schedule the report can switch it to **Send
  automatically**. The switch is theirs to make in the portal: no AI tool can set it.
- **A person has issued the report before.** Automatic sending can be switched on only after a
  person issued an edition of it, so that somebody has seen what readers will get.
- **It holds only what the platform wrote and calculated.** The platform's own summary is used.
  Commentary is never carried over, and a text section without text is left out.
- **It waits for a person when something is wrong.** The edition stays a draft, and the author is
  told why, when: a reading covers less than 90% of the period; anything blocks issuing, such as a
  figure that cannot be calculated or a device that is gone; a limit is still an AI's choice; an
  agent or the assistant changed the report since a person last issued it; or a draft for that
  period already exists. It is not tried again for that period.
- **After an interruption only the latest period is sent.** Earlier ones wait as drafts, so that
  readers do not get several at once.
- **It is issued in the name of the schedule's owner, and says so.** The history and **About the
  data** state that it was issued automatically. When the owner has left or may no longer see a
  device, nothing is prepared or sent.

An edition issued this way is fixed and kept like any other (ADR-071).

## Consequences

- ADR-070's "only a person issues an edition" becomes: a person issues it, or a schedule a person
  set to do so. What AI must not do is unchanged.
- The constitution moves to 2.3.0: principle V names the schedule's rule, and principle VII speaks
  of an issued edition, whoever issued it.
- A wrong limit or a badly chosen reading goes out every period until somebody notices. The first
  edition issued by a person is what limits this.
- An organization with devices that often go offline will find its reports waiting. That is
  intended: the reason names the device.
