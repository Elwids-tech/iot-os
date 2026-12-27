# Architecture Decision Records

An ADR records one decision: the context, what was decided, and the consequences.

**Process.** ADRs are immutable once accepted. A decision changes only through a
new ADR that supersedes or amends it; the old ADR's status line is then updated to
point at the new one, and nothing else in it is edited. This keeps the reason for
each decision visible. Propose an ADR in a pull request alongside, or before, the
change it governs. Feature specs (Spec Kit, `specs/`) reference ADRs; they do not
replace them.

ADR-001 to ADR-008 were accepted before implementation started (August 2026).
ADR-009 to ADR-014 record decisions made during pilot and demo delivery
(September–October 2026) and were written down retroactively on 2026-10-11, with
the code as evidence.

| ADR | Decision | Status |
| --- | --- | --- |
| [ADR-001](ADR-001-react-experience-layer.md) | React for customer and administration experiences | Accepted |
| [ADR-002](ADR-002-laravel-control-plane.md) | Laravel for public APIs, domain control and AI | Accepted (ADR-057 proposed); amended by ADR-065 |
| [ADR-003](ADR-003-go-data-plane.md) | Go for deterministic high-throughput execution | Accepted |
| [ADR-004](ADR-004-node-red-adapter-runtime.md) | Node-RED as the initial isolated adapter runtime | Superseded by ADR-010 |
| [ADR-005](ADR-005-sparkplug-b-boundary.md) | Sparkplug B as the external MQTT interoperability contract | Accepted; amended by ADR-009 and ADR-019 |
| [ADR-006](ADR-006-deployment-profiles.md) | Single-node Compose first, Kubernetes later | Accepted |
| [ADR-007](ADR-007-monorepo-and-shadcn-ui.md) | Cross-language monorepo with a shared shadcn UI foundation | Accepted |
| [ADR-008](ADR-008-laravel-sanctum-authentication.md) | Sanctum session cookies for the React apps, tokens for machine clients | Accepted; amended by ADR-018 |
| [ADR-009](ADR-009-mosquitto-default-broker.md) | Mosquitto is the default MQTT broker | Superseded by ADR-019 |
| [ADR-010](ADR-010-per-tenant-adapter-runtimes.md) | One Mosquitto ingress and Node-RED runtime per tenant, decoders in QuickJS | Accepted; amended by ADR-022 (ADR-024, ADR-055 proposed) |
| [ADR-011](ADR-011-dag-automation-in-go.md) | Automation runs as a typed DAG (v2) in the Go runtime; workflow v1 is legacy | Accepted |
| [ADR-012](ADR-012-design-system-and-charts.md) | One design-system kit on shadcn/Radix with templates and guardrails; ECharts for charts | Accepted |
| [ADR-013](ADR-013-integer-user-ids.md) | Users are identified by integer id in API contracts | Accepted |
| [ADR-014](ADR-014-control-plane-data-plane-http-integration.md) | Laravel and Go integrate over internal HTTP with outboxes; JetStream stays inside Go | Accepted; amended by ADR-031 |
| [ADR-015](ADR-015-internal-contract-validation.md) | Internal messages are read tolerantly and the canonical envelope strictly; live contract checks only log and count | Accepted; amended by ADR-065 |
| [ADR-016](ADR-016-public-api-contract.md) | The public API contract is generated from Laravel, supplemented by hand and enforced in CI | Accepted (ADR-057 proposed); amended by ADR-065 |
| [ADR-018](ADR-018-agent-access-oauth.md) | AI agents sign in through Passport and act through connections; amends ADR-008 | Accepted; amended by ADR-079 |
| [ADR-019](ADR-019-mosquitto-only-broker.md) | Mosquitto is the only MQTT broker, in releases and development; supersedes ADR-009 | Accepted |
| [ADR-020](ADR-020-public-website.md) | Public website and developer docs: a static Astro site on Cloudflare, outside the product's deployment profiles | Accepted; amended by ADR-021 |
| [ADR-021](ADR-021-developer-docs-only.md) | The marketing website moves to its own repository; the platform's front door and developer docs stay here, published to GitHub Pages on the platform domain; amends ADR-020 | Accepted |
| [ADR-022](ADR-022-webhook-receiver.md) | A platform webhook receiver checks secrets and limits, then hands deliveries to each tenant's ingress broker; amends ADR-010 | Accepted |
| [ADR-023](ADR-023-protocol-connectors.md) | Every protocol is a connector feeding one telemetry envelope; Sparkplug B is the edge-gateway uplink; typed protocols use point maps | Accepted (direction) |
| [ADR-024](ADR-024-capture-before-deploy.md) | Adapter sources capture raw input under a lease before any revision is deployed; setup credentials publish to any topic but other sources' filters until the first deploy; amends ADR-010 | Proposed |
| [ADR-025](ADR-025-review-follows-current-birth.md) | A device's review follows its source's current birth: a later compatible birth clears it, and automations report `device_review_required` | Proposed |
| [ADR-026](ADR-026-billing-accounts.md) | Every organization belongs to one billing account; organizations stay independent tenants, and billing account owners create organizations under it within a limit | Accepted; amended by ADR-035, ADR-039, ADR-049 and ADR-050 |
| [ADR-027](ADR-027-adapter-fed-activation-and-applied-generation.md) | An adapter-fed source activates against its stored birth when it has no live one; bindings use the applied generation, so a refused activation keeps them | Proposed |
| [ADR-028](ADR-028-activity-log.md) | The activity log on `spatie/laravel-activitylog` is the one audit trail; explicit actions by people and the system, read by platform administrators as a timeline | Proposed |
| [ADR-029](ADR-029-embedded-sdk-and-gateway-kits.md) | The platform ships an MIT-licensed C SDK for Sparkplug gateways and devices, and gateway kits with credentials can be downloaded from the portal | Accepted; amended by ADR-030 |
| [ADR-030](ADR-030-firmware-starters.md) | Firmware is downloaded as a credential-free starter (profiles, target, AI brief) plus separate connection settings; starters only for signed-in members; the assistant offers starters, never credentials; built and AI-assisted targets | Accepted |
| [ADR-031](ADR-031-batched-runtime-events.md) | Runtime events reach Laravel in ordered batches of up to 100, applied in one transaction with a savepoint per event; amends ADR-014 | Accepted |
| [ADR-032](ADR-032-applications-follow-a-plant.md) | Applications can follow a plant: a server-sent telemetry stream served by Laravel over an internal runtime fan-out, bulk latest, parameters and sites for applications, and grants by site or entity branch; amends ADR-014 | Accepted |
| [ADR-033](ADR-033-partner-applications-act-for-a-person.md) | Partner applications act for a person: a Passport connection at access level `operate` permits commands and acknowledgements under the person's own permissions, logged as the person; amends ADR-018 | Accepted (spec 040); amended by ADR-079 |
| [ADR-034](ADR-034-organization-variables.md) | Organization variables are automation inputs: versioned named values written by people or applications, read by a `source.variable.v1` DAG node at evaluation | Proposed |
| [ADR-035](ADR-035-plans-and-allowances.md) | Plans carry allowances (alerts, SMS, devices, data points, retention, organizations) as rows keyed by kind; accounts get one plan at a time plus overrides; usage is counted per account with organization shares; the organization limit becomes an allowance; amends ADR-026 | Accepted |
| [ADR-036](ADR-036-runtime-counts-data-points.md) | The runtime counts stored readings in the storage transaction and reports cumulative hourly counts with a watermark; Laravel applies only increases | Accepted |
| [ADR-037](ADR-037-invoices-and-card-payments.md) | The platform issues its own monthly invoices (unbroken numbering, admin-set tax, credit notes) and takes card payments through Stripe and Laravel Cashier; non-payment never restricts an account | Accepted |
| [ADR-038](ADR-038-octane-on-frankenphp.md) | The API runs on Laravel Octane under FrankenPHP instead of php-fpm and nginx, after a state-safety audit and an alternating-organization CI test; canary on the pilot with the fpm image kept as fallback | Superseded by ADR-065 |
| [ADR-039](ADR-039-hosted-devices-and-moves.md) | Devices move between organizations of one billing account as an archived predecessor and a linked successor; a device can be hosted by another organization's pipe (adapter or gateway), which stays with its owner; history follows only by the mover's choice; amends ADR-026 | Accepted (built in spec 031); amended by ADR-040 and ADR-041 |
| [ADR-040](ADR-040-moved-back-devices-read-their-own-readings.md) | A device moved back reads the readings its earlier predecessors recorded in its own organization, as its own, whatever each move shared; readings from other organizations stay per link; amends ADR-039 | Accepted (built in spec 031); amended by ADR-041 |
| [ADR-041](ADR-041-shared-history-follows-every-move.md) | Sharing a move's history shares the whole history the device had, earlier moves included; each part is read where it was recorded; stopping a move ends what crossed it for every device after it; amends ADR-039 and ADR-040 | Accepted (built in spec 031) |
| [ADR-042](ADR-042-store-telemetry-once.md) | A reading is stored once, in observations or diagnostics; the committed outbox keeps a full event only for its eight-day queue and ledger window; a slim event row keeps identity, order and generation for the retention; location readers rebuild events from the stored readings | Accepted (built) |
| [ADR-043](ADR-043-runtime-applies-control-messages-from-the-claim.md) | The runtime applies a claimed control row and then acknowledges it, in one request per claim; `IOT_DEVICE_CONTROL` and its consumer go; the events stream stays as ADR-031 left it; amends ADR-014 | Accepted (built) |
| [ADR-044](ADR-044-geofence-rules-join-dag-automation-in-stages.md) | Geofence rules join DAG automation in stages: the DAG engine first gets the rule's location semantics (same-event fixes, accuracy, evidence policy, an alert that holds through unknown), then the duplicated deployment plumbing is shared, and rules are converted last, with carried state and open alerts, behind a separate go-ahead; amends ADR-011 | Proposed |
| [ADR-045](ADR-045-adapter-runtime-without-node-red.md) | Each tenant keeps its own ingress broker and runtime container; the runtime runs the platform's four adapter nodes on a small platform-owned host instead of Node-RED; no shared multi-tenant decoder host; decoders and Sparkplug output unchanged; amends ADR-010 | Proposed |
| [ADR-046](ADR-046-runtime-takeover-then-shards.md) | The runtime stays one active instance: first it becomes safe to take over (lock wait, lock-loss stop, one rebirth per restart, scoped sweeps, a measured ceiling), a standing standby waits for a release shape where the broker and NATS outlive the application host, and ingestion shards by broker connection only when a measured ceiling requires it | Accepted (stage 1 built) |
| [ADR-047](ADR-047-progressive-web-app-before-native-apps.md) | The portal is an installable progressive web app with Web Push; native apps wait for Bluetooth provisioning, Critical Alerts, a store or managed install, or iOS push without installing; the service worker caches the app shell only; push follows the bell; Keep me signed in is a per-device record, not Laravel's remember token | Proposed (spec 033); amended by ADR-049 and ADR-050 |
| [ADR-048](ADR-048-two-step-sign-in-and-passkeys.md) | Two-step sign-in (authenticator codes, eight encrypted recovery codes) and passkeys are built into the API with Fortify's two-factor actions and `laravel/passkeys` behind our own routes, with no hosted identity service; the second step comes before any session; required for platform staff and optionally per organization; agent, partner and application tokens unchanged | Proposed (spec 034); amended by ADR-050 |
| [ADR-049](ADR-049-self-sign-up.md) | People sign up for their own organization when platform staff open sign-up: nothing exists until the email is confirmed, then the person owns a new billing account and is Organization Admin of its first organization; super administrators are told by push (a separate push body opened in the admin app) and optionally email; amends ADR-026 and ADR-047 | Proposed (spec 035) |
| [ADR-050](ADR-050-brands-and-portal-addresses.md) | A billing account may carry a brand (product name, logo, icon, support link) and up to two portal addresses: a name under the deployment's domain and one custom domain proven by DNS; the brand follows the host before sign-in and the organization's logo after; on a custom domain the API is served on the portal's host, certificates are issued on demand only for known names, sign-in is limited to the account's people, and passkeys, the installed app and push follow the domain; amends ADR-026, ADR-047 and ADR-048 | Proposed (spec 036) |
| [ADR-051](ADR-051-sustained-condition-holds-through-unknown.md) | `sustained.v1` restarts its clock only on a known false or the branch side not taken; unknown evidence holds the clock and never completes it; a branch with no input passes the reason on | Proposed |
| [ADR-052](ADR-052-server-connections-and-point-maps.md) | Typed protocols use shared server connections and point-map revisions with no decoder; OPC UA first; quality and a reporting rhythm cross to the runtime as metric properties | Proposed |
| [ADR-054](ADR-054-organization-hierarchy.md) | Each organization has one tree of typed entities with rules and presets; sites become its top-level Site entities behind a deprecated compatibility view; devices carry a derived place and site; grant scopes follow any entity's branch; moves re-make the place in the target; the hierarchy holds nothing about protocols and other features change it only through its own operations | Accepted (spec 009 PR 2 built sites as entities) |
| [ADR-055](ADR-055-one-adapter-draft-until-deployed.md) | An adapter has one draft, edited in place until a deployment uses it; deployed revisions are frozen; `draft_revision` stays the save counter; amends ADR-010 | Proposed |
| [ADR-056](ADR-056-writing-to-a-buildings-server.md) | A collected device is commanded through the existing command path: point maps declare command points with limits and a state point, a connection writes with its own sign-in, writing is off per deployment, organization and connection, the adapter delivers and reports the server's answer, overrides are listed and released; amends ADR-052 | Accepted (spec 040) |
| [ADR-057](ADR-057-laravel-go-api-build.md) | The API may be built from a Laravel Go application, chosen over Laravel Rust: a stack runs the PHP API or the Go API, never both; PHP stays the default and the only one released; one contract, one schema owner, one database and key, separate sessions and queues; pinned and reviewed dependencies; accepting the ADR is the switch | Accepted; completed by ADR-065 |
| [ADR-058](ADR-058-retire-profile-alarm-templates.md) | Profile alarm templates are retired: nothing evaluated them; tables dropped, published versions keep their copy, new definitions carry an empty list; per-type alerts, if wanted, come from automations | Accepted |
| [ADR-059](ADR-059-go-build-trial-on-a-deployment.md) | The seven-day soak of the Go build may run on a deployment: an owner-approved, dated `## Trial` in the switch record plus `API_GO_TRIAL=true` there; the same commit ships on PHP first as the way back; amends ADR-057 | Superseded by ADR-065 |
| [ADR-060](ADR-060-new-work-in-the-go-build.md) | New features and operations are built only in the Go build; PHP takes fixes only and still owns the schema through migrations; Go-only operations enter the contract whole under a supplement's `go_operations` (marked `x-build: go`, left out of the PHP gates) and Go-only agent tools in `contracts/agents/go-tools.json`; amends ADR-057 | Superseded by ADR-065 |
| [ADR-061](ADR-061-correct-a-published-unit.md) | A published parameter's unit can be corrected as a relabel (a new revision plus devices moved by ordinary activation, and an audited correction record that every read applies; stored numbers and rows never change); dashboard panels may show a display unit of the same quantity; amends the fixed-unit rule in device profiles | Proposed |
| [ADR-062](ADR-062-carry-command-grants-across-a-profile-migration.md) | When a profile migration (spec 042, or a unit correction of spec 043) rebinds an automation, its new deployment carries its last deployment's command grants if each granted parameter and value still fits; otherwise it stops and is listed; audited; device moves between organizations still carry none; amends ADR-011 | Proposed |
| [ADR-063](ADR-063-agent-connections-across-organizations.md) | An agent connection has a reach: one organization, every organization its person belongs to, or every organization for a super administrator; each tool call names its organization and is decided then; the organization switch binds everyone; an administrator's disconnect stops it in their organization only; Go build only; amends ADR-018 | Proposed |
| [ADR-064](ADR-064-agents-save-dashboards.md) | Agents save dashboards directly in the person's name (`save_dashboard`, `copy_dashboard`), checked as a portal save; a new one is restricted to the person until they share it; every save is an agent revision they can restore; agents still cannot delete, share or publish; reviews stay for other drafts; Go build only; amends constitution principle V and spec 004 US5 | Proposed; amended by ADR-070 |
| [ADR-065](ADR-065-php-retired.md) | The API is the Laravel Go application and the PHP one is removed: Go owns the schema (`platform:migrate`), the contract and agent tools are written by hand and checked, PHP's recorded answers stay as test data, a release has one API image (manifest format 2), and the way back is an older release; the seven-day comparison was not made; amends ADR-002, 015, 016 and 057, supersedes ADR-038, 059 and 060 | Accepted |
| [ADR-066](ADR-066-forge-look-and-shell.md) | The Forge look is a fourth skin with its own palettes (Graphite, Slate, Black, Mist, White), compact density, one `--brand` accent and a top bar that carries search, active alerts, a clock, the bell, the Assistant, Help and the account menu; amends ADR-012; its default is amended by ADR-073 | Accepted |
| [ADR-067](ADR-067-one-assistant-many-subjects.md) | The portal has one assistant; a conversation holds subjects, each with its own kind, target, state and permissions, and a reply works on one of them with that kind's prompt and tools; the fixed-target rule moves from the conversation to the subject | Proposed |
| [ADR-068](ADR-068-readings-to-the-ai-provider.md) | Stored readings, states and alerts go to the AI provider only after an organization's administrator turns it on (off by default, audited); figures are calculated by the platform; ADR-064's dashboard exception covers the portal's assistant, which asks before changing a dashboard others can open; amends ADR-064 and the wording of principle V | Proposed; amended by ADR-069 |
| [ADR-069](ADR-069-assistant-drafts-dashboards.md) | The portal's assistant drafts every dashboard and change, with everything a panel can be set to; the person sees it as it will look and saves or discards it; agents from outside still save directly; amends ADR-064 and ADR-068 | Proposed; amended by ADR-070 |
| [ADR-070](ADR-070-agents-save-report-drafts.md) | Reports: a person's own agent saves drafts directly, private until shared; the portal's assistant drafts and the person saves; only a person issues, sends, shares, schedules or deletes; no AI supplies a figure, and numbers in its text are checked; amends ADR-064, ADR-069 and constitution principle V | Proposed |
| [ADR-071](ADR-071-issued-reports-outlive-readings.md) | An issued report edition is a fixed document of calculated figures with a stored PDF, kept until a person deletes it, beyond the retention of readings and within a stated number; amends constitution principle VII | Proposed |
| [ADR-072](ADR-072-report-charts-drawn-in-the-api.md) | The API draws a report's PDF and its three chart kinds itself; the portal's page and the PDF read one document with axes, gaps and texts, held together by shared fixtures; a headless browser only if other scripts or many more charts are needed | Proposed |
| [ADR-073](ADR-073-forge-is-the-default-look.md) | Forge is the default look of the portal and the admin app for everyone who has not chosen a skin; the older skins are still offered; amends ADR-066 | Accepted |
| [ADR-074](ADR-074-parameter-thresholds.md) | Thresholds on a profile's parameter, or one device, alert on their own: evaluated by the runtime, one alert that changes level, in the same inbox; automations unchanged; amends ADR-058 | Proposed |
| [ADR-076](ADR-076-profiles-mark-totals-and-groups.md) | A device profile marks a parameter as the figure of the whole device or as one of a named group (a phase, a zone, a pump); ready-made dashboard cards are data that find their readings by those marks and the unit, never by names, and are a setting of Stat, not a new panel type | Proposed |
| [ADR-077](ADR-077-states-on-a-board.md) | What counts as running is a setting whose usual answer is on, or the states a profile calls good; a silent reading is unknown, never running or stopped; a share is of the time with data; the server calculates a board in one request | Proposed |
| [ADR-078](ADR-078-agents-do-what-the-assistant-does.md) | A person's own agent can do over MCP what the portal's assistant can: one list of tools, with a short list of explained exceptions and a test; what it proposes waits in a conversation of the portal, and only the person applies it; no new access level | Proposed |
| [ADR-079](ADR-079-sign-in-with-iot-os.md) | The API is also an OpenID Connect provider: sign-in applications learn who a person is and get no other access; an organization's admit its members, the platform's admit any account; one issuer on the platform's address; approval remembered; off by default; amends ADR-018 and ADR-033 | Proposed |

## Template

```markdown
# ADR-NNN: Title in Title Case

**Status:** Proposed | Accepted | Superseded by ADR-XXX | Amended by ADR-XXX
**Date:** YYYY-MM-DD
**Supersedes / Amends / Relates to:** ADR-XXX (optional)

## Context
What forces the decision; cite code, contracts or incidents.

## Decision
What we do, stated plainly.

## Consequences
What gets easier, what gets harder, known risks and follow-up work.
```
