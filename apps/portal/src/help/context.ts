/** What a page about one item is about, for "Open the … you mean". */
const items = {
  devices: "device",
  "device-profiles": "device profile",
  automation: "automation",
  geofences: "geofence",
  hierarchy: "place",
  integrations: "application",
  alerts: "alert",
  dashboards: "dashboard",
  roles: "role",
}

/**
 * Where a page of the guides is: its address and, when it is about one item and none is
 * known, its list with the word for what to choose there. Null for a page a tour cannot
 * open, such as a step of an editor.
 */
export function pageAddress(org: string, page: string, item?: string): { path: string; choose?: string } | null {
  const base = `/organizations/${encodeURIComponent(org)}`
  const [section, tab] = page.split(".") as [string, string | undefined]
  const known = items[section as keyof typeof items]
  const about = (rest = "") =>
    item ? { path: `${base}/${section}/${encodeURIComponent(item)}${rest}` } : { path: `${base}/${section}`, choose: known }
  const plain: Record<string, string> = {
    "getting-started": "/home", assistant: "/assistant", devices: "/devices", "device-profiles": "/device-profiles", automation: "/automation",
    geofences: "/geofences", hierarchy: "/hierarchy", "hierarchy.types": "/hierarchy/types", integrations: "/integrations", alerts: "/alerts",
    "alerts.events": "/alerts/events", "alerts.preferences": "/alerts/preferences", "alerts.notifications": "/settings/notifications",
    "devices.onboarding": "/devices/onboard", dashboards: "/dashboards", "dashboards.library": "/dashboards", reports: "/reports", discovery: "/discovery", gateways: "/gateways", telemetry: "/telemetry",
    members: "/settings/members", roles: "/settings/roles", "settings.my-notifications": "/settings/my-notifications", "billing.usage": "/settings/usage", "settings.sign-in-apps": "/settings/sign-in-apps",
  }
  if (page in plain) return { path: base + plain[page] }
  if (page.split(".").length > 2) return null
  switch (page) {
    case "dashboards.workspace":
    case "geofences.editor":
    case "hierarchy.entity":
    case "integrations.application":
    case "alerts.detail":
      return about()
    case "automation.editor":
      return item ? about() : { path: `${base}/automation/new` }
    case "devices.measurements":
      return about("/data")
    case "devices.controls":
      return about("/control")
  }
  if (section === "devices" || section === "device-profiles") return about(tab === "overview" ? "" : `/${tab}`)
  return null
}

/** Resolve only UI page identifiers; resource IDs and form contents never enter Help context. */
export function helpContextForPath(pathname: string): string {
  const [, root, , section, resource, tab] = pathname.split("/");
  if (pathname.startsWith("/account/security")) return "account.security";
  if (root === "billing") return "billing.branding";
  if (root !== "organizations") return "getting-started";
  switch (section) {
    case "assistant":
      return "assistant";
    case "devices":
      if (resource === "onboard") return "devices.onboarding"
      return resource
        ? `devices.${({ data: "measurements", control: "controls" } as Record<string, string>)[tab] ?? (["overview", "measurements", "history", "configuration", "controls", "commands"].includes(tab) ? tab : "overview")}`
        : "devices";
    case "device-profiles":
      return resource
        ? `device-profiles.${["overview", "parameters", "calculations", "alarms", "review", "firmware"].includes(tab) ? tab : "overview"}`
        : "device-profiles";
    case "automation":
      return resource ? "automation.editor" : "automation";
    case "geofences":
      return resource ? "geofences.editor" : "geofences";
    case "hierarchy":
      return resource === "types" ? "hierarchy.types" : resource ? "hierarchy.entity" : "hierarchy";
    case "integrations":
      return resource ? "integrations.application" : "integrations";
    case "alerts":
      return resource === "notifications"
        ? tab
          ? "alerts.notifications.workflow"
          : "alerts.notifications"
        : resource === "events" || resource === "preferences"
          ? `alerts.${resource}`
          : resource
            ? "alerts.detail"
            : "alerts";
    case "settings":
      return resource === "members"
        ? "members"
        : resource === "roles"
          ? tab
            ? "roles.editor"
            : "roles"
          : resource === "notifications"
            ? tab
              ? "alerts.notifications.workflow"
              : "alerts.notifications"
            : resource === "my-notifications" || resource === "email"
              ? "settings.my-notifications"
              : resource === "sign-in-apps"
                ? "settings.sign-in-apps"
              : resource === "usage"
                ? "billing.usage"
                : resource === "security"
                  ? "account.security"
                  : "getting-started";
    case "connections":
      return "gateways";
    case "dashboards":
      return resource ? "dashboards.workspace" : "dashboards";
    case "roles":
      return resource ? "roles.editor" : "roles";
    case "reports":
    case "discovery":
    case "gateways":
    case "telemetry":
    case "members":
      return section;
    default:
      return "getting-started";
  }
}
