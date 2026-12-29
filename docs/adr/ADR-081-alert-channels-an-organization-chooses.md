# ADR-081: Alert Channels an Organization Chooses and Pays For

**Status:** Proposed
**Date:** 2026-12-26
**Relates to:** [spec 053](../../specs/053-alert-escalation/spec.md),
[spec 011](../../specs/011-notification-channels/spec.md) (never built; this replaces its SMS
through the platform's account)

## Context

Alerts reach people by the bell, email and push. Customers work in Slack, Teams, Telegram or
WhatsApp, or have an incident tool. Spec 011 planned SMS from one Twilio account of the platform,
paid for by an allowance in the plans. The owner does not want a cost for each message now.

## Decision

1. **Every channel has one shape**, and a policy or a source names channels by key. Adding one
   changes no policy.
2. **A channel that costs money for each message uses the organization's own account.** SMS and
   WhatsApp go through its Twilio account, with a key it can limit and revoke. Nothing counts
   against a plan.
3. **Free personal channels follow the person, paid ones follow the source.** Connecting Telegram is
   enough to be told there. WhatsApp and SMS are ticked on each automation or policy.
4. **Destinations go to the vendors' own hosts only**, a list in the code. The operator's list of
   webhook hosts stays for integration applications, which may name any host.
5. **The platform asks providers and does not listen.** It opens no public address for Telegram or
   Twilio; it reads new messages only while somebody is connecting. Deployments without a public
   address work the same.
6. **Secrets are write-only**: encrypted, shown as a host and four characters, and kept out of logs
   and errors, since several providers put them in the address.
7. **A person connects their own Telegram, WhatsApp or number.** Nobody can enter it for them, and
   an organization sees only that they are connected.

## Alternatives

- **The platform's Twilio account with an allowance**, as spec 011 planned. Left for when a plan
  includes messages; policies would not change.
- **Webhooks from Telegram and Twilio.** Rejected: they need a public address and, for Twilio, the
  account's main secret or a second key, and the customer would have to configure them.
- **A notification service** (Novu, Knock and similar). Rejected: another service to run or pay
  for, holding customers' addresses, for what one interface and a few tables do.

## Consequences

- A customer has to open a Twilio account and pass its verifications before texts or WhatsApp work.
- A person in two organizations that text gives their number to each.
- A bot that something else reads cannot be connected.
- Hosts that vendors change need a release.
- Phone calls would be one more channel on the same account
  ([what was worked out](../../specs/053-alert-escalation/phone-calls.md)).
