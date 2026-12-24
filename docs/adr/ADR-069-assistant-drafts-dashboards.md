# ADR-069: The Portal's Assistant Drafts Dashboards, and the Person Saves Them

**Status:** Proposed
**Date:** 2026-12-24
**Amends:** [ADR-068](ADR-068-readings-to-the-ai-provider.md) and
[ADR-064](ADR-064-agents-save-dashboards.md), for the portal's assistant only

## Context

ADR-068 let the portal's assistant save a dashboard at once, and asked first only when
others could open it. The person met the dashboard after it was saved. The assistant could
also choose no more than a panel's kind, readings and title: asked for colour ranges on a
gauge, it could not set them, and said that it had.

An agent connected from outside has no place to show a dashboard before it exists. The
portal does: it can draw one that is not saved, with its readings.

On 2026-12-24 the owner asked that the assistant may set everything a widget can do, and
that the person sees the whole dashboard as it will look and then approves or discards it.

## Decision

- **Every change is a draft.** The portal's assistant drafts a new dashboard or a change
  (`draft_dashboard`), private or shared alike. The portal shows it with its readings, and
  the person chooses **Save** or **Discard**. Asking for more changes the draft.
- **Saying it in the conversation counts**, for a draft shown with an earlier answer and
  a dashboard nobody else can open. Where others see the change, only the button saves,
  because it names them.
- **The whole editor.** The assistant may set what the panel editor can: kind, readings,
  names, texts, scale, colours, colour ranges, state colours, layout and the period. The server
  builds and checks the document. It refuses a setting the kind of panel does not have,
  and tells the assistant what really differs, so that it can say no more than that.
- **Everything else stays:** who may save, private until shared, a version for each save
  that can be undone, a refused save when the dashboard or who sees it has changed.
- **Agents from outside still save directly** (ADR-064).

## Consequences

- One more click for a dashboard the person wanted as it was. Nothing is ever saved that
  the person has not been able to look at.
- Principle V's exception now covers only agents from outside; the constitution moves to
  2.1.2, wording only.
- A draft holds the whole document until it is decided. After that only what it changed is
  kept with the conversation.
