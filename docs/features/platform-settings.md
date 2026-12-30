# Platform features

A super administrator turns what the platform offers on or off in the admin app, and changes
its name, links and map, under **Platform features**, without touching the server. Design and decisions:
[spec 049](../../specs/049-admin-feature-switches/spec.md) and
[ADR-075](../adr/ADR-075-platform-settings-in-the-admin-app.md).

Code: [`support/platformsettings`](../../apps/api-go/support/platformsettings), the only
reader of these settings; [`domain/platformsettings`](../../apps/api-go/domain/platformsettings),
the admin operations; admin
[`PlatformFeaturesPage`](../../apps/admin/src/pages/PlatformFeaturesPage.tsx).

## The settings

| Setting | Server value | What it offers | It needs |
| --- | --- | --- | --- |
| `agents` | `IOT_AGENTS_ENABLED` | [AI agents](agents.md) | Signing keys |
| `partner_connections` | `IOT_PARTNER_CONNECTIONS_ENABLED` | [Applications acting for a person](integrations.md#applications-acting-for-a-person) | Signing keys |
| `sign_in_apps` | `IOT_SIGN_IN_APPLICATIONS_ENABLED` | [Sign-in apps](sign-in-apps.md) | Signing keys |
| `assistant` | `IOT_ASSISTANT_ENABLED` | The portal's [assistant](assistant.md) | A key for the provider chosen on the **AI assistant** page |
| `assistant_help` | `IOT_HELP_AI_ENABLED` | The assistant's answers about [using the portal](assistant.md) | The assistant being on |
| `building_writes` | `IOT_BUILDING_WRITES_ENABLED` | [Commands to a building's equipment](adapters.md#opc-ua) | Device adapters (`IOT_ADAPTERS_ENABLED`) |

### Product analytics

| Setting | Starts as | What it is | Its form |
| --- | --- | --- | --- |
| `product_analytics` | Off | Sending what people do in the portal to PostHog, so that it can be improved. **Nothing is recorded yet**: the API takes activity in and sends it on, but the portal does not send any until the next part of [spec 055](../../specs/055-product-analytics/spec.md) | On or off; needs a key and a privacy notice |
| `product_analytics_key` | None | The PostHog project's key, which is not a secret | `phc_` and letters, numbers or `_`, at most 100 characters, or empty for none |
| `product_analytics_region` | `eu` | Where PostHog keeps the activity | `eu` or `us` |
| `privacy_notice_url` | None | The page that tells people what is recorded | An `https://` address, or empty for none |

- **These have no server value.** They start the same everywhere and no environment variable
  changes them, so a copied environment file cannot send a customer's activity
  ([ADR-085](../adr/ADR-085-product-analytics-through-the-api.md)). The API still calls the
  fixed start `server_value`.
- **On is not everybody.** Each organization and each person can leave, a person is recorded
  only after they were shown the notice, and an organization whose billing account has, or ever
  had, a brand or an address of its own is left out until its administrators choose otherwise.
  Super administrators are never recorded, nor is anybody acting as somebody. One function
  decides, for every batch: `Recorded` in [`domain/analytics`](../../apps/api-go/domain/analytics/rule.go).
- **What may be sent** is a fixed list,
  [`activities.json`](../../contracts/analytics/v1/activities.json), with no kind for typed
  text. Sending is tried once; the API log says at most once a minute that activity was lost,
  never what it was.
- **On your own machine**, set `IOT_PRODUCT_ANALYTICS_HOST` before you turn it on, so that it
  goes to the [test receiver](../dev/simulators-and-fixtures.md#product-analytics-receiver) and
  not to PostHog.
- A key that starts with `phx_` is a personal one and a secret; it is refused.
- PostHog answers a well-formed key of no project as it answers a real one, so the page
  cannot tell that a key is wrong.

### Name, links and map

| Setting | Server value | What it is | Its form |
| --- | --- | --- | --- |
| `platform_name` | `PLATFORM_NAME` | The name on the [sign-in pages](branding.md), and after **Powered by** on an account's address | 1 to 60 characters |
| `platform_url` | `PLATFORM_URL` | Where **Powered by** links to | An `https://` address, or empty for no link |
| `agent_redirect_domains` | `IOT_AGENTS_REDIRECT_DOMAINS` | Where an [AI agent](agents.md) may send people back to | Up to 50 starts of addresses, `https://` or on the person's own computer (`http://localhost`), or `*` alone for any |
| `map_style_url` | `PUBLIC_MAP_STYLE_URL` | The background of every map | An `https://` address, or empty for the built-in map |

- Empty is a saved value ("no link", "the built-in map"). Following the server is another.
- The list of return addresses is checked when an agent registers. A shorter one refuses new
  agents; those already registered keep working.
- Account emails (invitations, passwords, security) keep the server's `APP_NAME`.
- Both web apps ask `GET /api/v1/platform` for the name and map before they draw anything
  (`loadPlatform` in [`@iot-os/api-client`](../../packages/api-client/src/runtime-config.ts)).
  It needs no sign-in, says nothing a sign-in page does not show, is never cached, and is
  limited to 240 a minute for each address. Without an answer in 2 seconds they use what the
  web container was started with. An account's address gets the same values from the API in
  its [`runtime-config.js`](../reference/branding-api.md#runtime-configjs) and does not ask.
- A page that is open shows a change when it is next loaded.

## Which value is in effect

A saved value wins; without one, the setting follows the server's environment (product
analytics has fixed starting values instead). So the
environment gives the **starting value**: once a value is saved, changing the environment
changes nothing until **Use the server's value** removes the saved one.

- Saved values are rows of `public.platform_settings`. Each process keeps what it read
  for 5 seconds, so a change applies everywhere within 10 seconds, with no restart.
- Writing to buildings is read from the database for every command and deployment, so the
  very next command is refused once it is off.
- If the saved values cannot be read, the switches are off until they can, the name, links
  and map are the server's, and the log says so. A command to a building fails.
- For agents, partner connections and writing to buildings, these switches come before each
  organization's own; turning one on here gives no organization anything it has not switched
  on itself.

## Turning a feature off

It refuses new use and deletes nothing: connections, applications, approvals and
conversations are kept and work again when it is turned on. The page asks first and says
what stops; only answers about the portal are turned off without asking. People
already signed in to an application with their account here stay signed in there until it
asks again.

Product analytics asks both ways, because it sends people's activity to another company.
Writing to buildings asks both ways, because commands reach real equipment. Turning it on or
off deploys the data sources that write again, in every organization, with or without their
write sign-in ([adapters](adapters.md#opc-ua)). While it is off the platform cannot release an
[override](devices.md#overrides): one whose time ends is listed as **Not released** and raises
an alert. The page says how many are in force before it is turned off.

## What it needs

Signing keys (the Passport pair) are created by `manage.py deploy` when they are missing,
and never replaced ([agents](agents.md#signing-keys)). The assistant needs a key for its
provider, saved on the **AI assistant** page or set on the server; a saved key that the
server's application key cannot decrypt counts as none. Product analytics needs a project key
and the address of a privacy notice, both on this page.

Without what it needs a feature cannot be turned on, and one that is on says "On, but not
working". Turning off is always possible.

## Who may, and what is recorded

Super administrators only, signed in to the admin app: `403` for everyone else, and an
agent's or an application's token is refused. `/me` says `manage_platform_settings` to
super administrators and nothing to anyone else. Changes are limited to 30 a minute for
each person. A change names the `revision` it was made over; if someone else changed the
setting since, it answers `409`. Each change writes `platform_settings.updated` to the
[activity log](activity-log.md), with the setting, the value before and after, and whether
the new one is saved or the server's.
