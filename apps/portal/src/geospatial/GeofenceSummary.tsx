import type { Geofence } from "@iot-os/api-client"
import { PropertyList } from "@iot-os/ui/templates/entity-page"
import { DeviceRules } from "./DeviceRules"
import { FenceDevice } from "./FenceDevice"
import { assignedTo, ownPolicies } from "./policy"

/** A fence's devices and rule, or each device's own rule, for someone who may not change them. */
export function GeofenceSummary({ org, fence }: { org: string; fence: Geofence }) {
  const assignments = assignedTo(fence)
  const own = ownPolicies(assignments)
  const policy = own ? undefined : assignments[0]?.policy
  return (
    <PropertyList
      items={[
        {
          label: "Assigned GPS devices",
          value: own ? (
            <DeviceRules org={org} rules={assignments.map(({ device, policy }) => ({ ...device, policy }))} />
          ) : assignments.length ? (
            <ul className="flex flex-col gap-1">
              {assignments.map(({ uuid, device }) => (
                <li key={uuid}>
                  <FenceDevice org={org} uuid={device.uuid} name={device.name} />
                </li>
              ))}
            </ul>
          ) : (
            "None"
          ),
        },
        { label: "Boundary", value: `${fence.geometry.coordinates[0].length - 1} points` },
        ...(policy
          ? [
              { label: "Outside duration", value: `${policy.outside_for_seconds} seconds` },
              { label: "Minimum samples", value: policy.minimum_samples },
              { label: "Maximum report gap", value: `${policy.max_gap_seconds} seconds` },
              { label: "Boundary uncertainty", value: `${policy.uncertainty_metres} metres` },
            ]
          : []),
      ]}
    />
  )
}
