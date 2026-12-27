import { describe, expect, it } from "vitest"
import { activationUnavailableReason, refused, repeatable, unappliedChanges } from "./activation"
describe("activation availability", () => {
  const revision = { draft_revision: 5, pending_operation_uuid: null }
  const state = { busy: false, empty: false, saved: revision, live: revision }
  it("allows a reopened saved workflow to activate without a tab-local simulation", () => {
    expect(activationUnavailableReason(state)).toBeUndefined()
  })
  it("lets unsaved workflows activate, because activation saves them first", () => {
    expect(activationUnavailableReason({ ...state, saved: undefined, live: undefined })).toBeUndefined()
  })
  it("blocks empty, stale, busy, pending deployment and outdated binding states", () => {
    for (const override of [{ empty: true }, { live: { draft_revision: 6 } }, { busy: true }, { live: { ...revision, pending_operation_uuid: "pending" } }, { stale: true }])
      expect(activationUnavailableReason({ ...state, ...override })).toBeTruthy()
  })
  it("names a device that moved to another organization", () => {
    expect(activationUnavailableReason({ ...state, stale: true, moved: true })).toBe("A device it uses moved to another organization. Remove it before activation.")
  })
  it("blocks an archived automation until it is restored", () => {
    expect(activationUnavailableReason({ ...state, live: { ...revision, archived_at: "2026-11-11T09:30:00Z" } })).toBe("Restore this automation before activating it.")
    expect(activationUnavailableReason({ ...state, live: { ...revision, archived_at: null } })).toBeUndefined()
  })
  it("waits for automations to be turned on in the organization", () => {
    expect(activationUnavailableReason({ ...state, off: true })).toBe("Turn on automations in this organization before activating it.")
    expect(activationUnavailableReason({ ...state, off: false })).toBeUndefined()
  })
  it("allows reactivation after the disable acknowledgement clears pending state", () => {
    expect(activationUnavailableReason({ ...state, live: { ...revision, pending_operation_uuid: "disable" } })).toBeTruthy()
    expect(activationUnavailableReason({ ...state, live: { ...revision, pending_operation_uuid: null } })).toBeUndefined()
  })
})
describe("changes to apply", () => {
  const saved = { draft_revision: 5 }
  const running = { ...saved, desired_deployment_uuid: "deployment", active_revision: 5 }
  it("has nothing to apply when the running revision is the saved one and nothing is edited", () => {
    expect(unappliedChanges({ dirty: false, saved, live: running })).toBe(false)
  })
  it("applies edits and saved revisions that are not running yet", () => {
    expect(unappliedChanges({ dirty: true, saved, live: running })).toBe(true)
    expect(unappliedChanges({ dirty: false, saved, live: { ...running, active_revision: 4 } })).toBe(true)
  })
  it("never applies for an automation that is not running, including a failed activation", () => {
    expect(unappliedChanges({ dirty: true, saved, live: { ...saved, desired_deployment_uuid: null } })).toBe(false)
    expect(unappliedChanges({ dirty: true, saved, live: { ...running, deployment_status: "failed" } })).toBe(false)
  })
})
describe("an unconfirmed deployment request", () => {
  const activate = { operation_uuid: "op", target_state: "active", draft_revision: 5, expected_generation: 2, command_grants: [] }
  it("is not sent again once its command grants were edited", () => {
    const day = 86_400_000
    const at = Date.parse("2026-10-01T08:00:00Z")
    const grant = (changes: object = {}, expires: number | null = at + 30 * day) => ({
      node_id: "n1", binding: "valve", value: true, cooldown_seconds: 60, max_per_minute: 1,
      expires_at: expires === null ? null : new Date(expires).toISOString(), ...changes,
    })
    const sent = { ...activate, command_grants: [grant()] }
    // Pressed again minutes later, the same choice gives a slightly later expiry.
    expect(repeatable(sent, "active", 5, [grant({}, at + 30 * day + 600_000)])).toBe(sent)
    for (const edited of [grant({ max_per_minute: 4 }), grant({ override_duration: "1h" }), grant({}, null), grant({}, at + 31 * day)])
      expect(repeatable(sent, "active", 5, [edited])).toBeUndefined()
    expect(repeatable(sent, "active", 5, [grant(), grant({ node_id: "n2" })])).toBeUndefined()
  })
  it("is sent again only for the same target and revision", () => {
    expect(repeatable(activate, "active", 5, [])).toBe(activate)
    // Disable must disable, and a newer revision is a new request.
    expect(repeatable(activate, "inactive", 5, [])).toBeUndefined()
    expect(repeatable(activate, "active", 6, [])).toBeUndefined()
    expect(repeatable(undefined, "inactive", 5, [])).toBeUndefined()
  })
  it("is dropped once the API refused it, and kept when the answer may be lost", () => {
    expect([409, 422].map(refused)).toEqual([true, true])
    expect([0, 500, 503].map(refused)).toEqual([false, false, false])
  })
})
