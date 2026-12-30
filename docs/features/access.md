# Access: authentication, organizations, roles

How people sign in, how organizations manage their members and roles, and how
platform administrators set what each organization may use. Machine access is in
[integrations](integrations.md).

Code: API [`domain/authentication`](../../apps/api-go/domain/authentication),
[`domain/administration`](../../apps/api-go/domain/administration),
[`domain/authorization`](../../apps/api-go/domain/authorization),
[`domain/access`](../../apps/api-go/domain/access); portal
[`src/members`](../../apps/portal/src/members), [`src/settings`](../../apps/portal/src/settings);
admin [`apps/admin`](../../apps/admin); shared auth pages
[`packages/auth`](../../packages/auth). Decision: [ADR-008](../adr/ADR-008-laravel-sanctum-authentication.md).

## Signing in

The portal and admin use sessions: an HTTP-only session
cookie plus CSRF protection (`/sanctum/csrf-cookie`). Browsers never hold bearer
tokens. Allowed origins come from `SANCTUM_STATEFUL_DOMAINS` and
`CORS_ALLOWED_ORIGINS`; change them together with the frontend URLs. Use the same
hostname (`localhost` or `127.0.0.1`) in every tab so cookies are shared.

- `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/me`
  (returns the user's integer `id`, organizations and capabilities).
- `GET /api/v1/organizations/{organization}/context` returns the organization's
  capabilities, which the UI uses to show or hide features. The API enforces the
  same rules independently.

### On a billing account's address

A billing account can serve the portal on its own address
([branding](branding.md#portal-addresses), spec 036). There:

- only people in that account's organizations, and people with a platform role, can
  sign in; others get `403 not_available_here` after a right password and second step;
- `GET /api/v1/me` lists only that account's organizations and carries
  `address { kind, host }` (null on the platform's own address);
- another account's organization answers `404 not_available_here`;
- sign-up is closed, and an invitation is accepted only into the account's
  organizations.

A name under the platform's domain shares the platform's session cookie, kept sign-in
and passkeys, so someone signed in at the platform's address is signed in there too if
they belong. The rule above is checked on every request.

### A session that changes under an open page

A session that ends under an open portal page keeps the page behind **Restore your
session**, so unsaved work survives. The session is the browser's, so tabs tell each
other about sign-ins and sign-outs:

- Signing out in one tab shows sign-in in the others, with nothing left behind it. A tab
  the browser had put to sleep hears of it late, so it first asks who is signed in now:
  the same person keeps the page as it was, and no answer within three seconds clears it.
- A sign-out the server did not accept says why and changes nothing, there or in other
  tabs: push and the remembered organization stay.
- Restoring the session in one tab closes the dialog in the others.
- Someone else signing in reloads the others as that person.

A tab also reads `GET /api/v1/me` again when it becomes visible, for changes made
where it cannot hear them (the admin app). While impersonating there is no password
to ask for: a session that ended shows sign-in.

A tab already on the sign-in page does not notice a sign-in in another tab: sign in
there, or reload it. The exception is the sign-in page that took an open page's place
because an impersonation ended or the address refuses the account: it keeps nothing
of that person's, and reloads for whoever signs in next.

### Keep me signed in

The portal's sign-in and its **Restore your session** dialog offer **Keep me signed
in**, off by default, with the hint *Don't tick this on a shared device.* Without it
the session ends after 2 hours idle, as before. With it, that browser or installed app
stays signed in for 30 days from sign-in, however long it sits idle
([spec 033](../../specs/033-pwa-web-push/spec.md) FR-011a, research R11).

- `POST /api/v1/auth/login` takes `remember: true`. It creates a `kept_sign_ins` row
  and sets the `iot_kept` cookie (`{uuid}.{secret}`, encrypted, HttpOnly, on the
  session's domain with its Secure and SameSite flags). Only the secret's SHA-256 is
  stored.
- `ResumeKept` ([`kept.go`](../../apps/api-go/domain/authentication/kept.go)), which runs right after the session,
  signs a portal or admin request that has lost its session back in from a live
  record, and signs a session out as soon as its record has ended or expired. It
  ignores bearer tokens and requests that are not from a stateful frontend.
- The 30 days run from sign-in and use never extends them. Signing out on that browser
  ends only its record (`signed_out`); other devices stay signed in. A password reset
  ends every record of the person (`password_reset`). Signing in again on the browser
  replaces its record. Removing a push device will end the record linked to it
  (`device_removed`, pull request 5 of spec 033).
- The admin app shares the session cookie's domain, so a browser kept signed in on the
  portal is signed in to the admin app too, as the shared session already is within
  its 2 hours ([ADR-047](../adr/ADR-047-progressive-web-app-before-native-apps.md)).
  The admin sign-in has no checkbox.
- `auth:prune-kept-sign-ins` runs daily at 03:55 UTC and deletes records that ended or
  expired more than 30 days ago.

### Two-step sign-in

A person can turn on two-step sign-in, with codes from an authenticator app and
one-time recovery codes. A right password then only starts a pending sign-in; the
session begins after a valid code
([spec 034](../../specs/034-two-factor-passkeys/spec.md),
[ADR-048](../adr/ADR-048-two-step-sign-in-and-passkeys.md)). Code:
[`enrolment.go`](../../apps/api-go/domain/authentication/enrolment.go),
[`challenge.go`](../../apps/api-go/domain/authentication/challenge.go) and
[`codes.go`](../../apps/api-go/domain/authentication/codes.go).

- **Setup.** `POST /api/v1/me/two-step` returns a QR code (SVG), the setup key and the
  `otpauth://` URL. Starting again replaces an unconfirmed secret. Two-step takes
  effect only at `POST /api/v1/me/two-step/confirm` with a valid code. That response
  holds eight recovery codes, shown once.
- **Storage.** The secret and the recovery codes are encrypted with `APP_KEY` in
  `users.two_factor_secret` and `users.two_factor_recovery_codes`;
  `two_factor_confirmed_at` marks it on. A used recovery code is removed, not replaced.
- **Sign-in.** For a person with two-step on, `POST /api/v1/auth/login` answers
  `202 {"two_step_required": true, "expires_in": 300, "methods": [...]}` and stores
  `two_step.pending` in the session (who, **Keep me signed in**, expiry, wrong codes).
  `POST /api/v1/auth/two-step` takes `code` or `recovery_code`:
  - a valid one starts the session through `completeSignIn`, the same path as a
    password-only sign-in, which also issues the kept sign-in;
  - codes from the previous and next 30-second step are accepted, and a code that
    signed the person in is refused for the rest of its window;
  - five wrong codes, or 5 minutes, end the pending sign-in (`422`, `errors.pending`);
  - code attempts count toward the `login` limiter's per-account and per-address keys,
    so a password and four codes use up a minute's five tries.
- **Changes need the password again.** `POST /api/v1/auth/confirm-password` confirms
  it for 15 minutes (`auth.password_timeout`). Starting setup, new recovery codes and
  turning two-step off answer `423` without it.
- **Other sign-ins end.** Turning two-step on or off and new recovery codes end the
  person's other database sessions, kept sign-ins (`two_step_changed`) and their push
  devices. The browser making the change stays signed in (`endSignInsElsewhere`).
- **A password reset** never turns two-step off; the next sign-in still asks for a
  code.
- **Notices.** Each change, and each sign-in with a recovery code, emails the person
  (`SecurityChanged`, on the `alerts` queue) and writes a `person.*` entry to the
  [activity log](activity-log.md) with no organization, the person as subject and no
  secret.
- `GET /api/v1/me/security` reports whether two-step is on, when it was confirmed, how
  many recovery codes remain and whether it is required, plus the person's
  [passkeys](#passkeys). It never returns a secret, a code or credential material.

**Screens.** People manage two-step on the portal's **Account → Security** page
(`/account/security`, **Security** in the user menu). The admin app's user menu links
there as **Security settings**. The shared pieces are in `@iot-os/auth`:

- `TwoStepChallenge` is the code step. Both sign-in pages and the portal's
  session-restore dialog show it when `login()` throws `TwoStepRequiredError`. It
  offers only the methods the `202` lists, says how many tries are left, and sends the
  person back to the password on `errors.pending`, keeping the email and **Keep me
  signed in**. After a recovery code it shows how many are left, and with none left it
  links to the security page.
- `TwoStepSetup` shows the QR code as an `<img>` from a `data:` URL, never as injected
  HTML. It also shows the setup key and confirms a code. `RecoveryCodes` then shows
  the eight codes with **Copy** and **Download** (a `.txt` named after the deployment's
  host) and asks the person to confirm they saved them.
- `useConfirmedAction` runs a change. On `423` (`ConfirmationRequiredError`) it opens
  `ConfirmIdentityDialog` for the password, or **Use a passkey** when the person has
  one, and then retries the change.

The code field is the kit's `InputOTP` (`SixDigitCode`). The status uses the kit
values `enabled` ("On") and `not_set_up` ("Not set up"). The help guide is
`two-step-sign-in`.

### Passkeys

A person can add passkeys and sign in with one alone: the browser checks their
fingerprint, face or screen lock, and the passkey counts as both steps
([spec 034](../../specs/034-two-factor-passkeys/spec.md) US2,
[ADR-048](../adr/ADR-048-two-step-sign-in-and-passkeys.md)). The API checks
them in [`passkeys.go`](../../apps/api-go/domain/authentication/passkeys.go) with
[`go-webauthn`](https://github.com/go-webauthn/webauthn); the browser
side is `@laravel/passkeys`.

- **Relying party.** Passkeys are bound to `PASSKEYS_RP_ID`, the parent domain of the
  portal and admin app (the release's `DOMAIN`), so one passkey works in both. The
  allowed origins are `FRONTEND_URL` and `ADMIN_FRONTEND_URL`. Changing the domain
  makes every passkey stop working; people sign in with their password and code.
- **One domain each.** A passkey works only on the domain it was made on
  (`passkeys.relying_party_id`). On a billing account's
  [custom domain](branding.md#custom-domains) the relying party is that domain, so a
  person adds a passkey there to use one there; `GET /api/v1/me/security` lists each
  passkey's `relying_party_id` and whether it is `usable_here`, and options and
  verification consider only the request's domain. Names under the platform's domain
  share the platform's relying party. A person who must use two-step sign-in and whose
  only second step is a passkey from another domain is refused after a right password
  (`403 second_step_elsewhere`): the password alone never starts their session.
- **When they are offered.** Only when both front-end URLs are `https`, or their host
  is `localhost`. Otherwise every passkey route answers `404`,
  `GET /api/v1/me/security` says `unavailable_reason: "not_https"`, the sign-in pages
  hide the button, and existing passkeys no longer count toward two-step.
- **Sign-in.** `GET /api/v1/auth/passkeys/options` keeps WebAuthn request options in
  the session; `POST /api/v1/auth/passkeys` takes the browser's assertion and
  `remember`. A valid one starts the session through `completeSignIn`, like every other
  sign-in, so **Keep me signed in** issues a kept sign-in. It also replaces a pending password sign-in, and the password step's `202`
  lists `passkey` in `methods` for a person with two-step on who has a passkey. Both
  routes allow 6 requests a minute per address, each counted on its own.
- **Adding and removing.** `GET /api/v1/me/passkeys/options`, `POST /api/v1/me/passkeys`
  (`name`, 1 to 60 characters, and the attestation) and
  `DELETE /api/v1/me/passkeys/{passkey}` need a confirmation from the last 15 minutes.
  The browser is told to skip the person's existing passkeys, and one already
  registered to anyone is refused (`422`). Another person's passkey is not found.
  Adding or removing emails the person and writes `person.passkey_added` or
  `person.passkey_removed` with the name and never the credential; it does not end
  other sign-ins.
- **Confirming with a passkey.** `GET /api/v1/auth/confirm-passkey/options` offers
  only the person's own passkeys; `POST /api/v1/auth/confirm-passkey` confirms them
  for 15 minutes, as the password does. It answers `200 {"confirmed": true}` because
  the browser client reads a JSON body.
- **Storage.** The `passkeys` table holds the name, the credential id (unique), the
  public key credential, `last_used_at` and timestamps. The credential and its id never
  leave the API. The user handle is an HMAC of the person's id with
  `PASSKEYS_USER_HANDLE_SECRET`, generated once per deployment, so rotating `APP_KEY`
  leaves passkeys alone.

**Screens.** `PasskeySignInButton` (`@iot-os/auth`) sits below the password form on
both sign-in pages and in `TwoStepChallenge` (**Use a passkey instead**, or **Continue
with your passkey** when it is the only method). The email field carries
`autocomplete="… webauthn"`, so the browser also lists saved passkeys there. The button
hides when the browser cannot use passkeys or the API answers `404`, and closing the
browser's prompt shows no error. The portal's **Account → Security** page has a
**Passkeys** panel: a table of name, added and last used, **Add a passkey** with a
name, **Remove** with a confirmation, and the reason when passkeys can't be used here
(no HTTPS, or a browser without passkeys).

### Required two-step

Two-step sign-in is required for every super administrator and every person with
`PlatformAdministration.access`, and for every member of an organization that
requires it (spec 034, FR-020 to FR-023). A person in several organizations is
required everywhere if any one of them requires it.

- **Who.** `secondStepOf` ([`twostep.go`](../../apps/api-go/domain/authentication/twostep.go)) lists the reasons: `"platform"`, and each
  requiring organization by UUID and name. `GET /api/v1/me/security` reports them as
  `required` and `required_by`. It is read on every call, with no caching, so a change
  takes effect on the person's next request.
- **The gate.** `SetUp` ([`twostep.go`](../../apps/api-go/domain/authentication/twostep.go)) runs after the sign-in check. A
  person who is required and has no second step set up gets
  `403 {"code": "two_step_setup_required"}` from every session route except `me`,
  `me/security`, `me/two-step*`, `me/passkeys*`, `auth/confirm-password`,
  `auth/confirm-passkey*` and `auth/logout`.
  - It checks only browser sessions. Agent (`mcp`) tokens, application tokens and
    public routes never get this response.
  - It reads the person's own two-step columns first, so people who have two-step set
    up cost no extra query.
  - The OAuth authorize page (an agent connecting) redirects to the portal's setup
    instead.
  - The contract lists the `403` on every session operation outside that list.
- **It stays on.** `DELETE /api/v1/me/two-step` answers `409 two_step_required` while
  the person is required. An unconfirmed setup can still be discarded. When nobody
  requires it any more, the person may turn it off; nothing is turned off for them.
- **The organization setting.** `organizations.two_step_required` (off by default) is
  read by `GET /api/v1/organizations/{organization}/security` and changed by `PUT`.
  - Both need `Organization.update`. Someone outside the organization gets `404`.
  - The response holds `two_step_required`, `members_without_two_step` and
    `can_change`.
  - Changing it needs the actor's own second step (`409 two_step_setup_required`
    otherwise).
  - Each change records `organization.two_step_required_changed` in that
    organization's [activity log](activity-log.md), with the old and new value.
  - The organization context returns `two_step_required`, and each member in the
    member list returns `two_step_enabled`. Neither returns a secret.
- **Screens.**
  - `GET /api/v1/me` and the sign-in response carry `two_step_setup_required`, so both
    apps open setup straight after the password, even on a page that makes no other
    request.
  - The api-client turns the `403` into `TwoStepSetupRequiredError` and fires
    `iot-two-step-setup-required` on `window`.
  - The portal answers it by opening `/account/security/setup?return=<page>`, a
    full-page screen that has only setup and **Sign out**. Setup returns to the
    refused page, the admin app or the agent consent page; any other `return` goes to
    the portal's start.
  - The admin app sends the person to that portal page with its own address as
    `return`.
  - Organization settings → **Security** has the **Require two-step sign-in** switch
    and the count of members without it. It is disabled, with a link to the person's
    own security page, until the viewer has two-step set up.
  - The members table has a **Two-step** column.
  - On the person's own security page, a sentence says who requires it, and **Turn
    off** is not offered.
- **Passkeys count, when used.** A passkey satisfies the requirement while the
  deployment can offer passkeys (`twoStepSatisfied()`). A required person whose only
  second step is a passkey gets `202` with `methods: ["passkey"]` from a right password
  and no session, and finishes with the passkey (FR-022). If passkeys stop being
  available, they are sent to set up an authenticator app instead. The setup screen
  offers **Add a passkey instead** where passkeys can be used.

### Impersonation

A super administrator can sign in as someone else to see the portal as they do.

- **Starting.** Admin → **Users** → a person's row menu → **Impersonate**, then confirm.
  `POST /api/v1/admin/users/{user}/impersonation` with `return_url` (the admin page it
  started from) makes the person the session's user, and the admin app opens the
  portal. Only super administrators can start it (`403` otherwise). Themselves, another
  super administrator, or a second impersonation answer `422`.
- **One shared session.** The admin app and the portal share the API session, so
  impersonation lives in it (session key `impersonation`), and nothing
  else stores it. While impersonating, the admin app shows only **Leave impersonation**
  and **Open portal**.
- **Leaving.** The portal shows a banner on every page, and the sidebar's user menu
  has **Leave impersonation**. `DELETE /api/v1/auth/impersonation` signs the super
  administrator back in and answers `return_url`, which the app opens. A return address
  outside the platform's own apps (`ADMIN_FRONTEND_URL` and `SANCTUM_STATEFUL_DOMAINS`) falls
  back to the admin home.
- **Only while they may be signed in.** When the super administrator loses the role, or
  something ends their own sign-ins elsewhere (a password reset; two-step sign-in turned on,
  turned off or reset; new recovery codes), the browser's next request is signed out, along
  with what it kept and their push notifications there. It acts as neither of them any more.
- **Keep me signed in** stays the super administrator's while they act as someone: it
  never signs the browser in as that person. When the session lapses, or they leave, the
  browser is theirs again, and ending it ends the impersonation too. A sign-in in that
  browser ends the impersonation.
- **The person's security stays theirs.** Their two-step setup is not required, and a
  password the super administrator confirmed earlier does not carry over. Two-step,
  passkeys, password confirmation and agent consent answer `403 impersonating`
  (`authentication.Personal`). The browser does not sync push subscriptions for them.
- **Audit.** `user.impersonation_started` and `user.impersonation_ended` are recorded
  against the super administrator, however it ends. Only a session that lapses by itself,
  or that a reset of the person's own password ends, leaves no end. Events recorded as the person meanwhile carry
  `impersonated_by` with the super administrator's id.
- `GET /api/v1/me` carries `impersonation` (`impersonator` and `started_at`), or null.

### Signing up

A person can sign up for their own organization when platform staff open sign-up
([spec 035](../../specs/035-self-sign-up/spec.md),
[ADR-049](../adr/ADR-049-self-sign-up.md)). Code:
[`domain/signup`](../../apps/api-go/domain/signup).

- **Closed by default.** `sign_up_settings` holds one row: `open` (false), `free_beta`
  (true), `notify_push` (true), `notify_email` (false) and `daily_limit` (50), with a
  revision. `GET/PUT /api/v1/admin/sign-up-settings` is for super administrators only
  (`403` for everyone else, a stale `revision` answers `409`). Each change writes
  `sign_up_settings.updated` with the changed fields. `GET me` sends
  `capabilities.manage_sign_up` to super administrators.
- **The form.** `GET /api/v1/sign-up` returns `open`, `free_beta`, `password_min` and,
  while open, a `form_token`. `POST /api/v1/sign-up` takes `name` (up to 120),
  `email`, `password` with `password_confirmation` (12 to 256
  characters), `organization_name` (2 to 80), `form_token` and the hidden `website`.
  Names may not contain `<`, `>`, `://` or `www.`. A closed sign-up answers
  `403 sign_up_closed` before checking anything.
- **Nothing exists until the email is confirmed.** The submission stores a `waiting`
  row in `sign_ups` with the bcrypt hash and the SHA-256 of a 40-character token,
  emails a link to `${FRONTEND_URL}/sign-up/confirm#token=…` (24 hours, single use)
  and puts the sign-up's uuid in this browser's session (`sign_up.pending`). The answer
  is always `202 {state: "waiting"}`:
  - an address that already has an account gets an email saying so, and nothing is
    stored or tied to the session;
  - a new submission for a waiting address replaces it, so only the newest link works.
- **Resend.** `POST /api/v1/sign-up/resend` sends a new link for the session's waiting
  sign-up and stops the old one: not within 60 seconds of the last, and 5 an hour.
- **Opening the link.** `POST /api/v1/sign-up/confirm` with the `token` creates, in
  one transaction with the row locked:
  - the person (`email_verified_at` now);
  - a billing account named after the organization with their email as contact,
    with the person as its owner;
  - the organization under it, with the person as its Organization Admin.

  It then logs `sign_up.completed` and queues the welcome mail. A used link answers `410 used`, an expired one
  `410 expired`, an unknown or replaced one `404`, and an address that got an account
  meanwhile `409 account_exists` (the sign-up is then `refused`). Links work while
  sign-up is closed.
- **Who is signed in.** Only the browser whose session holds the sign-up, once
  (`signed_in_at`), within 60 minutes of completion, and only when the person has no
  second step. It goes through `completeSignIn`, like every other sign-in. Any other
  browser gets `signed_in: false` and signs in with the password. The waiting page polls
  `GET /api/v1/sign-up/status`, which answers `waiting` (with `resend_after`),
  `completed` (signing the browser in as above) or `refused`, and `404` without a
  sign-up in the session.
- **Signing in before confirming.** For an address with no account, a waiting sign-up
  whose password matches makes `POST /api/v1/auth/login` answer
  `403 sign_up_unconfirmed` and ties the browser to it, so it can resend.
- **Abuse.**
  - Limits: `sign-up` allows 5 an hour per address and 3 an hour per email;
    `sign-up-confirm` 10 a minute per address; `sign-up-status` 120 a minute per
    address. A `429` carries `retry_after`.
  - A filled `website`, or a `form_token` that is missing, forged, under 3 seconds or
    over 2 hours old, answers a generic `422` on `errors.form`.
  - Sign-ups started today (UTC), waiting or completed, at `daily_limit` answer
    `503 sign_up_paused` with `retry_after`.
  - Refusals are stored as `refused` with the reason and no password, for review.
- **The list.** `GET /api/v1/admin/sign-ups`
  (`PlatformAdministration.manage-organizations`) lists sign-ups newest first, with
  a `state` filter (`waiting`, `expired`, `completed`, `refused`; expired is a waiting
  sign-up whose link ran out) and `search` on name, email and organization name. It
  never returns the password or the token.
- **Pruning.** `sign-ups:prune` runs daily at 04:10 UTC. It deletes waiting sign-ups
  after 7 days and refused ones after 30. Completed ones stay as the record of where an
  organization came from.

### Password recovery

Both sign-in pages link to **Forgot password?**, hosted by the portal at
`/forgot-password`.

- `POST /api/v1/auth/forgot-password` always returns the same message. Limits:
  10 per minute per IP, 5 per hour per email, one email per account per minute.
- Links use `FRONTEND_URL` and carry the token in the URL fragment, so it stays out
  of server logs and referrers. Tokens are hashed, expire after 60 minutes and are
  single-use.
- Passwords need 12–256 characters. A reset rotates the remember token, deletes
  the person's database sessions, ends every kept sign-in, revokes their agent
  connections with those connections' access and refresh tokens, and requires
  a fresh sign-in.
- Reset mail goes through the `alerts` queue and `alerts-worker`; notification
  preferences never suppress it. Queued mail is encrypted with `APP_KEY`, so API and
  workers must share it.

## Organizations, members and roles

An organization is the tenant boundary. Every organization route resolves the
organization and requires membership (404 for unknown, 403 for non-members), then
checks a permission.

### Permissions

Permissions are enums under each domain's `Permissions/` directory:

| Family | Permissions |
| --- | --- |
| `Organization.*`, `User.*`, `Role.*` | View, create, update, delete members, roles and organization settings |
| `Device.*` | `view`, `manage`, `manage-connections`, `activate`, `command`, `move` ([devices](devices.md#permissions)) |
| `DeviceProfile.*`, `TransportBinding.manage` | Profile authoring and publication ([profiles](device-profiles.md#permissions)) |
| `Workflow.*` | `view`, `manage`, `activate` for DAG automations ([automation](automation.md#api)) |
| `Dashboard.*` | `view`, `create`, `manage` ([dashboards](dashboards.md#access-and-sharing)) |
| `Report.*` | `create`, `manage` ([reports](reports.md#access)) |
| `PlatformAdministration.*` | `access`, `manage-organizations`, `manage-retention` (admin app only; `GET me` sends `capabilities.manage_organizations` and `manage_retention`, and admin shows only the pages they allow) |

Built-in roles: **Organization Admin** (always holds exactly the organization's
ceiling), **Moderator** and **Member**, defined in
[`defaultroles.go`](../../apps/api-go/domain/administration/defaultroles.go).
Custom roles can bundle any grantable permissions.

### Permission ceiling

Each organization has a **ceiling**: the tenant permissions its roles may hold.
Platform administrators edit it in admin under **Organizations → Permissions**.

- **All permissions** (default): every tenant permission, including ones added by
  future features.
- **Only selected permissions**: an allow-list (`organization_permission`,
  `permissions_restricted`). Permissions added later stay unavailable until
  selected.

Narrowing the ceiling removes dropped permissions from every role in the same
transaction. Widening re-grants nothing except to Organization Admin
([`platformorganizations.go`](../../apps/api-go/domain/administration/platformorganizations.go)). A new permission is
added to [`permissions.go`](../../apps/api-go/domain/authorization/permissions.go), and a migration in
[`database/platform`](../../apps/api-go/database/platform/platform.go) gives it to the roles that should hold
it; that migration must keep the roles of restricted organizations inside their ceiling.

### No escalation

Platform administrators can grant the whole ceiling. Anyone else can grant only
permissions that are inside the ceiling **and held by them** in that organization
([`grants.go`](../../apps/api-go/domain/administration/grants.go)):

| Action | Requires | Also requires |
| --- | --- | --- |
| Create or edit a role | `Role.create` / `Role.update` | New (and, when editing, current) permissions are grantable |
| Delete a role | `Role.delete` | Custom, unused, not on a pending invitation, permissions grantable |
| Change a member's roles | `User.update` | Selected roles and everything the member holds now are grantable |
| Remove a member | `User.delete` | Everything the member holds is grantable |
| Invite, resend, revoke | `User.create` | Every role on the invitation is grantable |

An organization always keeps at least one Organization Admin; changes that could
remove the last one run under a lock. Violations return 422 with a field error.

### In the portal

**Settings → General → Name** renames the organization for people with
`Organization.update` (Organization Admin by default); everyone else sees the name
read-only. The same permission turns on
[the assistant's look-ups](assistant.md#safety-rules) under **Settings → AI apps**. The slug, billing account and earlier billing assignments keep their
names, and the change is logged as `organization.updated`. **Settings → Members** has People (search, change roles, remove) and Invitations
(resend, revoke). **Invite people** takes an email and roles; roles with
permissions you don't hold are shown locked. **Settings → Roles** edits built-in and
custom roles with the shared permission matrix; Organization Admin is read-only.
Accepting an invitation links straight into the organization and queues a welcome
email (`Welcome` in [`accept.go`](../../apps/api-go/domain/administration/accept.go))
on the `alerts` queue after the acceptance commits. It describes only what the
person's roles there allow, read when `alerts-worker` sends it, links to the
organization's Home and is skipped if they have left the organization by then.
Super-administrator invitations send none. Like password resets, it ignores email
preferences.

Invitations expire after seven days; resending issues a new token with the same
UUID and stops the old link. Inviting is limited to 20 per minute per user and 200
per day per organization. Invitation acceptance is public
(`GET/POST /api/v1/invitations/{token}`).

### API

Under `/api/v1/organizations/{organization}`: `PUT name` (`{name}`, trimmed, up to 255 characters; needs `Organization.update`),
`members` (search, paging; each with
`is_current_user` and `manageable`), `PUT/DELETE members/{user_id}` (integer ids,
[ADR-013](../adr/ADR-013-integer-user-ids.md)), `roles`, `role-permissions`
(the ceiling with `grantable` flags), `invitations`, `invitations/{uuid}/resend`.
The organization context adds `capabilities.administration` flags that drive
the Members and Roles pages.

## Platform administration

The admin app ([`apps/admin`](../../apps/admin)) requires
`PlatformAdministration.access`, granted by the `platform-administrator` platform
role; super administrators (`users.is_super_admin`) pass every check. It covers
organizations and their ceilings and roles, users, invitations, super administrators
and platform administrators (both managed by super administrators only), telemetry
retention
(`PlatformAdministration.manage-retention`), and, for super administrators, the
[support ticket](support.md) queue.

A platform administrator sets up an organization from **Organizations**: create it
(it gets the three built-in roles), then use the row's actions to open its **Roles**,
add a **New role** (name and permissions from the organization's ceiling) or
**Invite user** with any of its roles. A role's page edits its permissions and offers
**Rename** (not Organization Admin) and **Delete role** (custom roles that no member
holds and no pending invitation uses).

### Super administrators

Super administrators add and remove other super administrators in admin under
**Users** ([spec 007](../../specs/007-super-administrators/spec.md)):

- **Make super administrator** on any user's row promotes an existing account; it keeps
  its organization memberships and roles. **Remove super administrator** takes the
  access away on the person's next request; it is never offered on your own row, and
  the API refuses it with 422, so at least one super administrator remains.
- **Invite user → Super administrator** invites someone by email with no organization.
  They accept like any invitation (a new account chooses its name and password; an
  existing account signs in with the invited email) and land in admin. The
  **Invitations** list shows these as "All organizations" / "Super administrator";
  they expire after seven days and can be resent and revoked. When the inviter loses
  super administrator access, their pending super-administrator invitations stop
  working.

Platform administrators see none of this, and the API answers them 403. Every grant
and removal records `user.super_admin_granted` or `user.super_admin_revoked` (no
organization, the acting user, and the affected `user_id` and email); an accepted
invitation records the inviter as the actor. Routes:
`PUT/DELETE /api/v1/admin/super-administrators/{user_id}` and
`POST /api/v1/admin/super-administrators/invitations` (`email`). A
super-administrator invitation is an `organization_invitations` row with
`grants_super_admin` and no organization or roles.

### Platform administrators

Super administrators grant and remove the `platform-administrator` role in admin under
**Users** ([spec 008](../../specs/008-platform-administrators/spec.md)):

- **Make platform administrator** on the row of a user who is not a super
  administrator opens the admin app to them on their next request; they keep their
  organization memberships and roles. **Remove platform administrator** takes it away
  again.
- Super administrators' rows offer neither: they pass every check anyway. A super
  administrator who also holds the role keeps it when their super administrator
  access is removed.

Platform administrators see neither action, and the API answers them 403. Every change
records `user.platform_administrator_granted` or `user.platform_administrator_revoked`
(no organization, the acting user, and the affected `user_id` and email); a request
that changes nothing records none. Route:
`PUT /api/v1/admin/platform-team/{user_id}` (`is_platform_administrator`, returns the
user with their platform roles); `GET /api/v1/admin/platform-team` lists users with
their platform roles.

### Lock-out reset

A person who has lost their authenticator app, their recovery codes and their
passkeys cannot sign in. A platform administrator with
`PlatformAdministration.reset-two-step` resets their two-step sign-in from admin
**Users**, and on deployments where no administrator can sign in, the server operator
does it from the command line
([spec 034](../../specs/034-two-factor-passkeys/spec.md) FR-024 to FR-026,
[ADR-048](../adr/ADR-048-two-step-sign-in-and-passkeys.md)).

- **What a reset does.** `ResetTwoStep` runs in one transaction: it clears the three
  two-factor columns, deletes the person's passkeys, ends every database session, kept
  sign-in (`two_step_reset`) and push device of theirs, records
  `person.two_step_reset` and emails them (`SecurityChanged`). Their password is
  unchanged: they sign in with it and set up two-step again. If two-step is required
  for them, they can reach only their security settings until they do.
- **Who.** Nobody resets themselves (`403`), and only a super administrator resets a
  super administrator (`403` otherwise). The seeding migration grants the permission
  to every platform role that already holds
  `PlatformAdministration.manage-organizations`; super administrators hold it
  implicitly. `GET /api/v1/me` returns it as `capabilities.reset_two_step`.
- **Screens.** The **Users** table shows a **Two-step** status (`enabled` "On" or
  `not_set_up` "Not set up") and a **Passkeys** count. With the permission, each row
  but your own (and a super administrator's, unless you are one) offers
  **Reset two-step**. It opens a dialog that asks for a reason (required, up to 500
  characters) and confirms with a toast.
- **Audit.** The activity entry belongs to no organization. The person is the
  subject, the administrator is the causer (none for the server), and the properties
  are `reason`, `source` (`admin` or `console`) and `passkeys_removed`.
- **Routes.** `POST /api/v1/admin/users/{user_id}/two-step/reset` (`reason`; `204`,
  `403`, `404` for an unknown user, `422` without a reason). `GET /api/v1/admin/users`
  returns `two_step_enabled` and `passkey_count` for each user.
- **Console.** `/app/api auth:reset-two-step {email} --reason="…"` in the API container performs the same
  reset with no causer and `source: console`. It fails for an unknown email and
  without a reason. The [incident runbook](../ops/incident-runbook.md#lock-out-reset)
  says how to check the person's identity first.

### Deleting an organization

**Delete organization** on an Organizations row removes an organization permanently
([spec 006](../../specs/006-delete-empty-organizations/spec.md)). The list's
**Devices** column shows which organizations are empty.

Deletion is refused while the organization holds anything that is still people's work
or that lives outside the platform's database and has no teardown yet: devices (archived
ones too), broker connections, gateways, adapter runtimes and device adapters, device
profiles (soft-deleted ones too), automations, integrations, geofences, or an
assistant reply still running. The dialog lists each blocker with its count.

Otherwise the dialog lists what goes and asks for the organization's slug. Deletion
removes, in one transaction:
- memberships (accounts stay), roles and their assignments, and invitations;
- the permission ceiling, dashboards, sites, and automation and retention settings;
- notification events and audit events;
- AI-agent connections, whose tokens are revoked first;
- assistant conversations, with their stored files.

One `organization.deleted` audit event, with no organization, records who deleted
which one (uuid, name and slug). The slug can then be reused. There is no restore:
recover from a checkpoint.

[`platformdeletion.go`](../../apps/api-go/domain/administration/platformdeletion.go) holds the classification.
`Test_organization_deletion_EveryKeyToOrganizationsIsDealtWith` fails when a foreign key to `organizations` neither cascades nor appears there.

Routes are under `/api/v1/admin` and mostly need
`PlatformAdministration.manage-organizations`. Creating, renaming and deleting roles,
and changing or removing members, use the organization routes above: they accept
platform administrators without membership and let them grant the whole ceiling.
Deletion uses `GET organizations/{uuid}/deletion` (blockers and removed data, each
with a count) and `DELETE organizations/{uuid}?slug=<slug>` (204, 409 with
`blockers`, or 422 for a wrong slug).

The first administrator of a new deployment is created with
`/app/api deployment:administrator EMAIL --output=<new private file>`
([release](../ops/release.md)); further super administrators are added from admin.

### Billing accounts

Every organization belongs to exactly one billing account, the payer of record
([spec 023](../../specs/023-billing-accounts/spec.md),
[ADR-026](../adr/ADR-026-billing-accounts.md)). An account groups the organizations
one customer of the platform pays for, such as an integrator's customers, each in an
organization of its own. **An account grants no access**: owning it changes nothing
anyone can read or do inside its organizations, and members never see their
organization's account.

- **Moving devices** between organizations of one account needs `Device.move` in both;
  the account itself still grants nothing ([devices](devices.md#moving-devices)). A
  device can then report through an adapter or gateway another organization of the
  account owns (a hosted device), and an organization with hosted devices, or in a
  move, can't leave the account or be deleted until they are moved back or archived.
- **Creating an organization** picks a new billing account (named after the
  organization, with an optional contact email) or an existing one. A request that
  names neither gets a new account, so older API clients keep working. A new account
  can start on a plan or a trial ([Billing](billing.md)). Platform administrators are
  not bound by an account's limit.
- **Billing accounts** in the admin app lists accounts with their organizations,
  owners, plan and limit, filtered by plan, usage, payment and trial. An account's page
  edits its name, contact email and notes, sets its **plan**, **trial**,
  **allowances**, **prices** and **billing details**, lists its **invoices** and card
  ([Billing](billing.md)), adds and removes **owners**, moves organizations to another
  account (nothing inside the organization changes) and shows its history: changes,
  owner changes, and organizations joining and leaving, with who and when. Only an
  account with no organizations and no issued invoices can be deleted.
- **Signing up** ([above](#signing-up)) creates a billing account named after the new
  organization, with the person who signed up as its owner, no plan and the default
  limit of 1.
- **Owners** create organizations under their account themselves, while it is below
  its limit, and become each new organization's Organization Admin as an ordinary
  member. In the portal, the user menu shows **Billing accounts** to anyone who owns
  one; an owner who belongs to no organization yet is pointed there from the
  landing page. The page lists the account's organizations with "N of M
  organizations", and a selector picks the account when the person owns several. It
  also shows the plan, usage, prices, invoices and card ([Billing](billing.md)).
  - **New organization** asks for a name and an address. The address follows the
    name until edited; left alone, the server picks a free one, adding a number when
    it is taken. The owner then lands in the new organization.
  - At the limit, **New organization** is disabled and says to ask the platform
    operator to raise it. A request that races past it is refused with the same
    message.
  - An organization the owner is not a member of shows **Not a member** and cannot
    be opened from here: owning the account still grants no access. To get in, the
    owner asks that organization's administrator for an invitation, as anyone
    would.
- Each account change is one audit event with no organization
  (`billing_account.created`, `updated`, `deleted`, `owner_added`, `owner_removed`,
  and `organization.billing_account_changed` on a move).
  `billing_account_assignments` records which account each organization belonged to
  from when to when; deleting an organization closes its period and keeps the row.
  The rollout gave every existing organization an account of its own, with no owners
  and a limit of 1, from the organization's creation.
- **Plans and allowances** ([Billing](billing.md), ADR-035): an account's
  organization limit is its `organizations` allowance, from its override, its plan or
  the default of 1. It is raised or lowered as an override on the account's page; the
  account's `organization_limit` field only reads it.

Admin routes need `PlatformAdministration.manage-organizations`:
`GET/POST admin/billing-accounts`, `GET/PATCH/DELETE admin/billing-accounts/{uuid}`
(409 while it has organizations or issued invoices), `PUT/DELETE admin/billing-accounts/{uuid}/owners/{user_id}`,
and `PUT admin/organizations/{uuid}/billing-account` (204). `POST admin/organizations`
takes `billing_account_uuid` or `new_billing_account: {name, contact_email}` (a new
account also takes `plan_uuid` or `trial`), and the admin organization list carries
`billing_account`. Owners use
`GET billing-accounts` and `POST billing-accounts/{uuid}/organizations` (`name`, and
an optional `slug`; 422 on `billing_account` at the limit). Any account the person
does not own answers 404. `GET me` reports `capabilities.billing_accounts`, and
`capabilities.manage_organizations` for the admin app, which hides Organizations,
Billing accounts, Plans, Invoices, Users, Roles, Activity and Settings → Billing (entries
and routes) from a platform administrator without that permission (spec 028 US1/AC6).
