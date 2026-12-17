# The scheduler, commands and workers (T083)

Everything the PHP application schedules or offers as a console command, and what the
Go build has in its place. The tests hold this to the code:
`apps/api-go/tests/feature/scheduler_test.go` reads the PHP schedule and command list
that `tooling/api-go/record/scheduler.php` records from the checkout's PHP application,
and fails when a PHP task or command has no Go counterpart and no stated reason. The
Go schedule is the table `commands.Tasks` in `apps/api-go/commands/schedule.go`.

## How the Go scheduler runs a task

- `schedule:work` starts a run at each minute; tasks run alongside each other, so PHP's
  `runInBackground` needs nothing more. It is sound as a service (research R15): a run
  that lasts its minute (`overrides:release`) does not hold up the next minute's, and
  on a stop it waits for the runs in progress.
- Each task runs in the scheduler's process, as a function: the work of the command of
  the same name, without starting a process every minute. Each command can still be run
  by hand under PHP's name (`/app/api agents:prune`).
- An overlap lock has PHP's lifetime, never Laravel's default 24 hours: a run killed
  while holding it (out of memory, a restart) holds later runs back only that long.
  `Test_scheduler_overlap_locks_skip_and_then_lapse` hangs a run and checks that the
  task is skipped while the lock lasts and runs again once it lapses.
- `Test_scheduler_each_task_runs_once_and_on_time` runs the schedule minute by minute
  over a day and checks each task ran once in each minute its PHP expression names, read
  by the test's own reading of the expression, and in no other.
- The Go build adds one task PHP has not: `build-guard` every 15 seconds, the claim check
  that PHP makes in its scheduler's process guard.

## Scheduled tasks

| PHP task | Cadence (UTC) | Flags | Go counterpart |
|---|---|---|---|
| closure `operations-heartbeat` | every minute | | `operations.Scheduler` |
| `assistant:recover` | every minute | withoutOverlapping(10) | `assistant.Recover` |
| `overrides:release --wait=55` | every minute | withoutOverlapping(2), runInBackground | `releaseOverridesScheduled` |
| `devices:prune-ledgers` | 03:15 | withoutOverlapping(120) | `devices.PruneLedgers` |
| `agents:prune` | 03:30 | withoutOverlapping(120) | `agents.Prune` |
| `adapters:prune` | 03:40 | withoutOverlapping(120) | `adapters.Prune` |
| `adapters:check-certificates` | 07:10 | withoutOverlapping(120) | `adapters.CheckCertificates` |
| `alerts:prune-notifications` | 03:45 | withoutOverlapping(120) | `devices.PruneAlertNotifications` |
| `integrations:prune-stream-sessions` | 03:50 | withoutOverlapping(120) | `integrations.PruneStreamSessions` |
| `billing:prune` | 03:30 | withoutOverlapping(120) | `billing.Prune` |
| `billing:end-trials` | hourly at :05 | withoutOverlapping(30) | `billing.EndTrials` |
| `billing:device-peaks` | 00:15 | withoutOverlapping(120) | `billing.RecordDevicePeaks` |
| `billing:retention-warnings` | 08:00 | withoutOverlapping(120) | `billing.RetentionWarnings` |
| `billing:draft-invoices` | 02:10 | withoutOverlapping(120) | `billing.DraftDue` |
| `billing:payment-reminders` | 09:00 | withoutOverlapping(120) | `billing.PaymentReminders` |
| `passport:purge` (laravel/passport) | 03:35 | withoutOverlapping(120) | `agents.Purge` |
| `auth:prune-kept-sign-ins` | 03:55 | withoutOverlapping(120) | `authentication.PruneKeptSignIns` |
| `sign-ups:prune` | 04:10 | withoutOverlapping(120) | `signup.Prune` |
| `branding:prune-assets` | 04:20 | withoutOverlapping(120) | `branding.PruneImages` |
| `branding:check-addresses` | every two minutes | withoutOverlapping(10) | `brands.CheckDue` |
| closure `operations-prune-http-buckets` | every five minutes | | `operations.PruneHTTPBuckets` |

No PHP task uses `onOneServer`; the stack runs one scheduler.

### Card charges

