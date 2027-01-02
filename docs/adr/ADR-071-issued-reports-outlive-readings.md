# ADR-071: Issued Reports Are Kept Beyond the Retention of Readings

**Status:** Accepted; amended by [ADR-082](ADR-082-reports-may-send-themselves.md)
**Date:** 2026-12-24
**Amends:** constitution principle VII

## Context

Readings are deleted when an organization's retention ends, and principle VII says that copies
of data follow it. A management report is a document: a manager who opens last year's must find
what they were given, and [spec 046](../../specs/046-management-reports/spec.md) promises that an
issued edition never changes. Following retention would empty it.

On 2026-12-24 the owner decided that issued editions are kept until a person deletes them.

## Decision

- **An issued edition is a document, not a copy of readings.** It holds calculated figures, chart
  points summed over time (at most 400 for each reading and period), the alerts it lists, its texts
  and its PDF. It holds no raw readings.
- **It is kept until a person deletes it**, or its report, or the organization is deleted. The
  number of editions for a report is limited (260, or 800 for a daily report), and the person is
  told when it is reached.
- **It is fixed.** The database refuses a change of its content. The PDF is stored as a file with
  its SHA-256, not drawn again, so a later release cannot alter it.
- **Everything before issuing is working data.** Calculations that no draft uses are deleted after
  a day. A draft's figures can be read again only while the readings exist.
- **People are told.** The retention setting and the guide say that issued reports stay.

## Consequences

- An organization that shortens its retention keeps figures in issued reports. If it must remove
  them too, somebody who manages reports deletes those editions.
- The next period can compare with a figure whose readings are gone, if an earlier edition holds
  exactly that figure.
- Backups include the PDFs. The files are part of a release's private state already.
- Issued content must stay readable for years: its document has a version whose meaning never
  changes.
