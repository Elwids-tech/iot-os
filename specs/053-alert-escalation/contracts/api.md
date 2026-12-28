# Public API

Under `/api/v1/organizations/{organization}` unless it starts with `/me`. Each enters
`contracts/openapi/openapi.json` with `packages/api-client` in its pull request. Another
organization answers 404. People are integer `user_id` (ADR-013).

"Manage" is `Device.manage`, the permission that chooses recipients today. "Organization" is
`Organization.update`.

## Policies (manage)

| Operation | Does |
| --- | --- |
| `GET escalation-policies` | every policy with its steps, `revision`, how many sources use it and its warnings |
| `POST escalation-policies` | `name`, `steps`, `repeats`. 422 on a rule of [the data model](../data-model.md) |
| `GET escalation-policies/{policy}` | the policy and the sources that use it, 50 a page |
| `PUT escalation-policies/{policy}` | the same fields and `revision`; 409 when stale |
| `DELETE escalation-policies/{policy}` | `revision`; its sources have none afterwards and its running escalations stop |
| `POST escalation-policies/check` | `steps`: the warnings they would have, saving nothing |
| `PUT escalation-policies/{policy}/sources` | `add` and `remove`, each up to 100 of `{type, uuid}`; type `automation`, later `thresholds`. All or nothing |

A warning is `{step, user_id or destination_uuid, channel, reason}`, and `{step, reason:
"nobody"}` when nobody in the step can be reached. Reasons: `not_a_member`, `no_access`,
`turned_off_by_person`, `no_device`, `not_connected`, `opted_out`, `channel_off`,
`destination_disabled`, `destination_failing`, `destination_deleted`.

## Sources (as today)

`GET` and `PUT workflows/{workflow}/notifications` gain `escalation_policy_uuid`,
`destination_uuids` and `channels`. In a `PUT` each may be left out, which keeps what is there, so
today's portal and scripts change nothing. Threshold sets gain `escalation_policy_uuid` and
`escalate_from` in their own operation, with spec 048.

## Alerts

| Operation | Change |
| --- | --- |
| `GET alerts`, `GET alerts/{alert}` | each alert gains `no_response` and `may_acknowledge` |
| `GET alerts?no_response=1` | only those; also in the grouped view |
| `GET alerts/{alert}` | gains `escalation`, null when there was none (`Device.view`) |
| `POST alerts/{alert}/acknowledge` | also for a person this alert told; 403 as today for others |
| `POST alerts/acknowledge` | the same for `alert_uuids`, when every one told them; the workflow form still needs manage |
| `GET alerts/{alert}/deliveries` | `recipient_id` may be null; gains `destination`, `step` |

`escalation`:

```json
{"policy": {"uuid": "…", "name": "Cold rooms"}, "state": "running", "run": 1,
 "started_at": "…", "stopped_at": null, "stopped_reason": null, "stopped_by": null,
 "next": {"position": 2, "of": 2, "round": 1, "rounds": 1, "at": "…",
          "people": [{"user_id": 12, "name": "Sam"}], "destinations": []},
 "taken": [{"position": 1, "round": 1, "due_at": "…", "taken_at": "…", "outcome": "reached",
            "people": [{"user_id": 7, "name": "Priya", "reached": true,
                        "channels": [{"channel": "push", "status": "sent", "reason": null}]}],
            "destinations": []}]}
```

`next` is null once it has stopped, and has no people while it only waits for the end.

## Channels

| Operation | Needs | Does |
| --- | --- | --- |
| `GET alert-channels` | manage | each channel the deployment has: on or off, offered or what is missing, whether it costs the organization money, how many members are connected |
| `PUT alert-channels/{channel}` | organization | `enabled`. The answer to turning one off names the steps that then reach nobody; `confirm: true` does it |
| `PUT alert-channels/accounts/{telegram or twilio}` | organization | saves and checks an account; 422 with the provider's reason. Secrets are never returned |
| `DELETE alert-channels/accounts/{…}` | organization | ends its connections |
| `POST alert-channels/accounts/twilio/templates` | organization | submits missing WhatsApp templates, or reads their states again |
| `POST alert-channels/{channel}/ask` | manage | `user_ids`: an email asking them to connect, at most once a week each |
| `GET`, `POST notification-destinations` | manage | list; add with `kind`, `name` and its secret |
| `PUT`, `DELETE notification-destinations/{destination}` | manage | name, enabled, a new secret; delete names what used it |
| `POST notification-destinations/{destination}/test` | manage | sends a test and returns what the provider said |
| `POST notification-destinations/telegram-link` | manage | `name`; a link that adds the bot to a group |

## A person's own

| Operation | Does |
| --- | --- |
| `GET /me/alert-connections?organization=` | the channels they can connect there and those they have, with levels and a hint |
| `POST /me/alert-connections` | `organization`, `channel`, and `phone` for SMS: a link to open (Telegram, WhatsApp) or a code sent |
| `POST /me/alert-connections/check` | whether that connection is made yet; `code` for SMS |
| `PUT /me/alert-connections/{connection}` | `levels` |
| `DELETE /me/alert-connections/{connection}` | disconnects |

Starting a connection is limited to 5 an hour for each person; a code allows 5 wrong entries.

## Agents and the assistant

| Tool | Gives | Needs |
| --- | --- | --- |
| `read_alert_contacts` | for an automation or a set of thresholds: first recipients, the policy's steps, waits and warnings | what viewing the source needs |
| `propose_escalation_policy` | a proposal, section `escalation`: a new or changed policy and the sources to use it | manage, else it says who has it |

Saving a proposal checks permission and revisions again and calls the operations above. No tool
saves, applies or deletes a policy, connects a channel, sends a test or acknowledges.
