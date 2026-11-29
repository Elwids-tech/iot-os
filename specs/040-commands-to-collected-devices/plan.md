# Implementation Plan: Commands to Collected Devices

**Branch**: `spec/040-commands-to-collected-devices` | **Date**: 2026-11-29 | **Spec**: [spec.md](spec.md)

## Summary

A device collected from a building's server becomes controllable through the command
path Sparkplug devices already use. Four things are missing today and each is one
layer:

1. **A point map cannot say a point is a command.** `PointMaps` builds every parameter
   with `accepts_command` false and names no command metric.
2. **A connection has no identity to write with**, and nothing says it may.
3. **The tenant's adapter takes no device command** and its OPC UA library never
   writes.
4. **An application cannot command at all.** ADR-033 decided how; none of it is built.

Nothing changes in how a command is prepared, confirmed, timed, observed or logged
(`DeviceCommandService`, `services/runtime/internal/app/commands.go`). The runtime
already publishes a device command for a parameter with a command metric; the adapter
becomes something that listens for it.

Seven pull requests after this one, each based on `main` and opened after the one
before merges. Writing reaches a building for the first time in pull request 2, and
only where three switches have been turned on.

## Technical Context

**Languages**: PHP 8.4 (Laravel API), Go (runtime), JavaScript (adapter runtime,
`services/adapters`), TypeScript (portal, admin, SDK), Python (simulator tooling).

**Reused, unchanged in behaviour**: `DeviceCommandService` (prepare, confirm,
one outstanding per parameter, 30 s deadline, `already_at_target`, expiry),
the runtime's `commandCheck`, `dispatch` and `observe`, `command.status.v1`,
automation command grants (`DagActions`, `DagDeployment`), the activity log (ADR-028),
Passport and the connect page that agent connections use (ADR-018).

**New dependencies**: none. `node-opcua-client`, already in the adapter runtime,
writes as well as reads.

**Storage**: PostgreSQL. Three additions: a write sign-in and a writing flag on a
connection, an `overrides` table, and a level on connections for `operate`. Point map
revisions gain fields inside their existing JSON.

**Testing**: API feature tests on PostgreSQL; contract fixtures and cases for the
point map and the adapter's command result; adapter unit tests against a stub server
and integration tests against the simulator; Go unit tests for the rate limit and the
failure reason; Playwright for the portal; the SDK's own tests; the simulator's write
contract test. Every pull request rebuilds the containers it touches and runs its
quickstart step against the simulator.

**Constraints**: a command is never queued, never resent on its own, and never written
to a node the adapter cannot confirm. Writing is off by default at three levels. The
building's own safety stays in the building.

**Scale**: the simulated tower has 539 command points on 299 devices. The per
connection rate limit starts at 10 writes a second with a burst of 20, set in the
adapter's deployment and shown on the connection.

## Constitution Check

*Checked before the design below and again after it.*

