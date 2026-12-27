# Tasks: Sign in with IoT OS

**Input**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md),
[data-model.md](data-model.md), [contract](contracts/sign-in-provider.md),
[quickstart.md](quickstart.md)

**Tests**: included. The constitution requires proof of tenant isolation (III) and
tests for every contract operation (IV).

**Format**: `[ID] [P?] [Story?] description with path`. `[P]`: a different file and no
dependency on an unfinished task. Each pull request starts from `main`, runs the pr-gate,
rebuilds the affected containers and ticks its tasks. Test names and contract steps
follow [the API's rules](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation).

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write the spec, plan, research, data model, contract, quickstart, tasks and `docs/adr/ADR-079-sign-in-with-iot-os.md`
- [x] T002 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges the documents pull request

## Phase 2: Foundational (PR 1, no visible change)

**Blocks every story.** Nothing can create a sign-in application until these guards are merged.

- [x] T003 Add the migration `apps/api-go/database/platform/<timestamp>_sign_in_applications.sql`, listed in `platform.go`: the four tables, constraints and unique indexes of [data-model.md](data-model.md), including "`trusted` true only when `organization_id` is null" and "one unrevoked approval per person and application", with the role grants the other platform tables have. Deleting an organization revokes its clients and their tokens first (`EndOrganization` in `apps/api-go/domain/signin/applications.go`)
- [x] T004 Add `SignInApplication.manage` (group `Organization`) to `apps/api-go/domain/authorization/permissions.go` and `authorization.go`, and a migration in `database/platform` giving it to every role, direct grant and restricted ceiling that holds `Organization.update`, in the pattern of `2026_12_25_000200_threshold_permission.sql`
- [x] T005 Add `SignInApps` to `apps/api-go/support/settings/settings.go`, read from `IOT_SIGN_IN_APPLICATIONS_ENABLED` (default off; a platform setting instead if spec 049 has merged), and pass it in `deploy/compose/compose.app.yml`, `deploy/release/compose.yml` and `deploy/release/environment.example`
- [x] T006 Create `apps/api-go/domain/signin/kind.go`: one function answering whether an OAuth client is a sign-in, partner or agent client
- [x] T007 Make every agent consent operation in `apps/api-go/domain/agents/consent.go` refuse a sign-in client, so it can never be connected at `read` or `draft`
- [x] T008 [P] Exclude clients of `sign_in_applications` from the unused-client delete in `apps/api-go/domain/agents/prune.go`
- [x] T009 [P] Make `PersonFor` and `Person` in `apps/api-go/domain/integrations/passport.go` treat a sign-in client's token as no person, without revoking anything
- [x] T010 Add tests in `apps/api-go/tests/feature/sign_in_guards_test.go`: the three guards, the migration's permission grant, and that a sign-in client's token is refused by `/mcp` and every partner route

**Checkpoint**: the agent, partner and OAuth tests pass unchanged.

## Phase 3: User Story 1, members sign in to their organization's application (P1)

**Goal**: register an application and sign in to it with an off-the-shelf product.

**Independent test**: quickstart scenarios 1 to 5 and 12.

### PR 2: API

- [x] T011 [US1] Describe the organization operations (list, create) and the consent operations (current, approve, deny) in `contracts/openapi/openapi.json`, run `node tooling/contracts/check-openapi.mjs --write`, and list `openid-configuration`, `jwks` and `userinfo` in `contracts/openapi/unlisted-routes.json`
- [x] T012 [US1] Write `apps/api-go/domain/signin/applications.go`: list and create for an organization; name "required, at most 100 characters"; return addresses "1 to 5, at most 2000 characters each" with the `return_address` rule; a 40-character secret hashed and answered once, or none for a browser or device application; requires `SignInApplication.manage`
- [x] T013 [P] [US1] Add to `apps/api-go/support/passport/passport.go` the public key set with a `kid` that is the key's thumbprint, and signing of a JWT with that `kid` and no `jti`
- [x] T014 [P] [US1] Add discovery and `GET /oauth/jwks` in `apps/api-go/domain/signin/discovery.go`, with every address built from the configured `APP_URL`, never the request's host
- [x] T015 [US1] Record the sign-in time as `auth.signed_in_at` in every path of `apps/api-go/domain/authentication` that calls `auth.Login` (password, second step, passkey, invitation; a restored kept sign-in takes that record's creation time)
- [x] T016 [US1] Teach `apps/api-go/domain/agents/authorize.go` and `agents.go` the sign-in branch of the contract's authorization table: identity scopes (unknown ones ignored for sign-in clients, refused for agents as today), S256 `code_challenge` required without a secret, `nonce`, `max_age`, `prompt`, silent code when an approval covers the request, portal error pages instead of redirects to unregistered addresses, and routes gated on any of the three switches. `tooling/release/manage.py` asks for the Passport keys while the switch is on, as it does for agents
- [x] T017 [US1] Write `apps/api-go/domain/agents/signin.go` (beside agent consent, whose code and sealing it shares; `domain/signin` says who is admitted): the pending request for the portal, approve (writes the approval and the `sid`, issues the code) and deny; refuses impersonation and a person who is not a member; a person who still owes two-step is sent to set it up before the request is held, so its paths need no set-up exemption
- [x] T018 [US1] In `apps/api-go/domain/agents/token.go`: carry `nonce`, `sid` and `auth_time` in the sealed code and `sid` in the refresh token; add `id_token` with the contract's claims; check admission (data-model "Who may sign in") on exchange and renewal; revoke on a reused code; count sign-in clients per application and address, 300 a minute
- [x] T019 [US1] Write `GET` and `POST /oauth/userinfo` in `apps/api-go/domain/signin/userinfo.go`, checking admission on every request
- [x] T020 [US1] In `apps/api-go/support/api/cors.go`, answer any origin without credentials for discovery, `/oauth/jwks`, `/oauth/token` and `/oauth/userinfo`
- [x] T021 [US1] Add `apps/api-go/tests/feature/sign_in_test.go`: the whole flow with and without a secret, each row of the authorization table, every ID token claim, another organization's member and administrator refused, an unconfirmed email reported as such, the switch off; add the operations to `apps/api-go/conformance/ported.json`

### PR 3: portal

- [x] T022 [P] [US1] Add the calls and types to `packages/api-client/src/sign-in-apps.ts`, exported from `index.ts`, with tests
- [x] T023 [US1] Add organization Settings → Sign-in apps in `apps/portal/src/sign-in-apps/ApplicationsPage.tsx` (`CollectionPage`, `DataTable`), its route in `apps/portal/src/settings/Settings.tsx`, a register form, and a once-only panel with the issuer, client id and secret
- [x] T024 [US1] Add the approval and explanation pages in `apps/portal/src/sign-in-apps/ApprovePage.tsx` (who registered it, what it will learn, "use another account"), at `/authorize`, which also returns to the request after portal sign-in, asks for the password or passkey again when the application asks for it, and explains a request that has nowhere to go back to
- [x] T025 [US1] Add `apps/portal/e2e/sign-in-apps.spec.ts`: register, secret shown once, approve, not a member, permission hidden

**Checkpoint**: Grafana signs a viewer in against the local stack.

## Phase 4: User Story 2, control (P2, PR 4)

**Goal**: every sign-in can be withdrawn and is recorded.

**Independent test**: quickstart scenarios 6 to 10.

- [x] T026 [US2] Describe update, delete, secret, sign-ins and the person's approvals in `contracts/openapi/openapi.json`
- [x] T027 [US2] Add to `apps/api-go/domain/signin/applications.go`: rename and change addresses (with `revision`), turn off and on, replace the secret (same client id, approvals kept), remove, and the sign-in list
- [x] T028 [P] [US2] Write `apps/api-go/domain/signin/approvals.go`: the person's list and disconnect, and the 90-day lapse
- [x] T029 [US2] End a removed member's approvals and sign-ins for that organization's applications beside `revokeConnections` in `apps/api-go/domain/administration/membership.go`
- [x] T030 [US2] Record the actions of data-model "Activity log actions" and add their words to `apps/api-go/domain/audit/catalogue_list.go`; no secret, code or token in any entry
- [x] T031 [US2] Add the pruning of ended sign-ins older than 90 days to the `agents:prune` command in `apps/api-go/commands/prune.go`
- [x] T032 [US2] Add the controls and the sign-in list to `apps/portal/src/sign-in-apps/ApplicationsPage.tsx`, and "Apps you sign in to" to `apps/portal/src/account/SecurityPage.tsx`
- [x] T033 [US2] Add tests to `apps/api-go/tests/feature/sign_in_control_test.go` (each way of withdrawing stops renewal and identity on the next request; two organizations cannot touch each other's) and extend `apps/portal/e2e/sign-in-apps.spec.ts`

**Checkpoint**: the switch may now be turned on for a live deployment.

## Phase 5: User Story 3, platform applications (P3, PR 5)

**Goal**: the operator's own applications serve every account.

**Independent test**: quickstart scenario 11.

- [x] T034 [US3] Describe the `/v1/admin/sign-in-applications` operations in `contracts/openapi/openapi.json` and add their handlers in `apps/api-go/domain/signin/platform.go`: `PlatformAdministration.manage-organizations`; `trusted` for super administrators only; organizations' applications listed and may be turned off, not edited
- [x] T035 [US3] In `apps/api-go/domain/agents/signin.go` and `domain/agents/authorize.go`: admit any account to a platform application with no organization claim, and write a trusted application's approval without a page
- [x] T036 [US3] Let a partner client ask for identity scopes: ID token and userinfo while its `operate` connection is live, in `apps/api-go/domain/agents/token.go`, `consent.go` and `domain/signin/userinfo.go`; the connect page says it will also learn who the person is
- [x] T037 [P] [US3] Add `apps/admin/src/pages/SignInApplicationsPage.tsx`, its route in `apps/admin/src/App.tsx` and menu entry in `apps/admin/src/layout/AdminLayout.tsx`
- [x] T038 [US3] Add `apps/api-go/tests/feature/sign_in_platform_test.go` (two organizations' members, no organization revealed, non-administrators refused, partner identity) and `apps/admin/e2e/sign-in-apps.spec.ts`

## Phase 6: User Story 4, sign-out (P4, PR 6)

**Goal**: signing out reaches both sides.

**Independent test**: quickstart scenario 13.

- [X] T039 [US4] Write `GET` and `POST /oauth/logout` in `apps/api-go/domain/agents/signout.go` as the contract says, list it in `contracts/openapi/unlisted-routes.json`, add `end_session_endpoint` to discovery, and a confirmation page in `apps/portal/src/sign-in-apps/SignOutPage.tsx`
- [X] T040 [US4] End the session's sign-ins from `Logout` in `apps/api-go/domain/authentication/session.go` and those of a kept sign-in from `endKeptRecord` in `kept.go`, refusing their renewal
- [X] T041 [US4] Write `apps/api-go/domain/signin/ending/` and `notices.go`: rows on sign-out, member removal, disconnect and turning off; the logout token of the contract; delivery only to `https` on a return address's host, resolving to public addresses, connected at the address checked, no redirect; tries after 10, 30, 120 and 600 seconds; pruned after 30 days
- [X] T042 [US4] Run the notice delivery in the loop of `apps/api-go/commands/webhooks.go`, and show the address field and last failure in `apps/portal/src/sign-in-apps/ApplicationsPage.tsx`
- [X] T043 [US4] Add `apps/api-go/tests/feature/sign_in_logout_test.go`: hints, unregistered return addresses, renewal after sign-out, private and unrelated notice hosts refused, retries, and that an unreachable application never blocks sign-out

## Phase 7: Polish (PR 7)

- [X] T044 [P] Write `docs/features/sign-in-apps.md`, link it from `docs/README.md`, and note identity in `docs/features/integrations.md` and `agents.md`
- [X] T045 [P] Write the connecting guide `apps/docs/src/content/docs/docs/developers/sign-in.mdx` (values to paste, Grafana and `oauth2-proxy` examples with `example.com` hosts)
- [X] T046 [P] Add `apps/api-go/resources/help/sign-in-apps.md` and its contexts in `contexts.json`, so the assistant can explain it
- [X] T047 Run every scenario of [quickstart.md](quickstart.md) with Grafana, `oauth2-proxy` and `openid-client`. Done on a separate copy of the stack with Grafana 12.2, `oauth2-proxy` 7.15.6 with the guide's settings, and `openid-client` 6.9.1 on a server and in a page. It found that a client ID and secret form-encoded in the `Basic` header were refused; fixed
- [X] T048 With the owner's approval to download it, run the OpenID Foundation Basic OP conformance plan and record the result; mark ADR-079 Accepted. Suite 5.3.6, no failures: [results](../../docs/features/sign-in-apps.md#conformance). It found that `POST /oauth/authorize` was refused; fixed

## Dependencies and order

- Phase 2 before any story. PR 1 before PR 2.
- US1 (PR 2, then PR 3) is the first usable slice.
- US2 follows US1 and must ship before the switch is on anywhere live.
- US3 and US4 each need US2 and are independent of each other.

**Parallel**: T008 and T009; T013 and T014; T022 beside the API work once the contract
(T011) is written; T044 to T046.

## Implementation strategy

The smallest useful delivery is Phases 2 to 4: an organization's members sign in to its
application, and it can be withdrawn. Platform applications and sign-out follow as
separate pull requests without changing what shipped.
