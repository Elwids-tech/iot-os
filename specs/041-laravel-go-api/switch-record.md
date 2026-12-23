# Switch record

What had to be true before the API became the Go application (FR-025), and the owner's
decision. **One condition was not met when it was decided: the seven-day comparison
([below](#seven-day-soak)).** The tooling that read this file went with the PHP
application ([ADR-065](../../docs/adr/ADR-065-php-retired.md)).

## Every operation correct

Evidence: [the report's run in T086](https://github.com/Elwids-tech/iot-os/pull/534)
Met: 2026-12-15

554 operations correct, none wrong, behind or not ported.

## Verification scripts and end-to-end suites on a Go build

Evidence: [T086](https://github.com/Elwids-tech/iot-os/pull/534)
Met: 2026-12-15

Every verification script, the device tests and both end-to-end suites, on a development
stack running the Go build.

## Cross-organization leak test

Evidence: [T086](https://github.com/Elwids-tech/iot-os/pull/534), and again on real data
in the rehearsal below
Met: 2026-12-15

None of 10,000 requests was answered, either time.

## Rehearsal of the switch and the way back

Evidence: [T087](tasks.md), summarised here; the full record is in the private operations
folder.
Met: 2026-12-15

On a copy of a deployment's database, kept apart from the internet and deleted
afterwards:

- **Secrets and sign-in (SC-008).** Every stored secret opened on PHP, on Go, and on PHP
  again after Go had rewritten it. A password, two-step sign-in, recovery codes, a
  passkey, an application's token, an agent's tokens, roles and the activity log carried
  over in both directions. Password hashes are all of the form both builds read; people's
  own passwords, passkeys and tokens were not used, only test ones.
- **No conversion (SC-009).** The way to Go took about a minute and a half and the way
  back 8 seconds, both with the API's start. Each asks people to sign in once.
- **Unfinished work (FR-027).** The claim was refused while a job was queued, and each
  build refused to start on a database the other owned.
- **The same answers.** 2,154 reads gave the same on both builds, and again after the
  way back, apart from the checks' own rows, values that move with time, the wording of
  404s at addresses that do not exist, and the bytes of PDFs.
- **The same background work.** The 17 periodic tasks, run by PHP on one clone and by Go
  on another, left every table the same.
- **Isolation.** None of 10,000 requests across two organizations was answered.

It found two faults, both fixed with a test before the results above: outside development
the Go build refused every host but `APP_URL`'s, so the runtime, health checks and portal
addresses got a 400; and a release's PHP role could not read the Go build's tables, so
the claim back failed.

Not covered: webhooks and push, which the copy could not send, and card payments, which
T086 checked with test keys.

## Seven-day soak

Evidence: none
Met: no

The trial below began on 2026-12-16, so it had run six days, and its comparison with the
seven days before (SC-007: errors, response times, delivered alerts and commands, stored
readings) had not been made when the owner decided. The deployment keeps its logs and
its measurements, so it can still be made.

## Decision

Decision: switch to the Go build, and remove the PHP application
Decided by: the owner
Date: 2026-12-22
ADR: [ADR-065](../../docs/adr/ADR-065-php-retired.md)

The owner asked for PHP to be removed from the repository without waiting for the soak's
comparison. What FR-028 asks is decided in the ADR: the Go application owns the schema,
the contract is written by hand and checked, and the PHP application's last commit is
`278feade`. The way back is an older release.

## Trial

Trial: run the Go build for the seven-day soak
Approved by: the owner
Date: 2026-12-16
Until: 2026-12-31

On one deployment, compared with its seven days on PHP before
([ADR-059](../../docs/adr/ADR-059-go-build-trial-on-a-deployment.md), SC-007).

Found on the first day: the Go build did not serve billing accounts' portal addresses,
so a custom domain showed "not available in this build" while the platform's own
address worked. Neither the rehearsal nor the checks at the start opened an address.
Part 18 of T082 ports it, and a release's smoke check asks the API by address from
#541 on.
