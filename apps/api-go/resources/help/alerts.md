---
{
  "slug": "alerts",
  "title": "Review and respond to alerts",
  "section": "Alerts",
  "contexts": [
    "alerts",
    "alerts.detail",
    "alerts.events",
    "alerts.preferences"
  ],
  "keywords": [
    "alert",
    "active",
    "cleared",
    "acknowledge",
    "bulk acknowledge",
    "repeats",
    "occurrence",
    "assignee",
    "assign",
    "comment",
    "condition",
    "event log",
    "email preferences",
    "my notifications",
    "notification",
    "bell",
    "sound",
    "chime",
    "unread",
    "offline",
    "device offline",
    "gateway offline",
    "missed check-in",
    "death certificate",
    "offline after",
    "mute offline alerts",
    "maintenance",
    "kind",
    "add an alert",
    "create alert",
    "threshold"
  ],
  "required_capabilities": [
    "devices.view"
  ],
  "revision": 11,
  "summary": "**Alerts** records live conditions and the team’s response, including acknowledgment, assignment, and comments. It lists automation alerts and the offline alerts the platform raises by itself. Its Event log tab and **My notifications** replace the notification center.",
  "questions": [
    "How do I add an alert?",
    "Does acknowledging an alert clear it?",
    "How do I assign an alert to a colleague?",
    "How do I acknowledge repeated alerts at once?",
    "Why did the alert bell not play a sound?",
    "Why did a device offline alert open?",
    "Why did nobody get an email for an offline alert?",
    "How do I mute offline alerts during maintenance?"
  ],
  "tours": [
    {
      "id": "alerts.add",
      "title": "Add an alert",
      "steps": [
        {
          "page": "automation",
          "control": "automation.new",
          "text": "Choose New automation. An automation raises the alert.",
          "done": "visit",
          "required_capabilities": [
            "workflows.manage"
          ]
        },
        {
          "page": "automation.editor",
          "control": "automation.nodes",
          "text": "Add Device parameter, Compare and Alert, and connect them in that order. Select each one to choose the device, the limit and the alert’s title.",
          "done": "manual"
        },
        {
          "page": "automation.editor",
          "control": "automation.save",
          "text": "Save the draft. Nothing runs yet.",
          "done": "click"
        },
        {
          "page": "automation.editor",
          "control": "automation.activate",
          "text": "Try it on the Simulation tab first if you like. Then choose Activate, check the review and confirm.",
          "done": "click"
        }
      ]
    }
  ]
}
---
## Purpose
**Alerts** records live conditions and the team’s response, including acknowledgment, assignment, and comments. It lists alerts raised by automations and **offline alerts**, which the platform raises by itself when a device or gateway stops reporting, with no automation to build. The **Event log** tab lists workflow, offline, service monitoring, and host watchdog events, and **My notifications** (in your user menu) controls which of them reach your inbox and your phone.

## Before you start
Viewing requires device viewing permission. Response actions require their respective device management capabilities. An alert that notified you is the exception: you can acknowledge it with viewing permission alone. My notifications are personal and apply across your organizations.

On a phone, **Alerts** opens on **For you**: the active alerts you were told about or are assigned. With none, it opens on **All active**. Each row says why, such as the newest value and its limit; tap its check to acknowledge it. Search and filters are icons at the top, and **More actions** has **What I was told** (the bell’s list, its sound and **Mark all read**), the **Event log**, **Select** and sorting.

## Steps
1. Open **Alerts**. The tabs show **Active** alerts first; choose **Cleared** or **All** for history. Search by alert, device, gateway, or place, sort by when an alert was activated, and choose **Filters** to narrow the list by acknowledgment, kind (**Automation**, **Device offline**, **Gateway offline**), device, place, workflow, or alerts assigned to you. **Group by** gathers the rows under headings, such as one for each place. An automation’s alert belongs to every device whose readings it checks, so filtering by any of those devices finds it; a device the automation only sends commands to is not one of them.
2. Repeats of one workflow on one device share a row, and **Repeats** counts them. In **Filters**, choose **Individual** to list every occurrence.
3. Select an alert to open its details over the list: its source, timestamps, evidence, current condition, and the other occurrences of its source. The arrows (or the **J** and **K** keys) step to the next and previous alert, and **Close** returns to the same place in the list. On a phone the details fill the screen.
4. Acknowledge it when you have seen it and assign a responsible member where appropriate. To acknowledge several at once, tick them and choose **Acknowledge selected**, or use **Acknowledge all cleared** in an alert’s occurrences.
5. Add a comment with your findings.
6. Continue checking the condition until the source reports it cleared.
7. The bell beside **Assistant** and **Help** counts the alerts you were notified about as a recipient. Open it to see them, select one to open its alert, choose **Acknowledge** on one that nobody has answered, or choose **Mark all read**. Opening an alert from anywhere also marks it read.

