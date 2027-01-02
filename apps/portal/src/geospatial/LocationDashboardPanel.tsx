import { lazy, Suspense, useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import { ChevronDownIcon, MinusIcon, PlusIcon, XIcon } from "lucide-react"
import type { Map as MapLibreMap } from "maplibre-gl"
import { ApiError, type LocationMapDevice, type LocationMapSnapshot, type TrailWindow } from "@iot-os/api-client"
import { useChartTheme } from "@iot-os/charts"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Switch } from "@iot-os/ui/components/switch"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark"
import { WidgetFooter, WidgetTile } from "@iot-os/ui/components/widget-card"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@iot-os/ui/components/empty"
import { formatDateTime } from "@iot-os/ui/lib/format"
import { humanize, statusOf } from "@iot-os/ui/lib/status"
import { cn } from "@iot-os/ui/lib/utils"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import type { PanelProps } from "../dashboards/registry"
import { telemetryRequest } from "../dashboards/requests"
import { TONE_COLOR } from "../dashboards/profileDisplay"
import { useNow } from "../dashboards/panelData"
import type { LocationMapPadding, LocationMapPalette } from "./LocationMap"
const LocationMap = lazy(() => import("./LocationMap").then((module) => ({ default: module.LocationMap })))

type FenceState = "inside" | "outside" | "wandering" | "stale" | "unknown"
const STATES: FenceState[] = ["inside", "outside", "wandering", "stale", "unknown"]
/** The details card's width (w-72), and the room the map leaves for it beside the devices. */
const CARD_WIDTH = 288
/** Below this map width the card spans the map instead of sitting beside the devices. */
const WIDE = 640

/** Where a device is against the fence, as the map colours it. */
function fenceState(device: LocationMapDevice): FenceState {
  if (!device.latest?.live_eligible)
    return device.latest?.reason === "stale" || device.latest?.reason === "stale_evidence" ? "stale" : "unknown"
  if (device.wandering) return "wandering"
  return device.condition === "inside" || device.condition === "outside" ? device.condition : "unknown"
}

const toneColor = (tone: StatusTone) => TONE_COLOR[tone === "commanded" ? "info" : tone]

/** "a", "a or b", "a, b or c". */
const either = (items: string[]) =>
  items.length < 2 ? items.join("") : `${items.slice(0, -1).join(", ")} or ${items.at(-1)}`

/** Controls floating over the map: a quiet glass chip that keeps the map readable around it. */
const FLOAT = "rounded-box border border-border/70 bg-popover/90 text-popover-foreground shadow-raised backdrop-blur-sm"

