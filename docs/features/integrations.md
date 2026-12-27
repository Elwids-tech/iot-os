# Integrations

External applications read platform data through scoped machine credentials, a
versioned integration API, a durable event feed and signed webhooks. A server-side
TypeScript SDK wraps them.

Code: API [`domain/integrations`](../../apps/api-go/domain/integrations); SDK
[`packages/integration-sdk`](../../packages/integration-sdk/README.md); sample host
[`apps/vertical-demo`](../../apps/vertical-demo/README.md); portal
[`src/integrations`](../../apps/portal/src/integrations). Event contracts are in the
[events reference](../reference/events.md#integration-events).

## Applications and grants

An **application** belongs to one organization and has:

- **abilities**, explicitly chosen, no wildcards:

  | Ability | Grants |
  | --- | --- |
  | `devices:read` | Device metadata |
  | `alerts:read` | Alert episodes |
  | `events:read` | The event feed; also needs `alerts:read` or `geofences:read` |
  | `telemetry:read` | Latest values (one device, or up to 100 in one request), chart history, raw records, location bindings and fixes |
  | `locations:read` | Location map query (current positions and trails) |
  | `geofences:read` | Geofences and activation status |
  | `geofences:manage`, `geofences:activate` | Create and update geofences; activation needs both |
  | `entities:read` | The hierarchy the grant can see, a device's place and points, and sites |
  | `telemetry:stream` | The live telemetry stream ([below](#the-telemetry-stream), [ADR-032](../adr/ADR-032-applications-follow-a-plant.md)); also needs `telemetry:read` |

- **a grant**: either 1–100 named devices of that organization, or a scope of 1–50
  of its places in the [hierarchy](hierarchy.md) ([grants by place](#grants-by-place)). Every request resolves the grant
  afresh through one resolver
  (`grant` in [`reads.go`](../../apps/api-go/domain/integrations/reads.go)),
  the only place a device is judged granted; an alert is seen only when every device
  it concerns is granted ([below](#which-alerts-an-application-sees)).

Machine tokens are stored hashed (`personal_access_tokens`) and checked by a middleware of
their own ([`token.go`](../../apps/api-go/domain/integrations/token.go)):
they cannot sign in to the portal or admin, and integration routes ignore user
cookies and user tokens. A request needs the ability on **both** the application
and the token.

- One active token per application, valid 1–90 days, with abilities that are a
  subset of the grants. Issuing a token immediately invalidates the previous one.
  The plaintext is returned once with `Cache-Control: no-store`.
- Changing grants bumps `grant_revision`, invalidates the token and event cursors,
  and disables the webhook. Revocation is permanent. At most 50 applications per
  organization, including revoked ones.
- Applications belong to the organization, not to the manager who created them.
- Limits: 60 requests per minute per application, 240 per minute per source IP;
  429 includes `Retry-After`. Limits are counted in the cache table every API process shares. Open telemetry
  streams are limited separately: 2 per application, 10 per organization and
  `IOT_STREAMS_MAX_OPEN` (default 10) per deployment, counted on the
  `integration_stream_sessions` table ([the telemetry stream](#the-telemetry-stream)).

### Grants by place

A grant is a device list or a scope of entities of the [hierarchy](hierarchy.md), never
both (spec 030, ADR-032; spec 009, FR-026). A scope names 1–50 active entities of any
type: a site, an area, a line, a feeder, a zone. A device counts as granted when it is
in the list, or when its anchor (where it is placed, or where it was last placed when
archived) is inside a scoped entity's branch at the time of the request. Devices placed
there later are covered without touching the application; a device moved, or a branch
moved, out of the scope stops being visible at its next request, and an unplaced device
is never in a scope. A scope has no ceiling; the limit of 100 is for named lists. A site
scope is a scope of Site entities: `site_uuids` is still accepted when creating or
saving an application.

Every read, the event feed and webhook deliveries filter by the same resolved set.
Changing the scope bumps `grant_revision` with the consequences of changing the list
(token invalidated, event cursors rejected until rebuilt, webhook disabled). Moving a
branch shows first which applications gain or lose devices. Archiving a scoped entity
(deleting a site archives it) removes it from every scope naming it with the same
consequences, audited as `application.grants_updated` with `reason: site_deleted` for a
site and `entity_archived` otherwise; a scope left empty stays empty and the application
reads nothing until a manager grants a place again. A scope naming another
organization's entity is refused with the generic "Every entity must belong to this
organization." message (or "Every site …" for `site_uuids`), as a foreign device is.

### Managing applications

**Connect → Integrations** (needs `Device.view` and `Device.manage`) creates
applications, picks abilities and either devices or places (**Grant access by**;
places are chosen with a searchable picker showing paths),
issues tokens and configures the webhook. Secrets appear once in a masked panel and live only in component state;
dismissing it or leaving the page clears them. Saving grants explains that it
invalidates the token and disables the webhook. Conflicts keep your edits until
you choose **Reload latest state**.

Management API under `/api/v1/organizations/{organization}/applications`
(session auth, 30 requests per minute):

| Method and path | Purpose |
| --- | --- |
| `GET /`, `POST /` | List (never tokens); create `{name, abilities, device_uuids}` or `{name, abilities, entity_uuids}` (`site_uuids` for Site entities, never with `entity_uuids`) |
| `PUT /{application}` | Replace grants with `{revision, name, abilities, device_uuids \| entity_uuids \| site_uuids}`; the view carries `device_uuids`, `entity_uuids`, `devices[]` and `entities[]` (`uuid`, `name`, `path`, `type_key`), and `site_uuids` and `sites[]` while every scoped entity is a site (else null) |
| `POST /{application}/token` | Issue or rotate `{revision, abilities, expires_in_days}` |
| `POST /{application}/revoke` | Revoke permanently `{revision}`; disconnects everybody who connected it as a partner application |
| `POST /{application}/partner-client`, `DELETE ...` | Make it a [partner application](#applications-acting-for-a-person) `{revision, redirect_uris}` (the secret once), or stop it acting for anybody `{revision}` |
| `GET/PUT /{application}/webhook`, `POST .../webhook/disable` | Webhook endpoint |
| `GET .../webhook/deliveries`, `POST .../deliveries/{d}/retry` | Delivery history and manual retry |

## Integration API

The [public API contract](../../contracts/openapi/openapi.json) is the authority for
the integration API: every operation, parameter, limit, ability, response body, error
and header, the event envelope and the webhook delivery, generated from the code and
checked against real responses on every pull request
([API reference](../reference/api.md#contract)). Its `info.version` versions the
integration API. This page explains how the API behaves; where the two differ, the
contract (which follows the code) is right.

Base: `/api/integration/v1/organizations/{organization}` with
`Authorization: Bearer <application token>`. Use HTTPS; the SDK allows HTTP only
on loopback. Errors: 401 missing, expired or revoked credentials; 403 missing
ability; 404 foreign organization or ungranted resource; 409 a stale revision, a
reused operation UUID or (event feed) a grant change; 422 invalid input; 503 runtime
unavailable (never an empty result); 504 a history range the runtime could not read
in time. Responses to authenticated requests carry `Cache-Control: no-store`.

| Method and path | Ability | Contract |
| --- | --- | --- |
| `GET devices`, `GET devices/{uuid}` | `devices:read` | `uuid`, `code`, `name`, `lifecycle`, `presence`, `last_seen_at`; the single read adds `profile`, `site` and `parameters`, and with `entities:read` also `entity` and `points` (below) |
| `GET entities?cursor=` | `entities:read` | `integration-entities.v1`: the hierarchy the grant can see, 100 a page by path (below) |
| `GET sites` | `entities:read` | Every site of the organization by name, not paginated, with `granted_devices_count` |
| `GET alerts`, `GET alerts/{uuid}` | `alerts:read` | Episode snapshot of the alerts the grant may see ([below](#which-alerts-an-application-sees)); `condition=active\|cleared` filter |
| `GET events/checkpoint`, `GET events?cursor=&limit=` | `events:read` | Ordered event feed (below) |
| `GET devices/{uuid}/telemetry/latest` | `telemetry:read` | `telemetry-latest.v1` |
| `POST telemetry/latest/query` | `telemetry:read` | `telemetry-latest-batch.v1`: the latest values of 1–100 granted devices in one request |
| `GET telemetry/stream` | `telemetry:stream` (+ `telemetry:read`) | Server-sent events: `open`, `reading` (`telemetry-stream.v1`), `reset`, `closed` ([below](#the-telemetry-stream)) |
| `GET devices/{uuid}/telemetry/history` | `telemetry:read` | `telemetry-history.v1` |
| `GET devices/{uuid}/telemetry/records` | `telemetry:read` | `telemetry-records.v1` |
| `GET devices/{uuid}/location-bindings` | `telemetry:read` | Successfully applied immutable bindings `{version_uuid, binding}` |
| `GET devices/{uuid}/locations/{event}?version_uuid=` | `telemetry:read` | `location-fix.v1` |
| `POST location-map/query` | `locations:read` | Positions and trails (1h, 6h, 24h, 7d) for granted devices |
| `GET geofences`, `GET geofences/{uuid}`, `GET geofences/{uuid}/activations/{batch}` | `geofences:read` | Geofences filtered to granted devices; activation status |
| `POST geofences`, `PUT geofences/{uuid}`, `POST .../items/{item}/retry` | `geofences:activate` (+ `geofences:manage`) | Save and activate (202), retry a failed item |

Device, alert and location-binding lists return
`{data, meta: {current_page, last_page, total}}`, ordered by creation, `page` 1–100000
and `per_page` 1–100. The geofence list is not paginated and is ordered by name. Lists
are current state, not snapshots.

### Which alerts an application sees

Applications see automation alerts only; device connectivity alerts stay out of the
alert reads. An application must not learn of a device outside its grant, so one rule
decides every alert, in `GET alerts`, `GET alerts/{uuid}` (404 otherwise), the event
feed and webhooks alike
(`seenAlerts` in [`reads.go`](../../apps/api-go/domain/integrations/reads.go)):

- **An automation built in the editor** (`automation-workflow.v2`) can read several
  devices. Its alert is seen only when **every device the automation reads is
  granted**: the devices the alert lists (spec 037). Granting one of two is not
  enough. A device the automation only sends a command to does not count, and is
  never named.
- **A rule with a single device** (a geofence rule) is judged by that device.

The snapshot's `device_uuid` is the rule's device, or for an automation the first
device it reads, in the order of its bindings. An automation that reads several
devices still reports one; the others are not listed to applications.

### Parameters and sites

`GET devices/{uuid}` carries what an application can bind (spec 030): `profile`
(`uuid`, `name`, `revision`), `site` (`uuid`, `name`, `timezone`) and `parameters`,
each with `uuid`, `key`, `name` (the profile's label), `unit`, `data_type`, `decimals`
(the display precision, or null), `accepts_command` and `reports_state`, read from
the applied, else last-applied, configuration. `profile` and `site` are null when
absent; `parameters` is empty when the device has no profile revision, never an
error. The device list is unchanged. `GET sites` returns every site of the
organization ordered by name with `granted_devices_count`, the devices at the site
within the application's resolved grant; without `entities:read` it is 403.

### The hierarchy

With `entities:read`, `GET entities` lists what the application may see, 100 a page,
ordered by path, as `{schema_version: "integration-entities.v1", data, next_cursor}`:
each scoped entity's branch (`in_scope: true`) and the ancestors that complete their
paths (`in_scope: false`; their other devices are not granted). A device list sees the
places of its devices and their ancestors, none in scope. Each entity carries `uuid`,
`name`, `path`, `type_key` and `parent_uuid`; pass `next_cursor` back as `cursor`.

The device read of an application that also holds `entities:read` adds `entity`
(`uuid`, `path` of the anchor, or null) and `points`: the device's parameters as they
appear in the hierarchy, each with `parameter_uuid`, `leaf_name` and `path`, for example
`North/EastgateSS/Feeder12/Ch3Energy`. A point whose name is taken at its entity is left
out.

### Telemetry semantics

- **Latest** returns retained values with their quality and timestamps; receiving
  the response does not make them fresh. An unconfigured device returns an empty
  array, never zeros. Presence is separate from quality.
- **Batch latest** (`POST telemetry/latest/query` with `{device_uuids: [1–100]}`)
  answers one entry per requested device, in request order, so a plant's first frame
  costs one request ([spec 030](../../specs/030-plant-following-applications/spec.md),
  [ADR-032](../adr/ADR-032-applications-follow-a-plant.md)). Each entry's `readings`
  is exactly the single-device read's `data` for that device, with the same stale
  rules applied by the runtime from one query over its latest table
  (`GET /internal/measurements/latest-batch`); a device that never reported has
  `readings: []` and `configuration_uuid: null`. Each entry also carries `presence`
  and `last_seen_at` as the device read returns them: `online`, `offline`, `unseen`,
  or `unknown` when the runtime has not been seen for 20 s, computed from the control
  plane's columns, whereas the single-device latest read's `presence` is the
  runtime's own word about the source session. Any device outside the grant refuses
  the whole request with 404 and reveals nothing; more than 100 devices, a repeated
  device or a malformed UUID is a 422 naming the rule; 503 when the runtime is
  unavailable, never an empty answer.
- **History** is selected and bucketed by **receipt time**, inclusive bounds, at
  most 31 days, `max_points` 10–1000 (more than 2000 resulting points is a 422).
  Series stay separated by configuration, type and unit. Bounds are clipped to
  retention and reported back. Empty means no observations, not zero.
- **Records** are unaggregated good-quality observations (diagnostics excluded),
  newest first by `(received_at, event_uuid)`, `page_size` 1–100, a total `limit`
  of 1–5000 with `limit_reached`, and a signed cursor bound to the query. Not a
  complete export.
- **Moved devices.** Points and records carry `recorded_in`. For a device moved into
  the organization with its readings shared ([moving devices](devices.md#measurements-and-history-across-a-move)),
  history also has the archived device's whole history from before the move, earlier
  moves included, first, and records continue into it under the same `limit`; readings
  recorded in another organization are `source`, read under that organization's
  retention. A device moved back also has the readings it recorded in this organization
  before, oldest first and `self`. Everything else is `self`.
- **Location bindings** lists every binding version the runtime applied
  successfully, superseded and stopped versions included, so an older event can be
  read through the binding it was recorded under. A listed version's workflow may no
  longer be running. Pending and failed deployments are not listed, and there is no
  implicit newest version: choose the one that matches the event.
- **Location fixes** resolve one stored event through the selected immutable
  binding with the same resolver as geofencing ([automation](automation.md#location-bindings)).
  Consumers cannot submit coordinates or evaluation time; independent latest
  values are never paired into a fix.

### The telemetry stream

`GET telemetry/stream` follows the granted devices' readings as they are committed,
as server-sent events ([spec 030](../../specs/030-plant-following-applications/spec.md),
[contract](../../specs/030-plant-following-applications/contracts/telemetry-stream.md),
[ADR-032](../adr/ADR-032-applications-follow-a-plant.md)). It needs `telemetry:stream`
and `telemetry:read`, each on the application and the token, and
`Accept: text/event-stream` (406 otherwise). Code: the runtime's
[`stream.go`](../../services/runtime/internal/app/stream.go) and
[`broadcast.go`](../../services/runtime/internal/app/broadcast.go), the API's relay
[`stream.go`](../../apps/api-go/domain/integrations/stream.go),
and the SDK's `telemetryStream()` ([README](../../packages/integration-sdk/README.md)).

- **Events.** Each frame is `event:`, an `id:` line for readings, one `data:` line of
  JSON and a blank line; `: keepalive` comments carry no event. `open` comes once,
  first, with the `position` the stream starts at and the size of its device set;
  `reading` carries one committed event of one granted device
  (`telemetry-stream.v1`: `position`, `event_id`, `device_uuid`, `configuration_uuid`,
  `generation`, `readings[]`), in storage order, derived from the internal
  [committed feed](../reference/events.md#committed-telemetry) without its internal
  fields; `reset` says a resumed position is no longer retained; `closed` says the
  platform is ending the stream and why. The four payloads are contracts under
  [`contracts/events/v1/`](../../contracts/events/v1/) (`telemetry-stream`, `-open`,
  `-reset`, `-closed`) that the runtime, the API's relay and the SDK all test
  against.
- **Device subsets.** `devices[]` (or `devices=a,b`) narrows the stream to granted
  devices, at most 1000 distinct; any device outside the grant refuses the whole
  request with 404 and reveals nothing. Absent, the stream carries the whole resolved
  grant, which must hold 1 to 1000 devices (an emptied scope is 404, a larger scope a
  422 asking for a subset). A scope is re-resolved every 30 s: a device moved
  into a scoped branch appears, one moved out disappears, with no second `open`. When
  none is left, the stream stays open and carries no reading until one returns.
- **Positions and resume.** The `id` of a reading is its position: the committed
  outbox sequence as a decimal string, unique and increasing in storage order with
  gaps, opaque to clients. Reconnecting with `Last-Event-ID` (or `?after=`) replays
  every retained event after it for the device set, in order, then continues live
  with no gap and no repeat within one stream. A fresh stream opens at the
  organization's current head (`0` when it has no retained events). Across
  reconnections the stream is at-least-once: an event arrives again only when the
  client reconnects from a position before it, so deduplicate by `event_id` when it
  matters.
- **Reset.** Retention is the committed outbox's (eight days, or the tenant's
  retention when shorter). A position older than the organization's oldest retained
  event is answered with `reset` carrying the head, and the stream closes: take a new
  snapshot and reconnect from that position. The rule is conservative: it fires when
  anything of the organization older than the position was pruned.
- **Order of work.** Open the stream, take the snapshot (`POST telemetry/latest/query`)
  after the `open` (or `reset`) position arrives, then apply readings with a greater
  position. Within one connection a reading of the same device with a later
  `received_at` only ever has a greater position.
- **Lifetime and close reasons.** A stream ends after `IOT_STREAM_LIFETIME_SECONDS`
  (default one hour) with `closed` `lifetime` and its last position; the client
  reconnects and loses nothing. The relay re-checks every 30 s and closes with
  `grant_changed` (the grant revision moved: reconnect, and rebuild event cursors as
  documented for grants), `credentials_changed` (the token was rotated or expired, or
  the application revoked: obtain credentials first), `runtime_unavailable` (the
  internal relay failed, the runtime stopped, or the re-check itself failed: reconnect
  with backoff; a reconnect may be answered 503) or `shutdown` (the serving worker is stopping). A client that
  disconnects is recorded as `client`; a `reset` as `reset`. The runtime writes
  `: keepalive` after 60 s of silence and the relay does the same when the runtime is
  quiet for longer, so proxies and clients can tell a quiet stream from a dead one.
- **Limits.** Opening a stream counts as one request against the per-minute limit;
  data on it does not. 2 open streams per application, 10 per organization and
  `IOT_STREAMS_MAX_OPEN` (default 10) per deployment; the 429 carries
  `Retry-After: 30` and names the limit. A stream is open while its session row is
  not closed and was touched within 90 s, so a worker that died frees its slot
  without a reaper. A stream whose client simply dropped the connection still counts
  until the relay's next write notices (the next reading, or the keepalive after
  60 s of silence), so a client that reconnects the instant it disconnected can be
  refused once while it holds another stream: keep the position and retry after
  `Retry-After`. Operators see open streams on the admin app's organization menu
  (**Telemetry streams**) and in `iot_integration_streams_open{organization}`
  ([release](../ops/release.md#telemetry-streams-and-the-api-pool)); the runtime's
  `GET /internal/status` reports `streams.open` and `streams.dropped`.
- **Behind proxies.** The response carries `Cache-Control: no-store` and
  `X-Accel-Buffering: no`, which nginx honours; Caddy flushes `text/event-stream` as
  it arrives. A proxy that buffers responses or times out idle connections under 60 s
  shows a stream that never delivers or drops hourly: raise its read timeout above the
  keepalive interval and disable buffering for this path.
- **How it is served.** The runtime fans committed events out in-process to one
  subscriber per stream, filtered by the organization and device set the API resolved
  (it never decides a grant), catching a resumed subscriber up from the committed
  outbox first and joining the live feed by sequence. A subscriber that falls 1000
  events behind is closed and resumes with catch-up. The API relays the frames byte for
  byte and re-checks authorization between them. A stream is a goroutine and a connection
  to the runtime, not a worker; `IOT_STREAMS_MAX_OPEN` caps how many a deployment holds.

### Geofence activation

`POST geofences` and `PUT geofences/{uuid}` return 202 once the geofence is saved,
with an activation batch of one item per device. If the runtime rejects the geofence
itself, the request returns 422 and nothing is saved. After the save, an item the
runtime rejects, or that cannot be requested (its device or assignment is gone, or
the runtime is unreachable), is `failed` with a `diagnostic`; the other items are
still requested. Items and the batch settle when the runtime answers, whether or not
the activation is read. Each assignment's `target` says whether its rule is to be on
(`active`) or off (`inactive`): a `failed` one with `inactive` is a device that could not
be taken off yet. Retry a failed item with `POST .../items/{item}/retry`; a
pending item cannot be retried, nor one whose device a later activation turned the
other way (409). Coordinates and policy values may be sent as numeric
strings; they are stored and returned as numbers.

### Event feed

The feed is an ordered, per-organization journal of `integration-event.v1`
envelopes ([types](../reference/events.md#integration-events)). Writers lock the
organization's stream row until commit, so positions appear in commit order with
no gaps visible to readers.

- `GET events/checkpoint` returns a cursor at the current head; `GET events`
  returns `{data, next_cursor, has_more}` with `limit` 1–100.
- Cursors are encrypted and bound to the organization, application and grant
  revision. Token rotation keeps them; a grant change returns 409 (rebuild from a
  fresh checkpoint). A cursor from another application returns 422.
- Pages skip events for ungranted devices, and the alert events of an alert the
  application may not see ([above](#which-alerts-an-application-sees)); save
  `next_cursor` even for empty pages. The feed filters by device, not by event type.
- `command.status.v1` reports each status a command to a granted device reaches after
  it was confirmed (`sent`, then `observed`, `already_at_target`, `failed`,
  `timed_out`, `uncertain` or `cancelled`), whoever sent it; `application_uuid` names
  the application a person sent it through.
- To build a projection: take a checkpoint, read all current alert pages, then
  apply events after the checkpoint in order. Apply `data` as an authoritative
  snapshot. Record processed event IDs with your projection; the feed is
  at-least-once.
- Events are retained indefinitely for now; there is no retention floor or 410
  contract yet.

## Applications acting for a person

A partner application, such as a digital twin, can act for the person in front of it
([ADR-033](../adr/ADR-033-partner-applications-act-for-a-person.md), spec 040): send a
command, read a command and acknowledge an alert, logged as that person "through" the
application. An application token never can, whatever its abilities.

- **Off by default, twice.** **Partner connections** for the platform, in the admin app
  under [Platform features](platform-settings.md), which starts as
  `IOT_PARTNER_CONNECTIONS_ENABLED` says; and each organization's switch beside agent
  access in **Settings → AI apps** (administrators).
- **The application's client.** A manager of the application calls
  `POST .../applications/{application}/partner-client` with its return addresses (https,
  or http on localhost). That makes a confidential OAuth client (authorization code with
  PKCE) named after the application; the secret is shown once and belongs on the
  application's server. Calling it again gives a new client; `DELETE` removes it. Both,
  and revoking the application, disconnect everybody who connected it.
- **Connecting.** The application sends the person to `/oauth/authorize` with its client
  id; the portal's **Connect** page names the application and its organization and
  offers only the access level `operate`. A person can connect it only in the
  application's organization, only while partner connections are on there, and only
  when they hold `Device.command`. The connection is listed with the person's AI apps and
  revoked there, by the person or an administrator. Tokens last as agents' do: one-hour
  access tokens and 90-day rotating refresh tokens; 90 idle days end the connection.
- **Who the person is.** With `openid` (and `profile`, `email`) among the scopes, and
  sign-in apps switched on for the deployment, the answer also has an ID token and the
  access token reads `/oauth/userinfo`. An application that needs only that, and no
  access, is a [sign-in app](sign-in-apps.md) instead.
- **What `operate` permits**, on the integration API with the person's token
  (`partnerToken` in the OpenAPI description):

  | Method and path | Needs |
  | --- | --- |
  | `POST devices/{uuid}/commands/send` | The device in the application's grant, and `Device.command` |
  | `GET commands/{uuid}` | The command's device in the grant, and `Device.view` |
  | `POST alerts/{uuid}/acknowledge` | Every device the alert lists in the grant, and `Device.manage` |
  | `GET devices/{uuid}` | The application's own `devices:read`; adds `commandable_parameters` |

  Each is checked on every request, through the services the portal uses: a command
  keeps one outstanding command per parameter, the 30-second deadline, the building's
  writing switches and limits, and the override rules. Outside the grant the answer is
  404, as for every integration read; inside it, without the permission, 403.
  `commandable_parameters` lists what the person could command on that device now
  (with a building point's limits or states), so a twin shows a control only where one
  would work. A send without `idempotency_key` is a new command every time.
- **The log** has the person as the one who acted and the application's UUID and name in
  the entry, and a device's command list shows the application beside the person.
- **Outcomes**: `command.status.v1` joins the event feed and webhooks for granted devices
  (below), so the application learns what happened to its command without polling.
- **Refusals**: 401 when the connection was disconnected, has expired or its application
  was revoked (connect again); 403 when partner connections are off for the organization
  or the person left it; 429 past 120 requests a minute or 2,000 an hour per connection.
  `/mcp` refuses a connection at `operate`, and an AI agent's client cannot be connected
  at it.

## Webhooks

One HTTPS receiver per application, which must grant `events:read` and
`alerts:read`. A separate `webhooks-worker`
(`integrations:webhooks-work`) scans the committed journal and persists each delivery
before sending, so ingestion and alert evaluation never wait for a receiver.

- **Every save rotates the signing secret, cancels pending deliveries and starts at
  the current journal head.** History is not replayed; recover gaps through the
  feed.
- **Destinations**: `IOT_WEBHOOK_ALLOWED_HOSTS` lists exact hostnames (empty allows
  none). HTTPS on port 443 only; no credentials, query, fragment or IP literal.
  Every send resolves IPv4 and rejects the whole result if any address is private,
  loopback, link-local or reserved, then pins the validated address. A destination
  that is no longer allowed disables the endpoint. No proxies or redirects; 3 s
  connect and 5 s transfer timeouts. IPv6-only receivers are not supported. This is
  application-level egress control, not a network firewall.
- **Signature**: headers `X-Iot-Delivery-Id`, `X-Iot-Timestamp` (Unix seconds, per
  attempt) and `X-Iot-Signature: v1=<hex HMAC-SHA256>` over
  `timestamp + "." + deliveryId + "." + rawBody` with the secret as key. The SDK's
  `verifyWebhook` checks it with a 300-second skew window. A valid signature can
  be replayed; deduplicate by event ID before returning 2xx.
- **Retries**: 2xx is delivered. Timeouts, network errors (a failed DNS lookup
  included), 408, 425, 429 and 5xx retry at 10 s, 30 s, 2 min and 10 min, up to five
  attempts within 24 hours. Other responses, including redirects, fail immediately.
  A failed delivery blocks newer ones for that endpoint until it succeeds or fails
  terminally. At most one send per second per endpoint. Managers can retry a failed
  delivery from the current endpoint revision. A try whose lookup failed is recorded
  as `unsent`, since nothing left the platform; one with no acknowledgement is
  `unconfirmed`.
- Revoking the application or changing its grants disables the endpoint and
  cancels pending work.

For local checks, `compose.webhook-verification.yml` adds a sink at
`http://webhook-sink:8080/events`, allowed only in local/testing with the
verification flag ([testing](../dev/testing.md#verification-scripts)).

## SDK and sample host

[`@iot-os/integration-sdk`](../../packages/integration-sdk/README.md) (0.8.0, Node
22.12+, not published to a registry) covers devices (the device read includes
`profile`, `site` and `parameters`), sites, the hierarchy, alerts, the event feed,
webhook verification, telemetry (one device with `latestTelemetry()`, up to 100 with
`latestQuery()`, the stream with `telemetryStream()`), records, location bindings and
fixes, the location map and geofences. It validates responses at runtime, rejects
redirects, has a 15-second default timeout and never retries automatically. It accepts
every event type in the contract, `automation.triggered.v1` and `command.status.v1`
included. With a person's token (`personToken`, a token or a function that returns a
current one) it sends and reads commands and acknowledges alerts
([acting for a person](#applications-acting-for-a-person)); a client refuses, before
any request, what its kind of token would be refused.

[`apps/vertical-demo`](../../apps/vertical-demo/README.md) is a server-rendered
sample host that uses only the SDK and `@iot-os/ui`, proving that portable
components and machine credentials work outside the portal. It is a local
single-organization example, not a product.
