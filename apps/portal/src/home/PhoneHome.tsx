import { useEffect, useRef, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import type { Alert, Dashboard, OrganizationOverview } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { Panel } from "@iot-os/ui/components/panel"
import { PhoneList, type PhoneRow } from "@iot-os/ui/components/phone-list"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status, StatusMark } from "@iot-os/ui/components/status-mark"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { formatAge } from "@iot-os/ui/lib/format"
import { CpuIcon, ScanSearchIcon, SparklesIcon, StarIcon } from "lucide-react"
import { alertPhoneRow, alertWhere, severityOf } from "../alerts/AlertRow"
import { useAlertBell } from "../alerts/bell/AlertBellProvider"
import { alertTitle, mayAcknowledge, offlineText, type AlertRow } from "../alerts/model"
import { useAlertReadings, useRowAcknowledge } from "../alerts/phone"
import { clock, plural } from "../alerts/shared"
import { GlanceSkeleton, TriggerGlance } from "../alerts/Trigger"
import { useAvailability } from "../assistant/availability"
import { useAssistant } from "../assistant/session"
import { LoadError } from "../components/forms"
import { useRuntimeStatus } from "../components/RuntimeStatus"
import { useDeviceOrganization } from "../devices/shared"
import { api } from "../lib/api"
import { attentionAutomations, dashboardsInOrder, factsOf, useHome } from "./data"

/** What waits for this person, the most severe first and then the newest (FR-008). */
const waitingForMe = new URLSearchParams({ for: "me", condition: "active", acknowledged: "0", sort: "-severity" })
const SHOWN = 5

const words = ["No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"]
const needsYou = (count: number) => `${words[count] ?? count.toLocaleString()} ${count === 1 ? "thing needs" : "things need"} you`

/**
 * Home at phone width (spec 056, US2): what needs this person, the first of it in full with
 * **Acknowledge** and **Ask why**, then everything Home has on a computer.
 */
