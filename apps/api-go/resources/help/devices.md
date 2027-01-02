---
{
  "slug": "devices",
  "title": "Register and monitor devices",
  "section": "Devices",
  "contexts": [
    "devices",
    "devices.overview",
    "devices.onboarding"
  ],
  "keywords": [
    "device",
    "register",
    "onboard",
    "status",
    "online",
    "offline",
    "last seen",
    "lifecycle",
    "archived",
    "filter",
    "bulk",
    "many devices",
    "gateway health",
    "offline alert",
    "missed check-in",
    "learning",
    "reporting interval",
    "poll interval",
    "offline after",
    "adapter restarting",
    "waiting for first report",
    "add device",
    "connect a device"
  ],
  "required_capabilities": [
    "devices.view"
  ],
  "revision": 13,
  "summary": "A registered device connects a discovered source to a published profile and an organization-owned configuration.",
  "questions": [
    "How do I add a device?",
    "What does offline mean?",
    "Where are my archived devices?",
    "How do I onboard many devices from one gateway at once?",
    "How do I track a gateway’s own health?",
    "Where do I get firmware and connection settings for a device?",
    "Why does a device say it is learning how often it reports?",
    "Why is an adapter device unknown after a redeploy?"
  ],
  "tours": [
    {
      "id": "devices.add",
      "title": "Connect a device",
      "steps": [
        {
          "page": "devices",
          "control": "devices.add",
          "text": "Choose Add device.",
          "done": "visit",
          "required_capabilities": [
            "devices.manage"
          ]
        },
        {
          "page": "devices.onboarding",
          "control": "device.add.source",
          "text": "Choose how the device sends its data. If it already reports through a gateway, choose It’s already sending data.",
          "done": "manual"
        },
        {
          "page": "devices.onboarding",
          "control": "device.add.details",
          "text": "Choose the profile that describes its measurements, and name the device.",
          "done": "manual"
        },
        {
          "page": "devices.onboarding",
          "control": "device.add.continue",
          "text": "Choose Continue.",
          "done": "click"
        },
        {
          "page": "devices.onboarding",
          "control": "device.add.progress",
          "text": "Follow the rest here: the connection settings for the device, a check that it is connected, then Activate.",
          "done": "manual"
        }
      ]
    }
  ]
}
---
## Purpose
A registered device connects a discovered source to a published profile and an organization-owned configuration.

## Before you start
Viewing requires device viewing permission. Registration and editing require device management permission; activation uses a separate permission.

## Steps
1. Open **Devices** and choose **Add device**.
2. Choose how it sends its data: **It speaks Sparkplug B**, **Through a gateway**, manufacturer data where adapters are on, or **It’s already sending data** for a source that is waiting.
3. Choose a published device profile, name the device, and choose **Continue**.
4. Put the connection settings on the device, then check the connection and match its measurements to the profile.
5. Activate, then inspect **Overview**, **Measurements**, and **History**.
6. On **Connectivity**, the **Offline detection** panel shows whether the device is watched for going offline: when the platform last heard from it, when its last reading was taken, how often it usually reports, its polling interval if it is polled, and the offline settings in effect.

On a phone, **Overview** starts with the alert that is open, if any, and the reading that stands for the device, with its chart. The other readings are tiles: tap one for its chart, its thresholds and **Add to dashboard**. What you can change follows under **Controls**. **Data** lists every reading, and the other actions are under **More actions**.

To onboard many sources of one type behind one gateway at once (this needs both device management and activation permission):

1. Open **Connect → Discovery** and filter by the gateway. Search to narrow the sources if needed.
2. Select sources, or choose **Select all N matching** to select every matching source across pages. Sources that already have a device cannot be selected.
3. Choose **Bulk actions**, then **Onboard selected**, pick a published profile, and set the device names, for example `Meter {device_id}`. Check the preview and the match summary: sources missing a metric the profile needs are skipped.
4. Choose **Onboard**. The run panel shows each source's progress. Devices become active once the runtime confirms them.
5. If some sources failed, choose **Retry failed**. Skipped sources need their own setup or a different profile.

A run takes at most 500 sources. Running the same selection again creates no second device for any source.

To track a gateway’s own health, such as its uptime, connection and device counts, add the gateway itself as a device:

1. Open **Devices → Add device** and choose **Through a gateway**.
2. Pick the gateway and tick **The gateway itself** instead of entering a device ID.
3. Use the suggested gateway health profile. If the organization has none, choose **Create gateway health profile** (this needs permission to create and publish profiles); it is created and published with the metrics gateways built with the embedded SDK report.
4. Name the device and continue. Once the gateway is connected, review its metrics and activate as usual.

A gateway’s own metrics can be added as one device only.

