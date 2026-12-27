# Contract: Platform Settings

The OpenAPI description (`contracts/openapi/openapi.json`) is the contract once written;
this is what it must say.

## For super administrators

Session cookie, as other admin operations. Anyone else gets 403, a signed-out caller 401.
Unsafe methods need the anti-forgery token (419). Limit: 30 a minute for each person on
the two that change something, on a count of their own.

### `GET /api/v1/admin/platform-settings`

```json
{
  "data": [
    {
      "key": "partner_connections",
      "value": false,
      "source": "server",
      "server_value": false,
      "saved_value": null,
      "revision": 0,
      "updated_at": null,
      "updated_by": null,
      "available": true,
      "unavailable_reason": null,
      "working": true,
      "effects": { "connections": 2 }
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `value` | What is in effect |
| `source` | `saved` or `server` |
| `available` | Whether it may be turned on now |
| `unavailable_reason` | `no_signing_keys`, `no_provider_key`, `assistant_off`, `adapters_not_installed`, or null |
| `working` | False when it is on and its prerequisite is missing |
| `effects` | What a change would touch: `connections` for `agents` and `partner_connections`, `applications` (registered and turned on) for `sign_in_apps`, `overrides_in_force` for `building_writes`, else empty |
| `updated_by` | `{ "user_id", "name" }`, or null |

The list holds only the settings the release delivers (see the data model).

### `PUT /api/v1/admin/platform-settings/{setting}`

Body: `{ "value": <by kind>, "revision": <integer> }`. Answers the one setting.

| Status | When |
| --- | --- |
| 200 | Saved. Saving the value already saved changes nothing and records nothing. |
| 404 | Unknown setting |
| 409 | The revision is not the current one |
| 422 | Wrong kind or form, or turning on without the prerequisite (the message names it) |

### `DELETE /api/v1/admin/platform-settings/{setting}?revision=<integer>`

Returns the setting to the server value. Same answers as `PUT`. It is refused with 422
when the server value is on and the prerequisite is missing, unless the setting is
already on.

## For anyone

### `GET /api/v1/platform`

```json
{ "data": { "name": "IoT OS", "url": null, "map_style_url": null } }
```

No sign-in. It says only what a sign-in page already shows, never a switch or a
prerequisite. 240 a minute for each address. `Cache-Control: no-store`.

## Capability

`/me` gains `capabilities.manage_platform_settings`, true for super administrators and
absent for anyone else, which the admin app uses to show the page.

## Unchanged

Feature flags in `/me` and organization context (`features.agent_access`,
`features.partner_connections`, and `sign_in_apps` in both), every 404 and 403 a switched-off feature answers today,
the organization and connection switches, each sign-in app, the OpenID Connect endpoints, and the integration and agent contracts.