| Principle | Status |
| --- | --- |
| I. Laravel owns intent; Go executes | Pass. Laravel decides what may be commanded and by whom; the runtime dispatches and observes; the adapter, in the tenant runtime, is the only thing that touches the building. Laravel opens no session to a server. |
| II. Immutable versions, explicit activation | Pass. Command points are part of a point map revision: reviewed, deployed, acknowledged. The write sign-in travels with a deployment as the connection holds it then, the way an accepted server certificate does, and only while every switch is on. Turning writing off is a setting, not a revision: the platform refuses at once, and the applied revisions are deployed again without the sign-in. |
| III. Tenant isolation everywhere | Pass with tests. Write sign-ins, overrides and partner connections are organization-scoped. A partner application's command needs the device in its grant and the person's permission; a refusal does not reveal a device the caller could not see. The adapter writes only to connections of its own tenant. |
| IV. Contracts first | Pass. Before either side reads them: `contracts/pointmaps/v1` gains command fields; `contracts/adapters/v1` gains the command result; the OpenAPI description gains the partner routes, the `partnerToken` scheme and `command.status.v1` in the integration feed. |
| V. AI proposes, people approve | Pass. The assistant may propose command points in a point map draft and may propose an automation; it never turns writing on, never sends a command, and `operate` cannot be granted to an agent connection (enforced in the enum and by a test). |
| VI. Show uncertainty; never invent state | Pass. A command is observed only by a reading. The server's refusal is shown in its own terms. An override made at the building is shown as such, with no person. An unreleased override stays listed until someone deals with it. |
| VII. Durable, idempotent messaging | Pass. The idempotency key, one-outstanding rule and never-resend rule are reused. The adapter acknowledges a command once and reports one result; a redelivered command with a known id is answered from its record, not written again. |
| VIII. One design system | Pass. Command points are a column and a side panel in the point map editor; overrides are a `CollectionPage` with `DataTable`; states use `Status`/`statusOf`; times use `RelativeTime`. One new kit component, a duration picker, with a story. |
| IX. Done means verified where it runs | Pass. Each pull request names the simulator step that proves it, run in the rebuilt stack. |

One ADR in this pull request: **ADR-056**, writing to a building's server, amending
ADR-052. **ADR-033** (partner applications) is already written and is accepted with
pull request 5, which builds it.

## Design

### Point map (`contracts/pointmaps/v1`, `apps/api/app/Domain/DeviceAdapters`)

A reading in a point map may carry a `command` object:

| Field | Meaning |
| --- | --- |
| `limits` | `[low, high]` for a number; `states` for a state; nothing for a true or false |
| `state_key` | The reading whose value shows what this is set to: the reading itself unless another reading reports it. Always present, so a command is never an empty object |
| `override` | Present when writing it takes equipment out of automatic: `{ "automatic": <value> }` |

- `PointMaps` builds such a reading's parameter with `reports_state` and
  `accepts_command` true and a mapping whose `command_metric` is the reading's own
  metric name. No other parameter changes. Saving a map publishes a revision of the
  device type with exactly that when its parameter does not accept commands yet, and a
  deployment carries the command metric to the devices already collected. The limits
  go on the parameter as display hints, never as its validation, which also judges
  what the building reports; what may be sent is checked against the deployed map.
- Browse results already read each node's access level. The suggest and review steps
  use it: a point the server does not mark writable cannot be a command (FR-001), and
  the limits offered are the server's, which the editor may narrow (FR-002).
- The review refuses a map with command points on a connection that has no write
  sign-in, naming them.

### Connection (`DeviceAdapters`, admin app)

- `adapter_connections` gains `write_enabled` (false) and an encrypted write sign-in
  of the same shapes as the read one (name and password, or certificate).
- Two more switches above it: `IOT_BUILDING_WRITES_ENABLED` for the deployment and
  `building_writes_enabled` on the organization, set by platform staff in the admin
  app. All three must be on for a control to send (FR-008).
- `POST adapter-connections/{c}/test` gains a write check: sign in with the write
  identity and read the access level of one command point. It writes nothing (FR-010).
- New permission `Adapter.write-access` guards the sign-in and the connection switch.

### Adapter (`services/adapters`)

- `nodes/adapter.js` subscribes to `DCMD` for the devices it publishes, beside the
  `NCMD` rebirth it handles today.
- New `lib/opcua/write.cjs`: resolve the point from the deployed map, confirm the node
  (by the same path-of-names resolution `resolve.cjs` uses), coerce the value to the
  node's data type, write with a session signed in as the write identity, return the
  status. One write session per connection, opened on first use and closed when idle.
- The result goes to the runtime as a new adapter event, `command.result.v1`: command
  id, accepted or refused, and the server's status code and name. It is the body of a
  Sparkplug data message for the commanded device, named by the payload's `uuid`, so it
  needs no broker rights or subscription of its own and keeps the session's order. The
  runtime puts the command's id in the `uuid` of the command it sends to a device
  collected through an adapter, and to no other device.
