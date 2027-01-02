# Gotchas

Things that have cost time before. Add to this list when something surprises you.

## Data and API contracts

- **A migration cannot create an extension in a release.** The release's application
  role (`iot_api`) has no `CREATE` on the database, so `CREATE EXTENSION` in a
  migration passes locally and in CI (superuser) and fails on a deployed host. Spec
  009's `pg_trgm` stopped the first deploy of its release this way. Add the
  extension to `deploy/release/init-db.sql` and to the superuser step in
  `manage.py deploy`, which runs before the migrations. A schema is the same (spec
  041's `api_go`), and `CREATE SCHEMA IF NOT EXISTS` still fails without the right
  when the schema exists: check `pg_namespace` first in the migration.
- **A development stack hides what a release forbids.** Four faults showed only with a
  deployment's settings. The framework answers 400 to any host but `APP_URL`'s once
  `APP_ENV` is not local, while the runtime calls the API by its service name. A one-off
  command that runs as the database's owner meets tables another role owns: the owner is
  a superuser in development and is not in a release. `TRUSTED_PROXIES` is set only in a
  release; until the API read it, every caller had the proxy's address (one sign-in
  limit for everybody, and `http` links). And an external database's `pg_hba.conf` names
  each role, so it refused `iot_api_go`, while a database on the same host accepts any.
  Compare the settings of `deploy/release/compose.yml` with what is read, and try such
  changes with `APP_ENV=staging` and the roles of `deploy/release`.
- **An insert waits for the rows its foreign keys name.** It takes a key-share lock on
  each, which a `select ... for update` on the organization blocks, as a device move and
  adapter tenant creation hold one. Before a lock that every organization shares, take the
  row lock (`for key share`) first, or one held organization stops them all.
- **A rename breaks the deployment's own release checks.** `ship.py` counts key
  tables before and after, and a deployment's `checks.json` names tables and
  columns. When a migration renames one (spec 009: `sites` → `legacy_sites`,
  `integration_applications.site_uuids` → `entity_uuids`), list the old table
  under `may_change` for that release and fix the deployment's `checks.json`.
- **A person's token does not open the portal API.** People reach `/api/v1` by session;
  a person's OAuth tokens are for agents on `/mcp` only (spec 004), and the portal API
  answers them `401`. Scripts sign in by session instead, as
  `tooling/lib/portal-session.mjs` does.
- **Users have no UUID.** The `users` table has no `uuid` column. Every API
  endpoint identifies users by integer id (`acknowledged_by`, `recipient_ids`,
  `created_by`, alert `assignee`, admin and organization member routes), so new
  user references in API contracts use `user_id`. See
  [ADR-013](../adr/ADR-013-integer-user-ids.md).
