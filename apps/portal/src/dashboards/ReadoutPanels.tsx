import { ColorMark } from "@iot-os/ui/components/color-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { useEffect, useMemo, useRef, useState } from "react"
import { Link } from "react-router-dom"
import {
  EChart,
  gaugeAspect,
  gaugeCentre,
  gaugeEndInset,
  gaugeLimitAnchor,
  gaugeOption,
  gaugeThickness,
  useChartTheme,
} from "@iot-os/charts"
import type {
  DashboardBand,
  DashboardSource,
  DashboardView,
  Measurement,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import {
  Status,
  StatusMark,
  type StatusTone,
} from "@iot-os/ui/components/status-mark"
import { statusOf } from "@iot-os/ui/lib/status"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import { formatNumber } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"
import {
  WidgetFooter,
  WidgetValue,
  useWidgetSignal,
  type WidgetSignal,
} from "@iot-os/ui/components/widget-card"
import { RequestError } from "../components/forms"
import { devicePath, formatValue } from "../devices/shared"
import {
  bandColor,
  bandFor,
  gaugeSegments,
  NEUTRAL,
  appliedParameters,
  profilePrecision,
  seriesColor,
  sourceKey,
  TONE_BANDS,
} from "./model"
import { useDevices, useLatest, useNow } from "./panelData"
import type { PanelProps } from "./registry"
import { displayStates, stateFor, TONE_COLOR } from "./profileDisplay"

export function formatReading(value: unknown, precision?: number) {
  return typeof value === "number"
    ? formatNumber(value, precision)
    : formatValue(value)
}

/** A threshold band: its colour as a square plus its label. */
export function BandMark({ band }: { band: DashboardBand }) {
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
      <ColorMark color={bandColor(band.color)} />
      {band.label.charAt(0).toUpperCase() + band.label.slice(1)}
    </span>
  )
}

/** Bands matter when the source has thresholds or a quality problem; the plain base band is noise. */
export const showBand = (source: DashboardSource, band: DashboardBand) =>
  source.thresholds.length > 0 || band.label !== source.base.label


export const presenceTone = (presence?: string): StatusTone =>
  presence === "online" ? "good" : presence === "offline" ? "critical" : "muted"
export const presenceLabel = (presence?: string) =>
  presence === "online" ? "Online" : presence === "offline" ? "Offline" : "Unknown"

/** Latest reading, band and display precision per source. */
function useReadings(org: string, sources: DashboardSource[], view: DashboardView) {
  const latest = useLatest(
    org,
    sources.map((s) => s.device_uuid),
    view.refresh,
  )
  const devices = useDevices(
    org,
    sources.map((s) => s.device_uuid),
  )
  return sources.map((source) => {
    const query = latest(source.device_uuid)
    const reading = query?.data?.data.find(
      (m) => m.parameter_uuid === source.parameter_uuid,
    )
    return {
      source,
      query,
      reading,
      presence: query?.data?.presence,
      band: query?.error
        ? { ...NEUTRAL, label: "Unavailable" }
        : bandFor(source, reading),
      precision:
        source.precision ??
        profilePrecision(devices(source.device_uuid)?.data, source.parameter_uuid),
      // The profile's label and tone for enum and boolean values, read at render time.
      state:
        reading && reading.value !== null && reading.value !== undefined
          ? stateFor(
              displayStates(
                appliedParameters(devices(source.device_uuid)?.data).find(
                  (p) => p.uuid === source.parameter_uuid,
                ),
              ),
              reading.value,
            )
          : undefined,
    }
  })
}

/** Receipt of the value shown: the retained valid value when the latest sample was invalid. */
export const readingTime = (reading: Measurement) =>
  reading.last_valid_received_at &&
  reading.value !== null &&
  reading.value !== undefined
    ? reading.last_valid_received_at
    : reading.received_at

