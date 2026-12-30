# Contract: the platform's API

`contracts/openapi/openapi.json` is the contract once written; this is what it must say. All
of it takes a browser session only: tokens of agents, applications and partners are refused.
Unsafe methods need the anti-forgery token (419). Signed out is 401.

## `GET /api/v1/me` (changed)

`data.product_analytics` is new:

```json
{ "included": true, "notice_seen": false, "privacy_notice_url": "https://example.com/privacy" }
```

It is `null` when the deployment does not record, for super administrators, and while somebody
is acting as the person. A page that reads `null` shows nothing about analytics.

Each organization's `capabilities.features.product_analytics` is new: whether that organization
is included. `false` whenever the deployment does not record.

The page may record when `product_analytics` is not null, `included` and `notice_seen` are
true, and the organization's feature is true.

## `PUT /api/v1/me/product-analytics`

`{ "included": false }` → `200` with the object above. `422` for anything but true or false.
`404` when `/me` would say `null`.

## `POST /api/v1/me/product-analytics/notice`

No body. The notice was shown. `204`, and again `204` if it already was. `404` as above.

## `GET /api/v1/organizations/{organization}/product-analytics`

For people with `Organization.update`; `403` for other members, `404` for everybody else and
when the deployment does not record.

```json
{ "data": { "included": true, "chosen": false, "own_brand": false } }
```

## `PUT /api/v1/organizations/{organization}/product-analytics`

`{ "included": true }` → `200` as above with `chosen` true. Recorded in the activity log when
it changes something.

## `POST /api/v1/organizations/{organization}/activity`

```json
{
  "session": "019b7a52-3c1e-7d0a-9b1f-2f6f0d9e4a11",
  "app": { "version": "a1b2c3d", "device": "desktop", "installed": false },
  "activities": [
    {
      "id": "019b7a52-3c20-7a11-8c55-0a4b6f1d2e33",
      "name": "panel_editor_closed",
      "ago": 4200,
      "can_manage": true,
      "details": { "panel_type": "timeseries", "is_new": true, "result": "cancelled" }
    }
  ]
}
```

| Field | Rule |
| --- | --- |
| `session` | A UUIDv7 |
| `app.version` | 1 to 64 letters, numbers, `.`, `_`, `-` |
| `app.device` | `phone` or `desktop` |
| `activities` | 1 to 50 |
| `id` | A UUID, made once for each activity |
| `ago` | Milliseconds since it happened, 0 to 3,600,000 |
| `name`, `details` | [The list](activities.md) |

Answers:

- `202` `{ "accepted": 1, "dropped": 0 }`. An activity whose name is not on the list, or that
  lacks a required detail, is dropped. A detail that is not on the list, or whose value is not
  allowed, drops its activity too.
- `202` `{ "accepted": 0, "dropped": 1 }` when the rule in the
  [data model](../data-model.md#the-rule) does not hold. The page is not told which part.
- `403` to people outside the organization, as on every route the organization guard is on,
  `404` when there is no such organization, `422` when the shape is wrong, `413` over 64 KB,
  `429` over 30 a minute for each person, on a count of its own.

`accepted` means checked, not stored by PostHog.
