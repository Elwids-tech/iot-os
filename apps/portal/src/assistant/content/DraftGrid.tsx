import { useMemo } from "react"
import type { AssistantDashboardChange } from "@iot-os/api-client"
import { Badge } from "@iot-os/ui/components/badge"
import { DashboardGrid } from "../../dashboards/DashboardGrid"
import { withCompactLayouts } from "../../dashboards/model"
import { useAssistant } from "../session"
import { partsInWords } from "./draftWords"

/** A draft on the dashboard's own grid, with its readings. In a change, what is new or changed says so. Controls send nothing. */
export default function DraftGrid({ change }: { change: AssistantDashboardChange }) {
  const { org } = useAssistant()
  const { document } = change
  const board = useMemo(() => document && withCompactLayouts(document), [document])
  if (!board) return null
  return (
    <DashboardGrid
      org={org}
      widgets={board.widgets}
      layouts={board.layouts}
      view={board.defaults}
      preview
      badge={(widget) => {
        const panel = change.dashboard.uuid === null ? undefined : change.panels.find((one) => one.id === widget.id)
        return (
          panel && (
            <Badge variant="secondary" title={partsInWords(panel.what) || undefined}>
              {panel.change === "added" ? "New" : "Changed"}
            </Badge>
          )
        )
      }}
    />
  )
}