/** The kit tone of a band whose colour is one of the named tone colours, else none. */
export function bandTone(band: DashboardBand): StatusTone | undefined {
  const color = band.color.toLowerCase()
  return (Object.keys(TONE_BANDS) as (keyof typeof TONE_BANDS)[]).find((tone) => TONE_BANDS[tone] === color)
}

/**
 * The card's mark for readings in bands: the worst named tone, washed when critical;
 * else the first band's own colour, or the first series when no band is set; muted
 * when nothing reads.
 */
export function readingsSignal(
  rows: { source: DashboardSource; band: DashboardBand; live: boolean; tone?: StatusTone }[],
): WidgetSignal | null {
  if (!rows.length) return null
  if (!rows.some((row) => row.live)) return { tone: "muted" }
  // A profile state's tone (an enum or boolean value) says more than the band.
  const tones = rows.flatMap((row) => (row.live ? [row.tone ?? bandTone(row.band)] : []))
  for (const tone of ["critical", "warning", "good", "info"] as const)
    if (tones.includes(tone)) return { tone, alarm: tone === "critical" }
  const first = rows.find((row) => row.live)!
  return { color: first.band.color === NEUTRAL.color ? seriesColor(first.source.color) : bandColor(first.band.color) }
}

/**
 * The arc of one gauge, with a thin tick at each range limit and, unless the panel hides
 * them, each limit's value outside the ring. The value and the scale's ends around it are
 * HTML too. It fills its positioned parent, a box of gaugeAspect("widget").
 */
function GaugeArc({
  source,
  min,
  max,
  value,
  band,
  quiet,
  labels,
}: {
  source: DashboardSource
  min: number
  max: number
  value: number | null
  band: DashboardBand
  /** A stale or invalid reading: the arc keeps its range's colour but fades. */
  quiet: boolean
  /** Whether each range's limit is written outside the ring; the panel's "Show range values" setting. */
  labels: boolean
}) {
  const theme = useChartTheme()
  const segments = gaugeSegments(source, min, max)
  // The arc thickens with the gauge; thickness moves in steps, so a resize redraws rarely.
  const box = useRef<HTMLDivElement>(null)
  const [thickness, setThickness] = useState<number>()
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) =>
      setThickness(gaugeThickness(entry.contentRect.width)),
    )
    observer.observe(box.current!)
    return () => observer.disconnect()
  }, [])
  const inside = source.thresholds.filter((threshold) => threshold.value > min && threshold.value < max)
  const limits = inside.map((threshold) => (threshold.value - min) / (max - min || 1))
  const option = useMemo(
    () =>
      gaugeOption(theme, {
        look: "widget",
        min,
        max,
        value,
        thickness,
        // The filled arc takes the colour of the range the value is in, faded when the
        // reading is stale or invalid; a gauge without ranges uses its series colour.
        color: band.color === NEUTRAL.color ? seriesColor(source.color) : bandColor(band.color),
        faded: quiet,
        bands: segments.map((segment) => ({
          to: segment.to / 100,
          color: bandColor(segment.color),
          neutral: segment.color === NEUTRAL.color,
        })),
        limits,
      }),
    [theme, min, max, value, thickness, quiet, band.color, source.color, JSON.stringify(segments), limits.join()],
  )
  return (
    <>
      {/* Out of flow, so the chart's last drawn size never holds the box open while it shrinks. */}
      <div ref={box} className="absolute inset-0 overflow-hidden">
        <EChart option={option} label={`${source.label} gauge`} className="size-full" />
      </div>
      {/* Each range's lower bound, outside the ring at its tick, so a reading shows which
          limit it has passed. Shifted by half its own size away from the centre, the text
          stays clear of the ring at any angle. The panel can hide them. */}
      {labels &&
        inside.map((threshold, index) => {
          const anchor = gaugeLimitAnchor(limits[index])
          return (
            <span
              key={threshold.value}
              data-gauge-limit
              className="absolute font-mono text-meta leading-none whitespace-nowrap text-muted-foreground tabular-nums"
              style={{
                left: `${anchor.left * 100}%`,
                top: `${anchor.top * 100}%`,
                transform: `translate(calc(-50% + ${(anchor.dx * 50).toFixed(2)}%), calc(-50% + ${(anchor.dy * 50).toFixed(2)}%))`,
              }}
            >
              {formatNumber(threshold.value)}
            </span>
          )
        })}
    </>
  )
}

