import { ColorMark } from "@iot-os/ui/components/color-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { CircleAlert } from "lucide-react"
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react"
import type { Measurement } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { StatTile } from "@iot-os/ui/components/stat-tile"
import { useWidgetSignal, WidgetFooter } from "@iot-os/ui/components/widget-card"
import { statColumns, statEms, statFit, type StatBox } from "@iot-os/ui/lib/stat"
import { cn } from "@iot-os/ui/lib/utils"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@iot-os/ui/components/empty"
import { isRuntimeUnavailable, RequestError } from "../components/forms"
import {
  appliedParameters,
  bandColor,
  bandFor,
  NEUTRAL,
  numeric,
  PRESET_LABELS,
  profilePrecision,
  seriesColor,
  sourceKey,
} from "./model"
import { displayStates, stateFor, TONE_COLOR, type StateTone } from "./profileDisplay"
import { useDevices, useHistory, useLatest, useNow, useStateHistory } from "./panelData"
import {
  BandMark,
  bandTone,
  formatReading,
  presenceLabel,
  readingsSignal,
  readingTime,
  showBand,
} from "./ReadoutPanels"
import type { PanelProps } from "./registry"
import { useConnection } from "../pwa/connection"
import {
  numberDetail,
  numberSummary,
  shortScale,
  spanWords,
  stateDetail,
  stateStrip,
  statOf,
  statSize,
  trendLimit,
  trendPoints,
} from "./stat"

