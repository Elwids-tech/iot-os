# Research: Platform Features Managed in the Admin App

Written against `main` at `49827a68`. The list of settings, the files that read them and
the release tool were checked again at `aab40397`, after sign-in apps (spec 052) merged.

## R1. One row for each setting

**Decision**: A `public.platform_settings` table with one row for each setting that has
ever been saved. A null value means "follow the server", and keeps the row's revision.

**Rationale**: The spec saves, resets, dates and protects each setting on its own
(FR-001, FR-003, FR-005, FR-007). A row for each setting does that without a column of
authorship for each of ten values.

**Alternatives**: A single typed row, as `sign_up_settings` has: one revision and one
"saved by" for ten unrelated values, so two administrators changing different settings
would collide. Deleting a row on reset: the revision would restart, and a stale page
could overwrite.

## R2. Move the server values out of the way of the call sites

**Decision**: The ten fields leave the top of `settings.Settings` for a
`Settings.Server` group. Only one new package, `support/platformsettings`, reads that
group. Every other reader asks it for the effective value.

**Rationale**: Dozens of reads in `domain/`, `commands/` and `support/` use these values
through `settings.From(ctx)`. A read that is missed would silently ignore what an
administrator saved. Renaming the fields makes the compiler list every one.

**Alternatives**: Overlay saved values inside `settings.From`: no call site changes, but
every read of any setting, several hundred, would depend on a database query, including
reads inside failed transactions and before the database is ready. Leaving the fields
and adding accessors beside them: nothing stops the next change from reading the wrong one.

## R3. A short cache, and none for writing to buildings

**Decision**: Each process keeps the saved rows for at most 5 seconds, held with the
application's services, and drops them when it saves. Writing to buildings is read from
the database every time.

**Rationale**: FR-009 allows 10 seconds, and `/me` and agent calls read these on most
requests. SC-006 says no new command reaches a building after the switch is off, so a
cached "on" is not acceptable there. Holding the cache with the services gives each test
application its own, and the age is measured by a clock a test can move, because the
test application's clock stands still.

**When the read fails**: switches are off and preferences are the server's (spec, Edge
Cases). The last cached value is not used: a saved "off" must not turn back into the
server's "on".

For writing to buildings the failure is an error, not an "off": a command is refused
either way, but a deployment that took it for "off" would remove the write sign-in from a
running data source. It fails and is tried again instead.

**What is not kept**: a failed read, and rows read inside a transaction, which may be that
transaction's own change and be rolled back. The rows are read without holding the lock:
a request that waits for the lock while it holds a database connection could block the one
that needs a connection to finish the read. So a few requests may read at the same moment
when the 5 seconds end.

**Alternatives**: Publishing changes over a channel: the API has no such channel between
its processes, and 5 seconds of staleness is within the requirement. The framework's
cache: its store differs between processes in a release (`adapter-worker` needed
`CACHE_STORE: database`), so a stale entry would be harder to reason about.

## R4. Prerequisites

| Setting | Prerequisite | How it is checked |
| --- | --- | --- |
| `agents`, `partner_connections`, `sign_in_apps` | Signing keys | Both keys parse |
| `assistant` | A key for the chosen provider | The assistant's existing resolution, saved key or server key |
| `assistant_help` | The assistant is on | The effective value of `assistant` |
| `building_writes` | Device adapters installed | `IOT_ADAPTERS_ENABLED` |

The check runs when a value would become true, and again when the page is read, so a
prerequisite lost later shows as "on, but not working". A setting whose prerequisite is
missing behaves as it does today: the API answers as for an unconfigured feature.

## R5. Writing to buildings follows the organization switch's path

**Decision**: A change of `building_writes` redeploys, in the same transaction, the data
sources of every organization with a connection that has a write sign-in, through the
function the organization switch already uses (`redeployOrganizationWrites`).

**Rationale**: That path already handles a data source that is mid-deployment
(`FollowWriteSwitches`) and is covered by tests. Command refusal does not wait for it:
`writingRefusal` reads the switch at send time, so turning writing off takes effect at
once, and the redeployment only takes the sign-in away from the adapter.

**Overrides**: a release that is refused is not retried; it is listed as **Not released**
and raises `override_unreleased` ([devices](../../docs/features/devices.md)). Nothing new
is needed. The page shows how many rows of `public.overrides` have `released_at` null.

**Alternatives**: One queued job for all organizations: fewer statements in the request,
but a second path to test. Revisit if a deployment has many writing organizations.

## R6. The web apps ask the platform for its name and map

**Decision**: A public `GET /api/v1/platform` answers the platform's name, website and
map style. The portal and admin apps ask it once before their first render, wait at most
2 seconds, and lay the answer over the container's `runtime-config.js`. Without an answer
the container's values stand. A portal address keeps using the API's
`runtime-config.js`, which gets the effective values.

**Rationale**: Both apps take these from container variables written at start-up, so a
saved value would never reach them. The portal's nginx already sends an address's
`runtime-config.js` to the API, but the admin app's nginx has no API upstream, and Vite,
which serves both apps while someone works on them, has no such rule either.

**Alternatives**: Proxying `runtime-config.js` to the API on every host: needs an
upstream and a fallback in both images and nothing for local development. Fetching after
render: the old name flashes on the sign-in page.

**Not affected**: account emails and agent greetings use `APP_NAME`, a different value.

## R7. Signing keys are created at deploy

**Decision**: `manage.py deploy` adds missing Passport keys, as it already adds the
passkeys secret, and never replaces one.

**Rationale**: `manage.py init` has created them since spec 004; only older environments
lack them, and there the switch would be greyed out with a server command as the remedy.

The tool already does this on request (`manage.py passport-keys`, `add_passport_keys`), and
refuses to start agents or sign-in apps without the keys. `deploy` calls the same function.

## R8. Release checks report what is in effect

**Decision**: `probeSettings` reads effective values through the new package. The release
smoke check decides whether to request the agents' discovery address from the API's
answer, not from the environment file.

## R9. Delivery without stacked branches

**Decision**: Five pull requests, each from `main` after the one before has merged. The
first changes no behaviour: it adds the table and the package and moves every read.

**Rationale**: The move touches many files and is easiest to review alone, while nothing
can yet be saved.
