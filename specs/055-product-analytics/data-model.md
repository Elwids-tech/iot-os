# Data Model: Product Analytics

Activity itself is never stored by the platform. It passes through the API and is kept by
PostHog for a year.

## Changes to `public`

One migration in `apps/api-go/database/platform/`.

| Table | Column | Type | Meaning |
| --- | --- | --- | --- |
| `organizations` | `product_analytics` | `boolean`, null | Included, excluded, or never chose |
| `users` | `product_analytics_opted_out_at` | `timestamp(0) with time zone`, null | When the person turned it off; null is included |
| `users` | `product_analytics_notice_seen_at` | `timestamp(0) with time zone`, null | When the notice was first shown |
| `billing_accounts` | `branded_at` | `timestamp(0) with time zone`, null | When a brand or portal address was first set up; never cleared |

`branded_at` is filled in from the earliest `brands` or `portal_addresses` row of the account.

## Platform settings (rows of `platform_settings`)

| Key | Kind | Starts as | Rule |
| --- | --- | --- | --- |
| `product_analytics` | Switch | Off | Needs a key and a privacy notice's address |
| `product_analytics_key` | Text | Empty | Starts with `phc_`, at most 100 letters, numbers and `_` |
| `product_analytics_region` | `eu` or `us` | `eu` | |
| `privacy_notice_url` | Address | Empty | `https://` |

These four have no server value: "the server's value" is the fixed start above
([research R5](research.md#r5-where-the-choices-are-kept)). Clearing the key or the address
while the switch is on leaves it "on, but not working", as other settings do, and nothing is
recorded.

## The rule

Activity is recorded when **all** of these hold. The API decides it for every batch.

1. `product_analytics` is on, with a key and a notice's address.
2. The organization is included: `coalesce(organization.product_analytics, account.branded_at is null)`.
   An organization with no billing account counts as unbranded.
3. The person has not opted out and has seen the notice.
4. The person is not a super administrator and nobody is acting as them.
5. The person is a member of the organization, which the route checks first.

| Organization's choice | Account has own brand | Included |
| --- | --- | --- |
| Never chose | No | Yes |
| Never chose | Yes | No |
| Included | Either | Yes |
| Excluded | Either | No |

## Activity log

| Action | When | Holds |
| --- | --- | --- |
| `platform_settings.updated` | Any of the four settings changes | As today |
| `organization.product_analytics_changed` | An organization's choice changes | Before and after |

A person's own choice is not recorded there (FR-006).

## In the page's memory only

The session identifier, when it was last used, and activity waiting to be sent. Signing out or
reloading clears them.
