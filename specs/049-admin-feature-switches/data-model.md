# Data Model: Platform Settings

## `public.platform_settings`

| Column | Type | Notes |
| --- | --- | --- |
| `key` | `text`, primary key | One of the ten keys below |
| `value` | `jsonb`, null | Null means the server value applies |
| `revision` | `integer`, not null | 1 on the first save, then one more each change |
| `updated_by` | `bigint`, null | The user; kept as null when the user is removed |
| `updated_at` | `timestamptz`, not null | UTC |

A migration in `database/platform`, named later than the last one when it is written. No
rows are inserted: an empty table is today's behaviour (FR-008). The API's role gets its
read and write rights from the schema's default privileges.

A row whose key the running release does not know is ignored, so going back to an older
release is safe.

## Keys

| Key | Kind | Server value | Default | Prerequisite | Turning off confirms | Delivered by |
| --- | --- | --- | --- | --- | --- | --- |
| `agents` | switch | `IOT_AGENTS_ENABLED` | off | signing keys | yes | PR 2 |
| `partner_connections` | switch | `IOT_PARTNER_CONNECTIONS_ENABLED` | off | signing keys | yes | PR 2 |
| `sign_in_apps` | switch | `IOT_SIGN_IN_APPLICATIONS_ENABLED` | off | signing keys | yes | PR 2 |
| `assistant` | switch | `IOT_ASSISTANT_ENABLED` | off | provider key | yes | PR 3 |
| `assistant_help` | switch | `IOT_HELP_AI_ENABLED` | off | assistant on | no | PR 3 |
| `building_writes` | switch | `IOT_BUILDING_WRITES_ENABLED` | off | adapters | yes, and turning on | PR 4 |
| `platform_name` | text, 1 to 60 characters | `PLATFORM_NAME` | built-in name | none | — | PR 5 |
| `platform_url` | `https://` address, or empty | `PLATFORM_URL` | empty | none | — | PR 5 |
| `agent_redirect_domains` | list of URL prefixes, or `["*"]` | `IOT_AGENTS_REDIRECT_DOMAINS` | `["*"]` | none | — | PR 5 |
| `map_style_url` | `https://` address, or empty | `PUBLIC_MAP_STYLE_URL` | built-in map | none | — | PR 5 |

An empty string is a saved value for `platform_url` and `map_style_url` ("no link", "the
built-in map") and is different from null ("follow the server").

## Effective value

```
effective = saved value, when the row exists and value is not null
          = server value, otherwise (with today's default when unset)
read failed: switches = off; preferences = server value
```

A row of the wrong kind, which only a hand-written change could make, is off for a switch
and the server's value for a preference. `building_writes` is read by itself and never
kept; when that read fails, the command or the deployment fails
([research R3](research.md#r3-a-short-cache-and-none-for-writing-to-buildings)).

`assistant_help` works only while `assistant` is effective. A switch that is on while its
prerequisite is missing is reported as `working: false` with a reason.

## Change record

Activity action `platform_settings.updated`, with no organization, the person as actor,
and details `{ "setting", "from", "to", "source" }`, where `from` and `to` are the
effective values and `source` is `saved` or `server`.