For firmware written with the platform’s embedded SDK, a device that connects directly has a **Firmware** group in **Device actions** (this needs connection-management permission). **Download settings** gives the private connection settings to unpack into a firmware starter’s `config/` folder. **Download firmware kit** gives a starter for the device’s profile and a chosen microcontroller with the settings already in place. Starters without credentials come from the profile’s **Firmware** tab. [Read the firmware guide](/help/firmware).

While adding a device that connects directly, the connection step offers **I’m writing the firmware**. Choose it, pick the microcontroller or platform, then choose **Download starter** for a starter for the device’s profile. With connection-management permission, **Download firmware kit** gives the starter with this device’s settings in place. **Download setup bundle** works as before.

For a gateway, open it from **Gateways** and choose **Firmware** (or **Firmware** in the gateway’s row menu):

1. Keep the preselected gateway health profile, or choose another. Without a published `gateway-health` profile, the SDK’s default health metrics are used.
2. Check the device types, one published profile for each kind of device the gateway reads, up to 8. With nothing saved yet, the profiles of the devices already behind the gateway are suggested.
3. Choose the microcontroller or platform, then **Download starter**.
4. With connection-management permission, **Download settings** gives the gateway’s private settings and **Download full kit** gives the starter with them in place. Your choices are saved on the gateway for the next person who opens it.

## Expected result
The directory shows one status per device, from its lifecycle, configuration and presence. The device workspace provides applied configuration and latest data.

The tabs above the list show **All**, **Online**, **Offline** and **Needs setup** devices, each with its count. **Filters** narrows the list by the other statuses, place, lifecycle and profile. **Group by** gathers the rows of the page by status, profile, gateway or place; a group's box selects its devices. Archived devices are hidden by default; the list footer says how many, and **Show** (or Lifecycle **All**) includes them.

While an offline alert is open for a device, the list and the device page show it as **Offline** with the cause, such as “missed check-in” or “offline because gateway *name* is offline”, even if its connection still looks online. The **Offline alert** status filter lists only those devices. [Read the alerts guide](/help/alerts#offline-alerts).

The **Offline detection** panel’s state says how the device is being judged:

- **Waiting for first report**: nothing has arrived since monitoring started, so it is never alerted.
- **Learning how often it reports**: fewer than three reports so far (messages sent together, a few seconds apart, count as one); only a death certificate counts until the third.
- **Monitored**, **Going offline** (within its grace period), **Offline**, or **Coming back**.
- **Offline since before monitoring started**: it was already silent when monitoring began; it is watched again from its next report.
- **Adapter restarting**, **Adapter paused** or **Paused by the platform**: the platform cannot hear it for a reason of its own, so silence is not counted.

## Offline settings
A device’s offline settings come from its profile, and the profile’s from the platform’s defaults. Someone who may manage devices changes them, and they take effect when saved, without publishing the profile or activating the device.

1. For every device of a profile, open the profile’s **Offline alerts** tab. For one device, open its **Connectivity** tab and choose **Change settings**.
2. Change what you need and leave the rest as it is:
   - **Offline alerts**: on or off.
   - **Connection**: **Stays connected** counts a lost connection as offline. **Connects to report** is for a device that disconnects between readings, so only silence counts.
   - **Offline after**: how long the device may be silent. **Automatic** learns it from how often the device reports.
   - **Grace period**: how long the device must stay offline before an alert opens.
   - **Severity**: critical, warning, or info.
3. Save.

If **Offline after** is shorter than the time a device goes between reports, the page says **Offline after is too short** and offers a time that fits. A device cannot go back to **Automatic** while its profile sets a time.

During planned work, mute the alerts instead of turning them off: open the device’s **⋯** menu and choose **Mute offline alerts…**. [Read the alerts guide](/help/alerts#mute-offline-alerts).

## Troubleshooting
Presence and lifecycle answer different questions: a registered or active device may currently be offline. Check **Last seen**, its gateway connection, and the applied configuration. Registration does not automatically activate every draft.

Devices fed by an adapter (a vendor broker, a webhook, or a vendor service the adapter polls) never send their own disconnect, so they are judged by silence alone and always count as connecting only to report. Only a new reading counts as hearing from them: when the adapter restarts it announces its devices again, which neither keeps a silent device online nor moves its **Last seen**. While the adapter is redeployed (activating a device through it does that), restarted or paused, its devices show unknown with the reason, and that time does not count as silence.

A polled device’s readings arrive together, once per poll, up to one polling interval after they were taken, so **Last seen** can be minutes behind while the device is healthy. Its **Offline after** includes the polling interval for that reason. An hourly device through an hourly poll is offline after about 4 hours, a daily one after about 3 days.

## Related guides
[Read the related guide](/help/device-configuration)
