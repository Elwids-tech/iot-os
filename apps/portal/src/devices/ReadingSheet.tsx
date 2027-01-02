import { useRef, useState } from "react"
import type { DeviceDetail, DeviceProfileParameter, EffectiveThreshold, Measurement } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { formatNumber } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"
import { bandColor, LEVEL_COLORS } from "../dashboards/model"
import { PlaceParameterDialog } from "../hierarchy/PlaceParameterDialog"
import { useHierarchyOrganization } from "../hierarchy/shared"
import { DeviceThresholdSheet, ThresholdCell, useDeviceThresholds, useThresholdReadings } from "../thresholds/DeviceThresholds"
import { levelOf } from "../thresholds/model"
import { TrendPlot, tickOf } from "./DeviceOverview"
import { numericReading, ranges, useTrends, type Point, type Range } from "./latest"
import { formatReading, parameterPrecisions } from "./shared"

/* What a phone does with one reading of a device (spec 056): its value, chart, limits and sheet. */

/** A reading as the list of devices says it, so that one value never reads two ways. */
export const valueText = (value: unknown, precision?: number) =>
  value === null || value === undefined ? "No valid reading" : typeof value === "boolean" ? (value ? "On" : "Off") : formatReading(value, precision)

/** The color of the range a good value is in, when that is not the normal one. */
export function levelColor(reading: Measurement, effective?: EffectiveThreshold) {
  if (!effective || effective.unit_changed || reading.quality !== "good") return undefined
  const now = levelOf(effective.definition, reading.value)
  return now && now.level !== "normal" ? bandColor(now.color ?? LEVEL_COLORS[now.level]) : undefined
}

/** Where the ranges that are not normal begin or end, as lines on a chart. */
function limitLines(effective?: EffectiveThreshold) {
  if (!effective || effective.unit_changed) return []
  const sorted = [...(effective.definition.ranges ?? [])].sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
  return sorted.flatMap((range, index) => {
    // A range open to below ends where the next begins.
    const value = range.from ?? sorted[index + 1]?.from
    return range.level === "normal" || value == null ? [] : [{ value, color: bandColor(range.color ?? LEVEL_COLORS[range.level]), label: range.label }]
  })
}

/** One reading's line over a range, with its limits; words where there is nothing to draw. */
export function ReadingChart({
  reading,
  points,
  pending,
  failed,
  range,
  precision,
  effective,
  limit,
}: {
  reading: Measurement
  points: Point[]
  pending: boolean
  failed: boolean
  range: Range
  precision: Map<string, number | undefined>
  effective?: EffectiveThreshold
  /** What the alert that watches it compares it with. */
  limit?: { value: number; label: string }
}) {
  if (!points.length)
    return pending ? (
      <Skeleton className="h-44 w-full" />
    ) : (
      <p role="status" className="text-body text-muted-foreground">
        {failed ? "The chart is unavailable right now." : `No readings in the last ${ranges[range].label}. A longer range may have some.`}
      </p>
    )
  const [from, to] = [points[0].time, points[points.length - 1].time]
  return (
    <TrendPlot
      lines={[{ key: reading.parameter_uuid, name: reading.label, color: "var(--series-1)", points, connectNulls: true }]}
      unit={reading.unit}
      precision={precision}
      formatTick={tickOf(from, to)}
      from={from}
      to={to}
      thresholds={limitLines(effective)}
      limits={limit && [limit]}
      className="h-44 w-full"
    />
  )
}

