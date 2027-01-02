import type { AssistantRun, AssistantUsed } from "@iot-os/api-client"
import { DatabaseIcon } from "lucide-react"
import { periodLabel } from "../pageContext"

const looked: Record<string, string> = {
  get_overview: "What needs attention in the organization",
  find_devices: "The list of devices",
  get_device_health: "State and latest readings",
  get_ingestion_diagnostics: "Checks on how data arrives",
  list_alerts: "Alerts",
  list_sites: "Sites",
  group_figures: "Figures for each group",
}
const steps: Record<string, string> = { "15m": "15 minutes", "1h": "hour", "1d": "day", "1w": "week", "1mo": "month", "1y": "year" }

function what({ tool, reading, kind, bucket }: AssistantUsed) {
  if (!reading) return looked[tool] ?? "Stored data"
  if (tool === "compare")
    return `Comparison of ${reading.name ?? "readings"}${reading.unit ? ` (${reading.unit})` : ""}${bucket ? ` for each ${steps[bucket] ?? bucket}` : ""}`
  if (tool === "total_usage") return `Total use of ${reading.name ?? "counters"}${reading.unit ? ` (${reading.unit})` : ""}`
  const name = `${reading.name ?? "A reading"}${reading.unit ? ` (${reading.unit})` : ""}`
  if (kind === "increase") return `Increase of ${name}${bucket ? ` for each ${steps[bucket] ?? bucket}` : ""}`
  return kind === "state" ? `Time in each state of ${name}` : `Past values of ${name}`
}

function detail({ devices = [], devices_total = devices.length, from, to, points }: AssistantUsed) {
  const names = devices.slice(0, 3).map((device) => device.name)
  const more = Math.max(devices_total, devices.length) - names.length
  return [
    names.length > 0 && `${names.join(", ")}${more > 0 ? ` and ${more} more` : ""}`,
    from && to && periodLabel(from, to),
    points !== undefined && `${points.toLocaleString()} ${points === 1 ? "value" : "values"}`,
  ]
    .filter(Boolean)
    .join(" · ")
}

/** The devices, readings and period an answer looked up (FR-015). Never the values. */
export function Used({ run }: { run: AssistantRun }) {
  // The same look-up made twice says nothing new.
  const lines = [...new Map((run.used ?? []).map((one) => [`${what(one)}\n${detail(one)}`, one])).values()]
  if (!lines.length) return null
  return (
    <details className="text-meta text-muted-foreground">
      <summary className="flex w-fit cursor-pointer list-none items-center gap-1.5 rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
        <DatabaseIcon className="size-3.5" />
        What this used
      </summary>
      <ul className="mt-1.5 flex flex-col gap-1.5 border-l pl-3">
        {lines.map((one, index) => (
          <li key={index}>
            <span className="block text-foreground">{what(one)}</span>
            {detail(one)}
          </li>
        ))}
      </ul>
    </details>
  )
}
