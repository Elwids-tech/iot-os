import type { Organization } from "@iot-os/api-client"
import {
  ActivityIcon,
  BellIcon,
  BlocksIcon,
  BoxesIcon,
  CableIcon,
  CpuIcon,
  FileChartColumnIcon,
  HandIcon,
  HouseIcon,
  LayoutGridIcon,
  LifeBuoyIcon,
  NetworkIcon,
  PlugIcon,
  RouterIcon,
  ScanSearchIcon,
  SettingsIcon,
  SparklesIcon,
  WorkflowIcon,
  type LucideIcon,
} from "lucide-react"

/*
 * Where the portal goes, once: the side menu, the phone's tab bar and menu, and the search
 * all read this list (spec 056, R1).
 */

export type NavigationItem = {
  path: string
  label: string
  icon: LucideIcon
  /** Other sections that light this item, e.g. Geofences under Hierarchy. */
  also?: string[]
  /** Older payloads without capabilities keep the link; the API still authorizes every request. */
  visible?: (organization: Organization) => boolean
  /** Its place in the phone's tab bar. */
  tab?: number
  /** Its place among the first destinations of the phone's menu, which has those without a tab. */
  menu?: number
  /** Laid out for a computer: in a group of its own in the phone's menu. */
  computer?: true
}

export const sectionPath = (uuid: string, section = "home") => `/organizations/${encodeURIComponent(uuid)}/${section}`

export const devicesCan = (permission: "view" | "manage") => (organization: Organization) =>
  organization.capabilities?.devices?.[permission] !== false
const profilesEditable = (organization: Organization) => {
  const profiles = organization.capabilities?.device_profiles
  return !profiles || profiles.create || profiles.update
}
// Integrations and the telemetry viewer need device view and manage (I5).
const devicesAdministered = (organization: Organization) => devicesCan("view")(organization) && devicesCan("manage")(organization)

/**
 * Grouped by job. Monitor: what's happening. Fleet: what you have. Build:
 * anything with a draft and a publish. Connect: data in and out. Tools and
 * Settings sit at the foot of the sidebar.
 */
export const navigationGroups: { label?: string; items: NavigationItem[] }[] = [
  { items: [{ path: "assistant", label: "Assistant", icon: SparklesIcon, tab: 5 }] },
  {
    label: "Monitor",
    items: [
      { path: "home", label: "Home", icon: HouseIcon, visible: devicesCan("view"), tab: 1 },
      { path: "dashboards", label: "Dashboards", icon: LayoutGridIcon, visible: (organization) => organization.capabilities?.dashboards?.view !== false, tab: 4 },
      { path: "reports", label: "Reports", icon: FileChartColumnIcon, visible: (organization) => Object.values(organization.capabilities?.reports ?? {}).some(Boolean), menu: 1 },
      { path: "alerts", label: "Alerts", icon: BellIcon, visible: devicesCan("view"), tab: 2 },
    ],
  },
  {
    label: "Fleet",
    items: [
      { path: "devices", label: "Devices", icon: CpuIcon, visible: devicesCan("view"), tab: 3 },
      { path: "gateways", label: "Gateways", icon: RouterIcon, visible: devicesCan("view"), menu: 4 },
      // Equipment out of automatic (spec 040): only where devices are collected from a building's server.
      { path: "overrides", label: "Overrides", icon: HandIcon, visible: (organization) => organization.capabilities?.features?.device_adapters === true && devicesCan("view")(organization), menu: 5 },
      { path: "hierarchy", label: "Hierarchy", icon: NetworkIcon, also: ["geofences", "sites"], visible: (organization) => organization.capabilities?.entities?.view ?? devicesCan("view")(organization), menu: 3 },
    ],
  },
  {
    label: "Build",
    items: [
      { path: "automation", label: "Automations", icon: WorkflowIcon, menu: 2 },
      { path: "device-profiles", label: "Device profiles", icon: BoxesIcon, visible: profilesEditable, computer: true },
      { path: "device-adapters", label: "Device adapters", icon: CableIcon, visible: (organization) => organization.capabilities?.features?.device_adapters === true && devicesCan("manage")(organization), computer: true },
    ],
  },
  {
    label: "Connect",
    items: [
      { path: "discovery", label: "Discovery", icon: ScanSearchIcon, visible: devicesCan("manage"), menu: 6 },
      { path: "integrations", label: "Integrations", icon: BlocksIcon, visible: devicesAdministered, computer: true },
      { path: "connections", label: "Connections", icon: PlugIcon, visible: devicesCan("view"), computer: true },
    ],
  },
]

/** Tools and Settings sit at the foot of the sidebar, above help and the account menu. */
export const footerItems: NavigationItem[] = [
  { path: "telemetry", label: "Telemetry viewer", icon: ActivityIcon, visible: devicesAdministered, computer: true },
  { path: "support", label: "Support", icon: LifeBuoyIcon },
  { path: "settings", label: "Settings", icon: SettingsIcon, also: ["members", "roles"], computer: true },
]

const everyItem = [...navigationGroups.flatMap((group) => group.items), ...footerItems]

/** Everywhere this person may go in the organization, in the side menu's order. */
export const destinations = (organization: Organization) => everyItem.filter((item) => item.visible?.(organization) ?? true)

export const activeFor = (item: NavigationItem, organization: string, pathname: string) =>
  [item.path, ...(item.also ?? [])].some((path) => {
    const to = sectionPath(organization, path)
    return pathname === to || pathname.startsWith(`${to}/`)
  })

/**
 * A phone's tabs and what is left for its menu. Fewer than two tabs are none: a bar with
 * one place to go is in the way, so the menu has it (FR-002). So has it the assistant while
 * it is switched off: earlier conversations can still be read.
 */
export function phoneNavigation(organization: Organization, { assistant = true }: { assistant?: boolean } = {}) {
  const all = destinations(organization)
  const able = all.filter((item) => item.tab && (assistant || item.path !== "assistant")).sort((a, b) => a.tab! - b.tab!)
  const tabs = able.length > 1 ? able : []
  const rest = all.filter((item) => !tabs.includes(item))
  return {
    tabs,
    /** The menu's first group. */
    pages: rest.filter((item) => !item.computer && item.path !== "support").sort((a, b) => (a.menu ?? 0) - (b.menu ?? 0)),
    computer: rest.filter((item) => item.computer),
    support: rest.filter((item) => item.path === "support"),
  }
}
