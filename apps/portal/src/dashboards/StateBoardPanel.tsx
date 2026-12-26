import { Button } from "@iot-os/ui/components/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@iot-os/ui/components/empty"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StateBoard, StateWall } from "@iot-os/ui/components/state-board"
import { useWidgetSignal } from "@iot-os/ui/components/widget-card"
import { RequestError } from "../components/forms"
import { useConnection } from "../pwa/connection"
import { PERIOD_LABELS } from "./calendar"
import { PRESET_LABELS } from "./model"
import { useBoardStates, useNow } from "./panelData"
import type { PanelProps } from "./registry"
import { boardContent, boardZone, clockText } from "./stateBoard"
import { useBox } from "./useBox"

/**
 * A State history panel as a board, a row for each reading, or as a wall of large tiles for a
 * TV (spec 051). One request answers for the whole panel. Between answers the lengths of time
 * go on counting; when the answers stop, they stand still and the panel says so.
 */
export function StateBoardPanel({ org, widget, view, window, alone }: Pick<PanelProps, "org" | "widget" | "view" | "window" | "alone">) {
  const { config } = widget
  const now = useNow()
  const [root, box] = useBox()
  const disconnected = useConnection().state === "offline"
  const query = useBoardStates(org, widget, view, window)
  const answer = query.data
  const late = Boolean(answer) && (disconnected || query.isError)
  useWidgetSignal(!answer ? null : { tone: late || answer.not_reporting > 0 ? "warning" : "good" })

  if (!config.sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>No parameters yet</EmptyTitle>
          <EmptyDescription>Add on/off or named parameters, one for each machine.</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  if (!answer)
    return query.error ? (
      <RequestError error={query.error}>
        <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
          Retry
        </Button>
      </RequestError>
    ) : (
      <div ref={root} role="status" aria-label="Loading" className="flex h-full flex-col gap-3">
        <Skeleton className="h-9 w-40" />
        <Skeleton className="min-h-24 w-full flex-1" />
      </div>
    )

  const timezone = boardZone(config, answer, view)
  // A page nobody refreshes, or whose answers stopped, must not count on.
  const elapsed = answer.live && query.counting && !late ? Math.max(0, now - query.dataUpdatedAt) : 0
  const content = boardContent(config, answer, { elapsed, timezone })
  const seen = clockText(Date.parse(answer.until), timezone)
  if (config.layout === "wall")
    return (
      <div ref={root} className="h-full">
        <StateWall
          title={alone ? widget.title : undefined}
          count={content.count}
          items={content.items}
          time={late ? `Not updating since ${seen}` : clockText(Date.parse(answer.until) + elapsed, timezone)}
          late={late}
          size={config.text_size}
          box={box}
        />
      </div>
    )
  const period = config.period ?? "dashboard"
  return (
    <div ref={root} className="h-full">
      <StateBoard
        count={content.count}
        note={content.endedAt ? `At ${content.endedAt}` : period !== "dashboard" ? PERIOD_LABELS[period] : view.range.mode === "relative" ? PRESET_LABELS[view.range.preset] : undefined}
        groups={content.groups}
        ticks={content.ticks}
        until={content.until}
        shareLabel={content.shareLabel}
        explanation={content.explanation}
        size={config.text_size}
        state={late ? { tone: "warning", label: "Not updating" } : content.endedAt ? { tone: "muted", label: "Past period" } : { tone: "good", label: "Live" }}
        time={content.endedAt ? undefined : seen}
      />
    </div>
  )
}