- A token bucket per connection limits writes; a command over the limit is refused as
  `rate_limited`, not delayed.
- A command id seen before is answered from a small in-memory record of recent
  results, so a redelivery cannot write twice.

### Runtime (`services/runtime`)

- `commandCheck` already refuses a parameter without a command metric; with the point
  map change it accepts these.
- On `command.result.v1` refused, the command is marked `failed` with a reason from a
  fixed table (`not_allowed`, `out_of_range`, `wrong_type`, `not_writable`,
  `not_found`, `rate_limited`, `no_connection`, and `refused` for a bad status that is
  none of them, so no refusal is given a reason it does not have). Accepted changes nothing: the command
  stays pending until `observe` sees the state reading (FR-011).
- `command.status.v1` carries the reason; no other change.

### Overrides (`apps/api/app/Domain/Devices`)

- `overrides`: organization, device, parameter, the command that made it, who made it
  (`made_by`, a person; an automation and its approver are added with pull request 4),
  the value and the automatic value, `started_at`, `release_at` (nullable),
  `released_at`, how it ended, `release_command`, `release_failed_at` and why.
- Made when a command to an override point is observed with a value other than its
  automatic value; ended when one is observed with the automatic value. A command
  keeps the duration it asked for (`override_duration`, `override_release_at`) until
  it is observed.
- A scheduled job (`overrides:release`, started every minute and staying for it) sends the release for overrides
  past `release_at` through `DeviceCommandService` as the platform acting for that
  person, once (`origin: override_release` on the command). A failed release marks the
  row and raises an alert of kind `override_unreleased` on the device, sent to the bell
  of the people who hold `Device.command`; nothing retries on its own (FR-020).
- A state reading that shows an override the platform has no row for is listed as
  made at the building (FR-021), read with the list from the runtime's latest values;
  an override whose point reads automatic again is closed as put back at the building.
- New permission `Device.release-override` for releasing somebody else's, also when
  the automatic value is sent as an ordinary command.
- The organization's default duration is a setting (four hours). "Until the next
  morning" is 06:00 in the device's time zone.

### Permissions (`apps/api/app/Domain/Authorization`, `Devices`, `DeviceAdapters`)

Two new permissions, `Adapter.write-access` and `Device.release-override`, added to
the organization administrator role by a migration. `Device.command` is unchanged and
already held only by that role among the built-in ones. The role page lists all three
under a "Control" group (FR-036 to FR-039).

### Automations (`apps/api/app/Domain/Automation`)

No new mechanism. `DagDeployment` already checks `Device.command` and asks for one
grant per command setting. Added: the grant's value is checked against the command
point's limits at activation and at each send; a command to an override point carries
a duration in its grant; an automation shows why it stopped sending when writing is
off or its approver lost the permission.

### Partner applications (`Agents`, `Integrations`, ADR-033)

- The connection level enum gains `operate`, refused for an agent client.
- A guard, `auth:partner`, accepts a Passport bearer whose connection is at `operate`
  for the organization in the path and applies that person's permissions.
- Three routes under the integration prefix: send a command, read a command,
  acknowledge an alert. Each needs the device in the application's grant and the
  person's permission, through the services the portal uses.
- `command.status.v1` joins the integration event feed and webhooks for granted
  devices.
- A device read gains, for a partner token, `commandable_parameters`: the parameters
  this person could command now (FR-029).

### SDK and documentation site (`packages/integration-sdk`, `apps/docs`)

`@iot-os/integration-sdk` 0.8: a bearer mode for a person's token, `sendCommand()`,
`command()`, `acknowledgeAlert()`, and the status event's type. A guide for a partner
application, beside the plant-following one.

### Portal and admin (`apps/portal`, `apps/admin`, `packages/ui`)

- Point map editor: a Command column, and a panel for limits, the state reading and
  the override setting.
