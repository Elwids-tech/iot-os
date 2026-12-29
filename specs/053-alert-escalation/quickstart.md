# Quickstart: validating Alert Escalation

On the rebuilt local stack, with test accounts: a manager, two viewers with verified addresses
(one with push on a real browser), and a second organization. Mail goes to the local mail
catcher. Behaviour is defined in [the API](contracts/api.md), [messages](contracts/messages.md)
and [the data model](data-model.md).

## Escalation (after the first step of delivery)

| # | Do | Expect |
| --- | --- | --- |
| 1 | Make a policy with two steps of 1 minute, a viewer in each; choose it on an automation; meet its condition; answer nothing | First recipient at once, the viewers after 1 and 2 minutes, each within 15 s; **No response** a minute later |
| 2 | Again, and acknowledge after 90 s as the first viewer, from the email's link | They can acknowledge this alert and no other; the second viewer hears nothing |
| 3 | Again, and let it clear; again, and mute it; again, and turn the automation off | It stops with that reason; those told hear it cleared, if the source tells of clears |
| 4 | Turn email and push off for the first viewer | The policy warns before saving; the second viewer is told at once when that step is due |
| 5 | Take a viewer out of the policy while it runs | They are not told; the other steps keep their times |
| 6 | `docker kill` the scheduler and the alerts worker between steps, and start them two minutes later | One step, late, then the waits as written; no step twice |
| 7 | Raise 60 alerts at once with one viewer in the step | At most two emails and two pushes for them, 60 lines in the bell |
| 8 | Use one policy on three automations, replace its person, raise all three | The new person is told for each |
| 9 | As the other organization, ask for each address of the first | 404; its members cannot be put in a step |
| 10 | Compare an automation with no policy before and after the release | The same people, channels and times |
| 11 | Ask the assistant who is told about an automation, then for a policy | The right answer; a proposal that changes nothing until saved |

## Channels

Each needs a real account, which the owner makes; no test may send to a real customer's.

| # | Do | Expect |
| --- | --- | --- |
| 12 | Connect a Slack channel, a Teams channel and a Google Chat space; test each; add one to an automation and one to a step | One message each, readable in the phone's preview, its link opens the alert |
| 13 | Revoke the Slack address and raise an alert | Refused once, not tried again; the destination is **Failing**, and the step goes on to the next |
| 14 | Connect Telegram from a phone and from a computer; connect a group; block the bot | Connected within 5 s; then shown as blocked, and the policy warns |
| 15 | Raise 60 alerts to a Telegram group | A few messages, none refused with 429 |
| 16 | Connect a Twilio account with a restricted key; verify a number; reply STOP to an alert | Two parts at most; then opted out, and shown so |
| 17 | Connect WhatsApp by the prepared message; raise, escalate and clear an alert outside the 24 hours | Three templates arrive; before approval WhatsApp cannot be ticked |
| 18 | Raise, acknowledge and clear an alert whose step names PagerDuty, then Jira | One incident, acknowledged, resolved |
| 19 | Give each kind a dead address, then search logs, `failed_jobs` and answers for the secret | Not found |

## Numbers to record in the pull requests

SC-002: the time from due to taken for 200 steps, 99% within 15 s. SC-005: messages in scenario 7.
SC-006: five people find who is next in scenario 1 in under 10 s, on a phone and on a computer.
