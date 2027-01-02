import { useRef, useState } from "react"
import { keepPreviousData, useQueries, useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import type { Device } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RefLink, RowLink, type DataColumn, type DataFilter, type DataView } from "@iot-os/ui/components/data-table"
import { CopyButton, CopyText } from "@iot-os/ui/components/copy-text"
import { DropdownMenuItem, DropdownMenuLabel } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Freshness } from "@iot-os/ui/components/freshness"
import { useUrlState } from "@iot-os/ui/hooks/use-url-state"
import { ArchiveIcon, CpuIcon, MoveRightIcon, NetworkIcon, UnplugIcon } from "lucide-react"
import { api } from "../lib/api"
import { onboardingPath } from "./DeviceOnboarding"
import { EntityPicker } from "../hierarchy/EntityPicker"
import { PLACE_LIMIT, PlaceDevicesDialog } from "../hierarchy/PlaceDevicesDialog"
import { hierarchyPath } from "../hierarchy/shared"
import { usePageContext } from "../assistant/pageContext"
import { devicePath, discoveryPath, HealthStatus, profilePath, useDeviceOrganization, via } from "./shared"
import { deviceHealth, listStatuses, RECENT_DATA_MS, shortDeviceCode } from "./model"
import { MOVE_LIMIT, MoveDialog, useCanMove, type MoveSelection } from "./moves/MoveDialog"

/** The place filter's value for devices outside the hierarchy, `?entity=none`. */
const NOT_PLACED = "none"

/** Lifecycle choices after the default, "Not archived"; "All" includes archived devices. */
const lifecycleOptions = [
  { value: "registered", label: "Registered" },
  { value: "active", label: "Active" },
  { value: "deactivated", label: "Deactivated" },
  { value: "archived", label: "Archived" },
  { value: "all", label: "All" },
]
/** The statuses with a tab of their own; the rest are under Filters, "Other statuses". */
const statusTabs = [
  { value: "online", label: "Online" },
  { value: "offline", label: "Offline", tone: "critical" },
  { value: "unconfigured", label: "Needs setup", tone: "warning" },
] as const
const otherStatuses = listStatuses.filter((status) => !statusTabs.some((tab) => tab.value === status.value))
/** Lists show presence in Status and how recent the data is in Last seen, so "no recent data" never merges into one mark. */
export const listFreshness = { recentMs: Number.POSITIVE_INFINITY }
/** An active, online device that has been quiet for longer than RECENT_DATA_MS reads late. */
const expectedSeconds = (device: Device) =>
  device.lifecycle === "active" && device.presence === "online" ? RECENT_DATA_MS / 2000 : null

/**
 * What both lists of devices, the table and a phone's, share: the address's search and
 * filters, the counts, and what can be done with devices. `onDone` runs once devices were
 * moved or placed, when the selection is cleared.
 */
