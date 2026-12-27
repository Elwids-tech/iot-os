# Quickstart: Platform Features

How to check the feature in the local stack
([local setup](../../docs/dev/local-setup.md)). Endpoints and fields are in the
[contract](contracts/platform-settings.md).

## Before

- Leave `IOT_AGENTS_ENABLED`, `IOT_PARTNER_CONNECTIONS_ENABLED` and
  `IOT_SIGN_IN_APPLICATIONS_ENABLED` unset.
- Have signing keys in the root `.env` for the first scenarios, and remove them for the
  prerequisite check.
- Rebuild the API, its workers and `api-migrate`, and both web apps.
- Sign in to the admin app as a super administrator.

## Scenarios

| # | Do | Expect |
| --- | --- | --- |
| 1 | Open **Settings → Platform features** right after the upgrade | Every setting shows the server's value as its source; nothing else changed |
| 2 | Turn partner connections on | Within 10 seconds, the organization's **Settings → AI apps** shows its partner switch; no container restarted |
| 3 | Turn it off | A confirmation names the connections; afterwards a connected application gets the same refusal as before; the connection is still listed |
| 4 | Remove the signing keys, restart once, open the page | The three switches cannot be turned on and say why |
| 5 | Sign in as a platform administrator who is not a super administrator | No page, and the operations answer 403 |
| 6 | Open **Activity** | One entry for each change, with old and new values and who made it |
| 7 | Save a key, turn the assistant on, ask a question | A reply starts; turning it off stops new replies and keeps the conversation |
| 8 | With the adapter overlay and the BMS simulator, turn writing to buildings off with an override in force | The confirmation counts it; a command is refused as `deployment_off`; the release is listed as **Not released** |
| 9 | Turn writing back on | The write data source is deployed again and the same command is carried out |
| 10 | Change the platform's name, then load the sign-in pages of both apps | The new wordmark, with no rebuild |
| 11 | Return each setting to the server value | The page shows the server as the source and behaviour matches step 1 |
| 12 | Turn sign-in apps on, register one in an organization and sign in to it; then turn them off | The sign-in works with no restart; afterwards the confirmation counted the app, a new sign-in and a renewal are refused, and turning it on again makes the same app work |

Automated: `GOWORK=off go test ./...` in `apps/api-go`, `./taskw lint`, `./taskw test`,
and the release tooling's tests.
