import { useMemo, useState } from "react"
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import type { Device } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataFilterSheet, exportRows } from "@iot-os/ui/components/data-table"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { FilterSearch } from "@iot-os/ui/components/filter-bar"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { PhoneList, PhoneSelectBar, PhoneSort, type PhoneRow } from "@iot-os/ui/components/phone-list"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { formatAge } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"
import { ChevronRightIcon, DownloadIcon, InboxIcon, ListChecksIcon, PlusIcon } from "lucide-react"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { useListReadings } from "../lib/readings"
import { onboardingPath } from "./DeviceOnboarding"
import { deviceColumns, listFreshness, useDeviceDirectory, useSourcesWaiting } from "./directory"
import { deviceHealth } from "./model"
import { rowReading, type RowReading } from "./reading"
import { devicePath, discoveryPath } from "./shared"

const PAGE = 25
const sorts = [
  { value: "name", label: "Name, A to Z" },
  { value: "-name", label: "Name, Z to A" },
  { value: "code", label: "Device code, A to Z" },
  { value: "-code", label: "Device code, Z to A" },
  { value: "-last_seen", label: "Seen most recently first" },
  { value: "last_seen", label: "Seen longest ago first" },
]
/** A reading or a word in the color of its mark. */
const ink = (tone: StatusTone | null) =>
  tone === "critical" ? "text-destructive" : tone === "warning" ? "text-warning" : tone === "info" ? "text-info" : tone === "muted" && "text-muted-foreground"

/** The right end of a row: two short lines of a height that never changes, so that nothing jumps. */
function Reading({ reading, now }: { reading: RowReading; now: number }) {
  if (reading.kind === "none") return null
  const box = "flex min-h-10 min-w-20 max-w-40 flex-col items-end justify-center"
  if (reading.kind === "asking")
    return (
      <span className={cn(box, "gap-1.5")}>
        <Skeleton className="h-4 w-16" />
        <Skeleton className="h-3 w-8" />
      </span>
    )
  const age = reading.at && formatAge(reading.at, now)
  if (reading.kind === "words")
    return (
      <span className={box}>
        <span className={cn("text-body font-medium", ink(reading.tone))}>{reading.words}</span>
        {age && <span className="text-meta text-muted-foreground tabular-nums">{age}</span>}
      </span>
    )
  const { severity, stale, uncertain } = reading
  return (
    <span className={box}>
      <span className="max-w-full break-words">
        <span className="sr-only">{reading.label} </span>
        <span
          className={cn(
            "font-mono text-base leading-snug tabular-nums",
            ink(stale ? "muted" : severity),
          )}
        >
          {reading.value}
        </span>
        {reading.unit && <span className="text-meta text-muted-foreground"> {reading.unit}</span>}
      </span>
      <span className="text-meta text-muted-foreground tabular-nums">
        {uncertain && <span className="text-warning">uncertain{age && ", "}</span>}
        {age && <span className={cn(stale && "text-warning")}>{age}</span>}
      </span>
    </span>
  )
}

/** One device as a phone's list says it (spec 056, FR-023): its state, name, place and one reading. */
function devicePhoneRow(device: Device, reading: RowReading, now: number): PhoneRow {
  const health = deviceHealth(device, listFreshness)
  const severity = reading.kind === "value" ? reading.severity : null
  // Said beside the reading, or by it: everything else about a device's state is said here.
  const said = ["online", "offline", "unseen"].includes(health.key) || device.lifecycle === "registered"
  const line = [
    !said && health.label,
    device.entity?.name ?? device.site?.name,
    // "On" and "0.88" say little without the name of what they measure.
    reading.kind === "value" && !reading.unit && reading.label,
  ].filter(Boolean)
  return {
    title: device.name,
    lead: (
      <StatusMark tone={severity ?? health.tone}>
        <span className="sr-only">
          {health.label}
          {severity && `, ${severity} alert`}
        </span>
      </StatusMark>
    ),
    lines: [null, line.length > 0 && line.join(" · ")],
    value: <Reading reading={reading} now={now} />,
  }
}

