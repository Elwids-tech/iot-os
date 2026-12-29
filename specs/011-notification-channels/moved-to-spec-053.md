# Note: channels are built by spec 053

[Spec 053](../053-alert-escalation/spec.md) builds this spec's User Story 2 (Teams and Slack),
User Story 3 and User Story 5 (SMS and mobile numbers), and adds Telegram, WhatsApp, Google Chat,
PagerDuty and Jira Service Management. It keeps this spec's rules for destinations (FR-011 to
FR-019) and for numbers, codes, opting out and length (FR-021, FR-024, FR-026), and changes these:

- SMS goes through the organization's own Twilio account, so FR-020 and FR-025 do not apply and no
  allowance is used ([ADR-081](../../docs/adr/ADR-081-alert-channels-an-organization-chooses.md)).
  The allowance spec 028 built stays unused until a plan includes messages.
- A number may be of any country the organization's account can send to (FR-021).
- A person who connects a number hears about warnings as well as critical alerts (FR-022).
- The banner of FR-026a is not built. Asking a member to connect (FR-026b) is.

A level per automation (FR-003) stays here.
