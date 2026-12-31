import { Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  Panel,
  PanelContent,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@iot-os/ui/components/panel"
import { AppearanceSettings } from "@iot-os/ui/components/theme-picker"
import { SettingsPage } from "@iot-os/ui/templates/settings-page"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { useDeviceOrganization } from "../devices/shared"
import { TimezoneField } from "../devices/TimezoneField"
import { MyNotifications } from "../alerts/MyNotifications"
import { NotificationsList, WorkflowNotificationsPage } from "../alerts/NotificationSettings"
import { UsageSettings } from "./Usage"
import { MembersPage } from "../members/Members"
import RoleRoutes, { RolesList } from "../members/Roles"
import { useAdministration } from "../members/shared"
import { AiAppsSettings } from "../agents/AiAppsSettings"
import { useAvailability } from "../assistant/availability"
import { agentAccessOffered } from "../agents/model"
import { SignInApplications } from "../sign-in-apps/ApplicationsPage"
import { SecuritySettings } from "./Security"
import { OrganizationLogoPanel } from "./OrganizationLogo"
import { ReportEmailPanel } from "./ReportEmail"
import { OrganizationNamePanel } from "./OrganizationName"

/** One place for organization and personal settings. */
export default function SettingsRoutes() {
  const { org, can, organization } = useAdministration()
  const { capabilities } = useDeviceOrganization()
  const { pathname } = useLocation()
  // The portal's own assistant has its switch there too (spec 045).
  const assistant = useAvailability(org).data?.enabled
  const base = `/organizations/${org}/settings`
  const sections = [
    { key: "general", label: "General", to: `${base}/general` },
    ...(can.members_view ? [{ key: "members", label: "Members", to: `${base}/members` }] : []),
    ...(can.roles_view ? [{ key: "roles", label: "Roles", to: `${base}/roles` }] : []),
    // Required two-step sign-in (spec 034): people who may update the organization.
    ...(organization?.capabilities?.manage_administration ? [{ key: "security", label: "Security", to: `${base}/security` }] : []),
    ...(capabilities.manage ? [{ key: "notifications", label: "Notifications", to: `${base}/notifications` }] : []),
    ...(capabilities.manage ? [{ key: "usage", label: "Usage", to: `${base}/usage` }] : []),
    ...(agentAccessOffered(organization) || assistant ? [{ key: "ai-apps", label: "AI apps", to: `${base}/ai-apps` }] : []),
    ...(organization?.capabilities?.sign_in_apps?.manage ? [{ key: "sign-in-apps", label: "Sign-in apps", to: `${base}/sign-in-apps` }] : []),
    { key: "my-notifications", label: "My notifications", to: `${base}/my-notifications` },
  ].map((section) => ({ ...section, current: pathname.startsWith(section.to) }))
  const layout = (
    <SettingsPage sections={sections}>
      <Outlet />
    </SettingsPage>
  )
  return (
    <Routes>
      <Route index element={<Navigate to="general" replace />} />
      <Route element={layout}>
        <Route path="general" element={<GeneralSettings />} />
        <Route path="members" element={<MembersPage />} />
        <Route path="roles" element={<RolesList />} />
        <Route path="security" element={<SecuritySettings />} />
        <Route path="notifications" element={<NotificationsList />} />
        <Route path="usage" element={<UsageSettings />} />
        <Route path="my-notifications" element={<MyNotifications />} />
        {/* Email preferences became My notifications (spec 033); old links land there. */}
        <Route path="email" element={<Navigate to="../my-notifications" replace />} />
        <Route path="ai-apps" element={<AiAppsSettings />} />
        <Route path="sign-in-apps" element={<SignInApplications />} />
      </Route>
      <Route path="roles/*" element={<RoleRoutes />} />
      <Route path="notifications/:workflowUuid" element={<WorkflowNotificationsPage />} />
      <Route path="*" element={<Navigate to={`${base}/general`} replace />} />
    </Routes>
  )
}

function GeneralSettings() {
  const { org, capabilities } = useDeviceOrganization()
  const client = useQueryClient()
  const sites = useQuery({ queryKey: ["sites", org], queryFn: () => api.sites(org) })
  const zone = useMutation({
    mutationFn: (timezone: string) => api.setOrganizationTimezone(org, timezone || null),
    onSuccess: () => client.invalidateQueries({ queryKey: ["sites", org] }),
  })
  return (
    <div className="flex max-w-form flex-col gap-(--panel-gap)">
      <h2 className="text-title">General</h2>
      <OrganizationNamePanel />
      <Panel>
        <PanelHeader>
          <PanelTitle>Time zone</PanelTitle>
          <PanelDescription>
            Devices without a site cut days, months and shifts in this zone. Times still show in each viewer's own zone.
          </PanelDescription>
        </PanelHeader>
        <PanelContent className="flex flex-col gap-3">
          <RequestError error={sites.error ?? zone.error} />
          <TimezoneField
            label="Organization time zone"
            value={sites.data?.organization_timezone ?? ""}
            allowNone
            disabled={!capabilities.manage || zone.isPending || sites.isPending}
            onChange={(value) => zone.mutate(value)}
          />
        </PanelContent>
      </Panel>
      <OrganizationLogoPanel />
      <ReportEmailPanel />
      <Panel>
        <PanelHeader>
          <PanelTitle>Appearance</PanelTitle>
          <PanelDescription>Saved in this browser only.</PanelDescription>
        </PanelHeader>
        <PanelContent className="py-0">
          <AppearanceSettings />
        </PanelContent>
      </Panel>
    </div>
  )
}
