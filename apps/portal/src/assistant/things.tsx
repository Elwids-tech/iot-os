import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { AssistantNamedThing } from "@iot-os/api-client"
import { Mention } from "@iot-os/ui/components/mention"
import { BellIcon, CpuIcon, FileChartColumnIcon, IdCardIcon, LayoutDashboardIcon, MapPinIcon, PlugIcon, RouterIcon, WorkflowIcon, type LucideIcon } from "lucide-react"
import { standing } from "./mentions"
import { kindName } from "./pageContext"

/* What can be named: its icon, its page, and its tag in a message. */

export const thingIcons: Record<AssistantNamedThing["kind"], LucideIcon> = {
  device: CpuIcon,
  automation: WorkflowIcon,
  dashboard: LayoutDashboardIcon,
  entity: MapPinIcon,
  profile: IdCardIcon,
  gateway: RouterIcon,
  adapter: PlugIcon,
  alert: BellIcon,
  report: FileChartColumnIcon,
}

const sections: Record<AssistantNamedThing["kind"], string> = {
  device: "devices",
  automation: "automation",
  dashboard: "dashboards",
  entity: "hierarchy",
  profile: "device-profiles",
  gateway: "gateways",
  adapter: "device-adapters",
  alert: "alerts",
  report: "reports",
}

/** A message with a tag for each thing that was named in it. Another "@" stays as it was typed. */
export function WithTags({ org, text, things }: { org: string; text: string; things: AssistantNamedThing[] }) {
  const parts: ReactNode[] = []
  let from = 0
  for (const thing of standing(text, things)) {
    const Icon = thingIcons[thing.kind]
    parts.push(
      text.slice(from, thing.at),
      <Mention key={thing.at} asChild>
        <Link to={`/organizations/${org}/${sections[thing.kind]}/${thing.uuid}`} title={kindName(thing)}>
          <Icon aria-hidden />
          {thing.name}
        </Link>
      </Mention>,
    )
    from = thing.at + thing.name.length + 1
  }
  return (
    <>
      {parts}
      {text.slice(from)}
    </>
  )
}
