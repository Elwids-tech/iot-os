import { useMemo } from "react"
import type { DashboardWidget } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@iot-os/ui/components/empty"
import { RowsCard } from "@iot-os/ui/components/rows-card"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { useWidgetSignal } from "@iot-os/ui/components/widget-card"
import { RequestError } from "../components/forms"
import { useConnection } from "../pwa/connection"
import { hasPast } from "./compare"
import { appliedParameters } from "./model"
import { reportingTimezone, useConsumption, useDevices, useHistory, useLatest, useNow } from "./panelData"
import { presetCard, stateNow } from "./presetCard"
import { findReadings, type PresetDefinition } from "./presets"
import type { PanelProps } from "./registry"
import { sourceFor } from "./suggest"
import { useBox } from "./useBox"

/**
 * A Stat panel with a preset (spec 050): a ready-made card of one device. Its readings are the
 * ones the device's profile marks, so a panel keeps working when the profile gains one.
 */
export function PresetPanel({ org, widget, view, window, preset }: PanelProps & { preset: PresetDefinition }) {
  const id = widget.config.sources[0]?.device_uuid
  const ids = id ? [id] : []
  const now = useNow()
  const [root, box] = useBox()
  const disconnected = useConnection().state === "offline"
  // Asked again now and then for its presence: an offline device's readings are not today's.
  const device = useDevices(org, ids, view.refresh ? Math.max(view.refresh, 30) * 1000 : false)(id)
  const latest = useLatest(org, ids, view.refresh)(id)
  const found = useMemo(() => findReadings(preset, appliedParameters(device?.data)), [preset, device?.data])
  const readings = latest?.data?.data
  const presence = latest?.data?.presence ?? device?.data?.presence
  const limit = widget.config.compare_limit
  const state = found && stateNow({ preset, found, readings, presence, limit })

  const siteZone = reportingTimezone(device?.data)
  const counted = found?.use && device?.data ? [sourceFor(device.data, found.use, 0)] : []
  const usage = (period: "today" | "month"): DashboardWidget => ({ ...widget, type: "consumption", config: { sources: counted, period, bucket: "auto" } })
  const [today] = useConsumption(org, usage("today"), view, window, () => siteZone)
  const [month] = useConsumption(org, usage("month"), view, window, () => siteZone)
  // The last day of the readings compared, only while the sentence needs to say since when.
  const day = { ...view, range: { mode: "relative" as const, preset: "24h" as const }, refresh: view.refresh ? (60 as const) : (0 as const) }
  const past = useHistory(org, found && device?.data ? found.rows[0].readings.flatMap((one, index) => (one ? [sourceFor(device.data!, one, index)] : [])) : [], day, window, {
    enabled: hasPast(state),
  })
  const history = past.length > 0 && past.every((one) => one.data) ? { from: past[0].data!.from, series: past.map((one) => one.data!.series) } : undefined

  const card =
    found &&
    presetCard({
      preset,
      found,
      readings,
      presence,
      disconnected,
      sources: widget.config.sources,
      limit,
      today: today?.data,
      month: month?.data,
      history: hasPast(state) ? history : undefined,
      now,
      timezone: view.timezone,
      siteZone,
      viewerZone: view.timezone === "utc" ? "UTC" : Intl.DateTimeFormat().resolvedOptions().timeZone,
    })
  useWidgetSignal(!card ? null : { tone: card.finding?.warning ? "warning" : (card.state?.tone ?? "good") })

  if (!id)
    return (
      <Notice title="No device yet">Choose the device this card shows.</Notice>
    )
  const failed = [device, latest, today, month, ...(hasPast(state) ? past : [])].filter((query) => query?.error)
  const errors = failed.length > 0 && (
    <RequestError error={failed[0]!.error}>
      <Button variant="outline" size="sm" onClick={() => failed.forEach((query) => void query!.refetch())}>
        Retry
      </Button>
    </RequestError>
  )
  if (device?.data && !found)
    return (
      <Notice title={preset.unmarked.title}>{preset.unmarked.text}</Notice>
    )
  return (
    <div ref={root} className="h-full">
      <div className="flex min-h-full flex-col gap-2">
        {errors}
        {card && !latest?.isPending ? (
          <RowsCard {...card} box={box} className="min-h-0 flex-1" />
        ) : (
          !errors && (
            <div role="status" aria-label="Loading" className="flex flex-col gap-3">
              <Skeleton className="h-10 w-40" />
              <Skeleton className="h-16 w-full" />
            </div>
          )
        )}
      </div>
    </div>
  )
}

function Notice({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <Empty>
      <EmptyHeader>
        <EmptyTitle>{title}</EmptyTitle>
        <EmptyDescription>{children}</EmptyDescription>
      </EmptyHeader>
    </Empty>
  )
}
