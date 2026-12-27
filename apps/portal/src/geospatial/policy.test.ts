import { describe, expect, it } from "vitest"
import type { Geofence } from "@iot-os/api-client"
import { assignedTo, ownPolicies, policyText } from "./policy"

const rule = { outside_for_seconds: 60, max_gap_seconds: 45, minimum_samples: 2, uncertainty_metres: 2 }
const assignment = (uuid: string, policy: typeof rule) => ({ device: { uuid, name: uuid, code: uuid }, policy })

describe("what is assigned to a fence", () => {
  it("leaves out a device being taken off, also when the runtime refused to", () => {
    const fence = {
      assignments: [["active", "active"], ["pending", "active"], ["failed", "active"], ["removing", "inactive"], ["failed", "inactive"]].map(([status, target]) => ({ ...assignment(status, rule), status, target })),
    } as Geofence
    expect(assignedTo(fence).map(({ status, target }) => `${status} ${target}`)).toEqual(["active active", "pending active", "failed active"])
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
