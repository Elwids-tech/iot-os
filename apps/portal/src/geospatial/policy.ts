import type { Geofence, GeofencePolicy } from "@iot-os/api-client"

const same = (one: GeofencePolicy, other: GeofencePolicy) =>
  one.outside_for_seconds === other.outside_for_seconds &&
  one.max_gap_seconds === other.max_gap_seconds &&
  one.minimum_samples === other.minimum_samples &&
  one.uncertainty_metres === other.uncertainty_metres

/** What is assigned to a fence, without the devices taken off it: those stay listed until the runtime has turned their rule off. */
export const assignedTo = (fence: Geofence): Geofence["assignments"] => fence.assignments.filter(({ target }) => target !== "inactive")

/**
 * Each device's own rule, by device, when a fence's devices do not all share one. The API keeps a
 * rule per device, and an integration can save different ones; the editor's fields set one for all.
 */
export function ownPolicies(assignments: Pick<Geofence["assignments"][number], "device" | "policy">[]): Record<string, GeofencePolicy> | undefined {
  if (assignments.every(({ policy }) => same(policy, assignments[0].policy))) return undefined
  return Object.fromEntries(assignments.map(({ device, policy }) => [device.uuid, policy]))
}

/** A rule on one line. */
export const policyText = (policy: GeofencePolicy) =>
  `Outside ${policy.outside_for_seconds} s · ${policy.minimum_samples} ${policy.minimum_samples === 1 ? "sample" : "samples"} · report gap ${policy.max_gap_seconds} s · uncertainty ${policy.uncertainty_metres} m`
