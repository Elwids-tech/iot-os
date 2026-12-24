# ADR-073: Forge Is the Default Look

**Status:** Accepted
**Date:** 2026-12-24
**Amends:** [ADR-066](ADR-066-forge-look-and-shell.md) (Console was the default until the owner decided)

## Context

ADR-066 added Forge as an opt-in skin and left its default to the owner after the built
pages were reviewed. The shell, the table layout and the Alerts table have shipped since,
and the owner decided on 2026-12-24 to make it the default for everyone.

## Decision

- Forge is what the portal and the admin app show to everyone who has not chosen a skin,
  sign-in pages included. Its default palettes stay Graphite (dark) and Mist (light).
- A skin that a person chose stays: the choice is in their browser, and Console,
  Instrument and Flight Deck are still offered under Appearance. Retiring them is a
  separate decision.
- Corners are named by role, not by size, and Forge draws them as its design does: 2 px on
  a mark, 4 px on every control, 6 px on a box inside a card and on menus, 10 px on a card.
  Lint refuses unnamed sizes ([design system](../dev/design-system.md)).
- The browser's theme colour, the installed app's splash screen and Storybook follow Forge.

## Consequences

- Most people's portal changes at their next load: search, active alerts, the Assistant,
  Help and the account menu move from the sidebar to the top bar.
- Browser tests run in Forge unless a test chooses another skin. A shell change is still
  checked in Console too, for as long as it is offered.
