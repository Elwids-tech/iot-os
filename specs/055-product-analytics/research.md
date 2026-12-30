# Research: Product Analytics

What was checked and decided before the plan, on `main` at `569e641e`. PostHog's behaviour is
from its documentation, read 2026-12-30.

## R1. The page gives activity to the API; the API sends it to PostHog

**Decision**: the portal posts activity to the platform's API. The API checks it and sends it
to PostHog. `posthog-js` is not used.

**Why**:

- **The rules can be enforced.** The switches, the notice and the list of what may be recorded
  are checked where nobody's browser can skip them (FR-004, FR-011 to FR-013, FR-017). In the
  browser they would be promises.
- **Nothing about the person leaks on the way.** PostHog sees the server's address, never the
  person's, and no page address, referrer or browser details (FR-012, FR-016).
- **Constitution, principle I**: the portal talks only to the API.
- **Portal addresses**: people on a customer's own address never contact a third party.
- **Fewer losses.** Blockers know PostHog's own addresses and not ours.
- **The page stays light.** No library to download and nothing kept in the browser (FR-015).

**Costs**: we write a small sender and a session identifier. Recordings of screens would need
PostHog's own library, and so a new decision; they are out of scope.

**Rejected**: *`posthog-js` straight to PostHog*, for the reasons above. *`posthog-js` through
a proxy of ours*: solves blockers and addresses, but not enforcement, and ships the library.

## R2. The framework's HTTP client, not PostHog's Go library

**Decision**: one request with `go.laravel.com/httpclient`, which push notifications and
webhooks already use, to PostHog's current capture endpoint
([contract](contracts/posthog.md)).

**Why**: we need one request. `posthog-go` (v2.25.0) adds a queue, feature flags and a
background process per key, and would have to be rebuilt whenever a super administrator changes
the key. Every module added to the API is a reviewed dependency.

PostHog's older `/batch/` endpoint still works, but its retirement is announced without a date.
The newer `POST /i/v1/analytics/events` documents its limits, results and duplicates.

**Watch**: a well-formed key that belongs to no project is answered `200` and stores nothing.
So the admin page cannot prove that a key works. It checks the key's form and links to
PostHog's live view.

## R3. Sent in the background, once, and lost if that fails

**Decision**: the handler answers `202` and sends with `r.Background`: 3 s to connect, 5 s in
all, no retry, at most 8 at a time in each process. Beyond that the batch is dropped.

**Why**: activity may be lost (spec, edge cases). The framework waits for background work when
it shuts down, so a deployment loses little. The queue was rejected: it would write a row to
the database for each batch, and an outage at PostHog would fill the `default` queue that
billing and moves use.

A failure is logged at most once a minute in each process, with the number lost and never the
content.

## R4. The list is a contract

**Decision**: `contracts/analytics/v1/activities.json` lists every activity, its module and its
details ([contract](contracts/activities.md)). The API embeds a copy and enforces it. The
portal's typed list and the table in the feature's documentation are checked against it by
tests.

**Why**: principle IV, and FR-011 and FR-025 in one place. The agents' tool lists work this way
(`contracts/agents/`).

An activity or detail that is not on the list is dropped and counted in the answer, and the
rest is kept: a page left open across a release must not lose everything. The portal's tests
fail on any drop.

## R5. Where the choices are kept

| Choice | Kept in | Why |
| --- | --- | --- |
| Deployment | `public.platform_settings`, three new keys | Spec 049's page, record and 10 second rule |
| Organization | `organizations.product_analytics`, true, false or null | Null is "never chose" (FR-005) |
| Person | `users.product_analytics_opted_out_at`, `users.product_analytics_notice_seen_at` | Follows them across devices |
| Own brand | `billing_accounts.branded_at` | See below |

**No server values.** The other platform settings start from an environment variable. These
start from fixed values: off, no key, EU. Copying an environment file to a customer's server
must not start sending their activity to us (FR-001).

**Own brand.** `brands` rows outlive the allowance, but an address row is deleted after its
hold. Asking "is there a row now?" would let recording start by itself when one goes. So
`branded_at` is set the first time a brand is saved or an address claimed, is filled in once
for accounts that have either, and is never cleared.

## R6. Who is who in PostHog

**Decision**: `user:<number>` identifies the person, and PostHog keeps a profile holding only
that.

**Why a profile**: without one, PostHog cannot delete a person's activity directly (FR-024),
and cohorts and lifecycle charts do not work. The first million of these "identified" events a
month is free, like the rest.

**Location**: PostHog would otherwise place everybody where the server is. The event says not
to look locations up. That option is documented for PostHog's libraries and not for plain
requests, so it is checked on a real project (T016). "Discard client IP data" is set in the
project either way.

## R7. Visits and sessions

**Decision**: the page makes a session identifier (UUIDv7) in memory, and a new one after 30
minutes without activity or 24 hours. It is sent as PostHog's `session_id`. A reload starts a
new session (FR-015 costs this).

Times come from the server: the page says how many milliseconds ago each activity happened, up
to an hour, because the clocks of people's computers are often wrong.

## R8. The page's sender stays out of the way

`ApiClient.request` tells the portal it is offline when a request fails, and opens "Restore
your session" on a 401. An activity request must do neither (FR-023). It gets a method of its
own that uses `fetch` with the same cookie and anti-forgery token, ignores every failure, and
never sends again.

Activity is sent every 15 seconds while there is any, at 20 waiting, and when the page is
hidden (`fetch` with `keepalive`, since a beacon cannot carry the anti-forgery header).

## R9. How a person arrived

- **Email and push**: `?via=email` and `?via=push` on the alert's link. The push contract
  allows it: its pattern checks only how the address starts. The page reads it before it asks
  for anything, removes it with a replacing navigation, and ignores other values.
- **Inside the portal** (bell, list, dashboard, home, a place, a link on a panel): the router's
  navigation state. The address does not change, so a copied link carries nothing.

## R10. The notice

A slim, dismissible notice under the top bar, in an included organization, not on wall
screens. It counts as shown after 5 seconds in a visible page, and stays until dismissed or the
page is reloaded. Waiting for "Got it" was rejected: people who ignore notices would never be
recorded, which would bend every answer. If legal review asks for consent, that one rule
changes: shown becomes agreed.

## R11. Privacy notice

No privacy notice exists in this repository, and the marketing site lives in its own. The
notice needs an address to link to, so the switch takes one more value: the notice's address,
without which analytics cannot be turned on.
