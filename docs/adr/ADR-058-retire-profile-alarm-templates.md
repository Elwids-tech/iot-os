# ADR-058: Profile Alarm Templates Are Retired

**Status:** Accepted
**Date:** 2026-12-13
**Relates to:** [ADR-057](ADR-057-laravel-go-api-build.md) (the Go port no longer
carries them)

## Context

A device profile could hold alarm templates: a code, a name, a type such as
`staleness` or `threshold`, a severity, a condition and the parameters it watched.
Publishing copied them into the version's definition, and devices carried that
definition. Nothing ever read them. The runtime, the automation engine, the alert
paths and the firmware SDK have no code for them; the studio said so in small print
("suggestions that travel with the profile").

Real alerts come from automations (their alert node, with recipients, the bell,
mail, push and history) and from the offline checks of spec 018. Making templates
fire on their own would be a second alert system with its own rules and history.
Keeping them as inert data costs a studio section, three API operations, compiler
and copier code, validation, assistant knowledge and, for spec 041, a Go port.

## Decision

- Alarm templates are removed: the studio section, the three
  `/device-profiles/{profile}/alarm-templates` operations, the models, the
  validation and copier code, and the seeder's example.
- The two tables are dropped. Published versions keep the templates they had in
  their immutable definition; nothing reads them there either.
- New definitions keep the `alarm_templates` key, always empty, so every definition
  has one shape and the definition schema does not change.
- A parameter is no longer blocked from deletion by an alarm template.
- If customers need "alert on every device of this type", it is built on the
  automation engine (for example, profile alert rules that become one automation
  per device on activation), in its own spec, so there is one alert system.

## Consequences

- The profile view no longer has `alarm_templates`; the contract drops the three
  operations. The Go API never ports them.
- A draft started from a version that had templates publishes a version without
  them; the review shows no change for it, since nothing used them.
- Rolling back the migration recreates empty tables; the dropped rows are not
  restored. Published versions still hold their copies.
