import { useEffect, useRef, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import type { DeviceDetail, Measurement } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { CopyButton } from "@iot-os/ui/components/copy-text"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Panel, PanelContent } from "@iot-os/ui/components/panel"
import { PhoneList } from "@iot-os/ui/components/phone-list"
import { ReadingTile } from "@iot-os/ui/components/reading-tile"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { cn } from "@iot-os/ui/lib/utils"
import { ChevronRightIcon, CpuIcon } from "lucide-react"
import { toast } from "sonner"
import { useAlertBell } from "../alerts/bell/AlertBellProvider"
import { alertPhoneRow } from "../alerts/AlertRow"
import { limitText, mayAcknowledgeRow, type AlertRow } from "../alerts/model"
import { useAlertReadings, useRowAcknowledge } from "../alerts/phone"
import { DeviceControls } from "../controls/DeviceControls"
import { writableParameters } from "../controls/model"
import { api } from "../lib/api"
import { useListReadings } from "../lib/readings"
import { ThresholdCell } from "../thresholds/DeviceThresholds"
import { DeviceActivity } from "./DeviceActivity"
import { DeviceFacts } from "./DeviceFacts"
import { DeviceLocation } from "./DeviceOverview"
import { aboutReadings, numericReading, ranges, useLatest, useTrends, type Range } from "./latest"
import { levelColor, ReadingChart, useReadingSheet, valueText } from "./ReadingSheet"
import { devicePath, parameterPrecisions, Section, useDeviceOrganization } from "./shared"

/** More than these would push the controls out of reach; Data has them all. */
const TILES = 12
const SEVERITY = { critical: 0, warning: 1, info: 2 }

/** The automation alerts open on the device now, the worst first. The offline notice says the others. */
function useOpenAlerts(org: string, device: DeviceDetail) {
  const asked = `device=${encodeURIComponent(device.uuid)}&condition=active`
  const query = useQuery({
    queryKey: ["alerts", org, `${asked}&per_page=25`],
    queryFn: () => api.alerts(org, `${asked}&per_page=25`),
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  })
  const rows = (query.data?.data ?? [])
    .filter((alert) => alert.condition === "active" && (alert.kind === "workflow" || alert.kind === "override_unreleased"))
    .sort((a, b) => SEVERITY[a.severity] - SEVERITY[b.severity])
    .map((alert): AlertRow => ({ key: alert.uuid, alert, source: null }))
  return { asked, rows, settled: !query.isPending }
}

/**
 * The Overview of a device at phone width (spec 056, US4 and US5): an open alert, the reading
 * that stands for the device with its chart, the others as tiles, what can be set, and then
 * what happened, where it is and what it is.
 */
export function PhoneOverview({
  org,
  device,
  editable,
  commands,
  state,
  atControls,
  onAddToDashboard,
}: {
  org: string
  device: DeviceDetail
  editable: boolean
  /** Whether this person may send commands now. */
  commands: boolean
  /** The device's state in full, for Details; the header says it in a word. */
  state: ReactNode
  /** An address of the former Control tab: opens at the controls. */
  atControls: boolean
  onAddToDashboard?: (parameterUuid: string) => void
}) {
  const configured = Boolean(device.applied_configuration_uuid || device.last_applied_configuration_uuid)
  const alerts = useOpenAlerts(org, device)
  const latest = useLatest(org, device)
  const readings = latest.data?.data ?? []
  // The same answer as the device's row in the list (FR-024).
  const chosen = useListReadings({
    name: "device-readings",
    org,
    uuids: configured ? [device.uuid] : [],
    ask: (uuids, signal) => api.deviceReadings(org, uuids, signal),
    keyOf: (reading) => reading.device_uuid,
  })
  const settled = !configured || (!latest.isPending && chosen.state !== "asking" && alerts.settled)
  const main = readings.find((r) => r.parameter_uuid === chosen.of.get(device.uuid)?.reading?.parameter_uuid) ?? readings[0]
  const controls = writableParameters(device).map((one) => one.uuid)

  const arrived = useRef(false)
  useEffect(() => {
    if (!atControls || !settled || arrived.current) return
    arrived.current = true
    const frame = requestAnimationFrame(() => document.getElementById("device-controls")?.scrollIntoView({ block: "start" }))
    return () => cancelAnimationFrame(frame)
  }, [atControls, settled])

  return (
    <div className="flex min-w-0 flex-col gap-(--panel-gap)">
      <OpenAlert org={org} device={device} {...alerts} />
      {!configured ? (
        <Panel>
          <EmptyState
            inset
            icon={<CpuIcon />}
            title="Not set up yet"
            description="Readings show here once a configuration is applied and the device reports."
            action={
              editable && (
                <Button asChild variant="outline" size="sm">
                  <Link to={devicePath(org, device.uuid) + "/configuration"}>Open configuration</Link>
                </Button>
              )
            }
          />
        </Panel>
      ) : !settled ? (
        <>
          <Skeleton className="h-72 w-full rounded-panel" />
          <div className={TILE_GRID}>
            <Skeleton className="h-24 rounded-panel" />
            <Skeleton className="h-24 rounded-panel" />
          </div>
        </>
      ) : (
        <Readings
          key={device.uuid}
          org={org}
          device={device}
          readings={readings}
          main={main}
          controls={controls}
          failed={latest.isError}
          alertRow={alerts.rows.find(({ alert }) => alert.uuid === chosen.of.get(device.uuid)?.alert?.uuid)}
          onAdd={onAddToDashboard}
        />
      )}
      {controls.length > 0 && (
        <div id="device-controls" className="scroll-mt-4">
          <Section
            title="Controls"
            actions={
              <Button asChild variant="link" size="sm" className="h-auto p-0">
                <Link to={devicePath(org, device.uuid) + "/commands"}>Commands and history</Link>
              </Button>
            }
          >
            <DeviceControls org={org} deviceUuid={device.uuid} allowed={commands} />
          </Section>
        </div>
      )}
      <DeviceActivity org={org} device={device} />
      <DeviceLocation org={org} device={device} editable={editable && device.lifecycle !== "archived"} />
      <Section title="Details">
        <div className="flex flex-col gap-3">
          <p className="flex items-center gap-1.5">
            <span className="shrink-0 text-muted-foreground">Code</span>
            <span className="min-w-0 font-mono text-code break-all">{device.code}</span>
            <CopyButton value={device.code} label="device code" onCopied={() => toast.success("Device code copied")} className="shrink-0" />
          </p>
          <DeviceFacts org={org} device={device} />
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 [&_[data-slot=status-mark]]:whitespace-normal">{state}</div>
        </div>
      </Section>
    </div>
  )
}

