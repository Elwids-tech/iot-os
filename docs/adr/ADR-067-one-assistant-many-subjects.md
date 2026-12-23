# ADR-067: One Assistant, Whose Conversations Cover Many Subjects

**Status:** Proposed
**Date:** 2026-12-23
**Amends:** the "fixed target" rule in [the assistant's safety rules](../features/assistant.md)

## Context

The portal grew four assistants: device profiles, onboarding, automations and usage help.
Each has its own history, and a conversation has one kind and one target for its life. The
rule kept a proposal from landing on the wrong thing. It also means a person must know which
assistant to open, and none knows what another was told. On 2026-12-23 the owner asked for a
single assistant, with onboarding kept as it is.

## Decision

- **A conversation holds subjects.** A subject is one thing worked on: its kind, its target,
  its state and what the model remembers of it. Usage questions, live questions and analysis
  belong to the conversation's general subject.
- **A reply works on one subject**, with that kind's own prompt and tools. The server chooses
  it; the model may switch once in a reply.
- **The target rule moves to the subject.** A subject's target is set once and never changes.
  A proposal belongs to a subject, so applying one cannot touch another.
- **Permissions are the subject's.** They are checked on every reply, tool call and decision.
  Losing access to one subject does not close the conversation.
- A conversation stays private to its creator and in one organization.

## Consequences

- One history and one place to ask. The specialists' prompts and tools stay as they were
  tuned, and a new kind of work is a new subject.
- The server can choose the wrong subject. The cost is one switch, and the reply shows what
  it works on.
- A switch empties the provider's prompt cache, which is why a reply has only one.
- The old columns stay for one release, so an older release can still open conversations.
