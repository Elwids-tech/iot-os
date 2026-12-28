# Research: Alert Escalation

Read from `main` at `bed5df01`, and what changed since then again at `865cf7b9` (2026-12-28).
Providers' rules were read on 2026-12-26.

## What exists

- `projectAlert` (`domain/devices/runtimeworkflows.go`) opens and clears an alert in one
  transaction and ends in `notifyRecipients` (`alertdelivery.go`): a delivery row for each
  person and channel, the bell's copy, and jobs on the `alerts` queue.
- `checkRecipient` repeats every check before each send. It accepts only people the automation
  names, so it would cancel a message to anybody in a step.
- `automation_alert_deliveries` is unique on (alert, recipient, type, channel), and `type` is
  `activated` or `cleared`. A second message to the same person needs a type of its own.
- `overrides:release --wait=55` runs every minute, stays, and acts at the second something falls
  due.
- `support/outbound` connects safely for webhooks and sign-out notices: public IPv4 only, the
  address that was checked, no proxy. Webhooks' hosts come from an operator's list.
- `support/outbox` queues a job in the transaction that decides to send, so none is lost.
- The `alerts` queue has one worker taking one job at a time. `queue:work` has `--concurrency`.

## R1. Where an escalation runs

**Decision**: in the API, as rows with the time the next step is due. `escalations:run --wait=55`
runs every minute, stays, looks again at least every 5 seconds, and takes what is due.
**Why**: it judges no readings, only whether a person answered, and the API owns people,
preferences and alerts. A row survives a restart; whoever takes it locks it. Overrides work this
way in production.
**Alternatives**: a delayed queue job per step (cancelling, editing and "take only the earliest"
would each fight the queue's copy of the truth); the runtime (it knows no people); the framework's
workflow engine (a second store of state for what one row holds).

## R2. What a running escalation remembers

**Decision**: it copies the policy's steps when it begins. Before a step it also reads the policy
as it is now, only to leave out people and destinations since removed.
**Why**: FR-018 asks for exactly these two things, and the alert's page can then always show what
was meant to happen.
**Alternative**: versioned policies. Nothing else needs old versions.

## R3. Policies as one document

**Decision**: a policy's steps are one JSON column with a revision, as thresholds and recipients
are. What uses a policy is a real foreign key on the source.
**Why**: steps are always read and saved whole. The link is queried from both ends, and deleting a
policy must clear it.

## R4. When a step has reached nobody

**Decision**: every person and destination in a step gets a delivery for each ticked channel, also
when it cannot be used; it is then cancelled with the reason. When a delivery settles, the step is
judged: any sent means reached; any waiting means wait; otherwise the next step is due now.
**Why**: one rule covers preferences turned off, access lost, a revoked webhook and a WhatsApp
message refused half a minute later. The same rows answer "who was not reached and why".

## R5. When it ends unanswered

**Decision**: after the last step it waits once more, as long as the first step's wait, which is
when a repeat would have begun. Then it stops as `no_response`.
**Why**: marking the alert the moment the last person is told would give them no time.

## R6. Bursts

**Decision**: an `alert_messages` row is what a person or place receives; it carries one or more
deliveries. One pass over everything due groups by person, organization and channel, so 60 steps
due together are one message at once. After a message, later ones within the window wait for its
end and go as one. Steps use a window of 5 minutes after the first message; first and cleared
messages on the new channels use push's rule, 60 seconds after the third.
**Why**: FR-022 and SC-005. A power cut, the usual case, is told without delay.
**Cost**: an escalation that falls due a minute after another reaches the same person up to 4
minutes later, in the summary. The bell has it at once.
**Alternatives**: push's `push_summaries` for all (it counts sent pushes of one person and knows no
places); no window (60 SMS in one night, paid by the customer).
**Not summarized**: PagerDuty and Jira Service Management, which want one incident per alert.
First messages by email and push stay exactly as they are (SC-007).

## R7. Channels behind one shape

**Decision**: a channel is one Go value: its key, whether it is personal or shared, whether a
person or destination can be reached now and why not, how fast it may send, and `Send`, which
answers accepted, try again (with a time), or refused for good. One job, `DeliverAlertMessage`,
sends for all. The email and push jobs stay for first recipients.
**Why**: FR-024. A policy names channel keys and destination ids, so a new channel changes none.

## R8. Which hosts the platform may call

**Decision**: destinations go only to fixed hosts, checked when saved and again when sent, through
`support/outbound`:

| Kind | Host |
| --- | --- |
| Slack | `hooks.slack.com`, path `/services/…` |
| Teams | `*.logic.azure.com`, `*.environment.api.powerplatform.com` |
| Google Chat | `chat.googleapis.com`, path `/v1/spaces/…/messages` |
| Telegram | `api.telegram.org` |
| Twilio | `api.twilio.com`, `content.twilio.com` |
| PagerDuty | `events.pagerduty.com`, `events.eu.pagerduty.com` |
| Jira Service Management | `api.atlassian.com`, path `/jsm/ops/integration/…` |

