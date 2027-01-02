---
{
  "slug": "alert-notifications",
  "title": "Configure notification recipients",
  "section": "Alerts",
  "contexts": [
    "alerts.notifications",
    "alerts.notifications.workflow"
  ],
  "keywords": [
    "notification",
    "recipient",
    "email",
    "delivery",
    "workflow notification",
    "settings",
    "bell",
    "sound"
  ],
  "required_capabilities": [
    "devices.view",
    "devices.manage"
  ],
  "revision": 7,
  "summary": "Notification settings control who receives supported workflow/alert updates in your organization.",
  "questions": [
    "How do I choose notification recipients?",
    "Why did an alert not send an email?"
  ]
}
---
## Purpose
Notification settings control who receives supported workflow/alert updates in your organization.

## Before you start
Configuration requires device management permission. Recipients must be eligible organization members.

## Steps
1. Open the notification settings from **Alerts**.
2. Choose the workflow. Geofence workflows and DAG automations are listed together; the **Kind** column tells them apart.
3. Select recipients and supported delivery options.
4. Save the settings.
5. Check the alert and delivery evidence when testing an expected notification.

To stop hearing about one automation's alert for a while, open the automation and choose the bell on its **Alert** node: **For 1 hour**, **For 8 hours**, **For 1 day** or **Until I unmute**. It applies at once, for every recipient, and needs permission to manage and activate automations. Choose the bell again to unmute.

## Expected result
The configured recipients are used for subsequent eligible updates. Changing recipients does not resolve the alert itself. Each recipient also sees those alerts in the bell in every page header, whatever their email preferences, and hears a short chime for a new one while the portal is open (they can turn the sound off in the bell). On a phone the same list is **What I was told**, under **More actions** on **Alerts**. Adding someone does not show them earlier alerts.

The panel above the workflows shows this organization's alerts this month and what is left of the billing account's alert allowance; SMS appears too where the platform can send it. An alert counts once, however many people or channels it reaches, and clears do not count. Alerts past the allowance still fire and notify, counted as overage. SMS stops once its allowance is used up. **Settings → Usage** shows the other allowances.

While an automation's alert is muted, nobody gets an email, a push or a bell notification from it. The alert still appears under **Alerts**, and the automation's other actions keep running. An alert that was raised while muted sends nothing when it clears either.

## Troubleshooting
An alert existing does not prove an email or push was delivered. Check whether the automation's alert is muted: its **Alert** node and the list of automations say so. Check enabled settings, selected recipients, and the delivery list on the alert, which shows each email and push with its channel, the devices it reached, and any error. Ask the administrator when mail delivery configuration needs attention. Each recipient chooses for themselves whether alerts also reach their phone; see [Get alerts on your phone](/help/phone-app).

## Related guides
[Review and respond to alerts](/help/alerts) · [Get alerts on your phone](/help/phone-app)
