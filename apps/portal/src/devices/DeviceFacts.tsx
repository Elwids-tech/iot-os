import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import type { DeviceDetail } from "@iot-os/api-client"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@iot-os/ui/components/sheet"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import { formatDateTime } from "@iot-os/ui/lib/format"
import { api } from "../lib/api"
import { useDashboardCapabilities } from "../dashboards/access"
import { dashboardPath } from "../dashboards/model"
import { hierarchyPath, useHierarchyOrganization } from "../hierarchy/shared"
import { DevicePlaceHistory } from "../hierarchy/History"
import { PlaceDevicesDialog } from "../hierarchy/PlaceDevicesDialog"
import { configurationSummary } from "./model"
import { deviceProfile, devicePath, profilePath, Section, via } from "./shared"

const link = "tap-target text-primary underline-offset-4 hover:underline"

/** Dashboards whose panels read this device, filtered from the dashboards list. */
function useDashboardsOf(org: string, device: DeviceDetail) {
  const canView = useDashboardCapabilities(org).view
  const query = useQuery({
    queryKey: ["dashboards", org],
    queryFn: () => api.dashboards(org),
    enabled: canView,
  })
  const used = (query.data ?? [])
    .map((dashboard) => ({
      dashboard,
      panels: dashboard.widgets.filter(
        (w) =>
          w.config.sources?.some((s) => s.device_uuid === device.uuid) ||
          w.config.devices?.some((d) => d.device_uuid === device.uuid),
      ).length,
    }))
    .filter((item) => item.panels > 0)
  return { canView, query, used }
}

function DashboardList({ org, device }: { org: string; device: DeviceDetail }) {
  const { query, used } = useDashboardsOf(org, device)
  if (query.isPending) return <Skeleton className="h-6 w-full" />
  if (query.error) return <p className="text-sm text-muted-foreground">Dashboards could not be loaded.</p>
  if (!used.length) return <p className="text-sm text-muted-foreground">Not on any dashboard</p>
  return (
    <ul className="flex flex-col gap-2 text-sm">
      {used.map(({ dashboard, panels }) => (
        <li key={dashboard.uuid} className="flex justify-between gap-3">
          <Link className="min-w-0 truncate text-primary underline-offset-4 hover:underline block-link-target" to={dashboardPath(org, dashboard.uuid)}>
            {dashboard.name}
          </Link>
          <span className="shrink-0 text-muted-foreground">{panels === 1 ? "1 panel" : `${panels} panels`}</span>
        </li>
      ))}
    </ul>
  )
}

export function UsedIn({ org, device }: { org: string; device: DeviceDetail }) {
  const { canView, query, used } = useDashboardsOf(org, device)
  if (!canView) return null
  return (
    <Section title="Used in" meta={query.data ? used.length : undefined}>
      <DashboardList org={org} device={device} />
    </Section>
  )
}

