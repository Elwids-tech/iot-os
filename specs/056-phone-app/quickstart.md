# Quickstart: validating the Phone App

On the rebuilt local stack at 390 × 844, in dark and in light, then on phones. People: a manager and a
viewer in one organization, and a person of another. A simulated device with a temperature reading and a
value that can be set, and an automation that raises an alert above a limit and tells the manager.

Rebuild with `python3 tooling/dev/rebuild_stack.py api portal`
([local setup](../../docs/dev/local-setup.md#rebuild-one-service)).

## Scenarios

| # | Do | Expect |
| --- | --- | --- |
| 1 | Open each tab, go three screens deep in Devices, visit Alerts, return | The same screen at the same place; tapping Devices again opens the list |
| 2 | Open every entry of the menu, as manager and as viewer | What the side menu offers each of them on a computer, nothing missing and nothing more |
| 3 | Push the temperature over the limit | Within 15 s the Alerts tab shows 1 and Home says one thing needs you, with value, limit and chart |
| 4 | Acknowledge from Home; raise again and do it from the list; raise again and do it from the alert | One tap; two, the tab and the check; three, the tab, the row and the button. The number drops. Nothing shows as acknowledged before the API answered |
| 5 | Stop the API for a moment and acknowledge | The row says why it failed, and is still not acknowledged |
| 6 | Assign the alert to the viewer, who was not told | It is in their **For you**, without a button to acknowledge |
| 7 | As the person of the other organization, ask for the first one's alerts and devices in `alert-readings` and `device-readings` | An empty answer |
| 8 | Open Devices with 300 devices | At least eight in sight, each with a reading and its age, or the reason there is none |
| 9 | Stop the runtime, open Devices and Alerts | Both lists open as fast as before; one line says readings cannot be read |
| 10 | On the device: switch, number, choice; cut the device off during one | As on a computer: number waits for **Set**; the cut one says uncertain and is not sent again |
| 11 | Open `/devices/{id}/control` and `/commands` from a bookmark | The controls on the Overview; the commands screen |
| 12 | Open a dashboard with four gauges, a chart and a table, at 390, at 320, at 200% text | Two by two then full width; one column at 200% |
| 13 | **Ask why** on an alert | The assistant over the alert, the question written, nothing sent. Close: the alert |
| 14 | Turn the assistant off, and again as a viewer without dashboards | Four tabs; then three. No **Ask why** |
| 15 | Widen the window past 768 px and compare with `main` | No difference |

## On phones (pilot, iPhone and Android, installed)

| # | Do | Expect |
| --- | --- | --- |
| 16 | With the app closed, tap a push | The alert; the back gesture leads to Alerts, not out of the app |
| 17 | Write to the assistant | The message box stands on the keyboard, and the tab bar is gone until it closes |
| 18 | Turn the phone, lock and unlock it, lose the network | No bar over content, notch or home indicator; the offline notice |
| 19 | Use the largest text size, then VoiceOver and TalkBack through scenario 4 | Everything readable; the tab, its number and the result are spoken |

## Numbers to record

- SC-002, SC-003 and SC-004, measured on the rendered page at 390 × 844.
- SC-006: a throwaway database with 5,000 devices that have latest readings and no history. Devices opened
  20 times on a slowed-down browser (4× CPU, 4G), with and without readings: the middle and the worst.
- SC-010: five people, three tasks each, without help.
- On the pilot: how many devices show a main reading nobody would pick.
