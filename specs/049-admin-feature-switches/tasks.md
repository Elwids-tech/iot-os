---
description: "Tasks for spec 049, platform features managed in the admin app"
---

# Tasks: Platform Features Managed in the Admin App (Spec 049)

**Input**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/platform-settings.md),
[quickstart.md](quickstart.md)

**Tests**: included. The constitution requires contract updates (IV) and a check on the
rebuilt stack (IX), and the Go API requires a test for every status an operation
documents. In each pull request the tests come first and must fail before the code is
written.

| Label | Story |
| --- | --- |
| US1 | Turn AI agents, partner connections and sign-in apps on or off (P1) |
| US2 | Turn the assistant on or off (P2) |
| US3 | Turn writing to building equipment on or off (P2) |
| US4 | Change the name, website, map and return addresses (P3) |

The phases follow the plan's pull requests.

**[P]**: can run beside the other [P] tasks of its group: other files, nothing unfinished
needed.

**For every pull request**: branch from an updated `main`, never from an open pull
request. An API operation follows
[the Go API's steps](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation). A
recorded answer that is now meant to differ is changed in
`apps/api-go/tests/template/changes/`. Run the touched suites before pushing, rebuild the
affected containers and check the running app.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write spec, plan, research, data model, contract, quickstart and tasks in specs/049-admin-feature-switches/
- [x] T002 Write docs/adr/ADR-075-platform-settings-in-the-admin-app.md, index it in docs/adr/README.md and mark ADR-018, ADR-033 and ADR-056 as amended
- [x] T003 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges PR 0

## Phase 2: Foundational (PR 1, one reader for the ten settings)

**Goal**: every read of the ten settings goes through one package, which can take a saved
value. Nothing can be saved yet, so no behaviour changes. Blocks every later phase.

- [x] T004 Tests in apps/api-go/tests/feature/platform_settings_resolution_test.go, writing rows directly: a saved value wins over the server value one setting at a time; no row and a null `value` follow the server with today's default; a row with an unknown key is ignored; an unreadable table gives every switch off and every preference the server's; a row changed by another process is seen after 5 seconds on a clock the test moves; writing to buildings is seen at once
- [x] T005 Migration for `public.platform_settings` (`key text` primary key, `value jsonb` null, `revision integer not null`, `updated_by bigint` null and set null when the user is removed, `updated_at timestamptz not null`), in apps/api-go/database/platform/2026_12_27_000400_platform_settings.sql, listed in apps/api-go/database/platform/platform.go, named later than the last migration; insert no rows
- [x] T006 Move `Agents`, `Partners`, `SignInApps`, `BuildingWrites`, `AgentRedirectDomains`, `PlatformName`, `PlatformSite`, `MapStyleURL`, `Assistant.Enabled` and `Assistant.HelpEnabled` into a `Server` group of `settings.Settings` in apps/api-go/support/settings/settings.go, read from the same variables with the same defaults
- [x] T007 New package apps/api-go/support/platformsettings/: `Effective(ctx)` over the saved rows kept at most 5 seconds with the application's services (apps/api-go/services/services.go), `WritesToBuildings(ctx)` read every time, and `Forget(ctx)` for the process that saves. The effective value never depends on a prerequisite: workers do not all have the same environment
- [x] T008 [P] Read effective values for agents, partner connections and sign-in apps in apps/api-go/domain/agents/ (agents.go, access.go, authorize.go, consent.go, mcp.go, register.go, signin.go, token.go), apps/api-go/domain/signin/ (applications.go, approvals.go, discovery.go, partner.go, platform.go), apps/api-go/domain/authentication/account.go, apps/api-go/support/api/cors.go (so `support/platformsettings` must not import `support/api`), apps/api-go/domain/organizations/organizations.go and apps/api-go/domain/integrations/ (applications.go, token.go, partner.go)
- [x] T009 [P] Read effective values for the assistant in apps/api-go/domain/assistant/ (settings.go, conversations.go, messages.go, replies.go, switching.go) and apps/api-go/support/operations/metrics.go
- [x] T010 [P] Read writing to buildings fresh in apps/api-go/domain/devices/overrides.go, apps/api-go/domain/adapters/ (opcuadeploy.go, views.go) and apps/api-go/domain/administration/platformadapters.go
- [x] T011 [P] Read effective name, website and map style in apps/api-go/domain/branding/bootstrap.go, apps/api-go/domain/firmware/handlers.go and apps/api-go/domain/assistant/worker.go
- [x] T012 [P] Report effective values from `probeSettings` in apps/api-go/commands/release.go (FR-020), and add sign-in apps, which it did not report, as `sign_in_applications.enabled`, with a test that a saved value is what a checks file sees
- [x] T013 Run `GOWORK=off go vet ./...`, `GOWORK=off go test -count=1 ./...` and `node tooling/api-conformance.mjs --report`; rebuild the API, its workers and `api-migrate`, and run quickstart scenario 1's "nothing else changed" check by hand

## Phase 3: User Story 1 - AI agents, partner connections and sign-in apps (P1, PR 2) 🎯 MVP

**Goal**: a super administrator turns all three on or off in the admin app.

**Independent Test**: with the server value off, switch partner connections on in the admin
app; an organization turns on its own switch and a person connects an application.

- [X] T014 [P] [US1] Tests `Test_v1_admin_platform_settings_...` in apps/api-go/tests/feature/platform_settings_test.go: list, save, reset; 401 signed out; 403 for an organization administrator and a platform administrator who is not a super administrator; 419; 404 for an unknown key; 409 on a stale `revision`; 422 for a wrong value and for turning on without signing keys; saving the saved value records nothing; one `platform_settings.updated` entry with `setting`, `from`, `to`, `source`; an agent's bearer token cannot use the routes (FR-018)
- [X] T015 [P] [US1] Tests in the same file that switching `agents` off refuses as the server value off does, keeps the connections, and that switching it on again makes them work (FR-015), and that the organization switch is still required (FR-017); that switching `sign_in_apps` off refuses a new sign-in, a renewal and the identity address, and answers 404 at the discovery address, as the server value off does, keeps applications and approvals, and that switching it on again makes them work
- [X] T016 [P] [US1] Tests in tooling/release/test_release.py: `deploy` adds missing Passport keys and never replaces existing ones (FR-012); the smoke check asks for the agents' discovery address by what the API reports, not by the environment file
- [X] T017 [US1] Describe `GET /api/v1/admin/platform-settings`, `PUT` and `DELETE /api/v1/admin/platform-settings/{setting}` as contracts/platform-settings.md says in contracts/openapi/openapi.json, run `node tooling/contracts/check-openapi.mjs --write` and add the hashes to apps/api-go/conformance/ported.json
- [X] T018 [US1] New package apps/api-go/domain/platformsettings/: the list, save and reset, the signing-key prerequisite, `effects.connections`, `effects.applications`, revision checks, `Forget` after a save and the activity entry, with the action in apps/api-go/domain/audit/catalogue_list.go; register only `agents`, `partner_connections` and `sign_in_apps`
- [X] T019 [US1] Routes in apps/api-go/routes/api.go, signed in, 30 changes a minute for each person
- [X] T020 [US1] `capabilities.manage_platform_settings` for super administrators in apps/api-go/domain/authentication/account.go and the contract
- [X] T021 [US1] Types and calls in packages/api-client/src/platform-settings.ts, exported from packages/api-client/src/index.ts
- [X] T022 [US1] apps/admin/src/pages/PlatformFeaturesPage.tsx in a `Panel`: each setting with its switch, effective value, source, server value when a saved one differs, who and when, the unavailable reason, "on, but not working", **Use the server's value**, and a confirmation before turning off that gives the number of connections or applications and, for sign-in apps, says that people already signed in stay so until the application asks again (FR-001, FR-013); route `settings/features` in apps/admin/src/App.tsx and the menu item in apps/admin/src/layout/AdminLayout.tsx
- [X] T023 [P] [US1] Mocked browser test in apps/admin/e2e/platform-features.spec.ts, with an axe check, and the 409 "load the saved settings" path
- [X] T024 [US1] `deploy` adds missing Passport keys beside the passkeys secret, and the smoke check follows the effective value, in tooling/release/manage.py
- [X] T025 [P] [US1] Write docs/features/platform-settings.md and update docs/features/agents.md, docs/features/integrations.md and docs/features/sign-in-apps.md ("Switching it on"): the environment value is the starting value
- [X] T026 [US1] Run `pnpm --filter @iot-os/admin lint`, rebuild the API family and admin, run quickstart scenarios 1 to 6 and 12, and do the screenshot design review of the page

## Phase 4: User Story 2 - The assistant (P2, PR 3)

**Goal**: the assistant and its answers about the portal are switched on the same page.

**Independent Test**: with a saved provider key and the server value off, switch the
assistant on and ask it a question.

- [X] T027 [P] [US2] Tests in apps/api-go/tests/feature/platform_settings_assistant_test.go: a reply can start after saving `assistant` with no restart; turning on without a key for the chosen provider is 422; `assistant_help` cannot be turned on while the assistant is off, and works only while it is on; off refuses new replies and keeps conversations
- [X] T028 [US2] Add `assistant` and `assistant_help` with the prerequisites `no_provider_key` and `assistant_off` to apps/api-go/domain/platformsettings/, using the assistant's own key resolution; reasons in contracts/openapi/openapi.json and apps/api-go/conformance/ported.json
- [X] T029 [US2] The two rows on apps/admin/src/pages/PlatformFeaturesPage.tsx, with a link to the AI assistant page where a key is missing, and a confirmation before turning the assistant off
- [X] T030 [US2] In apps/admin/src/pages/AssistantPage.tsx, say the assistant is off and link to Platform features; extend apps/admin/e2e/platform-features.spec.ts
- [X] T031 [P] [US2] Update docs/features/assistant.md: remove "stay in the environment"
- [X] T032 [US2] Rebuild the API family and admin and run quickstart scenario 7

## Phase 5: User Story 3 - Writing to building equipment (P2, PR 4)

**Goal**: the platform's switch for writing to buildings is on the same page, with its
effects stated.

**Independent Test**: with the organization and connection switches on, turn the platform's
switch off and confirm a command is refused; turn it on and the command is carried out.

- [X] T033 [P] [US3] Tests in apps/api-go/tests/feature/platform_settings_writes_test.go: a command is refused as `deployment_off` immediately after saving off; every organization's data sources with a write sign-in are deployed again on each change, and one being deployed is followed; an override ending while off is listed as not released with its alert; turning on without adapters is 422 `adapters_not_installed`; `effects.overrides_in_force` counts `public.overrides` rows with `released_at` null; an automation shows why it stopped
- [X] T034 [US3] Add `building_writes` to apps/api-go/domain/platformsettings/: in the saving transaction, redeploy each organization that has a connection with `write_identity`, through `redeployOrganizationWrites` in apps/api-go/domain/adapters/connectionwrite.go (FR-016); contract and ported hashes
- [X] T035 [US3] The row on apps/admin/src/pages/PlatformFeaturesPage.tsx, with a confirmation both ways: turning on says commands will reach real equipment; turning off states the number of overrides in force and that the platform will not be able to release them (FR-013, FR-014)
- [X] T036 [P] [US3] Update docs/features/adapters.md ("Writing is off three times") and docs/features/devices.md
- [X] T037 [US3] Rebuild with the adapter overlay and run quickstart scenarios 8 and 9 against the BMS simulator

## Phase 6: User Story 4 - Name, website, map and return addresses (P3, PR 5)

**Goal**: the four preferences are saved and reach the sign-in pages.

**Independent Test**: change the name and website, then load a sign-in page and a branded
portal address.

- [ ] T038 [P] [US4] Tests in apps/api-go/tests/feature/platform_settings_preferences_test.go: `platform_name` is 1 to 60 characters; `platform_url` and `map_style_url` are an `https://` address or empty; `agent_redirect_domains` is a list of URL prefixes or `["*"]`; an empty string is saved and differs from following the server; a narrowed list refuses a new agent and leaves registered ones; `GET /api/v1/platform` needs no sign-in, holds only `name`, `url` and `map_style_url`, sends `Cache-Control: no-store` and is limited to 240 a minute for each address
- [ ] T039 [P] [US4] Unit tests in packages/api-client/src/runtime-config.test.ts: the answer lays over the container's values; no answer in 2 seconds, or an error, keeps them; a portal address does not ask
- [ ] T040 [US4] `GET /api/v1/platform` in apps/api-go/domain/branding/, contracts/openapi/openapi.json, apps/api-go/routes/api.go and apps/api-go/conformance/ported.json
- [ ] T041 [US4] Add the four preferences, with their rules, to apps/api-go/domain/platformsettings/
- [ ] T042 [US4] `loadPlatform()` in packages/api-client/src/runtime-config.ts, awaited before the first render in apps/portal/src/main.tsx and apps/admin/src/main.tsx; check the mocked browser suites of both apps still pass with and without the answer
- [ ] T043 [US4] A second panel on apps/admin/src/pages/PlatformFeaturesPage.tsx for the four preferences
- [ ] T044 [P] [US4] Update docs/features/branding.md and docs/features/agents.md, and say in docs/features/platform-settings.md that account emails keep `APP_NAME`
- [ ] T045 [US4] Rebuild the API and both web apps and run quickstart scenarios 10 and 11

## Phase 7: Polish (with PR 5)

- [ ] T046 [P] In deploy/release/environment.example and docs/ops/release.md, say these ten values are starting values once the admin app can save them
- [ ] T047 [P] Search apps/api-go/resources/help/ and apps/docs/ for guidance that tells someone to edit these variables and correct it; a help change needs its SQL file in apps/api-go/tests/template/changes/
- [ ] T048 Mark ADR-075 Accepted in docs/adr/ADR-075-platform-settings-in-the-admin-app.md and docs/adr/README.md, run `python3 tooling/docs/check_links.py`, and freeze specs/049-admin-feature-switches/

## Dependencies

- Phase 2 blocks every story.
- US1 (Phase 3) creates the operations and the page; US2, US3 and US4 add to them and so
  come after it. US2, US3 and US4 do not need one another, but each edits the page and
  `domain/platformsettings`, so they land one at a time.
- Phase 7 comes with the last story.

## Parallel examples

- Phase 2: T008 to T012 after T007, each in its own domain.
- US1: T014, T015 and T016 first; T023 and T025 beside T022.
- US2 to US4: the tests and the documentation of a story beside its page work.

## Implementation strategy

**MVP**: Phases 1 to 3. It removes the pain that started this, proves the path from a saved
value to its effect, and can be released on its own. Then US2, US3 and US4 in that order,
each a release if wanted.

**Requirement coverage**: FR-001 T022; FR-002 T014, T020; FR-003 T018, T022; FR-004 T018;
FR-005 T014, T018; FR-006 to FR-008 T004 to T007; FR-009 T007, T042; FR-010 and FR-011
T018, T028, T034; FR-012 T016, T024; FR-013 T022, T029, T035; FR-014 T035; FR-015 T015,
T027; FR-016 T034; FR-017 T015; FR-018 T014; FR-019 is what no task changes; FR-020 T012.