/** As wide as a value with its unit needs: two to a row on a phone, one with large text. */
const TILE_GRID = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,8.25rem),1fr))] gap-2"

/** The worst open alert as the list of alerts shows it, and how many more there are. */
function OpenAlert({ org, device, asked, rows }: { org: string; device: DeviceDetail; asked: string; rows: AlertRow[] }) {
  const { capabilities } = useDeviceOrganization()
  const now = useNow()
  const me = useAlertBell()?.userId
  const top = rows.slice(0, 1)
  const readings = useAlertReadings(org, top)
  const { busy, problems, acknowledge } = useRowAcknowledge(org, new URLSearchParams(asked))
  if (!top.length) return null
  const list = `/organizations/${encodeURIComponent(org)}/alerts`
  return (
    <PhoneList<AlertRow>
      label="Open alert"
      noun={["alert", "alerts"]}
      sections={[{ id: "open", rows: top }]}
      rowKey={(row) => row.key}
      rowHref={(row) => `${list}/${row.alert.uuid}`}
      row={(row) =>
        alertPhoneRow(row, {
          readings,
          now,
          me,
          may: mayAcknowledgeRow(row, capabilities),
          busy: busy.includes(row.key),
          problem: problems[row.key],
          onAcknowledge: () => void acknowledge(row),
        })
      }
    >
      {rows.length > 1 && (
        <Button asChild variant="link" size="sm" className="-mt-1 h-auto self-start p-0">
          <Link to={`${list}?condition=active&device=${encodeURIComponent(device.uuid)}`}>
            {rows.length - 1} more open {rows.length === 2 ? "alert" : "alerts"}
          </Link>
        </Button>
      )}
    </PhoneList>
  )
}