export function useDeviceDirectory({ onDone }: { onDone?: () => void } = {}) {
  const { org, capabilities, query: organization } = useDeviceOrganization()
  const canMove = useCanMove(org, capabilities.move)
  const [selected, setSelected] = useState<string[]>([])
  const done = () => {
    setSelected([])
    onDone?.()
  }
  const [moving, setMoving] = useState<MoveSelection[] | null>(null)
  const [placing, setPlacing] = useState<{ devices: Device[]; remove: boolean } | null>(null)
  // Selections span pages, so the dialogs name devices from every page seen.
  const seen = useRef(new Map<string, Device>())
  const url = useUrlState()
  const search = url.get("search"),
    lifecycle = url.get("lifecycle"),
    statuses = url.getAll("status"),
    // Sites are entities with the same UUIDs (spec 009), so older ?site= links filter by place.
    place = url.get("entity") || url.get("site"),
    profile = url.get("profile")
  const sort = url.get("sort") || "name"
  // The place filter and column appear once the organization has a hierarchy.
  const topLevel = useQuery({ queryKey: ["entities", org, "level", null, "count"], queryFn: () => api.entities(org) })
  const hasSites = (topLevel.data?.meta?.total ?? 0) > 0
  const placeEntity = useQuery({ queryKey: ["entity", org, place], queryFn: () => api.entity(org, place!), enabled: Boolean(place) && place !== NOT_PLACED })
  const canPlace = hasSites && Boolean(organization.data?.capabilities?.entities?.manage)
  const placeName = place === NOT_PLACED ? "Not placed" : placeEntity.data?.path
  const profiles = useQuery({
    queryKey: ["device-profiles", org, "filter-options"],
    queryFn: () => api.deviceProfiles(org, { perPage: 100 }),
    retry: false,
  })
  const listFilters = {
    search,
    status: statuses,
    entity_uuid: place === NOT_PLACED ? undefined : place || undefined,
    placed: place === NOT_PLACED ? ("0" as const) : undefined,
    profile_uuid: profile || undefined,
  }
  /** What every request of this list asks for; no lifecycle leaves archived devices out, "all" includes them. */
  const asked = {
    ...listFilters,
    lifecycle: lifecycle === "all" ? undefined : lifecycle || "current",
    sort: sort === "name" ? undefined : sort,
  }
  const listKey = { search, lifecycle, statuses, place, profile, sort }
  // The default view says how many archived devices it leaves out.
  const archived = useQuery({
    queryKey: ["devices", org, "archived-count", { search, statuses, place, profile }],
    queryFn: async () =>
      (await api.devices(org, { ...listFilters, lifecycle: "archived", per_page: 1 })).meta.total,
    enabled: !lifecycle,
    refetchInterval: 30000,
    refetchIntervalInBackground: false,
  })
  // One status that has a tab opens it; anything else, such as a link with two, is a filter.
  const tab = statuses.length === 1 ? statusTabs.find((item) => item.value === statuses[0]) : undefined
  const filterStatuses = tab ? [] : statuses
  // Each tab's count comes from the list itself, with the same search and filters, so it
  // matches the rows the tab opens (the overview counts by a looser rule).
  const counts = useQueries({
    queries: [undefined, ...statusTabs.map((item) => item.value)].map((status) => ({
      queryKey: ["devices", org, "status-count", { search, lifecycle, status, place, profile }],
      queryFn: async () =>
        (
          await api.devices(org, {
            ...listFilters,
            status: status ? [status] : [],
            lifecycle: asked.lifecycle,
            per_page: 1,
          })
        ).meta.total,
      placeholderData: keepPreviousData,
      refetchInterval: 30000,
      refetchIntervalInBackground: false,
    })),
  })
  const remember = (devices: Device[]) => devices.forEach((device) => seen.current.set(device.uuid, device))
  const chosen = (ids: string[]) => ids.flatMap((id) => seen.current.get(id) ?? [])
  const hiddenArchived = lifecycle ? 0 : (archived.data ?? 0)
  const showArchived = () => url.set({ lifecycle: "all" })
  const labelOf = (options: { value: string; label: string }[], value: string) => options.find((one) => one.value === value)?.label ?? value
  const profileName = profile && profiles.data?.data.find((one) => one.uuid === profile)?.name
  usePageContext({
    selected: selected.flatMap((id) => {
      const device = seen.current.get(id)
      return device ? [{ kind: "device" as const, uuid: device.uuid, name: device.name }] : []
    }),
    filters: {
      ...(search && { Search: search }),
      ...(statuses.length > 0 && { Status: statuses.map((value) => labelOf(listStatuses, value)).join(", ") }),
      ...(lifecycle && { Lifecycle: labelOf(lifecycleOptions, lifecycle) }),
      ...(place && placeName && { Place: placeName }),
      ...(profileName && { Profile: profileName }),
    },
  })

  /** Placing, moving or taking out these devices, as menu items; what cannot apply is left out. */
  const placeItems = (devices: Device[]) => {
    const placed = devices.filter((device) => device.entity)
    return (
      <>
        <DropdownMenuItem disabled={devices.length > PLACE_LIMIT} onSelect={() => setPlacing({ devices, remove: false })}>
          <NetworkIcon />
          {placed.length === devices.length ? "Move in the hierarchy…" : "Place in the hierarchy…"}
        </DropdownMenuItem>
        {placed.length > 0 && (
          <DropdownMenuItem disabled={devices.length > PLACE_LIMIT} onSelect={() => setPlacing({ devices: placed, remove: true })}>
            <UnplugIcon />
            Take out of the hierarchy…
          </DropdownMenuItem>
        )}
        {devices.length > PLACE_LIMIT && (
          <DropdownMenuLabel className="font-normal">Place at most {PLACE_LIMIT} devices at a time.</DropdownMenuLabel>
        )}
      </>
    )
  }

  const filters: DataFilter<Device>[] = [
    {
      id: "status",
      label: "Status",
      fieldLabel: "Other statuses",
      anyLabel: "Any",
      multiple: true,
      // A link can ask for a tab's status beside another one; it stays listed to be removed.
      options: listStatuses.filter((status) => otherStatuses.includes(status) || filterStatuses.includes(status.value)),
      value: filterStatuses,
      onChange: (value: string[]) => url.set({ status: value }),
    },
    ...(hasSites || place
      ? [
          {
            id: "place",
            label: "Place",
            options: place ? [{ value: place, label: placeName ?? "One place" }] : [],
            value: place ? [place] : [],
            onChange: (value: string[]) => url.set({ entity: value[0] ?? null, site: null }),
            control: (
              <EntityPicker
                org={org}
                label="Place, and below"
                value={place ?? ""}
                selectedLabel={placeName}
                none="Anywhere"
                extra={[{ value: NOT_PLACED, label: "Not placed" }]}
                placeholder="Anywhere"
                onChange={(uuid) => url.set({ entity: uuid || null, site: null })}
              />
            ),
          },
        ]
      : []),
    {
      id: "lifecycle",
      label: "Lifecycle",
      anyLabel: "Not archived",
      options: lifecycleOptions,
      value: lifecycle ? [lifecycle] : [],
      onChange: (value: string[]) => url.set({ lifecycle: value[0] ?? null }),
    },
    ...(profiles.data?.data.length
      ? [
          {
            id: "profile",
            label: "Profile",
            options: profiles.data.data.map((p) => ({ value: p.uuid, label: p.name })),
            value: profile ? [profile] : [],
            onChange: (value: string[]) => url.set({ profile: value[0] ?? null }),
          },
        ]
      : []),
  ]
  /** What can be done with the selected devices, as menu items; null when nothing can. */
  const bulkItems = (ids: string[]) =>
    (canPlace || canMove) && (
      <>
        {canPlace && placeItems(chosen(ids))}
        {canMove && (
          <>
            <DropdownMenuItem
              disabled={ids.length > MOVE_LIMIT}
              onSelect={() => setMoving(chosen(ids))}
            >
              <MoveRightIcon />
              Move to organization
            </DropdownMenuItem>
            {ids.length > MOVE_LIMIT && (
              <DropdownMenuLabel className="font-normal">Move at most {MOVE_LIMIT} devices at a time.</DropdownMenuLabel>
            )}
          </>
        )}
      </>
    )
  const views = (shown: number | undefined): DataView[] =>
    // The open view counts the rows it shows, which refresh faster than the other counts.
    [{ value: "all", label: "All" }, ...statusTabs].map((item, index) => ({
      ...item,
      count: shown !== undefined && (tab ? tab.value === item.value : item.value === "all" && !statuses.length) ? shown : counts[index].data,
    }))
  const archivedNote = !lifecycle && (
    <>
      {hiddenArchived
        ? `${hiddenArchived.toLocaleString()} archived ${hiddenArchived === 1 ? "device" : "devices"} hidden`
        : "Archived devices hidden"}{" "}
      <Button variant="link" size="sm" className="h-auto p-0 text-meta" aria-label="Show archived devices" onClick={showArchived}>
        Show
      </Button>
    </>
  )
  const empty = hiddenArchived ? (
    <EmptyState
      inset
      icon={<ArchiveIcon />}
      title="No current devices"
      description={`${hiddenArchived.toLocaleString()} archived ${hiddenArchived === 1 ? "device is" : "devices are"} hidden from this list.`}
      action={
        <Button variant="outline" size="sm" onClick={showArchived}>
          Show archived devices
        </Button>
      }
    />
  ) : (
    <EmptyState
      inset
      icon={<CpuIcon />}
      title="No devices yet"
      description={
        capabilities.manage
          ? "Connect your first device with a profile and a guided setup."
          : undefined
      }
      action={
        capabilities.manage && (
          <>
            <Button size="sm" asChild>
              <Link to={onboardingPath(org)}>Add device</Link>
            </Button>
            <Button asChild variant="outline" size="sm">
              <Link to={discoveryPath(org)}>Open discovery</Link>
            </Button>
          </>
        )
      }
    />
  )
  const dialogs = (
    <>
      {moving && (
        <MoveDialog
          org={org}
          organizationName={organization.data?.name ?? "this organization"}
          devices={moving}
          origin="devices"
          onClose={() => setMoving(null)}
          onMoved={done}
        />
      )}
      {placing && (
        <PlaceDevicesDialog
          org={org}
          devices={placing.devices}
          remove={placing.remove}
          onClose={() => setPlacing(null)}
          onPlaced={done}
        />
      )}
    </>
  )
  return {
    org, capabilities, url, search, sort, asked, listKey, hasSites, canPlace, canBulk: canPlace || canMove,
    view: tab?.value ?? (statuses.length ? "" : "all"), views, filters, archivedNote, empty, dialogs, placeItems, bulkItems,
    // "All" widens the default view, so its count reads as a total, not a match.
    filtered: Boolean(search || statuses.length || (lifecycle && lifecycle !== "all") || place || profile),
    reset: () => url.clear(["search", "status", "lifecycle", "site", "entity", "profile"]),
    setView: (value: string) => url.set({ status: value === "all" ? null : value }),
    selected, setSelected, remember, chosen,
  }
}

