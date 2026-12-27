# Implementation Plan: Sign in with IoT OS

**Branch**: `spec/052-sign-in-with-iot-os` | **Date**: 2026-12-26 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/052-sign-in-with-iot-os/spec.md`

## Summary

The Go API's OAuth server learns OpenID Connect. A new kind of client, the **sign-in
application**, gets an ID token and can ask who the person is, and nothing else.
Organizations register their own; platform administrators register applications open to
everyone. The server gains discovery, published keys, an identity endpoint, sign-out
and sign-out notices. The portal gains the approval page and the management pages.

The work is mostly in the API, on code that already issues tokens
(`domain/agents`), with a new domain `domain/signin` for applications, approvals and
sign-ins. No new Go module, service or container. The runtime is untouched.

## Technical Context

**Language/Version**: Go 1.27 (API, Laravel Go); TypeScript, React 19 (portal, admin)

**Primary Dependencies**: what the API already uses. Tokens are signed by
`support/passport`; no OpenID library is added

**Storage**: PostgreSQL 17, four new tables in `public` ([data model](data-model.md))

**Testing**: Go feature tests on a throwaway TimescaleDB; contract conformance; mocked
Playwright for the portal and admin; live checks in [quickstart.md](quickstart.md)

**Target Platform**: the existing single-node Compose deployment

**Project Type**: web application (API and two React apps)

**Performance Goals**: an approved, signed-in person is back in the application in under
3 seconds (SC-002); a sign-out notice leaves within a minute

**Constraints**: the issuer is the configured platform address (`APP_URL`), never the
request's host; identity tokens open nothing on the platform; agent and partner
behaviour is unchanged

**Scale/Scope**: tens of applications per deployment, thousands of people

## Constitution Check

| Principle | Result |
|---|---|
| I. Control plane owns intent | Pass. All in the API; the runtime is not involved. |
| II. Immutable versions | Not affected. |
| III. Tenant isolation | Pass with tests required: another organization cannot read, change or sign in through an application; membership is read at every step, never taken from a token. |
| IV. Contracts first | Pass. Management and consent operations go into the OpenAPI contract and `api-client`; the protocol endpoints are unlisted routes with their own tests. |
| V. AI proposes, people approve | Pass. No tool registers, changes or approves an application. |
| VI. Never invent state | Pass. An unconfirmed email is reported as unconfirmed. |
| VII. Durable, idempotent messaging | Pass. Sign-out notices are rows, retried a limited number of times, each with a unique id, and pruned. |
| VIII. One design system | Pass. Lists use `CollectionPage` and `DataTable`. |
| IX. Verified where it runs | Pass. Verified with off-the-shelf products against the rebuilt stack. |

No violations. ADR-079 records the decisions and amends ADR-018 and ADR-033.

**After design**: unchanged.

## Design in brief

### The three kinds of client

Every OAuth client is exactly one of these, decided in one function:

| Kind | Known by | Consent | May get |
|---|---|---|---|
| Sign-in | a row in `sign_in_applications` | the sign-in approval | identity |
| Partner | `integration_applications.oauth_client_id` | the existing connect page | `operate`, and identity if it asks |
| Agent | neither | the existing connect page | `read`, `draft` |

Three places must learn the new kind **before any sign-in application can exist**, or
it would be treated as an agent:

1. The agent consent endpoints refuse a sign-in client.
2. `agents:prune` keeps it (today it deletes unconnected authorization-code clients
   after a day).
3. The bearer check behind `/mcp` and the integration API (`integrations.PersonFor`)
   treats its tokens as no person at all.

### Endpoints

| Route | Purpose |
|---|---|
| `GET /.well-known/openid-configuration` | discovery (new) |
| `GET /oauth/jwks` | the public signing key with its `kid` (new) |
| `GET /oauth/authorize` | existing; branches by the client's kind |
| `POST /oauth/token` | existing; adds the ID token and the membership check on renewal |
| `GET`, `POST /oauth/userinfo` | who the token is for (new) |
| `GET`, `POST /oauth/logout` | sign out from an application (new) |

Details, claims and errors are in [contracts/sign-in-provider.md](contracts/sign-in-provider.md).

### Switch

`IOT_SIGN_IN_APPLICATIONS_ENABLED`, off by default, read into `settings.SignInApps`.
The shared authorize and token routes pass while any of the three switches is on. If
spec 049 has merged when PR 1 starts, it is a setting there instead of a variable.

## Project Structure

### Documentation (this feature)

```text
specs/052-sign-in-with-iot-os/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/sign-in-provider.md
├── checklists/requirements.md
└── tasks.md
```

### Source Code (repository root)

```text
apps/api-go/
├── domain/signin/              # new: applications, approvals, sign-ins, notices, consent
│   └── ending/                 # ends sign-ins and writes their notices, for every caller
├── domain/agents/              # authorize, token, sign-out, discovery, prune learn the new kind
├── domain/integrations/        # PersonFor refuses sign-in tokens
├── domain/authentication/      # sign-in time, sign-out hooks
├── domain/administration/      # removing a member ends their sign-ins
├── domain/authorization/       # SignInApplication.manage
├── domain/audit/               # words for the new actions
├── support/outbound/           # requests that may only reach public addresses
├── support/passport/           # signing the ID and logout tokens, the public key set
├── database/platform/          # one migration
├── resources/help/             # sign-in-apps.md
└── routes/
apps/portal/src/sign-in-apps/   # organization settings page, approval page
apps/portal/src/account/        # applications a person signed in to
apps/admin/src/pages/           # platform sign-in applications
contracts/openapi/              # management and consent operations, unlisted routes
packages/api-client/            # calls and types
docs/features/sign-in-apps.md
apps/docs/                      # the connecting guide
deploy/                         # the switch in compose and environment.example
```

**Structure Decision**: a new `domain/signin` keeps applications and approvals out of
`domain/agents`, which stays the OAuth server and calls into it.

## Delivery

Each pull request starts from `main`. None is stacked.

| PR | Content | Visible change |
|---|---|---|
| 0 | These documents | none |
| 1 | Tables, permission, switch, the three guards above | none |
| 2 | Organization applications in the API; discovery, keys, authorize, approval, ID token, identity (US1) | API only, switch off |
| 3 | Portal: managing applications and the approval page (US1) | behind the switch |
| 4 | Turning off, removing, replacing a secret, disconnecting, member removal, activity log, sign-in list (US2) | behind the switch |
| 5 | Platform applications, the admin page, partner applications asking for identity (US3) | behind the switch |
| 6 | Sign-out and sign-out notices (US4) | behind the switch |
| 7 | Guide, help, feature doc, conformance and off-the-shelf checks | docs |

The switch stays off on any live deployment until PR 4 has shipped there: nobody relies
on sign-in they cannot withdraw.

## Judgement calls for the owner

- **A secret, not PKCE, protects server applications.** PKCE is required only for
  applications without a secret. Requiring it for all would lock out products that do
  not send it and fail the standard's basic checks ([R3](research.md#r3-pkce)).
- **A sign-out notice must go to a host the application already returns to**, on a
  public address. Webhooks use an operator's allow-list instead; that would make every
  customer registration an operator task ([R8](research.md#r8-sign-out-notices)).
- **Signing out of the platform ends renewals** made in that browser session.

## Complexity Tracking

No violations.
