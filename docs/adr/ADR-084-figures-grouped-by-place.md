# ADR-084: Figures Are Grouped by Place When Asked, by the Platform

**Status:** Accepted
**Date:** 2026-12-30
**Relates to:** [ADR-054](ADR-054-organization-hierarchy.md) (which left figures for a place to a
decision of their own), [ADR-068](ADR-068-readings-to-the-ai-provider.md),
[ADR-083](ADR-083-reports-are-pages-of-components.md)

## Context

People ask about plants, lines and floors, not about devices. The hierarchy knows what belongs
where, and a place can be tagged with "@" in the assistant. But the assistant can only list the
devices of a place. It adds up at most 30 counters and compares at most four devices, and it cannot
look at the hierarchy itself. So "which line used the most?" ends in several calls and a guess about
which devices belong together.

## Decision

- **The platform groups, the model chooses.** A tool takes places, a reading, a period and how to
  group, and answers finished figures for each group. The model never adds up, averages or sorts.
- **Grouping happens when asked, from stored readings.** Nothing is stored for a place, so moving a
  device or renaming a line needs no recalculation.
- **One calculation for the assistant, own agents and reports.** The rule for combining devices is
  in one function ([spec 046](../../specs/046-management-reports/data-model.md#figures)).
- **A reading belongs to its own place if it has one**, otherwise to its device's. The place is
  where it is now. What moved during the period is named with the answer.
- **A counter at a place is not added to counters below that place.** It may be the main meter. Both
  figures are given, with the difference, and a person can say that they belong together.
- **What does not fit is said, not hidden**: other units, no readings, low coverage, no place.

## Consequences

- An answer about many devices takes seconds, and there is a limit on how many readings it covers.
  A question about more is refused with the size of each place below, so that a smaller one can be
  chosen. Totals kept ahead of time would need a decision of their own.
- A device that moved in the middle of a month counts in its new place for the whole month.
- With reading data off, the assistant still sees the names of places and readings, as it sees the
  names of devices today, and no figures.
- The hierarchy is still not an access boundary.