export function LocationDashboardPanel({ org, widget, view }: PanelProps) {
  const controlId = useId()
  const cardId = useId()
  const now = useNow()
  const theme = useChartTheme()
  const [showTrails, setShowTrails] = useState(widget.config.show_trails ?? true)
  const [trailWindow, setTrailWindow] = useState<TrailWindow>(widget.config.trail_window ?? "24h")
  useEffect(() => setShowTrails(widget.config.show_trails ?? true), [widget.config.show_trails])
  useEffect(() => setTrailWindow(widget.config.trail_window ?? "24h"), [widget.config.trail_window])
  const devices = widget.config.location_device_uuids ?? []
  // Nothing is selected at first: the whole panel is map until a device is chosen.
  const [selected, setSelected] = useState<string | null>(null)
  const [expanded, setExpanded] = useState(false)
  // Stable, so the map doesn't redraw its markers and refit on every render.
  const select = useCallback((device: string) => { setSelected(device); setExpanded(false) }, [])
  const [map, setMap] = useState<MapLibreMap | null>(null)
  const [attribution, setAttribution] = useState("")
  const frame = useRef<HTMLDivElement>(null)
  const [wide, setWide] = useState(true)
  const query = useQuery({
    queryKey: ["dashboard-location-map", org, devices, widget.config.geofence_uuid, showTrails, trailWindow],
    queryFn: ({ signal }) => telemetryRequest(signal, () => api.locationMap(org, { device_uuids: devices,
      geofence_uuid: widget.config.geofence_uuid, include_trails: showTrails,
      trail_window: trailWindow }, signal)),
    enabled: devices.length > 0,
    refetchInterval: view.refresh ? view.refresh * 1000 : false,
    refetchIntervalInBackground: false,
  })
  // The map read last stays in view while another is read, which would otherwise start it over, and
  // when a later read of the same devices fails. Not once the API refuses this person their positions.
  const of = JSON.stringify([org, devices, widget.config.geofence_uuid])
  const last = useRef<{ of: string; data: LocationMapSnapshot }>(undefined)
  if (query.isSuccess) last.current = { of, data: query.data }
  else if (query.isError && (last.current?.of !== of || isRefused(query.error))) last.current = undefined
  const data = last.current?.data
  const ready = Boolean(data)
  useEffect(() => {
    const element = frame.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => setWide(entry.contentRect.width >= WIDE))
    observer.observe(element)
    return () => observer.disconnect()
  }, [ready])
  const counts = useMemo(() => {
    const result: Record<FenceState, number> = { inside: 0, outside: 0, wandering: 0, stale: 0, unknown: 0 }
    for (const device of data?.devices ?? []) result[fenceState(device)]++
    return result
  }, [data])
  // The map paints in the same status colours as the counts over it, and its trails in the series colours.
  const dark = typeof document !== "undefined" && document.documentElement.classList.contains("dark")
  const palette = useMemo<LocationMapPalette>(() => ({
    marker: (device) => theme.color(toneColor(statusOf(fenceState(device), "geofence").tone)),
    fence: theme.color("var(--widget-ok)"),
    trails: [1, 2, 3, 4, 5, 6].map((slot) => theme.color(`var(--widget-series-${slot})`)),
    dim: dark ? "dark" : "light",
  }), [theme, dark])
  const current = data?.devices.find((device) => device.device_uuid === selected)
  // Room for the counts above and the trail controls below; beside an open card, room for it too.
  const padding = useMemo<LocationMapPadding>(
    () => ({ top: 64, bottom: 64, left: 40, right: current && wide ? CARD_WIDTH + 40 : 40 }),
    [current, wide],
  )
  if (!devices.length) return <Empty><EmptyHeader><EmptyTitle>No GPS devices selected</EmptyTitle><EmptyDescription>Edit this panel and choose up to 100 location-enabled devices.</EmptyDescription></EmptyHeader></Empty>
  if (!data && query.error) return <RequestError error={query.error}><Button variant="outline" size="sm" onClick={() => query.refetch()}>Retry map</Button></RequestError>
  if (!data) return <Skeleton className="h-96 w-full" />
  // By when it failed: the error itself is cleared while a period that was never read is tried again.
  const failed = query.errorUpdatedAt > query.dataUpdatedAt
  const fence = data.geofence
  const currentIndex = current ? data.devices.indexOf(current) : -1
  const shown = STATES.filter((state) => counts[state] > 0)
  const none = STATES.filter((state) => !counts[state]).map((state) => statusOf(state, "geofence").label.toLowerCase())
  const live = data.devices.some((device) => device.latest?.live_eligible)
  const latest = data.devices.map((device) => device.latest?.received_at).filter(Boolean).sort().at(-1)
  const status = current ? statusOf(fenceState(current), "geofence") : null
  return <section className="flex h-full min-h-0 flex-col gap-2" aria-label="GPS monitoring map">
    <div ref={frame} className="relative min-h-72 flex-1 overflow-hidden rounded-[calc(var(--widget-radius)*0.6)] border border-border/70">
      <Suspense fallback={<Skeleton className="absolute inset-0" />}>
        <LocationMap bare onMap={setMap} onAttribution={setAttribution} padding={padding}
          devices={data.devices} polygon={fence?.geometry.coordinates} fenceLabel={fence?.name}
          selected={current?.device_uuid} onSelect={select}
          showLabels={widget.config.show_labels ?? true} palette={palette} className="absolute inset-0 rounded-none border-0" />
      </Suspense>
      {/* Everything over the map lets clicks through to it, except the controls themselves. */}
      <div className="pointer-events-none absolute inset-2.5 flex flex-col gap-2">
        <div className="flex flex-wrap items-start justify-between gap-2 *:pointer-events-auto">
          {/* Each count is also the legend: its mark is the colour of those devices on the map. */}
          <ul className={cn(FLOAT, "flex flex-wrap items-center gap-1.5 p-1.5 pr-2.5 text-meta")} aria-label="Devices by geofence state">
            {shown.map((state) => {
              const { tone, label } = statusOf(state, "geofence")
              const color = toneColor(tone)
              return <li key={state} className="rounded-full border px-2 py-0.5" style={{
                borderColor: `color-mix(in srgb, ${color} 40%, transparent)`,
                background: `color-mix(in srgb, ${color} 14%, transparent)`,
              }}>
                <StatusMark tone={tone}><span className="font-mono tabular-nums">{counts[state]}</span> {label.toLowerCase()}</StatusMark>
              </li>
            })}
            {none.length > 0 && <li className="text-muted-foreground">None {either(none)}</li>}
          </ul>
          {fence && <Button asChild size="sm" variant="outline" className={cn(FLOAT, "hover:bg-popover")}>
            <Link to={`/organizations/${encodeURIComponent(org)}/geofences/${encodeURIComponent(fence.uuid)}`}>Edit geofence</Link>
          </Button>}
        </div>
        {current && status && <section id={cardId} aria-label={`${current.device_name} details`}
          onKeyDown={(event) => event.key === "Escape" && setSelected(null)}
          className={cn(FLOAT, "pointer-events-auto flex min-h-0 shrink flex-col gap-2 self-end overflow-auto p-3", wide ? "w-72" : "w-full")}>
          <div className="flex items-center gap-2">
            <p className="min-w-0 truncate text-heading" title={current.device_name}>{current.device_name}</p>
            <StatusMark tone={status.tone} className="text-meta">{status.label}</StatusMark>
            <Button variant="ghost" size="icon-sm" className="ml-auto" aria-label="Close details" onClick={() => setSelected(null)}><XIcon /></Button>
          </div>
          <dl className="grid grid-cols-3 gap-1.5">
            <Fact term="Age">{current.latest?.received_at ? <RelativeTime bare at={current.latest.received_at} now={now} timezone={view.timezone} /> : "—"}</Fact>
            <Fact term="Accuracy">{current.latest?.point?.accuracy_metres == null ? "—" : `${current.latest.point.accuracy_metres} m`}</Fact>
            <Fact term="Alert">{current.active_alert ? <StatusMark tone={statusOf("active", "alert").tone}>Active</StatusMark> : "None"}</Fact>
          </dl>
          {expanded && <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-meta">
            <Detail term="Observed"><Time at={current.latest?.observed_at} timezone={view.timezone} /></Detail>
            <Detail term="Received"><Time at={current.latest?.received_at} timezone={view.timezone} /></Detail>
            <Detail term="Geofence">{fence ? `${humanize(current.condition)} ${fence.name}` : "No geofence"}</Detail>
            <Detail term="On the device">{current.deployment_status === "applied" ? "Geofence applied" : current.deployment_status ? humanize(current.deployment_status) : "Watch only"}</Detail>
            <Detail term="Trail">
              {/* A dashed swatch in the trail's colour, as the map draws it. */}
              <span className="inline-flex items-center gap-1.5">
                <span aria-hidden className="w-3.5 border-t-2 border-dashed" style={{ borderColor: palette.trails[Math.max(0, currentIndex) % palette.trails.length] }} />
                <span className="font-mono">{!showTrails ? "Off" : `${data.trail_window} · ${current.trail.segments.reduce((total, segment) => total + segment.length, 0)}${current.trail.sampled ? "+" : ""} points`}</span>
              </span>
            </Detail>
            <Detail term="Eligibility">{current.latest ? humanize(current.latest.reason) : "No committed location"}</Detail>
          </dl>}
          <Button variant="ghost" size="sm" aria-expanded={expanded} onClick={() => setExpanded((open) => !open)}>
            {expanded ? "Fewer details" : "All details"}<ChevronDownIcon className={cn("transition-transform", expanded && "rotate-180")} />
          </Button>
        </section>}
        <div className="mt-auto flex flex-wrap items-end justify-between gap-2 *:pointer-events-auto">
          <div className={cn(FLOAT, "flex items-center gap-2 p-1 pl-2.5 max-md:max-w-full max-md:flex-wrap")}>
            <Switch size="sm" id={controlId} aria-label="Movement trails" checked={showTrails} onCheckedChange={setShowTrails} />
            <label htmlFor={controlId} className="text-meta">Trails</label>
            <span aria-hidden className="w-3.5 border-t-2 border-dashed border-muted-foreground max-md:hidden" />
            <SegmentedControl aria-label="Movement trail time limit" value={trailWindow} disabled={!showTrails} onValueChange={(value) => value && setTrailWindow(value as TrailWindow)}>
              {(["1h", "6h", "24h", "7d"] as const).map((value) => <SegmentedControlItem key={value} value={value} aria-label={`Last ${value} of movement`}>{value}</SegmentedControlItem>)}
            </SegmentedControl>
          </div>
          <div className={cn(FLOAT, "flex items-center p-0.5")} role="group" aria-label="Map zoom">
            <Button variant="ghost" size="icon-sm" aria-label="Zoom in" disabled={!map} onClick={() => map?.zoomIn()}><PlusIcon /></Button>
            <Button variant="ghost" size="icon-sm" aria-label="Zoom out" disabled={!map} onClick={() => map?.zoomOut()}><MinusIcon /></Button>
            <Button variant="ghost" size="icon-sm" aria-label="Reset to north" disabled={!map} onClick={() => map?.resetNorthPitch()}><span aria-hidden className="text-meta font-semibold">N</span></Button>
          </div>
        </div>
      </div>
    </div>
    <WidgetFooter>
      <span className="inline-flex min-w-0 items-center gap-2">
        {failed ? <>
          <StatusMark tone="warning">Not refreshed</StatusMark>
          <Button variant="outline" size="xs" disabled={query.isFetching} onClick={() => query.refetch()}>Retry map</Button>
        </> : <StatusMark tone={live ? "good" : "muted"}>{live ? "Live" : "Stale"}</StatusMark>}
        {!fence && <span>· Watch only, no geofence</span>}
        {/* The map's sources require their attribution in view. */}
        {attribution && <span className="truncate">· {attribution}</span>}
      </span>
      {latest && <span>latest position <RelativeTime bare className="font-mono" at={latest} now={now} timezone={view.timezone} /> ago</span>}
    </WidgetFooter>
  </section>
}

/** Not theirs to see, or not there, as against a read that failed. */
const isRefused = (error: unknown) => error instanceof ApiError && (error.status === 403 || error.status === 404)

/** A short fact in a tile: a small label over a mono value. */
function Fact({ term, children }: { term: string; children: ReactNode }) {
  return <WidgetTile className="flex min-w-0 flex-col gap-0.5">
    <dt className="text-meta tracking-wide text-muted-foreground uppercase">{term}</dt>
    <dd className="truncate font-mono text-body">{children}</dd>
  </WidgetTile>
}

function Detail({ term, children }: { term: string; children: ReactNode }) {
  return <>
    <dt className="text-muted-foreground">{term}</dt>
    <dd className="min-w-0 truncate">{children}</dd>
  </>
}

function Time({ at, timezone }: { at?: string | null; timezone: "browser" | "utc" }) {
  if (!at) return <>Unknown</>
  return <time dateTime={at} className="font-mono tabular-nums">{formatDateTime(at, timezone)}</time>
}
