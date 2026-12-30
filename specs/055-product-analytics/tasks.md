---
description: "Tasks for spec 055, product analytics"
---

# Tasks: Product Analytics (Spec 055)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/api.md), [quickstart.md](quickstart.md)

**Tests**: included. The constitution requires contract updates (IV), a test that another
organization is out of reach (III) and a check on the rebuilt stack (IX), and the Go API
requires a test for every status an operation documents. In each pull request the tests come
first and must fail before the code is written.

| Label | Story |
| --- | --- |
| US1 | Turn product analytics on for a deployment (P1) |
| US2 | Decide whether we are included (P1) |
| US3 | See how dashboards are built and used (P2) |
| US4 | See how people reach and handle alerts (P3) |

The phases follow the plan's pull requests.

**[P]**: can run beside the other [P] tasks of its group: other files, nothing unfinished
needed.

**For every pull request**: branch from an updated `main`, never from an open pull request.
An API operation follows
[the Go API's steps](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation). A recorded
answer that is now meant to differ is changed in `apps/api-go/tests/template/changes/`. Run the
touched suites before pushing, rebuild the affected containers and check the running app.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write spec, plan, research, data model, contracts, quickstart and tasks in specs/055-product-analytics/
- [x] T002 Write docs/adr/ADR-085-product-analytics-through-the-api.md and index it in docs/adr/README.md
- [x] T003 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges PR 0

## Phase 2: User Story 1 - Turn it on for a deployment (P1, PR 1)

**Goal**: a super administrator saves the key, region and privacy notice's address, and turns
product analytics on. Nothing is recorded yet.

**Independent Test**: the switch refuses without a key or an address, says why, and turns on
with both.

- [x] T004 [P] [US1] Tests in apps/api-go/tests/feature/platform_settings_analytics_test.go: the four settings start as off, empty, `eu` and empty; the switch answers its refusal without a key, then without an address; key, region and address refuse other forms; clearing the key while on shows `working` false; each change is in the activity log; 403 for anybody but a super administrator
- [x] T005 [US1] Keys `product_analytics`, `product_analytics_key`, `product_analytics_region` and `privacy_notice_url` in apps/api-go/support/platformsettings/platformsettings.go, with fixed starting values in `ServerValues` and no field in `settings.Server` (research R5), and `Effective` answering them as off or empty when the saved values cannot be read
- [x] T006 [US1] Their rules in apps/api-go/domain/platformsettings/values.go and their entries in `offered`, with the reasons `no_analytics_key` and `no_privacy_notice`, in apps/api-go/domain/platformsettings/platformsettings.go
- [x] T007 [US1] The new keys and reasons in contracts/openapi/openapi.json, `node tooling/contracts/check-openapi.mjs --write`, packages/api-client/src/platform-settings.ts and the hashes in apps/api-go/conformance/ported.json
- [x] T008 [US1] The switch, its two confirmations (what is recorded, where it is sent, who is included at first) and the three values in apps/admin/src/pages/PlatformFeaturesPage.tsx and apps/admin/src/components/PreferenceDialog.tsx. Until PR 4 the text says that nothing is recorded yet. No "server's value" wording where there is none
- [x] T009 [P] [US1] Mocked browser test with an axe check in apps/admin/e2e/platform-features.spec.ts
- [x] T010 [P] [US1] The four settings in docs/features/platform-settings.md, saying that they have no server value and why
- [x] T011 [US1] Run the API and admin suites, rebuild the API family and admin, check quickstart scenarios 2 and 3 by hand

## Phase 3: User Story 2, the API - Decide, check and send (P1, PR 2)

**Goal**: the API takes activity in, applies [the rule](data-model.md#the-rule) and sends what
is allowed to PostHog.

**Independent Test**: a batch posted by an included person reaches the receiver; the same batch
after any one switch is turned off does not.

- [ ] T012 [P] [US2] Tests in apps/api-go/tests/feature/product_analytics_test.go for the rule: every row of the data model's table, no billing account, opted out, notice not seen, super administrator, acting as somebody, switch off, key missing. Nothing is sent and the answer is the same in each refused case
- [ ] T013 [P] [US2] Tests in the same file for the operations: every status in [contracts/api.md](contracts/api.md); a member of another organization gets 404 and changes nothing; a member without `Organization.update` gets 403; agent, application and partner tokens are refused; the organization's change is in the activity log and the person's is not; `/me` is null when it should be
- [ ] T014 [P] [US2] Tests in the same file for sending, with the framework's fake HTTP client: the request is as [contracts/posthog.md](contracts/posthog.md) says; the organization and person come from the session even when the request names others; times come from `ago`; one attempt; a failure or timeout changes nothing in the answer and logs no content; a ninth batch at once is dropped
- [ ] T015 [P] [US2] Tests in apps/api-go/domain/analytics/list_test.go: the embedded copy equals contracts/analytics/v1/activities.json; an unknown name, unknown detail, wrong kind, unlisted word and missing detail are each dropped, and the rest of the batch is kept
- [ ] T016 [US2] On a throwaway EU project, send one batch with curl as the contract says and confirm: it is stored, `$geoip_disable` keeps the location out, the session holds together, the person can be deleted. Correct research R6 and contracts/posthog.md if not. Needs the owner's project
- [ ] T017 [US2] The list in contracts/analytics/v1/activities.json as [contracts/activities.md](contracts/activities.md) says, and its row in contracts/README.md
- [ ] T018 [US2] Migration for the four columns, filling in `branded_at`, in apps/api-go/database/platform/ and platform.go; set `branded_at` when a brand is first saved and an address first claimed, in apps/api-go/domain/brands/, with a test that removing the address does not clear it
- [ ] T019 [US2] New package apps/api-go/domain/analytics/: the embedded list, `Recorded(ctx, organization, person)` as the one place the rule is applied, the choices, receiving, and sending with `r.Background` (3 s to connect, 5 s in all, at most 8 at a time, a warning at most once a minute)
- [ ] T020 [US2] `IOT_PRODUCT_ANALYTICS_HOST` in apps/api-go/support/settings/settings.go, empty for the region's host, and in .env.example with a note that only local work sets it
- [ ] T021 [US2] The five new operations and the changes to `/me` and organizations in contracts/openapi/openapi.json, apps/api-go/routes/api.go (activity on a count of its own, 30 a minute for each person, 64 KB), apps/api-go/domain/authentication/account.go, apps/api-go/domain/organizations/organizations.go and apps/api-go/conformance/ported.json
- [ ] T022 [US2] `organization.product_analytics_changed` in apps/api-go/domain/audit/catalogue_list.go
- [ ] T023 [P] [US2] Types and calls in packages/api-client/src/product-analytics.ts; `sendActivity` uses `fetch` itself, with cookies, the anti-forgery token and `keepalive`, and never touches the connection state, the session dialog or a retry (research R8), with a unit test for each
- [ ] T024 [P] [US2] tooling/analytics/receiver.py, which prints each batch and answers as PostHog does, with a mode that never answers
- [ ] T025 [US2] Confirm that no agent or assistant tool reaches these operations: `go test ./domain/assistant -run Contract` is unchanged
- [ ] T026 [US2] Run `GOWORK=off go vet ./...`, `GOWORK=off go test -count=1 ./...` and `node tooling/api-conformance.mjs --report`; rebuild the API family with `api-migrate` first; post a batch by hand and see it in the receiver; time 200 batches with the receiver never answering (under 50 ms at the 95th percentile)

## Phase 4: User Story 2, the portal - Notice and switches (P1, PR 3)

**Goal**: people are told, and can turn it off. The sender is ready and no screen uses it.

**Independent Test**: the notice appears once for an included person, and each switch changes
what `/me` says.

- [ ] T027 [P] [US2] Unit tests in apps/portal/src/analytics/analytics.test.ts: nothing is sent unless `/me` and the organization allow it; batches leave after 15 seconds, at 20 and when the page is hidden; the session changes after 30 minutes idle and 24 hours; nothing is written to local storage, session storage or cookies; a failure is silent and not sent again; offline drops; signing out clears what waits; a changed organization never mixes in one batch
- [ ] T028 [P] [US2] Unit test in apps/portal/src/analytics/activities.test.ts: the typed list equals contracts/analytics/v1/activities.json, and every key of `widgetRegistry` is a `panel_type`
- [ ] T029 [US2] apps/portal/src/analytics/activities.ts (the typed list) and apps/portal/src/analytics/track.ts (`track(name, details)`, the queue, the session, the common fields), started from apps/portal/src/App.tsx once somebody is signed in
- [ ] T030 [US2] The notice in apps/portal/src/analytics/AnalyticsNotice.tsx under the top bar: what is recorded, why, where it goes, the privacy notice and the person's switch. Shown counts after 5 seconds in a visible page; not on wall screens; does not take focus
- [ ] T031 [P] [US2] The organization's switch in apps/portal/src/analytics/OrganizationAnalyticsPanel.tsx, on Settings → General, only for people who may change it, saying what is and is not recorded and, for an own brand, that it starts off
- [ ] T032 [P] [US2] The person's switch in apps/portal/src/analytics/MyAnalyticsPanel.tsx on the account's Security page, reachable by a link of its own
- [ ] T033 [US2] Browser test in apps/portal/e2e/product-analytics.spec.ts: no `activity` request and nothing shown when off; the notice once; both switches; axe checks on a phone and a desktop
- [ ] T034 [US2] docs/features/product-analytics.md: what it is, the three switches, the rule, what is never recorded, and the table of the list, which T015's test compares with the contract; link it from docs/README.md
- [ ] T035 [US2] A help guide on the portal's own analytics switches in apps/api-go/resources/help, with the recorded-answers change it needs
- [ ] T036 [US2] Run `./taskw lint`, the portal's tests and browser tests, rebuild the API family and portal, check quickstart scenarios 1, 4 and 7 to 10 (with a batch sent by hand)

## Phase 5: User Story 3 - Dashboards (P2, PR 4) 🎯 first release worth turning on

**Goal**: the owner sees where people stop when they build a dashboard, and whether they return.

**Independent Test**: create a dashboard, apply one panel, cancel another and save; the receiver
shows it in order.

- [ ] T037 [P] [US3] Browser test in apps/portal/e2e/product-analytics-dashboards.spec.ts: the activities of the independent test, exactly; an open dashboard that refreshes counts once; a wall screen is `kiosk`; an applied panel is not also `cancelled`; a 409 is `changed_elsewhere`; a draft begun by the assistant is `assistant`
- [ ] T038 [P] [US3] In the same file, with names, emails, a search and typed text in the fixtures: none of them, and no address, is in anything sent (SC-002); and with the activity route failing, every dashboard test of apps/portal/e2e/dashboards.spec.ts still passes (SC-005)
- [ ] T039 [US3] `dashboard_opened`, `dashboard_edit_started`, `panel_editor_opened`, `panel_editor_closed`, `dashboard_save_failed`, `dashboard_saved`, `dashboard_edit_discarded` and `dashboard_view_changed` in apps/portal/src/dashboards/DashboardWorkspace.tsx and TimeControls.tsx. Opening hangs on the dashboard's identifier, not on its data; `applyWidget` closes as `applied`
- [ ] T040 [P] [US3] `dashboard_create_started` and `dashboard_created` in apps/portal/src/dashboards/LibraryDialogs.tsx and apps/portal/src/devices/DeviceActions.tsx; `dashboard_access_changed` in apps/portal/src/dashboards/ShareDialog.tsx
- [ ] T041 [P] [US3] `from` in the navigation state of links from the library, home, places and panel links, in apps/portal/src/dashboards/LibraryPage.tsx, links.tsx, apps/portal/src/home/HomePage.tsx and apps/portal/src/hierarchy/PlaceDashboards.tsx
- [ ] T042 [US3] The admin app's text now says that dashboard use is recorded (apps/admin/src/pages/PlatformFeaturesPage.tsx), and the notice and both switches say so too
- [ ] T043 [US3] docs/ops/product-analytics.md: opening the EU project, its agreement, "Discard client IP data", a billing limit, checking the key in the live view, the four dashboard charts, comparing with the platform's own records (SC-004), and deleting a person within 30 days (FR-024)
- [ ] T044 [US3] Run the portal's suites, rebuild the portal and admin, check quickstart scenarios 5, 6, 11 and 13

## Phase 6: User Story 4 - Alerts (P3, PR 5)

**Goal**: the owner sees how people reach alerts and what they do next.

**Independent Test**: open an alert from its email, its push notification and the bell, and
acknowledge one; the receiver shows three origins and one acknowledgement.

- [ ] T045 [P] [US4] Tests in apps/api-go/tests/feature/ for alert mail and push: the alert's link ends `?via=email` or `?via=push`, on a customer's own address too, and other links in the email do not; the push payload still matches contracts/push/v1/alert-push.v1.schema.json
- [ ] T046 [P] [US4] Browser test in apps/portal/e2e/product-analytics-alerts.spec.ts: `via` is recorded and gone from the address, also after signing in; an unknown value and an old link are `other`; the alerts API never receives `via`; a refreshing list counts once; twelve acknowledged together are one activity of twelve; filters hold no values; T038's search of what is sent
- [ ] T047 [US4] `?via=` in apps/api-go/domain/devices/alertdelivery.go and alertpush.go, with contracts/push/v1/alert-push.v1.fixture.json and alert-push.v1.cases.json. If spec 053's messages have merged, their alert links too
- [ ] T048 [US4] Read and remove `via` in apps/portal/src/alerts/Alerts.tsx before `alertQuery` passes the address's parameters on; `alerts_viewed`, `alert_opened` and the list's `alert_acknowledged` there
- [ ] T049 [P] [US4] `alert_acknowledged`, `alert_assigned`, `alert_commented` and `alert_delivery_retried` in apps/portal/src/alerts/AlertDetail.tsx, and acknowledging from apps/portal/src/dashboards/ContextRail.tsx
- [ ] T050 [P] [US4] `alert_bell_opened`, and `via` in the navigation state, in apps/portal/src/alerts/bell/AlertBell.tsx; `via: dashboard` from apps/portal/src/dashboards/ContextRail.tsx and WorkflowPanels.tsx
- [ ] T051 [P] [US4] `alert_mute_changed` in apps/portal/src/automation/AlertMute.tsx, `alert_recipients_saved` in apps/portal/src/alerts/NotificationSettings.tsx, `my_notifications_saved` in apps/portal/src/alerts/MyNotifications.tsx
- [ ] T052 [US4] The texts of T042 now name alerts; the alert charts in docs/ops/product-analytics.md; `via` in docs/features/alerts.md
- [ ] T053 [US4] Run the API's and portal's suites, rebuild the API family, alerts worker, portal and admin, check quickstart scenario 12 and all others again

## Phase 7: Close-out (with PR 5)

- [ ] T054 Compare the spec's requirements with what was built and record gaps; set ADR-085 to Accepted in docs/adr/, the spec to built and frozen, and name the later modules in docs/roadmap.md
- [ ] T055 Before turning it on for customers, with the owner: the EU project and its agreement, the privacy notice published, the legal check for Europe, a real push on a phone
- [ ] T056 Four weeks after: build or correct the eight charts and answer the questions (SC-003), and compare finished work (SC-004). Eight weeks after: decide on the next module (SC-007)

## Dependencies

- Phase 2 before 3, 3 before 4, 4 before 5 and 6. Phases 5 and 6 share only the texts of T042
  and T052, and either could go first.
- T016 needs a project from the owner. The rest of Phase 3 can be built without it; Phase 5 is
  not released without it.
- T047 and spec 053 change the same two files.

## Which task meets which requirement

| Requirement | Tasks |
| --- | --- |
| FR-001, FR-002 | T004 to T008 |
| FR-003 to FR-005 | T012, T018, T019, T021, T031, T032 |
| FR-006, FR-007 | T013, T022, T025 |
| FR-008 to FR-010 | T012, T030 to T034 |
| FR-011 to FR-014 | T014, T015, T017, T028, T029, T038 |
| FR-015 | T027 |
| FR-016, FR-017 | T012, T014, T016 |
| FR-018 | T037 to T041 |
| FR-019 | T046 to T051 |
| FR-020, FR-021 | T037, T039, T046, T048 |
| FR-022 | T045 to T048 |
| FR-023 | T014, T023, T027, T038 |
| FR-024 | T016, T043 |
| FR-025 | T015, T028, T034 |
