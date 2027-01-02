import { useMemo, useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RefLink, RowLink, ToolbarButton, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { Freshness } from "@iot-os/ui/components/freshness"
import { Status } from "@iot-os/ui/components/status-mark"
import { GalleryThumbnailsIcon, ImageIcon, InboxIcon, ListIcon } from "lucide-react"
import { fleet, now, type FixtureDevice } from "../fixtures"

const meta: Meta = { title: "Components/DataTable" }
export default meta

const lifecycles = ["registered", "active", "deactivated", "archived"] as const

function Fleet({ rows = fleet, hideArchived = false }: { rows?: FixtureDevice[]; hideArchived?: boolean }) {
  // This fleet leaves archived devices out until Lifecycle says otherwise.
  const [lifecycle, setLifecycle] = useState(hideArchived ? "" : "all")
  const [search, setSearch] = useState("")
  const [profiles, setProfiles] = useState<string[]>([])
  const [sites, setSites] = useState<string[]>([])
  const columns = useMemo<DataColumn<FixtureDevice>[]>(
    () => [
      {
        id: "device",
        header: "Device",
        mobile: "title",
        sortable: true,
        searchable: true,
        value: (d) => d.name,
        cell: (d) => (
          <>
            <RowLink to={`/devices/${d.uuid}`} className="block truncate">{d.name}</RowLink>
            <span className="font-mono text-meta text-muted-foreground">{d.code}</span>
          </>
        ),
      },
      { id: "status", header: "Status", mobile: "badge", sortable: true, value: (d) => d.presence, cell: (d) => <Status value={d.lifecycle === "active" ? d.presence : d.lifecycle} /> },
      { id: "last-seen", header: "Last seen", sortable: true, value: (d) => d.lastSeen, cell: (d) => <Freshness at={d.lastSeen} expectedSeconds={d.expected} now={now} /> },
      { id: "profile", header: "Profile", sortable: true, value: (d) => d.profile, cell: (d) => (d.profile ? <RefLink to="/device-profiles">{d.profile}</RefLink> : <span className="text-muted-foreground">None</span>) },
      { id: "gateway", header: "Gateway", mobile: "hidden", value: (d) => d.gateway, cell: (d) => d.gateway ?? <span className="text-muted-foreground">None</span> },
      { id: "site", header: "Site", mobile: "hidden", hidden: true, value: (d) => d.site, cell: (d) => d.site ?? <span className="text-muted-foreground">None</span> },
      { id: "readings", header: "Readings, 24 h", align: "end", sortable: true, summary: "sum", value: (d) => d.readings, cell: (d) => d.readings.toLocaleString() },
    ],
    [],
  )
  const inView =
    lifecycle === "all"
      ? rows
      : rows.filter((d) => (lifecycle ? d.lifecycle === lifecycle : d.lifecycle !== "archived"))
  const archived = rows.filter((d) => d.lifecycle === "archived").length
  return (
    <DataTable
      id="story-fleet"
      label="Devices"
      noun={["device", "devices"]}
      rows={inView}
      rowKey={(d) => d.uuid}
      rowHref={(d) => `/devices/${d.uuid}`}
      columns={columns}
      defaultSort={[{ id: "device", desc: false }]}
      views={hideArchived ? undefined : {
        label: "Lifecycle",
        value: lifecycle,
        onChange: setLifecycle,
        options: [
          { value: "all", label: "All", count: rows.length },
          ...lifecycles.map((value) => ({ value, label: value[0].toUpperCase() + value.slice(1), count: rows.filter((d) => d.lifecycle === value).length })),
        ],
      }}
      search={{ label: "Search devices", placeholder: "Search name or code", value: search, onChange: setSearch }}
      filters={[
        ...(hideArchived
          ? [
              {
                id: "lifecycle",
                label: "Lifecycle",
                anyLabel: "Not archived",
                options: [...lifecycles, "all"].map((value) => ({ value, label: value[0].toUpperCase() + value.slice(1) })),
                value: lifecycle ? [lifecycle] : [],
                onChange: (value: string[]) => setLifecycle(value[0] ?? ""),
              },
            ]
          : []),
        { id: "profile", label: "Profile", multiple: true, options: [...new Set(rows.map((d) => d.profile).filter(Boolean))].map((p) => ({ value: p!, label: p! })), value: profiles, onChange: setProfiles, match: (d, value) => value.includes(d.profile ?? "") },
        { id: "site", label: "Site", options: [...new Set(rows.map((d) => d.site).filter(Boolean))].map((s) => ({ value: s!, label: s! })), value: sites, onChange: setSites, match: (d, value) => value.includes(d.site ?? "") },
      ]}
      groups={[
        {
          id: "gateway",
          label: "Gateway",
          value: (d) => d.gateway,
          note: (devices) => {
            const offline = devices.filter((d) => d.presence === "offline").length
            return offline ? <span className="text-destructive">{offline} offline</span> : null
          },
        },
        { id: "profile", label: "Profile", value: (d) => d.profile },
        { id: "site", label: "Site", value: (d) => d.site },
      ]}
      onReset={() => setLifecycle(hideArchived ? "" : "all")}
      toolbar={
        <ToolbarButton icon={<InboxIcon />} label="3 sources waiting in Discovery">
          <span className="tabular-nums">3</span>
        </ToolbarButton>
      }
      note={
        hideArchived && !lifecycle && (
          <>
            {archived} archived hidden{" "}
            <Button variant="link" size="sm" className="h-auto p-0 text-meta" onClick={() => setLifecycle("all")}>
              Show
            </Button>
          </>
        )
      }
      selectable
      exportName="devices"
      bulkActions={({ ids, clear }) => (
        <DropdownMenuItem onSelect={clear}>Archive {ids.length}</DropdownMenuItem>
      )}
      rowActions={() => (
        <>
          <DropdownMenuItem>Configuration</DropdownMenuItem>
          <DropdownMenuItem>Command log</DropdownMenuItem>
          <DropdownMenuItem>Copy device code</DropdownMenuItem>
        </>
      )}
      refreshSeconds={15}
    />
  )
}

/**
 * Every Filament-style feature on loaded rows: view tabs with counts; Group by, search,
 * and icon buttons named by tooltips (Filters with chips, Columns, and a page's own
 * `ToolbarButton` with a count); sorting, selection with Select all and Bulk actions
 * (Export CSV included), row actions, a summary row and client paging.
 */
export const AllFeatures: StoryObj = { render: () => <Fleet /> }

/**
 * Lifecycle inside Filters with a default ("Not archived") that is not counted as
 * a filter, and a footer note saying what the default view leaves out.
 */
export const ArchivedHidden: StoryObj = { render: () => <Fleet hideArchived /> }

/** No rows and nothing filtered: the page's empty state sits inside the panel. */
export const Empty: StoryObj = { render: () => <Fleet rows={[]} /> }

/** First load: skeleton rows that match the columns, and the count says Loading. */
export const Loading: StoryObj = {
  render: () => (
    <DataTable
      id="story-loading"
      label="Devices"
      noun={["device", "devices"]}
      rows={undefined}
      rowKey={(d: FixtureDevice) => d.uuid}
      columns={[
        { id: "device", header: "Device", cell: (d) => d.name },
        { id: "status", header: "Status", cell: (d) => d.presence },
        { id: "last-seen", header: "Last seen", cell: (d) => d.lastSeen },
      ]}
    />
  ),
}

type Reading = { id: string; at: number; value: number; configuration: number }
const readings: Reading[] = Array.from({ length: 120 }, (_, index) => ({
  id: `reading-${index}`,
  at: now - index * 60_000,
  value: Math.round((21 + Math.sin(index / 6) * 2) * 10) / 10,
  configuration: index < 70 ? 4 : 3,
}))

function ReadingLog() {
  const [loaded, setLoaded] = useState(40)
  const [loading, setLoading] = useState(false)
  return (
    <DataTable
      id="story-readings"
      label="Temperature records"
      noun={["record", "records"]}
      rows={readings.slice(0, loaded)}
      rowKey={(r) => r.id}
      columns={[
        { id: "at", header: "Received", mobile: "title", value: (r) => r.at, cell: (r) => new Date(r.at).toLocaleString() },
        { id: "value", header: "Value", mobile: "badge", align: "end", value: (r) => r.value, cell: (r) => <span className="tabular-nums">{r.value} °C</span> },
      ]}
      bounded
      separator={(row, previous) =>
        row.configuration !== previous?.configuration ? `Device configuration ${row.configuration}` : null
      }
      loadMore={{
        hasMore: loaded < readings.length,
        loading,
        label: "Load older",
        note: loaded < readings.length ? "newest first" : "all in this range",
        onLoadMore: () => {
          setLoading(true)
          setTimeout(() => {
            setLoaded((count) => count + 40)
            setLoading(false)
          }, 400)
        },
      }}
    />
  )
}

/**
 * A log from a cursor API with no total: rows scroll under a sticky header,
 * Load older appends the next batch, and a heading marks each configuration run.
 */
export const LoadMoreLog: StoryObj = { render: () => <ReadingLog /> }

type Source = { id: string; claimed: boolean }
const sources: Source[] = Array.from({ length: 247 }, (_, index) => ({
  id: `meter-${String(index + 1).padStart(3, "0")}`,
  claimed: index % 40 === 7,
}))

function ServerSources() {
  const [page, setPage] = useState(1)
  const [selection, setSelection] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const rows = sources.slice((page - 1) * 25, page * 25)
  return (
    <DataTable
      id="story-server-selection"
      label="Discovered sources"
      noun={["source", "sources"]}
      rows={rows}
      rowKey={(s) => s.id}
      rowLabel={(s) => s.id}
      columns={[
        { id: "source", header: "Source", mobile: "title", cell: (s) => <span className="font-mono text-code">{s.id}</span> },
        { id: "device", header: "Device", cell: (s) => (s.claimed ? "Onboarded" : <span className="text-muted-foreground">Not onboarded</span>) },
      ]}
      pagination={{ page, pageSize: 25, total: sources.length, onPageChange: setPage }}
      selectable
      canSelect={(s) => !s.claimed}
      selection={{ value: selection, onChange: setSelection }}
      selectAll={{
        count: sources.length,
        loading,
        onSelect: () => {
          setLoading(true)
          setTimeout(() => {
            setSelection(sources.filter((s) => !s.claimed).map((s) => s.id))
            setLoading(false)
          }, 400)
        },
      }}
      bulkActions={({ ids }) => (
        <DropdownMenuItem onSelect={() => setSelection([])}>Onboard {ids.length}</DropdownMenuItem>
      )}
    />
  )
}

/**
 * A server table whose page keeps the selection, so it spans pages: Select all N
 * matching asks the page to load every matching key, and `canSelect` disables the
 * boxes of rows that cannot be chosen (here, sources already onboarded).
 */
export const ServerSelection: StoryObj = { render: () => <ServerSources /> }

function OneAction() {
  const [selection, setSelection] = useState<string[]>([fleet[0].uuid, fleet[2].uuid])
  return (
    <DataTable
      id="story-one-action"
      label="Devices"
      noun={["device", "devices"]}
      rows={fleet.slice(0, 6)}
      rowKey={(d) => d.uuid}
      rowLabel={(d) => d.name}
      current={fleet[1].uuid}
      columns={[
        { id: "device", header: "Device", mobile: "title", cell: (d) => <RowLink to={`/devices/${d.uuid}`}>{d.name}</RowLink> },
        { id: "status", header: "Status", mobile: "badge", cell: (d) => <Status value={d.presence} /> },
      ]}
      selectable
      selection={{ value: selection, onChange: setSelection }}
      bulkAction={() => <Button size="sm" onClick={() => setSelection([])}>Acknowledge selected ({selection.length})</Button>}
    />
  )
}

/**
 * A list whose selection has one action shows it as a button in place of the Bulk actions
 * menu; on phones it sticks to the bottom of the screen. The second row is `current`, the
 * one open in a record sheet.
 */
export const OneBulkAction: StoryObj = { render: () => <OneAction /> }

function Places() {
  const [gallery, setGallery] = useState(true)
  return (
    <DataTable
      id="story-gallery"
      label="Devices"
      noun={["device", "devices"]}
      rows={fleet.slice(0, 6)}
      rowKey={(d) => d.uuid}
      rowLabel={(d) => d.name}
      rowHref={(d) => `/devices/${d.uuid}`}
      columns={[
        { id: "device", header: "Device", mobile: "title", sortable: true, value: (d) => d.name, cell: (d) => <RowLink to={`/devices/${d.uuid}`}>{d.name}</RowLink> },
        { id: "status", header: "Status", mobile: "badge", value: (d) => d.presence, cell: (d) => <Status value={d.presence} /> },
      ]}
      gallery={
        gallery
          ? (d) => (
              <>
                <div className="flex aspect-video items-center justify-center rounded-t-box border-b bg-sunken text-muted-foreground">
                  <ImageIcon className="size-6" aria-hidden />
                </div>
                <div className="flex min-w-0 flex-col gap-0.5 py-2.5 pr-10 pl-3">
                  <RowLink to={`/devices/${d.uuid}`} className="truncate">{d.name}</RowLink>
                  <Status value={d.presence} />
                </div>
              </>
            )
          : undefined
      }
      toolbar={<ToolbarButton icon={gallery ? <ListIcon /> : <GalleryThumbnailsIcon />} label={gallery ? "Show as a list" : "Show pictures"} onClick={() => setGallery(!gallery)} />}
      rowActions={() => <DropdownMenuItem>Open</DropdownMenuItem>}
    />
  )
}

/**
 * `gallery` draws each row as a card, for things people know by how they look. The page offers
 * the choice with a `ToolbarButton`; sorting moves to a menu, as on phones.
 */
export const Gallery: StoryObj = { render: () => <Places /> }
