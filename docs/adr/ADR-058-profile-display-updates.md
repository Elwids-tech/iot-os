# ADR-058: A Published Profile's Labels and Display Hints Can Be Updated Without a New Version

**Status:** Proposed (draft with [spec 042](../../specs/042-profile-display-updates/spec.md); not built)
**Date:** 2026-12-09
**Relates to:** [ADR-014](ADR-014-control-plane-data-plane-http-integration.md),
[ADR-027](ADR-027-adapter-fed-activation-and-applied-generation.md); constitution,
principle II ("Immutable versions, explicit activation")

## Context

Publishing a device profile compiles a canonical `device-profile.v2` definition with a
SHA-256 hash. Activating a device copies that definition and hash into an immutable
device configuration, and the runtime recomputes the hash before it applies it
([`DeviceConfigurationService`](../../apps/api/app/Domain/Devices/Services/DeviceConfigurationService.php),
[`profile.go`](../../services/runtime/internal/devices/profile.go)). The definition
holds two kinds of fact in one hashed document:

- what a device stores and does: keys, types, units, formats, validation, reporting,
  counters, conversions, calculations;
- how a parameter is shown: its label and its display hints (`display`).

Every screen reads the second kind from the device's own snapshot. So a missing slider
range or colour picker on a published profile can be fixed only by publishing a new
version and activating each device on it. An activation needs the runtime's
acknowledgement and a reachable device, and it gives the device a new applied
configuration and generation, which suspends every automation and geofence bound to it
(`binding_changed`, ADR-027). A profile drafted by the assistant and published without
hints produced exactly this during a demo rehearsal.

Rewriting a published definition in place was considered and rejected: the hash is what
lets a device's history, rollback and the runtime's copy be trusted, and three stores
would have to be rewritten together.

## Decision

1. **A revision's definition and hash stay immutable**, as do device configurations and
   what the runtime holds. Nothing in this decision rewrites any of them.
2. **Labels and display hints of published parameters may be updated after
   publication**, through a separate record on the profile: a numbered, append-only
   *display update*, never edited or deleted.
3. **A display update carries only what changes no stored value and no behaviour**: a
   parameter's label and its display settings. Key, kind, data type, unit, format,
   capabilities, validation, reporting, counters, conversions, calculations, alarm
   templates, and adding or removing parameters still need a version and an activation.
   The server decides which pending changes qualify.
4. **Laravel lays the latest display update over the pinned definition** wherever a
   configured device's parameters are shown. The runtime never sees it. It reaches
   every version of the profile published up to that moment; a later version shows its
   own definition.
5. **It is an explicit, confirmed act by a person** with `DeviceProfile.publish`, shown
   with the number of devices it reaches, and recorded in the activity log with each
   before and after value. The assistant cannot make one.
6. **"Publishing never upgrades a device" stays true.** A display update is not a
   publication and moves no device to another version.

## Consequences

- A display mistake on a published profile is fixed for all its devices in one step,
  with no activation, no device that must be online, and no suspended automation.
- "What a version says" now has two answers: its definition, fixed, and how it is
  shown, which can change. The device's configuration history shows the first; the
  activity log reconstructs the second. Docs must say so
  ([device profiles](../features/device-profiles.md#rules-that-protect-published-data)).
- Every reader of a pinned definition's label or `display` must go through one place
  that applies the update; a reader that parses `profile_canonical_json` itself will
  show the old value. The plan lists the readers and adds a guard.
- The boundary in point 3 has to hold. A display setting that later gains behaviour
  (for example, a range the server starts to enforce) must leave the list, or move to
  validation.
- Principle II's wording ("device profiles ... are immutable once published") is kept
  for definitions. If the owner prefers the constitution to name the exception, that is
  a constitution amendment in the plan's pull request.
- A one-step "publish and upgrade devices" for changes that need a version is not
  decided here.