- **Stored timestamps keep whole seconds.** `created_at`, `updated_at` and their like are
  written as `Y-m-d H:i:s`, so two writes in the same second tie. Comparing a "last read"
  time with a "last activity" time misses activity in the second someone read; support
  tickets count activity with sequence numbers instead
  ([support](../features/support.md#history)).
- **A malformed uuid compared with a uuid column is a 500.** PostgreSQL rejects a
  non-uuid string (`22P02`) instead of finding nothing. Check `api.IsUUID` before
  querying with a value from a session, cookie or payload.
- **Every organization needs a billing account when it is made.** An organization belongs
  to exactly one billing account (spec 023): `billing_account_id` is required, and an
  open row in `billing_account_assignments` records since when. Code or a test that
  inserts into `organizations` writes both.
- **A billing account's organization limit is an allowance, not a column.** Since
  ADR-035 it is the `organizations` allowance: an override, else the account's plan, else
  the default (1). Read it with `billing.AllowanceOf(ctx, account, "organizations")`,
  where nil is unlimited. A test that needs a limit to survive any plan writes an
  override.
- **Putting an account on a plan that sets retention can need a retention
  confirmation.** Without a plan, organizations use the platform default (400 days
  unless set), so a plan with `retention_days` 90 shortens them: the API answers 409
  `retention` until `confirm_retention: true`, and writes 30-day floors. Tests that
  assign such a plan in setup must confirm it. Organization creation with `plan_uuid`
  confirms by itself, since a new account has no history.
- **Two history reads of different ranges don't share bucket edges.** The runtime's
  aggregate history picks its bucket width from the range and `max_points`, after
  clipping to the retention it is given, so a moved device's read and its
  predecessor's (spec 031) would bucket differently. Pass one `bucket_seconds` to both
  (`bucketSeconds` in
  `apps/api-go/domain/devices/readings.go`).
- **A device holds its place in the device limit from acceptance, not from runtime
  confirmation.** `lifecycle` turns `active` only on `device.applied.v1`, but
  `limit_place_at` is set when the activation is accepted and cleared when a
  deactivation is accepted, so the device limit and `lifecycle = 'active'` can
  disagree for a few seconds. Count places, never `lifecycle`, for the limit
  ([billing](../features/billing.md#device-limit)).
- **The runtime's usage reporter covers every organization.** `Store.ReportUsage`
  reads all of `device_runtime.usage_data_points`, and the storage integration tests
  share one database, so a test's report also carries buckets other tests left behind.
  `usage_integration_test.go` keeps only its own organization's buckets when it reads
  the events, and `historyStore`'s cleanup deletes the organization's buckets.
- **A usage reporter test that steps the clock starts mid-hour.** `ReportUsage`
  closes an hour one minute after it ends, so a test that calls it at `time.Now()`
  plus a few minutes passes most of the hour and fails when CI happens to start it
  just before :57. Start such a test at `time.Now().UTC().Truncate(time.Hour)` plus
  30 minutes; the reporter's heartbeat compares only the times it was given.
- **Ingestion latency is a few milliseconds; measure it from commit times.** A probe
  that polls every 100 ms adds a 0–100 ms wait to every figure, which hides any
  difference of a few milliseconds at every percentile. Read
  `pg_xact_commit_timestamp(xmin)` of a message's observation rows after the run
  instead (`tooling/measure-history-latency.py`, with `track_commit_timestamp` on).
  The outbox row is no use for this: the relay updates it, so its `xmin` is the relay's.
  The storage consumer takes one message at a time, so anything added to the storing
  transaction delays every message behind it as well.
- **The API cleans JSON request bodies.** `input.JSON` and `input.All` trim every text and
  turn a blank one into null, at any depth, so a posted `unit: ""` arrives as `null` and
  `"Alarm "` as `"Alarm"`. Clients rely on it. Trimming takes every Unicode space and
  invisible character, not just ASCII: a title of `"\u{2003}ab"` is `"ab"` and fails
  `min:3`. When a payload must round-trip byte for byte (the automation assistant stores
  the editor's draft and the portal compares it with its own), decode the body with
  `php.Decode` instead.
- **A route outside the public contract is listed by hand.**
  `contracts/openapi/unlisted-routes.json` names every one (`api/internal/*`, the health
  routes, OAuth, MCP) with its guards. Adding, renaming or re-grouping such a route
  changes that file too: the conformance check fails on a route in neither file.
- **`contracts/openapi/openapi.json` is edited by hand, in one fixed order.** Change it
  with the code, then run `node tooling/contracts/check-openapi.mjs --write`
  ([API surface](../reference/api.md#contract)). Data files can need a change to it too:
  the target ids in `firmware/starters/targets.json` are the firmware-kit and starter
  request enums, and `./taskw lint` does not catch a missing one.
- **TimescaleDB's compression job deadlocks with statements that touch every
  chunk.** The policy job starts within seconds of `add_compression_policy` and ends
  each chunk by raising its lock to `ACCESS EXCLUSIVE`. A statement on the whole
  hypertable (a `DELETE` by organization with no time range) already holds a weaker
  lock on every chunk, so one of the two fails with `deadlock detected (SQLSTATE
  40P01)`; the job retries, the statement does not. Go packages that use
  `DEVICE_TEST_DATABASE_URL` call `storagetest.StopBackgroundJobs()` from `TestMain`
  so no job runs beside a test; add the same `TestMain` to a new package that opens
  the test database. Product code deletes observations one day-chunk at a time
  (`deleteObservationWindow`); keep it that way.
- **Extended Python validators stop at a `$ref` into another file.** jsonschema
  picks the validator class from a referenced document's `$schema`, so a
  `validators.extend` subclass (the contract checker's tolerant and secret modes)
  silently becomes plain `Draft202012Validator` inside every other contract. The
  checker validates copies of the schemas without `$schema`; do the same in any new
  Python tooling that extends a validator.
- **The runtime re-encodes device definitions.** `devices.Definition` and
  `devices.Mapping` use `omitempty`, so a definition the runtime sends on (the
  internal telemetry message) drops a null `ingress_conversion`, and Go reads an
  absent `conversion_mode` as `profile`. Write a contract for what each producer
  actually sends: configuration v2 makes both mapping fields optional for this
  reason, and the GPS fixture's configurations omit both.
- **`last_seen_at` means a packet arrived from the device.** The portal's freshness,
  the agents' `last_reading` check and `find_devices` all read it. A presence change
  that comes from the runtime's broker connection (restart, deploy, broker outage)
  must not set it: the runtime omits `last_seen_at` from that `device.presence.v1`,
  and the API keeps the stored value. Until 2026-10 it sent the current
  time, so every device on a connection looked freshly seen after each deploy.
- **A rejected Sparkplug packet is one edge node's problem.** `sparkplug.Engine.Accept`
  drops only that edge node's session (sequence gap, bad alias, metric or datatype)
  or one device's (data before its DBIRTH), so the runtime's `rejectedPresence`
  reports unknown for those sources alone, once per device rather than once per
  packet while the edge waits for its rebirth. `connection.presence.v1` makes every
  gateway and candidate on the connection unknown in the API; send it only when the
  broker connection is lost. Until 2026-10 every rejected packet sent it, so one edge
  needing a rebirth (after a runtime restart, say) blanked every device beside it.
- **Any NBIRTH wipes the edge node's device registries.** `sparkplug.Engine.Accept`
  starts a new session for every NBIRTH that is not an exact duplicate, so every DBIRTH
  must follow it again. The embedded SDK re-queues every device on each NBIRTH.
- **One `seq` counter per edge node.** NDATA, DBIRTH, DDATA and DDEATH share it, and a
  gap takes the node offline until it rebirths. Send everything for one node through a
  single serialised path (the SDK's lock).
- **DDATA before its DBIRTH makes the runtime ask the whole node to rebirth.** That is
  why the SDK's `iotos_commit` returns `IOTOS_PENDING_BIRTH` instead of sending.
- **The broker grants only literal filters.** A gateway may subscribe to
  `spBv1.0/<group>/NCMD/<edge>`, `…/DCMD/<edge>/+` and `spBv1.0/STATE/<host>`; a
  per-device DCMD subscription is refused (`BrokerProvisioner`).
- **Commands arrive by name and are confirmed by a later reading.** The runtime sends
  NCMD/DCMD with the metric name, no alias, and counts a command done only when a live
  reading of the mapped state shows the new value within 30 s. Firmware must publish
  the new state after applying a command.

- **PostgreSQL `jsonb` reorders object keys.** It stores keys shortest first, so
  `{"critical":…,"warning":…,"info":…,"recovery":…}` comes back as `info, warning,
  critical, recovery`. Code that returns a JSON column as an API object with a fixed
  order (push levels) rebuilds it in that order; `json` columns keep the text as
  written.
- **"Remember me" is one row per browser, not a token on the user.** A single
  `users.remember_token` cannot keep two browsers signed in on their own or end one
  alone: signing out on a laptop would end the phone's too. **Keep me signed in** uses
  `kept_sign_ins` and the `iot_kept` cookie instead
  ([access](../features/access.md#keep-me-signed-in)).
- **A query without `order by` lists rows in whatever order PostgreSQL finds them.** An
  update writes a new row version, so after a rename the renamed row can move to the end
  of the list. Give any list a person sees an explicit order, with the id last, or tests
  pass only until the first update.
- **Provider options go to the provider verbatim.** They are merged into the request body
  of whichever provider runs, so OpenAI's `store`, `reasoning` or `parallel_tool_calls`
  make an Anthropic request fail. Key each provider's own options by its name, as
  `workflowOptions` in `domain/assistant/workflowagent.go` does (spec 010).
- **Audit events go through `audit.Record`** (spec 024, ADR-028), into `activity_log`;
  `device_audit_events` is gone. Query `event`, `subject_uuid`, `causer_id` and
  `properties` (not `action`, `resource_uuid`, `actor_id`, `details`). Pass the actor
  explicitly: a runtime callback or a job has nobody signed in. `causer_id` has no
  foreign key, so deleting a user keeps their events.
- **A deployment's `status` is never `applied`.** `automation_deployments.status` is
  `pending`, `succeeded` or `failed`; `applied` belongs to the workflow's and the
  device's `deployment_status`. Many test fixtures still seed deployments with
  `'status' => 'applied'`, which a real one never has, so a query that filters on it
  passes its tests and finds nothing on a real database (the integration location
  bindings did until this was fixed). Seed `succeeded` in new tests.
- **A new automation step draws no alert limit until the API learns it.** The alert
  limits a dashboard draws are read from the stored graph by `alertLimitsOf`
  (`apps/api-go/domain/devices/alertlimits.go`), a second reading of what the runtime's
  evaluator does. It gives up on any step type it does not list, so a new step is safe
  but silent. To make limits pass through it, add the case to
  `contracts/rules/v2/alert-limits.fixture.json` first: the API's `TestAlertLimitsFixture`
  must return the case's limits and, where the case has a `probe`, the runtime's test
  runs the evaluator at and beside each limit. The unit table there is a copy of the
  runtime's `convert`; the `converted` cases fail if they drift.
- **An automation's alert is recorded by `automation-worker`, not `api`.** The runtime
  posts the intent to the API, but the worker projects it
  (`domain/devices/automationworker.go`). Rebuild that worker to see a change to how alerts are
  recorded.
- **An execution snapshot names its devices in one of two shapes.** A geofence rule's
  `automation_deployments.definition` has one `binding`; an automation built in the
  editor (`automation-workflow.v2`) has a `bindings` list, whose first entry can be a
  device it only commands. A query on `definition->binding->device_uuid` alone finds no
  automation, which hid every automation alert from integration applications. Read the
  devices with `devices.ReadDevices`, or an alert's from `automation_alert_devices`.
- **PostgreSQL stores no NUL character, and a device can send one.** `jsonb` answers
  `22P05` and `text` `22021`. The storage consumer handles one message at a time, so
  one such string, retried as a passing failure, stopped telemetry for every
  organization. Strings are filtered where Sparkplug is decoded, and class 22 errors
  are dead-lettered (`storage.IsInvalidData`). Filter any new device-supplied string
  there too.

## Scheduled tasks

- **A killed scheduled task keeps its overlap lock.** A run the kernel kills (out of
  memory) or a restart cuts short never releases it, so the task skips every run until
  the lock lapses. With locks of 24 hours, a scheduler short of memory once ran nearly
  every daily task at most once a day, and `branding:check-addresses`, due every two
  minutes, too: a custom domain whose record was in place stayed waiting (12-04). Give
  every task in `apps/api-go/commands/schedule.go` an `Overlap` inside its own interval,
  and see [the scheduler](../ops/release.md#the-scheduler) for its memory.

## Billing

- **An allowance override has no id.** Its key is `billing_account_id, kind`: write one
  with `insert ... on conflict (billing_account_id, kind)`, and never update with
  `billing_account_id` alone, which changes every kind of the account.
- **Issued invoices and credit notes never change,** except an invoice's
  `payment_status`. A correction is a credit note; what is still owed is derived from
  the invoice, its payments and its credit notes, never stored.
- **Money is integers in minor units.** Never store or compute amounts as floats; use
  `moneyDivide` in `apps/api-go/domain/billing` (rounds half up). Prices change only
  from the first day of a month, so tests set them while time is in the month before.
- **Draft from the locked account row.** The account a caller has read can hold an
  old tax rate; the drafter re-reads the row under its lock before computing tax.
- **Stripe test keys live only in ignored files.** Put them in the main checkout's
  `.env` or a `.local/` env file the stack loads, never in the repository. Do not use
  the key the Stripe CLI keeps in its own config: it belongs to whatever account the
  CLI signed in to. `stripe listen` prints a fresh `whsec_…` each session, so update
  `STRIPE_WEBHOOK_SECRET` and rebuild when it changes ([card payments](../ops/billing-payments.md)).
- **A job dispatched inside a transaction can be lost without an error.** `queue.Dispatch`
  pushes after the commit, and `db.Transaction` only reports a push that fails then: it
  returns nil. A stop between the two loses the job with no report at all, and a push
  after `db.Transaction` has the same gap. Where the change records that the job is owed
  (a `billing_notices` row, a pending delivery, a queued run), queue it inside the
  transaction with `apps/api-go/support/outbox`, which also takes a delay and a named
  connection. `tests/feature/direct_dispatches_test.go` lists the dispatches that don't,
  and why.

- **In the control state, a pending device without `desired` is an order to stop it.** The
  runtime reads null and a missing field alike. So the API looks definitions up by the
  identifiers in the device rows it already read, never by asking again which devices are
  pending: one that settles between the two queries would go out as pending with nothing to
  run. A pending device whose definition cannot be found is an error
  (`stateDevices` in `domain/devices/runtimestate.go`).
- **The runtime reads at most 32 MiB of an answer from the API.** The whole control state
  passed that at about 4,500 devices, and the cut JSON was logged as `unexpected EOF`. It now
  comes in pages ([ADR-086](../adr/ADR-086-control-state-in-pages.md)), and an answer over the
  limit is logged as `the control plane's answer to GET ... is larger than 32 MiB`. Seen for
  `/state`, that means an API from before the pages behind a newer runtime: finish the
  release. Do not raise the limit, as the release's memory limits are reached soon after it.

## NATS JetStream

- **Updating a stream NATS recovered rewrites its creation time.** After a restart, a
  stream's file store remembers the server's start time, and any update (a larger
  byte limit, a compression change, an operator's `nats stream edit`) writes that
  into the stream's metadata. The next restart then reports it as the stream's
  `created`. Seen on NATS 2.14.5. Never use `created` to recognise a stream: the
  workflow checkpoint and the reference committed consumer bind to the
  `iot.stream_id` metadata the runtime sets, which survives updates and restarts.
  They used to bind to `created`, which paused workflow evaluation after a limit
  raise and a NATS restart.
- **A compression change applies only after NATS restarts.** The stream reports S2 at
  once, but blocks keep being written uncompressed until the server reopens the
  stream, and blocks written before stay as they are until they expire. This is
  why the runtime compresses new streams only.
- **Byte limits count uncompressed bytes.** `IOT_NATS_*_MAX_BYTES` and
  `IOT_NATS_STORE_MAX_BYTES` cap message bytes, not disk, so compression saves disk
  without letting a stream hold more messages.
- **A full events stream stops commands reporting back.** `IOT_DEVICE_EVENTS` keeps
  events for 7 days even after the control plane acknowledged them, and refuses new
  ones at its byte limit (`discard: new`). A local stack running the simulated tower
  (presence events from hundreds of devices) filled 4 GiB in a few days. The relay
  then logs `runtime event publication failed ... maximum bytes exceeded` every second,
  `device_runtime.outbox` grows by millions of rows, and a command reaches the device
  (`device_runtime.commands` says `observed`) while the API keeps it `pending` until
  it expires as `uncertain`. When the inbox consumer has nothing pending, purge what it
  has acknowledged (a `$JS.API.STREAM.PURGE.IOT_DEVICE_EVENTS` request with
  `{"seq": <ack floor + 1>}`); the relay then sends the backlog oldest first, about a
  thousand events a second.
- Rerunning the runtime's `internal/app` tests against the same test broker within two
  minutes fails `TestInboxDeliversEventsInOrderAndRetriesABatchInPlace` with "poison was
  not dead-lettered". The test recreates its stream, so its dead letter gets the same
  message ID as the last run's, and `IOT_DEAD_LETTERS` drops it as a duplicate for two
  minutes. Wait, or restart the test broker.

## Local stack

- **What a request and a job share goes through one cache.** Every container of the API
  has to name the same store (`CACHE_STORE=database`) and the same key prefix
  (`configure` in `apps/api-go/bootstrap/app.go`). The framework's defaults are a store in
  the process's memory and a prefix that follows `APP_NAME`. Each has once left a batch
  of activations "queued" for ever: the worker kept its results where the API did not
  read them (12-15, and 12-18 in a release whose adapter worker named no store). A test
  that runs a job and reads its answer in one process never sees it. The batch's cache
  now pins the database store (`activationCache`), and `test_release.py` checks that
  every API worker names the API's store.
- **The building simulator keeps its sign-in and certificates in a bind mount.**
  `compose.bms-simulator.yml` mounts `../../.local/devices`, relative to the compose
  files the stack was started with. Started from a worktree, its state lives in that
  worktree and goes when the worktree is removed: the server then has a new certificate
  and password. Start it with the main checkout's compose files (or an override that
  mounts the main `.local/devices`), then accept the new certificate and set the
  connection's password from `.local/devices/bms-simulator.json`.
- **A database the PHP application left has to be claimed.** The row in `api_build` names
  the owner of the database. While it says `php`, the API and its workers exit with
  `this database is claimed by php; run api:claim to change it`. `./taskw stack:up` and
  `devices:up` do it
  ([local setup](local-setup.md#a-database-the-php-application-left)); a plain
  `docker compose up` does not. `/app/api api:claim --status` prints the row.
- **The queue is `api_go.jobs`, and an old checkpoint may have a second one.** PHP's jobs
  were in `public.jobs`. Anything that empties or reads "the queue" of a restored
  database has to name both, as `deployment:quarantine-restore` does: with one left out,
  a restored copy sends that queue's invoice charges and mail.
- **Go cancels a request when its sender leaves.** A page reloaded while a save was
  running stopped the save between its steps (12-15). `api.FinishWrites` takes the
  sender's cancellation off every request that is not a read, so a handler may do several
  steps in a row. Work a read starts and must finish needs `context.WithoutCancel` itself.
- **An operation is open only while its contract's hash matches.**
  `apps/api-go/conformance/ported.json` records each operation's hash; the pre-build step
  computes it again from `contracts/openapi/openapi.json` (and the contract files it
  refers to). Change an operation's contract without its entry and the next build answers
  it `501` (`not_available_in_this_build`), with no error anywhere: `node
  tooling/api-conformance.mjs --report` shows it as `behind`. `GET /up` and
  `GET /health/build` are on the list too, so changing their guards in
  `unlisted-routes.json` closes the health check. Print the new hash with
  `node tooling/api-conformance.mjs --hash "GET /up"`.
- **The API's cross-origin answers are its own middleware.** The framework's `HandleCORS`
  with no settings answers `/api` with `Access-Control-Allow-Origin: *`, and a browser
  refuses that for a request with cookies: the portal showed "Try again" although every
  test passed, because no test sent an `Origin` and looked at the answer.
  `apps/api-go/support/api/cors.go` applies `CORS_ALLOWED_ORIGINS`, and every replayed
  answer is compared for those headers.
- **A Go test client is not a browser on another origin.** The framework's test
  client sends `Sec-Fetch-Site: same-origin`, which passes the CSRF check without a
  token. `tests.NewBrowser` sends `same-site`, as the portal's browser does; use it
  for anything a page calls.
- **`tests.New` twice in one API test hangs** until the run's time limit, ten minutes by
  default: a test holds its package's test database until it ends. A test that needs a
  fresh start for each case opens one in each `t.Run`.
- **The API's tests stop with "run tooling/api-go/prepare-test-db"** after a new
  migration, permission or runtime schema, or a file under `tests/template/changes`: the
  template database carries a fingerprint of the files it was built from. It takes
  seconds. TimescaleDB keeps a worker connected to every database with the extension, and
  a database with a connection cannot be copied, so the template has its workers stopped
  and takes no connections; to look inside, connect to a test package's copy
  (`api_go_test_<hash>`).
- **A Go struct field named with a plural acronym does not scan its column.** The
  `db` package snake-cases field names, so `RoleIDs` looks for a column other than
  `role_ids` and stays empty without an error. Name the field plainly (`OfferedRoles`)
  and alias the column to match (`role_ids::text as offered_roles`).
- **A role the API's tests make must have the id of the recorded answer.** The
  application's database role may not move a sequence; a test that needs `roles_id_seq` at
  the recorded value sets it through `tests.AdminURL`, outside its transaction.
- **The API tests' clock stands still.** The recorded answers
  (`apps/api-go/tests/template/frozen.sql.gz`) hold times counted from
  when they were given: a retention date, the minutes left on a code. So the application
  under test is told it is that moment (`tests.RecordedAt`), until the test travels.
  Code that asks `time.Now()` for a date it stores or compares sees another day than the
  rows around it, and fails a while after it is written: use `date.Now(ctx)`, and keep
  `time.Now()` for measuring how long something took. In a test, use `client.Now()`;
  `now()` in the SQL that `exec` and `value` run is the test clock's too.
- **A route that another route's constraint refuses is still that route's.**
  `tickets/summary` sits beside `tickets/{ticket}`: the UUID constraint refused
  `summary` and the API answered 404 before trying the literal route. A path is
  refused as malformed only when no route takes it.

- **A handler that lifts the request limits is too late for the portal.** The framework
  allows 1000 fields in a JSON body. On a request from the portal the session stack's CSRF
  check reads `_token` from the body before the handler runs, so a workflow draft over
  1000 fields got 413 although its handler lifted the limit; replays with a token never
  showed it. A route that takes large documents carries `LargeJSON: true` in
  `apps/api-go/routes/api.go`, which lifts the field limit first.
- **The API tests' memory session store cannot end other sessions.** The framework's
  `DestroyOtherSessions` works only with a store that indexes sessions by person (the
  database store, as the stack runs). A test of "ends the person's other sign-ins"
  runs with `SESSION_DRIVER=database` (`tests.NewWithEnv`), or it passes on nothing.
- **Where a refusal is made decides its headers.** An answer carries only what the
  middleware outside the point of refusal add. An unknown organization and a second step
  owed are refused before the no-store rule, and keep `no-cache, private` for a signed-in
  person: wrap such an answer in `api.Early`. A path that fails a route constraint is no
  route at all, so it starts no session and sets no cookie: `routes.WellFormed` answers it
  before the API's middleware. The replayed answers compare both.
- **The API has no mailer that only keeps mail in memory.** The framework takes `smtp`,
  `log`, `ses`, `resend` or `failover` and refuses to start on anything else. The
  disposable Devices harness sends mail to its own SMTP server
  (`tooling/lib/delivery-sinks.mjs`) and reads what lands in the run's `mail` folder.
- **Removing a push browser signs that session out.** `DELETE
  /v1/notifications/push/devices/{device}` ends the sign-in it was turned on in (spec
  033, a lost phone), so a script that registered one from its own session removes it
  last.
- **A list and a page of the same thing can differ, and clients see it.** The device
  list's `candidate.adapter.source_name` is always null, while the device's own page names
  OPC UA equipment. Such differences are part of the recorded answers: change one on
  purpose, not while tidying.
- **A Go test's settings come from `options.Env`, not `options.Config`.** The
  framework builds the application's services from `Env`; `tests.build` sets both
  from the same variables. Before pull request 3b only `Config` was set, so the
  services read the developer's environment, and only matching defaults hid it.
- **Another service's JSON is passed on through a round trip that changes it.** `{}`
  comes out as `[]`, `{"0":…,"1":…}` as a list, and large integers as floats. Clients and
  stored data have it that way, so use `support/php`'s `Decode` and `Encode` for such
  answers, or they differ.
- **`dashboards.defaults` is `json`, the other dashboard columns `jsonb`.** A `json`
  column gives back the text as written, keys twice and all, and `php.Decode` keeps the last
  value at the first place; `jsonb` has already sorted and merged it. Read both as
  text and decode them with it.
- **An answer that holds "now" cannot match a recording.** List the field in the
  example's `moments` and the replay checks it holds a time instead.
- **`docker run --env-file` cannot carry a value over several lines** (the Passport
  keys). Pass `-e NAME` and give docker the value in its own environment.
- **A container that reaches for the database as it starts needs the network first.**
  `docker run` then `docker network connect` is too late for the API, which exits
  when it cannot resolve `timescaledb`: `docker create`, connect, then `docker start`.
- **Go's HTTP client sends a GET again when a kept-alive connection drops with no
  answer.** A fake service that closes the connection to stand for "unreachable" is
  asked twice; `tests/runtime.go` refuses every try.
- **`jobs`, `sessions`, `cache`, `failed_jobs` and `migrations` can exist twice.** The
  API's are in `api_go`. Those in `public` are what the PHP application left, except
  `public.migrations`, which records the platform's migrations. The API's search path is
  `api_go, public`, so an unqualified name is its own table; name the schema when you mean
  the other. The search path is set twice on purpose: on the connection (`Database.Init`)
  and on the role (`tooling/api-go/role.sql`), because the framework's test connection
  ignores `Database.Init` and would otherwise try to create the housekeeping tables in
  `public`.
- **Stored secrets are serialized the way PHP did.** The framework's `crypt.Encrypt`
  writes JSON before it encrypts; the two-step secrets and recovery codes already stored
  hold a PHP-serialized value. Sealed one way they do not open the other. Use
  `php.Serialize` with `crypt.EncryptString`, as `domain/authentication/secrets.go` does.
- **The framework limits a JSON body like a form.** It counts every JSON member and list
  item against a limit of 1000 and takes a body of 2 MiB. `api.PostSize`, a global
  middleware, raises the body limit to 26 MiB and refuses a larger one with 413 before
  authentication, on every route; the field limit is lifted on routes marked `LargeJSON`
  (above). A release's nginx refuses a body over 20 MiB first.
- **The framework's validation does not speak the API's language.** It binds `"true"` into
  a `bool`, says "must be a list." for "must be an array.", stops at a field's type (one
  message where clients get two) and has no `required_without_all`, `required_if` or
  `prohibits`. Validate with `support/rules`, whose rule strings and messages are the ones
  on the wire.
- **A guard for a person runs before the throttle, and then the throttle counts the
  person.** A partner route refuses a missing person's token with no rate-limit headers,
  and once the token has named the person the limit counts that person, not the address.
  The integration API's application check runs after the throttle, so its reads count by
  address.
- **`apps/api-go` is outside `go.work`.** Run its `go` commands with `GOWORK=off`, and
  run `node tooling/api-go/prebuild.mjs` first, again after a change to the contract:
  `internal/buildinfo/buildinfo.json` is ignored by git and nothing compiles without it.
  `./taskw lint` and `./taskw test` do not cover this module; CI's `API (Go)` job does.
- **`up -d --build --no-deps api` does not migrate `public`.** The API's role cannot, so
  after a new migration the API exits and says to run `api-migrate`. Name the one-shot
  services with it: `up -d --build --no-deps api-migrate api-role api <workers>`.
- **Containers build from source with no bind mounts.** A source edit does
  nothing to the served app until you rebuild the affected service
  ([local setup](local-setup.md#rebuild-one-service)).
- **A git worktree can be served the same way.** Run compose from the worktree
  with the main checkout's env files:
  `docker compose --env-file <main>/.env --env-file <main>/.local/devices/devices.env -f deploy/compose/compose.dev.yml -f deploy/compose/compose.app.yml -f deploy/compose/compose.devices.yml up -d --build --no-deps api default-worker alerts-worker webhooks-worker assistant-worker automation-worker portal admin`.
- **A shell-exported key beats the env file.** Compose interpolation prefers the
  shell's variables over `--env-file`, so an `OPENAI_API_KEY` exported in your
  profile silently replaces the one in `.env` on rebuild. Compare env hashes first and
  run compose with `env -u OPENAI_API_KEY` when they differ.
- **Passkeys belong to the front ends' domain, not the API's.** The relying party ID comes
  from `PASSKEYS_RP_ID` (the release's `DOMAIN`), else from `FRONTEND_URL`'s host: browsers
  refuse the API's own host on `app.<domain>`. WebAuthn also refuses IP addresses, so open
  the dev stack and the passkey specs on `localhost`, never `127.0.0.1`.
- **Chrome's virtual authenticator answers passkey autofill on its own.** The
  sign-in pages ask for conditional-mediation suggestions as they open; a CDP virtual
  authenticator with `automaticPresenceSimulation` picks one at once, so the page signs
  in before a test can click **Sign in with a passkey**. Specs that test the button
  stub `PublicKeyCredential.isConditionalMediationAvailable` to false first.
- **A runtime built from an older branch silently drops newer runtime work.** A
  feature branch cut before a runtime change merged still builds and runs, but without
  it: after one rebuild the runtime stored readings and counted none, the usage pages
  showed data points "last reported" hours ago, and nothing was logged. Rebuild
  `runtime` only from a branch that contains main, and check a feature you rely on
  after the rebuild (for usage, a `usage.data_points.v1` row in `device_runtime.outbox`
  within a minute).
- **Check which files the running stack was started with before rebuilding.**
  The stack may have been started from another worktree, or with extra overlays
  (monitoring, adapters) and env files that no longer exist. Read the labels:
  `docker inspect <container> --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}'`
  (and `com.docker.compose.project.environment_file`). Rebuilding the API family
  without the adapter env file breaks API to adapter-manager authentication
  (`IOT_ADAPTER_MANAGER_TOKEN` and `IOT_ADAPTER_HOST_STATE_DIR` are required).
  `compose.adapters.yml` does not define `portal` or `admin`, so a
  frontend-only rebuild does not need it.
- **Your shell's environment beats the env files.** Compose fills `${VAR}` from the
  shell before `--env-file`, so an `OPENAI_API_KEY` exported by your shell profile
  replaces the stack's key on rebuild without any warning. Compare each value's
  hash in `docker compose ... config --format json` with the running container's
  env first, and run compose under `env -u OPENAI_API_KEY` (or whichever variable
  differs).
- **A new API-image worker needs each overlay's settings too.** `compose.app.yml`
  gives every worker the shared API environment, but `DEVICE_RUNTIME_URL` and
  `DEVICE_RUNTIME_TOKEN` come from `compose.devices.yml`, which lists the services
  that get them. The `default-worker` (bulk onboarding, spec 026) failed every item
  with "The device runtime is not configured." until it was added there. The
  release compose gives all workers the same environment, so only dev needs this.
- **Infrastructure config is bind-mounted from where compose ran.** NATS and Mosquitto
  mount `deploy/compose/*.conf` from that checkout. If it was a worktree that is
  later removed, Docker mounts an empty directory instead, and the service fails on
  its next restart: NATS exits 127 and the runtime loops on `lookup nats`. Start
  `nats` and `mqtt` from the main checkout.
- **A new or reset broker volume has no device credentials.** Mosquitto keeps them
  in `mosquitto-data`; until they are reapplied every login fails and the runtime
  logs `MQTT connection pending`. `./taskw devices:up` runs
  `/app/api devices:reprovision-broker`; run it in the `api` container after
  recreating the volume by hand.
- **A pinned image that leaves its registry breaks a fresh `up` for every service.**
  Compose pulls the stack's images in parallel and one failed pull aborts the
  rest, so nothing starts. On 2026-11-05 Docker Hub refused
  `minio/minio:RELEASE.2025-09-07T16-13-09Z` ("repository does not exist"), and
  a reset Docker could not start the dev stack although nothing used MinIO. Local
  image caches hide this until a Docker reset or a new machine. MinIO was removed
  from the dev stack; for another image, `docker compose ... pull
  --ignore-pull-failures` names the missing one, and `up -d` with the other
  services listed starts the rest. Pin an image that is still published.
- **The dev stack does not serve the API the way a release does.** Releases put nginx
  ([`nginx.release.conf`](../../deploy/docker/api/nginx.release.conf)) in front of it. Its
  dotfile rule once returned 403 for `/.well-known/oauth-*`, so agents could not discover
  sign-in on the pilot, although every dev check passed. The rule now lets `/.well-known/`
  through; a path the API serves from another dot directory needs the same, and
  `manage.py smoke` checks agent discovery when agents are on.
- **One event per request could not keep up with a 500-device gateway.** Until
  [ADR-031](../adr/ADR-031-batched-runtime-events.md) the runtime handed births, presence
  and device outcomes to the API one at a time (`devices-control-inbox`,
  `MaxAckPending(1)`): 22 to 43 per second on the dev API of that time, while
  500 simulated devices reporting every 10 s send 50 to 75. The backlog grew to 14,850
  events and activations reached the API minutes late. Events now go in ordered batches.
  Check the backlog with `curl -s "http://nats:8222/jsz?consumers=true"` from inside
  `api`; a script polling hundreds of single devices still slows the dev API.
- **nats.go will not subscribe to a durable consumer whose window differs.** Subscribing
  with `nats.MaxAckPending(n)` to an existing durable created with another value fails
  ("configuration requests max ack pending to be …, but consumer's value is …"), so a
  runtime that changes a consumer's window must update the consumer first
  (`widenInbox` in [`inbox.go`](../../services/runtime/internal/app/inbox.go)), and an
  older runtime cannot start against the widened consumer until it is narrowed again
  ([ADR-031](../adr/ADR-031-batched-runtime-events.md#consequences)).
- **`docker run --env-file` reads each line literally.** Unlike Compose env
  files, it strips no quotes and cannot hold a multi-line value. After the
  Passport keys (PEM) entered the pilot environment, the checkpoint restore drill
  failed with "variable '-----END PRIVATE KEY-----' contains whitespaces". Pass a
  private environment with `-e NAME` from the client's environment instead
  (`docker_run_environment` in [`manage.py`](../../tooling/release/manage.py)).
- **systemd starts timers that fall in the same minute together.** Timers default
  to `AccuracySec=1min`, so the pilot's metrics, notification reconcile and daily
  backup timers fired in the same second and raced for `operation.lock`. When the
  lock failed at once instead of waiting, a third of metrics runs and several
  scheduled backups failed with "[Errno 11] Resource temporarily unavailable".
  `BackupOverdue` stayed quiet because deploy checkpoints kept the backup metric
  fresh. Anything that takes the lock from a timer passes `Deployment.lock` a wait.
- **A fresh worktree has no `.env`, `node_modules` or `buildinfo.json`.** Git ignores all
  three. Run `./tooling/bootstrap`, `pnpm install --frozen-lockfile` and
  `node tooling/api-go/prebuild.mjs` there first.
- **`docker rm -f` keeps a container's anonymous volumes.** An image that declares
  a `VOLUME` (PostgreSQL, TimescaleDB) gets a new anonymous volume per container,
  and only `docker rm -v` removes it. The pilot restore drill left 2-3 GB per run
  until it passed `-v`. Before removing dangling volumes on a server, check that
  each one is a drill leftover (`PG_VERSION` in a volume no container uses).
- **A database dump names roles it does not create.** `pg_dump` writes owners and
  grants but no roles, and `pg_restore --exit-on-error` stops at the first one its
  target lacks. The first checkpoint that named `iot_api_go`
  failed its restore drill at `GRANT USAGE ON SCHEMA public TO iot_api_go`,
  and `manage.py restore` would have stopped at the same place on a new host, whose
  database has only the two roles of `init-db.sql`. Every restore now creates the roles of `DATABASE_ROLES` first
  (`restore_roles_sql` in [`manage.py`](../../tooling/release/manage.py)); a release
  that adds a database role adds it there, and a test compares the two.
- **A deploy recreates services in parallel unless `depends_on` orders them.**
  `Deployment.deploy` recreates every application in one
  `up -d --force-recreate --no-deps`. Compose still orders the services named in
  that command by `depends_on`, but the runtime had none, so it started while
  `api-web` was being replaced. Its first control-plane call failed with
  `lookup api-web on 127.0.0.11:53: server misbehaving` and Docker restarted it
  twice on every pilot deploy. The runtime now waits up to two minutes for the
  control plane (`awaitControlPlane`), and the release `runtime` starts after
  `api-web`. A service that calls another one at startup needs both.
- **Two restarts can trip `ContainerFailure` despite its `> 2`.**
  `iot_container_restarts_total` is Docker's `RestartCount` for the service's
  current container, so a recreate resets it. From zero, two restarts read as
  exactly 2 in `increase(...[15m])`; after a reset from a non-zero count,
  Prometheus extrapolates them to 2.03 and the alert fires. So the restarts one
  deploy left behind made the next deploy's two restarts alert.
- **A release that adds a Caddy import crash-loops the old Caddy once.** `ship.py`
  installs the new source before the pre-upgrade checkpoint, and the checkpoint
  restarts the stopped containers it found running. The old Caddy container then
  reads the new `Caddyfile` through its bind mount but lacks the new file's mount,
  so `import /etc/caddy/webhooks.Caddyfile` fails ("File to import not found") and
  Docker restarts it until the deploy recreates it. On 2026-10-28 that was 7
  restarts in about three minutes, inside the deploy's own Caddy downtime, and
  `ContainerFailure caddy` fired for 15 minutes after a clean ship. Expect it the
  first time a release adds a mounted file; later releases already have the mount.
- **`a && b && c &` over ssh waits for `c`.** The trailing `&` backgrounds the
  whole `&&` list, so a subshell holds the ssh channel's stdout until `c` ends, even
  when `c` redirects its own output. `pilot_ship.py` started the route keeper that
  way; the keeper waits for the ship's `EXIT=` line and the ship waited for that ssh
  call, so the ship step hung for 55 minutes on 2026-12-22. Background only the
  launch: `a && b && { setsid nohup c > log 2>&1 < /dev/null & }`
  (`pilot_ship.background`).
- **Services in a release overlay must also be started by `manage.py`.** `deploy`
  recreates an explicit list of services, not everything in the overlays, so
  `webhook-receiver` shipped in `compose.adapters.yml` but never ran. Adapter
  services now come from `ADAPTER_SERVICES`, and a test compares it with the
  overlay's services that have their own image.
- **Python's `tarfile` data filter leaves directory modes to the umask.**
  `extractall(..., filter="data")` ignores the modes an archive records for
  directories. The release tooling runs under umask 077, so from the 2026-10-10
  deploy on, every directory of the pilot's installed source was 0700 and owned by
  root (files kept 0644). Single-file mounts such as Loki's config and
  `mosquitto.conf` still worked, because only the mounted file's own mode counts.
  Grafana (uid 472) mounts its provisioning *directory*. It logged `can't read
  dashboard provisioning files ... permission denied` on every start and ran on
  what its database already held. [`ship.py`](../../tooling/release/ship.py) now
  sets 0755 and 0644 after unpacking. A directory mounted into a container that does
  not run as root must be readable by others (`find <dir> -type d ! -perm -0005`
  lists the ones that are not). A `source-before-…` tree kept from before the fix
  still has 0700 directories. Grafana also logs an error for a missing `alerting/`
  or `plugins/` provisioning directory, which fires `ServiceErrorLogs` too, so each
  holds an `apiVersion: 1` file.
- **A deliberate paho `disconnect()` ends the `loop_start()` thread.** A simulator
  that powers its box off with `disconnect()` and later calls `reconnect()` opens a
  socket nobody reads: no CONNACK, no `on_connect`, no birth. Call `loop_stop()`,
  then `connect_async()` and `loop_start()` again, outside any lock the callbacks
  take ([`fire_watch_box.py`](../../tooling/simulators/fire_watch_box.py)).

## Device adapters

- **An adapter source's stored birth is not its latest report.** The adapter announces
  a source again only when its metric set changes, so the Discovery candidate's
  `metrics` keep the values of that announcement, while each decoded sample updates
  the adapter candidate's `preview`. Values from before a device's installation also
  carry no installation stamp, so the runtime never stores them unless the activation
  kept them (`keeps_last_readings`, `lastReport` in
  `domain/devices/runtimestate.go`).

- **Every deployed adapter is also a `SparkplugGateway`.** Its publisher's broker login
  and edge node live in a gateway record, so anything that lists or acts on gateways
  meets adapters too: pass `kind=gateway` to `GET gateways` for the gateways people
  run, and read `gateway.adapter` before offering firmware, settings or a setup through
  one ([a device adapter's gateway](../features/devices.md#a-device-adapters-gateway)).
  The pilot's first integrator saw its two adapters listed as gateways beside its one
  real gateway.

- **Ubuntu 26.04 confines the apt `mosquitto` with AppArmor.** Its profile lets
  `/usr/sbin/mosquitto` read only `/etc/mosquitto` and `/var/lib/mosquitto`, so a
  broker started with a config in a temp directory exits at once. The release's live
  adapter protocol test failed this way when `ubuntu-latest` moved from 24.04 to
  26.04. The release runs a copy of the binary from `$RUNNER_TEMP`, which the profile
  does not cover. Docker containers don't enforce the host's profiles, so the failure
  does not reproduce there.

- **Polled readings can be stale before the automation sees them.** A DAG binding's
  `fresh_seconds` counts from the reading's observed time
  ([`evaluator.go`](../../services/runtime/internal/dag/evaluator.go)), and a polling
  adapter publishes the vendor's observed time, which is up to one poll interval (plus
  the vendor's delay) before the reading arrives. With the old fixed 120 s and a
  five-minute poll, most readings were accepted and immediately `unknown: stale`, so a
  compare → alert chain never fired and the trace only said the source was stale. The
  editor now sizes freshness to at least two poll intervals (`poll_interval_seconds` on
  `GET workflows/dag/resources`) and warns below that. The automation assistant's
  device tools add `suggested_fresh_seconds`, which also counts the device's learned
  reporting interval and how late its newest reading arrived, so a device that
  batches its own uploads is covered too; the editor does not read those two yet.
- **Time decoder budgets in CPU time, from the start of the tenant's code.** QuickJS
  calls its interrupt handler about every 10,000 operations, counted across all the
  evals in a runtime. The first eval in a fresh runtime is checked as it starts, but
  after the worker's setup eval a trivial decoder runs without a single check, so a
  test that needs the handler must loop (20,000 iterations is enough). The 100 ms
  budget used to be wall time started before the context and script were built, so a
  busy CI runner spent it before a trivial decoder ran (`error: 'interrupted'`), and a
  1 MiB input always did.
  [`decoder-worker.cjs`](../../services/adapters/lib/decoder-worker.cjs) now measures
  `process.threadCpuUsage()` from just before the decoder's script.
- **QuickJS checks its interrupt handler only between bytecode operations.** A
  single built-in call runs to completion: `/^(a+)+$/` on 28 `a`s and a `b` was
  still running after 7.8 s of CPU, and short loops over `indexOf`, `sort` or
  `JSON.stringify` of large values ran for 0.3–4.7 s. The worker deadline in
  [`decoder.cjs`](../../services/adapters/lib/decoder.cjs) catches these. It reads
  the worker's CPU time with `worker.cpuUsage()` (Node 22.19+), which works while
  the worker is stuck in QuickJS. A 500 ms wall-clock deadline here still failed
  1 in 40 runs under load.
- **No decoder limit may count wall time.** At `--cpus=0.25` with four busy loops,
  workers took up to 4.2 s of wall time to post `ready` for at most 190 ms of their
  own CPU, so a 5 s startup limit failed about 1 run in 20. With twelve loops, a
  30 s wall-clock limit stopped the backtracking-regex test before its 500 ms CPU
  deadline in 6 of 8 runs, and a 1 MiB input took up to 67 s to decode for 0.5 s of
  setup CPU. `decode()` now stops a worker only when its CPU time stops advancing
  for 30 s, or when setup passes 5 s of CPU.
- **Reading a worker's CPU time costs the worker CPU.** The worker thread answers
  `worker.cpuUsage()` itself, so a worker blocked in `Atomics.wait` still gains
  0.03 ms per read, and up to 0.5 ms on a busy host. A stall check that counts any
  advance as progress never fires; `decode()` needs 1 ms between reads. Reads
  reject with `ERR_WORKER_NOT_RUNNING` until the worker's environment exists (over
  2 s with twelve busy loops) and after it exits, but they resolve while a
  `--require` preload blocks, before the worker is `online`.
- **Mocked time outruns a real worker.** Ticking `t.mock.timers` past a real
  worker's CPU checks fits 30 s into milliseconds, in which the worker cannot use
  1 ms of CPU, so a working worker looks stalled. The decoder tests either mock
  `Worker.prototype.cpuUsage` and let only microtasks run between ticks (the real
  worker's messages wait until the test yields to the event loop), or move the clock
  only after the worker reports on a `BroadcastChannel` that it has blocked. Mocked
  timers' `refresh()` does not re-arm a timeout in Node 22, so re-arm with
  `clearTimeout` and `setTimeout`.
- **Reproduce host-load flakes in a CPU-limited container.** macOS shares CPU too
  evenly to stall a worker for 100 ms. `docker run --cpus=1` with four
  `node -e 'for(;;){}'` loops next to `node --test` reproduced that CI failure in 5 of
  40 runs. At `--cpus=0.25`, the old wall-clock worker deadline failed every run.
  More busy loops inside the container add load; Docker builds or busy containers
  beside it barely do, because each container keeps its CPU quota. Never use a
  `docker build --no-cache` loop as load: each build leaves new layers, and 275
  builds filled the Mac's disk until the Docker Desktop VM failed with
  `input/output error`.

- **Re-provisioning a Mosquitto Dynamic Security client disconnects it.** The
  `disableClient` / `modifyClient` / `enableClient` sequence the manager uses kicks a
  connected client. The webhook receiver's identity was re-provisioned on every
  secret change, so the first delivery after each one was answered `503`.
  The manager now provisions it only when the broker or password changes, and the
  receiver waits up to 3 s for a reconnect before refusing (spec 020).
- **MQTT 5 ends a session at disconnect unless it has an expiry.** With
  `protocolVersion: 5`, `clean: false` alone keeps nothing; the webhook source sets
  `sessionExpiryInterval` (7 days) so the tenant broker queues deliveries while the
  runtime restarts. mqtt.js reports PUBACK reason 16 (no matching subscribers) as a
  success; the receiver reads it from `packetreceive`.
- **mqtt.js acknowledges after `handleMessage`.** Overriding
  `client.handleMessage(packet, callback)` delays the PUBACK and the next packet until
  the callback, which is how adapter sources apply backpressure instead of dropping.
  Never call the callback of a client you have ended: a queued PUBACK can acknowledge
  the wrong message on the next connection.
- **mqtt.js resends before it emits `connect`.** QoS 1 messages without a PUBACK stay in
  its store, `clean: true` or not, and go out first on the next connection, ahead of
  anything a `connect` handler publishes. For Sparkplug that is data before its birth,
  which the runtime refuses. The adapter publisher takes them back on `reconnect`
  (`removeOutgoingMessage`) and sends them again after its births.
- **Activating an adapter device sees a birth from the old flow.** The runtime hands
  on the source's live birth when the device's configuration activates, or asks the
  edge node to rebirth when it has none. Either birth comes from the flow still
  running, so its metrics carry no provenance: the binding arrives with the next
  deployment. The runtime now skips adapter readings with no provenance instead of
  storing them as invalid. Deduplication keys are recorded only for stored (bound)
  readings, so a cursor reset after activation backfills previews.
- **Models wrap one settings object in a list.** The profile assistant sent
  `validation_logic: [{engine, rule, diagnostic_code, message}]`; the review form
  showed every field, but the profile validator read the list as an object with none
  of them and refused to save. `unwrapSettings` (`domain/profiles/proposals.go`) now unwraps a one-item list
  of a parameter's settings and refuses longer ones with a message the model can act on.
- **Assistant tools get verbose search queries.** Models pass sentences such as "GPS
  asset tracker location stream profile with fields lat lon" to search actions;
  match any word and rank by matches. Give each tool's
  description the exact argument shapes, and keep results small: the per-reply
  budget (`IOT_ASSISTANT_RUN_BUDGET_USD`, 0.25 by default) is spent on context.
- **In a release, reach the API at `http://api-web`, never `api:8000`.** A
  release's requests all go through `api-web` (nginx, port 80), which logs, limits and
  proxies them; the dev stack has none. The release adapter overlay had copied the dev URLs,
  so the webhook receiver's delivery reports and the tenant runtimes' deploy
  acknowledgements were refused, while deliveries still got `202`: no samples, and
  no adapter could finish deploying on the pilot. `test_release.py` now checks every
  release service URL that points at the API.
- **A null Node-RED credential crashes the tenant runtime.** `setFlows` reads each
  credential's `.length`, so a `null` throws an uncaught `TypeError` in
  `credentials.js` and the deployment is never confirmed. The release adapter worker
  still pointed `DEVICE_MQTT_CA_FILE` at a mounted `/certs/ca.crt` after the broker
  moved to a public certificate; Docker had created that host path as an empty
  directory, so the deploy job sent `ca_certificate: null`. The worker now uses the
  system bundle like the API.
- **Every adapter redeploy used to take all its sources offline.** The publisher kept
  its sources' births only in memory and sends NDEATH on close, so after a redeploy
  each source stayed offline until it reported again. Activating a device redeploys
  the adapter, so activating a second device before the others reported failed with
  "Source is offline or needs a fresh birth certificate" (minutes to an hour for
  cellular trackers). The same gap made a polling cursor reset rewind each active
  device's latest values: the first old record re-read after the redeploy went out
  as a fresh DBIRTH, and the runtime takes birth values as current. The publisher
  now keeps births in `births-<adapter>.json`. The first deploy after the runtime
  image changes can still time out while the old container's webhook source stops;
  deploying again succeeds.
- **One partial birth used to block a device's automations.** After a redeploy the
  publisher announced a source from its first record alone, and a polled record
  without one reading went out as a DBIRTH with 8 of the device's 9 mapped metrics.
  The full DBIRTH followed 16 ms later. The runtime set `review_required` on the
  first, and only a new device activation cleared it. Commands were refused, and an
  automation's activation failed with `binding_changed`, although its binding was
  exact. Three things changed. The runtime clears review on the next birth that
  matches the applied configuration
  ([ADR-025](../adr/ADR-025-review-follows-current-birth.md)). Automations report
  `device_review_required`. The publisher writes `births-<adapter>.json` before it
  announces a changed metric set, because the 30 s write interval let a crash
  restore a smaller set.
- **A refused device activation broke every automation bound to the device.** A
  device had one generation. Each activation request advanced it, refused or not, and
  bindings, telemetry and the API's checks all compared against it. On the pilot, a
  polled tracker's apply was refused as offline. The device moved from generation 1
  to 2 with the same configuration, and its automation failed `binding_changed` until
  it was saved again. Bindings now use the applied generation
  ([ADR-027](../adr/ADR-027-adapter-fed-activation-and-applied-generation.md)), and
  an adapter-fed source activates against its stored birth when it has no live one.
- **A release never updates tenant adapter runtimes.** `manage.py deploy` pulls
  Compose service images only. `ADAPTER_RUNTIME_IMAGE` is the image
  `adapter-manager` starts tenant runtimes from, so the release neither pulls it nor
  recreates them: it stops the tenant containers and starts the same ones again. Each
  tenant keeps its old runtime until its adapter is deployed again, by saving it or
  activating one of its devices. That deploy fails until the new image is on the
  host, because the manager compares image IDs with `docker image inspect`. On the
  pilot, a runtime without `births-<adapter>.json` outlived the release that added
  the file. After a platform deploy restarted it, it announced only its node, and
  polled trackers looked offline until their next reading. After a release that
  changes the runtime image, run `docker pull` with the release's
  `ADAPTER_RUNTIME_IMAGE` on the host, then redeploy each running adapter. The
  publisher announces every known source when it reconnects.
- **A backfill could leave a new source in Discovery as `src-<hash>`.** The Reporter
  drops reports while four are in flight, and the preview report is what tells
  the API the vendor's serial for a Sparkplug source. A tracker with one record in a
  large backfill lost its only preview. A source's first preview is now queued and
  retried like run reports; later previews may still be dropped.

## Offline alerts

- **"Heard" is not "accepted".** Offline detection
  ([alerts](../features/alerts.md#detection)) counts every packet the runtime receives
  for a source, before validation. A rejected packet (a sequence gap, data before a
  birth, a birth needing review) still proves the device is alive, and counting only
  accepted packets would open an offline alert for a device that is merely waiting for
  its rebirth. So the tracker hears a packet on receipt, before the session engine
  judges it, and never from a path that only replays known state (an activation
  handing on the source's live birth). Deaths are the opposite: only a death the
  engine accepts for the current session counts, so a stale will from an earlier
  session never marks a device offline.
- **An adapter's deaths and births are the platform's, not the device's.** The managed
  publisher sends NDEATH whenever the adapter is redeployed (activating a device does
  that), restarted, replaced by a deploy or paused, and announces its stored births
  again after its NBIRTH. Reading those as the devices' own would take every vendor
  device offline at each redeploy, and make one that went quiet hours ago look heard.
  It was worse before: an adapter-fed tracker was silent for 6 days but stayed online,
  because its presence came only from births and the publisher kept announcing its
  stored one; it went offline only when an adapter restart left it out of
  `births-<adapter>.json`. On an `adapters-<organization uuid>` edge the tracker
  therefore counts only a DDATA with a non-historical reading as heard, treats NDEATH as
  an interruption (devices unknown, down time left out of silence at the next NBIRTH),
  and never makes the edge a gateway. Such a tracker now goes offline from its own
  silence, whatever the adapter does.
- **Intervals use observed time; silence uses receipt time.** A polling adapter
  delivers a device's readings together once per run, so their receipt gaps are near
  zero and say nothing about how often it reports. The automatic *Offline after* is
  therefore built from gaps between observed times (the median of up to 64, none older
  than 7 days; a constant clock offset cancels out in a gap), plus the poll interval.
  Silence itself, and every alert time, is measured from receipt, so a device's wrong
  clock can neither open nor hide an episode. Do not mix the two: comparing
  `observed_at` with `now()` to judge silence alerts every polled device between runs,
  and measuring the interval by receipt makes a 2-minute reporter behind a 5-minute
  poll look like it reports every 5 minutes with bursts of zero.
- **Observed time has bursts too.** A device that sends two or three messages a second
  apart and then nothing for two hours has more one-second gaps than two-hour ones, so
  a plain median of observed gaps said it reports every second; its automatic
  *Offline after* fell to the 15-minute floor and an alert opened 17 minutes after
  every burst. The interval is therefore a median of gaps between check-ins: readings
  less than 10 seconds apart that span less than 10 seconds count once. Simply dropping
  short gaps is the tempting fix and the wrong one: a device reporting every second then
  takes its last outage as its interval. Longer runs count reading by reading, which
  keeps fast reporters exact ([alerts](../features/alerts.md#offline-after)).
- **A runtime that loses its lock session exits.** The runtime lock is a session-level
  advisory lock, and the holder runs `SELECT 1` on that session every 2 s (5 s
  timeout). A database restart, a dropped connection or `pg_terminate_backend` on it
  ends the process with status 1 and `runtime lock lost` in the log, on purpose: a
  runtime without the lock would share its Sparkplug host ID with whoever took it.
  While the database stays down the container restarts repeatedly, which can trip
  `ContainerFailure`. It exits like a crash, without the offline STATE, so the broker
  publishes its will only if the session is still its own.
- **After a runtime restart, "last heard" comes from stored readings.** The tracker keeps
  last-heard times in memory, so a restarted runtime knew none until each device's next
  packet: the device page read "not since monitoring started" and an episode opened in
  that window (a device that died during a deploy) would have said "Last heard: never".
  The start-up seed that reads 7 days of observed times therefore also returns when the
  newest non-historical reading was received. Silence still counts from the restart
  (D3); only what alerts show changed.
- **Millions of test readings can fill the computer, not only the database.** A reading takes
  about 1 KB until its day is compressed, and Docker Desktop's disk file grows with it. When the
  computer's own disk is full, PostgreSQL crashes and Docker stops answering until there is
  space and Docker is started again. Write a day or two at a time, `compress_chunk` it before
  the next, and check the free space of both disks, as `tooling/verify-reports.mjs --measure`
  does. Writing into days that are already compressed is very slow, and deleting there needs
  the device UUIDs written out, not a subquery.
- **A simulator restarted from a script ignores Ctrl-C.** A background job of a
  non-interactive shell (`cmd &` in a script or an agent's shell) starts with SIGINT
  ignored, so `pkill -INT` never reaches `sparkplug_simulator.py`'s handler, no NDEATH is
  published, and a second copy started next to it fights over the same client id. To
  test a death certificate, start the simulator from a terminal, or restore the default
  disposition before it runs:
  `python -c 'import os,signal,sys; signal.signal(signal.SIGINT, signal.SIG_DFL); os.execv(sys.argv[1], sys.argv[1:])' "$PY" tooling/simulators/sparkplug_simulator.py …`.
  `SIGTERM` stops it without its NDEATH; the broker then sends its will instead.

## Browser tests and screenshots

- **The portal's mocked specs run against whatever answers on 4173.** Another
  worktree's `vite preview` often holds the port, so a local run tests that build and
  times out on missing elements. Build this checkout's portal, serve it on another port
  (`vite preview --port 4183 --strictPort`) and run with
  `STUDIO_BASE_URL=http://127.0.0.1:4183`. Where the preview listens on IPv6 only
  (every test fails at once with `ERR_CONNECTION_REFUSED`), use `http://localhost:4183`. Use a build, as CI does, not the Vite dev
  server: dev builds print ECharts warnings that the dashboard and adapter specs count
  as page errors, and URL mocks such as `**/assistant/**` and `**/dashboards/**` also
  answer the dev server's `/src/assistant/…` and `/src/dashboards/…` modules with JSON,
  so lazy pages fail to load. Leave out `studio.spec.ts`, which needs a live API.
- **`toHaveURL` passes before the new route has rendered.** The address changes first
  and React renders the route in a transition. After an assertion that the old page
  satisfies too, a `goBack()` can cancel that render and leave the old page up, on a
  loaded machine only. Wait for something only the new page has, as the new-geofence
  case in `apps/portal/e2e/geofences.spec.ts` does.
- **Day headings against the real clock fail just after midnight.** The admin
  activity spec dated its entries 4 to 90 minutes before `Date.now()` and expected
  "Today", so a release build that reached it at 00:02 UTC failed all three tries (the
  timeline groups by the browser's local day). A spec that asserts a day or date label
  pins the clock: entries relative to a fixed midday, `page.clock.setFixedTime` in a
  `beforeEach`, and `test.use({ timezoneId: "UTC" })`, as `apps/admin/e2e/activity.spec.ts` does.
- **A fixed future date in a mock expires.** The OPC UA overview spec gave the
  platform certificate's notice `expires_at: "2026-12-20T00:00:00Z"` and expected
  "expires soon"; from that midnight the portal said "has expired" and main went red.
  A date the page compares with now is relative to `Date.now()`.
- **`page.request` is not the signed-in browser to the API.** It shares the
  context's cookies but sends no `Origin` or `Referer`, so the API treats it as a
  stateless client and answers 401, for an invoice PDF say. Click the link and wait
  for the `download` event instead, or send `Referer` with the app's origin.
- **An open dialog hides the page behind it from role queries.** Radix marks the rest
  of the page `aria-hidden`, so `expect(getByRole("row", …)).toHaveCount(0)` passes
  while a confirm dialog is still open, before its request is sent. Wait for something
  the request causes, such as its toast, before reading a mock's state.
- **Route mocks answer even when the context is offline.** `context.setOffline(true)`
  fires `offline` and fails real requests, but a request that `page.route` or
  `context.route` fulfils still succeeds. A spec that tests offline behaviour must
  make its mock abort too, as `setOffline` in `apps/portal/e2e/installable.spec.ts`
  does with `route.abort("internetdisconnected")`.
- **A service worker answers before `page.route` does.** The portal's default
  Playwright config sets `serviceWorkers: "block"`, so mocked specs never meet the
  worker. Only `playwright.pwa.config.ts` allows it, against its own build on 4174.
- **The portal probes the API's `/up` while idle.** The connection store (spec 033)
  goes offline when the probe fails, which pauses every query. Mocked specs mock
  `**/api/**` only, so the default config's global setup
  (`apps/portal/e2e/support/api-health.ts`) answers `/up` on the API address unless
  something already listens there.

- **Playwright browser version.** If the headless shell pinned by
  `@playwright/test` is not installed but another build is, point
  `launchOptions.executablePath` at the installed one
  (`~/Library/Caches/ms-playwright/chromium_headless_shell-<build>/...`) in a
  scratch config instead of downloading. With no Playwright build at all, set
  `channel: "chrome"` to drive the installed Google Chrome, and `video: "off"` for
  the admin config, whose failure videos need Playwright's ffmpeg.
- **`vite preview` listens on `localhost` (::1).** E2E against it needs
  `STUDIO_BASE_URL=http://localhost:<port>`, not `127.0.0.1`.
- **`e2e/studio.spec.ts` needs a live API** at `STUDIO_API_URL` (default
  `127.0.0.1:8013`, started by `tooling/test-profile-studio.mjs`). Against
  `vite preview` alone it fails with "Failed to fetch". CI skips it, so it
  drifts: run `node tooling/test-profile-studio.mjs` after changing the studio
  ([testing](testing.md#profile-studio-browser-suite)).
- **Mocked days are not 24 hours long.** A mock that steps `from + n * 86400000`
  across a daylight saving change lands an hour off the site's midnight, so a
  reading can fall into the previous day. The consumption test in
  `dashboards.spec.ts` failed every run for a week after Toronto's 2026-11-01
  change. Place mocked readings at noon, and compare zoned times with
  `Intl.DateTimeFormat`, never fixed UTC hours.
- **A hover straight from an open tooltip opens nothing.** Radix treats the pointer
  leaving an open tooltip's trigger as heading for that tooltip and ignores the next
  move on another trigger. Playwright's `hover()` sends one move and stays still, so
  the second tooltip never opens; it failed intermittently in CI after a click left
  the first tooltip open. Hover the second trigger twice, at two positions, as a real
  pointer does: the first move ends the old tooltip and the next opens the new one
  (`onboarding-firmware.spec.ts`). Moving to the corner first is safe only inside a
  modal dialog (`gateway-firmware.spec.ts`): on a page the way there can cross a
  sidebar link with a tooltip of its own, which opens late on a slow runner and
  swallows the next hover. That failed CI on main from 2026-12-23.
- **Full-page screenshots break dashboards.** Playwright `fullPage` screenshots
  make react-grid-layout re-measure and collapse panels in the capture. Grow the
  viewport height instead.
- **Axe contrast failures whose colours change between runs** are samples taken
  mid-transition, not token bugs. Wait for
  `document.getAnimations().length === 0` before running axe, as
  `devices.spec.ts` and `onboarding.spec.ts` do.
- **Clicks inside an unfolding collapsible can be lost silently.** Playwright
  scrolls the `overflow-hidden` content to bring the target into its clipped
  strip, then the growing height moves the target between mousedown and
  mouseup. Playwright checks only the first event's hit target, so it reports
  the click as done while `click` fires on a parent. Wait for
  `document.getAnimations().length === 0` before clicking.
- **A click just after choosing in a searchable select logs a flushSync error.**
  Popovers have no exit animation any more (two entries down), so this is left for menus
  and selects. While the list plays its exit animation, a click that re-renders the
  form (a radio that hides a field, say) makes React warn "flushSync was called from
  inside a lifecycle method", which fails specs that collect console errors. People
  cannot click that fast. Wait for the list to close first, as
  `apps/admin/e2e/billing-trials.spec.ts`'s `choose` does
  (`expect(page.getByRole("listbox")).toHaveCount(0)`).
- **A picker or menu could close the next picker on a busy page.** Radix returns focus
  to a closed layer's trigger in a `setTimeout`, and the browser runs input
  before timers. When the next picker opened first, the late focus closed it
  (CI: "element is not stable", then "element was detached" on an option until the
  test timed out). The menu that opens a dialog does the same to the first picker in
  that dialog. The kit's `PopoverContent` and `DropdownMenuContent` now leave focus
  where it is if it has moved on (`keepMovedFocus`); a new kit layer that returns
  focus should do the same. The dashboards and device moves specs reproduce the race by
  delaying zero-delay timers.
- **A closing picker took the click meant for the button under it.** During its 100 ms
  exit the list still covered the button below, uncovered it as it shrank, then snapped
  back to full size just before it was removed. The browser then pressed on the button and
  released on the list, so no click reached the button and the page stayed on its step
  with no error. The kit's `PopoverContent` therefore has no exit animation: Radix takes a
  closed layer off the page only when its exit ends. Making it ignore the pointer instead is
  not enough. It still listens for outside clicks, and a Radix checkbox pressed meanwhile
  sends its own click from an effect, which React reports as "flushSync was called from
  inside a lifecycle method" in development builds, as the admin suite runs. A page's own
  Escape handler must check `event.defaultPrevented`, as kiosk does: the popover that took
  the key is no longer there to be found. If a click
  is reported as done but nothing happened, log the target of `mousedown`, `mouseup` and
  `click`: a split click lands on a common parent such as `body`.
- **MapLibre's `load` waits for every tile, and may never come.** It fires from a drawn
  frame once all tiles have loaded or failed, and a tile that fails draws no frame. With
  tiles that hang, or that fail after the last frame, it never fires. `LocationMap` waited
  for it, so the fence and the devices stayed off the map. Wait for `style.load` to add
  sources, layers and markers.
- **The address changes before the page does.** React Router pushes the address, then
  draws the new page in a transition, which takes noticeable time on a slow machine.
  `toHaveURL` passes in between, and a Back then returns to the old page with its state
  intact. In a spec, wait for something only the new page shows.
  `navigate(to, { flushSync: true })` does not help: inside the app's nested `<Routes>`
  React Router drops the option.
- **Slow the CPU only around the race a spec is after.** The admin users test ran almost
  whole at a 6x CPU throttle. On a slow CI runner that is 20 to 25 of its 30 seconds, and
  closing a picker alone passed the 5 s limit, so all three attempts failed together. Set
  the throttle just before the step that races and remove it right after.
- **Reproduce a CI-only failure by making its order certain.** CPU throttling alone
  rarely reorders timers. Hold zero-delay timers back (`setTimeout(handler, delay || 150)`
  in an init script) for late focus, pause an exit animation for overlapping layers, or
  delay a mocked answer, and use a production build under `vite preview`.
- **A mock notes a request after the click returns.** `expect(sent...)` straight after a
  `click()` reads the list before the `page.route` handler has run, and fails now and then
  on a busy runner. Use `expect.poll(() => sent...)`, or first wait for something only the
  answer brings. "The row is gone" is not that while a dialog is open, as the dialog hides the
  page behind it, and neither is text that was there before the click. CPU throttling does not
  show this race; making every handler wait 400 ms does. Wrap `route` on the prototypes of
  `page` and `context` in an automatic fixture and run the whole suite: it found nine such
  tests and four other races at once. A simulator has the same duty the other way round:
  `vendor_tracker_api.py` must record what it serves before it answers, or a client can ask
  for the list too early.
- **An icon toolbar button opens its tooltip when focus comes back.** Closing a
  table's Filters, Group, Columns or Sort menu returns focus to its icon button,
  whose tooltip then opens, and axe's `region` rule flags the tooltip because it
  renders outside any landmark. CI hit this on the Devices list while local runs
  passed. After picking from a picker inside Filters, wait for its combobox (with
  `exact: true`) to regain focus before pressing Escape; an Escape sent while it
  is still closing lands on the closing layer and leaves Filters open. Then expect
  the icon button focused, press Escape once more and expect no tooltip before
  running axe. When hovering several icon buttons in turn, move the pointer away
  in steps (`page.mouse.move(0, 0, { steps: 4 })`), or Radix keeps the first
  tooltip open. `devices.spec.ts` does all three.
- **Phone emulation hides sideways scrolling from `window.innerWidth`.** With
  `isMobile` (Playwright's phone devices), the viewport widens to fit content that
  overflows, so `scrollWidth - innerWidth` stays 0. Compare
  `document.documentElement.scrollWidth` with its `clientWidth`.
- **`rtk npx` rewrites to an npm script.** `rtk npx vite build` becomes
  `npm run vite`. Use `rtk proxy npx vite …` and `rtk proxy npx playwright …`.
- **`playwright install --with-deps` in CI waits on an Ubuntu mirror.** GitHub's
  Ubuntu runner already has Chromium's libraries, so the flag only adds fonts
  through apt. That took 30 s on one run and 11 min 40 s on another, which
  pushed the docs job past its 20-minute limit. CI installs the headless shell
  without it.
- **CI's Cortex-M7 toolchain comes from Arm, not apt.** The Embedded SDK (gcc) job
  used to install Ubuntu's `gcc-arm-none-eabi`. Twice on 2026-11-06 `apt-get` printed
  nothing for 15 minutes, until the job's limit cancelled it. From 2026-11-11 14:40 UTC
  the runners couldn't resolve `azure.archive.ubuntu.com` or `archive.ubuntu.com` at
  all ("Temporary failure resolving"), while `packages.microsoft.com` worked, on main
  too and on the same runner image as the last passing run. The job now downloads
  Arm GNU Toolchain 14.2.rel1 (the release Ubuntu packages, and the board's
  compiler) from developer.arm.com, checks its SHA-256 and caches the archive. On
  Ubuntu 26.04 runners, apt's sources read the mirror list `/etc/apt/apt-mirrors.txt`,
  so editing `ubuntu.sources` doesn't change the mirror.
- **A mocked spec that opens the workspace panel must mock `/help/page`.** Catch-all
  mocks answer `{ data: [] }`, and the panel reads `articles[0]` from the page
  object, so the whole page falls to its error screen. The adapters spec mocks it
  next to the assistant routes.

## Assistant

- **Models mistype UUIDs and number types.** A tool argument can carry a UUID with one
  character changed, `"1"` for `1`, or leave a field out. Compare exact values only after
  normalizing, and make every refusal say which field is wrong and what it held; a vague
  "invalid binding" makes the model give up. Refused automation tool calls are logged
  as "Automation assistant tool refused".
- **OpenAI can send one reply twice.** A Responses stream can hold two output messages
  with the same text in one step, and the SDK's combined `text` joins them with no
  separator. `RunAssistant` builds the reply with `assistantReply`, one paragraph per
  provider message, and leaves out a message that repeats an earlier one.
- **Show models the shape, not just the field names.** Given only field descriptions,
  models sent a parameter's `ingress_conversion` as a list three times and gave up.
  An example object in what the assistant is told (`profileKnowledge`) fixed it.
- **Adapter readings skip a profile's ingress conversion.** Activation maps adapter
  devices with `conversion_mode: none`, so a profile's `ingress_conversion` does nothing
  for them and the decoder must return the profile's units. A WM-300 profile drafted with
  an mL→L conversion stored 12,000 L/min from a decoder that passed mL through.
- **Evidence pointers name items by their key.** The assistant writes a proposal's
  evidence as free-form pointers such as `parameters.temp.unit`, so renaming the key in
  review left every source for that item pointing at nothing, and the review kept
  saying you approved `temp`. `editedEvidence` now replaces an edited value's sources and
  rewrites the rest as `changes.N.values.<field>`. `evidenceTargets` also pairs old
  pointers with the one item nothing else names, which covers proposals saved before
  that change.
- **libmagic versions disagree on CSV.** A source is taken when its detected type matches
  its extension, and the type is stored. The `file` command of Debian bookworm (5.44) and
  trixie (5.46) calls a two-line `a,b\n1,2\n` plain text, and macOS's (5.41) also
  misreads JSON. The API therefore has its own JSON, CSV and text checks
  (`support/finfo`) and asks `file` only for the rest. The test compares them with some
  130 recorded contents.

## UI

- **A text box whose value comes from the address drops keystrokes.** React Router
  applies an address change in a transition, so the next key can be typed over the
  old value. Hold the text in the box and write the address after a pause
  (`apps/admin/src/hooks/use-search-draft.ts`).
- **Tailwind only generates classes from the folders it scans.** `globals.css` lists
  them with `@source`: the kit, every app, `workflow-editor` and `auth`. A class that
  appears only in another workspace package is silently missing from the built CSS.
  The two-step QR code (`size-44` in `@iot-os/auth`) filled its whole dialog until
  `auth` was added. Add an `@source` line when a new package holds UI.
- **React Flow turns a jittery click into a drag.** Its defaults drag a node after
  1px and count a click only within 0px, so clicking a node in the automation
  editor moved it by a pixel and showed **Unsaved changes**. The editor sets
  `nodeDragThreshold` and `nodeClickDistance` to 4px; keep both if you touch the
  canvas, or a drifting click neither selects nor stays still.
- **A dialog's width is set by a `data-size` variant.** `AlertDialogContent` caps
  itself with `data-[size=default]:sm:max-w-sm`, which outranks a plain
  `sm:max-w-md` in `className`; widen it with the same variant
  (`data-[size=default]:sm:max-w-md`) so tailwind-merge replaces it. Buttons never
  shrink, so dialog footers wrap rather than overflow; widen a dialog whose actions
  should stay on one line.
- **An `AlertAction` button fits one short word.** The kit's `Alert` reserves
  `pr-18` for it, so a longer label covers the description; put such a button in
  the `AlertDescription` instead.
- **Navigating right after a successful save can hit the unsaved-changes guard.**
  `useUnsaved` clears the dirty flag in an effect, so `navigate()` in the same
  handler that marks the form saved still sees it dirty and shows "Leave without
  saving?". Store the result in state and navigate from an effect declared after
  `useUnsaved`, as `support/NewTicketPage.tsx` does.
- **`cn()` must know every named type size.** Plain `tailwind-merge` reads
  unknown `text-*` names as colours, so it used to turn
  `cn("text-meta text-muted-foreground")` into `text-muted-foreground` and drop
  `text-micro` from a `Badge`. The kit's `cn` now lists the scale in
  `packages/ui/src/lib/utils.ts`; when you add a `--text-*` size to
  `globals.css`, add its name there too. A named size also removes a `leading-*`
  class that comes before it in the same `cn` call, as `text-sm` does.
- **Toasts sit bottom-right and pause under the pointer.** A sticky bottom
  action bar needs `ref={keepToastsAbove}`, and a panel docked to the right edge
  needs `keepToastsLeftOf`, both from `@iot-os/ui/components/sonner`, or toasts
  will cover their buttons.
- **A one-column grid grows to its longest title.** A `grid` without
  `grid-cols-*` has one `auto` track, and grid items default to `min-width: auto`, so
  a `truncate` title or other `nowrap` text sets the track's width and the phone page
  scrolls sideways (the alert detail did, with a long alert title). Give phone grids a
  `minmax(0,1fr)` track (`max-md:grid-cols-[minmax(0,1fr)]`), as `InboxPage` and Home do.
- **A `Panel` stops anything inside it from sticking.** `overflow-hidden` makes the
  panel a scroll container, so `sticky bottom-0` sticks to the panel, which never
  scrolls. Use `overflow-clip` there (`InboxPage`'s list on phones), which clips the
  same without becoming one.
- **On a phone, `window.innerWidth` is not the page width.** A phone browser zooms out
  when a page is wider than the screen, and `innerWidth` then measures the zoomed-out
  view. The kit's `useIsMobile()` used to read it: a dashboard that rendered its
  computer layout first overflowed, the browser zoomed out, and the page stayed in the
  computer layout (Edit and the full time bar at 375 px). It now reads the media query
  through `useSyncExternalStore`, as `useWide()` does. Plain viewport tests miss this;
  `phone.spec.ts` has a case with `isMobile: true` that checks `visualViewport.scale`.
- **A full-page screenshot of a phone page shows another layout.** Playwright's `fullPage`
  resizes the window while it takes the picture, so `useIsMobile()` or the dashboard grid can
  answer for another width: panels came out a few pixels wide, and only in some runs. Scroll and
  take the visible part, or give the page a tall viewport before it loads.
- **On a phone page, a press can land where the button was.** A control's "Setting to Off" line
  goes once the device reports the value, and what is below moves up. A test that presses in that
  moment misses. Wait for the confirmed state, not for a text both states contain
  (`toContainText("Off")` also matches "Setting to Off").
- **A phone's bar hides in kiosk mode, and its actions with it.** Actions a page passes to
  `PageHeader` go behind **More actions** inside `PhoneBarContext`. A page that fills the screen
  wraps itself in an empty `PhoneBarContext`, or its only way out is out of sight.
- **A dashboard can be one column on a computer.** The grid's breakpoints measure its
  own width: a 1024 px window with the sidebar open leaves about 720 px, the `xs`
  layout (one column), and people edit there. Phone-only dashboard rules (reading
  order, minimum heights, no Edit) key on the viewport with `useIsMobile()`, never on
  the grid breakpoint, or computer layouts change.
- **`StatusMark` never wraps.** It is `whitespace-nowrap`, made for a short
  status label. A sentence in it ran one line past a dialog's edge, and
  `DialogContent`'s `overflow-y-auto` turned that into sideways scrolling (the
  device move dialog's Confirm step was 488px too wide). Put a note or warning in
  an `Alert` with an icon (`border-info/40 bg-info/5`, or `warning`), as
  `devices/moves/Confirm.tsx` does.
- **A `CollectionPage` description shares the title's row.** `PageHeader` shows it
  inline and truncates it, and the title truncates with it, so a sentence beside
  header actions cut the portal's title to "Billing acc…". Keep the description to
  a few words, such as a count ("4 of 4 organizations"), and put an explanation in
  a line above the table, as `billing/BillingAccountsPage.tsx` does.
- **A `DataTable` phone card is one big link.** The title's `RowLink` stretches
  over the whole card, so a button or switch rendered in a card's cell gets the
  link's tap instead. Give it `relative z-10`, as `RefLink`, the card's checkbox
  and its ⋯ menu have.
- **A wrapping `TabsList` overlaps what follows it.** Triggers are
  `h-[calc(100%-1px)]` of the list, so once `flex-wrap` adds a row each trigger
  grows with the list and the second row spills over the next element. Use
  `flex-wrap *:h-auto group-data-[orientation=horizontal]/tabs:h-auto`, as the
  device adapter wizard does.
- **A Radix `Select` keeps its old label when its options change.** Changing the
  value and the item list in the same render (for example switching provider and
  model together) leaves the trigger showing the placeholder. Give the `Select` a
  `key` tied to the option list so it remounts.
- **`fetchQuery` can return data that predates your write.** The portal's
  `QueryClient` sets a 15 s default `staleTime`, so `queryClient.fetchQuery()`
  after a mutation returns any copy fetched in the last 15 s, and joins a fetch
  already in flight, without refetching. A chat that polls only while a run is
  active then never shows the new run. Call `invalidateQueries` for that key
  first, or pass `staleTime: 0`.
- **Dashboard threshold bands run upward from their value.** A source's `base`
  band covers everything below its first threshold, and each threshold starts a
  band that lasts until the next one. A "low battery" warning is therefore the
  `base` band with a threshold at 20 labelled OK. A threshold at 20 labelled Low
  marks everything above 20 as low.
- **Don't switch an ECharts gauge's `progress` off and on.** ECharts 6 records
  the arc only while `progress.show` is true, and the next update reads that
  record, so a gauge drawn first without progress throws `Cannot read properties
  of undefined (reading '0')` (in `GaugeView._renderPointer`, which names the
  needle, not the axis pointer) when progress turns on. `gaugeOption` keeps it on
  and makes the arc transparent while there is no reading.
- **A chart inside an `aspect-ratio` box holds the box open.** ECharts sizes
  its inner element in pixels, and a box sized by `aspect-ratio` grows to fit
  its content. When the box narrows, the chart's last size keeps the height,
  the chart then measures the box at that height, and the arc is clipped. The
  gauge draws its chart in an `absolute inset-0` layer, so only the box's width
  and shape set its height.
- **`setSearchParams(updater)` starts from the last rendered address.** React
  Router hands the updater the search params from the last render, which can lag
  the address bar. On a slow machine, clearing a table's search and then picking
  a filter put the old search back (CI's admin users test failed this way).
  Change table state through `useUrlState` from `@iot-os/ui/hooks/use-url-state`,
  which starts each change from the address bar. In a browser test, wait for a
  search box to show what you typed before clearing it: until that render the
  controlled box still reads "", so filling "" changes nothing.
- **A tooltip on a disabled button never opens.** The kit's `Button` has
  `disabled:pointer-events-none`, so hovering it reaches no trigger. An icon-only
  button needs its name on hover, so `ToolbarButton` (from `data-table`) wraps a
  disabled button in a span that opens the tooltip; do the same for any other
  icon button that can be disabled.
- **Re-picking a parameter never refreshed an automation binding.** Deploy
  fails with `binding_changed: <role>` when any binding in the draft, used or
  not, names a device generation or configuration other than the current one.
  `SearchableSelect` skips `onChange` for an unchanged value, so picking the
  same parameter again did nothing. Picking another one added a binding under
  the node ID and left the old role behind. The editor now compares bindings with
  `generation` and `configuration_uuid` from `/dag/resources`, offers "Use
  current configuration" and drops unused bindings on save, so `/dag/resources`
  must return the generation that deploy checks.

- **A typecheck can pass here and fail in CI on the same lockfile.** An incremental
  `pnpm install` keeps what was hoisted before, and a worktree inside the main checkout can
  also read that checkout's `node_modules`. The portal used ES2023 array methods with an
  ES2022 `lib`, and compiled only because a build tool's `type-fest` was hoisted. After
  changing `pnpm-lock.yaml`, install and typecheck once in a worktree outside the checkout.

## Installable portal

The portal is a progressive web app (spec 033,
[portal on phones](../features/portal-on-phones.md)).

- **The SPA fallback answers a missing `/sw.js` with HTML.** nginx's
  `try_files $uri $uri/ /index.html` serves `index.html` for any path, so a browser
  asking for a worker that isn't there gets HTML and keeps its old worker.
  `deploy/docker/portal/nginx.conf` gives `/sw.js` and `/manifest.webmanifest` their
  own `no-cache` locations with `try_files $uri =404`. The admin app keeps its own
  config without them.
- **The router ignores case and percent encoding; nginx locations and URL patterns don't.**
  React Router draws `/connect` for `/Connect` and `/%63onnect`, and workbox's
  `NavigationRoute` tests its denylist against the path *and query*, so a page that
  needs its own headers can reach the browser without them. The nginx location is
  `~*`, and the worker asks `isConsentPath` (`src/pwa/consent-path.ts`).
- **`networkMode: "always"` also turns off refetch on reconnect** for that observer.
  Coming back online reads `["session"]` again only when a mounted component observes
  it with the default mode.
- **TanStack Query pauses offline mutations unless `networkMode: "always"`.** The
  default (`"online"`) holds a mutation made while `onlineManager` says offline and
  sends it on reconnect, so an acknowledge could land minutes later. The portal's
  `QueryClient` sets `mutations.networkMode: "always"`: an action made offline fails
  at once with *You're offline. Nothing was saved.* The session query also runs
  `"always"`, or an app opened offline would wait on a skeleton instead of showing
  the offline screen.
- **A network failure is `ApiError(0)`.** `ApiClient` turns fetch's `TypeError` into
  `ApiError` with status 0 and reports it to the connection store; check `status === 0`
  (`isOffline` in `forms.tsx`), not `instanceof TypeError`. An abort stays an
  `AbortError`.
- **An installed iPhone app has its own storage and sign-in.** A Home Screen app on
  iOS does not share Safari's cookies or storage, so the person signs in again inside
  it, and signing out in Safari leaves the app signed in. The install steps say so.
- **iOS zooms the page when an input's text is under 16 px.** Focusing a field with
  smaller text zooms in and leaves the page zoomed, so inputs need 16 px text at phone
  width (the kit's phone sizing, spec 033).
- **A new release reaches an open app only when the worker checks.** Browsers look
  for a new `/sw.js` mainly on navigation, which a single-page app rarely does, so
  `UpdatePrompt` calls `registration.update()` every 30 minutes and when the page
  becomes visible. The new worker then waits for **Reload** or for every window to
  close; it never takes over an open page by itself.
- **The Claude desktop app's browser pane runs no service worker.** Registering
  `/sw.js` there fails with "an unknown error occurred when fetching the script", while
  a plain `fetch("/sw.js")` works, so the pane cannot check installing, offline starts
  or updates. Use Google Chrome: by hand, or with Playwright's `channel: "chrome"` and a
  throwaway profile against `localhost:5173`, as PR 3 of spec 033 did.
- **Signing out clears personal storage from one list.** `clearPersonalState()` in
  `apps/portal/src/pwa/personal-state.ts` removes the `localStorage` keys listed as
  personal and keeps the per-browser ones (theme, skin, bell sound, table layout). A
  new key goes in one of its two lists.
- **A service worker can't register a rotated push subscription.** The API's session
  routes need the `XSRF-TOKEN` cookie echoed as a header, which a worker can't read,
  so `pushsubscriptionchange` in `src/sw.ts` only subscribes again. The page notices
  the new endpoint at its next start (`sync()` in `src/pwa/push.ts`) and registers it.
- **`navigator.serviceWorker.ready` never settles without a worker.** It waits for one
  forever: in `vite dev` (the worker is built only for production), in Playwright's
  default config (`serviceWorkers: "block"`) and in browsers that refuse it. Push
  waits on it only while turning push on, with a timeout; sync and sign-out use
  `getRegistration()`, so signing out never waits. Mocked specs stub both on
  `ServiceWorkerContainer.prototype` (`e2e/push-settings.spec.ts`).
- **A push service that never answers hangs `subscribe()` and `getSubscription()`.**
  Neither rejects: in the iOS 27 Simulator `webpushd` fails a launch constraint, and
  turning push on sat on "Turning on…" for good while sign-out waited forever behind
  `getSubscription()`. `src/pwa/push.ts` wraps every push call in `within()` (20 s to
  turn on, 3 s at sign-out). Try push on a real iPhone; the Simulator can install the
  app and show its states but cannot subscribe.
- **Notification permission is asked from the click itself.** Safari grants
  `Notification.requestPermission()` only during a user gesture, so `turnOn()` calls it
  before any `await`, and its callers run it straight from `onClick` rather than
  through a mutation, whose `mutationFn` starts a tick later.
- **React runs effects twice in development.** A once-per-start side effect (the push
  sync) keeps its own guard in module state instead of relying on the effect running
  once; a `cancelled` flag in the cleanup would also swallow the result.

## Docs site

- **Update the packages with a clean install.** A docs build that ends with `Invalid typed
  array length` in `buildNode` has two parts of the Markdown engine that do not match. Two
  versions of `satteri` are installed, one for Starlight and one for Astro, and the build
  loads the native part of whichever pnpm put in `node_modules/.pnpm/node_modules`. A
  clean install puts the right one there; `pnpm install` over older packages may leave the
  other. Delete the `node_modules` folders of the root, `apps/*` and `packages/*`, then
  run `pnpm install --frozen-lockfile`. It can go when `pnpm why satteri` shows one version.
- **Astro runs one preview server per project.** A second `astro preview` (for
  example Playwright's `webServer`) exits at once. `apps/docs` tests reuse the
  server on port 4321; start it with `pnpm --filter @iot-os/docs preview`.
  In an AI agent's shell (`AI_AGENT` or `CLAUDECODE` set), even the first
  `astro preview` starts in the background and returns, so Playwright reports
  "Process from config.webServer exited early". Start the server first and run
  the tests without `CI`, which makes them reuse it.
- **Expressive Code links its stylesheet beside a page's first code block**, in the
  body, so the browser finds it late and holds that block back. On the API
  reference a code block is the largest paint, and the late stylesheet alone put
  it over the 2-second mobile budget. `src/components/docs/Head.astro` also links
  it from the head. Don't set `emitExternalStylesheet: false` instead: on MDX pages
  that import a component, the inlined styles come out as a literal `set:html`
  attribute and code stops wrapping.
- **`test.use({ reducedMotion })` does nothing in Playwright.** Use
  `test.use({ contextOptions: { reducedMotion: 'reduce' } })`.
- **Starlight's `docsLoader` takes no pattern.** To leave a folder out of the
  build, use Astro's `glob()` loader with `docsSchema()`, as
  `apps/docs/src/content.config.ts` does for gated features.
- **starlight-openapi ignores `x-` extensions and external `$ref`s.** The sources
  step writes abilities and rate limits into each description and inlines schema
  files from `contracts/`; a new external `$ref` must stay under `contracts/`.
- **pnpm's release-age policy can refuse a dependency's newest patch**, and that
  patch may need a newer Node than the repository pins. Pin the previous version
  (as `apps/docs` does with `astro`) instead of adding `minimumReleaseAgeExclude`.
- **An empty Actions secret reads as an empty string, not unset.** Scripts that
  read optional secrets (`DOCS_DENYLIST`) treat `""` as unset.
- **Help guides never name the product.** The release checks that a build with
  another product name no longer shows the configured one, reading the guides in
  `apps/api-go/resources/help` from the checkout. Main's CI reads them at
  `DOCS_HOSTED_REF`, so a literal product name in a changed guide passes CI and
  fails the release. Run `DOCS_HOSTED_REF= DOCS_SOURCES=worktree node
  scripts/check-docs.mjs rename` in `apps/docs` after changing a guide.
- **A new integration operation needs a refreshed `changelog-baseline.json`.** The
  same split applies to the changelog check: main's CI compares the contract at
  `DOCS_HOSTED_REF`, the release compares the checkout, so a pull request that adds
  an operation passes CI and fails the next release build. After a contract change,
  run `DOCS_SOURCES=worktree node scripts/sources.mjs` and then
  `node scripts/check-docs.mjs changelog --update` in `apps/docs`, and add a
  changelog entry if the version changed.

## Embedded SDK

- **coreMQTT 2.3.1 reports an idle socket as success.** `MQTT_ProcessLoop` turns
  `MQTTNoDataAvailable` into `MQTTSuccess`, so looping until it stops succeeding spins
  until the deadline (forever on a frozen test clock). `mqtt_stream.c` stops once a pass
  received no bytes and nothing is buffered.
- **coreMQTT's time function takes no context.** `MQTTGetCurrentTimeFunc_t` is
  `uint32_t (*)(void)`, so the SDK cannot reach its gateway from it without static
  data. The clock port carries a context-free `monotonic_ms` for this, and the SDK uses
  it for every interval.
- **Bare-metal ARM enums are short.** `arm-none-eabi-gcc` defaults to `-fshort-enums`,
  so an enum value can be one unsigned byte: `(int)type < 0` is always false and fails
  `-Werror=type-limits`. Range-check enums as unsigned. The arm `iotos_size` build in CI
  catches this; the desktop compilers do not.
- **The SDK matches device types by address.** A type header (`iotos_type_<id>.h`) defines
  `static const` tables, so every file that includes it gets its own copy. Registering
  `iotos_kit_types[i]` and then adding a device with another file's `&iotos_type_x` gives
  `IOTOS_E_INVALID`. Starters keep the headers inside `generated/iotos_types.c` and
  expose only `iotos_kit_types[]` and `iotos_kit_node_type`.
- **A starter's settings are picked up at configure time.** `iotos_starter.cmake` checks
  for `config/iotos_settings.c` when CMake configures. It adds `config/` to
  `CMAKE_CONFIGURE_DEPENDS`, so unpacking the settings re-runs the configuration on the
  next build; a folder created later than the first configure does not.
- **esp-tls leaves its connect timeout on the socket.** `esp_tls_conn_new_sync` sets
  `SO_RCVTIMEO` to the config's `timeout_ms`, so every later read blocks that long
  (10 s) and `iotos_poll` stalls. The ESP-IDF stream port sets 20 ms after the
  handshake. ESP-IDF's mbedTLS socket layer counts `EAGAIN` as "want read" even on a
  blocking socket, so the expiry reaches the SDK as "nothing yet".
- **`iotos_poll` returns at once while it waits to reconnect.** A FreeRTOS loop that
  only calls it then never blocks, and the idle task starves (the task watchdog
  complains). The ESP32 example waits one tick per pass; the Linux one spins during
  back-off.
- **ESP-IDF reads every component's CMakeLists.txt twice.** The first pass runs it in
  script mode to collect requirements, where `idf_component_register` is a macro that
  ends with `return()`. Code after it runs only in the real pass, and commands before it
  must work in script mode (`set`, `include`, `get_filename_component`, `if(EXISTS)`).
  `ports/esp-idf/component.cmake` keeps `target_*` calls after the registration.
- **A starter's ESP-IDF component file is kept on update.** `components/iotos/CMakeLists.txt`
  is a project file, not a replaceable one, so it only locates the folders and includes
  `sdk/ports/esp-idf/component.cmake`. A source list written there would miss files a
  later SDK adds.
- **ZIP times have no time zone.** Each entry's DOS time is written as the server's UTC
  wall clock, and unzip tools read it as local time, so a starter unpacked west of
  UTC held files hours in the future. CMake then sees its inputs newer than the build
  and regenerates forever (`build.ninja still dirty after 100 tries` with `idf.py`).
  `zipped` (`domain/firmware/handlers.go`) is given a time a day back, which is in the past in every zone.
- **Download endpoints share one throttle per person.** The ten a minute are counted by
  the person, not the route (`personTenLimit` in `apps/api-go/routes/api.go`), so
  onboarding provisioning, connection kits, firmware starters, settings and kits all
  count against the same ten. A test that downloads many archives spreads them over
  people or minutes.
- **MCUXpresso SDK 26.x has no `armgcc/build_*.sh` scripts.** Projects are
  "freestanding": a `CMakeLists.txt` that includes `cmake/extension/mcux.cmake` before
  `project()` and the SDK's `CMakeLists.txt` after it, a `prj.conf` merged after the
  device's, board's and examples' own, and the board files copied into the project. The
  build type (`flexspi_nor_sdram_debug`) picks the linker script, and the board's CMake
  adds the DCD and `SKIP_SYSCLK_INIT` for it. Kconfig rejects a number for a bool
  (`configCHECK_FOR_STACK_OVERFLOW=y`, not `2`).
- **The MCUXpresso ENET port passes `-DCHECKSUM_GEN_IP=1` and friends.** An `lwipopts.h`
  that also defines the `CHECKSUM_*` options fails with redefinitions under `-Werror`.
  lwIP's SNTP hook (`SNTP_SET_SYSTEM_TIME_US`) is a function-like macro, which the
  generated lwIP configuration cannot express, so the RT1050 example sets
  `middleware.lwip.generated_config=n` and keeps its own `lwipopts.h`; that file needs
  `LWIP_DEFINE_LWIP_RAND_IN_CC_H 1` for `LWIP_RAND`.
- **The RT1050 has no MCUXpresso mbedTLS entropy port.** `port.rng` is not offered for
  it, and NXP's RT1050 examples take entropy from a PSA driver in another repository.
  The IoT OS port builds mbedTLS without PSA and reads the TRNG in
  `mbedtls_hardware_poll` (`MBEDTLS_ENTROPY_HARDWARE_ALT`).
- **After a rebirth, a paced gateway's devices have no birth for up to 25 s.** The
  runtime's Sparkplug engine forgets a node's devices on its NBIRTH, and the SDK
  re-announces them at 20 per second. Activations in that gap were refused as offline
  (up to 245 of 247 in a bulk onboarding), commands to its devices too, and each
  activation that did apply asked for another rebirth, which opened the gap again. The
  Python simulator re-announces at once, so checks against it never saw this. The
  runtime now holds such an activation until the device's birth, for up to 90 s, and
  one whose device's birth is live hands that state on instead of asking for a rebirth
  (spec 026 research R19). Test bulk paths against the SDK simulator, not only the
  Python one.
- **The runtime's server cuts every answer off after 10 seconds** (`WriteTimeout`)
  unless its handler moves the deadline. `telemetryStreamHTTP` lifts it, and the range
  reads are registered through `overRange`, which allows the 30 s the API waits. A new
  slow or long-lived handler must do one of the two, and `main.go` must keep the
  `BaseContext` tied to the signal context so the stream ends on shutdown before
  `runtime.Close()` runs.
- **pymodbus data blocks are 1-based.** `ModbusSequentialDataBlock.getValues` receives
  the register number plus one, so a block that starts at 0 answers every read one
  register late. `tooling/hardware/modbus_simulator.py` starts its block at 1.
- **Adapter installations end.** Since spec 031, archiving a device ends its open
  `device_installations` row (`ended_reason = archived`) and a move ends it as `moved`;
  only one installation per adapter source may be open (a partial unique index). Read the
  open one with `ended_at is null`. Code that counts every installation (`inUse` in
  `domain/adapters`) still sees ended ones, so an adapter that ever fed a device can't be
  deleted. Deploy bindings send open installations only, so a source stops reaching an
  archived device at the adapter's next deploy.
- **Profile parameter UUIDs are global.** `profile_parameters.uuid` is unique across
  every profile, so a profile version can't be shared with another organization by
  reference. `profiles.CopyInto` rebuilds it there and keeps a `parameter_map` from the
  source's UUIDs to the copy's; anything that names parameters (mappings, dashboard
  panels, automation bindings) must be rewritten through that map. Copies of one
  source profile reuse one target profile and its parameter rows by key, so a later
  version keeps the same UUIDs.
- **A hosted device's records name another organization's pipe.** A configuration
  snapshot of a device on another organization's adapter carries that adapter's
  connection, edge node and adapter UUIDs, which the runtime needs. The device's page
  strips them from the snapshot (`view(hosted)` in `domain/devices/detail.go`); a new view of configurations or
  installations must do the same (spec 031, ADR-039).
- **`vendor_water_meter.py` exits when its broker session drops.** Every adapter
  deploy, including the one an activation or a device move requests, restarts the
  tenant's hardware-facing session, and the simulator raises "The client is not
  currently connected" instead of reconnecting. For anything longer than one deploy, run
  it in a restart loop (`while true; do …; sleep 1; done`).
- **Never build a portal link from `FRONTEND_URL` for something an address serves.** Since
  spec 036 a billing account's people open the portal on its own address. `domain/branding`
  decides a link's host: `MainURL` for a billing account's main address, `PortalAt` for the
  request that caused the link, `PortalURL` for a given address.
- **Queued mail has no request.** A message whose link follows the request (password
  reset, security notices) takes `branding.PortalAt` and `branding.MailBrandAt` when it is
  queued and carries them in the job. Asking for them in the worker gives the platform's
  address every time.
- **The manifest in `domain/branding/bootstrap.go` is a copy of the portal build's.**
  Change `apps/portal/vite.config.ts` and that file together;
  `Test_v1_portal_manifest_IsThePortalBuilds` compares them.
- **Headless Chromium reports `Notification.permission` as `denied`.** The portal then
  treats push as blocked and `PushSync` does nothing. A browser test of push stubs the
  permission (`e2e/push-settings.spec.ts`, `e2e/branded-address.spec.ts`).
- **`document.title` is set by the portal's bootstrap, not by `index.html`.** The
  page ships with an empty `<title>`;
  `apps/portal/src/lib/brand-bootstrap.js`, inlined into `index.html` by
  `vite.config.ts`, names the tab from `runtime-config.js` (the brand on a billing
  account's address, the platform's name elsewhere). `PageHeader` reads the app's name
  from `document.title` when its module loads, which is after the bootstrap. A test
  that mocks `runtime-config.js` decides the title.
- **A portal address changes settings for one request.** `branding.ApplyAddress` works out
  which address a request came from. On an address's own host the session, kept sign-in
  and CSRF cookies belong to that host, and on a custom domain so do the passkeys' relying
  party and the allowed origins. Read them with `settings.From(ctx)`, which carries the
  request's own, never from settings kept from start-up, which every request shares.
- **Conformance does not say that a portal address is served.** It counts operations. A
  middleware that refused requests from a billing account's address left the report at
  `correct` for every operation while a custom domain answered every call with `501`
  (12-16). The release's smoke check now asks the API as the page of an unclaimed name does
  and expects `421`. After a change there, open an address, not only the platform's own
  portal.
- **The Go framework puts the session's domain on every cookie that names none.** A
  custom domain's cookies must be the host's alone, and a response cannot ask for "no
  domain" once `SESSION_DOMAIN` is set. So `bootstrap/app.go` gives the framework no
  session domain, and `branding.ApplyAddress` adds `SESSION_DOMAIN` to each cookie
  except at an address that is a site of its own. A middleware that sets a cookie must
  run inside it.
- **Every signed-in route can answer `403 not_available_here`.** The
  check of who may use a portal address runs on every request, not only at sign-in. The portal treats it like a lost
  session; other clients of the session API should too.
- **The portal image compiles with ES2022 only; the local toolchain is more lenient.**
  `apps/portal/tsconfig.json` sets `lib` to ES2022, but on a developer machine an
  installed package's types pull in newer libraries, so `findLast`, `toSorted` and other
  ES2023 array methods pass `pnpm --filter @iot-os/portal lint` and `build` locally and
  then fail `tsc -b` in the Docker build (TS2550). Keep to ES2022 methods.
- **An ESP32 does not say plainly that a Wi-Fi password is wrong.** A router's answer ended
  as disconnect reason 15 and an iPhone hotspot's as reason 2, and the second attempt then
  fails with 205 or 201, which say nothing about the password. `firmware/wifi-setup`
  therefore remembers the first attempt's reason. A weak signal can look the same.
- **A starter ships every file under `firmware/sdk/ports`, for every target.** Code that no
  kit builds yet belongs outside `firmware/sdk`, as `firmware/wifi-setup` does.

## Building simulator (OPC UA)

- **YAML reads a bare `On` or `Off` as true or false.** PyYAML follows YAML 1.1, so a
  state list such as `[Auto, Off, On]` in a model file loads as `["Auto", false, true]`.
  Quote state labels and string defaults; the building schema catches the rest.
- **asyncua passes a certificate even for an anonymous session.** Its user manager gets
  the secure channel's certificate with every token, so "no certificate" does not mean
  anonymous. Decide by the token: with only anonymous and name-and-password tokens
  allowed, a session without a user name is anonymous.
- **asyncua's default permission ruleset lets anonymous sessions do nothing**, not even
  browse. A server that should be readable anonymously needs its own ruleset, and the
  per-point write rules belong in the write path, not in the ruleset.
- **`VariableAttributes.Value` takes a `Variant`, not a `DataValue`.** Given a
  `DataValue`, asyncua stores a variable of type DataValue and refuses every later
  write of a number as the wrong type.
- **A `.` in a browse path splits it.** In OPC UA's relative-path text a `.` is a
  path step, so `get_child('2:ET_L03_VAV_2.ZN-T')` finds nothing. Pass a
  `ua.QualifiedName` for a name with a dot in it, such as a flat-style tag.
- **asyncua's `TrustStore` refuses to load an empty folder**, and its X509 token check
  hands the user manager the certificate as DER bytes, not as an object.
- **asyncua answers every reference at once and has no browse paging.** Its
  `BrowseNext` is a stub, so the connector library pages a server's oversized answers
  itself (`lib/opcua/browse.cjs`, 200 a page behind a local cursor).
- **asyncua dropped status changes on items with a deadband.** A bad value is a
  `Variant` holding `None`, which its deadband check cannot subtract, and a status change
  at the same value counted as inside the band. The simulator replaces the check so a
  status change is always reported, as OPC UA Part 4 requires.
- **Hand mode takes a write and stores it.** Equipment in hand at its panel accepts a
  command and keeps the written value; what it ignores is acting on it (a blind in hand
  stays where it is). Test the outcome (the position), not the setpoint.

## Commands to collected devices (spec 040)

- **A point added and made a command in one save is not in the device's last birth.**
  A deployment carries each collected device to the revision's command points with the
  readings its last birth named, and the adapter announces the new reading only when it
  starts again on the revision. Devices therefore also follow at each birth from an
  adapter (`carryAfterBirth` in `domain/adapters`, after the runtime batch commits). Before that, a
  device on the new device type had no mapping for the new point and nothing to
  command.
- **That birth can arrive while the deployment's own carrying is still pending.** The
  adapter starts again within a second or two; the runtime may not have applied the
  device's new configuration yet, so the carry at the birth is refused ("Wait for the
  pending deployment to finish") and no other birth is coming. On the local stack this
  happened every time, and the devices never became commandable. A collected device is
  therefore carried once more when its deployment is applied
  (`device.applied.v1`); one that already follows is left alone.
- **Carrying devices moves them to a new generation, and automations bound to them are
  suspended** (`binding_changed`). Rebinding to the applied configuration and generation
  and activating again is what the editor's "pick the device again" does;
  `setup-twin-demo.mjs` does it for the twin demo's automations.
- **Rerunning an activation loop brings archived equipment back.** On a data source
  that keeps collecting, a candidate whose device was archived is free again and has no
  device, so "activate everything waiting" re-creates it as a new device under a new
  name. Activate only on a data source you have just made.
- **The integration SDK's `detail` is empty on a debug stack.** It reads at most 16 KB
  of a refused write's body, and a local stack with `APP_DEBUG` on adds a trace that is
  longer, so a 404 there has no `detail`. A release answers with the message alone.

## OPC UA client (node-opcua)

- **A client with no certificate manager writes to the home folder.** node-opcua makes
  a default client certificate under `~/Library/Preferences/node-opcua-default-nodejs`
  (or `~/.config` on Linux) for discovery and unencrypted sessions too. The connector
  library gives every client a store under the runtime's data folder or a temporary one.
- **A 64-bit integer is two numbers.** node-opcua decodes Int64 and UInt64 as `[high, low]`,
  both unsigned, and `Number()` of that is NaN: an energy counter previewed correctly and
  stored nothing. Read values through `plain` (`lib/opcua/value.cjs`). A `Variant` made
  with such a pair needs its `arrayType`, or the constructor throws.
- **`ObjectIds` is not exported by `node-opcua-client`** (`VariableIds` is). Compare
  standard nodes by number, as `lib/opcua/nodes.cjs` does for `FolderType` (61).
- **node-opcua cannot dial a bracketed IPv6 literal** (`opc.tcp://[::1]:4840` fails
  with `ENOTFOUND [::1]`), and `localhost` often resolves to `::1` first. The library
  dials the checked IPv4 address, or the name when there is only IPv6.
- **A subscription's keep-alive must fit inside the session timeout.** Publishing
  interval times keep-alive count beyond the session timeout makes node-opcua warn and
  sessions lapse; the library keeps keep-alives near 30 s and asks for a 10-minute
  session.
- **A user certificate's key goes in as key operations**, not a PEM: node-opcua-crypto
  wraps Node's key object as `{ hidden: KeyObject }` for `keyOperationsFromPrivateKey`.

- **"timeout was = 60000 ms" is not a timeout.** When a server closes the socket
  before answering Hello (asyncua at `max_connections` does this), node-opcua reports
  `ERROR in waiting for data on socket(timeout was = 60000 ms) hadErrortrue` within
  milliseconds. `classify` in `lib/opcua/session.cjs` drops the quoted setting before
  matching, or that refusal reads as `timeout`. A real one says `Timeout(A) in waiting`.
- **Every data source on a connection reports its own counts.** The runtime's
  `connection_status` comes from each data source with that source's points read and
  values; storing it as the connection's status made the numbers flip between data
  sources. `ConnectionStatus` keeps them per source (`status.sources`) and shows the sum.
- **A revision keeps the fingerprint it was saved with.** Each revision snapshots the
  connection, so accepting a renewed server certificate changed nothing until every
  data source was saved again; redeploying the same revision sent the old fingerprint.
  Deployment now takes the certificate accepted last for the revision's address.
- **The runtime's session is lent only to identical settings.** The manager browses
  through the tenant runtime (`POST /iot-os/opcua`) when its session's settings hash
  matches, including the secrets and ranges; a connection saved with a new password
  since the deploy opens the manager's own session, which a one-session server refuses
  until the data source is redeployed.
- **A connection failure is an answer, not an error.** The manager's `/opcua/*` routes
  answer HTTP 200 with `{ reason, message, fix }` when a server cannot be reached, so
  the API can pass the reason on as a 422 (or, for `test`, record it on the connection).
  Only bad requests are manager errors.
- **A point map's reading needs `unit` even when it has none.** The contract requires
  the key with `null` for booleans, states and text; leaving it out fails the schema
  with "Missing unit". `suggestReadings` always sets it.
- **Declared type is narrower than "the same kind of equipment".** The simulator's zone
  boxes declare three types (with reheat, cooling only, core), so similar-by-type finds
  8 of the 14; matching point names or a tag pattern finds all 14. A tag pattern counts
  a prefix only when it has at least half of the mapped points, or a unit that shares
  one tag (a CRAC's `T-SP`) would join.
- **A command's limits are not the parameter's validation.** The runtime validates every
  incoming reading against the profile's `validation` rule, so limits narrowed to
  20–24 °C there would mark a setpoint of 26 °C, set at the building, as an invalid
  reading. A command point's limits go on the device type as display hints (`min`,
  `max`, `options`) and are enforced when a command is prepared, against the deployed
  point map (spec 040).
- **A command in a point map is never an empty object.** `support/php` decodes `{}` to an
  empty list and encodes it again as `[]`, as stored maps have it, which fails the contract's `type: object`. The
  contract requires `state_key` in every command (the reading's own key by default), so
  a true or false command still has a member.
- **An older tenant runtime answers for the manager without knowing about writing.** The
  manager asks the organization's runtime to browse through its session
  (`POST /iot-os/opcua`). A runtime image built before spec 040 answers `/opcua/read`
  without `writable` and `/opcua/check` without having looked at command points.
  `saysNothingOfWriting` sets such an answer aside and the manager opens its own
  session; on a server that allows one session that fails until the data source is
  redeployed with the new image. Rebuild `iot-device-adapter-runtime` with the manager.
- **The simulator reports the same access to everyone.** `bms_server.py` sets
  `UserAccessLevel` to the point's `AccessLevel`, so the write check of a connection
  test says an identity may write a command point even when the server would answer
  `BadUserAccessDenied`. Only a real write proves it; the check is honest on servers
  that report per-user access.
- **A command carries its id only to a device collected through an adapter.** The
  runtime sets the Sparkplug payload's `uuid` to the command's id when the device's
  definition has an adapter binding, and leaves every other device command byte for
  byte as it was: firmware reads commands with its own reader, pinned by
  `contracts/sparkplug/fixtures/sdk/commands`. An adapter that gets a device command
  without an id answers nothing, and the command times out.
- **A deployment reads the connection's writing switches when it runs, not when it was
  asked for.** Two changes in quick succession found the second redeployment refused
  ("Wait for the current deployment") while the first had already read the old state:
  the adapter was left without the write sign-in although every switch was on.
  `redeployWrites` therefore queues `FollowWriteSwitches` for a data source
  that is being deployed.
- **A control on a collected point was disabled as stale most of the time.** The portal
  let a state count as current for 30 seconds, and a steady point is reported once every
  rhythm (five minutes by default). `building_writes.state_within_seconds` is two rhythms
  and 30 seconds, and the control uses it for a collected device.
- **An adapter answers a command only for a device it has announced.** A data message
  for a device the platform has not seen born is rejected and costs the whole edge node
  a rebirth, so the publisher drops a command for a device outside its bindings or its
  births file instead of answering `not_found`.
- **The connector's simulator tests need a Python with `asyncua`.** Without one they
  skip locally and run in CI. `IOT_BMS_SIMULATOR_PYTHON` may name a script that runs
  Python inside the locally built `bms-simulator` image with the repository and the
  temporary folder mounted at the same paths, both ports published, and `--host 0.0.0.0
  --control-host 0.0.0.0` added; the tests then run against it unchanged.
- **`IOT_BUILDING_WRITES_ENABLED` reaches only the services `compose.adapters.yml` names**
  (`api`, `assistant-worker`, the `scheduler`, which sends the release of an override
  whose duration ended, and the `automation-worker`, which sends an automation's
  commands). Once a super administrator saves the switch in the admin app (spec 049) every
  process reads that value and the variable no longer matters. Until then, a worker
  without it reads the deployment's switch as off and refuses, which is the safe side; a
  worker that sends commands to collected devices needs it added there. The scheduler
  without it would mark every due override as not released and raise an alert for each;
  the automation worker without it refused every automation's command as "turned off for
  this platform" while people's commands from the API went through (found in spec 040's
  automation check). In the development stack the scheduler also needs the runtime's
  address and token, which `compose.devices.yml` gives it.
- **An alert that is not an automation's is not therefore an offline alert.**
  The device directory took every open alert whose kind was not `workflow`,
  so the first other kind (`override_unreleased`, spec 040) would have shown its device
  as offline there. It now names the connectivity kinds
  (`openAlert` in `domain/devices/index.go`); a new kind is added there only if it means "not heard from".
- **An override is opened by an observed command, never by a sent one**, and the list
  closes one whose point reads automatic again. It compares the reading's receipt time
  with the override's last change, both on the platform's clock, because the time a
  building's server stamps on a value is its own.
- **The integration journal keeps one event per resource and type.** `integration_events`
  is unique on `(resource_uuid, type)`, so `command.status.v1`, which a command reaches
  several times, names each status as its own resource (a UUIDv5 of the command and the
  status); the command's own UUID is in `data.command_uuid`.
- **A command that waits must wait on the application's clock.** `overrides:release`
  compared an override's due time (the application's clock) with the machine's: under a test's
  frozen clock, once the real day passed the frozen one, the due time was "inside the
  wait" yet never due, and the suite spun forever (12-01). It now uses `date.Now(ctx)` for
  both and stops when waiting did not bring the clock to the due time.
- **Libraries do not agree on what an address is.** Some read `010.0.0.0/8` and
  `fe80::1%eth0` as addresses; `parseRange` (`domain/administration/platformadapters.go`)
  refuses both. IPv4-mapped IPv6 addresses are a second trap: the adapter service reads
  `::ffff:127.0.0.1` as IPv4 but `::ffff:7f00:1` as IPv6. `::ffff:0:0/96` is never
  reachable in both the API and the adapter service.
- **The portal's browser tests take `127.0.0.1:8001` over while they run.** Playwright in
  `apps/portal` listens there, in front of the development API that Docker publishes on every
  address, so a script against `127.0.0.1:8001` gets `other side closed` with nothing in the
  API's log. Another worktree's run does the same. Use `http://[::1]:8001`;
  `lsof -nP -iTCP:8001 -sTCP:LISTEN` shows who listens.
- **`gpt-5.4-mini` does not reason unless asked.** Left out, `reasoning.effort` is `none`, and the general assistant then gave the latest value as an average and said that
  there was no history without looking. Every agent sends `low`
  ([research R13](../../specs/045-unified-assistant/research.md)).
- **Claude's text between two tool calls does not arrive.** On Sonnet 5.5 and Opus 5.5 it
  comes back as a [progress update](https://platform.claude.com/docs/en/build-with-claude/thinking/progress-updates),
  a thinking block that is empty by default. An answer written before a last call
  (`record_unmet`, `offer_tour`) was lost, and people got only "I've also drafted a feature
  request". Text before the first call does arrive, so notes to itself appeared in answers.
  Tell the model that only what follows its last tool is shown, say it again in the results
  of tools that tend to come last, and do not rely on it
  ([assistant](../features/assistant.md)). `gpt-5.4-mini` did neither, so check each
  provider the platform offers ([research R13](../../specs/045-unified-assistant/research.md)).
- **Claude refuses its own thinking once the instructions change.** From Sonnet 5.5 and Opus
  5.5 a thinking block is valid only under the instructions, tools and earlier messages it
  was written under; otherwise the whole request gets a 400, "Invalid `signature` in
  `thinking` block". A reply that goes on after an approval is given new instructions, as
  they tell of the workspace, so `withoutThinking` leaves those blocks out. The scripted
  Claude of the feature tests refuses them the same way.
- **Do not give a model an example figure it could repeat.** The assistant's instructions
  said to write an age as "42 days ago", and an answer then called a reading of three days
  ago "42 days old". Give the value in words with the result instead (`agesIn`).
