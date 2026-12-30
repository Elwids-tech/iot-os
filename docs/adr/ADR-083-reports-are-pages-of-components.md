# ADR-083: A Report Is Wide Pages, Each With One Message and One Component

**Status:** Proposed
**Date:** 2026-12-30
**Relates to:** [ADR-070](ADR-070-agents-save-report-drafts.md),
[ADR-072](ADR-072-report-charts-drawn-in-the-api.md)

## Context

[Spec 046](../../specs/046-management-reports/spec.md) first described a report as an A4 document
with sections, read by a manager, with slides as a second output made last. On 2026-12-30, before
any of it was built, the owner said what it is for: operations managers present it to higher
management. It has to combine and compare many devices, and the assistant should help make a
report that is specific to its purpose, from components.

A document and a presentation want different pages. Making both means two layouts for every
component, and the one that is shown in the meeting would be the one made second.

## Decision

- **One page shape: wide, 16 to 9.** The same pages are edited, shown full screen, saved as a PDF
  and later written as slides. A phone shows the same content, stacked.
- **A page has one message and one component.** Its heading is the conclusion, not the name of a
  chart. An explanation may stand beside the component.
- **A closed set of eight components**: key figures, comparison, trend, time at a limit or state,
  alerts, explanation, actions and decision, and behind the figures. Each answers one question. A
  specific report is a choice of components, devices and order. It is not a free layout.
- **Devices are combined first.** A report names its measures, such as energy over 24 meters, its
  groups, such as a production line, and its targets, once. Every component uses these. A group
  opens to its devices.
- **One way to describe a report** for the editor, the assistant and a person's own agent. All
  three choose from the same components, and the platform calculates and draws them.
- **The components come first, then the assistant**, because it needs them to choose from. The
  schedule and email follow. This replaces the order chosen on 2026-12-29.

## Consequences

- A new component is described, checked, calculated and drawn (portal, PDF, slide) in one pull
  request. The set grows by decision, not by settings.
- Text is short: there is no place for pages of prose. A person who needs them writes a document.
- The PDF is landscape and prints on A4 or Letter with margins.
- The three chart kinds of ADR-072 become five drawings: the rows of a comparison, and its shares as
  a doughnut or pie with the percentages printed. Its choice to draw in the API stays.
- PowerPoint later writes the pages one to one, instead of cutting a document into slides.
