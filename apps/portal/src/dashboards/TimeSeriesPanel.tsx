import { RelativeTime } from "@iot-os/ui/components/freshness"
import { useMemo, useState, type CSSProperties } from "react"
import { Link } from "react-router-dom"
import { EChart, timeSeriesOption, useChartTheme, type TimeLine } from "@iot-os/charts"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { useWidgetSignal } from "@iot-os/ui/components/widget-card"
import { statusOf } from "@iot-os/ui/lib/status"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@iot-os/ui/components/empty"
import { formatNumber } from "@iot-os/ui/lib/format"
import { errorMessage } from "../components/forms"
import { useCanOpenAutomations } from "./access"
import {
  comparisonText,
  deviceNames,
  drawnLimits,
  limitDevices,
  limitLabel,
  limitNote,
  panelLimits,
  treatmentText,
} from "./alertLimits"
import {
  bandColor,
  profilePrecision,
  seriesColor,
  seriesStats,
  sourceKey,
  tickFormatter,
  timeLabel,
  valueBands,
} from "./model"
import { recordedInName, useAlertLimits, useDeviceActivity, useDevices, useHistory, useLatest, useNow } from "./panelData"
import { readingTime } from "./ReadoutPanels"
import type { PanelProps } from "./registry"

const numericType = (type: string) => ["number", "integer"].includes(type)

