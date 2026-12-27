import type { Geofence, GeofenceActivationBatch, GeofencePolicy } from "@iot-os/api-client"

const same = (one: GeofencePolicy, other: GeofencePolicy) =>
  one.outside_for_seconds === other.outside_for_seconds &&
  one.max_gap_seconds === other.max_gap_seconds &&
  one.minimum_samples === other.minimum_samples &&
  one.uncertainty_metres === other.uncertainty_metres

/**
 * What is assigned to a fence, without the devices taken off it. Those stay listed until the
 * runtime has turned their rule off: as `removing`, or as `failed` when it refused to. A rule it
 * refused to turn on is `failed` too, and only `activation`, of the same revision, tells the two apart.
 */
export function assignedTo(fence: Geofence, activation?: GeofenceActivationBatch): Geofence["assignments"] {
  const items = activation?.geofence_revision === fence.revision ? activation.items : []
  return fence.assignments.filter(
    ({ uuid, status }) => status !== "removing" && !(status === "failed" && items.some((item) => item.assignment_uuid === uuid && item.target === "inactive")),
  )
}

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
