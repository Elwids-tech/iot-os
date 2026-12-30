import { useMemo, useState } from "react"
import { Link, useSearchParams } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import { ArrowUpRightIcon } from "lucide-react"
import type { DashboardWidget } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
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
import { SearchableMultiSelect } from "@iot-os/ui/components/searchable-select"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { dashboardPath, MAX_LINKS } from "./model"

/** Names shown in a footer; the others open from a menu. */
const SHOWN = 2

type Named = { uuid: string; name: string }

/** A panel with these links; none is the absent key, as it is saved. */
export function withLinks(widget: DashboardWidget, links: string[]): DashboardWidget {
  const { dashboard_links: _, ...config } = widget.config
  return { ...widget, config: links.length ? { ...config, dashboard_links: links } : config }
}

/** The dashboards panels lead to, by name: only those the person can open, and none that is archived. */
export function useLinkedDashboards(org: string, widgets: DashboardWidget[]) {
  const needed = widgets.some((widget) => widget.config.dashboard_links?.length)
  const dashboards = useQuery({ queryKey: ["dashboards", org], queryFn: () => api.dashboards(org), enabled: needed })
  const names = useMemo(
    () => new Map(dashboards.data?.filter((one) => !one.archived_at).map((one) => [one.uuid, one.name])),
    [dashboards.data],
  )
  return (widget: DashboardWidget): Named[] =>
    (widget.config.dashboard_links ?? []).flatMap((uuid) => (names.has(uuid) ? [{ uuid, name: names.get(uuid)! }] : []))
}

/** The names at the right of a panel's footer, each a link to its dashboard. */
export function DashboardLinks({ org, links }: { org: string; links: Named[] }) {
  // A screen on the wall stays in kiosk from one dashboard to the next.
  const kiosk = useSearchParams()[0].get("kiosk") === "1"
  const to = (one: Named) => dashboardPath(org, one.uuid) + (kiosk ? "?kiosk=1" : "")
  const more = links.slice(SHOWN)
  return (
    <nav aria-label="Linked dashboards" className="flex min-w-0 flex-wrap items-center justify-end gap-x-3 gap-y-0.5">
      {links.slice(0, SHOWN).map((one) => (
        <Link
          key={one.uuid}
          to={to(one)}
          title={`Open ${one.name}`}
          className="inline-flex min-w-0 max-w-48 items-center gap-0.5 rounded-sm font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="truncate">{one.name}</span>
          <ArrowUpRightIcon aria-hidden className="size-3 shrink-0 text-muted-foreground" />
        </Link>
      ))}
      {more.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger className="shrink-0 rounded-sm font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
            {more.length} more
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-64">
            {more.map((one) => (
              <DropdownMenuItem key={one.uuid} asChild>
                <Link to={to(one)}>
                  <span className="truncate">{one.name}</span>
                </Link>
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </nav>
  )
}

/** "RiversidePlant/Line1" also as the words people type: "Riverside Plant Line 1". */
const words = (path: string) => path.replace(/([a-z])([A-Z0-9])/g, "$1 $2").replace(/\//g, " ")

/** Chooses the dashboards a panel leads to, found by their name, folder or place in the hierarchy. */
export function DashboardLinksField({
  org,
  current,
  links,
  onChange,
}: {
  org: string
  /** The dashboard the panel is on, which cannot lead to itself. */
  current: string
  links: string[]
  onChange: (links: string[]) => void
}) {
  const dashboards = useQuery({ queryKey: ["dashboards", org], queryFn: () => api.dashboards(org) })
  // People who may not see the hierarchy find dashboards by name.
  const places = useQuery({ queryKey: ["dashboard-places", org, "all"], queryFn: () => api.allDashboardPlaces(org), retry: false })
  const options = useMemo(
    () =>
      (dashboards.data ?? [])
        .filter((one) => one.uuid !== current && !one.archived_at)
        .map((one) => {
          const on = (places.data ?? []).filter((place) => place.dashboard_uuid === one.uuid)
          return {
            value: one.uuid,
            label: one.name,
            description: on.length ? on.map((place) => place.path).join(", ") : (one.folder ?? undefined),
            keywords: [one.folder ?? "", ...one.tags, ...on.flatMap((place) => [place.name, words(place.path)])].join(" "),
          }
        }),
    [dashboards.data, places.data, current],
  )
  const hidden = dashboards.data ? links.filter((uuid) => !options.some((option) => option.value === uuid)) : []
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <SearchableMultiSelect
        label="Dashboards"
        placeholder="Search by name or place"
        emptyText="No dashboard has this name or place."
        showNames
        values={links.filter((uuid) => !hidden.includes(uuid))}
        maximum={MAX_LINKS - hidden.length}
        options={options}
        disabled={dashboards.isPending}
        help={dashboards.data && !options.length ? "There are no other dashboards yet." : undefined}
        onChange={(chosen) => onChange([...chosen, ...hidden])}
      />
      <RequestError error={dashboards.error} />
      {hidden.length > 0 && (
        <p className="text-meta text-muted-foreground">
          {hidden.length === 1 ? "1 more link leads" : `${hidden.length} more links lead`} to a dashboard you cannot open. It stays.
        </p>
      )}
    </div>
  )
}

/** Links a panel to other dashboards, in the draft of its dashboard. */
export function LinksDialog({
  org,
  dashboard,
  widget,
  onClose,
  onApply,
}: {
  org: string
  dashboard: string
  widget: DashboardWidget
  onClose: () => void
  onApply: (widget: DashboardWidget) => void
}) {
  const before = widget.config.dashboard_links ?? []
  const [links, setLinks] = useState(before)
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6 leading-snug wrap-anywhere">Link dashboards to {widget.title}</DialogTitle>
          <DialogDescription>Their names show at the right of the panel's footer. People see only those they can open.</DialogDescription>
        </DialogHeader>
        <DashboardLinksField org={org} current={dashboard} links={links} onChange={setLinks} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="button" disabled={links.join() === before.join()} onClick={() => onApply(withLinks(widget, links))}>
            Apply to dashboard
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