To add an alert of your own, build an automation that raises it (this needs permission to manage automations):

1. Open **Automations** and choose **New automation**.
2. Under **Nodes**, add **Device parameter**, **Compare** and **Alert**, and connect them in that order. Select each one to choose the device and its measurement, the limit, and the alert’s title.
3. Choose **Save**. The draft does not run yet; the **Simulation** tab tries it with readings you type.
4. Choose **Activate**, check the review, and confirm.
5. Choose who is told in the [notification settings](/help/alert-notifications).

Or describe the alert to the **Assistant**, which prepares the automation for your review.

## Offline alerts
Every active device is watched for going offline. An offline alert opens after the device has been offline for its grace period without a break, and clears by itself once it has been back as long. The grace period is 2 minutes unless it is set, and a device that drops and returns within it raises no alert.

- **Death certificate**: the device announced that it was going offline.
- **Missed check-in**: the device has been silent for longer than its **Offline after**. The alert shows when the platform last heard from it and, for a device whose readings carry their own time, when its last reading was taken.
- **Gateway offline**: one alert for a gateway lists every device behind it, instead of one alert per device. When the gateway returns, a device that still does not report gets its own alert once its own Offline after has passed.

**Offline after** is automatic unless the device or its profile sets it: three times how often the device usually reports, plus the polling interval for a device whose readings are fetched from a vendor’s service, at least 15 minutes and at most 7 days. A device reporting every 2 minutes through a 5-minute poll is offline after 15 minutes; one reporting once a day, after 3 days. Messages a device sends together, a few seconds apart, count as one report, so a sensor that sends two messages every two hours reports every two hours. Until a device has sent three reports it is still learning and is judged only by a death certificate. The alert shows the threshold it used and the intervals it came from.

Platform maintenance never raises an offline alert: restarts, deploys, a lost broker connection, and an adapter being redeployed, restarted or paused show the device as unknown instead, and the time the platform could not hear it does not count as silence. Deactivating a device ends its open alert with the reason instead of clearing it.

To change when a device counts as offline, how long an alert waits, or its severity, or to turn its offline alerts off, open the profile’s **Offline alerts** tab, or the device’s **Connectivity** tab for one device. [Read the devices guide](/help/devices#offline-settings).

Offline alerts send nothing yet: no email and no bell notification. They appear on this page, in the sidebar’s **Alerts** count, in the Event log, on the device page, and in the device list.

## Mute offline alerts
Mute offline alerts before planned work, so that it opens nothing in the inbox. This needs permission to manage devices.

1. Open the device, gateway, or place, open its **⋯** menu, and choose **Mute offline alerts…**. For every device of a profile, open the profile’s **Offline alerts** tab and choose **Mute…**.
2. Choose how long: 1 hour, 8 hours, 1 day, or **Until a date and time**, at most 30 days ahead.
3. Give a reason if it helps others, and choose **Mute**.

A gateway’s mute covers the devices behind it, and a place’s covers every device in it and below it. An alert that opens meanwhile is kept out of the inbox, the counts, and the Event log; choose **Filters**, then **Muted**, to see it. When the mute ends, an alert that is still open appears. An alert that was open before the mute stays in the inbox, and automations keep running.

The mutes in effect are listed at the top of **Alerts**, with who set each one, why, and until when. Choose **End mute** there or on the muted page to end one early.

## Expected result
Acknowledgment records that someone saw the alert; assignment records responsibility. Neither automatically clears its underlying condition. Acknowledging in bulk skips alerts that are already acknowledged.

## Troubleshooting
If an alert remains active after acknowledgment, inspect the latest condition evidence. Notification delivery is separate from the alert record. Check **My notifications** and the workflow’s notification settings when recipients do not receive an update.

Offline alerts are not sent to anyone yet, so check this page or the device list for them. Offline alerts watch the device as a whole: one value going quiet while the device keeps reporting, or an automation action on silence, needs an automation’s **No data** condition, which is not available yet. An automation’s freshness setting is separate from Offline after; see [the conditions guide](/help/automation-conditions).

The bell lists only alerts of automations that name you as a recipient. A new alert plays a short chime while the portal is open, but only after you have clicked or typed in the page once, and only when **Sound for new alerts in this browser** is on in the bell. A tab in the background checks about once a minute, so its chime can be late.

## Related guides
[Configure notification recipients](/help/alert-notifications) · [Get alerts on your phone](/help/phone-app)
