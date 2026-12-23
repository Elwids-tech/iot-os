# ADR-059: A Trial of the Go Build on a Deployment

**Status:** Superseded by [ADR-065](ADR-065-php-retired.md); the trial ended with the switch
**Date:** 2026-12-16
**Amends:** [ADR-057](ADR-057-laravel-go-api-build.md) (how the switch is reached)

## Context

Spec 041 asks for seven days of the Go build with live devices before the owner decides
the switch (FR-025, SC-007). The release tooling refuses every Go release until that
decision is recorded (FR-006). So the soak could run only on a development stack, which
has no live devices and, as the rehearsal showed, hides faults that a deployment's
settings bring out.

## Decision

- The owner may approve a trial: a `## Trial` section in
  [the switch record](../../specs/041-laravel-go-api/switch-record.md) with who approved
  it, when, and the last day a Go release may be assembled. Every other condition of
  FR-025 must already be met.
- Only a deployment with `API_GO_TRIAL=true` in its environment file takes such a
  release. Every other deployment still refuses it.
- The same commit is deployed on PHP first, so the way back is the release before it,
  and no migration separates the two.
- A trial is not the switch. PHP stays the default, tags still release PHP, and the
  owner's decision (FR-026) still needs the complete record.

## Consequences

The soak sees real devices, people and traffic. Those people sign in again at the start,
and once more if the deployment goes back. If the Go build fails them, the way back is a
deploy of the PHP release of the same commit. After the trial the deployment either goes
back or stays because the switch was decided; `API_GO_TRIAL` is then removed.