/** Devices at phone width (spec 056, US4): what each one reads now, without opening it. */
export function PhoneDevices() {
  const [selecting, setSelecting] = useState(false)
  const list = useDeviceDirectory({ onDone: () => setSelecting(false) })
  const { org, capabilities, url, sort } = list
  const now = useNow()
  const pages = useInfiniteQuery({
    queryKey: ["devices", org, "phone", list.listKey],
    queryFn: ({ pageParam }) => api.devices(org, { ...list.asked, page: pageParam, per_page: PAGE }),
    initialPageParam: 1,
    getNextPageParam: ({ meta }) => (meta.current_page < meta.last_page ? meta.current_page + 1 : undefined),
    placeholderData: keepPreviousData,
    // Every loaded page is asked for again, so a long list is asked for less often.
    refetchInterval: (current) => 5000 * Math.max(1, current.state.data?.pages.length ?? 1),
  })
  const rows = useMemo(() => {
    // A new device pushes the last row of a page into the next one.
    const seen = new Set<string>()
    return pages.data?.pages.flatMap((page) => page.data).filter((device) => !seen.has(device.uuid) && seen.add(device.uuid))
  }, [pages.data])
  list.remember(rows ?? [])
  const readings = useListReadings({
    name: "device-readings",
    org,
    // A device that was never set up has none.
    uuids: (rows ?? []).filter((device) => device.lifecycle !== "registered").map((device) => device.uuid),
    ask: (uuids, signal) => api.deviceReadings(org, uuids, signal),
    keyOf: (reading) => reading.device_uuid,
  })
  const waiting = useSourcesWaiting(org, capabilities.manage)
  const total = pages.data?.pages.at(-1)?.meta.total
  const { selected } = list
  const stop = () => {
    setSelecting(false)
    list.setSelected([])
  }
  const all = rows?.map((device) => device.uuid) ?? []
  const count = `${selected.length.toLocaleString()} ${selected.length === 1 ? "device" : "devices"}`

  return (
    <>
      {selecting ? (
        <PhoneSelectBar count={selected.length} onStop={stop}>
          <Button variant="ghost" size="sm" disabled={!all.length} onClick={() => list.setSelected(all.every((uuid) => selected.includes(uuid)) ? [] : [...new Set([...selected, ...all])])}>
            {all.every((uuid) => selected.includes(uuid)) ? "Clear" : `Select all ${all.length.toLocaleString()}`}
          </Button>
        </PhoneSelectBar>
      ) : (
        <PageHeader
          title="Devices"
          phoneTools={<DataFilterSheet icon label="Devices" filters={list.filters} onReset={list.reset} />}
          actions={
            <>
              {capabilities.manage && (
                <Button size="sm" asChild>
                  <Link data-guide="devices.add" to={onboardingPath(org)}>
                    <PlusIcon data-icon="inline-start" />
                    Add device
                  </Link>
                </Button>
              )}
              <Button variant="ghost" size="sm" disabled={!all.length} onClick={() => setSelecting(true)}>
                <ListChecksIcon data-icon="inline-start" />
                Select
              </Button>
              <PhoneSort label="devices" value={sort} options={sorts} onChange={(value) => url.set({ sort: value === "name" ? null : value })} />
            </>
          }
        />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-3 px-4 pt-1 pb-4">
        <FilterSearch
          label="Search devices"
          placeholder="Name or code"
          value={list.search}
          onChange={(event) => url.set({ search: event.target.value })}
        />
        <PhoneList
          label="Devices"
          noun={["device", "devices"]}
          views={{ label: "Status", value: list.view, options: list.views(pages.isPlaceholderData ? undefined : total), onChange: list.setView }}
          filters={list.filters}
          filtered={list.filtered}
          onReset={list.reset}
          lead={
            waiting > 0 && (
              <Link to={discoveryPath(org)} className="tap-target -my-1 flex min-h-7 w-fit items-center gap-2 rounded-sm text-body text-primary outline-none focus-visible:ring-2 focus-visible:ring-ring">
                <InboxIcon aria-hidden="true" className="size-4 shrink-0" />
                {waiting === 1 ? "1 new data source is waiting" : `${waiting.toLocaleString()} new data sources are waiting`}
                <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
              </Link>
            )
          }
          notice={readings.state === "unavailable" && "Readings cannot be read right now. The devices themselves are up to date."}
          error={pages.error && !rows ? <RequestError error={pages.error} /> : undefined}
          sections={[
            {
              id: "devices",
              rows,
              hasMore: pages.hasNextPage,
              loadingMore: pages.isFetchingNextPage,
              onMore: () => void pages.fetchNextPage(),
            },
          ]}
          rowKey={(device) => device.uuid}
          rowHref={(device) => devicePath(org, device.uuid)}
          row={(device) => devicePhoneRow(device, rowReading(device, readings), now)}
          selecting={selecting}
          selection={{ value: selected, onChange: list.setSelected }}
          empty={list.empty}
          action={
            selecting &&
            selected.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button className="w-full">Actions for {count}</Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent side="top" className="w-(--radix-dropdown-menu-trigger-width) **:[[role=menuitem]]:min-h-11">
                  {list.bulkItems(selected)}
                  {list.canBulk && <DropdownMenuSeparator />}
                  <DropdownMenuItem onSelect={() => exportRows("devices", deviceColumns(org, list.hasSites, false), list.chosen(selected))}>
                    <DownloadIcon />
                    Export CSV
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            )
          }
        >
          {list.archivedNote && !selecting && rows && rows.length > 0 && <p className="text-meta text-muted-foreground">{list.archivedNote}</p>}
        </PhoneList>
      </div>
      {list.dialogs}
    </>
  )
}
