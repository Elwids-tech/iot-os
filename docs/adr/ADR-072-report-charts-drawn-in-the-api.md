# ADR-072: The API Draws a Report's PDF and Charts Itself

**Status:** Proposed
**Date:** 2026-12-24
**Relates to:** [ADR-006](ADR-006-deployment-profiles.md)

## Context

A report's PDF needs charts (spec 046). The portal draws charts with ECharts, which runs in a
browser. The API already makes invoices as PDFs with a Go library, without charts. A report must
also be made on a schedule, with no browser open, on a single server with 8 GB of memory, and
offline.

[The spec compares four ways](../../specs/046-management-reports/spec.md#charts-in-the-pdf-four-ways):
drawing in the API, a headless browser, ECharts on the server, and the person's own browser.

## Decision

- **The API draws the PDF, charts included**, in `support/pdf` with the library it has. Three kinds:
  a line with a limit, bars for two periods, and states over time.
- **Both drawings read one document.** The API works out the axis, the gaps and every text. The
  portal's page and the PDF only draw them.
- **One set of fixtures** in `contracts/reports/v1` holds both to the same values.
- **The author sees the PDF's own pages** before issuing.

## Consequences

- No new service or dependency, and nothing more to patch. A one-page trial took about 10 ms and
  made a 48 KB file with sharp charts.
- A new chart kind has to be drawn twice.
- The PDF prints only the scripts its font has: Latin, Greek and Cyrillic. Issuing is refused for
  others, with the words named.
- **When to choose a headless browser instead:** customers need other scripts, or reports need many
  more chart kinds. Reports and editions do not depend on this, so only the drawing would change.
