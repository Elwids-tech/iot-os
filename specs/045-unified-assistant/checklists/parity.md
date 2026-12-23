# Parity: Four Assistants to One (Spec 045)

What the four assistants did before pull request 4, and what shows that the one assistant
still does it (SC-001). **e2e** is a mocked browser test in `apps/portal/e2e`, **Go** a test in
`apps/api-go/tests/feature`, **unit** a test in `apps/portal/src`, and **live** a step of the
[quickstart](../quickstart.md) on the rebuilt stack. An unticked row was not shown yet and
blocks the release.

## Every assistant

- [x] A reply appears as it is written, and can be stopped: e2e `assistant` (a draft and a reply being written); Go `assistant_general_replies`, `kept_replies`
- [x] A message written during a reply waits and is sent after it: e2e `adapters` (a message written while the assistant answers)
- [x] An unsent draft survives closing the panel and changing page: e2e `assistant`, `help`
- [x] Changing organization clears it: e2e `help` (all sections offer Help)
- [x] Conversations are listed, opened and deleted: e2e `assistant` (a page of its own). New: search, renaming, and a name from the first question (Go `assistant_switching`)
- [x] Off on the server: old conversations can be read, nothing can be sent, guides work: e2e `assistant` (switched off), `help` (mobile), `assistant-firmware`
- [x] Work the person may not do is not offered: e2e `assistant`; unit `suggestions`; Go `assistant_subjects` (settings of every kind)
- [x] The provider is named beside the message box, with the conversation's cost: read in the code of `Composer.tsx`; screenshot pass
- [x] Escape closes an open picker, not the panel: e2e `adapters` (optional questions)
- [x] Fits a phone, with no accessibility violations: e2e `assistant`, `help`

## Usage help

- [x] Answers cite approved guides and open them at the heading: e2e `help` (contextual guidance); Go `assistant_general_replies`
- [x] The page is sent as its key only, never what is typed on it: e2e `help`
- [x] The guide's own questions are offered: e2e `help` (suggests work for the page)
- [x] This page, All guides, search and support links: e2e `help`, `support`

## Device onboarding

- [x] Starts from Add device, and continues on an adapter's page: e2e `adapters` (continues an adapter's conversation)
- [x] Questions with choices, optional ones never block: e2e `adapters` (optional questions)
- [x] A proposed adapter is created from its card and its page opens beside the same conversation: e2e `adapters` (applying a proposal and activating)
- [x] A change is reviewed beside the current draft, then applied: e2e `adapters` (continues an adapter's conversation)
- [x] The suggested next step opens its tab: the same test
- [x] A detected device is activated from the conversation: e2e `adapters` (applying a proposal and activating)
- [x] A profile it drafted is published after its checks, and setup goes on: e2e `adapters` (publishes the profile it drafted)
- [x] A firmware starter is offered and downloaded: e2e `assistant-firmware`
- [x] A question about something else in between changes none of it: Go `assistant_switching` (onboarding waits). New
- [x] The adapter's setup steps stand beside the conversation: e2e `assistant`. New

## Device profiles

- [x] Sections are reviewed, edited, saved or dismissed: Go `assistant_proposals`; unit `state`
- [x] The profile of the page is what it works on: unit `work` (the page's item), Go `assistant_switching` (chooses what it is about)
- [x] Files are attached, listed and selected for a message: Go `kept_sources`

## Automations

- [x] The open editor's unsaved draft goes with the message, and can be left out: e2e `assistant` (a proposed automation), `help`
- [x] Using a proposal changes the draft only: e2e `assistant` (a proposed automation)
- [x] A proposal for a draft that changed since cannot be used: unit `work` (draftMoved)
- [x] A proposal made on another page opens in the editor. New: e2e `assistant`
- [x] A recorded run is explained with references that open its steps: unit `execution-evidence`; Go `assistant_evidence`

## Captured samples

- [x] A question about a sample is answered from its decoded values, never its bytes: e2e `telemetry`; Go `assistant_evidence`
- [x] It is answered with usage help switched off: Go `assistant_general_replies` (when help is off)
- [x] Changed on purpose: the answer is text in the conversation. The separate "suggested review" with a link to the device's configuration is gone

## On the rebuilt stack

- [x] Quickstart 1, one conversation over three kinds (2026-12-23: a question, onboarding and an automation; the automation asked which device, as none reports temperature)
- [ ] Quickstart 2, onboarding from a vendor API, a webhook, Sparkplug B and OPC UA. Seen so far (2026-12-23): a webhook up to its adapter draft, whose proposal applied after two unrelated questions
- [x] Quickstart 3, full page and docked during a real reply (2026-12-23: the draft and the reply being written survived docking, another page and going back)
- [ ] Quickstart 4, conversations from before
- [ ] Quickstart 5, the assistant switched off
- [x] Every screen looked at in light, dark and phone width (2026-12-23)
