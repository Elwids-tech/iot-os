import type { ReactNode } from "react"
import { useQueries, useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import { configurationProfile, type DeviceDetail } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Status, StatusMark } from "@iot-os/ui/components/status-mark"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { api } from "../lib/api"
import { groupAlerts } from "./model"
import { devicePath, formatValue, Section } from "./shared"

const RECENT_MS = 7 * 86_400_000

type Entry = { key: string; active: boolean; at: number; name: ReactNode; about: ReactNode; mark: ReactNode }

/**
 * What happened to the device lately: its alerts and the commands sent to it, active
 * alerts first. Alerts are grouped by workflow or offline kind, so a repeating one reads
 * as one line with its count. Nothing is drawn when nothing is active and nothing happened
 * in the last seven days; the device's details link the whole lists.
 */
export function DeviceActivity({ org, device }: { org: string; device: DeviceDetail }) {
  const filter = `device=${encodeURIComponent(device.uuid)}`
  const alerts = useQuery({
    queryKey: ["alerts", org, filter + "&per_page=50"],
    queryFn: () => api.alerts(org, filter + "&per_page=50"),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
  const commands = useQuery({
    queryKey: ["device-commands", org, device.uuid],
    queryFn: () => api.deviceCommands(org, device.uuid),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
  const groups = groupAlerts(alerts.data?.data ?? []).slice(0, 5)
  // Exact per-group counts only when the device has more episodes than one page.
  const truncated = (alerts.data?.meta.total ?? 0) > (alerts.data?.data.length ?? 0)
  const totals = useQueries({
    queries: groups.map((group) => {
      const query = `${filter}&${group.apiFilter}&per_page=1`
      return {
        queryKey: ["alerts", org, query],
        queryFn: () => api.alerts(org, query),
        enabled: truncated,
        staleTime: 30_000,
      }
    }),
  })
  const now = useNow()
  const base = `/organizations/${encodeURIComponent(org)}/alerts`
  const label = (configurationUuid: string, parameterUuid: string) => {
    const configuration = device.configurations.find((c) => c.uuid === configurationUuid)
    return configuration && configurationProfile(configuration).parameters.find((p) => p.uuid === parameterUuid)?.label
  }

  const entries: Entry[] = [
    ...groups.map((group, index) => {
      const count = totals[index]?.data?.meta.total ?? group.count
      const { latest } = group
      const active = group.active > 0
      return {
        key: group.key,
        active,
        at: Date.parse(latest.cleared_at ?? latest.activated_at ?? "") || 0,
        name: (
          <Link
            className="tap-target text-primary underline-offset-4 hover:underline"
            to={count === 1 ? `${base}/${encodeURIComponent(latest.uuid)}` : `${base}?${filter}&${group.filter}`}
          >
            {group.name}
          </Link>
        ),
        about: (
          <>
            {count === 1 ? "1 occurrence" : `${count.toLocaleString()} occurrences`}
            {latest.condition === "active" && latest.activated_at ? (
              <>
                {" "}· active since <RelativeTime at={latest.activated_at} />
              </>
            ) : latest.cleared_at ? (
              <>
                {" "}· last cleared <RelativeTime at={latest.cleared_at} />
              </>
            ) : null}
          </>
        ),
        mark: <StatusMark tone={active ? "critical" : "muted"}>{active ? "Active" : "Cleared"}</StatusMark>,
      }
    }),
    ...(commands.data ?? []).slice(0, 3).map((command) => ({
      key: command.uuid,
      active: false,
      at: Date.parse(command.created_at) || 0,
      name: (
        <>
          {label(command.configuration_uuid, command.parameter_uuid) ?? "Parameter"}{" "}
          <span className="font-mono">{formatValue(command.value)}</span>
        </>
      ),
      about: (
        <>
          Sent by {command.actor_name} <RelativeTime at={command.created_at} />
        </>
      ),
      mark: <Status value={command.status} />,
    })),
  ]
    .filter((entry) => entry.active || entry.at >= now - RECENT_MS)
    .sort((a, b) => Number(b.active) - Number(a.active) || b.at - a.at)
  const unread = [alerts.error && "Alerts", commands.error && "Commands"].filter(Boolean)
  if (!entries.length && !unread.length) return null

  const active = groups.filter((group) => group.active).length
  return (
    <Section
      title="Activity"
      meta={active ? `${active} active · last 7 days` : "Last 7 days"}
      actions={
        <>
          <Button asChild variant="link" size="sm" className="h-auto p-0">
            <Link to={`${base}?${filter}`}>All alerts</Link>
          </Button>
          <Button asChild variant="link" size="sm" className="h-auto p-0">
            <Link to={devicePath(org, device.uuid) + "/commands"}>Command log</Link>
          </Button>
        </>
      }
    >
      {unread.length > 0 && <p className="text-sm text-muted-foreground">{unread.join(" and ")} could not be loaded.</p>}
      {entries.length > 0 && (
        <ul className="flex flex-col divide-y text-sm">
          {entries.map((entry) => (
            <li key={entry.key} className="flex items-baseline gap-3 py-2 first:pt-0 last:pb-0 max-md:flex-wrap max-md:gap-y-1 max-md:py-3">
              <div className="flex min-w-0 flex-1 flex-wrap gap-x-3 max-md:basis-40">
                <span className="min-w-0 break-words">{entry.name}</span>
                <span className="text-muted-foreground">{entry.about}</span>
              </div>
              <span className="shrink-0 text-muted-foreground">{entry.mark}</span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  )
}
