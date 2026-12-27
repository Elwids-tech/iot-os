# Sign-in apps

Other applications can sign people in with their account here: "Sign in with IoT OS".
The API is an OpenID Connect provider for them. An application learns who the person
is and nothing else; it gets no access to devices, data or the API. Design and
decisions: [spec 052](../../specs/052-sign-in-with-iot-os/spec.md),
[ADR-079](../adr/ADR-079-sign-in-with-iot-os.md) and the
[protocol contract](../../specs/052-sign-in-with-iot-os/contracts/sign-in-provider.md).

Code: API [`domain/signin`](../../apps/api-go/domain/signin), with the endpoints under
`/oauth` in [`domain/agents`](../../apps/api-go/domain/agents), which AI agents and
partner connections share; portal
[`src/sign-in-apps`](../../apps/portal/src/sign-in-apps).

An application that must also read data or send commands is an
[integration application](integrations.md), a separate thing with its own token.

## Switching it on

A super administrator turns **Sign-in apps** on in the admin app, under
[Platform features](platform-settings.md). It starts as `IOT_SIGN_IN_APPLICATIONS_ENABLED`
says (`false`). While it is off, every route answers 404 and neither app shows anything
about it, except the switch. It needs:

- `APP_URL`, the public address of the API. It is the **issuer** that every application
  is set up with, so changing it later means setting each of them up again.
- the Passport key pair that signs [agents' tokens](agents.md). It also signs ID tokens
  and sign-out notices; its public half is published at `/oauth/jwks`. Replacing
  the keys needs no change in any application.

A portal address of a brand's own ([branding](branding.md)) does not serve it: people
who use one sign in at the platform's address.

## Who runs an application, and who may sign in

| | An organization's | The platform's |
| --- | --- | --- |
| Managed in | Portal, **Settings → Sign-in apps** | Admin, **Sign-in apps** |
| By | `SignInApplication.manage` | Those who manage organizations |
| Admits | The organization's current members | Every account |
| Limit | 50 | none |

Whether a person is admitted is read from the database at sign-in, at every renewal and
at every identity request, never from a token. Nobody signs in to an application while
an administrator is impersonating them.

A super administrator can mark a platform application **trusted**: people are signed in
to it without being asked to approve it. The admin app also lists every organization's
applications and can turn one off; only the platform can then turn it on again.

Registering gives an issuer, a client ID and, for an application that runs on a server,
a secret that is shown once. One in a browser or on a phone has no secret and must use
PKCE. Return addresses must match exactly, and must be `https` unless they are on
`localhost`.

## What the person sees

1. The application sends them to the portal, which signs them in as usual, with the
   second step or a passkey. Someone already signed in skips this.
2. The first time, a page names the application, who registered it, where it leads and
   what it learns: name, email and a stable identifier. They approve or cancel. The
   approval is remembered until they disconnect, the application asks for more, or it
   goes unused for 90 days.
3. They are back in the application.

**Security → Apps you sign in to** lists the applications a person approved and
disconnects them.

## When a sign-in ends

An application renews a sign-in for at most 90 days between uses. It can no longer once:

- the person signs out in the browser they signed in with, signs out everywhere else or
  resets their password
- they disconnect the application, or leave the organization
- the application is turned off or removed

The application's own session is its own: it may keep somebody signed in until it asks
again. Two optional settings close that gap:

- **Sign-out return addresses.** The application sends the person to `/oauth/logout`,
  which signs them out here and returns them. With the ID token as a hint nothing is
  asked; without one, a page asks first.
- **Sign-out notice address** (back-channel logout). The platform tells the application
  when a sign-in ends. `webhooks-worker` sends the notices: five tries over about
  thirteen minutes, only to `https` on the host of a return address and only if it
  resolves to a public address. The list says when the last one did not arrive.

## Records

Registering, changing, turning on or off, replacing a secret and removing are in the
[activity log](activity-log.md). **Who signed in** lists an application's sign-ins.
`agents:prune` removes lapsed approvals, ended sign-ins after 90 days and notices after
30 days, and never an application.

## Conformance

The OpenID Foundation's conformance suite 5.3.6 was run against the API on 2026-12-27
(static clients, `code` flow). Nothing failed. This is our own run, not a certification,
which the Foundation issues.

| Plan | Tests | Passed | Warnings | Skipped | Screens a person judges |
|---|---|---|---|---|---|
| Basic OP | 35 | 21 | 6 | 4 | 4, as they should be |
| Config OP | 1 | 1 | | | |
| RP-initiated logout | 11 | 3 | | | 8, as they should be |
| Back-channel logout | 2 | 2 | | | |

The warnings are choices, each allowed by the standard:

- The ID token holds the name and email too, so a product that never asks the identity
  address still has them.
- An account has only a name and an email, so `profile` gives only `name`.
- The `claims` parameter and `acr_values` are ignored.
- The identity address takes the access token in the `Authorization` header only.

Skipped are the `address` and `phone` scopes, which do not exist here, and signed or
unsigned request objects, which are refused as the standard says.

The suite needs `https` addresses for the API and the portal, and it runs in a
container, so both names must lead to the host from there. Its notice test needs a
worker that may reach a private address: never change that check for it, build one apart.

Connecting a product: the public guide,
[Sign people in with their account](../../apps/docs/src/content/docs/docs/developers/sign-in.mdx).
