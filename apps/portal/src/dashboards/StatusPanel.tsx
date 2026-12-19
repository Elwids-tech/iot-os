import { ColorMark } from "@iot-os/ui/components/color-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { CircleAlert } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react"
import type { Measurement } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import {
  useWidgetSignal,
  WidgetFooter,
  WidgetTile,
  WidgetValue,
} from "@iot-os/ui/components/widget-card"
import { cn } from "@iot-os/ui/lib/utils"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import { fillSize } from "./model"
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
  bandFor,
  NEUTRAL,
  profilePrecision,
  seriesColor,
  sourceKey,
} from "./model"
import { displayStates, stateFor, TONE_COLOR, type StateTone } from "./profileDisplay"
import { useDevices, useHistory, useLatest, useNow } from "./panelData"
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

export function StatusPanel({
  org,
  widget,
  view,
  window,
  simulation,
  display,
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
  const [fit, setFit] = useState<"cells" | "table">("cells")
  const table = (display ?? fit) === "table"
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
      setFit(overflowing() ? "table" : "cells")
    })
    observer.observe(node)
    return () => observer.disconnect()
  }, [display, sources.length > 0])
  useLayoutEffect(() => {
    if (!display && fit === "cells" && overflowing()) setFit("table")
  })
  // Table rows show a trend over the dashboard range; shares the time series cache.
  const history = useHistory(org, sources, view, window, { enabled: table })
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
  const rows = sources.map((source, index) => {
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
    return {
      source,
      query,
      measurement,
      simulated,
      presence: query?.data?.presence,
      state: query?.error
        ? { ...NEUTRAL, label: "Unavailable" }
        : bandFor(source, measurement),
      value: profileState
        ? profileState.label
        : measurement
          ? formatReading(measurement.value, precision)
          : "—",
      tone: profileState?.tone,
      unit: measurement?.unit ?? source.unit,
      trend: history[index]?.data?.series.flatMap((s) =>
        s.points.map((p) => (typeof p.value === "number" ? p.value : null)),
      ),
    }
  })
  const oneDevice = new Set(sources.map((s) => s.device_uuid)).size === 1
  // The root has the panel's size (container-type: size), so cells can
  // shrink their values on short panels and overflow can be measured.
  const frame = (children: ReactNode) => (
    <div ref={root} className="h-full min-h-24 [container-type:size]">
      <div ref={cells} className="flex min-h-full flex-col gap-2">
        {children}
        <Freshness rows={rows} now={now} timezone={view.timezone} />
      </div>
    </div>
  )
  const several = rows.length > 1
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
                <Sparkline values={row.trend} color={seriesColor(row.source.color)} />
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
        // The values share the panel's free space, so they read from across a room: one
        // value sits in the middle of it, several split it into equal tiles. While the
        // panel's height is being fitted to its content (data-fitting) nothing stretches.
        className={cn("grid flex-1 gap-2 in-data-fitting:flex-none", !several && "content-center")}
        style={{
          gridTemplateColumns:
            "repeat(auto-fit, minmax(min(100%, 9rem), 1fr))",
          gridAutoRows: several ? "minmax(6rem, 1fr)" : undefined,
        }}
      >
        {rows.map((row) => {
          const { source, query, measurement, simulated } = row
          const retained = Boolean(
            measurement?.last_valid_received_at &&
              measurement.value !== null &&
              measurement.value !== undefined,
          )
          const live = signal.find((entry) => entry.source === source)
          const critical = Boolean(live?.live && (live.tone ?? bandTone(row.state)) === "critical")
          const quiet = !simulated && (!measurement || measurement.quality !== "good")
          const Cell = several ? WidgetTile : "div"
          return (
            <li key={sourceKey(source)} aria-label={source.label} className="flex min-w-0">
              {/* A tile is a size container, so its value scales to the tile. */}
              <Cell className={cn("flex min-w-0 flex-1 flex-col gap-0.5", several && "[container-type:size]")}>
                <div className="flex flex-wrap items-start justify-between gap-x-2 text-meta text-muted-foreground">
                  <span className="min-w-0 break-words">
                    {source.label || measurement?.label || "Parameter"}
                  </span>
                  {showBand(source, row.state) && !(quiet && !mixedQuality) && <BandMark band={row.state} />}
                </div>
                {source.device_name && !oneDevice && (
                  <p className="truncate text-meta text-muted-foreground">
                    {source.device_name}
                  </p>
                )}
                {query?.isPending && !simulated ? (
                  <Skeleton className="h-8 w-24" />
                ) : (
                  <WidgetValue
                    className={cn(
                      "my-auto leading-none",
                      critical && "text-widget-critical",
                      quiet && "text-muted-foreground",
                    )}
                    // The value scales with its container: the panel for one value, its tile
                    // for several. As tall as the space allows, narrow enough for its characters.
                    style={{ fontSize: fillSize(String(row.value), row.unit && !row.tone ? row.unit : "", Boolean(row.tone), several ? 40 : 34) }}
                    value={
                      <>
                        <ToneSquare tone={row.tone} />
                        {row.value}
                        {row.unit && !row.tone && (
                          <span className="ml-[0.15em] font-sans text-[0.4em] font-normal text-muted-foreground">{row.unit}</span>
                        )}
                      </>
                    }
                  />
                )}
                {query?.error && !isRuntimeUnavailable(query.error) && (
                  <RequestError error={query.error}>
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => query.refetch()}
                    >
                      Retry latest reading
                    </Button>
                  </RequestError>
                )}
                {simulated ? (
                  <p className="text-meta text-muted-foreground">
                    Simulation, not telemetry
                  </p>
                ) : measurement && !several ? null : measurement ? (
                  // One value's age is in the footer; tiles each say their own.
                  // Freshness is summarized once per panel; details stay on hover.
                  <p
                    className="text-meta text-muted-foreground"
                    title={[
                      retained ? "Last valid value retained." : null,
                      measurement.diagnostic,
                      row.presence && row.presence !== "online" ? `Device ${presenceLabel(row.presence).toLowerCase()}.` : null,
                    ].filter(Boolean).join(" ") || undefined}
                  >
                    <RelativeTime bare className="font-mono" at={readingTime(measurement)} now={now} timezone={view.timezone} />
                    {" ago"}
                  </p>
                ) : (
                  <p className="text-meta text-muted-foreground">
                    {isRuntimeUnavailable(query?.error) ? "No live value" : "Waiting for a reading"}
                  </p>
                )}
              </Cell>
            </li>
          )
        })}
      </ul>
    </>,
  )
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
}: {
  rows: FreshnessRow[]
  now: number
  timezone: "browser" | "utc"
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

