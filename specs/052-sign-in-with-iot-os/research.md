# Research: Sign in with IoT OS

Read from `main` at `cfeeb15e`.

## What exists

- `GET /oauth/authorize` and `POST /oauth/token` (`apps/api-go/domain/agents`), with the
  authorization code, refresh and client credentials grants, `prompt=none` and
  `prompt=login`, and RS256 JWT access tokens whose `sub` is the user id.
- A code is a sealed JSON payload; refresh tokens rotate and last 90 days.
- A person signs in on the portal and approves on `/connect`. The authorize route
  already requires a required second step to be set up and refuses impersonation.
- Partner clients are made by an organization; agent clients register themselves.

## What is missing

Identity scopes, ID tokens, an identity endpoint, published keys, OpenID discovery,
sign-out, a remembered approval, a sign-in time in the session, and cross-origin
headers on `/oauth/*`.

## R1. Build on the existing server

**Decision**: add OpenID Connect to the API's own OAuth server.
**Why**: one account, one service, and the code, keys and sign-in already exist. A
single VM or on-premise deployment runs nothing new.
**Alternatives**: Keycloak or Authentik in front (accounts and two-step would move);
a hosted service (ADR-048); a Go provider library (it would replace the token code
that agents and partners depend on, a larger change than adding the claims).

## R2. A new kind of client

**Decision**: a sign-in application is its own table pointing at `oauth_clients`; the
kind is decided in one function.
**Why**: the code today calls every client that is not a partner an **agent**. A
sign-in client that reached the agent consent could be connected at `read`, and
`agents:prune` would delete it after a day. Both are closed in PR 1, before anything
can create one.
**Alternatives**: a `kind` column on `oauth_clients` (the table is shared Passport
shape; the existing kinds are already derived from who points at it).

## R3. PKCE

**Decision**: required, S256 only, for applications without a secret; accepted and
verified for applications with one.
**Why**: OpenID's basic conformance profile and several products send none for server
applications. The secret already stops a stolen code being redeemed, and `nonce` binds
the ID token to the request.
**Alternative**: require it for all, and accept that some products cannot connect.

## R4. Scopes

**Decision**: `openid`, `profile`, `email`, and `offline_access` (accepted, changes
nothing: renewal is always given). Unknown scopes are ignored for sign-in clients, as
the standard asks. Partner clients may add the identity scopes. Agent clients may not.
**Why**: today an unknown scope is an error; products routinely ask for more than the
provider has.

## R5. Issuer and addresses

**Decision**: the issuer is `APP_URL`, the API's address on the platform's domain.
**Why**: `address()` builds discovery from the request's host, which a client can set.
An issuer must be one fixed string. Custom domains already refuse `oauth/*` and
`.well-known/*` (ADR-050), and the session cookie covers the platform's domain, so a
person signed in to the portal is signed in here.

## R6. Keys and tokens

**Decision**: ID and logout tokens are signed with the Passport key, with a `kid` that
is the public key's thumbprint; `/oauth/jwks` publishes that key. ID tokens carry no
`jti`, so the platform's own bearer check never accepts one.
**Why**: one key to manage. A replaced key is published under a new `kid`, and
applications fetch the set again. Replacing it ends access tokens, as it does today.

## R7. Approval and silent sign-in

**Decision**: approvals are kept in their own table. `prompt=none` with a live session
and a covering approval returns a code with no page. `prompt=consent` shows the page.
`max_age` compares with the session's sign-in time, which every sign-in path now
records; a session without one is asked to sign in again when `max_age` is asked.

## R8. Sign-out notices

**Decision**: back-channel logout. Notices are rows, sent by the worker that already
sends webhooks, five tries over about thirteen minutes. The address must be `https`,
on the same host as one of the application's return addresses, resolve only to public
addresses, be connected to at the address checked, and follow no redirect.
**Why**: the address comes from a customer. The webhook sender's public-address check
is reused; its operator allow-list is not, and the same-host rule takes its place.
**Alternatives**: front-channel logout through frames (blocked by browsers); no notice.

## R9. Rate limits

**Decision**: the token and identity endpoints count a sign-in application per
application and address, 300 a minute. Other clients keep 60 a minute per address.
**Why**: a server application sends every person's request from one address.

## R10. Cross-origin

**Decision**: discovery, the key set, token and identity answer any origin without
credentials.
**Why**: browser applications call them. None of them reads a cookie.

## R11. Who manages

**Decision**: a new permission, `SignInApplication.manage`, given by migration to every
role that holds `Organization.update`. Platform applications need
`PlatformAdministration.manage-organizations`; only a super administrator marks one as
the operator's own, because that skips every person's approval.
