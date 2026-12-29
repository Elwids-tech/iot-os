# Tasks: Alert Escalation

**Input**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md),
[data-model.md](data-model.md), [the API](contracts/api.md), [messages](contracts/messages.md),
[quickstart.md](quickstart.md)

**Tests**: included. The constitution requires proof of tenant isolation (III) and tests for every
contract operation (IV).

**Format**: `[ID] [P?] [Story?] description with path`. `[P]`: a different file and no dependency on
an unfinished task. Each pull request starts from `main` after the one before it has merged, runs
the pr-gate, rebuilds the affected containers and ticks its tasks. Every API task follows
[the API's rules](../../apps/api-go/AGENTS.md#adding-or-changing-an-operation): the contract first,
then `conformance/ported.json`. A changed help guide or prompt also needs an SQL file in
`apps/api-go/tests/template/changes`.

## Phase 1: Setup (PR 0, documents)

- [x] T001 Write the spec, plan, research, data model, contracts, quickstart, tasks, `docs/adr/ADR-080-alerts-escalate-until-answered.md` and `docs/adr/ADR-081-alert-channels-an-organization-chooses.md`
- [ ] T002 Run `python3 tooling/docs/check_links.py`; the owner reviews and merges the documents pull request

## Phase 2: Foundational (PR 1, anyone told may acknowledge)

**Blocks every story**: an escalation must not wake a person who cannot answer it.

- [ ] T003 [US1] Write `apps/api-go/tests/feature/alert_told_test.go`: a viewer the alert told acknowledges it; not one it did not tell, nor after losing `Device.view` or membership; several at once only when each told them; assigning, commenting, retrying and the workflow form still need `Device.manage`; another organization gets 404; the integration API's rule is unchanged
- [ ] T004 [US1] Describe `may_acknowledge` on `GET alerts` and `GET alerts/{alert}`, and the new rule on both acknowledge operations, in `contracts/openapi/openapi.json` and `packages/api-client/src/alerts.ts`
- [ ] T005 [US1] In `apps/api-go/domain/devices/alerts.go`, let `AcknowledgeAlert` and `AcknowledgeAlerts` accept a person whom a delivery of the alert names and who can still view devices, and answer `may_acknowledge` in the list and the detail with one query for the page
- [ ] T006 [US1] Show **Acknowledge** by `may_acknowledge` in `apps/portal/src/alerts/AlertDetail.tsx`, `Alerts.tsx` (the bulk action covers only alerts that allow it) and `alerts/bell/AlertBell.tsx`
- [ ] T007 [P] Add `contracts/push/v2/` (schema, fixture, cases) with the kind `escalated` and `next`, and make `apps/portal/src/pwa/notification.ts` and `sw.ts` accept versions 1 and 2, with `notification.test.ts`. If spec 048's T055 has made v2, add the kind to it
- [ ] T008 [US1] Extend `apps/portal/e2e/alerts.spec.ts` and `alert-bell.spec.ts` with a viewer who was told and one who was not; say who may acknowledge in `docs/features/alerts.md` and `apps/api-go/resources/help/alerts.md`

**Checkpoint**: a viewer opens an alert email, acknowledges that alert, and can change nothing else.

## Phase 3: User Stories 1 and 3, policies and running them (P1, P2)

**Goal**: somebody else is told when nobody answers, from one policy that many alerts share.

**Independent test**: quickstart scenarios 1 to 10.

### PR 2: policies in the API

- [ ] T009 [US3] Add the migration `apps/api-go/database/platform/<timestamp>_escalation_policies.sql`, listed in `platform.go`: `escalation_policies` and `automation_workflows.escalation_policy_id` ("set null when the policy goes"), as in [data-model.md](data-model.md#policies)
- [ ] T010 [P] [US3] Write `apps/api-go/tests/feature/escalation_policies_test.go`: every operation and status of [the contract](contracts/api.md#policies-manage); each limit; "a stale save answers 409"; another organization's policy, people and sources refused; the activity log; a deleted policy leaves its sources with none; an existing automation has none after the migration
- [ ] T011 [US3] Describe the policy operations and `escalation_policy_uuid` on `workflows/{workflow}/notifications` in `contracts/openapi/openapi.json`, and add `packages/api-client/src/escalation.ts`. Left out of a `PUT`, the field keeps what is there
- [ ] T012 [US3] Write `apps/api-go/domain/escalation/policies.go` and its routes in `apps/api-go/routes/api.go`: "at most 50 policies in an organization", name "up to 120 characters, unique in the organization whatever its case", "1 to 5" steps, `wait_minutes` "1 to 1,440", `user_ids` "at most 10", `repeats` "0 to 3", channels `email` and `push` until later pull requests add more, `Device.manage`, activity entries
- [ ] T013 [US3] Write `apps/api-go/domain/escalation/reach.go`: the warnings of the contract for a saved policy and for `escalation-policies/check`, from the same checks a message makes before it is sent
- [ ] T014 [US3] Read and save the choice in `apps/api-go/domain/devices/notificationsettings.go`, and apply it to "up to 100" sources, "all or nothing", in `apps/api-go/domain/escalation/sources.go`
- [ ] T015 [US3] Drop the policy of an automation that moves in `apps/api-go/domain/devicemoves/apply.go` and name it in `review.go`; remove policies with their organization

### PR 3: running them

- [ ] T016 [US1] Split `apps/api-go/domain/devices/alertdelivery.go` into a shared core (checks, recipients, sending) and the automation part, with the existing tests unchanged. This is spec 048's T050: whichever comes first does it
- [ ] T017 [US1] Add the migration `<timestamp>_alert_escalations.sql`: `alert_escalations`, `alert_escalation_steps`, `alert_messages`, and `alert_escalation_step_id` and `alert_message_id` on `automation_alert_deliveries`, with the unique keys and indexes of [data-model.md](data-model.md#running)
- [ ] T018 [P] [US1] Write `apps/api-go/tests/feature/escalations_test.go`: steps on time with the test clock, repeats, the same person twice, preferences respected, a step that reaches nobody is followed at once, a person taken out of the policy, the policy edited or deleted while it runs, `no_response` after the last wait, those a step told hear that it cleared when the source tells of clears, the alert allowance not used (FR-025), alerts of a source without a policy unchanged
- [ ] T019 [P] [US1] Write `apps/api-go/tests/feature/escalation_stops_test.go`: each `stopped_reason` of the data model; acknowledging while a step is being taken; two runners at once take a step once; after an interruption "one step is taken and the next wait counts from then"; a waiting message is cancelled
- [ ] T020 [US1] Write `apps/api-go/domain/escalation/run.go`: begin with the alert, take what is due (the alert locked first, then the escalation), judge a step when its deliveries settle, end; and `stop.go`, called in the transaction that acknowledges, clears, mutes, stops, replaces, removes the policy or moves the device. `domain/devices` calls them through variables set at start-up
- [ ] T021 [US1] Write `apps/api-go/domain/escalation/messages.go`: gather deliveries into `alert_messages` with "a window of 5 minutes after the first message", and the job `DeliverAlertMessage` that checks each delivery again before it sends; queue jobs with `support/outbox`
- [ ] T022 [US1] Write the step, summary and cleared texts of [messages.md](contracts/messages.md) for the bell, email and push in `apps/api-go/domain/escalation/texts.go`, with names cut to 120 characters; send `alert-push.v2` from `domain/devices/alertpush.go`
- [ ] T023 [US1] Add `escalations:run --wait=55` in `apps/api-go/commands/escalations.go` and `schedule.go` ("every minute", stays, "looks again at least every 5 seconds"), and `--concurrency=4` on the alerts worker in `deploy/compose/compose.app.yml` and `deploy/release/compose.yml`
- [ ] T024 [US2] Answer `escalation`, `no_response`, the filter `no_response=1` and the steps in the alert's activity from `apps/api-go/domain/devices/alerts.go`, with the contract and `packages/api-client/src/alerts.ts`
- [ ] T025 [US1] Send `alert.escalated.v1` and `alert.escalation_ended.v1` to applications that turn **Escalation events** on: a column on integration applications, `apps/api-go/domain/integrations`, the contract, `packages/integration-sdk/src/index.ts` with its tests, and `docs/reference/events.md`. An application that did not ask gets neither (test)
- [ ] T026 [US1] Remove messages "after 90 days" in `apps/api-go/commands/prune.go`, and all of it with the organization in `domain/administration/platformdeletion.go`
- [ ] T027 [US1] On the rebuilt stack run quickstart 1 to 3, 6, 7 and 10 through the API, and record the time from due to taken for 200 steps ("99% within 15 s") in the pull request

**Checkpoint**: escalation works through the API. Not released before PR 5.

### PR 4: policies in the portal

- [ ] T028 [US3] Draw the policies list, the editor with its step grid and the choice on an automation in the Forge design; the owner looks at it before T029
- [ ] T029 [P] [US3] Add the step grid to `packages/ui/src/components/escalation-steps.tsx` with a story in `apps/storybook/src/components`: a row for each step, a column for each channel, usable by keyboard and on a phone
- [ ] T030 [US3] Write `apps/portal/src/escalation/PoliciesPage.tsx` and `PolicyEditor.tsx` under Settings → Notifications (`apps/portal/src/settings/Settings.tsx`): list, create, edit with live warnings, a 409 that keeps what was typed, the sources that use it, delete naming them
- [ ] T031 [US1] Choose a policy beside the recipients in `apps/portal/src/alerts/NotificationSettings.tsx`, for several automations at once in the notifications list, and where the alert node shows who is told in `apps/portal/src/automation/Automation.tsx`
- [ ] T032 [US3] Add `apps/portal/e2e/escalation.spec.ts` with axe, light and dark, computer and phone

### PR 5: where an escalation stands (User Story 2)

- [ ] T033 [US2] Draw the alert's escalation (running, stopped, no response) for the owner to look at
- [ ] T034 [US2] Show it in `apps/portal/src/alerts/AlertDetail.tsx`: the policy, who was told and when, who was not reached and why, who is next and at what time, why it stopped; and each step in `EventLog.tsx`
- [ ] T035 [P] [US2] Mark **No response** through `statusOf` and add its filter in `apps/portal/src/alerts/Alerts.tsx`; show `escalated` entries in `alerts/bell/AlertBell.tsx`
- [ ] T036 [P] [US2] Add the **Escalation events** switch to an application in `apps/portal/src/integrations`
- [ ] T037 [US2] Extend `alerts.spec.ts`, `alert-bell.spec.ts` and `integrations.spec.ts`; run quickstart 1 to 10 in the browser; five people find who is next "in under 10 s" (SC-006)

**Checkpoint**: 🎯 the first release. Escalation on the bell, email and push is complete.

## Phase 4: User Story 7, the assistant (P3, PR 6)

**Goal**: ask who is told, and ask for a policy.

**Independent test**: quickstart scenario 11.

- [ ] T038 [US7] Add `read_alert_contacts` and `propose_escalation_policy` in `apps/api-go/domain/assistant/escalationtools.go`, in the pattern of `thresholdtools.go`, with the section `escalation` whose saving checks permission and revisions again; write the contracts with `UPDATE_CONTRACTS=1 go test ./domain/assistant -run Contract`
- [ ] T039 [US7] Show the proposal with each person, wait, warning and source, to save or discard, in `apps/portal/src/assistant`
- [ ] T040 [P] [US7] Write the help guide `apps/api-go/resources/help/escalation.md` with its contexts in `contexts.json`, and the escalation part of `docs/features/alerts.md`
- [ ] T041 [US7] Add `apps/api-go/tests/feature/assistant_escalation_test.go` (nothing changes before saving, no permission, another organization's people) and a case in `apps/portal/e2e/assistant.spec.ts`; ask both questions of the story with a real model

## Phase 5: User Stories 5 and 6, channels (P2)

**Goal**: each organization uses the channels it prefers.

### PR 7: Slack, Teams, Google Chat

**Independent test**: quickstart scenarios 12, 13 and 19.

- [ ] T042 [US5] Confirm with real accounts the Teams workflow's host and payload and Google Chat's threads, and correct [research.md R8](research.md#r8-which-hosts-the-platform-may-call)
- [ ] T043 [US5] Add the migration `<timestamp>_alert_channels.sql`: `notification_destinations`, `organizations.alert_channels_off`, and `destination_id` on deliveries and messages with "exactly one is set" and unique (alert, destination, type)
- [ ] T044 [US5] Add a sender for secret addresses to `apps/api-go/support/outbound`: a fixed list of hosts, 5 seconds, no redirect, at most 64 KB read, and errors that hold the host and a reason, never the address. Test it against a dead host, searching the log, the diagnostic and `failed_jobs` for the secret
- [ ] T045 [US5] Write `apps/api-go/domain/alertchannels/channels.go`: the table of channels ([R7](research.md#r7-channels-behind-one-shape)), what is offered, turning one on or off with the steps that would reach nobody; `Organization.update`
- [ ] T046 [US5] Write `apps/api-go/domain/alertchannels/destinations.go`: list, add, rename, disable, new secret, delete, test; "at most 50 destinations", name "up to 80 characters", secret encrypted and answered only as `hint`; `Device.manage`; activity entries without secrets
- [ ] T047 [P] [US5] Write `slack.go`, `teams.go` and `googlechat.go` in `domain/alertchannels`: the forms of [messages.md](contracts/messages.md#by-channel), names escaped for each format, which answers are for good, `Retry-After`, the pace of the data model and the **Failing** mark
- [ ] T048 [US5] Accept `destination_uuids` in steps ("at most 5") and on a source ("at most 10"), told when it is raised and cleared, with the burst rule of [R6](research.md#r6-bursts), and drop them when a device moves
- [ ] T049 [US5] Draw, then write, the channels page `apps/portal/src/alert-channels/ChannelsPage.tsx` under Settings → Notifications; add destinations to the step grid and to an automation's recipients
- [ ] T050 [US5] Add `apps/api-go/tests/feature/alert_channels_test.go` and `notification_destinations_test.go` (providers played by a local server, two organizations), `apps/portal/e2e/alert-channels.spec.ts`, the help guide `alert-channels.md`, and close the Slack and Teams part of spec 011

### PR 8: Telegram

**Independent test**: quickstart scenarios 14 and 15.

- [ ] T051 [US6] Add the migration for `channel_accounts`, `person_channels` and `channel_links`; read the platform's bot from `IOT_TELEGRAM_BOT_TOKEN` in `apps/api-go/support/settings/settings.go`, both Compose files and `deploy/release/environment.example`. Without it, only an organization's own bot is offered
- [ ] T052 [US6] Write `apps/api-go/domain/alertchannels/telegram.go`: check a bot (refuse one with a webhook), send, "ends the connection" when the person blocked the bot, follow a group that became a supergroup, the pace of a bot and of a group
- [ ] T053 [US6] Write `connections.go`: a link that "works once and for 10 minutes", "5 an hour for each person"; read `getUpdates` under a lock for each bot, only while somebody is connecting, from the open page and from `escalations:run`; a test message once connected
- [ ] T054 [US6] Tell first recipients who connected Telegram, as push does, by their levels; add `telegram` and `telegram_group` to policies; the `/me/alert-connections` operations
- [ ] T055 [US6] Add **Connect Telegram** to `apps/portal/src/alerts/MyNotifications.tsx`, and the bot, groups and how many are connected to the channels page, with **Ask them to connect** ("at most once a week each")
- [ ] T056 [US6] Add `apps/api-go/tests/feature/telegram_test.go` (a used, expired and foreign link; two organizations on the platform's bot; leaving an organization; the token in no log), extend `alert-channels.spec.ts`, and describe making a bot in `docs/ops/release.md`

### PR 9: SMS on the organization's Twilio account

**Independent test**: quickstart scenario 16.

- [ ] T057 [US6] Write `apps/api-go/domain/alertchannels/twilio.go`: connect with an account and a restricted key, check it, choose the number or messaging service; say which permissions the key needs, found with a real account
- [ ] T058 [US6] Connect a number by code: hashed, 10 minutes, "5 wrong entries", spec 011's rules (its FR-021, FR-024 and FR-026) with any country the account allows; the number is shown to its owner only
- [ ] T059 [US6] Send at most two parts, read the message's state 30 seconds later, end the connection on error 21610, and tick `sms` in steps and on a source's first recipients
- [ ] T060 [US6] Add the account to the channels page (it says that the organization pays Twilio for each message), **Connect a number** to My notifications, `apps/api-go/tests/feature/twilio_sms_test.go` and browser cases

### PR 10: WhatsApp

**Independent test**: quickstart scenario 17.

- [ ] T061 [US6] First, with a real sender: have one template with a link as a variable approved, and see whether a messaging service is required. If it is refused, change [R13](research.md#r13-whatsapps-templates) before going on
- [ ] T062 [US6] Write `apps/api-go/domain/alertchannels/whatsapp.go`: make and submit the four templates, read their states, offer WhatsApp "once all four are approved", send, read the state 30 seconds later
- [ ] T063 [US6] Connect a person by the message they send, found in Twilio's list only while somebody is connecting; read their newest reply before each message, and STOP ends the connection
- [ ] T064 [US6] Add the template states and **Check again** to the channels page, **Connect WhatsApp** to My notifications, `whatsapp` in steps and first recipients, `apps/api-go/tests/feature/whatsapp_test.go` and browser cases

### PR 11: PagerDuty and Jira Service Management

**Independent test**: quickstart scenario 18.

- [ ] T065 [P] [US5] Write `apps/api-go/domain/alertchannels/pagerduty.go`: trigger, acknowledge, resolve with the alert's uuid as `dedup_key`; confirm the European host with a real account
- [ ] T066 [P] [US5] Write `apps/api-go/domain/alertchannels/jira.go`: create, acknowledge, close with the alert's uuid as `alias`; field lengths from Atlassian's published description
- [ ] T067 [US5] Acknowledge and close the incident of every alert that opened one, whatever the source says about clears, never summarized; both kinds on the channels page; `apps/api-go/tests/feature/incident_tools_test.go`

## Phase 6: User Story 4, thresholds (P2, PR T)

**Goal**: a critical reading escalates. **Waits for spec 048's PR 7**, and can land any time after
it and PR 5.

**Independent test**: the story's own, in the spec.

- [ ] T068 [US4] Add the migration for `threshold_sets.escalation_policy_id` and `escalate_from` ("`critical` (default) or `warning`"), and both to the set's operation and to `escalation-policies/{policy}/sources`
- [ ] T069 [US4] Begin when a set's alert reaches the level, stop as `eased` when it leaves it, and begin a new `run` when a worse level removes the acknowledgement, in `apps/api-go/domain/escalation/run.go`; the choice in `apps/portal/src/thresholds/ThresholdEditor.tsx`; the assistant's two tools cover thresholds
- [ ] T070 [US4] Add `apps/api-go/tests/feature/threshold_escalation_test.go` and a case in `apps/portal/e2e/thresholds.spec.ts`

## Phase 7: Finish (PR 12)

- [ ] T071 [P] Document channels, accounts and the bot's token in `docs/features/alerts.md` and `docs/ops/release.md`, and the events in `apps/docs/src/content/docs/docs/developers/events.mdx`
- [ ] T072 Run every scenario of [quickstart.md](quickstart.md) on the release, with real accounts, and correct what it finds
- [ ] T073 Mark ADR-080 and ADR-081 Accepted, update `docs/roadmap.md` and freeze the spec

## Dependencies and order

- PR 1 before anything else; then 2, 3, 4 and 5 in order. PR 3 is not released before PR 5.
- PR 6 and PR 7 each need PR 5 and are independent of each other.
- PR 8, 9 and 11 need PR 7. PR 9 also needs PR 8's connections, and PR 10 needs PR 9.
- PR T needs PR 5 and spec 048's PR 7. It holds up nothing.

**Parallel**: T007 beside T003 to T006; T010 beside T012 once T011 is written; T018 and T019; T029
beside T030; T035 and T036; T040; T065 and T066.

**Waiting for somebody else**: the owner's accounts
([plan.md](plan.md#what-the-owner-has-to-provide)) before T042, T051, T057, T061 and T065. Start the WhatsApp sender's verification first: it takes
longest.

## Implementation strategy

The smallest useful delivery is Phases 2 and 3: a policy tells the next person by the bell, email
and push until somebody acknowledges. Every channel after that is one more column in the same
policy, and any of them can be left out or built in another order.