function Readings({
  org,
  device,
  readings,
  main,
  controls,
  failed,
  alertRow,
  onAdd,
}: {
  org: string
  device: DeviceDetail
  readings: Measurement[]
  main: Measurement | undefined
  /** Shown with their values under Controls, so they are not said twice. */
  controls: string[]
  /** The runtime does not answer now; `readings` is what it last said. */
  failed: boolean
  /** The open alert that watches the main reading. */
  alertRow: AlertRow | undefined
  onAdd?: (parameterUuid: string) => void
}) {
  const [range, setRange] = useState<Range>("6h")
  const sheet = useReadingSheet({ org, device, readings, range, onAdd })
  const precision = parameterPrecisions(device)
  const { newest, shared, lags } = aboutReadings(readings)
  const others = readings.filter((r) => r !== main && !controls.includes(r.parameter_uuid))
  const waiting = sheet.unreported.filter((one) => !controls.includes(one.uuid))
  const tiles = [...others, ...waiting].slice(0, TILES)
  const more = others.length + waiting.length - tiles.length
  const drawn = [main, ...others.slice(0, TILES)].filter((r): r is Measurement => Boolean(r && numericReading(r))).map((r) => r.parameter_uuid)
  const trends = useTrends(org, device, drawn, range)
  const watched = useAlertReadings(org, alertRow ? [alertRow] : []).of.get(alertRow?.alert.uuid ?? "")?.watched
  const limit = watched && watched.parameter_uuid === main?.parameter_uuid ? watched.limit : null
  const about = (r: Measurement) =>
    lags(r) ? <RelativeTime at={r.observed_at} /> : r.quality !== "good" && !shared ? <Status value={r.quality} /> : undefined

  if (!readings.length)
    return (
      <Panel>
        <EmptyState
          inset
          icon={<CpuIcon />}
          title={failed ? "Live values are unavailable right now" : device.last_seen_at ? "No current readings" : "Waiting for the first reading"}
          description={
            device.last_seen_at ? (
              <>
                Last seen <RelativeTime at={device.last_seen_at} />.
              </>
            ) : (
              "Readings show here as soon as the device sends them."
            )
          }
          action={
            !failed && (
              <Button asChild variant="outline" size="sm">
                <Link to={devicePath(org, device.uuid) + "/connectivity"}>How it connects</Link>
              </Button>
            )
          }
        />
      </Panel>
    )
  const effective = main && sheet.thresholds.get(main.parameter_uuid)
  const numeric = Boolean(main && numericReading(main))
  return (
    <>
      {failed && (
        <p role="status" className="text-body text-muted-foreground">
          Live values are unavailable right now. These are the last ones.
        </p>
      )}
      {main && (
        <Panel aria-label="Main reading">
          <PanelContent className="flex flex-col gap-3">
            <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
              <div className="relative min-w-0 flex-1 basis-40 rounded-sm has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring">
                <h2 className="text-body font-normal text-muted-foreground">
                  <button type="button" onClick={() => sheet.open(main.parameter_uuid)} className="text-left break-words outline-none after:absolute after:inset-0">
                    {main.label}
                  </button>
                </h2>
                <p className="break-words">
                  <span
                    className={cn("text-3xl font-medium tabular-nums", numeric && "font-mono", main.quality === "stale" && "text-muted-foreground")}
                    style={{ color: levelColor(main, effective) }}
                  >
                    {valueText(main.value, precision.get(main.parameter_uuid))}
                  </span>
                  {main.unit && <span className="text-body text-muted-foreground"> {main.unit}</span>}
                </p>
                <p className="flex flex-wrap items-center gap-x-3 text-body text-muted-foreground">
                  {device.lifecycle === "deactivated" ? "Retained reading, ingestion is off" : <RelativeTime at={main.observed_at ?? newest} />}
                  {main.quality !== "good" && <Status value={main.quality} />}
                  {watched && limit && limitText(watched)}
                </p>
                {main.quality !== "good" && main.diagnostic && <p className="text-body text-muted-foreground">{main.diagnostic}</p>}
              </div>
              {drawn.length > 0 && <RangeSelect value={range} onChange={setRange} />}
            </div>
            {effective && (
              <div className="text-body">
                <ThresholdCell effective={effective} value={main.quality === "good" ? main.value : undefined} />
              </div>
            )}
            {numeric && (
              <ReadingChart
                reading={main}
                points={trends.points.get(main.parameter_uuid) ?? []}
                pending={trends.pending(main.parameter_uuid)}
                failed={trends.failed(main.parameter_uuid)}
                range={range}
                precision={precision}
                effective={effective}
                limit={
                  watched && limit
                    ? { value: limit.kind === "hysteresis" ? limit.activate_above : limit.value, label: "Alert limit" }
                    : undefined
                }
              />
            )}
          </PanelContent>
        </Panel>
      )}
      {tiles.length > 0 && (
        <ul aria-label="Other readings" className={TILE_GRID}>
          {tiles.map((one) => {
            if (!("parameter_uuid" in one))
              return (
                <li key={one.uuid}>
                  <ReadingTile name={one.label} value="No reading yet" word quiet className="[&_[class*=text-title]]:text-body" onClick={() => sheet.open(one.uuid)} />
                </li>
              )
            const points = trends.points.get(one.parameter_uuid)
            const [from, span] = points?.length ? [points[0].time, points[points.length - 1].time - points[0].time || 1] : [0, 1]
            return (
              <li key={one.parameter_uuid}>
                <ReadingTile
                  name={one.label}
                  value={valueText(one.value, precision.get(one.parameter_uuid))}
                  unit={one.unit}
                  word={!numericReading(one)}
                  quiet={one.quality === "stale" || one.value === null}
                  color={levelColor(one, sheet.thresholds.get(one.parameter_uuid))}
                  note={about(one)}
                  points={(points?.length || trends.pending(one.parameter_uuid) ? points : undefined)?.map((point) => ({ x: (point.time - from) / span, y: point.value }))}
                  onClick={() => sheet.open(one.parameter_uuid)}
                />
              </li>
            )
          })}
        </ul>
      )}
      {more > 0 && (
        <Button asChild variant="outline" className="h-auto min-h-11 justify-between whitespace-normal">
          <Link to={devicePath(org, device.uuid) + "/data"}>
            All {readings.length + sheet.unreported.length} readings
            <span className="ml-auto text-body font-normal text-muted-foreground">{more} more</span>
            <ChevronRightIcon aria-hidden="true" className="text-muted-foreground" />
          </Link>
        </Button>
      )}
      {sheet.element}
    </>
  )
}

/** The span of every trend on the screen. */
export function RangeSelect({ value, onChange }: { value: Range; onChange: (range: Range) => void }) {
  return (
    <Select value={value} onValueChange={(next) => onChange(next as Range)}>
      <SelectTrigger aria-label="Trend range" size="sm" className="shrink-0">
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        {Object.entries(ranges).map(([key, { label }]) => (
          <SelectItem key={key} value={key}>
            {label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
