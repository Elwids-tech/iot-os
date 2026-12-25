# ADR-074: Thresholds on Parameters Raise Alerts

**Status:** Proposed
**Date:** 2026-12-24
**Amends:** [ADR-058](ADR-058-retire-profile-alarm-templates.md) (alerting on every device of
a type was to be built on the automation engine)
**Spec:** [048](../../specs/048-parameter-thresholds/spec.md)

## Context

Dashboard thresholds colour readings and alert nobody, and each panel holds its own.
Automations alert, but each is a graph for particular devices, holds one alert that is always
a warning, and has to be switched on for the organization. The owner wants a reading's ranges
set once, shown on dashboards and alerting on their own.

ADR-058 retired profile alarm templates, which nothing evaluated, and said that alerting per
type belongs in automations so that there is one alert system. Compiling thresholds into one
automation per device and reading would not give a single alert that changes level.

## Decision

- An organization sets thresholds on a profile's parameter, or on one device, outside the
  published profile. They have their own permission and take effect when saved.
- The API sends each device what to watch, with a revision; the runtime acknowledges it and
  evaluates it with its own reader of committed telemetry.
- One alert per device, reading and side (per period for counters) changes level and clears at
  normal. It is a new kind in the alerts that exist: one inbox, one allowance, one way of
  telling people.
- Automations are unchanged and remain the way to act on several readings, windows,
  calculations or commands.
- The assistant proposes thresholds and a person saves them.
- Each range or state has its own name and colour. Its level is one of normal, warning and
  critical, the severities alerting already uses. The editor is a table that follows
  Grafana's thresholds and value mappings; its presets set all three, a free colour counts as normal,
  and the level is asked for on its own only where a range can alert.
  There is no organization-wide list of levels.

## Consequences

- There are two ways to alert. There is still one alert system: one table, inbox and delivery.
  The portal and help have to say which to use.
- A reading can have a threshold and an automation, and then alerts twice.
- Alerting can change without a publish or an activation; the revision, the applied status and
  the activity log are what show it.
- The runtime reads committed telemetry twice and keeps timers and counter totals.
- Offline alerts stay as they are. Their recipients can later use the same delivery core.
