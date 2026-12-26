# Implementation Plan: State Board and Wall

**Spec**: [spec.md](spec.md) | **Date**: 2026-12-25

## Summary

Two layouts of the State history panel, drawn from one new read of up to 30 readings. What the
words and shares mean is in [ADR-077](../../docs/adr/ADR-077-states-on-a-board.md).

## Technical Context

Go runtime, Go API, the portal and `packages/ui` (React). No migration, dependency or service.
One new operation in the public API and one internal one.

## Constitution Check

| Principle | Result |
| --- | --- |
| I. Control plane owns intent | Pass: settings are in the dashboard, usual meanings in the profile |
| II. Immutable versions | Pass: nothing published changes |
| III. Tenant isolation | Pass: devices are looked up in the caller's organization, and the runtime checks it again |
| IV. Contracts first | Pass: the operation is in OpenAPI; suggestions and sizes are pinned for both languages |
| VI. Show uncertainty | Pass: unknown is a state of its own, dated, and left out of every sum |
| VIII. One design system | Pass: kit components with stories, on the kit's tokens |
| IX. Verified where it runs | Tests and a browser on mocked answers; the running stack after review |

## Design

- **Runtime** `POST /internal/measurements/states`: the run of equal values each reading is in,
  its beginning up to seven days before the period, and the timeline. Four are read at a time.
- **API** `POST measurements/states`: finds the devices and what counts as running, cuts calendar
  periods, turns values into the three states and adds up the times.
- **Config**: `layout`, `order`, `text_size` and `period`; `running_values` and `state_labels`
  per source. The usual choice is always the absent key, and a layout drops what it does not have.
- **Portal**: `stateBoard.ts` words and orders the answer without React; `StateBoardPanel.tsx`
  asks for it; `state-board.tsx` in the kit draws it.
- **Sizes** are in `packages/ui/src/lib/state-board.ts`. A wall's are drawn for a third of a
  1920 × 1080 screen and scaled to the box it has. When tiles would be too small it scrolls.
- **Refresh** is at most every 10 seconds, and slower for long periods. A wall asks for the last
  hour only, because it shows no period.

**Turned down**: a panel type of its own (State history already means this, and its panels can
change layout without losing their readings); one request per reading (30 of them, each reading
history); calculating shares in the browser (from a timeline that can be coarser than the
readings); `ROWS_TEXT` for the sizes (it has two sizes for figures side by side, and a wall
scales).

## Delivery

One pull request with this spec. The runtime has to be released with the API and the portal, or
before them.
