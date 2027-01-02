# Quickstart: Product Analytics

How to check the feature in the local stack
([local setup](../../docs/dev/local-setup.md)). What is sent and answered is in
[contracts](contracts/api.md).

## Before

- Set `IOT_PRODUCT_ANALYTICS_HOST` to the receiver in `tooling/analytics/receiver.py`, which
  prints what the platform sends. Nothing local reaches PostHog.
- Rebuild `api-migrate`, the API family, the portal and the admin app.
- Have three people: a super administrator, an administrator of an organization, a member. And
  a second organization whose account has a brand.

## Scenarios

| # | Do | Expect |
| --- | --- | --- |
| 1 | Use dashboards right after the upgrade | Nothing in the receiver, no `activity` request in the browser, no switch and no notice anywhere |
| 2 | As the super administrator, try to turn product analytics on | Refused: it needs a key, then a privacy notice's address |
| 3 | Save both and turn it on | A confirmation says what is recorded and where it goes; an entry in the activity log |
| 4 | Sign in as the member | The notice, once. Nothing is received before it has been up for 5 seconds. Not there after a reload, nor on another browser |
| 5 | Create a dashboard, add a panel, cancel another, save | The [listed activities](contracts/activities.md), in order, with nothing else in them |
| 6 | Look at everything received | No name, email address, page address or typed text |
| 7 | Turn it off as the member, use a dashboard | Nothing more for them; the administrator is still recorded |
| 8 | Turn it off for the organization | Nothing more for anybody in it; the other organization is unchanged |
| 9 | Open the organization with a brand | Excluded, no notice; its administrator can turn it on |
| 10 | As the super administrator, act as the member | Nothing received |
| 11 | Stop the receiver, then use dashboards and alerts | Everything works and no message appears; the API logs a loss without its content |
| 12 | Open an alert from the email in Mailpit and from the bell | `via` is `email`, then `bell`; the address holds no `via` |
| 13 | Leave a wall screen open for ten minutes | One `dashboard_opened` with `mode: kiosk` |

## On a real project, once

On a throwaway PostHog project in the EU: the activities arrive under `user:<number>`, no
location is attached to them, a session's activities are together, and deleting that person
deletes them.

Automated: `GOWORK=off go test ./...` in `apps/api-go`, `./taskw lint`, `./taskw test`, and
the portal's and admin app's browser tests.
