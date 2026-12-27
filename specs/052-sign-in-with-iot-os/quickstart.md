# Quickstart: validating Sign in with IoT OS

Run against the rebuilt local stack with the switch on and the Passport keys set. Use
two organizations and, in each, one administrator and one viewer, with test accounts.
Behaviour is defined in [the contract](contracts/sign-in-provider.md) and
[the data model](data-model.md).

## Setup

1. Set `IOT_SIGN_IN_APPLICATIONS_ENABLED=true` in the local env file and rebuild `api`,
   its workers and `portal`.
2. `GET /.well-known/openid-configuration` answers with the configured issuer, also
   when the request's `Host` header names something else.

## Scenarios

| # | Do | Expect |
|---|---|---|
| 1 | As organization A's administrator, register an application and connect a Grafana container to it with only the values shown | Under 10 minutes; the secret is shown once |
| 2 | Sign in to Grafana as A's viewer, signed out of the portal | Portal sign-in (with two-step if set), approval page naming A, back in Grafana as that person |
| 3 | Sign out of Grafana only, sign in again | No password, no approval, under 3 seconds |
| 4 | Try as a member of organization B only | A page explaining why; Grafana receives `access_denied` and no identity |
| 5 | Call `/mcp`, an integration route and `/api/v1/me` with Grafana's access token | 401 every time |
| 6 | Remove the viewer from A, then renew and call userinfo | Both fail; sign-in is refused |
| 7 | Turn the application off, replace its secret, remove it | Each stops sign-in as the spec says; the activity log names who |
| 8 | Run `agents:prune` with the clock a day ahead | The application and its client remain |
| 9 | Try to connect the application's client through the agent consent endpoint | Refused |
| 10 | As a super administrator impersonating someone, start a sign-in | Refused |
| 11 | Register a platform application, sign in as members of A and B | Identity only, no organization |
| 12 | Connect a browser application with no secret (`openid-client` in a page) | Works with PKCE; without PKCE it is refused |
| 13 | With a sign-out notice address: sign out through the application, sign out of the portal, remove a member | The session ends and returns only to a registered address; renewal fails; a valid logout token arrives within a minute each time |
| 14 | Turn the switch off | Every route answers 404; agents and partner connections behave as before |

## Other products and conformance

- Connect Grafana, `oauth2-proxy` and the `openid-client` library (SC-003).
- Run the OpenID Foundation conformance suite's Basic OP plan against the local
  stack. It is downloaded to run, so ask the owner first. Record the result in the
  pull request.

## Checks

```bash
./taskw lint
```

```bash
./taskw test
```

The API's own commands are in [its rules](../../apps/api-go/AGENTS.md#commands).
