import { useQuery } from "@tanstack/react-query"
import type { Dashboard, OrganizationOverview } from "@iot-os/api-client"
import { useDashboardCapabilities } from "../dashboards/access"
import { api } from "../lib/api"

/* What Home shows on every screen: the overview, the dashboards, and what to say about them. */

export function useHome(org: string) {
  const overview = useQuery({ queryKey: ["overview", org], queryFn: () => api.overview(org), refetchInterval: 30000 })
  const { view: canViewDashboards, create: canCreateDashboards } = useDashboardCapabilities(org)
  const dashboards = useQuery({ queryKey: ["dashboards", org], queryFn: () => api.dashboards(org), enabled: canViewDashboards })
  const path = (section: string) => `/organizations/${encodeURIComponent(org)}/${section}`
  return { overview, dashboards, canViewDashboards, canCreateDashboards, path }
}

/** Starred first, then the ones opened last. */
export const dashboardsInOrder = (dashboards: Dashboard[]) =>
  [...dashboards].sort((a, b) => Number(b.starred) - Number(a.starred) || (b.last_viewed_at ?? "").localeCompare(a.last_viewed_at ?? ""))

export const attentionAutomations = (data: OrganizationOverview) => (data.automations.failed ?? 0) + (data.automations.suspended ?? 0)

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`

/** What needs a look though it is no alert, only when there is any, and where to look. */
export function factsOf(data: OrganizationOverview) {
  const { devices, commands, discovery } = data
  const automations = attentionAutomations(data)
  return [
    { key: "offline", count: devices.offline, to: "devices", text: `${plural(devices.offline, "device is", "devices are")} offline` },
    { key: "silent", count: devices.silent, to: "devices", text: `${plural(devices.silent, "active device has", "active devices have")} sent nothing for over a day` },
    { key: "commands", count: commands.uncertain, to: "devices", text: `${plural(commands.uncertain, "command has", "commands have")} an uncertain outcome` },
    { key: "automations", count: automations, to: "automation", text: `${plural(automations, "automation failed or was", "automations failed or were")} suspended` },
    { key: "discovery", count: discovery.pending, to: "discovery", text: `${plural(discovery.pending, "data source is", "data sources are")} waiting to be added as devices` },
    { key: "registered", count: devices.registered, to: "devices", text: `${plural(devices.registered, "device is", "devices are")} registered but not set up` },
  ].filter(({ count }) => count > 0)
}
