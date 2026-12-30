# ADR-085: Product Analytics Goes to PostHog Through the API

**Status:** Proposed (spec 055)
**Date:** 2026-12-30
**Relates to:** [ADR-075](ADR-075-platform-settings-in-the-admin-app.md), [ADR-050](ADR-050-brands-and-portal-addresses.md),
[ADR-028](ADR-028-activity-log.md), [spec 055](../../specs/055-product-analytics/spec.md)

## Context

The [activity log](../features/activity-log.md) records what people finished. Nothing records
what they looked at, tried or gave up on, so improvements to the portal rest on guesses. The
owner chose PostHog to learn this, starting with dashboards and alerts.

PostHog is a third party. By default its browser library records clicks and page addresses,
keeps identifiers in the browser, and sends everything straight from the person's computer.
The portal shows customers' device names, places and readings, puts search text in its
addresses, runs on customers' own domains, and is installed on customers' own servers.

Constitution principle I says that the portal talks only to the API.

## Decision

- **The portal gives activity to the API, and the API sends it to PostHog.** The browser never
  contacts PostHog, and its library is not used.
- **Only a published list may be recorded.** The list is a contract
  (`contracts/analytics/v1/activities.json`). Its details are identifiers, counts, flags and
  words from fixed lists. No kind of detail can hold free text. The API drops anything else.
- **Three switches must all agree**: the deployment's, off unless turned on; the
  organization's; and the person's. The API decides for every batch. Super administrators, and
  anybody acting as somebody else, are never recorded.
- **People are told first.** Nothing is recorded for a person before a notice has been shown.
- **An organization that never chose is included, unless its account has set up its own brand.**
- **No environment variable can turn it on.** Unlike the settings of ADR-075, these start from
  fixed values, so a copied environment file cannot send a customer's activity.
- **People are known by their number, organizations by their identifier**, as they are.
  PostHog keeps a profile for each person, holding only that number, so they can be deleted.
- **Activity is sent once and may be lost.** It is not stored by the platform or queued.
- **EU hosting** is where a deployment starts.

## Consequences

- The privacy rules are enforced on the server and tested there, not promised by a page.
- PostHog sees the server's address, never the person's. Locations are not looked up.
- Every new activity needs a change to the contract, both apps and the documentation. That is
  slower than a library that records everything, and it is meant to be.
- Recordings of screens, surveys and PostHog's flags need its browser library, and so a new
  decision.
- A reload starts a new session in PostHog, because nothing is kept in the browser.
- Charts are lower than the truth by whatever was lost. Where they disagree with the
  platform's records, the platform is right.
- PostHog answers `200` to a well-formed key that belongs to no project, so the admin page
  cannot prove that a key works.
- PostHog becomes a processor of personal data. The operator needs its agreement and a
  published privacy notice, and removes a person there when asked.
