import { useMemo, useState, type ReactNode } from "react"
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate } from "react-router-dom"
import { useForm } from "react-hook-form"
import { toast } from "sonner"
import { ApiError, type Device, type DeviceInput } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, type DataGroup } from "@iot-os/ui/components/data-table"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { FieldGroup } from "@iot-os/ui/components/field"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { InboxIcon, PlusIcon } from "lucide-react"
import { api } from "../lib/api"
import { onboardingPath } from "./DeviceOnboarding"
import { useDirtyContext, useUnsaved } from "../lib/unsaved"
import {
  TextField,
  RequestError,
  EditorSheet,
  SaveBar,
  fieldError,
} from "../components/forms"
import { devicePath, discoveryPath, via } from "./shared"
import { deviceHealth } from "./model"
import { deviceColumns, hostedPipe, listFreshness, useDeviceDirectory, useSourcesWaiting } from "./directory"
import { PhoneDevices } from "./PhoneDevices"

/** Sortable columns and the devices API sort each one maps to. */
const sortColumns: Record<string, string> = { device: "name", code: "code", "last-seen": "last_seen" }

/** A gateway's heading says how many of its devices on this page are offline. */
function offlineNote(devices: Device[]) {
  const offline = devices.filter((device) => deviceHealth(device, listFreshness).label === "Offline").length
  return offline ? <span className="text-destructive">{offline.toLocaleString()} offline</span> : null
}

/** The organization's devices: a table, or a list that reads on a phone (spec 056). */
export function DeviceDirectory() {
  return useIsMobile() ? <PhoneDevices /> : <WideDevices />
}

function WideDevices() {
  const list = useDeviceDirectory()
  const { org, capabilities, url, sort, hasSites } = list
  const page = Number(url.get("page") || 1),
    pageSize = Number(url.get("per_page") || 25)
  const [quickEdit, setQuickEdit] = useState<Device>()
  const query = useQuery({
    queryKey: ["devices", org, { ...list.listKey, page, pageSize }],
    queryFn: () => api.devices(org, { ...list.asked, page, per_page: pageSize }),
    placeholderData: keepPreviousData,
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
  list.remember(query.data?.data ?? [])
  // Headers sort on the server once it echoes the applied sort; sorting one page locally would mislead.
  const serverSorts = Boolean(query.data?.meta.sort)
  const sortKey = sort.replace(/^-/, "")
  const sortState = [
    {
      id: Object.keys(sortColumns).find((id) => sortColumns[id] === sortKey) ?? "device",
      desc: sort.startsWith("-"),
    },
  ]
  const columns = useMemo(() => deviceColumns(org, hasSites, serverSorts), [org, hasSites, serverSorts])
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
          value: list.search,
          onChange: (value) => url.set({ search: value }),
        }}
        views={{
          label: "Status",
          value: list.view || "all",
          options: list.views(query.data && !query.isPlaceholderData ? query.data.meta.total : undefined),
          onChange: list.setView,
        }}
        filters={list.filters}
        filtered={list.filtered}
        onReset={list.reset}
        toolbar={capabilities.manage && <DiscoveryWaiting org={org} />}
        note={list.archivedNote}
        pagination={{
          page,
          pageSize,
          total: query.data?.meta.total ?? 0,
          onPageChange: (next) => url.set({ page: next > 1 ? String(next) : null }),
          onPageSizeChange: (next) => url.set({ per_page: next === 25 ? null : String(next) }),
        }}
        selectable
        selection={{ value: list.selected, onChange: list.setSelected }}
        bulkActions={({ ids }) => list.bulkItems(ids)}
        exportName="devices"
        rowActions={(device) => (
          <DeviceActions
            org={org}
            device={device}
            onQuickEdit={capabilities.manage ? () => setQuickEdit(device) : undefined}
            place={list.canPlace && device.lifecycle !== "archived" ? list.placeItems([device]) : undefined}
          />
        )}
        refreshSeconds={5}
        empty={list.empty}
      />
      {list.dialogs}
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

/** A quiet link to Discovery in the toolbar: icon and count, and the tooltip says what waits. */
function DiscoveryWaiting({ org }: { org: string }) {
  const count = useSourcesWaiting(org)
  if (!count) return null
  const label = count === 1 ? "1 source waiting in Discovery" : `${count} sources waiting in Discovery`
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
