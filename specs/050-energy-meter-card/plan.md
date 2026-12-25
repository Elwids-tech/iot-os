# Implementation Plan: Energy Meter Card

**Spec**: [spec.md](spec.md) | **Date**: 2026-12-25

## Summary

Marks in the profile say what each reading is of its device
([ADR-076](../../docs/adr/ADR-076-profiles-mark-totals-and-groups.md)). A preset of the Stat
panel is data that picks readings by those marks and words what they say. One rows layout
draws presets and the rows a person fills.

## Technical Context

Go API, the portal and `packages/ui` (React). No new dependency, service, endpoint or
migration: the panel's settings and the marks are keys in documents that exist.

## Constitution Check

| Principle | Result |
| --- | --- |
| I. Control plane owns intent | Pass: marks are in the profile, the preset in the dashboard |
| II. Immutable versions | Pass: marks reach a device only with a published version |
| III. Tenant isolation | Pass: the readings, history and usage requests that exist |
| IV. Contracts first | Pass: suggestions and sizes are pinned for both languages in `panel-suggestions.fixture.json` |
| VI. Show uncertainty | Pass: old readings are dated and faded, unknown values are dashes |
| VIII. One design system | Pass: a kit component with a story, on the kit's tokens |
| IX. Verified where it runs | Tests and a browser on mocked answers; a real meter after the pilot's profile is marked |

## Design

- **Marks**: `display_config.group` (a short name) and `display_config.role: "total"`. Saving
  a parameter refuses both at once. The unit's quantity and the kind say what is measured.
- **Config**: `layout` (absent is tiles), `rows` (label and bar for each), `preset`,
  `compare_limit` (absent is the preset's own, 0 is off), `row` per source. A preset takes
  the place of layout and rows and is for one device.
- **A preset** is an entry in `apps/portal/src/dashboards/presets.ts` (readings, words,
  limits, size) and in `apps/api-go/domain/dashboards/presets.go` (readings, for validation,
  suggestions and the assistant).
- **What the card says** is decided in `presetCard.ts` and `compare.ts`, without React, and
  drawn by `packages/ui/src/components/rows-card.tsx`, which knows no kind of device.
- **Since when** comes from the history of the first row over the last 24 hours, asked
  for only while a phase is uneven or missing, or there is no load.
- **Limits**: zero is under 0.1 A, load is 1 A or more, the average compared is 2 A or more,
  the time is 10 minutes. They are part of the preset; only the percentage is a setting.
- **The assistant** gets the same settings in its panel schema; the server fills in the
  marked readings.

**Turned down**: a panel type of its own (every preset would add one to the API, the picker
and the assistant); guessing phases from names; storing which reading is which in each panel
(every panel would need setting up, and could be wrong on its own); marks named after the
readings of a meter, such as `current_l1` (every kind of device would add its own); an editor
for presets (nobody needs one yet).

## Delivery

One pull request with this spec.
