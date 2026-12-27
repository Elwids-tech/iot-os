# Device adapters

Adapters connect devices that speak their manufacturer's own JSON (or bytes) instead
of Sparkplug B: devices that publish MQTT, vendor MQTT brokers, vendor clouds that push
webhooks, and vendor REST APIs the platform polls. A tenant writes a small JavaScript
decoder; the platform runs it in a sandbox and republishes the result as Sparkplug B,
so the rest of the pipeline is the normal [device path](devices.md). The isolation
model is [ADR-010](../adr/ADR-010-per-tenant-adapter-runtimes.md), amended for webhooks
by [ADR-022](../adr/ADR-022-webhook-receiver.md); later protocols follow
[ADR-023](../adr/ADR-023-protocol-connectors.md).

Code: API [`domain/adapters`](../../apps/api-go/domain/adapters);
manager ([`lib/manager`](../../services/adapters/lib/manager): tenants, certificates,
brokers, webhook routes, deployments and its HTTP server), webhook receiver and runtime
[`services/adapters`](../../services/adapters); portal
[`src/adapters`](../../apps/portal/src/adapters). Simulators:
[`vendor_water_meter.py`, `vendor_env_sensor.py`](../dev/simulators-and-fixtures.md#vendor-mqtt-simulators-adapter-path),
and for HTTP sources `vendor_webhook_cloud.py` and `vendor_tracker_api.py`
([simulators](../dev/simulators-and-fixtures.md)). Spec: [020](../../specs/020-http-adapter-sources/spec.md).

Adapters are off unless `IOT_ADAPTERS_ENABLED=true` (the adapter Compose overlay
sets it); when off, the routes return 404 and the menu item is hidden. They appear
under **Build → Device adapters** for users with `Device.manage`.

## How it fits together

![Tenant-isolated ingress brokers and Node-RED runtimes](diagrams/device-integration-01-tenant-isolation.png)

([Mermaid source](diagrams/device-integration-01-tenant-isolation.mmd))

- Each organization gets its own **Mosquitto ingress broker** (TLS, one public
  port per tenant) and **Node-RED runtime** (no public port, editor disabled),
  created by `adapter-manager`. Devices keep their fixed manufacturer topics
  without colliding with other tenants.
- An adapter's **source** is one of:
  - **Tenant broker**: devices publish to the tenant ingress broker with a downloaded
    connection kit.
  - **Vendor broker**: the adapter subscribes to a reachable vendor MQTT broker with
    credentials the customer supplies.
  - **HTTP webhook**: the vendor cloud posts to the adapter's ingest URL. The platform
    **webhook receiver** checks the secret and limits and hands the delivery to the
    tenant ingress broker on a reserved topic (`iot-os/webhook/<adapter uuid>`), which
    the adapter subscribes to. The tenant runtime still has no inbound port.
  - **HTTP polling**: the tenant runtime calls the vendor REST API on a schedule and
    resumes from a cursor.
- The generated flow runs the decoder, then a platform-owned **managed Sparkplug
  B publisher** that owns births, deaths, aliases, sequence and `bdSeq`, and
  publishes to the platform broker as group `adapters-<organization uuid>`,
  edge node `adapter-<adapter uuid>`. It keeps each source's last birth in the
  runtime's `/data`, so a redeployed publisher announces every known source right
  after its NBIRTH instead of leaving them offline until they report again. It does
  the same on `Node Control/Rebirth` and when the platform's host comes back online.
  A message the platform broker had not acknowledged when the connection dropped is
  sent again after the births of the next connection.
  Because the platform defines these births, a device fed by an adapter activates
  against its source's last stored birth when the source has not announced itself
  since a restart ([devices](devices.md#configuration-and-activation)).
- That edge node is the adapter's **gateway** record
  (`adapterGateway` in [`deploy.go`](../../apps/api-go/domain/adapters/deploy.go),
  linked by `device_adapters.sparkplug_gateway_id`), created at the first deploy with
  the broker login the publisher uses. The data plane needs it: it identifies the
  source of every reading and its discovered sources hang off it. People never manage
  it, so the portal shows the adapter in its place
  ([a device adapter's gateway](devices.md#a-device-adapters-gateway)): it is left out
  of **Fleet → Gateways**, its gateway address opens the adapter, adapter-fed devices
  name **Adapter: *name*** instead of a gateway, and it has no firmware, settings or
  hand-made setups.
- **Offline alerts** treat the adapter as platform infrastructure
  ([offline alerts](alerts.md#offline-alerts)):
  - Only a new reading counts as hearing from an adapter's device: a DDATA with at
    least one reading not marked historical. The births the publisher announces again
    after a restart or a rebirth request, and history (a backfill, a cursor reset, a
    record older than the newest already sent), are the publisher repeating itself.
    They neither keep a device online nor move its last-seen time.
  - The publisher's node death (a redeploy, which activating a device causes, a
    restart, a platform deploy replacing the tenant runtime, or a pause) is a
    platform-side interruption. Its devices show unknown ("Adapter restarting; waiting
    for it to reconnect", or "adapter paused"), not offline; they are not judged while
    it lasts, and at its next node birth the time it was down is left out of each
    device's silence.
  - Adapter devices always use the **connects to report** style, and an adapter's edge
    is never a gateway, so each vendor device is judged by its own silence. Their
    automatic *Offline after* includes the running revision's poll interval.
- **Serving other organizations.** A device moved to another organization of the
  same billing account keeps reporting through the adapter, which stays here with its
  credentials, decoder and Discovery ([moving devices](devices.md#moving-devices),
  [ADR-039](../adr/ADR-039-hosted-devices-and-moves.md)). The moved device gets an
  installation of its own on the same source, owned by this organization, and the
  adapter is redeployed once so the publisher stamps it. **Sources** and Discovery
  show such a source **In use in *organization***, with no link and nothing of the
  device, and activating it again is refused naming that organization. Archiving a
  device, here or in the other organization, ends its installation, so the source can
  be activated again.
- The API owns adapters, revisions, fixtures, credentials and discovery. It calls
  the manager's private API from the `device-adapters` queue
  (`adapter-worker`); the runtime reports back to `POST /api/internal/adapters/events`
  with a per-tenant token.

## Sources in detail

### HTTP webhook

- **Ingest URL**: `{IOT_WEBHOOK_PUBLIC_URL}/w/<identifier>`, stable for the adapter's
  life. Paths below it reach the decoder as `input.topic`. Only `POST`; bodies up to
  1 MiB after decompression (gzip, deflate, br), headers up to 16 KiB.
- **Authentication**, chosen in the source settings: **HMAC signature** (recommended:
  HMAC-SHA256 of the raw body, after decompression, in a header you name, hex or
  base64, optional prefix such as `sha256=`; with a timestamp header the signed string
  is `<timestamp>.<body>` and must be within 5 minutes), **header token** (`Bearer` or
  raw), or **URL token** (a path segment after the identifier; the weakest, for clouds
  that cannot set headers; removed before the decoder sees the path).
- **Secrets**: generated (shown once) or, for HMAC, pasted from the vendor. At most two
  are active: creating a second rotates, and the first keeps working for 7 days or
  until revoked. Revocation reaches the receiver within seconds; neither needs a new
  revision. Each change is audited with the secret's label, never its value.
- **Answers**: `202 {"delivery_id"}` once the tenant broker acknowledged the delivery;
  `401` for any authentication failure (same body); `404` unknown URL; `405`; `413`;
  `429` and `503` with `Retry-After`. Until a revision is deployed, deliveries are
  answered `202` and kept as samples (the last 20, 7 days) to turn into fixtures.
- **Limits** (operator-configurable): 10 a second per adapter with bursts of 100, 50 a
  second per organization, 30 failed authentications a minute per address (then `429`
  for 5 minutes). While the adapter's runtime is offline, at most 500 deliveries or
  32 MiB wait in its broker session; after that the receiver answers `503`.

### HTTP polling

- The request is a settings form: `GET` or `POST`, an HTTPS URL, query parameters and
  headers (and a JSON body for `POST`) with placeholders `{cursor}`, `{window_start}`,
  `{window_end}`, `{now}` and `{page_size}`; a time format (ISO 8601, epoch seconds or
  milliseconds); a page size and its parameter; where the records are (a JSON
  Pointer, empty for a top-level array); and the cursor: a **timestamp** or a
  **next-page token** read from the response by JSON Pointer, or a **time window**.
- Credentials (an API key in a header or a query parameter, a bearer token, or basic
  authentication) are stored encrypted with the revision's secrets and redacted from
  everything shown, including Fetch now and the assistant's view.
- Runs every 5 minutes by default (1 minute to 24 hours), with jitter. A run fetches
  up to 20 pages; when it reaches the limit the next run follows after 5 seconds. Each
  page becomes one batch: every record is one decoder input, results are published
  oldest first, and the cursor file is committed only after the page is settled. An
  organization makes at most 60 polling requests a minute.
- `408`, `429`, `5xx` and network errors, an answer cut short among them, back off
  from the interval to 1 hour, honouring `Retry-After`. `400`, `401`, `403`, `404`, a
  non-JSON body or a missing records location stop polling with the reason until a new
  revision is deployed or the person resumes it. A full page whose cursor did not move
  ends the run with **Cursor did not advance**.
- Only public addresses: every address a host resolves to must be public, the
  connection uses the address that was checked, and redirects (at most 3) are checked
  again, with credentials sent only to the original host. Pages are limited to 8 MiB
  and 5,000 records, requests to 30 seconds.
- **Fetch now** runs one request with the saved draft and credentials, shows the
  status, a redacted excerpt, the first 20 records and the next cursor, and moves
  nothing. It is limited to 6 a minute per adapter, shared with the assistant.
- The first deployment asks where the cursor starts (1 hour back by default, at most
  30 days). If that deployment fails, the next one can choose again, until the source has
  run. A time with an offset is kept as the same moment in UTC. **Reset cursor** and
  **Resume** redeploy the applied revision; reset is audited. Records fetched again are
  deduplicated by `messageId`.
- A revision with another kind of cursor starts again: a token source without a cursor,
  a timestamp or a window at the start chosen last, at most 30 days back. Rolled back to
  the kind it had, it goes on where it was, unless the cursor was reset or a start was
  chosen since. Any other redeployment or restart goes on from the committed cursor. A window, and a start the
  vendor has not answered yet, are written in the revision's time format.

### OPC UA

An OPC UA data source reads a building's server through a saved connection, with a
reviewed point map instead of a decoder ([spec 038](../../specs/038-opc-ua-connector/spec.md),
[ADR-052](../adr/ADR-052-server-connections-and-point-maps.md)). The flow is source, publisher and reporter.

- The tenant runtime keeps one session per connection, shared by every data source that
  reads through it, and rebuilds it after a failure with pauses from 1 second to 5
  minutes. A point map the server would not let it start collecting is tried again with
  the same pauses while the session is open. Each data source subscribes to its points
  (one subscription per sampling interval, the deadband on the server when it can) and
  reads them all once per rhythm (5 minutes by default), stamped with the server's time,
  so a steady device still reports.
- Each equipment of the map is one source, named by its display name with parent names
  added until unique (**L03-Z2 / L03-VAV-2**), with its path as the source id. Nothing is
  stored until it is activated; the Devices tab activates any number of them at once,
  as one queued batch and one redeployment (`candidates/activate`, up to 200). A source
  that is refused, at the billing account's device limit for one, fails with its reason
  and the rest go on; a batch that stops halfway still redeploys for what it activated.
- A value the server calls bad is published as null with `quality: bad` and the
  server's reason, and stored as unknown with it; an uncertain value keeps its value
  with `quality: uncertain` ([source quality](devices.md#measurements-and-history)). A
  report of nothing but bad values is not hearing from the device, so a dead controller
  goes offline by the normal rule. The automatic **Offline after** uses the rhythm as
  its poll interval.
- A 64-bit integer is read as a number. Past 2^53 a number is the nearest a double
  holds, as in the preview; for an integer parameter, which is kept exactly, such a value
  is bad with **The value does not fit integer**.
- The names of a multi-state point stand at the numbers the server gives them
  (`EnumValues`), so a list that starts at 1 has no name for 0, and a command that may
  send 0 does not pass the review. A number below 0 or past 63 in a list with gaps has no
  name. Earlier versions kept a command's labels by their places in the server's list; the
  next save corrects those. The review refuses a command whose label is what the server
  calls another state, unless the labels only exchange the states' own names, as
  equipment wired the other way round needs. Labels that fit other equipment, as in a
  device type two data sources share, are for a person to correct.
- The runtime reports the connection's state and counts every minute, the points it
  could not collect, and a server certificate that no longer matches the accepted one;
  collecting through that connection then stops until a person accepts the new
  certificate.

**Running it** (spec 038 US5):

- The data source's **Overview** shows its connection: connected or not and since when,
  the security in use, the points this source reads and how many are bad now, the
  values received in the last hour, certificates to review or about to expire, and the
  last ten problems. Each data source reports its own counts; a connection shared by
  several shows their sum, and a source silent for 15 minutes stops counting. Values
  are counted per minute, so a report repeated within a minute changes nothing.
- **Activity** lists the points the server refuses, by equipment and reading, with the
  server's reason and since when. The rest are collected; refused points are tried
  again at each reconnection.
- **A changed server certificate** stops collecting and shows **Server certificate
  changed** with **Review certificate**. Accepting it (`server-certificate/accept`,
  `Device.manage`) redeploys the applied revision of every data source on that
  connection as it is: a revision runs with the certificate accepted last for its
  address, because trusting a certificate is a person's decision on the connection,
  not part of the point map. The change and the acceptance are in the activity log,
  the acceptance naming the data sources it restarted.
- **Expiring certificates**: `adapters:check-certificates` runs daily at 07:10 UTC and
  marks a connection whose server certificate or platform certificate expires within
  30 days (`certificate_notices`). People with `Device.manage` in the organization are
  emailed once per certificate; a renewed certificate clears its notice.
- **Limits** (FR-037): 10 connections and 10,000 collected points per organization by
  default (`IOT_OPCUA_MAX_CONNECTIONS`, `IOT_OPCUA_MAX_POINTS`). Collected points are
  those of the revisions that run, every reading on every equipment; a draft takes
  nothing. Saving refuses a map over the limit on its own, the review check reports
  the excess, and deploying a new revision past the limit is refused with the excess
  stated. Redeploying what already runs is never refused.
- **Browsing while collecting**: while the organization's runtime collects through a
  connection, the manager browses and reads through that runtime's session (an
  administrator-only runtime route), so a server that allows one session can still
  be browsed. Settings that differ, such as a new password, open the manager's own
  session instead.
- **Failure reasons** a connection reports, with their fix: `unreachable`,
  `address_not_allowed`, `server_certificate_changed`, `client_certificate_untrusted`,
  `sign_in_refused`, `server_busy`, `clock_difference` and `timeout`.
- **The assistant** browses and searches a connection's tree, reads current values and
  proposes point maps (a change to the bound data source, or a new data source for a
  published device type), checked like a saved map. It never sees secrets and cannot
  accept a certificate, deploy or activate ([assistant](assistant.md)).
- Discovery and Add device name an OPC UA source by its equipment, as the Devices tab
  does.

**Command points** (spec 040, [ADR-056](../adr/ADR-056-writing-to-a-buildings-server.md)).
A point map can say that a point may be written, and a command to it is written to
the building's server by the organization's adapter runtime
([how a command is delivered](#delivering-a-command)).

- **Writing is off three times.** **Writing to buildings** for the whole platform, under
  **Platform features** in the admin app (a super administrator; until one saves it, the
  server's `IOT_BUILDING_WRITES_ENABLED` applies,
  [platform features](platform-settings.md)), **Writing to buildings** on the organization
  (platform staff, `PUT /api/v1/admin/organizations/{organization}/building-writes`),
  and **Allow writing through this connection** on the connection. All are off by
  default, an upgrade turns nothing on, and each change is in the activity log with who
  made it. The connection page shows all three under **Writing to the building**.
- **A connection writes with its own sign-in.** The write sign-in (a user name and
  password, or a certificate) is separate from the one the connection reads with,
  encrypted the same way, never returned and never sent with browsing or reading. A
  deployment carries it only for a data source with a command point and only while all
  three switches are on, as the connection holds it then: setting, changing or removing
  the sign-in, and turning any of the three switches, deploy the
  applied revisions of those data sources again as they are (logged as `redeployed`),
  so the adapter gains or loses the sign-in with the decision. A data source that is
  being deployed at that moment is deployed again when that deployment is over (checked
  every ten seconds, for five minutes). `PUT`/`DELETE adapter-connections/{c}/write-sign-in` and
  `PUT adapter-connections/{c}/writing` need `Adapter.write-access` besides
  `Device.manage`. Removing the sign-in turns the connection's writing off.
- **Test connection** also signs in with the write identity and reads what it may do
  with one command point of a data source on the connection. It writes nothing, and a
  write sign-in the server refuses does not fail the test: reading goes on.
- **The Command column** of the readings table shows which points the server marks
  writable (its access level, whoever is signed in). Only those can be made a command,
  and only when the connection has a write sign-in. The panel sets the limits (filled
  from the server's range and narrowable, never wider), the states that may be sent,
  the reading that shows what the point is set to, and whether writing it takes the
  equipment out of automatic, with the value that means automatic. A command point
  cannot have a scale or an offset. For a map made earlier the editor asks the server
  once (`point-map/command-points`, on the map's first equipment).
- **The review check** verifies each command point on every equipment: a point the
  server does not let be written, limits wider than the server's and a state the
  server does not have are problems, and so is a command point on a connection without
  a write sign-in. An answer from a tenant runtime older than this (it says nothing
  about writing) is set aside and the manager asks the server itself.
- **The device type follows.** Saving a map with a command point whose parameter does
  not accept commands publishes a new revision of the device type with exactly that:
  the parameter accepts commands and its control starts from the limits (a slider for
  a percentage, a number otherwise, choices for a state). It needs
  `DeviceProfile.update` and `DeviceProfile.publish`, and is refused when the device
  type has unpublished changes or the data source uses an older revision, so nothing
  else is published with it. Every other parameter is unchanged. The limits are
  display hints on the device type, never its validation: a value the building reports
  outside them is still a good reading. What may be sent is checked against the
  deployed map.
- **Devices already collected follow the deployed revision.** After a deployment, each
  active device of the data source whose configuration commands other readings than
  the map marks is reconfigured as an activation would configure it (the same
  mappings, with the command metric added or removed). A device that is being moved,
  commanded or reconfigured keeps its configuration and is named in the API log; open
  it and activate its configuration, or deploy again. A point added to the map in the
  same save is not in the device's last birth yet: the adapter announces it when it
  starts on the revision, and each device is checked again at every birth from its
  adapter, so it follows then (a minute or so after the deployment). A device that
  moves to a new configuration this way leaves automations bound to it suspended with
  `binding_changed` ([automation](automation.md#when-a-binding-no-longer-holds)).

<a id="delivering-a-command"></a>**Delivering a command.** A command to a collected
device is the platform's ordinary [device command](devices.md#commands-and-controls): the runtime
publishes it as the Sparkplug device command it publishes for any device, with the
command's id in the payload's `uuid`, and the adapter that publishes the device answers.

- **What is written.** The adapter finds the reading in the deployed point map, checks
  the value against the map again (a command point, inside its limits or states), finds
  the node by the path of names collecting uses and writes only when that confirms it,
  the server lets the write sign-in write it, and the value fits the node's data type.
  It writes through a session of its own, signed in as the write identity, opened at
  the first command and closed after a minute without one. Nothing is cached between
  commands and nothing is retried.
- **The answer** is one `command-result.v1` (`contracts/adapters/v1`), sent as the body
  of a data message for the device on the adapter's own edge node. Accepted leaves the
  command pending: only the reading named as its state completes it. Refused fails it
  at once with one of eight reasons: `not_allowed`, `out_of_range`, `wrong_type`,
  `not_writable`, `not_found`, `rate_limited`, `no_connection` and `refused` (any other
  bad status), with the server's status name where the server answered.
- **Read back at once.** After a write the server took, the adapter reads the reading
  named as the point's state and reports it with the server's time, so the command is
  observed in a second or two instead of at the point's next sample. It is still the
  reading that completes the command.
- **Never queued, never twice.** A connection that is not collecting refuses with
  `no_connection` at once. A command id answered before is answered from the adapter's
  record of the last ten minutes. A command that reaches the adapter more than 30
  seconds after it was sent is dropped unanswered, and the platform times it out.
- **Rate limit.** One connection writes at most `IOT_OPCUA_WRITES_PER_SECOND` (10)
  commands a second with a burst of `IOT_OPCUA_WRITE_BURST` (20), whichever data source
  or person they come from. A command over it is refused as `rate_limited`, not
  delayed. The connection page shows the limit; it travels with each deployment.
- **An adapter without the write sign-in** (a switch was off when it was deployed)
  answers `not_allowed`. The platform refuses such a command before it is sent, so this
  is seen only when a redeployment after a switch was turned has not been applied yet.

## User flow

![Device adapter onboarding journey](diagrams/device-integration-02-onboarding.png)

([Mermaid source](diagrams/device-integration-02-onboarding.mmd))

Setting an adapter up and running it are two views of the same page. Until the
first deployment the page is four steps, **Source**, **Decode**, **Deploy** and
**Devices** (plus **Activity**). Each step's mark comes from the adapter's saved
state (the six checklist items: device type, connect, capture samples, decoder,
test and deploy, activate devices): a check when done, otherwise waiting, needs
attention or not started. One line under the steps says what is next and why (for
example **Waiting for the first delivery**) and opens the place to act. A new
adapter starts with one question, how the data reaches the platform, and shows the
name, device type and that source's settings only after the answer; **Change
source** brings the question back.

Once a revision is deployed the page is a record that opens on **Overview**: the
source, the decoder and the devices it feeds at a glance, each opening its tab
(**Devices**, **Source**, **Decoder**, **Deploy**, **Activity**), and one notice
when a saved draft is not live yet. The header names a source or publisher only
when it is not connected.

The **assistant**
([onboarding](assistant.md#device-onboarding)) walks the same steps beside the page: **Ask the assistant** beside the steps during setup, in the
adapter's ⋯ menu once it is live, or the header **Assistant** on any adapter page.

1. Create an adapter: pick a published profile and name the reusable device-type
   adapter. Once devices are active through it, the adapter can move only to another
   revision of the same profile that keeps every reading it publishes (same key,
   parameter, type and unit), for example one that adds readings. Active devices keep
   their configured revision and ignore the new readings until each one is upgraded
   on its configuration; a different profile, or a revision that drops or changes a
   reading, needs a separate adapter.
2. Choose the source and connect it: the tenant broker; a vendor broker URL with
   credentials, CA and topic filters (passwords never go in the URL); a webhook
   (create a secret and paste the URL and secret into the vendor cloud); or a polling
   request with its credentials, checked with **Fetch now**.
3. Capture samples: webhook deliveries, Fetch now records and discovered sources can
   be added to the fixtures in one click, with the input fields the decoder will see.
4. Write the decoder, or let the assistant draft it from the samples and
   documentation. Assistant changes are proposals you apply to the draft; the
   assistant cannot deploy.
5. Test the exact revision. Only a revision that passed its test can be deployed.
   An adapter has one draft: saving edits it in place, and a change to its content
   clears its test result. Once a deployment uses the draft it is kept exactly as
   deployed, and the next save opens the next revision
   ([ADR-055](../adr/ADR-055-one-adapter-draft-until-deployed.md)).
6. **Deploy**. Applied status changes when the tenant runtime acknowledges the
   revision. Broker and publisher connectivity are reported separately. Pause and
   rollback to a previously tested revision are available.
7. For devices that can be pointed at a broker, create a hardware credential and
   download its kit (`device-config.json`, `ca.crt`, `quickstart.md`). Credentials
   can be rotated and revoked.
8. Activate a discovered serial number: a new device named after the serial, or an
   inactive registered one, gets every profile reading the source has reported
   mapped and applied in one step. A reading it has not reported yet (a tracker
   without the IO harness never sends its inputs) is left out and joins when the
   device's configuration is upgraded after it reports. On the device's
   **Configuration** tab such a reading may stay unmapped too (a tracker with four probe
   inputs and one probe fitted applies with one probe mapped); a source that has reported
   none of the profile's readings cannot be activated yet. Unknown serials and retained messages stay previews; nothing is stored as
   production telemetry until a device is activated. When the source has already
   reported, **Activate** asks whether its last report becomes the device's first
   readings, kept at the time the source observed them, or the device starts from its
   next report. Readings older than the organization's retention are never kept, the
   choice applies to the first activation only, and kept readings neither mark the
   device online nor trigger automations, which start after them. The same **Activate** appears
   wherever the source shows up: the adapter's Devices tab, **Discovery** and
   **Add device** (which list it by serial, not by its `src-…` Sparkplug ID), and the
   assistant once serials are waiting. Adapter sources never go through
   manual mapping: the device configuration page does not offer them, and the API
   refuses them for a device not activated through the adapter, so readings always
   keep their installation and adapter revision.

Stored observations and committed events keep `installation_uuid`,
`adapter_revision_uuid` and the manufacturer serial next to the stable device
UUID, so replacing hardware later can keep the device's history.

**Delete** (the workbench's ⋯ menu, or the list's row menu) removes an adapter
nothing uses: no device was ever activated through it, and no device or onboarding
uses a source its gateway reported. Otherwise the menu says why and the API answers
409. Deleting removes the runtime first (the flow, the tenant broker identities,
the webhook route and the cursor, dedup and birth files), retires the gateway's
platform broker identity, then deletes the adapter's records and its gateway in
one transaction ([`adapterwrites.go`](../../apps/api-go/domain/adapters/adapterwrites.go)).
Presence and birth events never recreate an adapter gateway, so a death the
publisher sends while stopping cannot bring it back.

## Decoder contract

```js
function decode(input, helpers) {
  const p = input.payload;
  return {
    sourceDeviceId: p.serial,
    metrics: [
      { name: "flow_rate", value: p.flow_ml_min / 1000, unit: "L/min" },
      { name: "total_volume", value: p.total_ml / 1000, unit: "L" }
    ]
  };
}
```

![Water-meter payload decoding](diagrams/device-integration-03-water-meter.png)

([Mermaid source](diagrams/device-integration-03-water-meter.mmd))

- `input` has `payload` (parsed JSON or null), `bytes`, `payloadBase64`, `topic`,
  `receivedAt`, `retained`, `qos` and `source` (`mqtt`, `webhook` or `poll`). Webhook
  deliveries add `http` (`method`, `path`, `query`, `contentType`, `headers`,
  `deliveryId`; credentials and proxy headers removed) and use the path below the
  ingest URL as `topic`; polled records add `poll` (`page`, `index`, `count`,
  `cursor`). `helpers` provides `uint16BE` and `uint32BE`.
- Output: one result or a list of 1–500 results, each `sourceDeviceId` and `metrics`,
  plus optional `observedAt` (ISO timestamp) and `messageId`. Units must match the
  pinned profile, so device mappings use `conversion_mode: none`. Each result is
  validated alone. A `sourceDeviceId` with a NUL character is refused, so strip the
  padding from a fixed-width serial in the decoder.
- **Timestamps.** A result with `observedAt` is source-timed. Without it the readings
  are **receipt-timed** (the time the platform received the message, delivery or
  page), for every source; location bindings then report an untrusted time instead
  of a position. Return `observedAt` whenever the vendor gives one. A result older
  than the newest already published for that source is kept as history and never
  replaces the latest value; one older than the organization's telemetry retention is
  refused. `/app/api adapters:timestamp-audit` lists deployed adapters whose
  location devices are affected.
- **Deduplication.** Results with `messageId` are stored once per adapter and source
  for 7 days or the last 100,000 identifiers, across restarts and redeployments.
- **No drops.** A source acknowledges a message only after it is published or
  recorded as a failure, so a busy decoder or an unreachable platform broker leaves
  the backlog in the source broker (or the next page) instead of dropping it.
- Metric values can be numbers, safe integers, booleans or strings.
- Sandbox ([`lib/decoder.cjs`](../../services/adapters/lib/decoder.cjs),
  [`lib/decoder-worker.cjs`](../../services/adapters/lib/decoder-worker.cjs)):
  QuickJS with a fresh context per message, 100 ms execution budget (CPU time
  of the decoder's own code; creating the context and parsing the input do not
  count), 16 MiB memory, 1 MiB raw input, 64,000-character decoder. QuickJS
  cannot interrupt a single long built-in call, such as a backtracking regular
  expression, so the worker is also stopped after 500 ms of CPU time from the
  start of the decoder's code. Loading QuickJS and preparing the input may use
  at most 5 s of the worker's CPU ("Decoder setup exceeded its CPU limit"). A
  worker whose CPU time stops advancing for 30 s is stopped too ("Decoder
  worker did not start" before QuickJS loads, "Decoder worker stopped
  answering" after). No limit counts wall time, so a busy host slows decoding
  down without failing it. No host APIs, filesystem, network, secrets, modules,
  async or persistent state.
- Invalid messages produce diagnostics. Partial messages update only the metrics
  they carry. Missing values are never replaced with zero, and a decreasing
  monotonic counter needs review.

## Diagnostics

The **Activity** tab shows outcome counts for 24 hours and 7 days (accepted,
unauthenticated, stale signature, too large, rate limited, paused, broker
unavailable, decoded, decode or validation failed, duplicate, historical), the last
rejected and failed deliveries (with the decoder error and an excerpt you can add as
a fixture; bodies of unauthenticated deliveries are never kept), and for polling the
last runs with their cursor, the next run, **Reset cursor** and **Resume**. The
directory, the workbench and the device's ingestion diagnostics (and the
`get_ingestion_diagnostics` agent tool) show the source state: **Receiving**, **No
deliveries yet**, **Rejecting**, **Polling**, **Retrying** or **Stopped** with the
reason. Records are kept 7 days (`adapters:prune`, daily). The receiver exports
`iot_webhook_deliveries_total{outcome}` and `iot_webhook_handoff_seconds` on its
private port 9105.

## Running locally

Adapters need the Devices stack plus [`compose.adapters.yml`](../../deploy/compose/compose.adapters.yml)
and a private env file (keep it under `.local/`) with:

| Variable | Purpose |
| --- | --- |
| `IOT_ADAPTER_MANAGER_TOKEN` | Bearer token between API and manager; at least 32 random bytes |
| `IOT_ADAPTER_HOST_STATE_DIR` | Absolute private host directory for tenant state (mounted as `/state`) |
| `IOT_ADAPTER_DOCKER_NETWORK` | Network tenant containers join (default `iot-os-dev_internal`) |
| `IOT_ADAPTER_PUBLIC_HOST`, `IOT_ADAPTER_BIND_ADDRESS` | Hostname in kits and the interface tenant brokers bind to (`localhost` / `127.0.0.1` for simulators) |
| `IOT_ADAPTER_PORT_BASE`, `IOT_ADAPTER_PORT_LIMIT` | Tenant broker port range (default 19000–19999) |
| `IOT_ADAPTER_PLATFORM_RANGES` | The platform's own network subnets, comma separated. An organization cannot be allowed an OPC UA range that reaches one. Empty by default: set it before allowing private ranges |
| `IOT_WEBHOOK_PUBLIC_URL` | The webhook receiver's public address (`http://localhost:8095` locally); empty disables webhook sources |
| `IOT_WEBHOOK_RECEIVER_TOKEN` | Bearer token for the receiver's reports to the API; at least 32 random bytes |
| `IOT_ADAPTER_ALLOW_PRIVATE_BROKERS` | Development only: lets vendor brokers and polling reach private addresses, and polling use plain HTTP, for simulators |

Build `adapter-runtime-image` before starting `adapter-manager` and
`adapter-worker`, and include the adapter env file every time you rebuild the API
family ([gotchas](../dev/gotchas.md#local-stack)). The `webhook-receiver` service
mounts `${IOT_ADAPTER_HOST_STATE_DIR}/webhooks` read-only and listens on
`127.0.0.1:8095`.

Tests: `npm test --prefix services/adapters` (sandbox, flows, and the manager against a
stand-in for Docker and the tenants' brokers). The integration
test (`npm run test:integration`) needs Node-RED 4.1.13 installed into
`.local/adapter-tests` and Mosquitto on `PATH` (`MOSQUITTO_BIN` to override); it
starts temporary brokers and Node-RED processes, checks both source paths and
tenant isolation, and feeds captured packets through the runtime's Sparkplug parser.

## Operations

In a release, adapters require the Mosquitto broker profile and pinned
`ADAPTER_MANAGER_IMAGE` and `ADAPTER_RUNTIME_IMAGE`. Tenant broker data,
encrypted flows, sequence state, certificates and keys live under
`${STATE_DIR}/device-adapters/<tenant uuid>`; backups stop the manager, worker and
tenant containers and restart only those that were running
([release](../ops/release.md)).

- Open and firewall the tenant port range before connecting real hardware.
- **Webhooks**: add a DNS record for the receiver's host (for example
  `hooks.<domain>`), set `IOT_WEBHOOK_PUBLIC_URL` and a 64-hex
  `IOT_WEBHOOK_RECEIVER_TOKEN`; the release renders a Caddy site that passes only
  `/w/*` to `webhook-receiver`. The receiver runs whenever adapters are enabled and
  answers 404 until an adapter has a route. Setting the address on a running host
  takes a deploy (a tooling ship with `--source-commit` is enough), which renders
  the site and recreates Caddy. Its routing file,
  `${STATE_DIR}/device-adapters/webhooks/routes.json`, holds tenant broker passwords
  and HMAC secrets and is backed up with the rest of the adapter state.
- **Polling** needs outbound HTTPS from the tenant runtime containers to the vendor
  APIs.
- Tenant certificates last one year; renewal is manual
  ([steps](../ops/incident-runbook.md#tenant-certificates)). adapter-manager logs a
  warning from 30 days before expiry and counts them on its `/health`.
- Tenant containers are recreated from the configured image on the next deploy if
  its digest changed.
- Known risks (Docker socket on the manager, tenant containers on the platform
  network) are in [ADR-010](../adr/ADR-010-per-tenant-adapter-runtimes.md).

## API and permissions

Under `/api/v1/organizations/{organization}/device-adapters`
([routes](../../apps/api-go/routes/api.go)): list, create,
read, update and delete adapters; `test`, `connection-test`, `deploy`; `candidates` and
`candidates/{c}/activate`, and `candidates/activate` with `candidates/activations/{batch}`
for up to 200 sources at once; `credentials` with `kit`, `rotate` and `revoke`;
`webhook`, `webhook/secrets` and `…/revoke`, `deliveries`; `fetch-now`, `poll-runs`,
`cursor`, `resume`; assistant `proposals` and `decision`. Reads need `Device.view`,
changes need `Device.manage`, and broker sources, webhook secrets, polling
credentials, Fetch now, cursor resets and hardware credentials also need
`Device.manage-connections`. A connection's write sign-in and writing switch need
`Adapter.write-access` ([command points](#opc-ua)). The webhook receiver reports to
`POST /api/internal/adapters/receiver-reports` with its own token.

A command point that takes equipment out of automatic is an
[override](devices.md#overrides): it gets a duration, and the platform releases it.

Not built yet: vendor command encoding (downlink), local-only brokers behind
customer firewalls, and the guided hardware replacement flow with counter
continuity ([roadmap](../roadmap.md#next)).