/** The table's columns, which are also those of its export. */
export const deviceColumns = (org: string, hasSites: boolean, serverSorts: boolean): DataColumn<Device>[] => [
  {
    id: "device",
    header: "Device",
    sortable: serverSorts,
    className: "max-w-72",
    value: (device) => device.name,
    cell: (device) => (
      <div className="flex min-w-0 items-center gap-1">
        <RowLink to={devicePath(org, device.uuid)} className="truncate">
          {device.name}
        </RowLink>
        {/* Shown on hover or focus; always on touch screens, which have no hover. */}
        <CopyButton
          value={device.name}
          label="device name"
          onCopied={() => toast.success("Device name copied")}
          className="shrink-0 opacity-0 focus-visible:opacity-100 in-[tr:hover]:opacity-100 pointer-coarse:opacity-100"
        />
      </div>
    ),
  },
  {
    id: "code",
    header: "Device code",
    sortable: serverSorts,
    className: "max-w-56",
    value: (device) => device.code,
    cell: (device) => (
      <CopyText
        value={device.code}
        label="device code"
        mono
        className="text-meta"
        onCopied={() => toast.success("Device code copied")}
      >
        {shortDeviceCode(device.code)}
      </CopyText>
    ),
  },
  {
    id: "status",
    header: "Status",
    value: (device) => deviceHealth(device, listFreshness).label,
    cell: (device) => <HealthStatus device={device} freshness={listFreshness} />,
  },
  {
    id: "last-seen",
    header: "Last seen",
    sortable: serverSorts,
    className: "whitespace-nowrap",
    value: (device) => device.last_seen_at,
    cell: (device) => (
      <Freshness at={device.last_seen_at} expectedSeconds={expectedSeconds(device)} />
    ),
  },
  {
    id: "profile",
    header: "Profile",
    className: "max-w-64 truncate",
    value: (device) => device.profile?.name,
    cell: (device) =>
      device.profile ? (
        <RefLink to={profilePath(org, device.profile.uuid)} title={device.profile.name}>
          {device.profile.name}
        </RefLink>
      ) : (
        <span className="text-muted-foreground">None</span>
      ),
  },
  ...(hasSites
    ? [
        {
          id: "place",
          header: "Place",
          className: "max-w-64 truncate",
          value: (device) => device.entity?.path,
          cell: (device) =>
            device.entity ? (
              <RefLink to={hierarchyPath(org, device.entity.uuid)} title={device.entity.path}>
                {device.entity.path}
              </RefLink>
            ) : (
              <span className="text-muted-foreground">Not placed</span>
            ),
        } satisfies DataColumn<Device>,
      ]
    : []),
  {
    id: "gateway",
    header: "Gateway",
    className: "max-w-56 truncate",
    // An adapter-fed device reads through its adapter, never a gateway anyone manages;
    // a hosted device's pipe belongs to another organization and is never linked (spec 031).
    value: (device) => (device.pipe?.hosted ? hostedPipe(device) : device.candidate && via(org, device.candidate.gateway).label),
    cell: (device) =>
      device.pipe?.hosted ? (
        <span className="text-muted-foreground">{hostedPipe(device)}</span>
      ) : device.candidate?.gateway ? (
        // The link is cut to the cell itself, so a long name never reaches under the row's menu.
        <RefLink className="block truncate" to={via(org, device.candidate.gateway).to} title={via(org, device.candidate.gateway).label}>
          {via(org, device.candidate.gateway).label}
        </RefLink>
      ) : device.candidate ? (
        <span className="text-muted-foreground">{via(org, null).label}</span>
      ) : (
        <span className="text-muted-foreground">None</span>
      ),
  },
]

/** "Adapter: Vendor trackers (Integrator)": a hosted device's pipe, by name and owner only. */
export function hostedPipe(device: Device): string {
  const pipe = device.pipe
  return pipe ? `${pipe.kind === "adapter" ? "Adapter" : "Gateway"}: ${pipe.name} (${pipe.owner_organization_name})` : ""
}

/** How many sources report data that no device uses yet, and how to say so. */
export function useSourcesWaiting(org: string, enabled = true) {
  const pending = useQuery({
    queryKey: ["discovery-directory", org, "pending-count"],
    queryFn: () => api.discoveryPage(org, { available: 1, per_page: 1 }),
    enabled,
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
  })
  return pending.data?.meta?.total ?? 0
}
