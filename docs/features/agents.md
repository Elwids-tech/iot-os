# AI agents

People can connect their own AI agent (Claude.ai, Claude Desktop, Claude Code or any
other Model Context Protocol client) to one organization or, on the Go build, to every
organization they can open ([Across organizations](#across-organizations)). The agent investigates
devices with read-only tools. It acts with that person's permissions and never
performs a live action. Design and decisions:
[spec 004](../../specs/004-ai-agent-access/spec.md) and
[ADR-018](../adr/ADR-018-agent-access-oauth.md).

Code: Laravel [`Domain/Agents`](../../apps/api/app/Domain/Agents); portal
[`src/agents`](../../apps/portal/src/agents).

## Switches

Agent access is off twice by default:

- **Deployment**: `IOT_AGENTS_ENABLED=false`. While it is off, every agent route
  answers 404 and the portal shows nothing about agents.
- **Organization**: every organization, including new ones, starts switched off. An
  organization administrator (`Organization.update`) switches it on under
  **Settings → AI apps**. Switching it off stops every connection to the organization
  at its next request. Both changes are recorded in the
  [activity log](activity-log.md) (`agents.access_enabled`, `agents.access_disabled`).

Organization capabilities (`/me`, `/organizations/{organization}/context`) carry
`features.agent_access` (the deployment switch) and `agents {enabled, manage}`.

## Connected AI apps

**Settings → AI apps** (shown when the deployment offers agent access):

- **Agent access**: the organization's switch for administrators, its state for
  everyone else.
- **Connect an agent**: the connector address with steps for Claude.ai and Claude
  Desktop, Claude Code and other MCP clients. Shown while the organization's switch
  is on.
- **Your connections**, and for administrators **Connections to this organization**.

## Sign-in and tokens

Laravel Passport issues agent tokens; Sanctum keeps portal sessions and integration
application tokens.

- **Separate guard.** `User` uses Passport's `HasApiTokens`, because the two packages
  cannot share the trait and people never hold Sanctum tokens. The `mcp` guard
  (driver `passport`) is the only guard that accepts agent tokens. The `partner` guard
  accepts a person's token for a partner application, on the integration API's
  command routes only ([integrations](integrations.md#applications-acting-for-a-person)).
- **No default routes.** `Passport::ignoreRoutes()` keeps Passport's default routes
  off; the agent routes register only what agents need.
- **No roles on the agent guards.** `PermissionSeeder` and the permission backfills skip
  the `mcp` and `partner` guards. Both use the person's web-guard roles.

A connection binds one person's agent (a Passport client) to one organization and an
access level (`read` or `draft`). The third level, `operate`, is never an agent's: it
belongs to a partner application acting for a person (ADR-033), an agent's client cannot
be connected at it, the database refuses an `operate` connection without an application,
and `/mcp` refuses a connection at it. Every tool today needs only `read`
([`PlatformServer::TOOLS`](../../apps/api/app/Domain/Agents/Mcp/PlatformServer.php)), so
on the PHP build `draft` grants nothing more: no tool there writes. On the Go build it
also saves dashboards ([Dashboards](#dashboards)). A connection ends when any of these
happens:

- the person or an administrator disconnects it;
- the person is removed from the organization;
- the person resets their password, which also revokes all of their Passport access
  and refresh tokens;
- it goes unused for 90 days.

## Connecting an agent

The connector address is `{APP_URL}/mcp`. The flow, as Claude runs it:

1. The agent calls `/mcp` without a token and gets `401` with
   `WWW-Authenticate: Bearer resource_metadata=…`.
2. It reads `/.well-known/oauth-protected-resource/mcp` and
   `/.well-known/oauth-authorization-server`, which `laravel/mcp` serves.
3. It registers itself at `POST /oauth/register`, limited to 10 a minute per
   address. Every connection gets its own Passport client.
4. It opens `GET /oauth/authorize` with PKCE (S256) in the person's browser.
   - **Signed out:** the API redirects to `{FRONTEND_URL}/connect?return=…`. The
     portal shows its normal sign-in and then returns to the authorize URL; it only
     follows `return` to the API's own `/oauth/authorize`.
   - **Signed in:** Passport stores the request in the session and redirects to
     `{FRONTEND_URL}/connect`.
5. The `/connect` page shows the agent's self-declared name, where it returns to
   (for example `claude.ai`), the organizations whose agent access is on, and
   **Read** or **Read and drafts**.
   - Approving creates the connection and Passport issues the code.
   - Approving again for the same agent replaces the earlier connection.
   - Consent is asked every time, even while the agent holds a valid token.
6. The agent exchanges the code at `POST /oauth/token` for a 1-hour access token and
   a 90-day refresh token, rotated on every use.

A `resource` parameter, when sent, must be the MCP endpoint; anything else answers
`invalid_target`. `/connect` is served with `frame-ancestors 'none'`. Contract:
[spec 004 contracts/oauth.md](../../specs/004-ai-agent-access/contracts/oauth.md).

Hosted agents such as Claude.ai and Claude Desktop reach the deployment from the
internet (Claude's egress is `160.79.104.0/21`). Claude Code and other local clients
need only to reach the API from the person's machine.

## Calls to /mcp

Each call passes three checks:

1. `RequireAgentAccess`: the deployment switch.
2. `auth:mcp`: Passport validates the token, its expiry and its revocation.
3. `AuthenticateAgent`, which checks, in order:
   - **The connection** for the token's person and client is active and has been used
     within 90 days. Otherwise its tokens are revoked and the call answers 401, so the
     agent asks the person to connect again.
   - **The organization's switch** is on. Otherwise the call gets a JSON-RPC error
     naming who can switch it on.
   - **The person is still a member.**
   - **The rate limit**: 120 calls a minute and 2,000 an hour per connection.

The call then runs in the connection's organization, with the person's web-guard
permissions. `User` pins `$guard_name = 'web'`, because the `mcp` guard carries no
roles.

Tools (`App\Domain\Agents\Mcp\Tools`, catalogue in
[`contracts/agents/tools.json`](../../contracts/agents/tools.json)) extend `AgentTool`.
It:

- hides tools the access level does not allow;
- translates failures into tool errors (`not_found`, `permission`, `invalid_input`,
  `access_level`, `conflict`, `rate_limited`, `unavailable`, `failed`);
- bounds results at 60,000 characters;
- records each call in `agent_activity` (the tool, the records it addressed, the
  outcome and the duration; never arguments or results).

Every result carries an `untrusted` notice and `portal_url` links. Add a tool to
`PlatformServer::TOOLS`, run `php artisan agents:tools --export`, and commit the
catalogue; CI runs `agents:tools --check` and refuses destructive tools.

| Tool | Permission | What it returns |
| --- | --- | --- |
| `get_overview` | `Device.view` | Device counts by state, active alerts, automation states, sources waiting to be onboarded, commands with an uncertain outcome |
| `find_devices` | `Device.view` | Devices by name or code, site, tag, profile, lifecycle or presence, a page at a time |
| `get_device_health` | `Device.view` | Lifecycle, presence, configuration state, the source and the gateway it comes through, and every parameter's latest value with quality and age. An adapter-fed device's source is `kind: adapter` and names the adapter and the manufacturer serial; its gateway is the adapter's publisher and is left out. When the runtime is down, `readings` is null with a reason |
| `get_measurements` | `Device.view` | One parameter's history (bucketed, 10–500 points), counter increase per calendar bucket, or state durations, over a window |
| `get_ingestion_diagnostics` | `Device.view` | Checks (`ok`, `problem`, `unknown`) on lifecycle, configuration, source, last reading, review required, unmapped metrics, reading quality, and adapter status, connectivity and decoder tests |
| `list_alerts` | `Device.view` | Active or cleared alert episodes, by device, site or workflow |
| `list_sites` | `Device.view` | Sites with time zones and device counts |

The read tools share their queries with the portal: `DeviceDirectory`,
`OverviewQuery`, `DeviceReadings`, `AlertQuery` and `IngestionDiagnostics`. They have
no side effects: they never validate, test, capture or record a view.

## Across organizations

On the Go build of the API, `/connect` also offers **All my organizations** (for a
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

The PHP build refuses a connection across organizations at `/mcp` and asks the person
to connect one organization.

## Dashboards

On the Go build, a **Read and drafts** connection also builds dashboards for the person
([ADR-064](../adr/ADR-064-agents-save-dashboards.md)):

| Tool | Permission | What it does |
| --- | --- | --- |
| `list_dashboards` | `Dashboard.view` | The dashboards the person may open (read connections too) |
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

Passport signs access tokens with an RSA key pair.

- **Release:** the pair is created by `tooling/release/manage.py init`. For an
  environment created before agent access existed, run `manage.py passport-keys`,
  which adds a pair and never replaces one. Validation refuses
  `IOT_AGENTS_ENABLED=true` without keys, and restore needs the backed-up keys.
- **Development:** `tooling/devices-setup.mjs` keeps a pair in
  `.local/devices/devices.env`.
- **Rotating** the keys disconnects every agent; people connect again.

## Configuration

| Setting | Default | Purpose |
| --- | --- | --- |
| `IOT_AGENTS_ENABLED` | `false` | Offer agent access on this deployment |
| `IOT_AGENTS_REDIRECT_DOMAINS` | `*` | Return addresses agents may register, as comma-separated URL prefixes (`https://claude.ai,http://localhost`), or `*` for any |
| `PASSPORT_PRIVATE_KEY`, `PASSPORT_PUBLIC_KEY` | none | Token signing keys (see above) |
| `IOT_AGENTS_ACTIVITY_DAYS` | `90` | How long tool-call records are kept |

`agents:prune` runs daily at 03:30. It deletes agent clients nobody connected within
24 hours and activity older than the retention, and expires stale proposals.
`passport:purge` runs at 03:35.