export default function TimeSeriesPanel({
  org,
  widget,
  view,
  window,
  onZoom,
  compare = false,
  group,
  legend = true,
}: PanelProps) {
  const theme = useChartTheme()
  const sources = widget.config.sources
  const deviceIds = sources.map((s) => s.device_uuid)
  const queries = useHistory(org, sources, view, window)
  const previous = useHistory(org, sources, view, window, {
    previous: true,
    enabled: compare,
  })
  const devices = useDevices(org, deviceIds)
  const activity = useDeviceActivity(org, deviceIds)
  // When the range is empty, offer the newest reading instead of a dead end.
  const latest = useLatest(org, deviceIds, 0)
  const now = useNow()
  // Relative ranges: the axis follows the newest fetched window, so it
  // advances with every refresh instead of freezing at first render.
  const fetched = queries
    .flatMap((q) => (q.data ? [q.data] : []))
    .sort((a, b) => Date.parse(b.to) - Date.parse(a.to))[0]
  const domain = view.range.mode === "relative" && fetched ? fetched : window
  const from = Date.parse(domain.from),
    to = Date.parse(domain.to)
  const unit = sources[0]?.unit ?? ""
  const compatible = (s: { unit: string | null; data_type: string }) =>
    (s.unit ?? "") === unit && numericType(s.data_type)
  const incompatible = queries.some((q) =>
    q.data?.series.some((s) => !compatible(s)),
  )
  const retainedDays = Math.min(
    ...deviceIds.flatMap((id) => {
      const days = devices(id)?.data?.retention.days
      return days ? [days] : []
    }),
  )
  const clipped =
    Number.isFinite(retainedDays) && from < Date.now() - retainedDays * 86400000
  const name = (index: number) =>
    `${sources[index].label} · ${sources[index].device_name ?? devices(sources[index].device_uuid)?.data?.name ?? "Device"}`
  const precision = (index: number) =>
    sources[index].precision ??
    profilePrecision(
      devices(sources[index].device_uuid)?.data,
      sources[index].parameter_uuid,
    )
  const series = queries.flatMap((query, index) => {
    const versions = (query.data?.series ?? []).filter(compatible)
    return versions.map((s, version) => ({
      key: `series_${index}_${version}`,
      index,
      name: name(index) + (versions.length > 1 ? ` (version ${version + 1})` : ""),
      color: seriesColor(sources[index].color),
      points: s.points.map((p) => ({
        time: Date.parse(p.at),
        value: typeof p.value === "number" ? p.value : null,
      })),
    }))
  })
  const ghosts = compare
    ? previous.flatMap((query, index) => {
        if (!query.data) return []
        const shift = Date.parse(query.data.to) - Date.parse(query.data.from)
        return query.data.series.filter(compatible).map((s, version) => ({
          key: `previous_${index}_${version}`,
          index,
          name: `${name(index)}, previous period`,
          color: seriesColor(sources[index].color),
          points: s.points.map((p) => ({
            time: Date.parse(p.at) + shift,
            value: typeof p.value === "number" ? p.value : null,
          })),
        }))
      })
    : []
  const lines = [...series, ...ghosts]
  const thresholds = [
    ...new Map(
      sources.flatMap((s) => s.thresholds).map((t) => [t.value, t]),
    ).values(),
  ]
  const episodes = activity.alerts.filter(
    (a) =>
      a.activated_at &&
      Date.parse(a.activated_at) < to &&
      (!a.cleared_at || Date.parse(a.cleared_at) > from),
  )
  const commands = activity.commands.filter((c) => {
    const at = Date.parse(c.created_at)
    return at >= from && at <= to
  })
  // A moved device's readings from before its move, shared by where they were recorded (spec 031): shaded, the move marked.
  const earlier = queries.flatMap((query, index) => {
    const times = (query.data?.series ?? []).flatMap((s) =>
      s.points.filter((p) => p.recorded_in === "source" && p.count > 0).map((p) => Date.parse(p.at)),
    )
    if (!times.length) return []
    const device = devices(sources[index].device_uuid)?.data
    const link = device?.link?.direction === "moved_from" ? device.link : null
    return [{
      from: Math.max(from, Math.min(...times)),
      to: Math.min(to, link ? Date.parse(link.cutover_at) : Math.max(...times)),
      organization: recordedInName(device),
    }]
  })
  const hasData = series.some((s) => s.points.some((p) => p.value !== null))
  // Alert limits (spec 037): what running automations alert at on these readings, taken
  // from the automations and never from the panel's own thresholds.
  const limitsAsked = limitDevices(widget.config)
  const limitData = useAlertLimits(org, limitsAsked)
  const canOpenAutomations = useCanOpenAutomations(org)
  const severalDevices = new Set(deviceIds).size > 1
  const limits = limitsAsked.length
    ? panelLimits(sources, limitData.limits, (id) =>
        devices(id)?.data?.name ?? sources.find((s) => s.device_uuid === id)?.device_name ?? "Device")
    : []
  const drawnValues = series.flatMap((s) => s.points.flatMap((p) => (p.value === null ? [] : [p.value])))
  const limitLines = drawnLimits(
    limits,
    drawnValues.length ? { min: Math.min(...drawnValues), max: Math.max(...drawnValues) } : null,
  )
  // The chart's value axis once drawn, to say which limits fall outside it.
  const [extent, setExtent] = useState<{ min: number; max: number } | null>(null)
  const failed = queries.flatMap((query, index) =>
    query.error ? [{ query, index }] : [],
  )
  // Shade bands only when every source with thresholds shares them; mixed sets keep the dashed lines.
  const bandSets = new Map(
    sources
      .filter((s) => s.thresholds.length)
      .map((s) => [JSON.stringify([s.base, [...s.thresholds].sort((a, b) => a.value - b.value)]), s]),
  )
  const bands = bandSets.size === 1 ? valueBands([...bandSets.values()][0]) : []
  // Rebuild the chart only when what it draws changes, not on every clock tick.
  const drawn = [
    [...queries, ...previous].map((q) => q.dataUpdatedAt).join(),
    deviceIds.map((id) => devices(id)?.dataUpdatedAt ?? 0).join(),
    episodes.map((e) => `${e.uuid}:${e.cleared_at ?? ""}`).join(),
    commands.map((c) => c.uuid).join(),
    JSON.stringify(sources),
    limitLines.map((limit) => `${limit.key}:${limitLabel(limit, severalDevices)}`).join(),
  ].join("|")
  const option = useMemo(() => {
    if (!hasData) return null
    const lineIndex = new Map(lines.map((line) => [line.key, line.index]))
    const chartLines: TimeLine[] = lines.map((line) => ({
      key: line.key,
      name: line.name,
      color: line.color,
      points: line.points,
      ghost: line.key.startsWith("previous"),
    }))
    return timeSeriesOption(theme, {
      lines: chartLines,
      from,
      to,
      formatTick: tickFormatter(to - from, view.timezone),
      formatTime: (time) => timeLabel(new Date(time).toISOString(), view.timezone),
      formatValue: (value, line) =>
        `${formatNumber(value, precision(lineIndex.get(line.key) ?? 0))}${unit ? ` ${unit}` : ""}`,
      areas: [
        ...earlier.map((span) => ({ from: span.from, to: span.to, color: "var(--muted-foreground)" })),
        ...episodes.map((episode) => ({
          from: Math.max(from, Date.parse(episode.activated_at!)),
          to: Math.min(to, episode.cleared_at ? Date.parse(episode.cleared_at) : to),
          color: "var(--warning)",
        })),
      ],
      markers: [
        ...earlier.map((span) => ({ at: span.to, color: "var(--muted-foreground)" })),
        ...commands.map((command) => ({ at: Date.parse(command.created_at), color: "var(--commanded)" })),
      ],
      thresholds: thresholds.map((threshold) => ({
        value: threshold.value,
        color: bandColor(threshold.color),
        label: `${threshold.label.charAt(0).toUpperCase()}${threshold.label.slice(1)} ${formatNumber(threshold.value)}${unit ? ` ${unit}` : ""}`,
      })),
      limits: limitLines.map((limit) => ({
        value: limit.value,
        label: limitLabel(limit, severalDevices),
        clears: limit.role === "clear",
      })),
      bands: bands.map((band) => ({ from: band.from, to: band.to, color: bandColor(band.color) })),
      selectable: Boolean(onZoom),
      look: "widget",
    })
  }, [theme, drawn, hasData, from, to, compare, view.timezone, unit, Boolean(onZoom)])
  // The mark: an alert still active on these devices is the alert tone; else the first series.
  const activeAlert = episodes.some((episode) => !episode.cleared_at)
  const pending = queries.every((q) => q.isPending)
  useWidgetSignal(
    !sources.length || pending
      ? null
      : activeAlert
        ? { tone: statusOf("active", "alert").tone }
        : hasData
          ? { color: seriesColor(sources[0].color) }
          : { tone: "muted" },
  )
  if (!sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>Add parameters to preview history</EmptyTitle>
        </EmptyHeader>
      </Empty>
    )
  const columns = compare ? 5 : 4
  const row =
    "grid grid-cols-[minmax(0,1fr)_4.5rem] items-center gap-x-2 @md:grid-cols-[minmax(0,1fr)_repeat(var(--columns),4.5rem)]"
  const stat = (value: number | undefined, index: number) =>
    value === undefined ? "—" : formatNumber(value, precision(index))
  return (
    <div className="@container flex h-full min-h-56 flex-col gap-2">
      {(clipped || incompatible || earlier.length > 0) && (
        <p role="note" className="text-xs text-muted-foreground">
          {clipped &&
            `Older than ${retainedDays} days is past device retention. `}
          {incompatible &&
            "Segments with another unit or data type are left out. "}
          {earlier.length > 0 &&
            `Shaded: recorded in ${[...new Set(earlier.map((span) => span.organization))].join(", ")} before the move.`}
        </p>
      )}
      {queries.every((q) => q.isPending) ? (
        <Skeleton className="min-h-40 flex-1" />
      ) : hasData ? (
        <div className="flex min-h-40 flex-1 flex-col">
          <span className="font-mono text-meta text-muted-foreground">
            {unit || "Value"}
          </span>
          {option && (
            <EChart
              option={option}
              group={group}
              label={`${widget.title || "Time series"}: ${unit || "values"} over time`}
              className="min-h-36 w-full flex-1"
              onValueExtent={(min, max) => setExtent({ min, max })}
              onSelectRange={
                onZoom
                  ? (start, end) => onZoom(new Date(start).toISOString(), new Date(end).toISOString())
                  : undefined
              }
            />
          )}
        </div>
      ) : (
        !failed.length && (() => {
          const last = sources
            .flatMap((source) => {
              const reading = latest(source.device_uuid)?.data?.data.find(
                (m) => m.parameter_uuid === source.parameter_uuid && m.value !== null && m.value !== undefined,
              )
              return reading ? [readingTime(reading)] : []
            })
            .sort()
            .at(-1)
          const at = last ? Date.parse(last) : NaN
          const outside = Number.isFinite(at) && (at < from || at > to)
          return (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No measurements in this range</EmptyTitle>
                <EmptyDescription>
                  {outside ? (
                    <>
                      Last reading <RelativeTime bare className="font-mono" at={last!} now={now} timezone={view.timezone} /> ago.
                    </>
                  ) : (
                    "Choose another range or parameter."
                  )}
                </EmptyDescription>
              </EmptyHeader>
              {outside && onZoom && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    // Same window length, ending just after the last reading.
                    const span = Math.max(to - from, 3600000)
                    const end = Math.min(at + span * 0.1, Date.now())
                    onZoom(new Date(end - span).toISOString(), new Date(end).toISOString())
                  }}
                >
                  Show last reading
                </Button>
              )}
            </Empty>
          )
        })()
      )}
      <div
        className="text-xs"
        style={{ "--columns": columns } as CSSProperties}
      >
        {legend && hasData && (
          <div aria-hidden className={`${row} border-b border-border/70 pb-1 text-muted-foreground`}>
            <span>Series</span>
            <span className="hidden text-right @md:block">Min</span>
            <span className="hidden text-right @md:block">Avg</span>
            <span className="hidden text-right @md:block">Max</span>
            <span className="text-right">Last</span>
            {compare && <span className="hidden text-right @md:block">Prev avg</span>}
          </div>
        )}
        <ul aria-label="Chart legend">
          {legend && series.map((s) => {
            const stats = seriesStats(s.points.map((p) => p.value))
            const prev = seriesStats(
              ghosts
                .filter((g) => g.index === s.index)
                .flatMap((g) => g.points.map((p) => p.value)),
            )
            return (
              <li key={s.key} className={`${row} min-h-6`}>
                <span className="flex min-w-0 items-center gap-2">
                  <span aria-hidden className="h-[3px] w-3.5 shrink-0 rounded-full" style={{ backgroundColor: s.color }} />
                  <span className="truncate" title={s.name}>
                    {s.name}
                  </span>
                </span>
                <span className="hidden text-right font-mono tabular-nums @md:block">
                  <span className="sr-only">Min </span>
                  {stat(stats?.min, s.index)}
                </span>
                <span className="hidden text-right font-mono tabular-nums @md:block">
                  <span className="sr-only">Average </span>
                  {stat(stats?.avg, s.index)}
                </span>
                <span className="hidden text-right font-mono tabular-nums @md:block">
                  <span className="sr-only">Max </span>
                  {stat(stats?.max, s.index)}
                </span>
                <span className="text-right font-mono tabular-nums">
                  <span className="sr-only">Last </span>
                  {stat(stats?.last, s.index)}
                </span>
                {compare && (
                  <span className="hidden text-right font-mono tabular-nums @md:block">
                    <span className="sr-only">Previous average </span>
                    {stat(prev?.avg, s.index)}
                  </span>
                )}
              </li>
            )
          })}
          {failed.map(({ query, index }) => (
            <li
              key={sourceKey(sources[index])}
              className="flex flex-wrap items-center gap-x-2 gap-y-1 py-1"
            >
              <span className="text-destructive">
                {name(index)}: {errorMessage(query.error)}
              </span>
              <Button size="sm" variant="outline" onClick={() => query.refetch()}>
                Retry {sources[index].label}
              </Button>
            </li>
          ))}
          {hasData && (episodes.length > 0 || commands.length > 0) && (
            <li className="mt-1 flex flex-wrap gap-x-4 border-t border-border/70 pt-1.5 text-muted-foreground">
              {episodes.length > 0 && (
                <span className="flex items-center gap-1.5">
                  <ColorMark className="bg-warning/40" />
                  {episodes.length === 1 ? "1 alert episode" : `${episodes.length} alert episodes`}
                </span>
              )}
              {commands.length > 0 && (
                <span className="flex items-center gap-1.5">
                  <span aria-hidden className="h-2 border-l border-dashed border-commanded" />
                  {commands.length === 1 ? "1 command" : `${commands.length} commands`}
                </span>
              )}
            </li>
          )}
        </ul>
        {limitData.unavailable && limitsAsked.length > 0 ? (
          <p role="status" className="mt-1 border-t pt-1 text-muted-foreground">
            Alert limits are unavailable.
          </p>
        ) : (
          limits.length > 0 && (
            <div className="mt-1 border-t pt-1">
              <p aria-hidden className="pb-0.5 text-muted-foreground">Alert limits · current rules</p>
              <ul aria-label="Alert limits, current rules">
                {limits.map((limit) => {
                  const note = limitNote(limit, limitLines, hasData ? extent : null)
                  const treatment = treatmentText(limit)
                  return (
                    <li key={limit.key} className="flex min-h-6 flex-wrap items-center gap-x-2">
                      <svg aria-hidden width="16" height="8" className="shrink-0">
                        <path
                          d="M0 4H16"
                          stroke="currentColor"
                          strokeWidth={limit.role === "clear" ? 1.5 : 2}
                          strokeDasharray={limit.role === "clear" ? "1 3" : "7 2 2 2"}
                        />
                      </svg>
                      {canOpenAutomations ? (
                        <Link
                          to={`/organizations/${encodeURIComponent(org)}/automation/${encodeURIComponent(limit.workflow_uuid)}`}
                          className="min-w-0 truncate font-medium underline decoration-border underline-offset-2 hover:decoration-foreground"
                          title={`Open ${limit.workflow_name}`}
                        >
                          {limit.workflow_name}
                        </Link>
                      ) : (
                        <span className="min-w-0 truncate font-medium" title={limit.workflow_name}>
                          {limit.workflow_name}
                        </span>
                      )}
                      <span className="font-mono tabular-nums">{comparisonText(limit)}</span>
                      {severalDevices && <span className="text-muted-foreground">{deviceNames(limit.devices)}</span>}
                      {treatment && <span className="text-muted-foreground">{treatment}</span>}
                      {limit.state === "suspended" ? (
                        <span className="flex items-center gap-1.5 text-muted-foreground">
                          <Status value="suspended" domain="automation" />
                          not checking
                        </span>
                      ) : (
                        note && <span className="text-muted-foreground">{note}</span>
                      )}
                    </li>
                  )
                })}
              </ul>
            </div>
          )
        )}
      </div>
    </div>
  )
}