const WIDGET_GAUGE = gaugeAspect("widget")
const WIDGET_END = gaugeEndInset()

export function GaugePanel({ org, widget, view }: PanelProps) {
  const now = useNow()
  const min = widget.config.min ?? 0,
    max = widget.config.max ?? 100
  const rows = useReadings(org, widget.config.sources, view)
  useWidgetSignal(
    readingsSignal(
      rows.map(({ source, band, reading }) => ({
        source,
        band,
        live: typeof reading?.value === "number" && reading.quality === "good",
      })),
    ),
  )
  if (!rows.length)
    return (
      <p className="text-body text-muted-foreground">
        Add numeric parameters to preview the gauge.
      </p>
    )
  const several = rows.length > 1
  return (
    // Gauges share the panel's height, so they grow and shrink with it.
    <ul
      className="grid h-full gap-3"
      style={{
        gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 12rem), 1fr))",
        gridAutoRows: "minmax(min-content, 1fr)",
      }}
    >
      {rows.map(({ source, query, reading, band, precision }) => {
        const value =
          typeof reading?.value === "number" ? reading.value : null
        const quiet = Boolean(reading && reading.quality !== "good")
        const tone = quiet || value === null ? undefined : bandTone(band)
        // The range the value falls in, even for a stale reading, whose band names its quality.
        const range = value === null ? band : bandFor(source, { ...reading!, quality: "good" })
        return (
          <li key={sourceKey(source)} className="flex min-w-0 flex-col gap-1">
            {several && (
              <p className="truncate text-meta text-muted-foreground">{source.label}</p>
            )}
            {/* The space left in the cell (container-type: size); the gauge and its
                range take the largest width that keeps the arc's shape. */}
            <div className="flex min-h-28 flex-1 justify-center [container-type:size]">
              <div
                className="flex flex-col"
                style={{ width: `min(100cqw, (100cqh - 1.25rem) * ${WIDGET_GAUGE})` }}
              >
                {/* The meter carries the value for assistive technology; the arc inside it is presentational. */}
                <div
                  role="meter"
                  aria-label={source.label}
                  aria-valuemin={min}
                  aria-valuemax={max}
                  aria-valuenow={value ?? undefined}
                  aria-valuetext={
                    value === null
                      ? "No reading"
                      : `${formatNumber(value, precision)}${source.unit ? " " + source.unit : ""}, ${band.label}`
                  }
                  className="relative [container-type:inline-size]"
                  style={{ aspectRatio: WIDGET_GAUGE }}
                >
                  <GaugeArc source={source} min={min} max={max} value={value} band={range} quiet={quiet} labels={widget.config.range_labels !== false} />
                  {/* The value sits at the arc's centre and scales with the gauge's width. */}
                  <div
                    className="absolute inset-x-0 flex -translate-y-1/2 flex-col items-center"
                    style={{ top: `${gaugeCentre("widget") * 100}%` }}
                  >
                    {query?.isPending ? (
                      <Skeleton className="h-[1em] w-[3em] text-[length:clamp(1.25rem,16cqw,5rem)]" />
                    ) : (
                      <p
                        className={cn(
                          "font-mono text-[length:clamp(1.25rem,16cqw,5rem)] leading-none font-medium whitespace-nowrap tabular-nums",
                          quiet || value === null ? "text-muted-foreground" : tone === "critical" && "text-widget-critical",
                        )}
                      >
                        {/* Keyed by the shown text so a changed reading remounts and runs one highlight. */}
                        <span
                          key={value === null ? "—" : formatNumber(value, precision)}
                          className="-mx-1 rounded-sm px-1 motion-safe:animate-value-flash"
                        >
                          {value === null ? "—" : formatNumber(value, precision)}
                        </span>
                      </p>
                    )}
                    {/* The unit sits under the value. A stale reading says so in the footer. */}
                    {source.unit && (
                      <p className="mt-1 max-w-[60cqw] truncate text-[length:clamp(0.75rem,5cqw,1.125rem)] text-muted-foreground">
                        {source.unit}
                      </p>
                    )}
                    {/* With one source the subtitle names the device; with several, each gauge does. */}
                    {several && source.device_name && (
                      <p className="max-w-[60cqw] truncate text-meta text-muted-foreground">{source.device_name}</p>
                    )}
                  </div>
                </div>
                {/* The scale's ends, each centred under its end of the arc and clear of it. */}
                <div className="relative mt-1 h-4 font-mono text-meta text-muted-foreground tabular-nums">
                  <span className="absolute -translate-x-1/2" style={{ left: `${WIDGET_END * 100}%` }}>{formatNumber(min)}</span>
                  <span className="absolute -translate-x-1/2" style={{ left: `${(1 - WIDGET_END) * 100}%` }}>{formatNumber(max)}</span>
                </div>
              </div>
            </div>
            {query?.error && (
              <RequestError error={query.error}>
                <Button variant="outline" size="sm" onClick={() => query.refetch()}>
                  Retry latest reading
                </Button>
              </RequestError>
            )}
            <WidgetFooter>
              {reading && value !== null && !quiet ? (
                showBand(source, band) ? <BandMark band={band} /> : <span />
              ) : (
                <StatusMark tone="muted">{query?.error ? "Unavailable" : quiet ? band.label.charAt(0).toUpperCase() + band.label.slice(1) : "No data"}</StatusMark>
              )}
              {reading && (
                <span className="whitespace-nowrap">
                  <RelativeTime bare className="font-mono" at={readingTime(reading)} now={now} timezone={view.timezone} />
                  {" ago"}
                </span>
              )}
            </WidgetFooter>
          </li>
        )
      })}
    </ul>
  )
}

