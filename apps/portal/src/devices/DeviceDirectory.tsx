import { useMemo, useRef, useState, type ReactNode } from "react"
import { keepPreviousData, useQueries, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate } from "react-router-dom"
import { useForm } from "react-hook-form"
import { toast } from "sonner"
import { ApiError, type Device, type DeviceInput } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import {
  DataTable,
  RefLink,
  RowLink,
  type DataColumn,
  type DataGroup,
} from "@iot-os/ui/components/data-table"
import { CopyButton, CopyText } from "@iot-os/ui/components/copy-text"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { DropdownMenuItem, DropdownMenuLabel } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { FieldGroup } from "@iot-os/ui/components/field"
import { Freshness } from "@iot-os/ui/components/freshness"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import { useUrlState } from "@iot-os/ui/hooks/use-url-state"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { ArchiveIcon, CpuIcon, InboxIcon, MoveRightIcon, NetworkIcon, PlusIcon, UnplugIcon } from "lucide-react"
import { api } from "../lib/api"
import { onboardingPath } from "./DeviceOnboarding"
import { EntityPicker } from "../hierarchy/EntityPicker"
import { PLACE_LIMIT, PlaceDevicesDialog } from "../hierarchy/PlaceDevicesDialog"
import { hierarchyPath } from "../hierarchy/shared"
import { usePageContext } from "../assistant/pageContext"
import { useDirtyContext, useUnsaved } from "../lib/unsaved"
import {
  TextField,
  RequestError,
  EditorSheet,
  SaveBar,
  fieldError,
} from "../components/forms"
import {
  devicePath,
  discoveryPath,
  HealthStatus,
  profilePath,
  useDeviceOrganization,
  via,
} from "./shared"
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
const listFreshness = { recentMs: Number.POSITIVE_INFINITY }
/** An active, online device that has been quiet for longer than RECENT_DATA_MS reads late. */
const expectedSeconds = (device: Device) =>
  device.lifecycle === "active" && device.presence === "online" ? RECENT_DATA_MS / 2000 : null

/** Sortable columns and the devices API sort each one maps to. */
const sortColumns: Record<string, string> = { device: "name", code: "code", "last-seen": "last_seen" }

/** A gateway's heading says how many of its devices on this page are offline. */
function offlineNote(devices: Device[]) {
  const offline = devices.filter((device) => deviceHealth(device, listFreshness).label === "Offline").length
  return offline ? <span className="text-destructive">{offline.toLocaleString()} offline</span> : null
}

