# AI agents

People can connect their own AI agent (Claude.ai, Claude Desktop, Claude Code or any
other Model Context Protocol client) to one organization or to every
organization they can open ([Across organizations](#across-organizations)). The agent investigates
devices with read-only tools, can save dashboards ([Dashboards](#dashboards)) and can
prepare what the portal's assistant can ([The assistant's tools](#the-assistants-tools)). It acts
with that person's permissions and never performs a live action. Design and decisions:
[spec 004](../../specs/004-ai-agent-access/spec.md) and
[ADR-018](../adr/ADR-018-agent-access-oauth.md).

Code: API [`domain/agents`](../../apps/api-go/domain/agents); portal
[`src/agents`](../../apps/portal/src/agents).

The same OAuth endpoints serve [partner connections](integrations.md) and
[sign-in apps](sign-in-apps.md). Each is its own kind of client: an application people
only sign in to never appears here, is refused by `/mcp`, and cannot be approved on the
**Connect** page.

## Switches

Agent access is off twice by default:

- **Platform**: a super administrator turns **AI agents** on in the admin app, under
  [Platform features](platform-settings.md). It starts as `IOT_AGENTS_ENABLED` says
  (`false`). While it is off, every agent route answers 404 and the portal shows nothing
  about agents.
- **Organization**: every organization, including new ones, starts switched off. An
  organization administrator (`Organization.update`) switches it on under
  **Settings → AI apps**. Switching it off stops every connection to the organization
  at its next request. Both changes are recorded in the
  [activity log](activity-log.md) (`agents.access_enabled`, `agents.access_disabled`).

Organization capabilities (`/me`, `/organizations/{organization}/context`) carry
`features.agent_access` (the platform's switch) and `agents {enabled, manage}`.

## Connected AI apps

**Settings → AI apps** (shown when the deployment offers agent access; also with the portal's
assistant on, for [its own switch](assistant.md#safety-rules)):

- **Agent access**: the organization's switch for administrators, its state for
  everyone else, and the same sentence about each member's AI provider.
- **Connect an agent**: the connector address with steps for Claude.ai and Claude
  Desktop, Claude Code and other MCP clients. Shown while the organization's switch
  is on.
- **Your connections**, and for administrators **Connections to this organization**.

## Sign-in and tokens

The API is its own OAuth server for agents: signed access tokens and rotating refresh
tokens ([`authorize.go`](../../apps/api-go/domain/agents/authorize.go),
[`token.go`](../../apps/api-go/domain/agents/token.go),
[`support/passport`](../../apps/api-go/support/passport/passport.go)). Portal sessions and
integration application tokens are separate.

- **Where a token works.** An agent's token is accepted at `/mcp` only. A person's token
  for a partner application is accepted on the integration API's command routes only
  ([integrations](integrations.md#applications-acting-for-a-person)).
- **No roles of its own.** Either token acts with the person's roles.

A connection binds one person's agent (an OAuth client) to one organization and an
access level (`read` or `draft`). The third level, `operate`, is never an agent's: it
belongs to a partner application acting for a person (ADR-033), an agent's client cannot
be connected at it, the database refuses an `operate` connection without an application,
and `/mcp` refuses a connection at it. `read` covers every tool that only looks; `draft`
also saves dashboards ([Dashboards](#dashboards)) and reports ([Reports](#reports)), and proposes changes
([The assistant's tools](#the-assistants-tools)). A connection ends when any of these
happens:

- the person or an administrator disconnects it;
- the person is removed from the organization;
- the person resets their password, which also revokes all of their access
  and refresh tokens;
- it goes unused for 90 days.

## Connecting an agent

The connector address is `{APP_URL}/mcp`. The flow, as Claude runs it:

1. The agent calls `/mcp` without a token and gets `401` with
   `WWW-Authenticate: Bearer resource_metadata=…`.
2. It reads `/.well-known/oauth-protected-resource/mcp` and
   `/.well-known/oauth-authorization-server`.
3. It registers itself at `POST /oauth/register`, limited to 10 a minute per
   address. Every connection gets its own client.
4. It opens `GET /oauth/authorize` with PKCE (S256) in the person's browser.
   - **Signed out:** the API redirects to `{FRONTEND_URL}/connect?return=…`. The
     portal shows its normal sign-in and then returns to the authorize URL; it only
     follows `return` to the API's own `/oauth/authorize`.
   - **Signed in:** the API stores the request in the session and redirects to
     `{FRONTEND_URL}/connect`.
5. The `/connect` page shows the agent's self-declared name, where it returns to
   (for example `claude.ai`), the organizations whose agent access is on, and
   **Read** or **Read and drafts**. It says that what the agent reads goes to the
   person's own AI provider, which the platform neither chose nor controls.
   - Approving creates the connection and issues the code.
   - Approving again for the same agent replaces the earlier connection.
   - Consent is asked every time, even while the agent holds a valid token.
6. The agent exchanges the code at `POST /oauth/token` for a 1-hour access token and
   a 90-day refresh token, rotated on every use. A code and a refresh token each work
   once, also when two requests arrive together.

A `resource` parameter, when sent, must be the MCP endpoint; anything else answers
`invalid_target`. `/connect` is served with `frame-ancestors 'none'`. Contract:
[spec 004 contracts/oauth.md](../../specs/004-ai-agent-access/contracts/oauth.md).

Hosted agents such as Claude.ai and Claude Desktop reach the deployment from the
internet (Claude's egress is `160.79.104.0/21`). Claude Code and other local clients
need only to reach the API from the person's machine.

## Calls to /mcp

Each call passes three checks ([`mcp.go`](../../apps/api-go/domain/agents/mcp.go)):

1. The deployment switch.
2. The token: its signature, expiry and revocation.
3. The connection, in order:
   - **The connection** for the token's person and client is active and has been used
     within 90 days. Otherwise its tokens are revoked and the call answers 401, so the
     agent asks the person to connect again.
   - **The organization's switch** is on. Otherwise the call gets a JSON-RPC error
     naming who can switch it on.
   - **The person is still a member.**
   - **The rate limit**: 120 calls a minute and 2,000 an hour per connection.

The call then runs in the connection's organization, with the person's
permissions.

The tools are described in
[`tools.json`](../../contracts/agents/tools.json),
[`go-tools.json`](../../contracts/agents/go-tools.json) and
[`assistant-tools.json`](../../contracts/agents/assistant-tools.json) under
`contracts/agents`. Every
call runs through `runTool` ([`tools.go`](../../apps/api-go/domain/agents/tools.go)), which:

- hides tools the access level does not allow;
- translates failures into tool errors (`not_found`, `permission`, `invalid_input`,
  `access_level`, `conflict`, `rate_limited`, `unavailable`, `failed`);
- bounds results at 60,000 characters;
- records each call in `agent_activity` (the tool, the records it addressed, the
  outcome and the duration; never arguments or results).

Every result carries an `untrusted` notice and `portal_url` links. A tool
the portal's assistant gets reaches agents by itself
([The assistant's tools](#the-assistants-tools)). To add one for agents alone:
describe it in `contracts/agents/go-tools.json`, copy that file to `domain/agents` (a
test compares the two), and add the tool to `toolOrder` in `mcp.go` and `toolRuns` in
`tools.go`.

| Tool | Permission | What it returns |
| --- | --- | --- |
| `get_overview` | `Device.view` | Device counts by state, active alerts, automation states, sources waiting to be onboarded, commands with an uncertain outcome |
| `find_devices` | `Device.view` | Devices by name or code, site, tag, profile, lifecycle or presence, a page at a time. Each with its place in the hierarchy, for who may see that |
| `get_device_health` | `Device.view` | Lifecycle, presence, configuration state, the source and the gateway it comes through, and every parameter's latest value with quality and age. An adapter-fed device's source is `kind: adapter` and names the adapter and the manufacturer serial; its gateway is the adapter's publisher and is left out. `connectivity` has the [offline settings](devices.md#offline-settings) in effect, where each comes from, a longer *Offline after* when the one set is too short, and the mute in effect. When the runtime is down, `readings` is null with a reason |
| `get_measurements` | `Device.view` | One parameter's history (bucketed, 10–500 points), counter increase per calendar bucket, or state durations, over a window |
| `compare_measurements` | `Device.view` | [Finished figures](devices.md#comparing-readings) for 1 to 4 readings over one period, or one reading over 2 to 4 periods, with their differences and what to know before trusting them |
| `total_usage` | `Device.view` | [What up to 30 counters used](devices.md#what-many-counters-used) in one period: the total, and each one's use and share, the largest first |
| `list_places` | `Device.view`, `Entity.view` | [Places](hierarchy.md#figures-by-place) with type, path, how many places are below and how many devices in all, by parent or by name |
| `find_readings` | `Device.view` | What the devices of some places measure: each reading's name, unit and kind, how many devices have it, and its `parameter_uuid` for each profile |
| `group_figures` | `Device.view` | [Finished figures for groups of devices](devices.md#figures-for-groups), by place, profile, tag or device, or for each thing named. Places also need `Entity.view` |
| `get_ingestion_diagnostics` | `Device.view` | Checks (`ok`, `problem`, `unknown`) on lifecycle, configuration, source, last reading, review required, unmapped metrics, reading quality, and adapter status, connectivity and decoder tests |
| `list_alerts` | `Device.view` | Active or cleared alert episodes, by device, site or workflow |
| `list_sites` | `Device.view` | Sites with time zones and device counts |

The read tools share their queries with the portal
([`agenttools.go`](../../apps/api-go/domain/devices/agenttools.go)). They have
no side effects: they never validate, test, capture or record a view.

## Across organizations

`/connect` also offers **All my organizations** (for a
super administrator, **Every organization**), and approving it calls
`POST /v1/agent-authorizations/approve-all` with `read` or `draft`. The connection's
`reach` is then `member` or `platform` instead of `organization`, and it binds no
organization ([spec 044](../../specs/044-agents-across-organizations/spec.md),
[ADR-063](../adr/ADR-063-agent-connections-across-organizations.md)).

- **What it reaches**: each organization the person belongs to (`member`) or every
  organization (`platform`, only while the person is still a super administrator;
  otherwise it narrows to their memberships), whose agent access is on and where no
  administrator stopped it. Organizations joined later are reached too.
- **Calls**: every tool takes `organization_uuid`, and `list_organizations` lists the
  organizations reached, with the person's permissions in each and those switched off.
  Without `organization_uuid` the call runs in the only organization reached, or is
  refused with `organization_required` listing them. An organization not reached
  answers `not_found`. Results name the organization they ran in, and activity is
  recorded there.
- **Permissions** are the person's in each organization; a super administrator has
  every permission. A super administrator is still bound by each organization's
  agent access switch.
- **Oversight**: administrators see a connection across organizations in their own
  organization's list, with its activity there. Their **Disconnect** stops it in their
  organization only (`agent_connection_stops`, audited as `agents.connection_revoked`
  with `stopped_here_only`); the person's own list names where it was stopped, and their
  **Activity** covers every organization.
- **Operate** is offered for one organization only.

## Dashboards

A **Read and drafts** connection also builds dashboards for the person
([ADR-064](../adr/ADR-064-agents-save-dashboards.md)):

| Tool | Permission | What it does |
| --- | --- | --- |
| `list_dashboards` | `Dashboard.view` | The dashboards the person may open, found by name or by a place that shows them (read connections too) |
| `get_dashboard` | `Dashboard.view` | One dashboard's panels, layouts, revision and the devices it shows (read connections too) |
| `save_dashboard` | `Dashboard.create`, or edit on the dashboard | Saves a new dashboard, or a change at the revision the agent read; a dashboard that has moved on is refused with a conflict |
| `copy_dashboard` | `Dashboard.create` | Saves copies of a one-device dashboard onto up to 100 devices, leaving out panels a device cannot show and skipping copies that fail the check |

- Every save is checked as a portal save is; a save that fails changes nothing and the
  answer lists what failed.
- The save is the person's: they own a new dashboard, and it starts with restricted
  access and no shares, so only they (and people who manage dashboards) can open it
  until they share it with **Share**. A change keeps the dashboard's access.
- Each save is a revision marked `agent` in the dashboard's history and activity, so
  the person can restore an earlier one. Agents cannot delete dashboards or change who
  can see them.
- The answer gives the dashboard's `portal_url` to hand to the person.

## Reports

An agent reads the organization's [management reports](reports.md), and a **Read and drafts**
connection prepares them ([spec 046](../../specs/046-management-reports/contracts/agent-tools.md)):

| Tool | Permission | What it does |
| --- | --- | --- |
| `list_reports` | `Report.view` | The reports the person may open, with their editions (read connections too) |
| `get_report` | `Report.view` | One report's definition and one edition's pages with their figures; a chart has at most 60 points for each line, and `page_id` gives one page with all of them (read connections too) |
| `save_report` | `Report.create` for a new report; for a change, what the person may edit in the portal | Saves a new report, or a change to a draft at the revision the agent read |
| `list_alerts` | `Device.view` | With `raised_from` and `raised_to`, the alerts raised in a period, whether they are over or not |

- The agent says what to show and writes the words. A field for a value is refused with
  `values_not_accepted`, and nothing is saved.
- A new report is private to the person. A save is a version marked `agent`, which the person can
  go back from. Their own words are replaced only when the agent sends that text, and the answer
  names each under `replaced`.
- `to_do` lists what keeps the draft from being issued or waits to be confirmed
  ([what is marked](reports.md#written-by-an-ai-agent)).
- With the `period` of another month, week or other length, `save_report` prepares that period: a
  draft with the open actions and none of the earlier words. A period that has an edition is
  refused with `period_exists`.
- A save waits up to 20 seconds for the figures. With `calculating: true` the agent asks again.
- No tool issues, sends, shares, schedules or deletes a report; a test of the catalogue holds that.

## The assistant's tools

What the [portal's assistant](assistant.md) can do, an agent can do too
([ADR-078](../adr/ADR-078-agents-do-what-the-assistant-does.md)):

| Tool | Level | Permission | What it does |
| --- | --- | --- | --- |
| `search_guides` | read | None | Excerpts of the guides the person may read |
| `find_items` | read | The view permission of what is searched | Automations, places, profiles, data sources, gateways and geofences by name |
| `read_thresholds` | read | `Device.view` | The thresholds of a profile's or a device's readings |
| `propose_thresholds` | draft | `Threshold.manage` | Proposes thresholds |
| `work_on_device_profile` | draft | `DeviceProfile.view`, and `create` or `update` to propose | Reads and checks a profile, proposes its sections |
| `work_on_data_source` | draft | `Device.manage`; `Device.connections` for some actions and to apply; adapters on | Tests decoders, reads samples, browses OPC UA servers, proposes a data source or a change to one |
| `work_on_automation` | draft | `Workflow.manage`; automations on | Finds devices and controls, checks an automation and proposes it |

- **Work tools** take an `action`, its `arguments`, and the `uuid` of what is worked on
  (none for something new). `rules` answers how the assistant is told to do the work;
  `brief` answers what is being worked on and what became of the latest proposals.
- **Proposals** save nothing. They wait in a conversation of the portal's assistant named
  "Prepared by" the agent, one for each connection and organization, and the answer's
  `portal_url` opens it. The person applies or dismisses each there; an automation goes to
  its editor. The agent learns the outcome with `brief`. This works while the assistant is
  switched off, and uses no AI budget.
- **Several new things** can wait at once. While a proposal for a new profile or automation
  waits, another is refused with the waiting one's `id` until the call says `replaces`:
  that `id` for a correction, `none` for another new thing. Proposed thresholds take the
  place only of a proposal whose readings they all cover.
- **A call that proposes nothing** leaves nothing in the conversation, only its row in
  `agent_activity`, with its action (`work_on_automation.schema`).

`toolsFor` in [`replies.go`](../../apps/api-go/domain/assistant/replies.go) is the one list.
[`outsidetools.go`](../../apps/api-go/domain/assistant/outsidetools.go) offers each of its
tools to agents, but for those agents have under another name (`sameElsewhere`) and those
with a reason not to (`notOutside`): tools that draw under a reply in the portal, read
files attached there, or decide in the person's place. When you change a tool, update the
contract and read the difference:

```bash
cd apps/api-go && UPDATE_CONTRACTS=1 GOWORK=off go test ./domain/assistant -run Contract
```

## Reviews

Drafts an agent prepares for a person to apply are reviewed at
`/organizations/{organization}/agent-reviews/{group}`: each proposal with its checks and
a read-only preview, applied or discarded one at a time or together. Nothing changes
until it is applied. No tool prepares proposals since dashboards are saved directly
(ADR-064); dashboard reviews prepared before then can still be applied until they
expire, and the page stays for the onboarding drafts spec 004 plans.

## Oversight

**Settings → AI apps** lists the person's own connections, in one organization or across them, and
for administrators every member's connections to the organization. Each row shows:

- the agent and where it returns to;
- the organization or member;
- the access level, when it was connected and last used;
- its state (`active`, `expired`, `revoked` with the reason, or `unavailable` while
  the organization's switch is off).

**Disconnect** stops the agent at its next request. Administrator disconnections are
audited (`agents.connection_revoked`). **Activity** lists every tool call. Switching
agent access off asks for confirmation while connections are active.

### Signing keys

Access tokens are signed with an RSA key pair (`PASSPORT_PRIVATE_KEY`,
`PASSPORT_PUBLIC_KEY`).

- **Release:** the pair is created by `tooling/release/manage.py init`. An environment
  created before agent access existed gets one at its next `manage.py deploy`, or by
  hand with `manage.py passport-keys`; neither ever replaces a pair. Back up the
  environment file afterwards. Validation refuses
  `IOT_AGENTS_ENABLED=true` without keys, and restore needs the backed-up keys.
- **Development:** `tooling/devices-setup.mjs` keeps a pair in
  `.local/devices/devices.env`.
- **Rotating** the keys disconnects every agent; people connect again.

## Configuration

| Setting | Default | Purpose |
| --- | --- | --- |
| `IOT_AGENTS_ENABLED` | `false` | Offer agent access, until a value is saved in the [admin app](platform-settings.md) |
| `IOT_AGENTS_REDIRECT_DOMAINS` | `*` | Return addresses agents may register, as comma-separated URL prefixes (`https://claude.ai,http://localhost`), or `*` for any; until a list is saved in the [admin app](platform-settings.md#name-links-and-map) |
| `PASSPORT_PRIVATE_KEY`, `PASSPORT_PUBLIC_KEY` | none | Token signing keys (see above) |
| `IOT_AGENTS_ACTIVITY_DAYS` | `90` | How long tool-call records are kept |

`agents:prune` runs daily at 03:30. It deletes agent clients nobody connected within
24 hours and activity older than the retention, and expires stale proposals.
`passport:purge` runs at 03:35.
