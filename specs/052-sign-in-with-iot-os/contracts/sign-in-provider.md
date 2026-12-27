# Contract: the sign-in provider

`{issuer}` is the platform's configured address (`APP_URL`). Every route answers 404
while the switch is off.

## Discovery, `GET /.well-known/openid-configuration`

```json
{
  "issuer": "{issuer}",
  "authorization_endpoint": "{issuer}/oauth/authorize",
  "token_endpoint": "{issuer}/oauth/token",
  "userinfo_endpoint": "{issuer}/oauth/userinfo",
  "jwks_uri": "{issuer}/oauth/jwks",
  "end_session_endpoint": "{issuer}/oauth/logout",
  "scopes_supported": ["openid", "profile", "email", "offline_access"],
  "claims_supported": ["sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "sid", "name", "email", "email_verified"],
  "response_types_supported": ["code"],
  "response_modes_supported": ["query"],
  "grant_types_supported": ["authorization_code", "refresh_token"],
  "subject_types_supported": ["public"],
  "id_token_signing_alg_values_supported": ["RS256"],
  "code_challenge_methods_supported": ["S256"],
  "token_endpoint_auth_methods_supported": ["client_secret_basic", "client_secret_post", "none"],
  "prompt_values_supported": ["none", "login", "consent", "select_account"],
  "claims_parameter_supported": false,
  "request_parameter_supported": false,
  "request_uri_parameter_supported": false,
  "backchannel_logout_supported": true,
  "backchannel_logout_session_supported": true
}
```

`/.well-known/oauth-authorization-server` is unchanged.

`GET /oauth/jwks` answers `{"keys":[{"kty":"RSA","use":"sig","alg":"RS256","kid":"…","n":"…","e":"AQAB"}]}`.

## Authorization

`GET /oauth/authorize?response_type=code&client_id=…&redirect_uri=…&scope=openid profile email&state=…&nonce=…`

`POST` with the same parameters as a form is answered with a 303 to the `GET`, since a
form sent from another site carries no session cookie. Parameters the authorization does
not use are not repeated.

| Situation | Answer |
|---|---|
| Unknown client, an application turned off, or a return address not registered | a portal page that explains (`/authorize?problem=unknown_application`, `application_off`, `return_address`); never a redirect to the given address |
| No `openid` scope, sign-in client | `invalid_scope` to the application |
| Not signed in | the portal's sign-in, then back here |
| Not admitted (not a member) | a portal page that explains, with a way back that sends `access_denied` |
| Approval covers the request, or the application is trusted | a code, with no page |
| Otherwise | the portal's approval page |
| `prompt=none` and a page would be needed | `login_required`, `consent_required`, `interaction_required` (two-step not set up) or `access_denied` (not admitted) |
| `prompt=login`, or `max_age` exceeded | the portal asks for the password or passkey again (`/authorize?again=1&return=…`); the person's other work here is not signed out |
| `prompt=consent`, `prompt=select_account` | the approval page, which offers another account |
| An unknown scope | ignored; the token answer's `scope` says what was given |
| `request` or `request_uri` | `request_not_supported`, `request_uri_not_supported` |

`code_challenge` is required (S256) for an application without a secret. A code works
once, for 10 minutes; offering a used one again revokes what the person holds for that
application.

## Token

The existing endpoint and errors. For a request with `openid`, the answer adds
`id_token` and `scope`, on the first exchange and on renewal. It is limited to 300
requests a minute for each application and address. Renewal fails with `invalid_grant`
when the person is no longer admitted.

ID token, lifetime 1 hour:

```json
{
  "iss": "{issuer}", "sub": "42", "aud": "{client_id}", "exp": 0, "iat": 0,
  "auth_time": 0, "nonce": "…", "sid": "…",
  "name": "A. Person", "email": "person@example.com", "email_verified": true
}
```

`sub` is the user id as text. `name` needs `profile`; the email claims need `email`.
`nonce` is absent on renewal.

## Identity, `GET` or `POST /oauth/userinfo`

Bearer access token. Answers `sub` and the claims its scopes allow. 401 with
`WWW-Authenticate: Bearer error="invalid_token"` for a token that is expired, revoked,
not a sign-in or identity token, or whose person is no longer admitted.

These access tokens are refused by `/mcp`, the integration API and every other route.

## Sign-out, `GET` or `POST /oauth/logout`

Parameters: `id_token_hint`, `client_id`, `post_logout_redirect_uri`, `state`. A `POST`
is sent on to the same address as a `GET`: a form from another site carries no session
cookie, so only the `GET` can tell who is signed in.

- A hint signed by this platform (expired is accepted) for the person signed in: the
  session ends at once.
- No hint, or one that does not match (another person's, or of another `client_id`): a
  portal page, `/sign-out`, asks the person first.
- Nobody signed in: nothing is asked.
- The person returns to `post_logout_redirect_uri` only if it is registered for the
  hint's application; otherwise to the portal's sign-in page.

## Sign-out notice

`POST {backchannel_logout_uri}`, `application/x-www-form-urlencoded`,
`logout_token=<JWT>` with `typ: logout+jwt`:

```json
{
  "iss": "{issuer}", "aud": "{client_id}", "iat": 0, "exp": 120, "jti": "…",
  "sub": "42", "sid": "…",
  "events": {"http://schemas.openid.net/event/backchannel-logout": {}}
}
```

`exp` is two minutes after `iat`. `sid` is left out when every sign-in of the person to
the application ended at once (disconnected, removed, application turned off).

2xx is delivered. Anything else is retried after 10, 30, 120 and 600 seconds, and never
more than a day after the sign-out. An address that is not on a return address's host any
more, or that resolves to a private address, is given up at once. Signing out never waits
for a notice. The application's `sign_out_notice_failure` says when the last one did not
arrive.

## Management and consent operations (OpenAPI)

| Operation | Who |
|---|---|
| `GET`, `POST /v1/organizations/{organization}/sign-in-applications` | `SignInApplication.manage` |
| `PATCH`, `DELETE /v1/organizations/{organization}/sign-in-applications/{uuid}` | same |
| `POST .../{uuid}/secret`, `GET .../{uuid}/sign-ins` | same |
| `GET`, `POST /v1/admin/sign-in-applications`; `PATCH`, `DELETE .../{uuid}`; `POST .../{uuid}/secret` | platform administrators |
| `GET /v1/sign-in-authorizations/current`; `POST .../approve`, `.../deny` | the signed-in person, never while impersonating |
| `GET /v1/me/sign-in-approvals`; `DELETE .../{uuid}` | the person |

Creating answers `client_id`, `client_secret` (only here and on replacing it) and the
`issuer`. The admin list includes organizations' applications, which an administrator
may turn off but not edit; their organization cannot turn them on again. `trusted` is
for a super administrator to set when registering, and cannot change; only a super
administrator changes or removes such an application.

## Partner applications asking who the person is

A partner client (ADR-033) may add `openid`, `profile` and `email` to its scopes. The
connect page names what it learns, and one approval covers both. The token answer then
has `id_token` and `scope`, and the identity endpoint answers, while the connection is
live, the organization allows partner applications and the person is a member. When one
of those stops, only the identity stops: its tokens are refused where they always were.
The ID token has no `sid`. An AI agent's client that asks for `openid` gets
`invalid_scope`.
