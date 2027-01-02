---
{
  "slug": "dashboards",
  "title": "Build and use dashboards",
  "section": "Dashboards",
  "contexts": [
    "dashboards",
    "dashboards.workspace",
    "dashboards.library",
    "dashboards.panel"
  ],
  "keywords": [
    "dashboard",
    "chart",
    "panel",
    "widget",
    "layout",
    "time range",
    "save",
    "graph",
    "display",
    "energy meter",
    "state board",
    "machines running",
    "tv",
    "phase",
    "kVA"
  ],
  "required_capabilities": [
    "devices.view"
  ],
  "revision": 9,
  "summary": "Dashboards combine device readings, history, location, controls, and workflow information in one view.",
  "questions": [
    "How do I add a chart to a dashboard?",
    "What is the dashed line labelled with an automation on my chart?",
    "Why is my graph empty?",
    "How do I share a dashboard?",
    "How do I show an energy meter?",
    "How do I see which machines are running?"
  ],
  "tours": [
    {
      "id": "dashboards.share",
      "title": "Share a dashboard",
      "steps": [
        {
          "page": "dashboards.workspace",
          "control": "dashboard.share",
          "text": "Choose Share.",
          "done": "click",
          "required_capabilities": [
            "dashboards.share"
          ]
        },
        {
          "page": "dashboards.workspace",
          "control": "dashboard.share.access",
          "text": "Choose who can open it: everyone in the organization, or only the people and roles you add.",
          "done": "manual"
        },
        {
          "page": "dashboards.workspace",
          "control": "dashboard.share.people",
          "text": "Add a person or a role, and say whether they may view or edit it.",
          "done": "manual"
        },
        {
          "page": "dashboards.workspace",
          "control": "dashboard.share.save",
          "text": "Save the sharing.",
          "done": "click"
        }
      ]
    }
  ]
}
---
## Purpose
Dashboards combine device readings, history, location, controls, and workflow information in one view.

## Before you start
You need permission to view dashboards. Making one needs permission to create dashboards. Changing one needs edit access to it, and sharing it is for the person who made it and for people who manage dashboards.

## Steps
1. Open **Dashboards** and choose a dashboard or create one.
2. Enter edit mode and choose **Add panel**. Select a panel type, then its devices and parameters.
3. Arrange and resize panels. Use **Time range** at the top of the dashboard to choose the period for historical panels.
4. To lead people to other dashboards, open a panel's **…** menu and choose **Link dashboards…**. Find them by name or by their place in the hierarchy. The names stand at the right of the panel's footer, and each person sees only those they can open.
5. Choose **Save** to keep dashboard changes.
6. Return to viewing mode to monitor data. Use the dashboard library for reusable dashboards and panels.
7. Choose **Share** to let other people open it. Choose who can open it, add people or roles with view or edit access, and save.

On a phone, starred dashboards come first in the list, and gauges and single figures stand two to a row. **Time range** opens every time control, and **Share** and the other actions are under **More actions**. Editing needs a larger screen.

## Energy meter card
For a meter whose device profile marks its readings, **Add panel** offers **Energy meter** first. The card shows the energy used today, counted from midnight at the meter's site, then the current and voltage of each phase side by side, the apparent power now and the energy used this month. The meter's own running total is in small print. A meter with one phase has one column, and what a meter does not measure is left out.

- **Uneven phases** are named when one phase differs from the average of all of them by 10% or more for at least 10 minutes. Change the limit in the panel editor, or turn off **Say when phases are uneven** for a meter with single-phase loads. Very small currents are not compared.
- **L2 has no current** means that one phase reads zero while the others carry load. It is always shown.
- **No load** means the meter reports and all its currents are zero.
- When the meter is offline its last readings are faded with their date, and today is a dash: the use is not known.
- **kVA** is apparent power, volts times amps. It is not kW, which also needs the power factor.
- If the card says **Phases are not marked**, open the device profile, set **Stands for** on its current, voltage and energy parameters, publish it, and put the new version on the device.

