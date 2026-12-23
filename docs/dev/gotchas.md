# Gotchas

Things that have cost time before. Add to this list when something surprises you.

## Data and API contracts

- **Validated wildcard arrays come back reordered.** `Validator::validate()` rebuilds
  `fixtures.*.topic`, `fixtures.*.payload`… rule by rule, so items that have the first
  rule's key come first: samples `[no topic, topic, topic]` came back keyed `1, 2, 0` and
  were stored as a JSON object, which the adapter runtime refuses to test. Adapter
  fixtures go through `FixtureList` (cast and `normalize`); restore the input order
  (`ksort` then `array_values`) wherever a validated list is stored or sent on.
- **A migration cannot create an extension in a release.** The release's application
  role (`iot_api`) has no `CREATE` on the database, so `CREATE EXTENSION` in a
  migration passes locally and in CI (superuser) and fails on a deployed host. Spec
  009's `pg_trgm` stopped the first deploy of its release this way. Add the
  extension to `deploy/release/init-db.sql` and to the superuser step in
  `manage.py deploy`, which runs before the migrations. A schema is the same (spec
  041's `api_go`), and `CREATE SCHEMA IF NOT EXISTS` still fails without the right
  when the schema exists: check `pg_namespace` first in the migration.
- **A development stack hides what a release forbids.** Faults of the Go build
  showed only with a deployment's settings (12-15). The framework answers 400 to any host
  but `APP_URL`'s once `APP_ENV` is not local, while the runtime calls the API by its
  service name. And PHP's claim of the database reads tables the Go role owns: PHP is a
  superuser in development and is not in a release, so the way back failed there only.
  A third: `TRUSTED_PROXIES` is set only in a release and the Go build did not read it,
  so every caller had the proxy's address: one sign-in limit for everybody, and `http`
  links. Compare the settings of `deploy/release/compose.yml` with what is read.
  A fourth: an external database's `pg_hba.conf` names each role, so it refused
  `iot_api_go`; a database on the same host accepts any role and hides it.
  Try such changes with `APP_ENV=staging` and the roles of `deploy/release`.
- **PHP's mail escapes a link's `"` and `|` by its libxml's version.** The shipped image
  writes `%22` and `%7C`, CI's PHP leaves them, as the Go build does. So
  `TestNotificationMailsRenderAsInPHP` fails on a machine with an older libxml. No link
  the platform sends has either.
- **A rename breaks the deployment's own release checks.** `ship.py` counts key
  tables before and after, and a deployment's `checks.json` names tables and
  columns. When a migration renames one (spec 009: `sites` → `legacy_sites`,
  `integration_applications.site_uuids` → `entity_uuids`), list the old table
  under `may_change` for that release and fix the deployment's `checks.json`.
- **A person's token does not open the portal API.** People reach `/api/v1` by Sanctum
  session; the `User` model's `HasApiTokens` is Passport's, for agents on `/mcp` only
  (spec 004). `$user->createToken()` needs a Passport personal access client and gives
  a token the portal API answers `401`. Scripts sign in by session instead, as
  `tooling/lib/portal-session.mjs` does.
- **Users have no UUID.** The `users` table has no `uuid` column. Every API
  endpoint identifies users by integer id (`acknowledged_by`, `recipient_ids`,
  `created_by`, alert `assignee`, admin and organization member routes), so new
  user references in API contracts use `user_id`. See
  [ADR-013](../adr/ADR-013-integer-user-ids.md).
- **Eloquent timestamps keep whole seconds.** Laravel writes `Y-m-d H:i:s` on
  PostgreSQL too, so two writes in the same second tie. Comparing a "last read"
  time with a "last activity" time misses activity in the second someone read;
  support tickets count activity with sequence numbers instead
  ([support](../features/support.md#history)).
- **`create()` silently drops attributes outside `#[Fillable]`.** `User` does not
  list `email_verified_at`, so `User::query()->create([..., 'email_verified_at' => now()])`
  saves an unverified account without any error, and unverified members can never
  be chosen as alert recipients. Use `forceCreate` or `forceFill` for attributes
  that are deliberately not fillable. Seeders are unaffected: `db:seed` unguards
  models.
- **`User`'s `#[Fillable]` includes `is_super_admin`.** `User::create($request->all())`
  or `fill($request->validated())` with a request that can carry extra keys would let
  a caller make themselves a super administrator. Code that creates people from
  public input (self sign-up, spec 035) sets each attribute with `forceFill` from
  known values, never from the request array.
- **A malformed uuid in a `where('uuid', …)` is a 500 on PostgreSQL.** A uuid column
  rejects a non-uuid string (`22P02`) where SQLite simply finds nothing. Check
  `Str::isUuid()` before querying with a value from a session, cookie or payload.
- **PHP reads a multipart body only on POST.** A `PUT` or `PATCH` with
  `multipart/form-data` reaches Laravel with no fields and no files, while a feature
  test passes because the test client builds the request itself. Routes that take an
  upload are `POST` (brand images and organization logos, spec 036).
- **A resource of a model saved in the same request answers 201.** `JsonResource`
  sets 201 when the model's `wasRecentlyCreated` is true, so a `PUT` whose first call
  creates the row answers 201 once and 200 afterwards, and the contract check fails on
  the 201. `Brands::save` clears the flag after the first save.
- **PHPUnit runs on SQLite.** [`apps/api/phpunit.xml`](../../apps/api/phpunit.xml)
  forces an in-memory SQLite database. SQLite never raises Postgres's `22P02`
  invalid-UUID error, so a malformed id that would be a 500 on Postgres passes in
  tests. Assert on the query log, or test against Postgres, when UUID parsing
  matters.
- **Under an AI agent, PHPUnit prints one line of JSON.** `laravel/pao` detects the
  agent and replaces PHPUnit's output with a pass/fail summary, which hides
  deprecations and warnings even with `--display-deprecations`. Set `PAO_DISABLE=1`
  to see PHPUnit's own output.
- **`status()` and `run()` are final on PHPUnit's `TestCase`.** A private helper with
  either name in a test class is a fatal error before any test runs; name helpers for
  what they build (`statusEvent()`, `startRun()`).
- **Creating an `Organization` creates a billing account.** Every organization
  belongs to exactly one billing account (spec 023), so the model's `creating` hook
  makes one named after it unless `billing_account_id` is set, and `created` opens
  its assignment. Tests that need organizations on one account use
  `Organization::factory()->forBillingAccount($account)`. Quiet saves
  (`saveQuietly`, `WithoutModelEvents` in `DatabaseSeeder`) skip the hook, so
  `OrganizationSeeder` sets the account and assignment itself.
- **A billing account's organization limit is an allowance, not a column.** Since
  ADR-035 it is the `organizations` allowance: an override, else the account's plan,
  else `config('billing.defaults.organizations')` (1). Read it with
  `Allowances::value($account, AllowanceKind::Organizations)`, where `null` is unlimited.
  `BillingAccountFactory::limit(n)` writes an override, so a test's limit survives any
  plan it is given.
- **Putting an account on a plan that sets retention can need a retention
  confirmation.** Without a plan, organizations use the platform default (400 days
  unless set), so a plan with `retention_days` 90 shortens them: the API answers 409
  `retention` until `confirm_retention: true`, and writes 30-day floors. Tests that
  assign such a plan in setup must confirm it. Organization creation with `plan_uuid`
  confirms by itself, since a new account has no history.
- **PostgreSQL refuses to drop a table that later tables reference.** A test that
  reruns an old migration's `down()` and `up()` (as `BillingAccountBackfillTest`
  does for spec 023) must first roll back the later migrations whose foreign keys
  point at its tables, then reapply them. SQLite drops the table anyway, so only the
  PostgreSQL job fails. The billing usage migration points at billing accounts and
  plan assignments, so tests rerunning those roll it back first.
- **Two history reads of different ranges don't share bucket edges.** The runtime's
  aggregate history picks its bucket width from the range and `max_points`, after
  clipping to the retention it is given, so a moved device's read and its
  predecessor's (spec 031) would bucket differently. Pass one `bucket_seconds` to both
  (`EarlierReadings::bucketSeconds`). Validated query parameters are strings: cast
  `limit`, `page_size` and `max_points` before arithmetic or typed calls.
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
- **A test that forks must not let the child close the parent's connection.** A
  `pcntl_fork` child inherits the parent's open database sockets; its exit runs PDO's
  destructor, which ends the parent's session mid-test. The `ForksProcesses` test trait
  (`tests/Feature/Domain/Billing`) gives each child a connection of its own (`DB::setDefaultConnection` to a new name, never
  `DB::purge()` of an inherited one), writes its result to a file and ends with
  `posix_kill(getmypid(), SIGKILL)`. The rows the children read must be committed
  through another connection, since `RefreshDatabase` keeps the default one in a
  transaction they cannot see.
- **On SQLite, changing a column rebuilds the table, and the rebuild clears
  set-null keys that point at it.** Inside a migration's transaction foreign keys stay
  on, so dropping the old table fires `ON DELETE SET NULL` in every child table.
  The billing accounts migration makes `organizations.billing_account_id` required
  before it creates `billing_account_assignments` for that reason. Production runs
  PostgreSQL, but `contract:export` and the local suite migrate SQLite.
- **Test requests lose a trailing `/`, even inside the query string.** Laravel's
  test client trims `/` from the end of the whole URL, so `getJson('…/search?q=line2/')`
  sends `q=line2`. Put another parameter after such a value (`?q=line2/&page=1`).
- **`assertThrows` with a closure needs a `bool` back.** Laravel calls the closure
  with the exception and treats its return value as the verdict, so
  `fn (HttpException $e) => $this->assertSame(409, $e->getStatusCode())` fails with
  "exception … was not thrown" even when it was. Return the comparison instead:
  `fn (HttpException $e): bool => $e->getStatusCode() === 409`.
- **Laravel rewrites JSON request bodies.** The default global `TrimStrings` and
  `ConvertEmptyStringsToNull` middleware also clean JSON, so a posted `unit: ""`
  arrives as `null` and `"Alarm "` as `"Alarm"`, in `$request->validate()` and
  `$request->json()` alike. When a payload must round-trip byte for byte (the
  automation assistant stores the editor's draft and the portal compares it with
  its own), validate `json_decode($request->getContent(), true)` instead.
- **Laravel's notifications stub stores `data` as text.** `make:notifications-table`
  writes `$table->text('data')`, and PostgreSQL cannot run JSON path queries
  (`where('data->organization_uuid', …)`) on text. The bell's migration makes it
  `jsonb` ([spec 022](../../specs/022-alert-bell/plan.md)).
- **A notification with a preset id goes to one notifiable.** Laravel keeps an id set
  in the constructor for every notifiable, so `Notification::send($users, $one)` with
  `AlertTransitionNotification` (UUIDv7 id) collides on the primary key. Create one
  instance per person, as `AlertProjector` does.
- **A queued notification cannot have a `$connection` property.** `Queueable` declares
  `$connection` (the queue connection), so a constructor-promoted `string $connection`
  is a fatal composition error the first time the class loads. Name it for what it is
  (`$connectionName`).
- **`contract:export` writes two files.** `contracts/openapi/unlisted-routes.json`
  lists every route outside the public contract (`api/internal/*`, the health routes,
  OAuth, MCP), and CI's `--check` fails when it is stale, so adding, renaming or
  re-grouping such a route needs an export too. It records the middleware a route
  declares, not a controller's own: the payment provider's webhook controller adds its
  signature check only when a secret is configured, and the file must be the same on
  every machine. For the same reason it leaves out the route Laravel Boost adds on a
  developer's machine (`_boost/browser-logs`); a new development tool that registers
  a route goes in `UnlistedRoutes::DEVELOPMENT_PREFIXES`.
- **Never edit `contracts/openapi/openapi.json` by hand.** It is generated by
  `cd apps/api && php artisan contract:export`; CI's `contract:export --check` fails on
  any byte that a fresh export would not write. Change the code or a supplement in
  `contracts/openapi/supplements/` and export again
  ([API surface](../reference/api.md#contract)). Data files can change it too: the
  target ids in `firmware/starters/targets.json` are the firmware-kit and starter request
  enums, so a new target needs an export, and `./taskw lint` does not catch it.
- **Generator pins change the contract.** `dedoc/scramble` is pinned exactly because a
  new version infers differently and rewrites `openapi.json`. Upgrade it in a pull
  request of its own that contains only the upgrade and the re-export.
- **The export migrates its own database.** Scramble reads column types from the
  schema, so `contract:export` migrates a temporary SQLite database in a child process
  and never touches yours. It refuses to run with cached configuration
  (`php artisan config:clear`). Run one export per process: a second export in the same
  PHP process can lose parameters Scramble inferred from method calls.
- **A new operation's response must be fully typed.** `contract:check` refuses open
  schemas on operations that are not in `pending-schemas.json`, and Scramble types
  `$collection->map(fn ($x) => [...])->values()` in a resource as `string` or `{}`. Move
  the mapping into a private method with a `@return list<array{...}>` docblock and cast
  `getKey()` (`(int)`), as `PlatformUserResource` does. Statuses from `abort_unless` are
  not inferred; add them to the domain's supplement.
- **PostgreSQL and SQLite serialise some values differently** (decimals, JSON key
  order, booleans read back from raw queries). CI runs the suite on PostgreSQL and is
  authoritative; describe what PostgreSQL returns in the contract, and check a
  surprising local result against PostgreSQL before changing a schema. `jsonb` stores
  object keys shortest first, so compare a decoded object with `assertEquals`, not
  `assertSame`, which also compares key order (spec 024's tests failed only in CI).
  To run tests on PostgreSQL locally, start a throwaway `timescale/timescaledb` container
  and pass `DB_CONNECTION=pgsql` with a database whose name ends in `_test`.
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
- **opis/json-schema is not standard by default.** Its plain `Validator` enables
  opis extensions: `default` fills in data, so `required` silently skips any property
  that has a default, and a `$ref` containing `{...}` is a URI template. Validate
  contract data with `CompliantValidator` (as the API response checks in
  `apps/api/tests/Support/Contract` do), and percent-encode `{` and `}` in JSON
  pointers into OpenAPI paths.
- **The runtime re-encodes device definitions.** `devices.Definition` and
  `devices.Mapping` use `omitempty`, so a definition the runtime sends on (the
  internal telemetry message) drops a null `ingress_conversion`, and Go reads an
  absent `conversion_mode` as `profile`. Write a contract for what each producer
  actually sends: configuration v2 makes both mapping fields optional for this
  reason, and the GPS demo seeder's configurations omit both.
- **`last_seen_at` means a packet arrived from the device.** The portal's freshness,
  the agents' `last_reading` check and `find_devices` all read it. A presence change
  that comes from the runtime's broker connection (restart, deploy, broker outage)
  must not set it: the runtime omits `last_seen_at` from that `device.presence.v1`,
  and `RuntimeController` keeps the stored value. Until 2026-10 it sent the current
  time, so every device on a connection looked freshly seen after each deploy.
- **A rejected Sparkplug packet is one edge node's problem.** `sparkplug.Engine.Accept`
  drops only that edge node's session (sequence gap, bad alias, metric or datatype)
  or one device's (data before its DBIRTH), so the runtime's `rejectedPresence`
  reports unknown for those sources alone, once per device rather than once per
  packet while the edge waits for its rebirth. `connection.presence.v1` makes every
  gateway and candidate on the connection unknown in Laravel; send it only when the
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

- **`User` holds Passport tokens, not Sanctum's.** Passport and Sanctum both define a
  `HasApiTokens` trait with incompatible signatures, so a model can use only one,
  even through a subclass. People hold agent tokens (Passport). Portal sessions and
  integration application tokens still go through Sanctum. In tests, sign people in
  with `actingAs()`, because `$user->createToken()` now needs a Passport
  personal-access client.
- **Every auth guard gets seeded permissions.** `PermissionSeeder` creates each
  permission for every guard in `config('auth.guards')`, including Sanctum's runtime
  `sanctum` guard. A new guard that carries no roles must be excluded there, as the
  agent guard `mcp` is.
- **PostgreSQL `jsonb` reorders object keys.** It stores keys shortest first, so
  `{"critical":…,"warning":…,"info":…,"recovery":…}` comes back as
  `info, warning, critical, recovery`. Code that returns a JSON column as an API object
  with a fixed order (push levels) rebuilds it in that order
  (`Preferences::push()`); `json` columns keep the text as written.
- **`Http::fake()` keeps the first stub that matches.** Calling it again with another
  status for the same URL pattern changes nothing. Tests that vary a push service's
  answer register one stub that reads a property (`Tests\Support\PushFixtures::fakePushService`).
  The recorder's Ask Help replies first recorded every job against the first job's
  fake provider: a section that fakes again within one application swaps in a fresh
  client first (`Http::swap(new HttpFactory(app('events')))`).
- **JSON test requests send no cookies unless `withCredentials()`.** `postJson()` and
  friends drop `withCookie()` values otherwise, so a "stateful" test request starts a
  new session each time while an in-memory guard keeps the person signed in, and code
  that compares session ids (push devices on sign-out) looks broken. `withHeaders()` and
  `withCredentials()` also stay on for the rest of the test.
- **Laravel's remember token is one per user.** `users.remember_token` holds one value
  and `SessionGuard::logout()` cycles it, so Laravel's "remember me" cannot keep two
  browsers signed in on their own or end one alone: signing out on a laptop would end
  the phone's too. **Keep me signed in** uses `kept_sign_ins` and the `iot_kept` cookie
  instead ([access](../features/access.md#keep-me-signed-in)); never pass `remember` to
  `Auth::attempt()`.
- **Middleware appended to the `api` group runs after `auth:sanctum` unless it is in
  the priority list.** The router sorts a route's middleware by
  `$middlewarePriority`, which moves `Authenticate` ahead of `SubstituteBindings` and
  so ahead of anything appended after it. `ResumeKeptSignIn` is therefore also
  prepended to the priority list before `AuthenticatesRequests` in
  `bootstrap/app.php`; check the order with `Route::gatherRouteMiddleware()`.
  The same sort puts `throttle` ahead of middleware listed before it: the passkey
  routes list `EnsurePasskeysAvailable` first, yet their `404` still counts a try and
  carries the limit's headers.
- **A relation without `orderBy` lists rows in whatever order PostgreSQL finds them.**
  An update writes a new row version, so after a rename the renamed row can move to
  the end of a `belongsToMany` list. `User::organizations()` now orders by name, then
  id; give any list a person sees an explicit order, or tests pass only until the
  first update.
- **`getJson()` and `postJson()` send no cookies unless `withCredentials()`.** Cookies
  set with `withCookie()` reach only non-JSON requests by default. The test app also
  keeps auth guards, the session store and queued cookies between requests in one
  test: to act as a browser that lost its session, call `Auth::forgetGuards()`,
  `flushSession()` and `Cookie::flushQueuedCookies()` (`KeptSignInTest::loseSession`).
- **`withToken()` sticks for the rest of a test.** It sets a default header, so a later
  request made with `actingAs()` still sends the old bearer token. Call
  `withoutToken()` when switching from a token to a session within one test.
- **Laravel AI sends provider options verbatim.** An agent's `providerOptions()` is
  merged into the request body of whichever provider runs it, so OpenAI's `store`,
  `reasoning` or `parallel_tool_calls` make an Anthropic request fail. Return each
  provider's own options through `AssistantProvider::options()` (spec 010).
- **Audit events go through `ActivityLog::record()`** (spec 024, ADR-028), into
  `activity_log`; `device_audit_events` is gone. Query `event`, `subject_uuid`,
  `causer_id` and `properties` (not `action`, `resource_uuid`, `actor_id`, `details`).
  Pass the actor explicitly: the package would otherwise attribute a runtime callback
  or job to whoever is signed in, so the recorder never lets it guess. `causer_id` has
  no foreign key, so deleting a user keeps their events.
- **A free-form object in a response fails `contract:check` (G3)** as an open schema.
  The activity feed returns details as a list of `{key, value}` text pairs instead, and
  its 200 body is described by hand in `contracts/openapi/supplements/activity.yaml`
  because Scramble reads values taken from a DTO's array properties as strings.
- **A resource value from a method call is exported as a string.** Scramble could not
  infer `'certificate_expiring' => $addresses->certificateExpiring($address)` and wrote
  `string`, so every test that read the resource failed G4 only after the next
  `contract:export`. Give such a member a `@var` docblock (`@var bool`).
- **Scramble reads `array:<keys>` as every key required.** Laravel's `array:a,b` only
  limits which keys an array may have, but the export lists all of them under
  `required`, so a request that leaves one out breaks the published schema. Where the
  keys are optional, use `array` with `App\Support\Validation\OnlyKeys`, as
  `PlanAllowanceRules` and `StoreOrganizationRequest` do. Two traps come with it:
  - `validated()` rebuilds a plain `array` parent from its child keys, so an empty one
    (`{}`) disappears. Where empty means something, such as a plan's complete set of
    allowances, put it back (`PlanAllowanceRules::keepEmpty`).
  - Rules that depend on the route (an override's bounds by kind) export as nonsense
    (`minimum: 0, maximum: 0`), because the export reads `rules()` without a route.
    Keep `rules()` literal and check the rest in `after()`.

  Only responses are checked against the contract, so add a test that validates a
  request body against its schema (`ContractDocument::validate`).
- **A deployment's `status` is never `applied`.** `automation_deployments.status` is
  `pending`, `succeeded` or `failed`; `applied` belongs to the workflow's and the
  device's `deployment_status`. Many test fixtures still seed deployments with
  `'status' => 'applied'`, which a real one never has, so a query that filters on it
  passes its tests and finds nothing on a real database (the integration location
  bindings did until this was fixed). Seed `succeeded` in new tests.
- **Switching people inside one feature test keeps the first one on `sanctum`.** The
  test application lives for the whole test, and Sanctum's request guard caches the
  user it resolved. After `actingAs($first, 'web')`, a later `actingAs($second, 'web')`
  sets the session guard, but routes behind `auth:sanctum` still see `$first` as
  `$request->user()`. Sanctum's session hash check can also sign the second person out
  (`401`). Before a request as someone else, call `$this->flushSession()` and
  `$this->app['auth']->forgetGuards()`, as the `as()` helper in `RequireTwoStepTest`
  does. In production every request gets a fresh guard.
- **A new automation step draws no alert limit until `DeploymentGraph` learns it.**
  The alert limits a dashboard draws are read from the stored graph by
  `App\Domain\Automation\Services\DeploymentGraph`, a second reading of what the Go
  evaluator does. It gives up on any step type it does not list, so a new step is
  safe but silent. To make limits pass through it, add the case to
  `contracts/rules/v2/alert-limits.fixture.json` first: the PHP test must return the
  case's limits and, where the case has a `probe`, the Go test runs the evaluator at
  and beside each limit. The unit table in `DeploymentGraph` is a copy of the
  runtime's `convert`; the `converted` cases fail if they drift.
- **`contract:export` before a new endpoint's tests pass.** Feature tests check each
  response against `contracts/openapi/openapi.json`, so a test of a route that is not
  exported yet fails with "the operation is not in the contract".
- **An automation's alert is recorded by `automation-worker`, not `api`.** The runtime
  posts the intent to the API, but `AutomationWorker` runs `DagActions::tick`, which
  calls `AlertProjector`. Rebuild that worker to see a change to how alerts are
  recorded.
- **An execution snapshot names its devices in one of two shapes.** A geofence rule's
  `automation_deployments.definition` has one `binding`; an automation built in the
  editor (`automation-workflow.v2`) has a `bindings` list, whose first entry can be a
  device it only commands. A query on `definition->binding->device_uuid` alone finds no
  automation, which hid every automation alert from integration applications. Read the
  devices through `DeploymentGraph::readDeviceUuids()`, an alert's `devices()` or
  `AlertQuery::device()`.

## Scheduled tasks

- **A killed scheduled task kept its overlap lock for a day.** `withoutOverlapping()`
  with no argument holds its lock for 24 hours, and a run the kernel kills (out of
  memory) or a restart cuts short never releases it. On the pilot the scheduler's
  128 MiB limit killed nearly every daily task, so each ran at most once a day and
  `branding:check-addresses`, due every two minutes, also ran once a day: a custom
  domain whose record was in place stayed waiting (12-04). Give every lock a lapse
  inside the task's interval (`ScheduleLocksTest`), and see
  [the scheduler](../ops/release.md#the-scheduler) for its memory.

## Billing

- **An allowance override has no key of its own.** `AllowanceOverride` sets
  `$primaryKey = null`, so saving a model, or `updateOrCreate` on a row that exists,
  writes `where billing_account_id = ?` and changes every kind of the account. Write
  one with `upsert` on `billing_account_id, kind`, as `Allowances::override` does.
- **Issued invoices and credit notes never change.** `Invoice` and `CreditNote` refuse
  writes in `updating` once issued, except an invoice's `payment_status`. A correction is
  a credit note; what is still owed is derived (`Invoice::outstanding()`), never stored.
- **Money is integers in minor units.** Never store or compute amounts as floats; use
  `Billing\Support\Money` (half-up division, two-decimal display). Prices change only
  from the first day of a month, so tests set them while time is in the month before.
- **Draft from the locked account row.** A caller's `BillingAccount` model can hold an
  old tax rate; the drafter re-reads the row under its lock before computing tax.
- **`BillingAccount` uses Cashier's `Billable`, whose names clash with ours.** Our
  `invoices()` relation hides Cashier's Stripe invoice list, and `charge()` and
  `taxRates()` are Cashier's. Use `Payments` for card work, never Cashier's invoice,
  subscription or charge helpers, which expect tables we do not create.
- **Cashier needs PHP's `bcmath`.** Its `moneyphp/money` dependency requires the
  extension, so `composer install` fails in an image or CI job without it. Both API
  Dockerfiles and every `setup-php` step install it; add it to any new one.
- **Stripe's fake HTTP client sees encoded parameters.** stripe-php turns booleans
  into `'true'` and `'false'` before the client gets them, so `FakeStripe` assertions
  compare strings. `Cashier::stripe()` makes a new client each call; the fake is
  installed on `Stripe\ApiRequestor` and must be removed in `tearDown`.
- **Stripe test keys live only in ignored files.** Put them in the main checkout's
  `.env` or a `.local/` env file the stack loads, never in the repository. Do not use
  the key the Stripe CLI keeps in its own config: it belongs to whatever account the
  CLI signed in to. `stripe listen` prints a fresh `whsec_…` each session, so update
  `STRIPE_WEBHOOK_SECRET` and rebuild when it changes ([card payments](../ops/billing-payments.md)).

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

- **The default cache is files inside each container.** The stack runs
  `CACHE_STORE=file`, so a value the API puts in the cache is not there for a queue
  worker, and the other way round; tests use `array` and never notice. The database
  store does not fix it alone: the cache prefix follows `APP_NAME`, which the api
  container sets and the worker containers do not, so the keys differ. State a request
  and a job share (a batch of activations, spec 038) goes in a table, or in
  `Cache::build([... 'driver' => 'database', 'prefix' => '<its own>'])`.
  The Go build keeps one cache table for every container, so it sets one prefix for all
  of them (`configure` in `apps/api-go/bootstrap/app.go`). With the framework's default,
  a batch of activations stayed "queued" for ever: the worker kept its results under
  another key than the API read (12-15). A test that runs a job and reads its answer in
  one process never sees it. The store is the other half: Laravel Go's default
  `CACHE_STORE` is `memory`, not Laravel's `database`. On the pilot (12-18) the release
  adapter worker set no `CACHE_STORE`, so under the Go build it kept a batch's progress
  in its own memory and the batch stayed "queued" again. The Go port now pins the
  database store as PHP's `ActivateSources` does, and every API worker in
  `deploy/release` names the API's store (`test_release.py` checks it).
- **The building simulator keeps its sign-in and certificates in a bind mount.**
  `compose.bms-simulator.yml` mounts `../../.local/devices`, relative to the compose
  files the stack was started with. Started from a worktree, its state lives in that
  worktree and goes when the worktree is removed: the server then has a new certificate
  and password. Start it with the main checkout's compose files (or an override that
  mounts the main `.local/devices`), then accept the new certificate and set the
  connection's password from `.local/devices/bms-simulator.json`.
- **A database belongs to one application.** The single row in `api_build` names the
  owner, `php` unless a Go build of the API has claimed it
  ([spec 041](../../specs/041-laravel-go-api/contracts/build.md), ADR-057). A PHP worker,
  scheduler or `artisan serve` started on a database the Go application owns logs
  `this database is claimed by go; run api:claim to change it` and exits, and `/up`,
  `/health/ready` and `/health/build` fail. `php artisan api:claim --status` prints the
  row; `php artisan api:claim` takes the database back, and refuses while the other
  application has a process seen in the last 30 seconds or queued work of its own.
  The check costs each long-running process one read every few seconds and one row in
  `operation_heartbeats` named `build:php:<role>@<host>`; `migrate` and every other
  one-off command run on any database.
- **Each build has its own queue.** PHP's jobs are in `public.jobs`, the Go build's in
  `api_go.jobs` (its search path puts `api_go` first, so its `jobs` is that table).
  Anything that empties or reads "the queue" has to name both: until 12-17,
  `deployment:quarantine-restore` deleted `public.jobs` only, so a checkpoint taken under
  Go kept its invoice charges and mail for the workers to send after a restore.
  `api_go.jobs` exists only once a Go build has migrated: check `to_regclass` first.
- **Change the build with `IOT_API_BUILD`, not by adding the overlay to `up` by hand.**
  `tooling/api-build` stops the other build and runs the claim first. A Go container
  started on a database PHP owns exits with the same line, and the other way round;
  that is the guard working, not a broken image. The Go services share one image
  tag of their own (`<project>-api-go`), so building them never replaces the PHP
  services' images.
- **A Go build refuses what it has not ported, routes outside the contract included.**
  Such an operation answers `501 not_available_in_this_build`. Since 12-15 none is left:
  the Go build serves every operation and runs a stack with devices, so a 501 there means
  an operation whose contract moved (the next point).
- **Go cancels a request when its sender leaves; PHP finishes it.** A page reloaded while
  a save was running stopped the save between its steps (12-15). `api.FinishWrites` takes
  the sender's cancellation off every request that is not a read, so a handler may do
  several steps in a row. Work a read starts and must finish needs
  `context.WithoutCancel` itself.
- **An operation is open on a Go build only while its hash matches.**
  `apps/api-go/conformance/ported.json` records each ported operation's contract hash;
  the pre-build step computes it again from `contracts/openapi/openapi.json` (and the
  contract files it refers to). Change an operation's contract in PHP and the next Go
  build closes it as `behind`, with no error anywhere: the progress report is where it
  shows. `GET /up` and `GET /health/build` are on the list too, so changing those
  routes' middleware in PHP closes the Go build's health check until the hash is
  refreshed (`node tooling/api-conformance.mjs --hash "GET /up"`).
- **The Go build's cross-origin answers are its own middleware.** The framework's
  `HandleCORS` with no settings answers `/api` with `Access-Control-Allow-Origin: *`,
  and a browser refuses that for a request with cookies: the portal showed "Try
  again" on a Go build whose tests all passed, because no test sent an `Origin` and
  looked at the answer. `apps/api-go/support/api/cors.go` reads `CORS_ALLOWED_ORIGINS`
  as `apps/api/config/cors.php` does, and every recorded example is now compared for
  those headers. Change the rules in both.
- **A Go test client is not a browser on another origin.** The framework's test
  client sends `Sec-Fetch-Site: same-origin`, which passes the CSRF check without a
  token. `tests.NewBrowser` sends `same-site`, as the portal's browser does; use it
  for anything a page calls.
- **The Go tests stop with "run tooling/api-go/prepare-test-db"** after a change to
  the PHP application's code, configuration, routes, migrations or seeders: the
  template database holds what the PHP application answers (the recorded examples)
  and carries a fingerprint of the files it was built from. It takes about ten
  seconds. Do not record a request to `GET /up` there: it writes a heartbeat, and the
  claim tests then see a PHP process that is still running. TimescaleDB keeps a worker connected to every database with the
  extension, and a database with a connection cannot be copied, so the template has
  its workers stopped and takes no connections; to look inside, connect to a test
  package's copy (`api_go_test_<hash>`).
- **A Go struct field named with a plural acronym does not scan its column.** The
  `db` package snake-cases field names, so `RoleIDs` looks for a column other than
  `role_ids` and stays empty without an error. Name the field plainly (`OfferedRoles`)
  and alias the column to match (`role_ids::text as offered_roles`).
- **A role the Go tests make must have the id PHP gave it.** The application's
  database role may not move a sequence; a test that needs `roles_id_seq` at the
  recorded value sets it through `tests.AdminURL`, outside its transaction.
- **A queued notification in the recorder leaves a job in the template.** A
  notification that sets its own connection (the welcome mail goes on `alerts`) is
  queued even with `QUEUE_CONNECTION=sync`, and the claim tests then see PHP's
  unfinished work. A recorder section that sends one deletes the jobs it made.
- **A recorder section's throttle counts outlive it.** Laravel keys `throttle:N,1` by the
  person alone, so every limit shares one counter in the `cache` table, and a section
  that moves `Carbon::setTestNow` leaves entries that a later section recording at an
  earlier time still sees (its `X-RateLimit-Remaining` comes out one or more short). A
  section that sends throttled requests deletes its people's `cache` rows when done,
  as `record/firmware-starters.php` does.
- **The recorder exits 0 when it throws.** Laravel's console exception handler takes
  an uncaught exception in `tooling/api-go/record-examples.php`, prints it and leaves
  the exit status at 0, so `prepare-test-db` only fails later with `schema
  "api_go_test" does not exist`. Run the recorder by hand on a freshly migrated and
  seeded scratch database to see the error (in zsh, pass the variables as an array:
  `env $vars` does not split a string). The template keeps what the recorder left:
  the Go tests start from the state after the last example, so a section that changes
  a person (a password reset) puts them back before the next.
- **The recorder's helpers are plain variables.** `$person`, `$organization` and the
  other cast helpers in `record-examples.php` are closures in one global scope, so a
  later top-level loop that reuses the name (`foreach (...) { $person = ...; }`) breaks
  every section after it with `Call to undefined function` (12-13, the MCP token loop).
  Name loop variables after what they hold.
- **A recorder section in its own file needs its own place in the template's
  fingerprint.** `prepare-test-db` rebuilds the template only when a file listed in
  `apps/api-go/tests/template/template.go` (`sources`) changed. A section `require`d
  from `record-examples.php` (`record-examples-geospatial.php`) was edited, the
  template said it was up to date and the Go test kept replaying the old answers
  (12-09). List the file there, or rebuild with `--force`.
- **A template recorded yesterday fails today's dates.** The recorded PHP answers keep
  the time they were made, so a run after midnight UTC differs by a day in retention
  deletion dates and by hours in consent code expiry (billing plans, billing changes,
  organization moves, consent; 12-20). Nothing changed in the code: rebuild with
  `prepare-test-db --force`.
- **CI starts the Go suite's server from files an earlier run kept.** Building the
  template takes about ten minutes, so `API (Go)` keeps the whole server's files in
  the Actions cache (`tooling/api-go/ci-database`), named by the template's
  fingerprint, the UTC day (the trap above) and the server's image. A run on `main`
  keeps the copy every pull request starts from; the nightly run, just after midnight
  UTC, builds the day's. So a pull request that changes the template's sources, and
  the first run of a UTC day, still take the ten minutes. If a kept copy is ever
  wrong, delete it (`gh cache list --key api-go-template`, `gh cache delete`) and the
  next run builds it again. A job that starts before midnight UTC and tests after it
  meets yesterday's answers: run it again.
- **Every application the recorder boots stays in memory.** Booting Laravel again in
  one PHP process keeps about 2 MB of the application before, even after
  `gc_collect_cycles()` and clearing Eloquent's and the facades' statics; thousands of
  requests then run out of PHP's default 128 MB (12-09). CI never saw it, because
  setup-php sets no memory limit. The recorder now flushes the application a request
  booted before it boots the next (about 0.4 MB is still kept per request) and sets no
  memory limit of its own: a fixed one lowers a machine whose limit is higher (Herd
  sets 8 GB). Never keep a request's application for later: it is empty
  once the next request boots.
- **A recorder example name is global, and a later one replaces it silently.**
  `alerts.setup`, `alerts.effects` and `workflows.effects` each belonged to an earlier
  section when a new section recorded the same name; the earlier tests then failed
  against the new section's answers (12-07). Grep the recorder for a prefix before
  using it. A section must also put back what its requests change for everyone after
  it: acknowledging an alert bumps `integration_streams.sequence`, so later journal
  tests saw sequence 5 where PHP recorded 1. A fixture whose id an answer shows (a
  deployment in the actions list) gets a fixed id, as the sequence has moved on by
  the time a test replays the set-up.
- **A recorder request at a set time in the past loses its own cookies.** Symfony's
  `Cookie::isCleared()` asks the real clock, so with Carbon travelled back (the support
  tickets section answers at fixed times) every fresh session cookie looked expired and
  the next request got 419. The recorder's browser compares a cookie's expiry with
  `now()` instead.
- **A Go route that another route's constraint refuses is still that route's.**
  `tickets/summary` sits beside `tickets/{ticket}`: the UUID constraint refused
  `summary` and the Go build answered 404 before trying the literal route. A path is
  refused as malformed only when no route takes it.
- **Laravel trims Unicode space, not just ASCII.** `TrimStrings` uses `Str::trim`,
  which strips every `\s` under `/u` plus `Str::INVISIBLE_CHARACTERS`; a title of
  `"\u{2003}ab"` is `"ab"` and fails `min:3`. The Go build's `input.Trimmed` does the
  same.
- **A Go handler that lifts the request limits is too late for the portal.** PHP takes
  a JSON body of any number of fields (`max_input_vars` counts forms only); Laravel
  Go allows 1000. On a request from the portal the session stack's CSRF check reads
  `_token` from the body before the handler runs, so a workflow draft over 1000 fields
  got 413 although its handler lifted the limit; replays with a token never showed
  it. A route that takes large documents carries `LargeJSON: true` in
  `apps/api-go/routes/api.go`, which lifts the field limit first.
- **The Go tests' memory session store cannot end other sessions.** Laravel Go's
  `DestroyOtherSessions` works only with a store that indexes sessions by person (the
  database store, as the stack runs). A test of "ends the person's other sign-ins"
  runs with `SESSION_DRIVER=database` (`tests.NewWithEnv`), or it passes on nothing.
- **Where a PHP refusal is made decides its headers, and the Go build has to say
  so.** Laravel renders an exception at the middleware that threw it, so an answer
  carries only what the middleware outside that point add. An unknown organization
  (route binding) and a second step owed are refused before the no-store rule, and
  keep `no-cache, private` for a signed-in person: in Go wrap such an answer in
  `api.Early`. A path that fails a route constraint (`whereUuid`) is no route at all
  in PHP, so it starts no session and sets no cookie: `routes.WellFormed` answers it
  before the API's middleware. The recorded examples compare both.
- **The Go build has no `array` mailer.** Laravel Go takes `smtp`, `log`, `ses`,
  `resend` or `failover` and refuses to start on anything else. The disposable Devices
  harness sends both builds' mail to its own SMTP server
  (`tooling/lib/delivery-sinks.mjs`) and reads what lands in the run's `mail` folder.
- **Removing a push browser signs that session out.** `DELETE
  /v1/notifications/push/devices/{device}` ends the sign-in it was turned on in (spec
  033, a lost phone), so a script that registered one from its own session removes it
  last.
- **Two recorder blocks with the same example name overwrite each other silently.**
  The recorder keeps examples in one array, so a second `notifications.effects` replaced
  the first and the count fell by one. Prefix a part's names with its area
  (`automations.notifications.*`) and watch the "recorded N examples" line.
- **A list and a page of the same thing can differ in PHP, and the port keeps the
  difference.** The device list loads a data source with six columns, so
  `candidate.adapter.source_name` is always null there, while the device's own page
  names OPC UA equipment. Record the PHP answer before porting a field from the code
  that writes it.
- **A Go test's settings come from `options.Env`, not `options.Config`.** The
  framework builds the application's services from `Env`; `tests.build` sets both
  from the same variables. Before pull request 3b only `Config` was set, so the
  services read the developer's environment, and only matching defaults hid it.
- **PHP passes another service's JSON on only after a round trip through arrays.**
  `{}` comes out as `[]`, `{"0":…,"1":…}` as a list, and large integers as floats.
  Use `support/php` `Decode`/`Encode` in Go wherever PHP returns
  `$response->json()`, or the answers differ.
- **`dashboards.defaults` is `json`, the other dashboard columns `jsonb`.** A `json`
  column gives back the text as written, keys twice and all, and PHP keeps the last
  value at the first place; `jsonb` has already sorted and merged it. Read both as
  text and decode them as PHP does.
- **An answer that holds "now" cannot match a recording.** List the field in the
  example's `moments` (recorder) and the replay checks it holds a time instead.
- **The API images' build context includes `apps/api/vendor`.** `.dockerignore` does
  not leave it out, so `COPY apps/api ./` after `composer install` puts a checkout's
  own vendor folder (with its dev packages) over the image's. CI builds from a clean
  checkout; a local image built for measuring installs afresh after the copy.
- **`docker run --env-file` cannot carry a value over several lines** (the Passport
  keys). Pass `-e NAME` and give docker the value in its own environment.
- **A container that reaches for the database as it starts needs the network first.**
  `docker run` then `docker network connect` is too late for the Go build, which exits
  when it cannot resolve `timescaledb`: `docker create`, connect, then `docker start`.
- **Go's HTTP client sends a GET again when a kept-alive connection drops with no
  answer.** A fake service that closes the connection to stand for "unreachable" is
  asked twice; `tests/runtime.go` refuses every try.
- **Comparing the two builds on a live stack needs still data.** While the Go build
  serves, no worker ingests runtime events, so `last_seen_at`, presence and "online"
  drift from what the PHP build shows minutes later. Compare with those set aside,
  or on the recorded examples.
- **Both applications have tables named `jobs`, `sessions`, `cache`, `failed_jobs` and
  `migrations`.** PHP's are in `public`, the Go application's in `api_go`, and the Go
  role's search path is `api_go, public`, so an unqualified `jobs` in Go code is the
  Go table. Name the schema when you mean PHP's (`public.jobs`). The search path is set
  twice on purpose: on the connection (`Database.Init`) and on the role
  (`tooling/api-go/role.sql`), because the framework's test connection
  (`laraveltest` with `RefreshDatabase`) ignores `Database.Init` and would otherwise
  try to create the housekeeping tables in `public`.
- **Laravel Go's `crypt.Encrypt` is not PHP's `encrypt()`.** PHP serializes the value
  before it encrypts it; Laravel Go writes JSON. A two-step secret or recovery codes
  sealed one way do not open the other. Use `php.Serialize` with
  `crypt.EncryptString` (as `domain/authentication/secrets.go` does) for anything
  the PHP application reads with `decrypt()`.
- **Laravel Go limits a JSON body as PHP limits a form.** The framework counts every
  JSON member and list item against `MaxInputVars` (1000) and takes a body of 2 MiB;
  PHP counts fields in forms only and takes a body up to `post_max_size` (26 MiB in
  `deploy/docker/api/uploads.ini`), refusing a larger one with Laravel's
  `ValidatePostSize` (413, `The POST data is too large.`) before authentication, on
  every route. The Go build does the same in `api.PostSize`, a global middleware that
  also lifts the body limit to 26 MiB; the field limit is lifted on routes marked
  `LargeJSON` (above). A release's nginx refuses a body over 20 MiB first, for both
  builds.
- **Laravel Go's validation does not answer as PHP's does.** It binds `"true"` into a
  `bool` (PHP's `boolean` refuses it), says "must be a list." for "must be an
  array.", stops at a field's type (one message where PHP gives two) and has no
  `required_without_all`, `required_if` or `prohibits`. Until the switch, validate
  ported operations with `support/rules`, written with PHP's rule strings
  ([research R11](../../specs/041-laravel-go-api/research.md#r11-matching-responses-exactly)).
- **A controller that returns another controller's response gets a stray 200 in the
  contract.** Scramble cannot see through `app(OtherController::class)->store(...)`,
  so it documents 200 beside the 201 the other controller sends, and the Go
  conformance report then wants a test that received 200. Have the inner method return
  the payload and the outer one send the status (`WorkflowController::store`).
- **An `auth:` guard runs before `throttle`, and then the throttle counts the person.**
  Laravel's middleware priority puts authentication ahead of `throttle:240,1`, so a
  partner route refuses a missing person's token with no rate-limit headers, and once
  `auth:partner` has made the person the request's user the limit counts that person,
  not the address. `AuthenticateApplication` is not an `auth:` guard: it runs after
  the throttle and the organization's binding, so the integration reads count by
  address (spec 041, Part 11d).
- **`apps/api-go` is outside `go.work`.** Run its `go` commands with `GOWORK=off`, and
  run `node tooling/api-go/prebuild.mjs` first: `internal/buildinfo/buildinfo.json` is
  ignored by git and nothing compiles without it. A stale one fails the schema check
  rather than the build, so run the step again after pulling a PHP migration.
  `./taskw lint` and `./taskw test` do not cover this module; CI's `API (Go)` job
  does. That job does not run for a change to the PHP application alone, so a
  migration or contract change that breaks the Go build shows in its nightly run.
- **`api-migrate` runs the migrations on a full `up`; the PHP API still migrates when
  it starts.** The one-shot service is the step both builds of the API share. The API
  container's own `migrate` then finds nothing to do, and is what keeps
  `up -d --build --no-deps api` applying a new migration.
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
- **The dev stack keeps sessions in files, so "sign out everywhere" is partial.** The
  `api` service runs `SESSION_DRIVER=file` (`compose.app.yml`); the release uses
  `database`. Ending a person's other sign-ins (password reset, turning two-step on
  or off, new recovery codes, a two-step reset) deletes their `sessions` rows, which
  only exist with the database driver. On the dev stack those changes end kept
  sign-ins but leave a plain session in another browser signed in. Check "the other
  browser is signed out" with a kept sign-in, or in a release-profile stack.
- **Passkeys belong to the front ends' domain, not the API's.** `laravel/passkeys`
  defaults the relying party ID to `APP_URL`'s host (`api.<domain>`), which browsers
  refuse on `app.<domain>`; `config/fortify.php` sets it from `PASSKEYS_RP_ID` (the
  release's `DOMAIN`), falling back to `FRONTEND_URL`'s host, and Fortify copies the
  block into `passkeys.*` when it registers. Set `fortify.passkeys`, not a
  `config/passkeys.php`, which Fortify overwrites. WebAuthn also refuses IP
  addresses, so open the dev stack and the passkey specs on `localhost`, never
  `127.0.0.1`.
- **Fortify's own replay key is the code alone.** Its provider caches a used code
  under the code, so two people with the same six digits in one window would refuse
  each other's code; `PerUserTwoFactorProvider` keys it by secret and code instead.
  Keep that binding when upgrading Fortify.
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
  `php artisan devices:reprovision-broker`; run it in the `api` container after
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
- **Rebuilding `api` signs everyone out.** The dev API uses the `file` session
  driver inside the container ([`compose.app.yml`](../../deploy/compose/compose.app.yml)).
  This is expected, not a regression.
- **The dev stack does not serve the API the way a release does.** Releases put
  nginx ([`nginx.release.conf`](../../deploy/docker/api/nginx.release.conf)) in
  front of PHP-FPM. Its dotfile rule (`location ~ /\.`) once returned 403 for
  `/.well-known/oauth-*`, so agents could not discover sign-in on the pilot,
  although every dev check passed. Paths the API must serve from a dot
  directory need their own `^~` location; `manage.py smoke` checks agent
  discovery when agents are on.
- **One event per request could not keep up with a 500-device gateway.** Until
  [ADR-031](../adr/ADR-031-batched-runtime-events.md) the runtime handed births, presence
  and device outcomes to the API one at a time (`devices-control-inbox`,
  `MaxAckPending(1)`): 22 to 43 per second on the dev API (`php artisan serve`), while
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
- **A fresh worktree has no `apps/api/vendor` and no `.env`.** Clone the main
  checkout's vendor directory (`cp -Rc`, never a symlink: Composer resolves
  `__DIR__` through the link and autoloads the main checkout's `app/`), then
  `composer dump-autoload`. Without `.env`, tests fail with "No application
  encryption key"; run with a throwaway key:
  `APP_KEY="base64:$(openssl rand -base64 32)" php artisan test --compact`.
  The main checkout's vendor can lag its own `composer.lock`; if `package:discover`
  fails with a missing class (such as `Laravel\Passport\Passport`), run
  `composer install` in the worktree.
- **`docker rm -f` keeps a container's anonymous volumes.** An image that declares
  a `VOLUME` (PostgreSQL, TimescaleDB) gets a new anonymous volume per container,
  and only `docker rm -v` removes it. The pilot restore drill left 2-3 GB per run
  until it passed `-v`. Before removing dangling volumes on a server, check that
  each one is a drill leftover (`PG_VERSION` in a volume no container uses).
- **A database dump names roles it does not create.** `pg_dump` writes owners and
  grants but no roles, and `pg_restore --exit-on-error` stops at the first one its
  target lacks. The first checkpoint taken after a Go build claimed the pilot's
  database failed its restore drill at `GRANT USAGE ON SCHEMA public TO iot_api_go`,
  and `manage.py restore` would have stopped at the same place on a new host, whose
  database has only the two roles of `init-db.sql`. The role stays in the dumps after
  the way back to PHP. Every restore now creates the roles of `DATABASE_ROLES` first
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
  kept them (`keeps_last_readings`, `DeviceConfigurationService::lastReport`).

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
  `manager.cjs` now provisions it only when the broker or password changes, and the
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
  of them and refused to save. `ProfileProposalService` now unwraps a one-item list
  of a parameter's settings and refuses longer ones with a message the model can act on.
- **Assistant tools get verbose search queries.** Models pass sentences such as "GPS
  asset tracker location stream profile with fields lat lon" to search actions;
  `OnboardingTools::find` matches any word and ranks by matches. Give each tool's
  description the exact argument shapes, and keep results small: the per-reply
  budget (`IOT_ASSISTANT_RUN_BUDGET_USD`, 0.25 by default) is spent on context.
- **In a release, reach the API at `http://api-web`, never `api:8000`.** The dev
  stack's `api` serves HTTP on 8000; the release's `api` is php-fpm and `api-web`
  (nginx) serves it on port 80. The release adapter overlay had copied the dev URLs,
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
  bindings, telemetry and Laravel's checks all compared against it. On the pilot, a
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
  Laravel the vendor's serial for a Sparkplug source. A tracker with one record in a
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
- **`page.request` is not the signed-in browser to Sanctum.** It shares the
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
  drifts: run `node tooling/test-profile-studio.mjs` after changing the studio.
  In a worktree, run `composer install` in `apps/api` first. A vendor copied from
  another checkout can lack a package, and every save then fails with a 500.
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
  the first tooltip open. Move away first (`page.mouse.move(0, 0, { steps: 5 })`) and
  expect no tooltip, as `gateway-firmware.spec.ts` and `onboarding-firmware.spec.ts` do.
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
  While the list's popover plays its exit animation, a click that re-renders the
  form (a radio that hides a field, say) makes React warn "flushSync was called from
  inside a lifecycle method", which fails specs that collect console errors. People
  cannot click that fast. Wait for the list to close first, as
  `apps/admin/e2e/billing-trials.spec.ts`'s `choose` does
  (`expect(page.getByRole("listbox")).toHaveCount(0)`).
- **A picker could close the next picker on a busy page.** Radix returns focus
  to a closed popover's trigger in a `setTimeout`, and the browser runs input
  before timers. When the next picker opened first, the late focus closed it
  (CI: "element was detached" on an option until the test timed out). The kit's
  `PopoverContent` now leaves focus where it is if it has moved on; the
  dashboards spec reproduces the race by delaying zero-delay timers.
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
  separator. `RunAssistant` builds the reply with `AssistantReply`, one paragraph per
  provider message, and leaves out a message that repeats an earlier one.
- **Show models the shape, not just the field names.** Given only field descriptions,
  models sent a parameter's `ingress_conversion` as a list three times and gave up.
  An example object in `ProfileKnowledge` fixed it.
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
- **libmagic versions disagree on CSV.** A source is taken when finfo's type matches its
  extension, and the type is stored. PHP 8.4's bundled libmagic calls a two-line
  `a,b\n1,2\n` CSV, but the `file` command of Debian bookworm (5.44) and trixie (5.46)
  calls it plain text, and macOS's (5.41) also misreads JSON. The Go build ports
  libmagic's JSON, CSV and text checks from PHP's copy (`support/finfo`) and asks
  `file` only for the rest. The test compares it with what PHP's finfo said about
  some 130 contents, recorded by `tooling/api-go/record/assistant-sources.php`.

## UI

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

## Installable portal

The portal is a progressive web app (spec 033,
[portal on phones](../features/portal-on-phones.md)).

- **The SPA fallback answers a missing `/sw.js` with HTML.** nginx's
  `try_files $uri $uri/ /index.html` serves `index.html` for any path, so a browser
  asking for a worker that isn't there gets HTML and keeps its old worker.
  `deploy/docker/portal/nginx.conf` gives `/sw.js` and `/manifest.webmanifest` their
  own `no-cache` locations with `try_files $uri =404`. The admin app keeps its own
  config without them.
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
- **A service worker can't register a rotated push subscription.** Sanctum's SPA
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
  `apps/api/resources/help` from the checkout. Main's CI reads them at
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
- **ZIP times have no time zone.** Phar writes each entry's DOS time as the server's
  UTC wall clock, and unzip tools read it as local time, so a starter unpacked west of
  UTC held files hours in the future. CMake then sees its inputs newer than the build
  and regenerates forever (`build.ninja still dirty after 100 tries` with `idf.py`).
  `FirmwareArchive` stamps every entry a day back, which is in the past in every zone.
- **Download endpoints share one throttle per person.** `throttle:10,1` keys on the user,
  not the route, so onboarding provisioning, connection kits, firmware starters,
  settings and kits all count against the same ten a minute. Feature tests that download
  many archives turn off `ThrottleRequests`; `StarterTest` checks the limit once.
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
- **`php artisan serve` is single-threaded per worker, and honours
  `PHP_CLI_SERVER_WORKERS` only with `--no-reload`.** An open telemetry stream
  (spec 030) holds its worker for up to an hour, so the development api image sets
  `PHP_CLI_SERVER_WORKERS=8` (`deploy/compose/compose.app.yml` and the api
  Dockerfile) and starts the server with `--no-reload`; without the flag Laravel
  warns once in the container log and starts a single server, and one `curl -N` on
  the stream then blocks every other request, including the portal's, until the
  stream ends. A relay notices a client that left only at its next write (the next
  reading or the 60 s keepalive), so a worker stays busy that long after the
  client's `curl` exits. The development server also hands a connection that arrives
  while another is being accepted to the same worker, so of ten streams opened at the
  same instant one or two wait until that worker's stream ends: open streams one at a
  time against `php artisan serve`, and measure capacity against the release's
  PHP-FPM pool, which gives each request an idle child (`docs/ops/release.md`).
- **The runtime's 10-second write deadline is lifted for the stream handler only.**
  `telemetryStreamHTTP` calls `http.NewResponseController(w).SetWriteDeadline(time.Time{})`;
  every other handler keeps the server's `WriteTimeout`. A new long-lived handler
  must do the same or its connection is cut after ten seconds, and `main.go` must keep
  the `BaseContext` tied to the signal context so the stream ends on shutdown before
  `runtime.Close()` runs.
- **Array union keeps the left side.** `$defaults + $overrides` in PHP keeps the
  default where both name the key, so a fixture helper written that way ignores its
  overrides and a header helper written that way never lets a test change `Accept`.
  Spread (`[...$defaults, ...$overrides]`) or `array_merge` when the override must win.
  JavaScript arrow functions have a cousin: a closure `use ($index)` and an arrow
  `fn () => $index` capture by value, so a scripted stream whose `eof` reads a counter
  it did not take by reference never ends.
- **pymodbus data blocks are 1-based.** `ModbusSequentialDataBlock.getValues` receives
  the register number plus one, so a block that starts at 0 answers every read one
  register late. `tooling/hardware/modbus_simulator.py` starts its block at 1.
- **Adapter installations end.** Since spec 031, archiving a device ends its open
  `device_installations` row (`ended_reason = archived`) and a move ends it as `moved`;
  only one installation per adapter source may be open (a partial unique index), and
  `AdapterCandidate::installation()` returns the open one. Code that counts every
  installation (`AdapterService::inUse`) still sees ended ones, so an adapter that ever
  fed a device can't be deleted. Deploy bindings send open installations only, so a
  source stops reaching an archived device at the adapter's next deploy.
- **Profile parameter UUIDs are global.** `profile_parameters.uuid` is unique across
  every profile, so a profile version can't be shared with another organization by
  reference. `ProfileCopier` rebuilds it there and keeps a `parameter_map` from the
  source's UUIDs to the copy's; anything that names parameters (mappings, dashboard
  panels, automation bindings) must be rewritten through that map. Copies of one
  source profile reuse one target profile and its parameter rows by key, so a later
  version keeps the same UUIDs.
- **A hosted device's records name another organization's pipe.** A configuration
  snapshot of a device on another organization's adapter carries that adapter's
  connection, edge node and adapter UUIDs, which the runtime needs. `DeviceView` strips
  them from the snapshot for hosted devices; a new view of configurations or
  installations must do the same (spec 031, ADR-039).
- **`vendor_water_meter.py` exits when its broker session drops.** Every adapter
  deploy, including the one an activation or a device move requests, restarts the
  tenant's hardware-facing session, and the simulator raises "The client is not
  currently connected" instead of reconnecting. For anything longer than one deploy, run
  it in a restart loop (`while true; do …; sleep 1; done`).
- **Never build a portal link from `config('app.frontend_url')` for something an
  address serves.** Since spec 036 a billing account's people open the portal on its
  own address. `PortalAddresses::url()` gives an address's URL (the platform's portal
  URL with the host swapped) and `mainFor()` the account's main address. Use
  `PortalLinks` (`forOrganization`, `forRequest`, `platform`): it is the one place that
  decides a link's host.
- **Queued mail has no request.** A message whose link follows the request (password
  reset, security notices) keeps `PortalLinks::origin()` when it is constructed and
  passes it to `at()` when the worker builds the mail. Reading the request in `toMail`
  gives the platform's address every time.
- **`request()` in a queue worker lives as long as the worker.** `Brands::forOrganization`
  memoises on the request, which is right for one HTTP request and stale for hours in
  a worker. Text written in a job (mail through `MailBrand`, assistant prompts through
  `Brands::nameFor`) reads the brand fresh instead.
- **Never put a view under `resources/views/vendor`.** `.gitignore` and
  `.dockerignore` both ignore every folder named `vendor`, so `vendor:publish` output
  is neither committed nor in the image, and tests on the working tree still pass. The
  branded mail templates live in `resources/views/mail`.
- **A mail component of ours replaces only itself.** `mail.markdown.paths` lists
  `resources/views/mail`; Laravel still finds every component not there in the
  framework. Keep our `message` and `layout` identical to the
  framework's when no brand is passed: `BrandedMailTest` compares the bytes, so a
  framework upgrade that changes its templates fails there and the copies are updated.
- **The manifest in `config/branding.php` is a copy of the portal build's.** Change
  `apps/portal/vite.config.ts` and that file together; `PortalBootstrapTest` compares
  them when both are checked out.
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
- **`ApplyPortalAddress` changes configuration for one request.** For a request from a
  portal address it adds the address to `sanctum.stateful` and `passkeys.allowed_origins`.
  On an address's own host it clears `session.domain` and the cookie jar's default
  domain (queued cookies such as the kept sign-in take that default, not
  `session.domain`), and on a custom domain it also replaces `sanctum.stateful`,
  `passkeys.relying_party_id` and `passkeys.allowed_origins` with the host. That is
  safe on php-fpm, where every request starts from the files. Octane (ADR-038) must
  reset configuration and the cookie jar between requests, and its pull request has to
  test this. Tests that send several requests through one application call
  `PortalAddressFixtures::newRequest()` between them for the same reason.
- **Every operation open on the Go build did not mean a portal address was served.**
  The gate list counts operations. A request that came to or from a billing account's
  address was refused by a middleware of its own, so the report said `correct` 554
  times while a custom domain answered every call with `not_available_in_this_build`
  (found on the first day of the Go trial, 12-16; fixed in spec 041's Part 18). The
  release's smoke check passed, because it only asked for `runtime-config.js` there. It
  now asks the API as the page of an unclaimed name does and expects `421`. Before a
  build goes to a deployment with `PORTAL_ADDRESSES=on`, open an address, not only the
  platform's own portal.
- **The Go framework puts the session's domain on every cookie that names none.** A
  custom domain's cookies must be the host's alone, and a response cannot ask for "no
  domain" once `SESSION_DOMAIN` is set. So `bootstrap/app.go` gives the framework no
  session domain, and `branding.ApplyAddress` adds `SESSION_DOMAIN` to each cookie
  except at an address that is a site of its own. A middleware that sets a cookie must
  run inside it.
- **An uncaught exception in `tooling/api-go/record-examples.php` exits 0.** Laravel's
  handler prints it and the script ends without writing the examples, so
  `prepare-test-db` goes on and fails later with `schema "api_go_test" does not exist`.
  Run the recorder by hand on a scratch database to see what it threw.
- **Passkey settings are read from `passkeys.*`, not `fortify.passkeys.*`.** Fortify
  copies its `passkeys` block into `passkeys.*` once, when it registers. Changing
  `fortify.passkeys.allowed_origins` at run time does nothing.
- **Laravel's test client keeps the last host.** After a request to an absolute URL, a
  relative one goes to the same host. Tests that move between a custom domain and the
  platform's hosts give every request its full URL.
- **Every signed-in route can answer `403 not_available_here`.** `EnsurePortalAccess`
  runs after `auth:sanctum` on a portal address. The portal treats it like a lost
  session; other clients of the session API should too.
- **The portal image compiles with ES2022 only; the local toolchain is more lenient.**
  `apps/portal/tsconfig.json` sets `lib` to ES2022, but on a developer machine an
  installed package's types pull in newer libraries, so `findLast`, `toSorted` and other
  ES2023 array methods pass `pnpm --filter @iot-os/portal lint` and `build` locally and
  then fail `tsc -b` in the Docker build (TS2550). Keep to ES2022 methods.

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
  adapter (`PointMaps::carryAfterBirth`, after the runtime batch commits). Before that, a
  device on the new device type had no mapping for the new point and nothing to
  command.
- **That birth can arrive while the deployment's own carrying is still pending.** The
  adapter starts again within a second or two; the runtime may not have applied the
  device's new configuration yet, so the carry at the birth is refused ("Wait for the
  pending deployment to finish") and no other birth is coming. On the local stack this
  happened every time, and the devices never became commandable. A collected device is
  therefore carried once more when its deployment is applied
  (`RuntimeController`, `device.applied.v1`); one that already follows is left alone.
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
- **The API job's limit is 30 minutes.** The PostgreSQL suite alone took about 17–19
  minutes by the end of spec 040, and the 20-minute limit cancelled #348's first run
  partway through. `contract:coverage` runs after it and fails a new operation whose
  2xx no feature test calls successfully.

## OPC UA client (node-opcua)

- **A client with no certificate manager writes to the home folder.** node-opcua makes
  a default client certificate under `~/Library/Preferences/node-opcua-default-nodejs`
  (or `~/.config` on Linux) for discovery and unencrypted sessions too. The connector
  library gives every client a store under the runtime's data folder or a temporary one.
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
- **A named rate limiter must say what it counts by.** `contract:export` reads the key's
  prefix (before the first `:`) and refuses one without `ip`, `user`, `email`,
  `organization` or `application` in it. The `opcua-browse` limiter keys
  `opcua-browse-organization:<org>:<connection>`. Throttling runs before route-model
  binding, so a limiter sees route parameters as strings as often as models.
- **A point map's reading needs `unit` even when it has none.** The contract requires
  the key with `null` for booleans, states and text; leaving it out fails the schema
  with "Missing unit". `PointMaps::suggest` always sets it.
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
  point map (`BuildingWrites::ensure`, spec 040).
- **A command in a point map is never an empty object.** PHP decodes `{}` to an empty
  array and encodes it again as `[]`, which fails the contract's `type: object`. The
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
  `BuildingWrites::redeploy` therefore queues `FollowWriteSwitches` for a data source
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
  commands). A worker without it reads the deployment's switch as off and refuses,
  which is the safe side; a worker that sends commands to collected devices needs it
  added there. The scheduler without it would mark every due override as not released
  and raise an alert for each; the automation worker without it refused every
  automation's command as "turned off for this platform" while people's commands from
  the API went through (found in spec 040's automation check). In the development stack the scheduler also
  needs the runtime's address and token, which `compose.devices.yml` gives it.
- **An alert that is not an automation's is not therefore an offline alert.**
  `Device::openConnectivityAlerts` took every open alert whose kind was not `workflow`,
  so the first other kind (`override_unreleased`, spec 040) would have shown its device
  as offline in the directory. It now names the connectivity kinds
  (`Alert::CONNECTIVITY`); a new kind is added there only if it means "not heard from".
- **An override is opened by an observed command, never by a sent one**, and the list
  closes one whose point reads automatic again. It compares the reading's receipt time
  with the override's last change, both on the platform's clock, because the time a
  building's server stamps on a value is its own.
- **The integration journal keeps one event per resource and type.** `integration_events`
  is unique on `(resource_uuid, type)`, so `command.status.v1`, which a command reaches
  several times, names each status as its own resource (a UUIDv5 of the command and the
  status); the command's own UUID is in `data.command_uuid`.
- **A new Passport guard must be left out of the permission seeding.** `PermissionSeeder`
  and the permission backfills create permissions for every guard in `auth.guards` except
  the ones they name; the `partner` guard (spec 040) was added to `mcp` there. Both use the
  person's web-guard roles.
- **Validated input drops an array whose members have rules and none is present.**
  `'readings.*.command' => 'sometimes|array'` beside `readings.*.command.limits` returned
  no `command` at all for a true or false command sent as `{}`. The device-type route
  keeps it through its `state_key` rule.
- **A command that waits must wait on the application's clock.** `overrides:release`
  compared an override's due time (`now()`) with `microtime(true)`: under a test's
  frozen clock, once the real day passed the frozen one, the due time was "inside the
  wait" yet never due, and the suite spun forever (12-01). It now uses `now()` for both
  and stops when waiting did not bring the clock to the due time.
- **`inet_pton` is not the same everywhere.** PHP on macOS reads `010.0.0.0/8` and
  `fe80::1%eth0` as addresses; Linux (glibc and musl) reads neither, and Go's
  `netip` refuses both. `Connections::parseRange` refuses them itself so the answer
  does not depend on where PHP runs (12-06). IPv4-mapped IPv6 addresses are a second
  trap: the adapter service reads `::ffff:127.0.0.1` as IPv4 but `::ffff:7f00:1` as
  IPv6. `::ffff:0:0/96` is never reachable in both the API and the adapter service.