/** What brings the device's readings in: its adapter, or the gateway in front of it. */
function pipeOf(org: string, device: DeviceDetail) {
  if (device.pipe?.hosted)
    return { kind: device.pipe.kind === "adapter" ? "Adapter" : "Gateway", name: device.pipe.name, to: undefined }
  if (!device.candidate) return null
  return { ...via(org, device.candidate.gateway), to: device.candidate.gateway ? via(org, device.candidate.gateway).to : undefined }
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 items-baseline gap-1.5">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}

/**
 * The few facts that say which device this is, in a line: where it is, what it is, what
 * brings its readings in and which dashboards show it. The rest is behind All details.
 */
export function DeviceFacts({ org, device }: { org: string; device: DeviceDetail }) {
  const [open, setOpen] = useState(false)
  const profile = deviceProfile(device)
  const pipe = pipeOf(org, device)
  const { canView, query, used } = useDashboardsOf(org, device)
  return (
    <section aria-label="Device facts" className="flex w-full min-w-0 flex-wrap items-baseline gap-x-5 gap-y-1 text-body max-md:flex-col max-md:gap-y-3">
      <dl className="contents">
        <Fact label="Place">
          {device.entity ? (
            <Link className={link} to={hierarchyPath(org, device.entity.uuid)}>
              {device.entity.path.split("/").join(" / ")}
            </Link>
          ) : (
            <span className="inline-flex flex-wrap gap-x-2 text-muted-foreground">
              Not placed <PlaceButton org={org} device={device} />
            </span>
          )}
        </Fact>
        {profile && (
          <Fact label="Profile">
            <Link className={link} to={profilePath(org, profile.uuid)}>
              {profile.name}
            </Link>
          </Fact>
        )}
        {pipe && (
          <Fact label={pipe.kind}>
            {pipe.to ? (
              <Link className={link} to={pipe.to}>
                {pipe.name}
              </Link>
            ) : (
              pipe.name
            )}
          </Fact>
        )}
        {canView && query.data && (
          <Fact label={used.length > 1 ? "Dashboards" : "Dashboard"}>
            {used.length === 1 ? (
              <Link className={link} to={dashboardPath(org, used[0].dashboard.uuid)}>
                {used[0].dashboard.name}
              </Link>
            ) : used.length ? (
              <Button type="button" variant="link" size="sm" className="h-auto p-0 text-body" onClick={() => setOpen(true)}>
                {used.length}
                <span className="sr-only"> dashboards show this device</span>
              </Button>
            ) : (
              <span className="text-muted-foreground">None</span>
            )}
          </Fact>
        )}
      </dl>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetTrigger asChild>
          <Button type="button" variant="link" size="sm" className="h-auto p-0 text-body">
            All details
          </Button>
        </SheetTrigger>
        <SheetContent
          className="overflow-y-auto sm:max-w-md"
          // Focus would land on the first control that is not a link and open its tooltip.
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            ;(event.currentTarget as HTMLElement).focus()
          }}
        >
          <SheetHeader>
            <SheetTitle>{device.name}</SheetTitle>
            <SheetDescription>What is on record about this device.</SheetDescription>
          </SheetHeader>
          <div className="flex flex-col gap-6 px-4 pb-6">
            <DeviceDetails org={org} device={device} />
            {!!device.installations?.length && (
              <section className="flex flex-col gap-2">
                <h3 className="text-heading">Hardware</h3>
                {device.installations.map((installation) => (
                  <div key={installation.uuid} className="flex flex-col gap-0.5 text-sm">
                    <p className="break-words">
                      {installation.manufacturer_serial} · {installation.ended_at ? "Previous installation" : "Current hardware"}
                    </p>
                    <p className="text-muted-foreground">Installed {formatDateTime(installation.started_at)}</p>
                    <code className="text-code break-all text-muted-foreground">{installation.uuid}</code>
                  </div>
                ))}
              </section>
            )}
            {canView && (
              <section className="flex flex-col gap-2">
                <h3 className="text-heading">Dashboards</h3>
                <DashboardList org={org} device={device} />
              </section>
            )}
            <p className="flex flex-wrap gap-x-4 gap-y-3 text-sm">
              <Link className={link} to={`/organizations/${encodeURIComponent(org)}/alerts?device=${encodeURIComponent(device.uuid)}`}>
                All alerts of this device
              </Link>
              <Link className={link} to={devicePath(org, device.uuid) + "/commands"}>
                Command log
              </Link>
            </p>
          </div>
        </SheetContent>
      </Sheet>
    </section>
  )
}

/** Places the device, or moves it, without opening its form. */
function PlaceButton({ org, device }: { org: string; device: DeviceDetail }) {
  const { capabilities } = useHierarchyOrganization()
  const [placing, setPlacing] = useState(false)
  if (!capabilities.manage || device.lifecycle === "archived") return null
  return (
    <>
      <Button variant="link" size="sm" className="h-auto p-0" onClick={() => setPlacing(true)}>
        {device.entity ? "Move…" : "Place…"}
      </Button>
      {placing && <PlaceDevicesDialog org={org} devices={[device]} onClose={() => setPlacing(false)} />}
    </>
  )
}

/** Where the device and its separately placed parameters have been (spec 009 US6). */
function PlaceHistory({ org, device }: { org: string; device: DeviceDetail }) {
  const { capabilities } = useHierarchyOrganization()
  const [open, setOpen] = useState(false)
  if (!capabilities.view) return null
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        <Button type="button" variant="link" size="sm" className="h-auto p-0 text-meta">
          History
        </Button>
      </SheetTrigger>
      <SheetContent className="overflow-y-auto sm:max-w-md">
        <SheetHeader>
          <SheetTitle>Where {device.name} has been</SheetTitle>
          <SheetDescription>Its places and its parameters placed on their own, newest first.</SheetDescription>
        </SheetHeader>
        <div className="px-4 pb-4">{open && <DevicePlaceHistory org={org} device={device} />}</div>
      </SheetContent>
    </Sheet>
  )
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </>
  )
}

