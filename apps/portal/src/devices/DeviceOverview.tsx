import { Status } from "@iot-os/ui/components/status-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { lazy, Suspense, useMemo, useState } from "react"
import { Link } from "react-router-dom"
import { useQueries, useQuery } from "@tanstack/react-query"
import {
  configurationProfile,
  type DeviceDetail,
  type DeviceProfileParameter,
  type LocationMapDevice,
  type Measurement,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { EChart, timeSeriesOption, useChartTheme, type TimeLine } from "@iot-os/charts"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import { SearchableMultiSelect } from "@iot-os/ui/components/searchable-select"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { formatDateTime, formatNumber } from "@iot-os/ui/lib/format"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { GaugeIcon, LayoutDashboardIcon } from "lucide-react"
import { toast } from "sonner"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { telemetryRequest } from "../dashboards/requests"
import {
  bindingConfiguration,
  LocationBindingSheet,
  useSaveLocationBinding,
} from "../geospatial/LocationBindingSheet"
import { DeviceActivity } from "./DeviceActivity"
import { DeviceFacts } from "./DeviceFacts"
import { DeviceThresholdSheet, ThresholdCell, useDeviceThresholds, useThresholdReadings } from "../thresholds/DeviceThresholds"
import {
  CHART_MAXIMUM,
  chartedByDefault,
  lastPosition,
  locationBindingInput,
  locationDraft,
  locationParameters,
  locationProblems,
  numericParameters,
} from "./model"
import {
  devicePath,
  formatReading,
  parameterPrecisions,
  Section,
} from "./shared"

const ranges = {
  "15m": { label: "15 min", ms: 900_000 },
  "1h": { label: "1 h", ms: 3_600_000 },
  "6h": { label: "6 h", ms: 21_600_000 },
  "24h": { label: "24 h", ms: 86_400_000 },
  "7d": { label: "7 d", ms: 604_800_000 },
}
type Range = keyof typeof ranges
type Point = { time: number; value: number }

/** Row actions stay in view while a wide table scrolls under them. */
const PINNED = "sticky right-0 bg-card text-right whitespace-nowrap"
/** A long name wraps on a phone, so the value beside it is not under the pinned actions. */
const NAME = "max-md:min-w-32 max-md:whitespace-normal"

/** Readings of one report can be a few minutes apart; one further behind than this says so. */
const LAG_MS = 5 * 60_000

const numericReading = (r: Measurement) =>
  ["number", "integer"].includes(r.data_type)
const LocationMap = lazy(() =>
  import("../geospatial/LocationMap").then((module) => ({ default: module.LocationMap })),
)

/** Latest readings of the applied (else last working) configuration; one shared request. */
function useLatest(org: string, device: DeviceDetail) {
  const configuration =
    device.applied_configuration_uuid ?? device.last_applied_configuration_uuid
  return useQuery({
    queryKey: ["device-latest", org, device.uuid, configuration, device.lifecycle],
    queryFn: () => api.deviceLatest(org, device.uuid),
    enabled: Boolean(configuration),
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
}
const newest = (readings: Measurement[]) =>
  readings.reduce<string | null>(
    (latest, r) =>
      !latest || Date.parse(r.observed_at) > Date.parse(latest) ? r.observed_at : latest,
    null,
  )

export function DeviceOverview({
  org,
  device,
  editable,
  onAddToDashboard,
}: {
  org: string
  device: DeviceDetail
  editable: boolean
  /** Starts Add to dashboard with this parameter selected. */
  onAddToDashboard?: (parameterUuid: string) => void
}) {
  // Phones read status and last seen (in the header), the latest readings, then what
  // happened, before the rest (spec 033, FR-007). The order changes in the document, not
  // only on screen, so reading and tabbing follow it.
  const phone = useIsMobile()
  const location = <DeviceLocation org={org} device={device} editable={editable && device.lifecycle !== "archived"} />
  return (
    <div className="flex min-w-0 flex-col gap-(--panel-gap)">
      <LatestReadout key={device.uuid} org={org} device={device} editable={editable} onAdd={onAddToDashboard} />
      {!phone && location}
      <DeviceActivity org={org} device={device} />
      {phone && location}
      {phone && (
        <Section title="Details">
          <DeviceFacts org={org} device={device} />
        </Section>
      )}
    </div>
  )
}

function LatestReadout({
  org,
  device,
  editable,
  onAdd,
}: {
  org: string
  device: DeviceDetail
  editable: boolean
  onAdd?: (parameterUuid: string) => void
}) {
  const configured = Boolean(
    device.applied_configuration_uuid || device.last_applied_configuration_uuid,
  )
  const [range, setRange] = useState<Range>("1h")
  const latest = useLatest(org, device)
  const readings = latest.data?.data ?? []
  const latestAt = newest(readings)
  const lastReading = latestAt ?? device.last_seen_at
  // One reason behind every reading is said once, in the header.
  const shared =
    readings.length > 1 &&
    readings[0].quality !== "good" &&
    readings.every((r) => r.quality === readings[0].quality && r.diagnostic === readings[0].diagnostic)
      ? readings[0]
      : null
  const lags = (r: Measurement) => latestAt !== null && Date.parse(latestAt) - Date.parse(r.observed_at) > LAG_MS
  const numeric = readings.filter(numericReading)
  // Until someone chooses, the chart shows the readings that compare best. Decided again only when
  // the device reports other readings, so a changing value never swaps the lines.
  const known = numeric.map((r) => r.parameter_uuid).join()
  const suggested = useMemo(() => chartedByDefault(numeric), [known])
  const [chosen, setChosen] = useState<string[]>()
  const charted = (chosen ?? suggested).flatMap((uuid) => numeric.find((r) => r.parameter_uuid === uuid) ?? [])
  // Rows draw the first twelve trends; a charted reading is asked for wherever it stands.
  const drawn = numeric.filter((r, index) => index < 12 || charted.includes(r))
  const trends = useQueries({
    queries: drawn.map((r) => ({
      queryKey: ["device-trend", org, device.uuid, r.parameter_uuid, range],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        telemetryRequest(signal, () => {
          const to = Date.now()
          return api.deviceHistory(
            org,
            device.uuid,
            {
              parameter_uuid: r.parameter_uuid,
              from: new Date(to - ranges[range].ms).toISOString(),
              to: new Date(to).toISOString(),
              max_points: 120,
            },
            signal,
          )
        }),
      staleTime: 30_000,
      refetchInterval: 60_000,
      refetchIntervalInBackground: false,
    })),
  })
  const points = new Map<string, Point[]>(
    drawn.map((r, index) => [
      r.parameter_uuid,
      (trends[index]?.data ?? [])
        .flatMap((series) => series.points)
        .map((p) => ({ time: Date.parse(p.at), value: Number(p.value) }))
        .filter((p) => Number.isFinite(p.value))
        .sort((a, b) => a.time - b.time),
    ]),
  )
  const loading = drawn.some((r, index) => trends[index]?.isPending && charted.includes(r))
  const failed = drawn.some((r, index) => trends[index]?.isError && charted.includes(r))
  const precision = parameterPrecisions(device)
  // The column appears once a reading of this device has thresholds.
  const thresholds = useDeviceThresholds(org, device)
  const settable = useThresholdReadings(device)
  const [setting, setSetting] = useState<DeviceProfileParameter>()
  // Thresholds can be set before a reading first reports, so its row is here already.
  const reported = new Set(readings.map((r) => r.parameter_uuid))
  const unreported = settable.readings.filter(
    (parameter) => !reported.has(parameter.uuid) && (settable.canManage || thresholds.has(parameter.uuid)),
  )
  const actions = Boolean(onAdd) || (settable.canManage && settable.readings.length > 0)
  const setButton = (uuid: string) => {
    const parameter = settable.canManage && settable.readings.find((one) => one.uuid === uuid)
    if (!parameter) return null
    const own = thresholds.get(uuid)?.source === "device"
    return (
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label={`${own ? "Change" : "Set"} thresholds for ${parameter.label}`}
        title={own ? "Change this device’s thresholds" : "Set thresholds for this device"}
        onClick={() => setSetting(parameter)}
      >
        <GaugeIcon />
      </Button>
    )
  }

  if (!configured)
    return (
      <Section title="Latest measurements">
        <p className="text-sm text-muted-foreground">
          Readings appear after a configuration is applied and the source reports.{" "}
          {editable && (
            <Link
              className="text-primary underline"
              to={devicePath(org, device.uuid) + "/configuration"}
            >
              Open configuration
            </Link>
          )}
        </p>
      </Section>
    )
  return (
    <div className="flex min-w-0 flex-col gap-(--panel-gap)">
      <Section
        title="Latest measurements"
        meta={
          device.lifecycle === "deactivated" ? (
            "Retained readings, ingestion is off"
          ) : readings.length && lastReading ? (
            <>
              Last reading <RelativeTime at={lastReading} />
              {shared && (
                <>
                  <Status value={shared.quality} className="mx-2" />
                  {shared.diagnostic}
                </>
              )}
            </>
          ) : undefined
        }
        actions={
          numeric.length > 0 && (
            <SegmentedControl
              aria-label="Trend range"
              value={range}
              onValueChange={(value) => value && setRange(value as Range)}
            >
              {Object.entries(ranges).map(([value, { label }]) => (
                <SegmentedControlItem key={value} value={value}>
                  {label}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          )
        }
      >
        {latest.isError && (
          <p role="status" className="mb-2 text-sm text-muted-foreground">
            Live values are unavailable right now.
            {lastReading && (
              <>
                {" "}
                Last reading <RelativeTime at={lastReading} />.
              </>
            )}
          </p>
        )}
        {!latest.isPending && !latest.isError && !readings.length && (
          <p className="mb-2 text-sm text-muted-foreground">
            {device.last_seen_at ? (
              <>
                No current readings. Last seen <RelativeTime at={device.last_seen_at} />.
              </>
            ) : (
              "Waiting for the first reading."
            )}
          </p>
        )}
        {latest.isPending ? (
          <Skeleton className="h-40 w-full" />
        ) : readings.length + unreported.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                {/* Set widths keep a value near its name on a wide screen. */}
                <TableHead className="md:w-1/4">Parameter</TableHead>
                <TableHead className="text-right md:w-1/5">Value</TableHead>
                <TableHead className="md:pl-8">
                  <span className="max-md:hidden">{ranges[range].label} </span>
                  <span className="max-md:first-letter:uppercase max-md:inline-block">trend</span>
                </TableHead>
                {thresholds.size > 0 && <TableHead>Threshold</TableHead>}
                {actions && <TableHead className="sticky right-0 w-0 bg-sunken"><span className="sr-only">Actions</span></TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {readings.map((r) => (
                <TableRow key={r.parameter_uuid}>
                  <TableCell className={NAME}>
                    {r.label}
                    <p className="font-mono text-xs text-muted-foreground max-md:hidden">{r.key}</p>
                  </TableCell>
                  <TableCell className="max-w-56 text-right" title={r.diagnostic || undefined}>
                    <span className="block truncate font-mono tabular-nums">
                      {formatReading(r.value, precision.get(r.parameter_uuid))}
                      {r.unit && (
                        <span className="ml-1 text-muted-foreground">{r.unit}</span>
                      )}
                    </span>
                    {/* The panel's header says when the newest came in; a reading well behind it says its own time. */}
                    {lags(r) && <RelativeTime at={r.observed_at} className="block text-meta text-muted-foreground" />}
                    {/* Said only when the value is not good, with why, as the source said it (spec 038). */}
                    {r.quality !== "good" && !shared && (
                      <span className="flex flex-col items-end">
                        <Status value={r.quality} />
                        {r.diagnostic && (
                          <span className="text-meta whitespace-normal text-muted-foreground">{r.diagnostic}</span>
                        )}
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="md:pl-8">
                    {numericReading(r) && (
                      <Sparkline points={points.get(r.parameter_uuid) ?? []} />
                    )}
                  </TableCell>
                  {thresholds.size > 0 && (
                    <TableCell className="max-w-64">
                      <ThresholdCell effective={thresholds.get(r.parameter_uuid)} value={r.quality === "good" ? r.value : undefined} />
                    </TableCell>
                  )}
                  {actions && (
                    <TableCell className={PINNED}>
                      {setButton(r.parameter_uuid)}
                      {onAdd && (
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          aria-label={`Add ${r.label} to a dashboard`}
                          title="Add to dashboard"
                          onClick={() => onAdd(r.parameter_uuid)}
                        >
                          <LayoutDashboardIcon />
                        </Button>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              ))}
              {unreported.map((parameter) => (
                <TableRow key={parameter.uuid}>
                  <TableCell className={NAME}>
                    {parameter.label}
                    <p className="font-mono text-xs text-muted-foreground max-md:hidden">{parameter.key}</p>
                  </TableCell>
                  <TableCell className="text-right text-muted-foreground">{latest.data ? "No reading yet" : "Unavailable"}</TableCell>
                  <TableCell />
                  {thresholds.size > 0 && (
                    <TableCell className="max-w-64">
                      <ThresholdCell effective={thresholds.get(parameter.uuid)} value={undefined} />
                    </TableCell>
                  )}
                  {actions && <TableCell className={PINNED}>{setButton(parameter.uuid)}</TableCell>}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : null}
        {setting && (
          <DeviceThresholdSheet
            org={org}
            device={device}
            parameter={setting}
            effective={thresholds.get(setting.uuid)}
            onClose={() => setSetting(undefined)}
          />
        )}
      </Section>
      <TrendChart
        readings={numeric}
        charted={charted}
        onChange={setChosen}
        loading={loading}
        failed={failed}
        points={points}
        precision={precision}
        range={ranges[range].label}
      />
    </div>
  )
}

function Sparkline({ points }: { points: Point[] }) {
  if (points.length < 2) return null
  const times = points.map((p) => p.time),
    values = points.map((p) => p.value)
  const [t0, t1] = [Math.min(...times), Math.max(...times)],
    [v0, v1] = [Math.min(...values), Math.max(...values)]
  const line = points
    .map(
      (p) =>
        `${(((p.time - t0) / (t1 - t0 || 1)) * 80).toFixed(1)},${(19 - ((p.value - v0) / (v1 - v0 || 1)) * 18).toFixed(1)}`,
    )
    .join(" ")
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 80 20"
      preserveAspectRatio="none"
      className="h-5 w-20 text-muted-foreground lg:w-48"
    >
      <polyline
        points={line}
        fill="none"
        stroke="currentColor"
        strokeWidth={1}
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  )
}

/** The lines of the trend chart; split out so the hooks run after TrendChart's early returns. */
function TrendPlot({
  lines,
  unit,
  precision,
  formatTick,
  from,
  to,
  stacked,
}: {
  lines: TimeLine[]
  unit: string | null | undefined
  precision: Map<string, number | undefined>
  formatTick: (time: number) => string
  from: number
  to: number
  /** One of several plots: shorter, with a set margin so their time axes line up. */
  stacked: boolean
}) {
  const theme = useChartTheme()
  const option = useMemo(
    () => ({
      ...timeSeriesOption(theme, {
        lines,
        from,
        to,
        formatTick,
        formatTime: (time) => formatDateTime(new Date(time).toISOString()),
        formatValue: (value, line) => `${formatNumber(value, precision.get(line.key))}${unit ? ` ${unit}` : ""}`,
      }),
      ...(stacked && { grid: { left: 52, right: 12, top: 12, bottom: 24, containLabel: false } }),
    }),
    [theme, JSON.stringify(lines), unit, from, to, stacked],
  )
  return <EChart option={option} label={`Readings${unit ? ` in ${unit}` : ""} over time`} className={stacked ? "h-44 w-full" : "h-64 w-full"} />
}

/**
 * The chosen readings over time, any of the device's numeric ones. Each unit has its own
 * plot, so one axis never flattens the lines of another; all plots share one time range.
 */
function TrendChart({
  readings,
  charted,
  onChange,
  loading,
  failed,
  points,
  precision,
  range,
}: {
  readings: Measurement[]
  charted: Measurement[]
  onChange: (parameterUuids: string[]) => void
  loading: boolean
  failed: boolean
  points: Map<string, Point[]>
  precision: Map<string, number | undefined>
  range: string
}) {
  if (!readings.length) return null
  const lines = charted.map((r, index) => ({ r, color: `var(--series-${index + 1})`, points: points.get(r.parameter_uuid) ?? [] }))
  const units = [...new Set(charted.map((r) => r.unit ?? ""))]
  const times = lines.flatMap((line) => line.points.map((p) => p.time))
  const [t0, t1] = [Math.min(...times), Math.max(...times)]
  const tick = (value: number) =>
    new Date(value).toLocaleString([], {
      ...(t1 - t0 > 36 * 3_600_000
        ? { month: "short", day: "numeric" }
        : { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }),
    })
  return (
    <Section
      title={units.length === 1 && units[0] ? `Readings in ${units[0]}` : "Readings over time"}
      meta={`Last ${range}`}
      actions={
        <SearchableMultiSelect
          label="Charted readings"
          labelHidden
          showNames
          className="w-64 max-w-full"
          placeholder="Choose readings"
          maximum={CHART_MAXIMUM}
          values={charted.map((r) => r.parameter_uuid)}
          options={readings.map((r) => ({
            value: r.parameter_uuid,
            label: r.label,
            description: r.unit || undefined,
            keywords: r.key,
          }))}
          onChange={onChange}
        />
      }
    >
      {!charted.length ? (
        <p className="text-sm text-muted-foreground">Choose up to {CHART_MAXIMUM} readings to chart.</p>
      ) : !times.length ? (
        loading ? (
          <Skeleton className="h-64 w-full" />
        ) : (
          <p role="status" className="text-sm text-muted-foreground">
            {failed ? "The chart is unavailable right now." : `No readings in the last ${range}. A longer range may have some.`}
          </p>
        )
      ) : (
        <>
          <div className="flex flex-col gap-4">
            {units.map((unit) => (
              <div key={unit} className="min-w-0">
                {units.length > 1 && <p className="text-meta text-muted-foreground">{unit || "No unit"}</p>}
                <TrendPlot
                  stacked={units.length > 1}
                  lines={lines
                    .filter((line) => (line.r.unit ?? "") === unit)
                    .map((line) => ({
                      key: line.r.parameter_uuid,
                      name: line.r.label,
                      color: line.color,
                      points: line.points,
                      connectNulls: true,
                    }))}
                  unit={unit}
                  precision={precision}
                  formatTick={tick}
                  from={t0}
                  to={t1}
                />
              </div>
            ))}
          </div>
          <table aria-label="Chart legend" className="mt-2 w-full text-sm">
            <thead className="text-muted-foreground">
              <tr className="border-b">
                <th className="h-8 text-left font-medium">Series</th>
                <th className="pl-3 text-right font-medium">Min</th>
                {/* A narrow phone has room for three figures beside a name. */}
                <th className="pl-3 text-right font-medium max-sm:hidden">Avg</th>
                <th className="pl-3 text-right font-medium">Max</th>
                <th className="pl-3 text-right font-medium">Last</th>
              </tr>
            </thead>
            <tbody className="font-mono tabular-nums">
              {lines.map(({ r, color, points }) => {
                const values = points.map((p) => p.value)
                const format = (value: number) =>
                  values.length ? formatNumber(value, precision.get(r.parameter_uuid)) : "—"
                return (
                  <tr key={r.parameter_uuid} className="h-8">
                    <td className="font-sans">
                      <span
                        aria-hidden="true"
                        className="mr-2 inline-block h-0.5 w-3 align-middle"
                        style={{ background: color }}
                      />
                      {r.label}
                      {units.length > 1 && r.unit && <span className="ml-1 text-muted-foreground">{r.unit}</span>}
                    </td>
                    <td className="pl-3 text-right">{format(Math.min(...values))}</td>
                    <td className="pl-3 text-right max-sm:hidden">
                      {format(values.reduce((sum, v) => sum + v, 0) / values.length)}
                    </td>
                    <td className="pl-3 text-right">{format(Math.max(...values))}</td>
                    <td className="pl-3 text-right">{format(values[values.length - 1])}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </>
      )}
    </Section>
  )
}

/**
 * Last known position on a small map, from the location binding or the profile's
 * latitude/longitude, and the binding itself: maps and geofences only see saved ones.
 */
function DeviceLocation({
  org,
  device,
  editable,
}: {
  org: string
  device: DeviceDetail
  editable: boolean
}) {
  const bindings = useQuery({
    queryKey: ["location-bindings", org],
    queryFn: () => api.locationBindings(org),
    staleTime: 60_000,
  })
  const parameters = useMemo(() => {
    const id =
      device.applied_configuration_uuid ?? device.last_applied_configuration_uuid
    const configuration = device.configurations?.find((c) => c.uuid === id)
    return configuration ? configurationProfile(configuration).parameters : []
  }, [device])
  const binding = bindings.data?.data.find((b) => b.device_uuid === device.uuid)
  const where = locationParameters(binding, parameters)
  // Two parameters in degrees are worth offering setup for when their keys don't say latitude/longitude.
  const locatable = numericParameters(parameters).filter((p) => p.unit === "deg").length >= 2
  const [editing, setEditing] = useState(false),
    [saving, setSaving] = useState(false),
    [error, setError] = useState<unknown>(null)
  const save = useSaveLocationBinding(org)
  const suggestion = locationDraft(undefined, parameters)
  const saveable = where && Object.keys(locationProblems(suggestion, parameters)).length === 0
  async function saveSuggestion() {
    setSaving(true)
    setError(null)
    try {
      await save(device.uuid, locationBindingInput(suggestion, bindingConfiguration(device), 0))
      toast.success("Location saved. Dashboard maps and geofences can use it now.")
    } catch (reason) {
      setError(reason)
    } finally {
      setSaving(false)
    }
  }
  const latest = useLatest(org, device)
  const position = where ? lastPosition(latest.data?.data ?? [], where) : null
  const key = position && JSON.stringify(position)
  const marker = useMemo<LocationMapDevice[]>(
    () =>
      position
        ? [
            {
              device_uuid: device.uuid,
              device_name: device.name,
              binding_uuid: "",
              // The overview has no geofence, so membership stays unknown (grey marker).
              condition: "unknown",
              active: false,
              wandering: false,
              active_alert: null,
              assignment_status: null,
              deployment_status: null,
              latest: {
                event_id: "",
                status: "valid",
                reason: position.stale ? "stale" : "eligible",
                observed_at: position.observed_at,
                received_at: position.received_at,
                historical: false,
                live_eligible: !position.stale,
                point: {
                  latitude: position.latitude,
                  longitude: position.longitude,
                  accuracy_metres: position.accuracy,
                },
              },
              trail: { segments: [], sampled: false },
            },
          ]
        : [],
    // Rebuild only when the position changes, not on every 5 s poll.
    [device.uuid, device.name, key],
  )
  if (!where && !(editable && locatable && bindings.isSuccess)) return null
  return (
    <Section
      title="Location"
      meta={
        position ? (
          <>
            {position.stale ? "Stale position" : "Last position"}{" "}
            <RelativeTime at={position.observed_at} />
          </>
        ) : undefined
      }
      actions={
        editable && where && bindings.isSuccess ? (
          <Button variant="link" size="sm" className="h-auto p-0" onClick={() => setEditing(true)}>
            Edit
          </Button>
        ) : undefined
      }
    >
      <div className="flex flex-col gap-3">
        {!where ? null : position ? (
          <div className="flex flex-col gap-1">
            <div className="h-48 md:h-72">
              <Suspense fallback={<Skeleton className="h-full w-full" />}>
                <LocationMap devices={marker} showLabels={false} />
              </Suspense>
            </div>
            <p className="font-mono text-xs text-muted-foreground tabular-nums">
              {position.latitude.toFixed(5)}, {position.longitude.toFixed(5)}
              {position.accuracy !== null && ` · ±${formatNumber(position.accuracy, 0)} m`}
            </p>
          </div>
        ) : latest.isPending && latest.fetchStatus !== "idle" ? (
          <Skeleton className="h-6 w-full" />
        ) : (
          <p className="text-sm text-muted-foreground">
            {latest.isError ? "Position unavailable right now." : "No position reported yet."}
          </p>
        )}
        {bindings.isSuccess && !binding && (
          <div className="flex flex-col items-start gap-2 text-sm">
            <div>
              <StatusMark tone="muted">
                {where ? "Not saved as this device's location" : "No location set up"}
              </StatusMark>
              <p className="text-muted-foreground">Dashboard maps and geofences need a saved location.</p>
            </div>
            {editable && (
              <Button
                variant="outline"
                size="sm"
                disabled={saving}
                onClick={saveable ? saveSuggestion : () => setEditing(true)}
              >
                {saveable ? "Save location" : "Set up location"}
              </Button>
            )}
            <RequestError error={error} />
          </div>
        )}
      </div>
      {editing && (
        <LocationBindingSheet org={org} device={device} binding={binding} onClose={() => setEditing(false)} />
      )}
    </Section>
  )
}
