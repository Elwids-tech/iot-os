# Data Model: The Phone App

Nothing is stored. No table, column, index or migration is added. This lists what is read and how the
screens' words come from it.

## For you

| Part | From |
| --- | --- |
| Told | `notifications` of type `alert` for the person, by `data.organization_uuid` and `data.alert_uuid`. Kept 90 days |
| Assigned | `automation_alerts.assigned_to` |
| Left out | alerts kept aside by a mute (`suppressed_at`), everything once the person may not view devices |
| `waiting` | of these, `cleared_at` and `acknowledged_at` both empty |

An alert is in at most one place: waiting, or acknowledged and still active, or cleared. Clearing takes it
out of **For you**; it stays under **Cleared**, and what the person was told stays under **What I was
told**.

## Alert reading

| Field | Rule |
| --- | --- |
| `watched` | null unless the alert is an automation's, and its trigger names at least one reading |
| `limit`, `sustained_seconds` | set only when one comparison of one unconverted reading over no window decides the alert |
| `reading` | the newest value of the watched reading, when `limit` is set; null when it never reported |

## Main reading of a device

Chosen by [R7](research.md#r7-the-main-reading).

| The device | The row says |
| --- | --- |
| Offline, or has an open offline alert | **Offline** and since when; no value |
| Reading is good | value and age; in the alert's color when an active alert watches it |
| Reading is stale | value in muted ink, its age in the warning ink |
| Reading is uncertain | value, labelled |
| Source says the value is bad | "No valid reading", and since when |
| Never reported | "No readings yet" |
| Not set up | "Not set up" |
| Readings cannot be read now | the row without a value, and one line over the list |

The order above is the order of precedence, except that "Not set up" comes first of all.

## Tab memory

For each tab: an address with its query, and a scroll position. Held in memory by the shell, for one
organization. Empty at the start, after signing out, after switching organization and after a reload.
It holds no reading, name or alert.