## Readings in rows
Rows are for any readings that belong together, from one device or several. Edit a Status panel and choose **Rows** under **Layout**. Start new rows in the list of readings, up to 8 rows of 8. A row can have a name, and **Bars** under its values that compare the readings with the same unit.

## Machines on a board or a wall
Choose several on/off readings, or readings with named states, and **Add panel** offers **State board** first. It has one row for each: its state, for how long, a strip of the period, and the share of the time it ran. Those that are not running are at the top, the longest first. For a TV, choose **Wall** under **Layout**: large tiles that keep their places. With the wall as the dashboard's only panel, **Kiosk** fills the screen with it.

- **What counts as running** is on, or the states the device profile marks as good. Change it for a reading in the panel editor under **States**, where you can also name the states, such as Open and Shut. The button there copies this to the other readings with the same states.
- **Names** are the devices' own, or the readings' where one device has several. To use a shorter one, write it under **Display label** in the panel editor. Two readings cannot have the same name, so a label that repeats another is not used. Point at a name to see its device.
- **No data** means that a device is offline or its last reading is too old. It is neither running nor idle: it is left out of the count, and its last time is shown.
- **The percentage** is of the time with data. Hatched time has none and is left out.
- **Over** before a time means that it has been so for longer than the platform looked back.
- **Not updating** means that no new answers come. The times then stand still.
- A board follows the dashboard's time range, or today, the last 7 days or this month under **Period**. A wall always shows what is so now.
- Up to 30 readings fit on one board or wall.

## Alert limits on charts
A time series panel draws the value at which a running automation raises an alert on the reading it shows, labelled with the automation’s name, for example “Pump safety > 25 °C”. The line comes from the automation, so it moves when the automation is changed and activated, and goes when the automation is turned off. It is separate from the panel’s **Thresholds**, which only colour the panel.

- The label and the **Alert limits** list under the chart say how the reading is checked: an average, minimum or maximum over a time window, how long the condition must hold, and whether other conditions also have to be met.
- An automation that turns on above one value and off below another draws both, and marks the lower one as the value that clears the alert.
- A limit that cannot be shown exactly on the reading’s own scale is left out, for example when the automation does arithmetic on the reading or compares two readings with each other.
- A limit outside the values on the chart is listed as above or below the chart; the scale is not stretched to reach it.
- A suspended automation is listed as suspended and not checking, with no line.
- At most 8 lines are drawn on one chart; the list names every limit.
- To hide them on one panel, edit the panel and turn off **Show alert limits** under **Display**.

## Thresholds that follow a reading
Thresholds can be set once for a reading instead of on every panel. Open a device profile, choose **Thresholds** and pick the reading. **Base** covers the lowest values. **Add threshold** adds a row with the value it starts at and a name; the highest is listed first, and a low limit, negative or not, is simply a row near the bottom. Click a row's colour to choose **Normal**, **Warning**, **Critical** or any other colour. For an on/off or choice reading, give each value the device sends a name and a colour. Then save. A device that needs different values gets them from its **Overview**. Setting thresholds needs permission to manage them.

A new panel of a reading with thresholds follows them. In the panel editor, **From the reading** keeps the panel in step with them and lets you change the colour of a range on this panel only; **Own colours only** gives the panel ranges of its own. **Edit thresholds** changes the reading’s thresholds without leaving the editor. To make ranges you drew on a panel the reading’s, choose **Use for this reading** under them (**Replace the reading’s thresholds** where it already has some), pick every device of the profile or only this one, and confirm: it saves at once, even if you then leave the dashboard unsaved. A threshold does not raise an alert yet; an automation does.

## Expected result
The saved dashboard reopens with its configured panels. Viewing-time changes and saved viewing defaults are different; save defaults when you want them retained.

## Troubleshooting
If a chart shows “Alert limits are unavailable”, the limits could not be loaded; the readings are still current, and the limits return by themselves. An automation’s limit that is missing may be one that cannot be shown on the reading’s own scale, or the automation may not be running.

An empty historical chart may mean the selected time range contains no stored readings. Check the device configuration, parameter, and time range. Unsaved layout or panel changes need **Save**.

## Related guides
[Read the related guide](/help/device-history)
