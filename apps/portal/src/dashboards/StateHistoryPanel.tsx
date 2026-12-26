import type { ComponentProps } from "react"
import { useQueries } from "@tanstack/react-query"
import type {
  DashboardView,
  DashboardWidget,
  StateHistory,
} from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@iot-os/ui/components/empty"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { StateHistoryVisualization } from "../history/StateHistoryVisualization"
import { StateBoardPanel } from "./StateBoardPanel"
import { sourceStates } from "./stateWords"
import type { PanelProps } from "./registry"
import { appliedParameters, sourceKey } from "./model"
import { recordedInName, useStateHistory } from "./panelData"

export function HistoryStatePanel({
  org,
  widget,
  view,
  window,
  colour = false,
  group,
}: {
  org: string
  widget: DashboardWidget
  view: DashboardView
  window: { from: string; to: string }
  colour?: boolean
  group?: string
}) {
  const sources = widget.config.sources
  const histories = useStateHistory(org, sources, view, window)
  const deviceIds = [...new Set(sources.map((source) => source.device_uuid))]
  const devices = useQueries({
    queries: deviceIds.map((id) => ({
      queryKey: ["dashboard-device", org, id],
      queryFn: () => api.device(org, id),
      staleTime: 30000,
      refetchOnWindowFocus: false,
    })),
  })
  if (!sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>No parameters yet</EmptyTitle>
          <EmptyDescription>
            Add compatible parameters to preview their reported history.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  return (
    <div className="flex h-full min-h-64 flex-col gap-5">
      {sources.map((source, index) => {
        const query = histories[index]
        const device = devices[deviceIds.indexOf(source.device_uuid)]?.data
        return (
          <section
            key={sourceKey(source)}
            aria-label={source.label}
            className="flex flex-col gap-3"
          >
            <div>
              <p className="text-sm font-medium">{source.label}</p>
              {source.device_name && (
                <p className="text-xs text-muted-foreground">
                  {source.device_name}
                </p>
              )}
            </div>
            {query.isPending ? (
              <Skeleton className="h-32 w-full" />
            ) : query.error ? (
              <RequestError error={query.error} />
            ) : query.data?.timeline.length ? (
              <StateHistoryVisualization
                history={query.data as StateHistory}
                configurations={device?.configurations ?? []}
                colour={colour}
                colors={colour ? undefined : source.state_colors}
                timezone={view.timezone}
                group={group}
                states={sourceStates(
                  source,
                  appliedParameters(device).find((p) => p.uuid === source.parameter_uuid),
                )}
                recordedIn={recordedInName(device)}
              />
            ) : (
              <Alert>
                <AlertDescription>
                  No reported values for {source.label} in this range.
                </AlertDescription>
              </Alert>
            )}
          </section>
        )
      })}
    </div>
  )
}

export default function StateHistoryPanel(
  props: ComponentProps<typeof HistoryStatePanel> & Pick<PanelProps, "alone">,
) {
  // A type from before keeps its timelines: only a chosen layout is drawn another way.
  if (props.widget.config.layout) return <StateBoardPanel {...props} />
  return <HistoryStatePanel {...props} />
}
