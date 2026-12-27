import { RefLink } from "@iot-os/ui/components/data-table"
import { devicePath } from "../devices/shared"

/** A device in a fence's activation or events, by the name it goes by now; one that has no location any more shows its ID. */
export function FenceDevice({ org, uuid, name }: { org: string; uuid: string; name?: string }) {
  return (
    <RefLink to={devicePath(org, uuid)} className={name ? undefined : "font-mono text-code"}>
      {name ?? uuid}
    </RefLink>
  )
}
