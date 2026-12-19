# Message Contracts

## Control message `parameter.unit-corrected.v1` (API → runtime)

Added to `contracts/internal/catalogue.json` (group `control`, producer
`control_plane`, consumer `runtime`) with
`contracts/internal/control/parameter.unit-corrected.v1.{schema,fixture,cases}.json`,
checked by `tooling/verify-devices-contracts.py` and the runtime's registry tests.
Delivered through the device outbox (ADR-043). The runtime must ship its handler
before the API sends the message: an unknown control message is a permanent error.

```json
{
  "type": "parameter.unit-corrected.v1",
  "organization_uuid": "…",
  "correction_uuid": "…",
  "sequence": 7,
  "parameter_uuid": "…",
  "unit": "°F",
  "configuration_uuids": ["…", "…"]
}
```

- **Idempotent**: the runtime upserts one row per configuration; a lower `sequence`
  never replaces a higher one.
- **Chunked**: at most 500 configurations per message; a correction sends as many as it
  needs, each with the same `correction_uuid` and `sequence`.
- **Later coverage**: the activation path sends a message naming one configuration when
  it compiles a configuration on a revision older than a correction of a parameter in it.

## Integration event `parameter.unit_corrected.v1`

Added to the `integration-event.v1` envelope (`integration-events.yaml`: the type
enum, a `oneOf` schema and the discriminator mapping), written to
`integration_events` and delivered by the feed and webhooks like other events.

```json
{
  "type": "parameter.unit_corrected.v1",
  "data": {
    "profile": { "uuid": "…", "name": "…" },
    "parameter": { "uuid": "…", "key": "temperature", "label": "Temperature" },
    "from_unit": "°C",
    "to_unit": "°F",
    "revision": 4,
    "devices": 100,
    "corrected_at": "2026-12-19T12:00:00Z"
  }
}
```

Readings read after a correction carry the corrected unit and, where a response has
room for it, `unit_corrected: true`. Events delivered before the correction are not
changed.

## Dashboard source `display_unit`

In the dashboard definition contract: optional string on each panel source; a unit of
the catalogue with the same quantity as the source's `unit`. Absent means the stored
unit, as today.
