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
    case "discovery":
    case "gateways":
    case "telemetry":
    case "members":
      return section;
    default:
      return "getting-started";
  }
}
