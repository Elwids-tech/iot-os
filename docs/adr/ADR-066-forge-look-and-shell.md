# ADR-066: The Forge Look and Shell, as an Opt-In Skin First

**Status:** Accepted; the default is amended by [ADR-073](ADR-073-forge-is-the-default-look.md)
**Date:** 2026-12-23
**Amends:** [ADR-012](ADR-012-design-system-and-charts.md) (skins, palettes and the shell)

## Context

The owner reviewed the redesign screen by screen as mock-ups and chose one direction:
a quiet, dense shell with soft grey surfaces, one accent colour for "selected",
and colourful dashboard widgets in rounded cards. Pure black was rejected as too
high in contrast for a default.

The kit already re-values its tokens per skin, and both apps build pages from the
same templates, so most of the look can change without editing pages. The shell is
the part tokens cannot reach: today the sidebar holds search, Help, the Assistant
and the account menu, and the mock-ups move them to the top bar.

## Decision

- Forge is a fourth skin in `@iot-os/ui` (`data-skin="forge"`), not a second kit.
  Pages, templates and components stay the same code in every skin.
- It has its own palettes on two more `<html>` attributes. Dark: **Graphite**
  (default), **Slate**, **Black** (`data-forge-dark`). Light: **Mist** (default),
  **White** (`data-forge-light`). The theme choice (light, dark, system) picks
  between the two. Dusk and Ink stay with the older skins.
- One variable, `--brand`, feeds the selected, focus and primary-action colours and
  the first chart series. A later organization setting re-values it and
  `--panel-radius`; that setting is not part of this decision. Status colours are
  never customizable.
- Density is compact from 768 px: the spacing unit is 3.5 px instead of 4 px, so
  controls are 28 px tall. Phones keep the 4 px unit and their 44 px targets.
- In Forge, from 768 px, `PageHeader` is the top bar and carries search, the count of
  active alerts, a clock, the bell, the Assistant, Help and the account menu; the
  sidebar keeps navigation only. An app passes these through `ShellBarContext`.
  Phones keep the app bar and the sidebar sheet they have today.
- Text keeps 4.5:1 and field borders 3:1 in every palette, even where the mock-ups
  were lower. `packages/ui/src/styles/forge.test.ts` checks the token pairs.
- Console stays the default skin. Making Forge the default, and retiring any older
  skin, is a later decision for the owner after reviewing the built pages.

## Consequences

- Nobody's portal changes until they choose Forge under Appearance.
- While both shells exist, a change to the sidebar or page header must be checked in
  Console and in Forge.
- Compact density scales every spacing utility, so sizes can land on half pixels, and
  a control that was exactly 24 px falls under the minimum target size unless the
  skin corrects it.
- List pages keep today's table until the `DataTable` layout is changed; that work
  follows this one and builds on these tokens.
