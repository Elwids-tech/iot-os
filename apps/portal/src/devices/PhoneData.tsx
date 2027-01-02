import { useMemo, useState } from "react"
import type { DeviceDetail, DeviceProfileParameter, Measurement } from "@iot-os/api-client"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { FilterSearch } from "@iot-os/ui/components/filter-bar"
import { PhoneList } from "@iot-os/ui/components/phone-list"
import { Status } from "@iot-os/ui/components/status-mark"
import { cn } from "@iot-os/ui/lib/utils"
import { TrendChart } from "./DeviceOverview"
import { numericReading, ranges, useLatest, useTrends, type Charting, type Range } from "./latest"
import { chartedByDefault } from "./model"
import { RangeSelect } from "./PhoneOverview"
import { levelColor, useReadingSheet, valueText } from "./ReadingSheet"
import { DeviceEmpty, parameterPrecisions, Section } from "./shared"

/** A search is for more readings than a screen holds. */
const SEARCHED = 12

/** Every reading of a device at phone width, and several of them over time (spec 056). */
export function PhoneData({
  org,
  device,
  charting,
  onAddToDashboard,
}: {
  org: string
  device: DeviceDetail
  charting: Charting
  onAddToDashboard?: (parameterUuid: string) => void
}) {
  const configured = Boolean(device.applied_configuration_uuid || device.last_applied_configuration_uuid)
  const latest = useLatest(org, device)
  const readings = latest.data?.data ?? []
  const [range, setRange] = useState<Range>("6h")
  const [search, setSearch] = useState("")
  const sheet = useReadingSheet({ org, device, readings, range, onAdd: onAddToDashboard, placing: true })
  const precision = parameterPrecisions(device)
  const rows = [
    ...readings.map((reading) => ({ uuid: reading.parameter_uuid, label: reading.label, key: reading.key, reading })),
    ...sheet.unreported.map((one: DeviceProfileParameter) => ({ uuid: one.uuid, label: one.label, key: one.key, reading: undefined as Measurement | undefined })),
  ]
  const wanted = search.trim().toLowerCase()
  const found = wanted ? rows.filter((row) => `${row.label} ${row.key}`.toLowerCase().includes(wanted)) : rows

  const numeric = readings.filter(numericReading)
  const known = numeric.map((r) => r.parameter_uuid).join()
  const suggested = useMemo(() => chartedByDefault(numeric), [known])
  const [chosen, setChosen] = charting
  const charted = (chosen ?? suggested).flatMap((uuid) => numeric.find((r) => r.parameter_uuid === uuid) ?? [])
  const trends = useTrends(org, device, charted.map((r) => r.parameter_uuid), range)

  if (!configured)
    return (
      <Section title="Latest measurements">
        <DeviceEmpty title="Configure and activate this device" description="Measurements appear after the runtime applies a reviewed configuration and receives data." />
      </Section>
    )
  return (
    <>
      <section aria-labelledby="device-readings" className="flex min-w-0 flex-col gap-2">
        <h2 id="device-readings" className="text-heading">
          {rows.length > 1 ? `All ${rows.length} readings` : "Readings"}
        </h2>
        {rows.length > SEARCHED && (
          <FilterSearch label="Search readings" placeholder="Name of a reading" value={search} onChange={(event) => setSearch(event.target.value)} className="w-full" />
        )}
        <PhoneList
          label="Readings"
          noun={["reading", "readings"]}
          filtered={Boolean(wanted)}
          onReset={() => setSearch("")}
          notice={latest.isError && readings.length > 0 ? "Live values are unavailable right now. These are the last ones." : undefined}
          sections={[{ id: "readings", rows: latest.isPending ? undefined : found }]}
          rowKey={(row) => row.uuid}
          onOpen={(row) => sheet.open(row.uuid)}
          row={({ label, reading, uuid }) => ({
            title: label,
            lines: [
              null,
              reading && (
                <span className="inline-flex flex-wrap items-center gap-x-3">
                  <RelativeTime at={reading.observed_at} />
                  {reading.quality !== "good" && <Status value={reading.quality} />}
                </span>
              ),
            ],
            value: reading ? (
              <span className="max-w-44 break-words">
                <span
                  className={cn("text-base tabular-nums", numericReading(reading) && "font-mono", reading.quality === "stale" && "text-muted-foreground")}
                  style={{ color: levelColor(reading, sheet.thresholds.get(uuid)) }}
                >
                  {valueText(reading.value, precision.get(uuid))}
                </span>
                {reading.unit && <span className="text-meta text-muted-foreground"> {reading.unit}</span>}
              </span>
            ) : (
              <span className="text-body text-muted-foreground">No reading yet</span>
            ),
          })}
          empty={
            <DeviceEmpty
              title={latest.isError ? "Live values are unavailable right now" : "Waiting for measurements"}
              description={latest.isError ? undefined : "The configuration is applied. The next source update fills this list."}
            />
          }
        />
      </section>
      <TrendChart
        readings={numeric}
        charted={charted}
        onChange={setChosen}
        loading={charted.some((r) => trends.pending(r.parameter_uuid))}
        failed={charted.some((r) => trends.failed(r.parameter_uuid))}
        points={trends.points}
        precision={precision}
        range={ranges[range].label}
        tools={<RangeSelect value={range} onChange={setRange} />}
      />
      {sheet.element}
    </>
  )
}