/** Opens one reading over the page, and from there its thresholds, its place and a dashboard. */
export function useReadingSheet({
  org,
  device,
  readings,
  range,
  onAdd,
  placing = false,
}: {
  org: string
  device: DeviceDetail
  readings: Measurement[]
  range: Range
  /** Starts Add to dashboard with this parameter selected. */
  onAdd?: (parameterUuid: string) => void
  /** Offers Place this parameter (spec 009). */
  placing?: boolean
}) {
  // Kept while the sheet closes, so that it does not empty on its way out.
  const [opened, setOpened] = useState<string>()
  const [open, setOpen] = useState(false)
  const [setting, setSetting] = useState<DeviceProfileParameter>()
  const [place, setPlace] = useState<Measurement>()
  const thresholds = useDeviceThresholds(org, device)
  const settable = useThresholdReadings(device)
  const { capabilities } = useHierarchyOrganization()
  const precision = parameterPrecisions(device)
  const reading = readings.find((r) => r.parameter_uuid === opened)
  const parameter = settable.readings.find((one) => one.uuid === opened)
  const numeric = Boolean(reading && numericReading(reading))
  const trend = useTrends(org, device, numeric ? [opened!] : [], range)
  const points = trend.points.get(opened ?? "") ?? []
  const values = points.map((point) => point.value)
  const effective = opened ? thresholds.get(opened) : undefined
  const label = reading?.label ?? parameter?.label
  const figure = (value: number) => formatNumber(value, precision.get(opened!))
  // What was chosen opens once the sheet is gone: two at once would fight over the focus.
  const next = useRef<() => void>(null)
  // The sheet has no trigger of its own, so what was tapped is remembered for the focus to return to.
  const opener = useRef<HTMLElement>(null)
  const leave = (then: () => void) => {
    next.current = then
    setOpen(false)
  }
  const thresholdsHere = parameter && settable.canManage
  const placeHere = placing && reading && capabilities.manage && device.lifecycle !== "archived"
  const addHere = onAdd && reading
  const element = (
    <>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="bottom"
          className="max-h-[85dvh] gap-0 rounded-t-panel"
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            opener.current?.focus()
            next.current?.()
            next.current = null
          }}
        >
          <SheetHeader className="pr-14">
            <SheetTitle className="text-heading">{label}</SheetTitle>
            <SheetDescription className="sr-only">A reading of {device.name}.</SheetDescription>
          </SheetHeader>
          <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 pb-4">
            {reading ? (
              <>
                <div>
                  <p className="break-words">
                    <span className={cn("text-3xl font-medium tabular-nums", numeric && "font-mono")} style={{ color: levelColor(reading, effective) }}>
                      {valueText(reading.value, precision.get(reading.parameter_uuid))}
                    </span>
                    {reading.unit && <span className="text-body text-muted-foreground"> {reading.unit}</span>}
                  </p>
                  <p className="flex flex-wrap items-center gap-x-3 text-body text-muted-foreground">
                    <RelativeTime at={reading.observed_at} />
                    {reading.quality !== "good" && <Status value={reading.quality} />}
                  </p>
                  {reading.quality !== "good" && reading.diagnostic && <p className="text-body text-muted-foreground">{reading.diagnostic}</p>}
                </div>
                {numeric && (
                  <ReadingChart
                    reading={reading}
                    points={points}
                    pending={trend.pending(reading.parameter_uuid)}
                    failed={trend.failed(reading.parameter_uuid)}
                    range={range}
                    precision={precision}
                    effective={effective}
                  />
                )}
              </>
            ) : (
              <p className="text-body text-muted-foreground">No reading yet</p>
            )}
            <dl className="grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] gap-x-4 gap-y-2 text-body">
              {values.length > 0 && (
                <>
                  <dt className="text-muted-foreground">Last {ranges[range].label}</dt>
                  <dd className="tabular-nums">
                    {figure(Math.min(...values))} to {figure(Math.max(...values))} {reading?.unit}
                  </dd>
                </>
              )}
              {(effective || parameter) && (
                <>
                  <dt className="text-muted-foreground">Thresholds</dt>
                  <dd>{effective ? <ThresholdCell effective={effective} value={reading?.quality === "good" ? reading.value : undefined} /> : "None set"}</dd>
                </>
              )}
            </dl>
          </div>
          {(thresholdsHere || placeHere || addHere) && (
            <SheetFooter className="border-t">
              {thresholdsHere && (
                <Button variant="outline" onClick={() => leave(() => setSetting(parameter))}>
                  {effective?.source === "device" ? "Change" : "Set"} thresholds
                </Button>
              )}
              {placeHere && (
                <Button variant="outline" onClick={() => leave(() => setPlace(reading))}>
                  Place this parameter
                </Button>
              )}
              {addHere && <Button onClick={() => leave(() => onAdd(reading.parameter_uuid))}>Add to dashboard</Button>}
            </SheetFooter>
          )}
        </SheetContent>
      </Sheet>
      {setting && (
        <DeviceThresholdSheet org={org} device={device} parameter={setting} effective={thresholds.get(setting.uuid)} onClose={() => setSetting(undefined)} />
      )}
      {place && (
        <PlaceParameterDialog
          org={org}
          device={device}
          parameter={{ uuid: place.parameter_uuid, key: place.key, label: place.label }}
          onClose={() => setPlace(undefined)}
        />
      )}
    </>
  )
  return {
    open: (uuid: string) => {
      opener.current = document.activeElement as HTMLElement | null
      setOpened(uuid)
      setOpen(true)
    },
    element,
    thresholds,
    /** Thresholds can be set before a reading first reports, so it is listed already. */
    unreported: settable.readings.filter(
      (one) => !readings.some((r) => r.parameter_uuid === one.uuid) && (settable.canManage || thresholds.has(one.uuid)),
    ),
  }
}
