# Data Model: Alert Escalation

Names are those planned; [plan.md](plan.md) says which pull request adds each. All tables are in
`public`, added in `apps/api-go/database/platform`, and go with their organization
(`domain/administration/platformdeletion.go`).

## Policies

### `escalation_policies`

| Field | Meaning |
| --- | --- |
| `uuid`, `organization_id` | |
| `name` | up to 120 characters, unique in the organization whatever its case |
| `steps` | 1 to 5, see below |
| `repeats` | 0 to 3 |
| `revision` | rises with every save; a stale save answers 409 |
| `created_by`, `updated_by`, timestamps | |

```json
[{"key": "s1", "wait_minutes": 10, "channels": ["email", "push"], "user_ids": [12],
  "destination_uuids": []},
 {"key": "s2", "wait_minutes": 15, "channels": [], "user_ids": [],
  "destination_uuids": ["5f0c…"]}]
```

- At most 50 policies in an organization.
- `wait_minutes` 1 to 1,440. `user_ids` at most 10, `destination_uuids` at most 5, at least one of
  either. A step with people has at least one of `email`, `push`, `telegram`, `whatsapp`, `sms`.
  The bell is implied and is not in the list.
- Every person is a verified member who can view devices when saved; every destination belongs to
  the organization. Later they may stop being so: the policy is kept and shows it.

### On sources

| Column | Meaning |
| --- | --- |
| `automation_workflows.escalation_policy_id` | null for none; set null when the policy goes |
| `automation_workflows.notification_settings` | gains `destination_uuids` (at most 10) and `channels` (`whatsapp`, `sms`); absent means none |
| `threshold_sets.escalation_policy_id`, `escalate_from` | `critical` (default) or `warning` |

Choosing a policy raises the source's own revision. A policy runs also when the source tells no
first recipients.

## Running

### `alert_escalations`

| Field | Meaning |
| --- | --- |
| `uuid`, `organization_id`, `automation_alert_id` | |
| `run` | 1, and one more each time the alert needs acknowledging again |
| `escalation_policy_id`, `policy_name` | the policy, null once deleted, and its name then |
| `steps`, `repeats` | as they were when it began |
| `state` | `running` or `stopped` |
| `round`, `position` | the step taken next; `position` past the last means waiting for the end |
| `next_due_at` | when |
| `started_at`, `stopped_at`, `stopped_reason`, `stopped_by` | |

Unique (alert, `run`), and one `running` row for an alert. Index on `next_due_at` where running.

`stopped_reason`: `acknowledged`, `cleared`, `muted`, `eased`, `source_stopped`,
`source_replaced`, `policy_removed`, `device_moved`, `no_response`.

### `alert_escalation_steps`

One row for each step taken: `uuid`, `alert_escalation_id`, `round`, `position`, `due_at`,
`taken_at`, `outcome` (`telling`, `reached`, `nobody`). Unique (escalation, `round`, `position`),
which is what makes taking a step happen once.

### States

```text
alert raised, not muted, source has a policy
      │
      ▼
   running ── due ──▶ step taken ──▶ running, next due = taken + the next step's wait
      │                    └─ nobody reached ──▶ running, next due = now
      │
      ├─ after the last step of the last round: due = taken + the first step's wait
      │                                          then stopped (no_response)
      └─ acknowledged, cleared, muted, … ──▶ stopped (that reason)

stopped (acknowledged) ── a worse level removes the acknowledgement ──▶ a new run, first step
```

Taking a step locks the alert first and then the escalation, in the order acknowledging and
clearing do, so one of them waits for the other and none deadlocks. It reads the alert, its mute
and its source again under the lock. After an interruption one step is taken and the next wait
counts from then, because `next_due_at` is one column and not a list.

**No response** is derived: the alert's latest run stopped as `no_response` and the alert is not
acknowledged.

## Messages

### `automation_alert_deliveries`, changed

| Change | Why |
| --- | --- |
| `recipient_id` may be null; `destination_id` added; exactly one is set | shared channels |
| `alert_escalation_step_id` added | who a step told |
| `alert_message_id` added | which message carried it |
| `channel` gains `telegram`, `whatsapp`, `sms`, `slack`, `teams`, `google_chat`, `telegram_group`, `pagerduty`, `jira_service_management` | |
| `type` gains `step:<run>.<round>.<position>` | once per step on each channel (FR-013) |
| unique (`automation_alert_id`, `destination_id`, `type`) where a destination is set | the same for places |

The existing unique key stays. For a warning that became critical, spec 048's type is
`worsened:<sequence>`: "escalation" here means a step.

A person is **told** about an alert when a delivery of it names them.

### `alert_messages`

What one person or place is sent: `uuid`, `organization_id`, `recipient_id` or `destination_id`,
`channel`, `purpose` (`step` or `alert`), `opened_at`, `send_at`, `status` (`pending`, `sent`,
`failed`, `cancelled`), `alert_count`, `attempts`, `cycle_attempts`, `provider_id`, `sent_at`,
`diagnostic`, timestamps. Its deliveries take its outcome. Before sending it checks each delivery
again and drops those that may no longer go; with none left it is cancelled. Removed after 90
days, with the bell's notifications.

## Channels

### `organizations.alert_channels_off`

The channels turned off, a JSON list, empty by default. A channel is **offered** when the
deployment has it, the organization has not turned it off, and it has what it needs: a tested
destination, a bot, or a checked account.

### `notification_destinations`

| Field | Meaning |
| --- | --- |
| `uuid`, `organization_id`, `kind`, `name` | name up to 80 characters; at most 50 destinations |
| `secret` | encrypted: a web address, a key, or a Telegram group's id |
| `hint` | host and last four characters, all that is ever shown |
| `enabled`, `state` | `untested`, `working` or `failing` |
| `tested_at`, `test_error`, `failed_at`, `failure` | |
| `next_send_at` | pacing: a job that comes early waits until then |
| `created_by`, `deleted_at`, timestamps | deleting wipes `secret` and keeps the name for history |

Pace: Slack and Google Chat 1 a second, Teams 2, a Telegram group 1 every 3 seconds, PagerDuty and
Jira 2 a second. A provider's own `Retry-After` wins.

### `channel_accounts`

`organization_id` (null for the platform's Telegram bot, whose token stays in the environment),
`provider` (`telegram`, `twilio`), `secret` (encrypted), `hint`, `state`, `checked_at`, `error`,
`senders` (Twilio: messaging service, SMS number, WhatsApp number), `templates` (WhatsApp: the
four and their states), `updates_from` (Telegram's offset), `next_send_at`, `updated_by`. One per
organization and provider.

### `person_channels`

`user_id`, `channel` (`telegram`, `whatsapp`, `sms`), `channel_account_id`, `address` (encrypted),
`address_hash`, `hint`, `levels` (critical, warning and cleared on), `state` (`connected`,
`blocked`, `opted_out`), `agreed_at`, `connected_at`, `asked_at`, timestamps. One per person,
channel and account. Goes with the person or the account.

### `channel_links`

A connection being made: `token_hash`, `channel`, `channel_account_id`, `user_id` or, for a group,
`organization_id` and `name`, `address` (SMS: the number to verify), `wrong_codes`, `expires_at`
(10 minutes), `used_at`. Pruned after a day.
