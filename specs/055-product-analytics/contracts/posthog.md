# Contract: what is sent to PostHog

`POST https://eu.i.posthog.com/i/v1/analytics/events` (or `us.i.posthog.com`), with
`Authorization: Bearer <project key>`. PostHog's
[capture v1](https://posthog.com/docs/api/capture-v1) describes it.

```json
{
  "created_at": "2026-12-30T10:15:00Z",
  "batch": [
    {
      "event": "panel_editor_closed",
      "uuid": "019b7a52-3c20-7a11-8c55-0a4b6f1d2e33",
      "distinct_id": "user:42",
      "timestamp": "2026-12-30T10:14:55.800Z",
      "session_id": "019b7a52-3c1e-7d0a-9b1f-2f6f0d9e4a11",
      "options": { "process_person_profile": true },
      "properties": {
        "organization": "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c",
        "module": "dashboards",
        "can_manage": true,
        "device": "desktop",
        "installed": false,
        "app_version": "a1b2c3d",
        "panel_type": "timeseries",
        "is_new": true,
        "result": "cancelled",
        "$geoip_disable": true
      }
    }
  ]
}
```

- `organization`, `module` and the person come from the API, never from the page's request.
- `timestamp` is the server's time less `ago`.
- Nothing else is sent: no person properties, no addresses, no request headers of the person.
- One attempt. `401` and other failures are logged without the content.
- A deployment may set `IOT_PRODUCT_ANALYTICS_HOST` on the server to send somewhere else. It
  exists for the local stack and tests, so that neither sends to PostHog, and is empty
  everywhere else.