`billing:payment-reminders` charges a saved card again as PHP does, with card payments on
(both Stripe secrets set): it queues `billing.ChargeInvoice` (PHP's job of that name) on
the `default` queue, attempt 2 on the due date and 3 seven days after, and the worker
charges it with the attempt's idempotency key. PHP queues one job per invoice and attempt
(`ShouldBeUnique`); here a second one finds the attempt made, or waits while the first
runs. Attempt 1 is queued when an invoice is issued (`billing.IssueInvoice`), if its
account has a card and something is owed.

No scheduled task issues invoices or mails a PDF: `billing:draft-invoices` only drafts.

`adapters:check-certificates` mails an organization with a brand in effect in that
brand, from the brand's name, as PHP's MailBrand does (`branding.MailBrand`).

## Console commands

| PHP command | Kind | Go counterpart |
|---|---|---|
| `api:claim` | operator | `api:claim` |
| `automation:work` | worker | `automation:work` |
| `integrations:webhooks-work` | worker | `integrations:webhooks-work` |
| `overrides:release` | scheduled | `overrides:release` |
| `alerts:prune-notifications` | scheduled | `alerts:prune-notifications` |
| `devices:prune-ledgers` | scheduled | `devices:prune-ledgers` |
| `assistant:recover` | scheduled | `assistant:recover` |
| `agents:prune` | scheduled | `agents:prune` |
| `adapters:prune` | scheduled | `adapters:prune` |
| `integrations:prune-stream-sessions` | scheduled | `integrations:prune-stream-sessions` |
| `auth:prune-kept-sign-ins` | scheduled | `auth:prune-kept-sign-ins` |
| `sign-ups:prune` | scheduled | `sign-ups:prune` |
| `passport:purge` (laravel/passport) | scheduled | `passport:purge` |
| `adapters:check-certificates` | scheduled | `adapters:check-certificates` |
| `billing:device-peaks`, `billing:draft-invoices`, `billing:end-trials`, `billing:payment-reminders`, `billing:prune`, `billing:retention-warnings` | scheduled | the same names |
| `branding:check-addresses` | scheduled | `branding:check-addresses` |
| `branding:prune-assets` | scheduled | `branding:prune-assets` |
| `branding:serving-name` | release check | `branding:serving-name` |
| `adapters:timestamp-audit` | operator | `adapters:timestamp-audit` (its table in this build's style, PHP's columns) |
| `auth:reset-two-step` | operator | `auth:reset-two-step` (also ends the person's sessions on this build) |
| `deployment:administrator`, `deployment:staging`, `deployment:activate-staging`, `deployment:quarantine-restore` | deployment | the same names; `deployment:staging` expects the permissions already seeded (see below) |
| `devices:export-gateway`, `devices:recover-workflow-checkpoint`, `devices:reprovision-broker` | operator | the same names |
| `notifications:backfill` | operator | `notifications:backfill` |
| `devices:prepare-simulator`, `devices:prepare-water-meter-profile`, `devices:prepare-environment-sensor-profile` | local fixtures | the same names |
| `contract:export`, `contract:check`, `contract:coverage` | CI tooling | stays with PHP: reads the PHP routes, requests and test run |
| `agents:tools` | CI tooling | stays with PHP: exports the catalogue from the PHP tool classes; the Go build embeds the file |
| `help:validate` | CI tooling | stays with PHP: the Go build checks the library when it is built |
| `firmware:starter-fixtures` | CI tooling | stays with PHP: builds the golden outputs in CI |
| `entities:seed-scale` | local tooling | stays with PHP: times spec 009's SC-003 |
| `inspire` | Laravel's sample | stays with PHP |

The tooling that stays with PHP reads the PHP application itself, so it runs from
`apps/api` in CI and on a developer's machine whichever build serves the stack.

The deployment and fixture commands keep PHP's options, lines, exit codes and the
files they write, because `tooling/release` runs them and reads what they leave. One
difference: PHP's `deployment:staging` runs `db:seed --class=PermissionSeeder` itself,
and this build has no permission catalogue. The release seeds the permissions with
PHP's `migrate` image at every deploy, on either build, so the Go command checks they are
there and refuses otherwise. `deployment:quarantine-restore` runs in that same
`migrate` service, which is PHP's image on both builds, so PHP's command deletes this
build's queue too: `api_go.jobs`, when a Go build has made it. The Go command does the
same.

## Workers

Every long-running process the stack starts has its Go counterpart in
`deploy/compose/compose.api-go.yml` (and `compose.adapters.api-go.yml`):

| PHP service command | Go service command |
|---|---|
| `queue:work database --queue=default` | `queue:work --queue=default` |
| `queue:work alerts --queue=alerts` | `queue:work --queue=alerts` |
| `queue:work assistant --queue=assistant` | `queue:work --queue=assistant` |
| `queue:work --queue=device-adapters` | `queue:work --queue=device-adapters` |
| `automation:work` | `automation:work` |
| `integrations:webhooks-work` | `integrations:webhooks-work` |
| `schedule:work` | `schedule:work` |
| `migrate --force` (`api-migrate`) | PHP's image, for both builds (T010) |
