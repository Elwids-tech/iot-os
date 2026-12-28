# Messages and Events

## What every message holds

No readings, no comments, nobody's address or number. `{since}` is a length of time, "25 minutes".

| Part | First | Step | Cleared |
| --- | --- | --- | --- |
| Heading | level and the source's name | "Nobody has answered:" and the source's name | "Cleared:" and the source's name |
| Device, organization | yes | yes | yes |
| Time | when it was raised | how long without an answer | when it cleared |
| Next | | "Sam is told at 02:35 unless somebody acknowledges it." or "Nobody else will be told." | |
| Link | the alert | the alert | the alert |
| How to stop it | | "Acknowledge the alert to stop this." | |

A summary holds how many alerts, up to 10 of their names, and a link to the list filtered to
active and not acknowledged. Times are in the organization's time zone, named; push leaves them to
the phone.

Who is told next is named to people in the organization only. A shared channel gets the step's
time and "the next step", since outsiders may read it.

## By channel

| Channel | Form |
| --- | --- |
| Bell | `type: alert`, `transition: escalated`, with the step and who is next |
| Email | plain text as today; the subject starts "Not answered:" |
| Push | `alert-push.v2`, kind `escalated`; high urgency |
| Telegram | text, no link preview, one button **Open alert** |
| Slack | one section block, a context line and a button; `text` for the phone's preview |
| Teams | an Adaptive Card in a `message` with one attachment and an open-address action |
| Google Chat | a card; repeats about one alert share a thread by its uuid |
| WhatsApp | an approved utility template |
| SMS | at most two parts: heading, device, link, and "Reply STOP to opt out" in the first one |
| PagerDuty | `trigger`, `acknowledge`, `resolve`; `dedup_key` the alert's uuid; severity `critical` or `warning`; the link in `links` |
| Jira Service Management | create, acknowledge, close; `alias` the alert's uuid |

Names are escaped for each format and cut to 120 characters, so a device's name cannot make a link,
a mention or a card.

## Push v2

`contracts/push/v2/` with a schema, a fixture and cases, checked by the API's tests and the
portal's as v1 is. Adds the kind `escalated` and `next` (`{name, at}` or null). The portal's
service worker accepts 1 and 2 before the API sends 2.

## Events for applications

`contracts/openapi` and `docs/reference/events.md` gain, only for applications with **Escalation
events** on:

| Event | Resource | Data |
| --- | --- | --- |
| `alert.escalated.v1` | the step taken | the alert as in `alert.activated.v1`, and `escalation`: `uuid`, `policy_name`, `position`, `round`, `taken_at`, `outcome` as it was when taken |
| `alert.escalation_ended.v1` | the escalation | the same, with `reason` |

They name no people. They follow the rules of today's alert events for which devices an application
may see. `packages/integration-sdk` learns both in the same pull request.

## What applications and older clients see

Nothing changes for an application that does not turn the events on. The `type` of a delivery
in the API is `activated`, `cleared` or `step`; the stored key is not shown.
