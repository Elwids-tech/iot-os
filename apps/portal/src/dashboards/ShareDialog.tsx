import type { Dashboard, DashboardAccessLevel } from "@iot-os/api-client"
import { SharingDialog } from "../components/SharingDialog"
import { api } from "../lib/api"

/** Who can open and edit one dashboard. */
export function ShareDialog({
  org,
  dashboard,
  link,
  onClose,
  onSaved,
}: {
  org: string
  dashboard: Dashboard
  link: string
  onClose: () => void
  onSaved: (access: DashboardAccessLevel) => void
}) {
  return (
    <SharingDialog
      noun="dashboard"
      name={dashboard.name}
      description="The owner and people who manage dashboards can always open and edit it."
      everyone={{ title: "Everyone with dashboard access", description: "Anyone in this organization who can open dashboards." }}
      hidden="Others don't see it in the library and can't open its link."
      settingsKey={["dashboard-access", org, dashboard.uuid]}
      targetsKey={["dashboard-share-targets", org]}
      read={() => api.dashboardAccess(org, dashboard.uuid)}
      write={(values) => api.updateDashboardAccess(org, dashboard.uuid, values)}
      find={(search) => api.dashboardShareTargets(org, search)}
      access={dashboard.access ?? "organization"}
      link={link}
      onClose={onClose}
      onSaved={(settings) => onSaved(settings.access)}
    />
  )
}
