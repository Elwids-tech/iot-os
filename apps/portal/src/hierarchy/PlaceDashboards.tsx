import { useMemo, useState, type ReactNode } from "react"
import { Link, useNavigate, useSearchParams } from "react-router-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { Dashboard, Entity, EntityDashboard } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { ViewTabs } from "@iot-os/ui/components/view-tabs"
import { EllipsisIcon, ExternalLinkIcon, LayoutDashboardIcon, LockIcon, PlusIcon, UnplugIcon } from "lucide-react"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { useDashboardCapabilities } from "../dashboards/access"
import { DashboardGrid } from "../dashboards/DashboardGrid"
import { BlankDialog } from "../dashboards/LibraryDialogs"
import { dashboardPath, readView, withCompactLayouts, writeView } from "../dashboards/model"
import { refreshPanels } from "../dashboards/panelData"
import { TimeControls } from "../dashboards/TimeControls"

/** The most dashboards one place shows; the API holds the same limit. */
const LIMIT = 20
/** More dashboards than fit beside each other are chosen from a list. */
const TABS = 4

/** The dashboards of one place, drawn on its page: one at a time, chosen by name. */
export default function PlaceDashboards({ org, entity, canManage }: { org: string; entity: Entity; canManage: boolean }) {
  const navigate = useNavigate()
  const client = useQueryClient()
  const capabilities = useDashboardCapabilities(org)
  const [params, setParams] = useSearchParams()
  const [open, setOpen] = useState<"attach" | "create" | null>(null)
  const query = useQuery({
    queryKey: ["entity", org, entity.uuid, "dashboards"],
    queryFn: () => api.entityDashboards(org, entity.uuid),
  })
  const attached = query.data ?? []
  const shown = attached.find((one) => one.uuid === params.get("dashboard")) ?? attached[0]
  const refresh = () => refreshPlaces(client, org)
  const detach = useMutation({
    mutationFn: (dashboard: EntityDashboard) => api.detachDashboard(org, entity.uuid, dashboard.uuid),
    onSuccess: async (_, dashboard) => {
      await refresh()
      toast.success(`${dashboard.name} is off this page`, {
        action: { label: "Undo", onClick: () => void api.attachDashboards(org, entity.uuid, [dashboard.uuid]).then(refresh) },
      })
    },
    onError: () => toast.error("Could not take it off. Try again."),
  })
  // Each dashboard starts at its own saved time range.
  const choose = (uuid: string) => setParams({ dashboard: uuid }, { replace: true })
  const canAdd = canManage && !entity.archived_at

  return (
    <>
      <RequestError error={query.error} />
      {query.isPending ? (
        <Skeleton className="h-80 w-full" />
      ) : shown ? (
        <Shown
          key={shown.uuid}
          org={org}
          dashboard={shown}
          picker={
            attached.length === 1 ? (
              <h2 className="truncate text-heading">{shown.name}</h2>
            ) : attached.length <= TABS ? (
              <ViewTabs
                label="Dashboard"
                value={shown.uuid}
                options={attached.map((one) => ({ value: one.uuid, label: one.name }))}
                onChange={choose}
              />
            ) : (
              <Select value={shown.uuid} onValueChange={choose}>
                <SelectTrigger aria-label="Dashboard" className="max-w-full min-w-56">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {attached.map((one) => (
                    <SelectItem key={one.uuid} value={one.uuid}>
                      {one.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )
          }
          actions={
            <>
              <Button asChild size="sm" variant="outline">
                <Link to={dashboardPath(org, shown.uuid)}>
                  <ExternalLinkIcon data-icon="inline-start" />
                  Open
                </Link>
              </Button>
              {canAdd && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button size="icon-sm" variant="outline" aria-label="Dashboards on this page">
                      <EllipsisIcon />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onSelect={() => setOpen("attach")}>
                      <LayoutDashboardIcon />
                      Attach dashboards…
                    </DropdownMenuItem>
                    {capabilities.create && (
                      <DropdownMenuItem onSelect={() => setOpen("create")}>
                        <PlusIcon />
                        New dashboard here…
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuItem disabled={detach.isPending} onSelect={() => detach.mutate(shown)}>
                      <UnplugIcon />
                      Take {shown.name} off this page
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </>
          }
        />
      ) : (
        !query.error && (
          <EmptyState
            icon={<LayoutDashboardIcon />}
            title="No dashboards here"
            description={
              canAdd
                ? "Attach dashboards to see them on this page. People still see only those they can open."
                : "Dashboards attached to this place show here."
            }
            action={
              canAdd && (
                <>
                  <Button size="sm" onClick={() => setOpen("attach")}>
                    Attach dashboards
                  </Button>
                  {capabilities.create && (
                    <Button size="sm" variant="outline" onClick={() => setOpen("create")}>
                      New dashboard
                    </Button>
                  )}
                </>
              )
            }
          />
        )
      )}
      {open === "attach" && (
        <AttachDialog
          org={org}
          entity={entity}
          attached={attached}
          onClose={() => setOpen(null)}
          onAttached={async (added) => {
            await refresh()
            if (added[0]) choose(added[0])
          }}
        />
      )}
      {open === "create" && (
        <BlankDialog
          org={org}
          onClose={() => setOpen(null)}
          onCreated={async (dashboard) => {
            await api.attachDashboards(org, entity.uuid, [dashboard.uuid])
            await Promise.all([refresh(), client.invalidateQueries({ queryKey: ["dashboards", org] })])
            navigate(dashboardPath(org, dashboard.uuid), { state: { edit: true } })
          }}
        />
      )}
    </>
  )
}

/** After dashboards join or leave a place: its page, and each dashboard's list of places. */
function refreshPlaces(client: ReturnType<typeof useQueryClient>, org: string) {
  return Promise.all([
    client.invalidateQueries({ queryKey: ["entity", org] }),
    client.invalidateQueries({ queryKey: ["dashboard-places", org] }),
  ])
}

/** One dashboard to read, with its time range; editing it happens on its own page. */
function Shown({
  org,
  dashboard,
  picker,
  actions,
}: {
  org: string
  dashboard: EntityDashboard
  picker: ReactNode
  actions: ReactNode
}) {
  const client = useQueryClient()
  const [params, setParams] = useSearchParams()
  const query = useQuery({
    queryKey: ["dashboard", org, dashboard.uuid],
    queryFn: () => api.dashboard(org, dashboard.uuid),
    select: withCompactLayouts,
  })
  const saved = query.data
  const view = saved && readView(params, saved.defaults)
  return (
    <section aria-label={dashboard.name} className="flex min-w-0 flex-col gap-(--panel-gap)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 max-w-full">{picker}</div>
        <div className="flex flex-wrap items-center gap-2">
          {saved && view && (
            <TimeControls
              compact
              view={view}
              defaults={saved.defaults}
              compare={false}
              onChange={(next) => setParams(writeView(params, next), { replace: true })}
              onRefresh={() => refreshPanels(client, org)}
            />
          )}
          {actions}
        </div>
      </div>
      <RequestError error={query.error} />
      {saved && view ? (
        saved.widgets.length ? (
          <DashboardGrid
            org={org}
            widgets={saved.widgets}
            layouts={saved.layouts}
            view={view}
            moved={saved.moved_devices}
            group={`dashboard:${saved.uuid}`}
            onZoom={(from, to) => setParams(writeView(params, { ...view, range: { mode: "absolute", from, to } }), { replace: true })}
          />
        ) : (
          <EmptyState title="This dashboard has no panels yet" description="Open it to add some." />
        )
      ) : (
        !query.error && <Skeleton className="h-80 w-full" />
      )}
    </section>
  )
}

/** Chooses dashboards for a place out of those the person can open. */
function AttachDialog({
  org,
  entity,
  attached,
  onClose,
  onAttached,
}: {
  org: string
  entity: Entity
  attached: EntityDashboard[]
  onClose: () => void
  onAttached: (added: string[]) => Promise<void>
}) {
  const dashboards = useQuery({ queryKey: ["dashboards", org], queryFn: () => api.dashboards(org) })
  const [search, setSearch] = useState("")
  const [selected, setSelected] = useState<string[]>([])
  const here = useMemo(() => new Set(attached.map((one) => one.uuid)), [attached])
  const attach = useMutation({
    mutationFn: () => api.attachDashboards(org, entity.uuid, selected),
    onSuccess: async () => {
      await onAttached(selected)
      toast.success(`${selected.length === 1 ? "1 dashboard" : `${selected.length} dashboards`} attached to ${entity.name}`)
      onClose()
    },
  })
  const typed = search.trim().toLowerCase()
  const rows = dashboards.data?.filter((one) => !typed || `${one.name} ${one.folder ?? ""} ${one.tags.join(" ")}`.toLowerCase().includes(typed))
  const chosen = dashboards.data?.filter((one) => selected.includes(one.uuid)) ?? []
  const restricted = chosen.filter((one) => one.access === "restricted").length
  const tooMany = attached.length + selected.length > LIMIT
  const columns = useMemo<DataColumn<Dashboard>[]>(
    () => [
      {
        id: "name",
        header: "Dashboard",
        mobile: "title",
        hideable: false,
        className: "max-w-72",
        cell: (one) => (
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="truncate font-medium">{one.name}</span>
            {one.access === "restricted" && <LockIcon aria-label="Shared with some people only" className="size-3.5 shrink-0 text-muted-foreground" />}
          </span>
        ),
      },
      {
        id: "folder",
        header: "Folder",
        className: "max-w-48 truncate",
        cell: (one) => (here.has(one.uuid) ? <span className="text-muted-foreground">Already here</span> : (one.folder ?? <span className="text-muted-foreground">Unfiled</span>)),
      },
      { id: "panels", header: "Panels", align: "end", cell: (one) => one.widgets.length.toLocaleString() },
    ],
    [here],
  )
  return (
    <Dialog open onOpenChange={(next) => !next && !attach.isPending && onClose()}>
      <DialogContent className="flex max-h-[90dvh] flex-col sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="pr-6 leading-snug wrap-anywhere">Attach dashboards to {entity.name}</DialogTitle>
          <DialogDescription>They show on this place's page. One dashboard can be on many places.</DialogDescription>
        </DialogHeader>
        <div className="-mx-1 min-h-0 flex-1 overflow-y-auto px-1 py-1">
          <DataTable
            id="attach-dashboards"
            label="Dashboards to attach"
            noun={["dashboard", "dashboards"]}
            rows={rows}
            rowKey={(one) => one.uuid}
            rowLabel={(one) => one.name}
            columns={columns}
            search={{ label: "Search dashboards", placeholder: "Search name, folder or tag", value: search, onChange: setSearch }}
            filtered={Boolean(typed)}
            onReset={() => setSearch("")}
            error={dashboards.error ? <RequestError error={dashboards.error} /> : undefined}
            selectable
            canSelect={(one) => !here.has(one.uuid)}
            selection={{ value: selected, onChange: setSelected }}
            empty={<EmptyState inset title="No dashboards yet" description="Create one under Dashboards first." />}
          />
        </div>
        {tooMany ? (
          <p role="alert" className="text-body text-destructive">
            A place shows at most {LIMIT} dashboards.
          </p>
        ) : (
          restricted > 0 && (
            <p className="text-body text-muted-foreground">
              {restricted === 1 ? "1 dashboard is" : `${restricted} dashboards are`} shared with some people only. Others will not see{" "}
              {restricted === 1 ? "it" : "them"} here.
            </p>
          )
        )}
        <RequestError error={attach.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose} disabled={attach.isPending}>
            Cancel
          </Button>
          <Button type="button" disabled={!selected.length || tooMany || attach.isPending} onClick={() => attach.mutate()}>
            {attach.isPending ? "Saving…" : selected.length > 1 ? `Attach ${selected.length} dashboards` : "Attach dashboard"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