export function PhoneHome({ organizationName }: { organizationName: string }) {
  const { org, capabilities } = useDeviceOrganization()
  const { overview, dashboards, canViewDashboards, canCreateDashboards, path } = useHome(org)
  const paused = useRuntimeStatus()?.automations === "paused"
  const me = useAlertBell()?.userId
  const now = useNow()
  const alerts = useQuery({
    queryKey: ["alerts", org, "home"],
    queryFn: () => api.alerts(org, `${waitingForMe}&per_page=${SHOWN}`),
    enabled: capabilities.view,
    // As often as the number on the Alerts tab, so the two agree.
    refetchInterval: 15_000,
  })
  const rows = (alerts.data?.data ?? []).map((alert): AlertRow => ({ key: alert.uuid, alert, source: null }))
  const [first, ...others] = rows
  const readings = useAlertReadings(org, others)
  const { busy, problems, acknowledge } = useRowAcknowledge(org, waitingForMe)

  // The button that had the focus goes with its alert: the headline says what is left.
  const headline = useRef<HTMLHeadingElement>(null)
  const [left, setLeft] = useState(false)
  const done = async (row: AlertRow) => setLeft(await acknowledge(row))
  const shown = rows.map((row) => row.key).join()
  useEffect(() => {
    if (!left || (document.activeElement && document.activeElement !== document.body)) return
    headline.current?.focus({ preventScroll: true })
    setLeft(false)
  }, [left, shown])

  const data = overview.data
  const mine = alerts.data?.meta.total
  // Devices offline and new data sources stand in the strip already.
  const facts = (data ? factsOf(data) : [])
    .filter(({ key }) => key !== "offline" && key !== "discovery")
    .map(({ to, text }): LinkRow => ({ to: path(to), title: text, lead: <StatusMark tone="warning" /> }))
  const bare = data && !data.devices.active && !data.devices.registered && !data.alerts.active
  const title = mine
    ? needsYou(mine)
    : // Nobody knows while the alerts cannot be read, and the error says so.
      alerts.error || (capabilities.view && mine === undefined) || !data
      ? null
      : bare
        ? `Welcome to ${organizationName}`
        : data.alerts.active
          ? capabilities.view && "Nothing waits for you"
          : facts.length || data.devices.offline
            ? "No active alerts"
            : "All quiet"
  const loading = overview.isPending || (capabilities.view && alerts.isPending)
  return (
    <>
      <PageHeader title="Home" meta={`What needs attention in ${organizationName}`} />
      <div className="flex min-w-0 flex-col gap-3 p-4 pt-1">
        {title ? (
          <div>
            <h2 ref={headline} tabIndex={-1} className="text-2xl font-semibold tracking-tight break-words outline-none">{title}</h2>
            {data && <p className="text-body text-muted-foreground">{bare ? "Nothing is connected yet." : online(data)}</p>}
          </div>
        ) : (
          loading && <Skeleton className="h-12 w-3/5" />
        )}

        <LoadError error={alerts.error} what="your alerts" onRetry={() => alerts.refetch()} busy={alerts.isFetching} />
        {first ? (
          <FirstAlert
            key={first.key}
            org={org}
            alert={first.alert}
            me={me}
            now={now}
            may={mayAcknowledge(first.alert, capabilities)}
            busy={busy.includes(first.key)}
            problem={problems[first.key]}
            onAcknowledge={() => void done(first)}
          />
        ) : (
          capabilities.view && alerts.isPending && <Skeleton className="h-72 w-full" />
        )}
        {others.length > 0 && (
          <PhoneList
            label="Also waiting for you"
            noun={["alert", "alerts"]}
            sections={[{ id: "others", rows: others }]}
            rowKey={(row) => row.key}
            rowHref={(row) => path(`alerts/${row.key}`)}
            row={(row) =>
              alertPhoneRow(row, {
                readings,
                now,
                me,
                may: mayAcknowledge(row.alert, capabilities),
                busy: busy.includes(row.key),
                problem: problems[row.key],
                onAcknowledge: () => void done(row),
              })
            }
          />
        )}
        {capabilities.view && (Boolean(mine) || Boolean(data?.alerts.active)) && (
          <Links
            label="All alerts"
            rows={[
              {
                to: path(mine ? "alerts" : "alerts?condition=active"),
                title: mine ? "All alerts" : `${plural(data!.alerts.active, "active alert")} in the organization`,
                lead: mine ? undefined : <StatusMark tone="warning" />,
                lines: [
                  [
                    mine && mine > rows.length && `${(mine - rows.length).toLocaleString()} more for you`,
                    mine && data && `${data.alerts.active.toLocaleString()} active in the organization`,
                    !mine && `${data!.alerts.active_unacknowledged.toLocaleString()} not acknowledged`,
                  ]
                    .filter(Boolean)
                    .join(" · "),
                ],
              },
            ]}
          />
        )}

        {bare && (capabilities.manage || data.discovery.pending > 0) && (
          <Links
            label="Get started"
            rows={[
              ...(capabilities.manage
                ? [{ to: path("devices/onboard"), title: "Add a device", lead: <CpuIcon aria-hidden="true" className="size-4 text-muted-foreground" />, lines: ["Its readings show here soon after"] }]
                : []),
              ...(data.discovery.pending
                ? [{ to: path("discovery"), title: `${plural(data.discovery.pending, "data source is", "data sources are")} waiting`, lead: <ScanSearchIcon aria-hidden="true" className="size-4 text-muted-foreground" />, lines: ["Sending data, but not added as devices yet"] }]
                : []),
            ]}
          />
        )}
        {facts.length > 0 && <Links label="Also worth a look" rows={facts} />}

        {canViewDashboards && !(bare && dashboards.data?.length === 0) && (
          <Section title="Dashboards" end={Boolean(dashboards.data?.length) && <Link to={path("dashboards")} className="link-target text-body text-primary">All<span className="sr-only"> dashboards</span></Link>}>
            {dashboards.data ? (
              dashboards.data.length ? (
                // One to a row when large text leaves no room for two.
                <ul className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,8.5rem),1fr))] gap-2">
                  {dashboardsInOrder(dashboards.data).slice(0, 4).map((dashboard) => (
                    <li key={dashboard.uuid}>
                      <Tile to={path(`dashboards/${dashboard.uuid}`)} dashboard={dashboard} now={now} />
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-body text-muted-foreground">
                  No dashboards yet.
                  {canCreateDashboards && <> <Link className="link-target text-primary underline underline-offset-4" to={path("dashboards")}>Create one</Link> to watch devices together.</>}
                </p>
              )
            ) : dashboards.error ? (
              <LoadError error={dashboards.error} what="dashboards" onRetry={() => dashboards.refetch()} busy={dashboards.isFetching} />
            ) : (
              <Skeleton className="h-16" />
            )}
          </Section>
        )}

        <Section title="Running">
          <LoadError error={overview.error} what="the organization's figures" onRetry={() => overview.refetch()} busy={overview.isFetching} />
          {data ? <Running data={data} paused={paused} path={path} /> : overview.isPending && <Skeleton className="h-24" />}
        </Section>

        {data && data.commands.recent.length > 0 && (
          <Section title="Recent commands">
            <Panel>
              <ul aria-label="Recent commands" className="divide-y">
                {data.commands.recent.map((command) => (
                  <li key={command.uuid} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 px-3.5 py-2.5">
                    <span className="min-w-0 break-words">{command.device_name ?? "Removed device"}</span>
                    <span className="flex flex-wrap items-center gap-x-3 text-body text-muted-foreground">
                      <Status value={command.status} />
                      <RelativeTime at={command.created_at} never={null} />
                    </span>
                  </li>
                ))}
              </ul>
            </Panel>
          </Section>
        )}
      </div>
    </>
  )
}

