# Data model: Sign in with IoT OS

One migration in `apps/api-go/database/platform`, with the role grants the other
platform tables have. The client's id, secret hash and return addresses stay in
`public.oauth_clients`.

## `public.sign_in_applications`

| Column | Rule |
|---|---|
| `id`, `uuid` | the uuid is the public name in the API |
| `organization_id` | null for a platform application; deleted with the organization |
| `name` | required, at most 100 characters |
| `oauth_client_id` | required, unique |
| `post_logout_redirect_uris` | list, at most 5, the same rule as return addresses |
| `backchannel_logout_uri` | null, or `https` on a return address's host |
| `trusted` | default false; true only when `organization_id` is null (check constraint) |
| `stopped_by_platform` | default false; the platform turned an organization's application off, so only the platform turns it on again |
| `disabled_at`, `disabled_by` | null while on |
| `revision` | optimistic lock, as integration applications use |
| `created_by`, `created_at`, `updated_at` | |

Return addresses: 1 to 5, at most 2000 characters each, the existing `return_address`
rule (`https`, or `http` on the person's own machine). Matched exactly; a loopback
address matches on any port.

Removing an application deletes the row, its approvals, sign-ins and notices, revokes
its tokens and marks the client revoked. The activity log keeps the name.
Deleting an organization ends its applications' clients and tokens the same way, before
the rows go: a client that outlived its application would count as an agent's.

## `public.sign_in_approvals`

| Column | Rule |
|---|---|
| `id`, `uuid` | |
| `user_id`, `sign_in_application_id` | unique while `revoked_at` is null |
| `scopes` | what the person agreed to |
| `approved_at`, `last_used_at` | lapses 90 days after last use |
| `revoked_at`, `revoked_reason` | `disconnected`, `member_removed`, `lapsed` |

A trusted application writes an approval without showing a page, so the person still
sees and can disconnect it.

## `public.sign_in_sessions`

One person in one application from one browser session.

| Column | Rule |
|---|---|
| `sid` | uuid, primary key, carried in the ID token and the sealed refresh token |
| `user_id`, `sign_in_application_id` | |
| `kept_sign_in_id` | null; ending that kept sign-in ends this |
| `auth_time` | when the person signed in |
| `created_at`, `ended_at`, `ended_reason` | `signed_out`, `disconnected`, `member_removed`, `application_off` |

The portal session holds the `sid`s it made, so signing out ends exactly those. Resetting
a password ends all of the person's; signing out everywhere else ends all but this
session's. Both are `signed_out`. Ended
rows older than the refresh lifetime (90 days) are pruned.

## `public.sign_in_notices`

| Column | Rule |
|---|---|
| `id`, `uuid` | the uuid is the logout token's `jti` |
| `sign_in_application_id`, `user_id`, `sid` | `sid` null when every session of the person ends |
| `status` | `pending`, `delivered`, `failed` |
| `attempts`, `next_attempt_at`, `last_status` | at most 5 attempts, none more than 24 hours after the sign-out |
| `created_at` | pruned after 30 days |

## Changes to existing data

- `oauth_auth_codes`: no column. The sealed code gains `nonce`, `sid` and `auth_time`.
- Permission `SignInApplication.manage`, group `Organization`, to roles, direct grants
  and restricted ceilings that hold `Organization.update`, in the pattern of
  `2026_12_25_000200_threshold_permission.sql`.
- Session: `auth.signed_in_at`, and the list of `sid`s.

## Who may sign in

Read at authorization, at renewal and at each identity request, never from a token:

1. The platform switch is on, the application is on, the client is not revoked.
2. The person exists; at authorization, nobody is acting as them.
3. For an organization application: a row in `organization_user`, and the organization
   is not deleted. A super administrator without one is refused.
4. An approval that is neither revoked nor lapsed.
5. At renewal, the `sid` has not ended.

## Activity log actions

`sign_in_application.created`, `.updated`, `.disabled`, `.enabled`, `.removed`,
`.secret_replaced`; `sign_in.approved`, `.signed_in`, `.refused`, `.disconnected`.
Platform applications log with no organization. No secret, code or token is recorded.