export function TablePanel({ org, widget, view }: PanelProps) {
  const now = useNow()
  const rows = useReadings(org, widget.config.sources, view)
  useWidgetSignal(
    readingsSignal(
      rows.map(({ source, band, reading, state }) => ({
        source,
        band,
        tone: state?.tone,
        live: Boolean(reading && reading.quality === "good" && reading.value !== null && reading.value !== undefined),
      })),
    ),
  )
  if (!rows.length)
    return (
      <p className="text-sm text-muted-foreground">
        Add parameters to preview the table.
      </p>
    )
  return (
    // Narrow panels drop Band, then Age; fullscreen shows every column.
    <div className="@container">
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Device</TableHead>
          <TableHead>Parameter</TableHead>
          <TableHead className="text-right">Value</TableHead>
          <TableHead className="hidden @lg:table-cell">Band</TableHead>
          <TableHead className="hidden text-right @md:table-cell">Age</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(({ source, query, reading, band, precision, state }) => (
          <TableRow key={sourceKey(source)}>
            {/* The link truncates itself, so its phone hit area isn't clipped by the cell. */}
            <TableCell className="max-w-40">
              <Link
                className="inline-block max-w-full truncate align-bottom hover:underline block-link-target"
                to={devicePath(org, source.device_uuid)}
              >
                {source.device_name ?? "Device"}
              </Link>
            </TableCell>
            <TableCell className="max-w-48 truncate">{source.label}</TableCell>
            <TableCell className="text-right font-mono tabular-nums">
              {query?.isPending ? (
                <Skeleton className="ml-auto h-4 w-12" />
              ) : (
                <>
                  {state?.tone && (
                    <ColorMark className="mr-2 align-middle" color={TONE_COLOR[state.tone]} />
                  )}
                  {state ? state.label : reading ? formatReading(reading.value, precision) : "—"}
                  {source.unit && !state && (
                    <span className="ml-1 text-muted-foreground">{source.unit}</span>
                  )}
                </>
              )}
            </TableCell>
            <TableCell className="hidden @lg:table-cell">
              {showBand(source, band) && <BandMark band={band} />}
            </TableCell>
            <TableCell className="hidden text-right text-muted-foreground @md:table-cell">
              {reading && (
                <RelativeTime bare className="font-mono" at={readingTime(reading)} now={now} timezone={view.timezone} />
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
    </div>
  )
}

/** Plain text, rendered as text (never HTML). */
export function TextPanel({ widget }: PanelProps) {
  // A note has no state: a quiet mark.
  useWidgetSignal({ tone: "muted" })
  return widget.config.text?.trim() ? (
    <p className="text-body leading-relaxed break-words whitespace-pre-wrap">
      {widget.config.text}
    </p>
  ) : (
    <p className="text-sm text-muted-foreground">Enter text to preview it.</p>
  )
}

export function DeviceHealthPanel({ org, widget, view }: PanelProps) {
  const now = useNow()
  const entries = widget.config.devices ?? []
  const devices = useDevices(
    org,
    entries.map((d) => d.device_uuid),
    view.refresh ? Math.max(view.refresh, 10) * 1000 : 30000,
  )
  const presences = entries.map(
    (entry) => devices(entry.device_uuid)?.data?.presence,
  )
  const online = presences.filter((p) => p === "online").length
  const offline = presences.filter((p) => p === "offline").length
  useWidgetSignal(
    !entries.length
      ? null
      : { tone: offline ? statusOf("offline").tone : online === entries.length ? statusOf("online").tone : "muted" },
  )
  if (!entries.length)
    return (
      <p className="text-body text-muted-foreground">
        Add devices to preview their health.
      </p>
    )
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-2">
        <WidgetValue
          value={
            <>
              {online}
              <span className="text-muted-foreground"> / {entries.length}</span>
            </>
          }
        />
        <p className="text-meta text-muted-foreground">
          online{offline ? ` · ${offline} offline` : ""}
        </p>
      </div>
      {/* One segment per device: filled while it is online. */}
      <div aria-hidden className="flex gap-1">
        {presences.map((presence, index) => (
          <span
            key={entries[index].device_uuid}
            className={cn(
              "h-2 flex-1 rounded-[3px]",
              presence === "online" ? "widget-glow bg-current text-widget-ok" : "border border-muted-foreground/60",
            )}
          />
        ))}
      </div>
      <ul className="flex flex-col">
        {entries.map((entry) => {
          const query = devices(entry.device_uuid)
          const device = query?.data
          return (
            <li
              key={entry.device_uuid}
              className="flex min-h-(--row-h) items-center gap-3 border-t border-border/70 py-1 text-body"
            >
              <div className="flex min-w-0 flex-1 flex-col">
                <Link
                  className="truncate font-medium hover:underline block-link-target"
                  to={devicePath(org, entry.device_uuid)}
                >
                  {device?.name ?? entry.device_name ?? "Device"}
                </Link>
                {query?.error ? (
                  <Status value="unavailable" className="text-meta" />
                ) : query?.isPending ? (
                  <Skeleton className="h-4 w-16" />
                ) : (
                  <Status value={device?.presence ?? "unknown"} className="text-meta" />
                )}
              </div>
              <span className="shrink-0 text-right text-meta text-muted-foreground">
                {device?.last_seen_at && (
                  <>
                    <RelativeTime bare className="font-mono" at={device.last_seen_at} now={now} timezone={view.timezone} />
                    {" ago"}
                  </>
                )}
              </span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