/** The alert that needs this person most: what it watches, or what happened in words (FR-010). */
function FirstAlert({
  org,
  alert,
  me,
  now,
  may,
  busy,
  problem,
  onAcknowledge,
}: {
  org: string
  alert: Alert
  me?: number
  now: number
  may: boolean
  busy: boolean
  problem?: string
  onAcknowledge: () => void
}) {
  const assistant = useAssistant()
  const asks = useAvailability(org).data?.enabled
  // Only one alert on its own says what raised it.
  const detail = useQuery({
    queryKey: ["alert", org, alert.uuid],
    queryFn: () => api.alert(org, alert.uuid),
    enabled: alert.kind === "workflow",
    staleTime: 60_000,
  })
  const trigger = detail.data?.kind === "workflow" ? detail.data.trigger : undefined
  const name = alertTitle(alert)
  const severity = severityOf(alert)
  const title = (
    <h3 className="text-title">
      {/* Over the whole card but its buttons. */}
      <Link to={`/organizations/${encodeURIComponent(org)}/alerts/${alert.uuid}`} className="line-clamp-3 break-words outline-none after:absolute after:inset-0 after:rounded-panel focus-visible:after:ring-2 focus-visible:after:ring-ring">
        {name}
      </Link>
    </h3>
  )
  return (
    <Panel role="article" aria-label={name} className="relative">
      <div className="flex min-w-0 flex-col gap-1.5 px-3.5 pt-3">
        <p className="flex flex-wrap items-center gap-x-2 text-body">
          <StatusMark tone={severity.tone}>{severity.label}</StatusMark>
          <span className="text-muted-foreground tabular-nums">{alertWhere(alert, now, me)}</span>
        </p>
        {alert.kind !== "workflow" ? (
          <>
            {title}
            <p>{offlineText(alert, clock)}</p>
          </>
        ) : detail.isPending ? (
          <>
            {title}
            <GlanceSkeleton />
          </>
        ) : detail.isError ? (
          <>
            {title}
            <p className="text-body text-muted-foreground">What raised it could not be loaded.</p>
          </>
        ) : (
          <TriggerGlance org={org} alert={{ ...alert, trigger }} title={title} tone={severity.tone === "critical" ? "text-destructive" : severity.tone === "warning" ? "text-warning" : ""} />
        )}
        {problem && <p role="alert" className="text-body text-destructive">{problem}</p>}
      </div>
      {(may || asks) ? (
        // Above the link that fills the card.
        <div className="relative z-10 flex flex-wrap gap-2 p-3.5">
          {may && (
            <Button className="grow-[2]" aria-disabled={busy} onClick={() => !busy && onAcknowledge()}>
              {busy ? "Acknowledging…" : "Acknowledge"}
            </Button>
          )}
          {asks && (
            <Button
              variant="outline"
              className="grow"
              // Written, not sent: an answer costs money (FR-022).
              onClick={() => assistant.start({ text: `Why was @${name} raised, and what should I check first?`, things: [{ kind: "alert", uuid: alert.uuid, name }] })}
            >
              <SparklesIcon data-icon="inline-start" />
              Ask why
            </Button>
          )}
        </div>
      ) : (
        <div className="pb-3.5" />
      )}
    </Panel>
  )
}

