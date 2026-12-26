# ADR-077: What Counts as Running, and Time Without Data

**Status:** Proposed
**Date:** 2026-12-25
**Spec:** [051](../../specs/051-state-board/spec.md)

## Context

A board that says "5 of 8 running" and "running 80% of the time" makes three claims a reading
does not carry by itself. Sensors differ: one is on while a machine runs, another while its
door is open or its alarm is quiet, and an enum has several values. A device goes silent, and
its last value stays in the store. And a period can have hours without any reading.

## Decision

- **Running is a setting with a usual answer.** A boolean runs when it is on. An enum runs in
  the values whose display state the profile gives the tone `good`. A panel can say otherwise
  for each reading (`running_values`). Nothing is inferred from the name of a reading or a
  state. An enum without good states is refused until someone chooses.
- **Every other known value is "not running"**, whatever it is called. There are three states
  in all: running, not running, unknown.
- **Unknown is never one of the other two.** The state now is unknown when the platform's
  existing rule for latest values calls the value too old: the device is offline or
  incompatible, the value came before the activation, or it is older than the parameter's
  `reporting.stale_after_seconds`. Unknown readings are not in "5 of 8", and are counted as
  not reporting.
- **A share is of the time with data**: running ÷ (running + not running). Time without data is
  drawn, hatched, and left out of the sum. The panel says so whenever there is some. Without
  any known time there is no share, not 0%.
- **The server calculates, once for the panel.** `POST measurements/states` takes up to 30
  readings and one period. The portal words and orders the answer; it adds nothing up.
- **Words come from the profile, then the panel.** `state_labels` of a panel fills in names
  the profile leaves out and never replaces one, so a state has one name everywhere.
- **Colours say the state, not the profile's tone**: green runs, amber does not. Red stays for
  alerts. A panel's own `state_colors` still wins. Full, half and hatched shapes say the same
  without colour.

## Consequences

- One board works for machines, pumps, doors and valves. "Running" is replaced by the word all
  readings share, such as "open".
- Two people can read one share differently: a machine that was silent all night can show
  100% for the hour it reported. The hatched strip beside it is what tells them.
- Silence in the past is visible only where the parameter says how often it reports
  (`stale_after_seconds`). Without that, a value holds until the next one.
- A target or "idle time left" would need a decision on what unknown time counts as. This one
  does not make it. A shift schedule would be another `period`.
