# Platform features

A super administrator turns what the platform offers on or off in the admin app, under
**Platform features**, without touching the server. Design and decisions:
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

## Which value is in effect

A saved value wins; without one, the setting follows the server's environment. So the
environment gives the **starting value**: once a value is saved, changing the environment
changes nothing until **Use the server's value** removes the saved one.

- Saved values are rows of `public.platform_settings`. Each process keeps what it read
  for 5 seconds, so a change applies everywhere within 10 seconds, with no restart.
- If the saved values cannot be read, a process keeps the last ones it read. One that
  has read none treats the switches as off, and says so in its log.
- For agents and partner connections, these switches come before each organization's own; turning one on here gives no
  organization anything it has not switched on itself.

## Turning a feature off

It refuses new use and deletes nothing: connections, applications, approvals and
conversations are kept and work again when it is turned on. The page asks first and says
what stops; only answers about the portal are turned off without asking. People
already signed in to an application with their account here stay signed in there until it
asks again.

## What it needs

Signing keys (the Passport pair) are created by `manage.py deploy` when they are missing,
and never replaced ([agents](agents.md#signing-keys)). The assistant needs a key for its
provider, saved on the **AI assistant** page or set on the server; a saved key that the
server's application key cannot decrypt counts as none.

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