type LinkRow = { to: string; title: string; lead?: ReactNode; lines?: ReactNode[] }
/** Rows that lead somewhere, in the look of a phone's lists. */
function Links({ label, rows }: { label: string; rows: LinkRow[] }) {
  return (
    <PhoneList
      label={label}
      noun={["link", "links"]}
      sections={[{ id: "links", rows }]}
      rowKey={(row) => row.to + row.title}
      rowHref={(row) => row.to}
      row={({ title, lead, lines = [] }): PhoneRow => ({ title, lead, lines: lines.map((line, index) => <span key={index} className="text-muted-foreground">{line}</span>), leads: true })}
    />
  )
}

function online({ devices }: OrganizationOverview) {
  if (!devices.active) return "No device is active yet."
  if (devices.online === devices.active) return devices.active === 1 ? "The one device is online." : `All ${devices.active.toLocaleString()} devices are online.`
  return `${devices.online.toLocaleString()} of ${plural(devices.active, "device")} ${devices.online === 1 ? "is" : "are"} online.`
}

function Section({ title, end, children }: { title: string; end?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2 pt-2">
      <div className="flex flex-wrap items-center justify-between gap-x-3">
        <h2 className="text-heading">{title}</h2>
        {end}
      </div>
      {children}
    </section>
  )
}

function Tile({ to, dashboard, now }: { to: string; dashboard: Dashboard; now: number }) {
  return (
    <Link to={to} className="flex h-full min-h-11 min-w-0 flex-col rounded-panel bg-card px-3 py-2.5 shadow-panel outline-none focus-visible:ring-2 focus-visible:ring-ring">
      <span className="line-clamp-2 font-medium break-words">{dashboard.name}</span>
      <span className="flex items-center gap-1.5 text-body text-muted-foreground">
        {dashboard.starred ? <><StarIcon aria-hidden="true" className="size-3.5 fill-current text-warning" />Starred</> : dashboard.last_viewed_at ? `Opened ${formatAge(dashboard.last_viewed_at, now)} ago` : "Not opened yet"}
      </span>
    </Link>
  )
}

/** Devices, automations and new data sources as one strip; its parts take a line each when large text needs it. */
function Running({ data, paused, path }: { data: OrganizationOverview; paused: boolean; path: (section: string) => string }) {
  const { devices, automations, discovery } = data
  const attention = attentionAutomations(data)
  const list = (...parts: (string | false)[]) => parts.filter(Boolean).join(", ")
  const parts = [
    {
      to: "devices",
      name: "Devices",
      value: devices.active,
      note: list(devices.offline > 0 && `${devices.offline.toLocaleString()} offline`, devices.unknown > 0 && `${devices.unknown.toLocaleString()} unknown`) || (devices.active ? "All online" : "None yet"),
    },
    {
      to: "automation",
      name: "Automations",
      value: automations.applied ?? 0,
      note: list(paused && "Paused", attention > 0 && `${attention.toLocaleString()} ${attention === 1 ? "needs" : "need"} a look`, Boolean(automations.inactive) && `${automations.inactive!.toLocaleString()} off`) || (automations.applied ? "All running" : "None yet"),
    },
    { to: "discovery", name: "New sources", value: discovery.pending, note: discovery.pending ? "Not added yet" : "None waiting" },
  ]
  return (
    <Panel className="flex-row flex-wrap gap-px bg-border">
      {parts.map(({ to, name, value, note }) => (
        <Link key={to} to={path(to)} className="flex min-w-0 grow basis-22 flex-col bg-card px-3 py-2.5 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset">
          <span className="text-body text-muted-foreground">{name}</span>
          <span className="text-title tabular-nums">{value.toLocaleString()}</span>
          <span className="text-meta text-muted-foreground">{note}</span>
        </Link>
      ))}
    </Panel>
  )
}