**Why**: these are vendors' own hosts, so an operator's list would only be a chore. An
organization's own system keeps using integration applications, whose list stays.
**To confirm with a real account in the pull request**: Teams' second host, which Microsoft's
pages do not name, and PagerDuty's European one.

## R9. Secrets in addresses

Slack, Teams, Google Chat and Telegram put the secret in the address, and Go's HTTP errors print
the address. **Decision**: `support/outbound` gains a sender for such addresses, which never
returns or logs one; it answers with the host and a reason. A test sends each kind to a dead host
and searches the log, the diagnostic and `failed_jobs` for the secret.

## R10. Hearing from Telegram and WhatsApp

**Decision**: ask, do not listen. While someone is connecting, the page asks the API every two
seconds and the API asks the provider (`getUpdates`, or Twilio's list of messages to the sender);
the minute task does the same for a person who closed the page. Nothing is asked when nobody is
connecting.
**Why**: no public address, so it works on premises and on a developer's machine. Checking the
signature of Twilio's own calls needs the account's main secret or a second shared key, and FR-034
wants a key that can be limited. Customers configure nothing at Twilio.
**Limits**: Telegram gives updates to one reader. A bot that has a webhook or is used elsewhere
cannot be connected, and the page says so.
**Leaving**: Telegram refuses a message to someone who blocked the bot, and Twilio answers 21610
after STOP by SMS; either ends the connection. Before a WhatsApp message the platform reads that
person's newest reply, and STOP ends it.

## R11. Connections belong to a sender

**Decision**: a person connects to one bot or one Twilio account. Everybody shares the platform's
bot, so one connection serves all their organizations that use it. A number is given to each
organization that sends from its own account.
**Why**: a bot can write only to people who started it, and consent to be texted is given to the
one who texts. An organization's administrators see that a member is connected, never the number.

## R12. Telling first recipients

**Decision**: Telegram follows the person, as push does. WhatsApp and SMS follow the source:
off until ticked beside its recipients. Destinations are listed there too.
**Why**: connecting Telegram should be enough to be told, and costs nothing. The other two spend
the organization's money on every alert.

## R13. WhatsApp's templates

**Decision**: four utility templates (raised, escalated, cleared, summary) made and submitted
through Twilio's Content API in the organization's account when it connects. WhatsApp is offered
once all four are approved; **Check again** reads their state.
**Rules found**: a message cannot start or end with a variable, two cannot stand together, and a
value cannot hold a line break; unapproved text can be sent only within 24 hours of the person's
last message. A sent message can fail later (a number without WhatsApp), so the state is read
again after 30 seconds.
**To prove first, with a real account**: that a template whose link is a variable is approved, and
whether a Messaging Service is required to send one.

## R14. Incident tools

**Decision**: PagerDuty's Events API v2 with `dedup_key` set to the alert's uuid; Jira Service
Management's integration events with `alias` the same and its integration key. Clearing resolves and
acknowledging acknowledges, whatever the source says about telling people of clears (FR-030).
**Limits**: PagerDuty takes about 120 events a minute for each key and asks for waits after a 429.
Jira's field lengths are read from its published description in that pull request.

## R15. Who may acknowledge

**Decision**: `Device.manage` as today, or being told: a delivery of this alert names the person,
and they can still view devices. The alert says `may_acknowledge`, so no client works it out.
Acknowledging several at once, a person without the permission may name alerts one by one, all of
which told them. The integration API's rule is unchanged.
**Why**: the delivery row exists whenever the bell was rung, so "told" needs nothing new.
[ADR-080](../../docs/adr/ADR-080-alerts-escalate-until-answered.md) records it.

## R16. Events for applications

**Decision**: `alert.escalated.v1` for each step and `alert.escalation_ended.v1`, only to
applications that ask with a new setting, off by default.
**Why**: the published SDK throws on a kind of event it does not know
(`packages/integration-sdk/src/index.ts`), so sending them to everybody would break customers'
receivers. The event log allows one event of a kind per resource, so the resource is the step or
the escalation, not the alert.

## R17. Push

**Decision**: `alert-push.v2` adds the kind `escalated` with who is next. The portal's service
worker learns v2 a pull request before the API sends one.
**Why**: a worker shows "New alerts" for a version it does not know; the wrong words, but never
silence. Spec 048 plans v2 for thresholds. Whichever lands first makes it, with both kinds.

## R18. A send that is cut off

**Decision**: as email today, a delivery is marked sent after the provider answers. A worker
killed in between sends it again.
**Why**: a second message is better than none. An orderly stop finishes its jobs, so only a kill
or a power loss does this. PagerDuty and Jira recognize the repeat by its key.

## R19. Devices that move

A moved automation arrives with the recipients who are members there, and with no policy, no
destinations and no WhatsApp or SMS, since those belong to the organization it left. The move
review says so.