export function DeviceDirectory() {
  const { org, capabilities, query: organization } = useDeviceOrganization()
  const canMove = useCanMove(org, capabilities.move)
  const [selected, setSelected] = useState<string[]>([])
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
  const page = Number(url.get("page") || 1),
    pageSize = Number(url.get("per_page") || 25),
    sort = url.get("sort") || "name"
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
  const [quickEdit, setQuickEdit] = useState<Device>()
  const listFilters = {
    search,
    status: statuses,
    entity_uuid: place === NOT_PLACED ? undefined : place || undefined,
    placed: place === NOT_PLACED ? ("0" as const) : undefined,
    profile_uuid: profile || undefined,
  }
  const query = useQuery({
    queryKey: ["devices", org, { search, lifecycle, statuses, place, profile, sort, page, pageSize }],
    queryFn: () =>
      api.devices(org, {
        ...listFilters,
        // No lifecycle leaves archived devices out; "all" includes them.
        lifecycle: lifecycle === "all" ? undefined : lifecycle || "current",
        sort: sort === "name" ? undefined : sort,
        page,
        per_page: pageSize,
      }),
    placeholderData: keepPreviousData,
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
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
            lifecycle: lifecycle === "all" ? undefined : lifecycle || "current",
            per_page: 1,
          })
        ).meta.total,
      placeholderData: keepPreviousData,
      refetchInterval: 30000,
      refetchIntervalInBackground: false,
    })),
  })
  for (const device of query.data?.data ?? []) seen.current.set(device.uuid, device)
  const hiddenArchived = lifecycle ? 0 : (archived.data ?? 0)
  const showArchived = () => url.set({ lifecycle: "all" })
  // Headers sort on the server once it echoes the applied sort; sorting one page locally would mislead.
  const serverSorts = Boolean(query.data?.meta.sort)
  const sortKey = sort.replace(/^-/, "")
  const sortState = [
    {
      id: Object.keys(sortColumns).find((id) => sortColumns[id] === sortKey) ?? "device",
      desc: sort.startsWith("-"),
    },
  ]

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

  const columns = useMemo<DataColumn<Device>[]>(
    () => [
      {
        id: "device",
        header: "Device",
        mobile: "title",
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
        mobile: "badge",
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
              mobile: "hidden",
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
        mobile: "hidden",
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
    ],
    [org, hasSites, serverSorts],
  )
  const groups = useMemo<DataGroup<Device>[]>(
    () => [
      { id: "status", label: "Status", value: (device) => deviceHealth(device, listFreshness).label },
      { id: "profile", label: "Profile", value: (device) => device.profile?.name },
      { id: "gateway", label: "Gateway", value: (device) => (device.pipe?.hosted ? hostedPipe(device) : device.candidate && via(org, device.candidate.gateway).label), note: offlineNote },
      ...(hasSites ? [{ id: "site", label: "Site", value: (device: Device) => device.site?.name }, { id: "place", label: "Place", value: (device: Device) => device.entity?.path }] : []),
    ],
    [org, hasSites],
  )

  return (
    <CollectionPage
      title="Devices"
      actions={
        capabilities.manage && (
          <Button size="sm" asChild>
            <Link data-guide="devices.add" to={onboardingPath(org)}>
              <PlusIcon data-icon="inline-start" />
              Add device
            </Link>
          </Button>
        )
      }
    >
      <DataTable
        id="devices"
        label="Devices"
        noun={["device", "devices"]}
        rows={query.data?.data}
        rowKey={(device) => device.uuid}
        rowLabel={(device) => device.name}
        rowHref={(device) => devicePath(org, device.uuid)}
        columns={columns}
        sort={
          serverSorts
            ? {
                value: sortState,
                onChange: (next) => {
                  const value = `${next[0]?.desc ? "-" : ""}${sortColumns[next[0]?.id ?? "device"] ?? "name"}`
                  url.set({ sort: value === "name" ? null : value })
                },
              }
            : undefined
        }
        groups={groups}
        error={query.error ? <RequestError error={query.error} /> : undefined}
        search={{
          label: "Search devices",
          placeholder: "Search name or code",
          value: search,
          onChange: (value) => url.set({ search: value }),
        }}
        views={{
          label: "Status",
          // The open tab counts the rows it shows, which refresh faster than the other counts.
          value: tab?.value ?? "all",
          options: [{ value: "all", label: "All" }, ...statusTabs].map((item, index) => ({
            ...item,
            count:
              query.data && !query.isPlaceholderData && (tab ? tab.value === item.value : item.value === "all" && !statuses.length)
                ? query.data.meta.total
                : counts[index].data,
          })),
          onChange: (value) => url.set({ status: value === "all" ? null : value }),
        }}
        filters={[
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
        ]}
        // "All" widens the default view, so its count reads as a total, not a match.
        filtered={Boolean(search || statuses.length || (lifecycle && lifecycle !== "all") || place || profile)}
        onReset={() => url.clear(["search", "status", "lifecycle", "site", "entity", "profile"])}
        toolbar={capabilities.manage && <DiscoveryWaiting org={org} />}
        note={
          !lifecycle && (
            <>
              {hiddenArchived
                ? `${hiddenArchived.toLocaleString()} archived ${hiddenArchived === 1 ? "device" : "devices"} hidden`
                : "Archived devices hidden"}{" "}
              <Button
                variant="link"
                size="sm"
                className="h-auto p-0 text-meta"
                aria-label="Show archived devices"
                onClick={showArchived}
              >
                Show
              </Button>
            </>
          )
        }
        pagination={{
          page,
          pageSize,
          total: query.data?.meta.total ?? 0,
          onPageChange: (next) => url.set({ page: next > 1 ? String(next) : null }),
          onPageSizeChange: (next) => url.set({ per_page: next === 25 ? null : String(next) }),
        }}
        selectable
        selection={{ value: selected, onChange: setSelected }}
        bulkActions={({ ids }) =>
          (canPlace || canMove) && (
            <>
              {canPlace && placeItems(ids.flatMap((id) => seen.current.get(id) ?? []))}
              {canMove && (
                <>
                  <DropdownMenuItem
                    disabled={ids.length > MOVE_LIMIT}
                    onSelect={() => setMoving(ids.flatMap((id) => seen.current.get(id) ?? []))}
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
        }
        exportName="devices"
        rowActions={(device) => (
          <DeviceActions
            org={org}
            device={device}
            onQuickEdit={capabilities.manage ? () => setQuickEdit(device) : undefined}
            place={canPlace && device.lifecycle !== "archived" ? placeItems([device]) : undefined}
          />
        )}
        refreshSeconds={5}
        empty={
          hiddenArchived ? (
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
        }
      />
      {moving && (
        <MoveDialog
          org={org}
          organizationName={organization.data?.name ?? "this organization"}
          devices={moving}
          origin="devices"
          onClose={() => setMoving(null)}
          onMoved={() => setSelected([])}
        />
      )}
      {placing && (
        <PlaceDevicesDialog
          org={org}
          devices={placing.devices}
          remove={placing.remove}
          onClose={() => setPlacing(null)}
          onPlaced={() => setSelected([])}
        />
      )}
      {quickEdit && (
        <QuickEditDialog
          org={org}
          device={quickEdit}
          onClose={() => setQuickEdit(undefined)}
        />
      )}
    </CollectionPage>
  )
}

/** "Adapter: Vendor trackers (Integrator)": a hosted device's pipe, by name and owner only. */
function hostedPipe(device: Device): string {
  const pipe = device.pipe
  return pipe ? `${pipe.kind === "adapter" ? "Adapter" : "Gateway"}: ${pipe.name} (${pipe.owner_organization_name})` : ""
}

function DeviceActions({
  org,
  device,
  onQuickEdit,
  place,
}: {
  org: string
  device: Device
  onQuickEdit?: () => void
  /** Items that place the device in the hierarchy. */
  place?: ReactNode
}) {
  return (
    <>
      {onQuickEdit && <DropdownMenuItem onSelect={onQuickEdit}>Quick edit</DropdownMenuItem>}
      {place}
      <DropdownMenuItem asChild>
        <Link to={devicePath(org, device.uuid) + "/configuration"}>Configuration</Link>
      </DropdownMenuItem>
      <DropdownMenuItem asChild>
        <Link to={devicePath(org, device.uuid) + "/commands"}>Command log</Link>
      </DropdownMenuItem>
      <DropdownMenuItem
        onSelect={() =>
          navigator.clipboard
            .writeText(device.code)
            .then(() => toast.success("Device code copied"))
            .catch(() => toast.error("Couldn't copy the device code"))
        }
      >
        Copy device code
      </DropdownMenuItem>
    </>
  )
}

type QuickEditForm = { name: string; description: string; tags: string }
const quickEditForm = (device: Device): QuickEditForm => ({
  name: device.name,
  description: device.description ?? "",
  tags: (device.tags ?? []).join(", "),
})

/** Name, description and tags from the list; everything else stays as saved. */
function QuickEditDialog({
  org,
  device,
  onClose,
}: {
  org: string
  device: Device
  onClose: () => void
}) {
  const cache = useQueryClient()
  // What the form was filled from. Its revision is the one sent, never the refreshing list's:
  // that would pass off values nobody has seen here as read.
  const [filledFrom, setFilledFrom] = useState(device)
  const form = useForm<QuickEditForm>({ defaultValues: quickEditForm(device) })
  const [error, setError] = useState<unknown>(null)
  const [refilled, setRefilled] = useState(false)
  // Reading dirtyFields keeps them tracked, for keepDirtyValues below.
  const { isSubmitting: busy, dirtyFields: _tracked } = form.formState
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Quick edit</DialogTitle>
          <DialogDescription className="font-mono">{device.code}</DialogDescription>
        </DialogHeader>
        <form
          className="flex min-w-0 flex-col gap-4"
          onSubmit={form.handleSubmit(async (values) => {
            setError(null)
            setRefilled(false)
            try {
              const saved = await api.updateDevice(org, device.uuid, {
                name: values.name.trim(),
                code: filledFrom.code,
                description: values.description.trim() || null,
                tags: values.tags.split(",").map((tag) => tag.trim()).filter(Boolean),
                draft_revision: filledFrom.draft_revision,
              })
              cache.setQueryData(["device", org, device.uuid], saved)
              await cache.invalidateQueries({ queryKey: ["devices", org] })
              toast.success("Device updated")
              onClose()
            } catch (reason) {
              if (reason instanceof ApiError && reason.status === 409) {
                void cache.invalidateQueries({ queryKey: ["devices", org] })
                const latest = await api.device(org, device.uuid).catch(() => null)
                // Someone saved it since: what was not edited here takes their values, so saving
                // again changes only what was.
                if (latest && latest.draft_revision !== filledFrom.draft_revision) {
                  form.reset(quickEditForm(latest), { keepDirtyValues: true })
                  setFilledFrom(latest)
                  setRefilled(true)
                  return
                }
              }
              setError(reason)
            }
          })}
        >
          <FieldGroup>
            <TextField
              label="Device name"
              required
              autoFocus
              maxLength={255}
              error={fieldError(error, "name")}
              {...form.register("name", { required: true })}
            />
            <TextField
              label="Description"
              error={fieldError(error, "description")}
              {...form.register("description")}
            />
            <TextField
              label="Tags"
              placeholder="Line 2, Energy"
              help="Separate tags with commas."
              error={fieldError(error, "tags") ?? fieldError(error, "tags.0")}
              {...form.register("tags")}
            />
          </FieldGroup>
          {refilled ? (
            <Alert>
              <AlertDescription>
                This device changed since you opened it. The fields you did not edit show the latest
                version; save again to apply your changes to it.
              </AlertDescription>
            </Alert>
          ) : (
            !fieldError(error, "name") &&
            !fieldError(error, "description") &&
            !fieldError(error, "tags") && <RequestError error={error} />
          )}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !form.watch("name").trim()}>
              {busy ? "Saving…" : "Save"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** Sources that report data but no device uses yet: a quiet link to Discovery in the toolbar. */
function DiscoveryWaiting({ org }: { org: string }) {
  const pending = useQuery({
    queryKey: ["discovery-directory", org, "pending-count"],
    queryFn: () => api.discoveryPage(org, { available: 1, per_page: 1 }),
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
  })
  const count = pending.data?.meta?.total ?? 0
  if (!count) return null
  const label = count === 1 ? "1 source waiting in Discovery" : `${count} sources waiting in Discovery`
  // Icon and count, like the table's own toolbar buttons; the tooltip says what waits.
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="outline"
          size="sm"
          asChild
          className="border-primary/40 bg-accent text-accent-foreground hover:bg-accent/80"
        >
          <Link to={discoveryPath(org)} aria-label={label}>
            <InboxIcon data-icon="inline-start" />
            <span className="tabular-nums">{count.toLocaleString()}</span>
          </Link>
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

export function RegisterDevice({
  org,
  candidate,
  onClose,
}: {
  org: string
  candidate?: string
  onClose: () => void
}) {
  const navigate = useNavigate(),
    cache = useQueryClient()
  const { setDirty } = useDirtyContext()
  const form = useForm<DeviceInput>({
    defaultValues: { name: "", code: "", serial_number: "", description: "" },
  })
  const [error, setError] = useState<unknown>(null)
  useUnsaved(form.formState.isDirty)
  return (
    <EditorSheet
      title="Register device"
      description="Choose its profile and source in Configuration next."
      dirty={form.formState.isDirty}
      busy={form.formState.isSubmitting}
      onClose={onClose}
    >
      <form
        className="flex min-h-0 flex-1 flex-col"
        onSubmit={form.handleSubmit(async (values) => {
          setError(null)
          try {
            const device = await api.createDevice(org, values)
            form.reset(values)
            await cache.invalidateQueries({ queryKey: ["devices", org] })
            onClose()
            setDirty(false)
            navigate(
              devicePath(org, device.uuid) +
                "/configuration" +
                (candidate
                  ? "?candidate=" + encodeURIComponent(candidate)
                  : ""),
            )
          } catch (reason) {
            setError(reason)
          }
        })}
      >
        <div className="flex-1 overflow-auto p-6">
          <FieldGroup>
            <TextField
              label="Device name"
              required
              {...form.register("name")}
              error={fieldError(error, "name")}
            />
            <TextField
              label="Device code"
              required
              {...form.register("code")}
              error={fieldError(error, "code")}
              help="Unique in this organization. Use letters, numbers, dots, dashes, or underscores."
            />
            <TextField
              label="Serial number"
              {...form.register("serial_number")}
            />
            <TextField label="Description" {...form.register("description")} />
            <RequestError error={error} />
          </FieldGroup>
        </div>
        <SaveBar
          dirty={form.formState.isDirty}
          busy={form.formState.isSubmitting}
          onCancel={onClose}
          label="Register device"
        />
      </form>
    </EditorSheet>
  )
}
