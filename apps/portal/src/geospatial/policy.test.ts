import { describe, expect, it } from "vitest"
import type { Geofence, GeofenceActivationBatch } from "@iot-os/api-client"
import { assignedTo, ownPolicies, policyText } from "./policy"

const rule = { outside_for_seconds: 60, max_gap_seconds: 45, minimum_samples: 2, uncertainty_metres: 2 }
const assignment = (uuid: string, policy: typeof rule) => ({ device: { uuid, name: uuid, code: uuid }, policy })

describe("what is assigned to a fence", () => {
  const fence = {
    revision: 3,
    assignments: ["active", "pending", "removing", "failed"].map((status) => ({ ...assignment(status, rule), uuid: `a-${status}`, status })),
  } as Geofence
  const activation = (target: "active" | "inactive", geofence_revision = 3) =>
    ({ geofence_revision, items: [{ assignment_uuid: "a-failed", target, status: "failed" }] }) as GeofenceActivationBatch
  const left = (asked?: GeofenceActivationBatch) => assignedTo(fence, asked).map(({ status }) => status)

  it("leaves out a device being taken off", () => {
    expect(left()).toEqual(["active", "pending", "failed"])
  })

  it("leaves out a failed one only when its activation was taking it off", () => {
    expect(left(activation("inactive"))).toEqual(["active", "pending"])
    expect(left(activation("active"))).toEqual(["active", "pending", "failed"])
    // An older activation says nothing of what was asked since.
    expect(left(activation("inactive", 2))).toEqual(["active", "pending", "failed"])
  })
})

describe("a fence's rules", () => {
  it("are one when every device has the same, in whatever order the API names its parts", () => {
    const reordered = { uncertainty_metres: 2, minimum_samples: 2, max_gap_seconds: 45, outside_for_seconds: 60 }
    expect(ownPolicies([])).toBeUndefined()
    expect(ownPolicies([assignment("a", rule)])).toBeUndefined()
    expect(ownPolicies([assignment("a", rule), assignment("b", reordered)])).toBeUndefined()
  })

  it.each(["outside_for_seconds", "max_gap_seconds", "minimum_samples", "uncertainty_metres"] as const)("stay each device's own when %s differs", (part) => {
    const other = { ...rule, [part]: 9 }
    expect(ownPolicies([assignment("a", rule), assignment("b", other)])).toEqual({ a: rule, b: other })
  })

  it("read as one line", () => {
    expect(policyText(rule)).toBe("Outside 60 s · 2 samples · report gap 45 s · uncertainty 2 m")
    expect(policyText({ ...rule, minimum_samples: 1 })).toContain("1 sample ·")
  })
})