/** Everything on record about the device, in the sheet behind All details. */
function DeviceDetails({ org, device }: { org: string; device: DeviceDetail }) {
  const profile = deviceProfile(device)
  const configuration = configurationSummary(device)
  return (
      <dl className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-3 gap-y-2 text-sm">
        <Detail label="Profile">
          {profile ? (
            <>
              <Link
                className="text-primary underline-offset-4 hover:underline"
                to={profilePath(org, profile.uuid)}
              >
                {profile.name}
              </Link>
              <span className="text-muted-foreground"> · rev {profile.revision}</span>
            </>
          ) : (
            <span className="text-muted-foreground">None</span>
          )}
        </Detail>
        {/* A hosted device's pipe belongs to another organization: its name, owner and state only (spec 031). */}
        {device.pipe?.hosted ? (
          <Detail label="Reports through">
            <span>
              {device.pipe.kind === "adapter" ? "Adapter" : "Gateway"} {device.pipe.name}
              <span className="text-muted-foreground"> · {device.pipe.owner_organization_name}</span>
            </span>{" "}
            <Status value={device.pipe.online ? "online" : "unknown"} />
          </Detail>
        ) : (
        /* An adapter-fed device reads through its adapter, never a gateway anyone manages. */
        <Detail label={device.candidate ? via(org, device.candidate.gateway).kind : "Gateway"}>
          {device.candidate?.gateway ? (
            <Link
              className="text-primary underline-offset-4 hover:underline"
              to={via(org, device.candidate.gateway).to}
            >
              {via(org, device.candidate.gateway).name}
            </Link>
          ) : (
            <span className="text-muted-foreground">{device.candidate ? via(org, null).name : "None"}</span>
          )}
        </Detail>
        )}
        <Detail label="Source">
          {device.candidate ? (
            <span className="font-mono">
              {device.candidate.adapter?.serial ||
                device.candidate.source_device_id ||
                "Gateway measurements"}
            </span>
          ) : (
            <span className="text-muted-foreground">Not assigned</span>
          )}
        </Detail>
        <Detail label="Serial number">
          {device.serial_number || <span className="text-muted-foreground">Not set</span>}
        </Detail>
        <Detail label="Place">
          <span className="flex flex-wrap items-baseline gap-x-2">
            {device.entity ? (
              <Link
                className="font-mono text-code break-all text-primary underline-offset-4 hover:underline"
                to={hierarchyPath(org, device.entity.uuid)}
              >
                {device.entity.path.split("/").join(" / ")}
              </Link>
            ) : (
              <span className="text-muted-foreground">Not placed</span>
            )}
            <PlaceButton org={org} device={device} />
            <PlaceHistory org={org} device={device} />
          </span>
        </Detail>
        <Detail label="Site">
          {device.site ? (
            <span title="Daily, monthly and shift totals use this time zone.">
              {device.site.name} · {device.site.timezone.replaceAll("_", " ")}
            </span>
          ) : (
            <span className="text-muted-foreground">None (organization time zone)</span>
          )}
        </Detail>
        {(device.parameter_placements?.length ?? 0) > 0 && (
          <Detail label="Placed elsewhere">
            <ul className="flex flex-col gap-0.5">
              {device.parameter_placements!.map((placement) => (
                <li key={placement.parameter_uuid}>
                  <span className="text-muted-foreground">{placement.key} → </span>
                  <span className="font-mono text-code break-all">{placement.path}</span>
                </li>
              ))}
            </ul>
          </Detail>
        )}
        {(device.tags?.length ?? 0) > 0 && (
          <Detail label="Tags">
            <span className="flex flex-wrap gap-1">
              {device.tags!.map((tag) => (
                <Badge key={tag} variant="outline">{tag}</Badge>
              ))}
            </span>
          </Detail>
        )}
        {Object.entries(device.attributes ?? {}).map(([key, value]) => (
          <Detail key={key} label={key}>
            <span className="font-mono">{value === null ? "—" : String(value)}</span>
          </Detail>
        ))}
        <Detail label="Configuration">
          {configuration.details.length ? (
            <Tooltip>
              <TooltipTrigger asChild>
                <span
                  tabIndex={0}
                  className="cursor-help underline decoration-dotted underline-offset-4"
                >
                  {configuration.label}
                </span>
              </TooltipTrigger>
              <TooltipContent>{configuration.details.join(" · ")}</TooltipContent>
            </Tooltip>
          ) : (
            <span className="text-muted-foreground">{configuration.label}</span>
          )}
        </Detail>
        {device.description && <Detail label="Description">{device.description}</Detail>}
        <Detail label="Device ID">
          <code className="text-code break-all">{device.uuid}</code>
        </Detail>
      </dl>
  )
}
