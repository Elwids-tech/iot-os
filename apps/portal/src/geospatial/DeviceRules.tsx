import type { GeofencePolicy } from "@iot-os/api-client"
import { FenceDevice } from "./FenceDevice"
import { policyText } from "./policy"

/** The rule of each device of a fence, for one whose devices have rules of their own. */
export function DeviceRules({ org, rules }: { org: string; rules: { uuid: string; name?: string; policy: GeofencePolicy }[] }) {
  return (
    <ul aria-label="Rules by device" className="flex flex-col gap-2">
      {rules.map(({ uuid, name, policy }) => (
        <li key={uuid} className="min-w-0">
          <FenceDevice org={org} uuid={uuid} name={name} />
          <p className="text-meta text-muted-foreground">{policyText(policy)}</p>
        </li>
      ))}
    </ul>
  )
}