export function StatusPanel({
  org,
  widget,
  view,
  window,
  simulation,
  display,
  onStatSize,
}: PanelProps) {
  const sources = widget.config.sources
  const now = useNow()
  const latest = useLatest(
    org,
    sources.map((s) => s.device_uuid),
    view.refresh,
  )
  const devices = useDevices(
    org,
    sources.map((s) => s.device_uuid),
  )
  // With no per-viewer choice, show cells unless they would scroll inside
  // the panel; then fall back to the denser table.
  const root = useRef<HTMLDivElement>(null)
  const cells = useRef<HTMLDivElement>(null)
  const [shown, setShown] = useState<"cells" | "table">("cells")
  const table = (display ?? shown) === "table"
  const overflowing = () =>
    Boolean(
      root.current &&
        cells.current &&
        cells.current.offsetHeight > root.current.clientHeight + 1,
    )
  useEffect(() => {
    const node = root.current
    if (!node || display) return
    let size = ""
    // On a new panel size, check the cells shown, or give cells a fresh try
    // after the table (the layout effect below measures them).
    const observer = new ResizeObserver(([entry]) => {
      const next = `${entry.contentRect.width}x${entry.contentRect.height}`
      if (next === size) return
      size = next
      setShown(overflowing() ? "table" : "cells")
    })
    observer.observe(node)
    return () => observer.disconnect()
  }, [display, sources.length > 0])
  useLayoutEffect(() => {
    if (!display && shown === "cells" && overflowing()) setShown("table")
  })
  const signal = sources.map((source) => {
    const query = latest(source.device_uuid)
    const measurement = query?.data?.data.find((m) => m.parameter_uuid === source.parameter_uuid)
    const simulated = simulation?.source === sourceKey(source)
    const live =
      simulated ||
      Boolean(measurement && measurement.quality === "good" && measurement.value !== null && measurement.value !== undefined)
    const parameter = appliedParameters(devices(source.device_uuid)?.data).find((p) => p.uuid === source.parameter_uuid)
    const state = live && measurement ? stateFor(displayStates(parameter), measurement.value) : undefined
    const band = simulated
      ? bandFor(source, { quality: "good", value: simulation.value } as Measurement)
      : query?.error
        ? { ...NEUTRAL, label: "Unavailable" }
        : bandFor(source, measurement)
    return { source, band, live, tone: state?.tone }
  })
  useWidgetSignal(readingsSignal(signal))
  const rows = sources.map((source) => {
    const query = latest(source.device_uuid)
    let measurement = query?.data?.data.find(
      (m) => m.parameter_uuid === source.parameter_uuid,
    )
    const simulated = simulation?.source === sourceKey(source)
    if (simulated && Number.isFinite(simulation.value))
      measurement = {
        ...measurement,
        parameter_uuid: source.parameter_uuid,
        key: "simulation",
        label: source.label,
        unit: source.unit,
        data_type: source.data_type,
        value: simulation.value,
        quality: "good",
        received_at: new Date().toISOString(),
        observed_at: new Date().toISOString(),
        historical: false,
      } as Measurement
    const precision =
      source.precision ??
      profilePrecision(devices(source.device_uuid)?.data, source.parameter_uuid)
    // State labels and tones come from the applied profile at render time.
    const parameter = appliedParameters(devices(source.device_uuid)?.data).find(
      (p) => p.uuid === source.parameter_uuid,
    )
    const profileState =
      measurement && measurement.value !== null && measurement.value !== undefined
        ? stateFor(displayStates(parameter), measurement.value)
        : undefined
    const unit = measurement?.unit ?? source.unit
    // A Stat may write a large number short; its low, high and change then use the same scale.
    const short =
      source.shorten && !profileState && typeof measurement?.value === "number"
        ? shortScale(measurement.value, unit)
        : null
    const format = (value: number) =>
      formatReading(value / (short?.factor ?? 1), short ? (source.precision ?? 1) : precision) + (short?.letter ?? "")
    return {
      source,
      query,
      measurement,
      simulated,
      states: displayStates(parameter),
      profileState,
      format,
      presence: query?.data?.presence,
      state: query?.error
        ? { ...NEUTRAL, label: "Unavailable" }
        : bandFor(source, measurement),
      value: profileState
        ? profileState.label
        : typeof measurement?.value === "number"
          ? format(measurement.value)
          : measurement
            ? formatReading(measurement.value, precision)
            : "—",
      tone: profileState?.tone,
      unit: short ? short.unit : unit,
    }
  })
  const oneDevice = new Set(sources.map((s) => s.device_uuid)).size === 1
  const several = rows.length > 1
  const config = widget.config
  const detail = statOf(config, "detail")
  const unitStyle = statOf(config, "unit_style")
  const side = statOf(config, "value_layout") === "side"
  const [tileRef, box] = useBox()
  const [listRef, list] = useBox()
  // A state (Power on) is a word; so is any reading that is not a number.
  const isWord = (row: (typeof rows)[number]) => Boolean(row.profileState) || (Boolean(row.measurement) && typeof row.measurement!.value !== "number")
  const unitOf = (row: (typeof rows)[number]) => (row.profileState ? "" : (row.unit ?? ""))
  const widths = rows.map((row) => statEms(String(row.value), isWord(row), unitOf(row), unitStyle))
  // Every value of the panel has one size, set by the widest. A text too long even for the
  // smallest size is cut short instead of shrinking its neighbours.
  const longest = box ? (box.width * (side ? 0.55 : 1)) / 20 : Infinity
  const ems = Math.max(2, ...widths.filter((width) => width <= longest))
  const fit = statFit(box ?? { width: 0, height: 0 }, {
    ems,
    size: statSize(config),
    side,
    device: !oneDevice,
    detail: detail !== "none" || rows.some((row) => row.simulated || !row.measurement),
    trend: config.trend !== false,
    beside: statOf(config, "align") === "left" ? { nameLength: Math.max(...rows.map((row) => row.source.label.length), 0) } : undefined,
  })
  const chosen = statSize(config)
  const room = box ? (box.width - 22) * (side ? 0.55 : 1) : 0
  const long = chosen && fit.size < chosen && chosen * ems > room ? String(rows[widths.indexOf(ems)]?.value ?? "") || undefined : undefined
  const measured = Boolean(box) && !table
  useEffect(() => {
    if (measured) onStatSize?.({ size: fit.size, chosen, long })
  }, [measured, fit.size, chosen, long, onStatSize])
  // The trend and the line under each value cover the dashboard's time range. They are only
  // asked for where there is room to show them, and share the chart panels' cache.
  const past = table || Boolean(fit.trend) || (fit.detail && detail !== "none")
  const numbers = sources.filter((source, index) => numeric(source) && (table || !rows[index].states.length))
  const switches = sources.filter((source) => ["boolean", "enum"].includes(source.data_type))
  const numberHistory = useHistory(org, numbers, view, window, { enabled: past })
  const stateHistory = useStateHistory(org, switches, view, window, { enabled: past && !table })
  const numbersOf = (source: (typeof sources)[number]) => numberHistory[numbers.indexOf(source)]?.data
  const statesOf = (source: (typeof sources)[number]) => stateHistory[switches.indexOf(source)]?.data
  // The footer names the time range only when a tile shows something about it.
  const covered = !table && past && sources.some((source) => numberSummary(numbersOf(source)?.series) || statesOf(source)?.timeline.some((segment) => segment.known))
  if (!sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>No parameters yet</EmptyTitle>
          <EmptyDescription>
            Add device parameters to preview their latest readings.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  // The root has the panel's size (container-type: size), so cells can
  // shrink their values on short panels and overflow can be measured.
  const frame = (children: ReactNode) => (
    <div ref={root} className="h-full min-h-24 [container-type:size]">
      <div ref={cells} className="flex min-h-full flex-col gap-2">
        {children}
        <Freshness
          rows={rows}
          now={now}
          timezone={view.timezone}
          range={covered ? (view.range.mode === "relative" ? PRESET_LABELS[view.range.preset].toLowerCase() : "chosen period") : undefined}
        />
      </div>
    </div>
  )
  // When every reading has the same quality the footer says it once; a cell repeats a
  // stale or invalid state only when its neighbours differ.
  const mixedQuality = new Set(rows.map((row) => row.simulated || row.measurement?.quality === "good")).size > 1
  if (table)
    return frame(
      // Narrow panels drop Trend, then Age; fullscreen shows every column.
      <div className="@container">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Parameter</TableHead>
            <TableHead className="hidden @md:table-cell">Trend</TableHead>
            <TableHead className="text-right">Value</TableHead>
            <TableHead>Band</TableHead>
            <TableHead className="hidden text-right @sm:table-cell">Age</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={sourceKey(row.source)}>
              <TableCell className="max-w-48">
                <span className="block truncate">{row.source.label}</span>
                {!oneDevice && (
                  <span className="block truncate text-xs text-muted-foreground">
                    {row.source.device_name}
                  </span>
                )}
              </TableCell>
              <TableCell className="hidden @md:table-cell">
                <Sparkline
                  values={numbersOf(row.source)?.series.flatMap((s) => s.points.map((p) => (typeof p.value === "number" ? p.value : null)))}
                  color={seriesColor(row.source.color)}
                />
              </TableCell>
              <TableCell className="text-right font-mono tabular-nums in-data-kiosk:text-lg">
                {row.query?.isPending && !row.simulated ? (
                  <Skeleton className="ml-auto h-4 w-12" />
                ) : (
                  <>
                    <ToneSquare tone={row.tone} />
                    {row.value}
                    {row.unit && !row.tone && (
                      <span className="ml-1 text-muted-foreground">{row.unit}</span>
                    )}
                  </>
                )}
              </TableCell>
              <TableCell>
                {showBand(row.source, row.state) && <BandMark band={row.state} />}
              </TableCell>
              <TableCell className="hidden text-right text-muted-foreground @sm:table-cell">
                {row.measurement && !row.simulated && (
                  <RelativeTime bare className="font-mono" at={readingTime(row.measurement)} now={now} timezone={view.timezone} />
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      </div>,
    )
  // One notice per panel for a runtime outage instead of one per parameter cell.
  const outage = rows.find((row) => isRuntimeUnavailable(row.query?.error))?.query?.error
  return frame(
    <>
      {outage ? (
        <RequestError error={outage}>
          <Button variant="outline" size="sm" onClick={() => rows.forEach((row) => row.query?.refetch())}>
            Retry
          </Button>
        </RequestError>
      ) : null}
      <ul
        ref={listRef}
        // Equal tiles share the panel's space. While the panel's height is being fitted to
        // its content (data-fitting) nothing stretches.
        className="grid flex-1 gap-2 in-data-fitting:flex-none"
        style={{
          gridTemplateColumns: list
            ? `repeat(${statColumns(rows.length, list.width)}, minmax(0, 1fr))`
            : "repeat(auto-fit, minmax(min(100%, 9rem), 1fr))",
          gridAutoRows: several ? "minmax(6rem, 1fr)" : "minmax(4rem, 1fr)",
        }}
      >
        {rows.map((row, index) => {
          const { source, query, measurement, simulated } = row
          const retained = Boolean(
            measurement?.last_valid_received_at && measurement.value !== null && measurement.value !== undefined,
          )
          const quiet = !simulated && (!measurement || measurement.quality !== "good")
          const live = Boolean(signal[index].live)
          const tone = live ? (row.tone ?? bandTone(row.state)) : undefined
          const alarming = tone === "critical" || tone === "warning"
          // A band in a colour of the panel's own choosing marks and tints; only the named
          // tones, whose contrast is known, colour the figure.
          const color = tone
            ? TONE_COLOR[tone as StateTone]
            : live && row.state.color !== NEUTRAL.color
              ? bandColor(row.state.color)
              : undefined
          const mode = statOf(config, "color_mode")
          const tint = mode === "background" && color && tone !== "muted" ? color : undefined
          // A state's own word is its value, so it takes only the mark.
          const banded = !row.profileState && showBand(source, row.state) && !(quiet && !mixedQuality)
          const word = banded ? row.state.label.charAt(0).toUpperCase() + row.state.label.slice(1) : undefined
          // Beside its name or in a narrow tile, the state's words take the line under the value.
          const roomy = !side && (box?.width ?? 0) >= 190
          const history = numbersOf(source)
          const states = statesOf(source)
          const words = spanWords(view)
          const about = simulated ? (
            "Simulation, not telemetry"
          ) : !measurement ? (
            isRuntimeUnavailable(query?.error) ? "No live value" : "Waiting for a reading"
          ) : quiet && mixedQuality ? (
            <span
              title={
                [
                  retained ? "Last valid value retained." : null,
                  measurement.diagnostic,
                  row.presence && row.presence !== "online" ? `Device ${presenceLabel(row.presence).toLowerCase()}.` : null,
                ].filter(Boolean).join(" ") || undefined
              }
            >
              {!roomy && word ? `${word} · ` : ""}
              <RelativeTime bare at={readingTime(measurement)} now={now} timezone={view.timezone} />
              {" ago"}
            </span>
          ) : !roomy && word && alarming ? (
            word
          ) : states ? (
            stateDetail(detail, states, measurement.value, words)
          ) : typeof measurement.value === "number" ? (
            numberDetail(detail, numberSummary(history?.series), measurement.value, words, row.format)
          ) : null
          const failed = query?.error && !isRuntimeUnavailable(query.error)
          return (
            <li
              key={sourceKey(source)}
              ref={index === 0 ? tileRef : undefined}
              aria-label={source.label}
              // The tile's size comes from the grid, never from its content, so what fits can be
              // measured. Fitting the panel's height asks the content instead.
              className="flex min-w-0 [contain:size] in-data-fitting:[contain:none]"
            >
              {query?.isPending && !simulated ? (
                <div className={cn("flex flex-1 flex-col gap-1.5", several && "rounded-[calc(var(--widget-radius)*0.6)] border border-border/70 bg-sunken px-2.5 py-2")}>
                  <span className="truncate text-meta text-muted-foreground">{source.label}</span>
                  <Skeleton className="h-8 w-24" />
                </div>
              ) : (
                <StatTile
                  framed={several}
                  className={cn(!box && "invisible", failed && "overflow-auto")}
                  name={source.label || measurement?.label || "Parameter"}
                  device={oneDevice ? null : source.device_name}
                  mark={banded || row.tone ? { color: color ?? "var(--muted-foreground)", label: roomy ? word : undefined } : null}
                  value={row.value}
                  word={isWord(row)}
                  unit={unitOf(row)}
                  valueColor={mode === "value" && alarming ? color : undefined}
                  tint={tint}
                  muted={quiet}
                  // The line keeps its place while the past loads, so the value does not jump.
                  detail={failed ? null : (about ?? "\u00a0")}
                  trend={
                    history && !row.states.length
                      ? {
                          points: trendPoints(history),
                          limit: typeof measurement?.value === "number" ? trendLimit(source, measurement.value) : null,
                          color: quiet
                            ? "var(--muted-foreground)"
                            : mode !== "none" && color && (tint || alarming)
                              ? color
                              : "var(--widget-series-1)",
                        }
                      : null
                  }
                  strip={states ? stateStrip(states, row.states) : null}
                  fit={failed ? { ...fit, trend: null } : fit}
                  look={{ align: statOf(config, "align"), layout: statOf(config, "value_layout"), unitStyle }}
                >
                  {failed && (
                    <RequestError error={query!.error}>
                      <Button variant="outline" size="sm" onClick={() => query!.refetch()}>
                        Retry latest reading
                      </Button>
                    </RequestError>
                  )}
                </StatTile>
              )}
            </li>
          )
        })}
      </ul>
    </>,
  )
}

/** The size of the element the ref is on, known before it is first painted. */
function useBox(): [(node: HTMLElement | null) => void, StatBox | null] {
  const [box, setBox] = useState<StatBox | null>(null)
  const observer = useRef<ResizeObserver | null>(null)
  const ref = useCallback((node: HTMLElement | null) => {
    observer.current?.disconnect()
    observer.current = null
    if (!node) return
    const read = () => {
      const next = { width: node.clientWidth, height: node.clientHeight }
      setBox((was) => (was?.width === next.width && was.height === next.height ? was : next))
    }
    read()
    observer.current = new ResizeObserver(read)
    observer.current.observe(node)
  }, [])
  return [ref, box]
}

/** Small trend line over the dashboard range; decorative, the table carries the values. */
function Sparkline({
  values,
  color,
}: {
  values?: Array<number | null>
  color: string
}) {
  const known = (values ?? []).filter((v): v is number => v !== null)
  if (known.length < 2) return <span className="text-xs text-muted-foreground">—</span>
  const min = Math.min(...known),
    max = Math.max(...known),
    span = max - min || 1
  const points = (values ?? [])
    .map((value, index, all) =>
      value === null
        ? null
        : `${((index / (all.length - 1)) * 80).toFixed(1)},${(18 - ((value - min) / span) * 16).toFixed(1)}`,
    )
    .filter(Boolean)
    .join(" ")
  return (
    <svg aria-hidden width="80" height="20" viewBox="0 0 80 20" className="block">
      <polyline points={points} fill="none" stroke={color} strokeWidth="1.25" />
    </svg>
  )
}

function ToneSquare({ tone }: { tone?: StateTone }) {
  if (!tone) return null
  return (
    <ColorMark className="mr-2 align-middle" color={TONE_COLOR[tone]} />
  )
}

type FreshnessRow = {
  measurement?: Measurement
  simulated: boolean
  presence?: string
}

/** One freshness line for the whole panel instead of repeating it in every cell. */
function Freshness({
  rows,
  now,
  timezone,
  range,
}: {
  rows: FreshnessRow[]
  now: number
  timezone: "browser" | "utc"
  /** The time range the trends and the lines under the values cover, when there are any. */
  range?: string
}) {
  // While the API can't be reached nothing updates, so nothing reads as live (FR-013).
  const disconnected = useConnection().state === "offline"
  const live = rows.filter((row) => row.measurement && !row.simulated)
  if (!live.length) return null
  const newest = live
    .map((row) => readingTime(row.measurement!))
    .sort()
    .at(-1)!
  const stale = live.filter((row) => row.measurement!.quality !== "good")
  const offline = live.some((row) => row.presence && row.presence !== "online")
  const diagnostics = [...new Set(stale.map((row) => row.measurement!.diagnostic).filter(Boolean))]
  const healthy = !stale.length && !offline && !disconnected
  // Invalid readings keep showing the last valid value; say so plainly.
  const retained =
    stale.length > 0 &&
    stale.every(({ measurement: m }) => m!.last_valid_received_at && m!.value !== null && m!.value !== undefined)
  // The footer stays one short line; why a reading is stale is one hover or focus away.
  const details = [
    retained ? "Showing the last valid value." : null,
    offline ? "Device offline." : null,
    ...diagnostics.map((diagnostic) => (diagnostic!.endsWith(".") ? diagnostic! : `${diagnostic}.`)),
  ].filter((detail): detail is string => Boolean(detail))
  return (
    <WidgetFooter className="justify-start">
      <StatusMark tone={healthy ? "good" : "muted"}>
        {disconnected
          ? "Not updating"
          : healthy
            ? "Live"
            : stale.length === live.length
              ? "Stale"
              : `${stale.length} of ${live.length} stale`}
      </StatusMark>
      <span>
        {healthy && "updated "}
        <RelativeTime bare className="font-mono" at={newest} now={now} timezone={timezone} />
        {" ago"}
        {range && ` · ${range}`}
      </span>
      {details.length > 0 && (
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              aria-label={`Why: ${details.join(" ")}`}
              className="inline-flex rounded-sm text-widget-limit outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {/* Blinks three times when it appears, then stays lit: noticed, never left flashing. */}
              <CircleAlert aria-hidden className="size-3.5 motion-safe:animate-[pulse_1s_ease-in-out_3]" />
            </button>
          </TooltipTrigger>
          <TooltipContent className="max-w-64">
            <div className="flex flex-col gap-0.5">
              {details.map((detail) => (
                <p key={detail}>{detail}</p>
              ))}
            </div>
          </TooltipContent>
        </Tooltip>
      )}
    </WidgetFooter>
  )
}