- Connection page: the write sign-in, the writing switch and its three-level state.
- Device Control tab: nothing new for a setpoint. For an override point, the duration
  picker and a Release control; an overridden device says so, by whom and until when.
- A new Overrides page for the organization.
- Connect page: partner connections listed beside agent connections.
- Admin: the organization's writing switch.

### The simulated building (`tooling/`)

`setup-twin-demo.mjs` gains `--commands`: the operator sign-in on the connection,
command points for blind groups, zone boxes, air handling units, room cooling units,
lighting zones, cold stores and grow lights, and a partner application. A test runs
the simulator's write contract (who may write, each refusal).

### Delivery

| PR | What it delivers | Stories | Proved by |
| --- | --- | --- | --- |
| 0 | This plan, the tasks, ADR-056 | | |
| 1 | Point map command fields, the three switches, the write sign-in, the two permissions, the editor and connection UI. Nothing writes yet | US1 | A zone box's setpoint shows as a control that says the adapter cannot deliver yet |
| 2 | The adapter delivers; the runtime reports refusals; the rate limit | US2 | A setpoint sent from the portal appears in the simulator and is observed; an out-of-range value is refused |
| 3 | Overrides: the table, durations, release, the page, the alert | US4 | A blind set for ten minutes returns to Auto by itself |
| 4 | Automations command collected devices | US6 | An automation lowers a blind when a zone warms |
| 5 | Partner applications (accepts ADR-033) | US3 | A test partner client sends a command for a person; refusals for grant and permission |
| 6 | SDK 0.8 and the docs site guide | US3 | The SDK's tests against the local stack |
| 7 | The demo setup, the write contract test, feature docs, freeze | US5 | The setup script, then a blind set from the portal and from the SDK |

Twin Studio's side (its ADR-081) follows pull request 6 and is that repository's.

## Project Structure

### Documentation (this feature)

```text
specs/040-commands-to-collected-devices/
├── spec.md
├── plan.md
└── tasks.md
docs/adr/ADR-056-writing-to-a-buildings-server.md
```

Contracts live with the code they bind (`contracts/pointmaps/v1`,
`contracts/adapters/v1`, the OpenAPI description) and change in the pull request that
first uses them, fixtures first.

### Source Code (repository root)

```text
contracts/pointmaps/v1/                      command fields, fixtures, cases
contracts/adapters/v1/                       command.result.v1
apps/api/app/Domain/DeviceAdapters/          PointMaps, connection write access
apps/api/app/Domain/Devices/                 overrides, release, permissions
apps/api/app/Domain/Automation/              limits at activation and send
apps/api/app/Domain/Agents/                  operate level, partner guard
apps/api/app/Domain/Integrations/            partner routes, status event
services/adapters/nodes/adapter.js           device commands
services/adapters/lib/opcua/write.cjs        the write
services/runtime/internal/app/commands.go    failure reasons
packages/integration-sdk/                    0.8
apps/portal/, apps/admin/, packages/ui/      editor, connection, overrides, connect page
tooling/setup-twin-demo.mjs                  --commands
```

## Complexity Tracking

| Exception | Why needed | Simpler alternative rejected because |
| --- | --- | --- |
| Three switches for one capability | A write to a building is the first thing this platform does that can cost a customer money while nobody watches | One switch on the connection: an upgrade or one administrator's click would be all that stands between a read-only deployment and a writing one |
| A second sign-in on a connection | Most servers give an anonymous or read identity no write access, and a read identity that could write would make every reading session a writing one | Reusing the read sign-in: writing would be on wherever the read identity happens to have it |
| An `overrides` table beside commands | "What is out of automatic, and until when" is a question a command log cannot answer without replaying it | Deriving it from commands on each read: slow, and wrong for an override made at the building |
| A third connection level, `operate` | A device command is a person's act, and an application token is not a person (ADR-033) | A `commands:send` ability on the application token: the log would name the application, and identity would come from a payload |
