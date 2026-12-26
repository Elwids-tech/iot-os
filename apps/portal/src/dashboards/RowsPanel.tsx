import { Button } from "@iot-os/ui/components/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@iot-os/ui/components/empty"
import { RowsCard, type CardCell } from "@iot-os/ui/components/rows-card"
import { useWidgetSignal } from "@iot-os/ui/components/widget-card"
import type { DashboardSource, Measurement } from "@iot-os/api-client"
import { RequestError } from "../components/forms"
import { appliedParameters, bandColor, bandFor, NEUTRAL, profilePrecision, sourceKey } from "./model"
import { useDevices, useLatest, useNow } from "./panelData"
import { stateFor, TONE_COLOR, type StateTone } from "./profileDisplay"
import { sourceStates } from "./stateWords"
import { bandTone, formatReading, readingsSignal, showBand } from "./ReadoutPanels"
import type { PanelProps } from "./registry"
import { shortScale } from "./stat"
import { statRows } from "./statRows"
import { Freshness } from "./StatusPanel"

/**
 * A Stat panel in rows (spec 050): readings that belong side by side stand in one row, each
 * with its name over its value. A row may have a name of its own and a bar under each value.
 */
export function RowsPanel({ org, widget, view, simulation }: PanelProps) {
  const sources = widget.config.sources
  const now = useNow()
  const ids = sources.map((source) => source.device_uuid)
  const latest = useLatest(org, ids, view.refresh)
  const devices = useDevices(org, ids)
  const oneDevice = new Set(ids).size === 1
  const read = (source: DashboardSource) => {
    const query = latest(source.device_uuid)
    const simulated = simulation?.source === sourceKey(source) && Number.isFinite(simulation.value)
    const reported = query?.data?.data.find((one) => one.parameter_uuid === source.parameter_uuid)
    const measurement = simulated ? ({ ...reported, value: simulation!.value, quality: "good" } as Measurement) : reported
    const device = devices(source.device_uuid)?.data
    const parameter = appliedParameters(device).find((one) => one.uuid === source.parameter_uuid)
    const known = measurement !== undefined && measurement.value !== null && measurement.value !== undefined
    const profileState = known ? stateFor(sourceStates(source, parameter), measurement.value) : undefined
    const unit = measurement?.unit ?? source.unit
    const short = source.shorten && !profileState && typeof measurement?.value === "number" ? shortScale(measurement.value, unit) : null
    const precision = source.precision ?? (short ? 1 : profilePrecision(device, source.parameter_uuid))
    const band = query?.error ? { ...NEUTRAL, label: "Unavailable" } : bandFor(source, measurement)
    const live = simulated || Boolean(known && measurement.quality === "good")
    return {
      source,
      query,
      measurement,
      simulated,
      presence: query?.data?.presence,
      band,
      live,
      tone: live ? profileState?.tone : undefined,
      value: !known
        ? null
        : profileState
          ? profileState.label
          : typeof measurement.value === "number"
            ? formatReading(measurement.value / (short?.factor ?? 1), precision) + (short?.letter ?? "")
            : formatReading(measurement.value, precision),
      word: Boolean(profileState) || typeof measurement?.value !== "number",
      unit: profileState ? null : short ? short.unit : unit,
    }
  }
  const all = sources.map(read)
  useWidgetSignal(readingsSignal(all))
  if (!sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>No parameters yet</EmptyTitle>
          <EmptyDescription>Add device parameters to fill the rows.</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  const failed = [...new Map(all.filter((one) => one.query?.error).map((one) => [one.source.device_uuid, one.query!])).values()]
  return (
    <div className="flex min-h-full flex-col gap-2">
      {failed.length > 0 && (
        <RequestError error={failed[0].error}>
          <Button variant="outline" size="sm" onClick={() => failed.forEach((query) => void query.refetch())}>
            Retry
          </Button>
        </RequestError>
      )}
      <RowsCard
        className="min-h-0 flex-1"
        rows={statRows(widget.config).map((row) => {
          const cells = row.sources.map((source) => all.find((item) => item.source === source)!)
          // Bars compare, so they need numbers of one unit.
          const sizes = cells.map((one) => (typeof one.measurement?.value === "number" ? Math.abs(one.measurement.value) : null))
          const comparable = row.bar && cells.length > 1 && new Set(cells.filter((_, index) => sizes[index] !== null).map((one) => one.measurement!.unit ?? one.source.unit)).size === 1
          const largest = Math.max(...sizes.map((size) => size ?? 0))
          return {
            label: row.label,
            cells: cells.map((one, index): CardCell => {
              const tone = one.live ? (one.tone ?? bandTone(one.band)) : undefined
              const alarming = tone === "critical" || tone === "warning"
              const banded = one.live && !one.tone && showBand(one.source, one.band)
              const color = tone ? TONE_COLOR[tone as StateTone] : bandColor(one.band.color)
              return {
                name: one.source.label,
                detail: oneDevice ? undefined : one.source.device_name,
                value: one.value,
                unit: one.unit ?? undefined,
                word: one.word,
                old: !one.live,
                loading: one.query?.isPending && !one.simulated,
                color: alarming ? color : undefined,
                mark: banded || one.tone ? color : undefined,
                note: banded && alarming ? one.band.label : undefined,
                share: comparable && sizes[index] !== null ? (largest > 0 ? sizes[index]! / largest : 0) : undefined,
              }
            }),
          }
        })}
        footer={<Freshness rows={all} now={now} timezone={view.timezone} />}
      />
    </div>
  )
}
