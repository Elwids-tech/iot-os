import { useQuery } from "@tanstack/react-query"
import type { AssistantDashboardSaved } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { XIcon } from "lucide-react"
import { RequestError } from "../components/forms"
import { DashboardGrid } from "../dashboards/DashboardGrid"
import { dashboardPath, withCompactLayouts } from "../dashboards/model"
import { api } from "../lib/api"
import { DashboardAccess, ShareDashboard, UndoChange } from "./content/DashboardWork"
import { WorkLink } from "./content/WorkLink"
import { useAssistant } from "./session"

/**
 * The dashboard a conversation works on, beside it (spec 045 US5). It is read here, with its
 * own period; the person changes it in words or opens it. Controls send nothing.
 */
export default function DashboardBeside({
  dashboard: id,
  saves,
  onClose,
}: {
  dashboard: string
  /** What the conversation saved of it, for the version that can be taken back. */
  saves: AssistantDashboardSaved[]
  onClose: () => void
}) {
  const { org } = useAssistant()
  const query = useQuery({ queryKey: ["dashboard", org, id], queryFn: () => api.dashboard(org, id), select: withCompactLayouts })
  const dashboard = query.data
  return (
    <>
      <div className="flex flex-col gap-2 border-b px-4 py-2">
        <div className="flex items-start gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h2 className="truncate text-heading">{dashboard?.name ?? "Dashboard"}</h2>
            {dashboard && (
              <p className="text-meta text-muted-foreground">
                Version {dashboard.revision}. <DashboardAccess dashboard={dashboard} />
              </p>
            )}
          </div>
          <Button variant="ghost" size="icon-sm" aria-label="Close the dashboard" title="Close the dashboard" onClick={onClose}>
            <XIcon />
          </Button>
        </div>
        {dashboard && (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" asChild>
              <WorkLink to={dashboardPath(org, id)}>Open</WorkLink>
            </Button>
            <ShareDashboard dashboard={dashboard} />
            <UndoChange dashboard={dashboard} saved={saves.find((save) => save.revision === dashboard.revision)} />
          </div>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {query.error ? (
          <RequestError error={query.error}>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>
              Try again
            </Button>
          </RequestError>
        ) : dashboard ? (
          <DashboardGrid
            key={dashboard.uuid}
            org={org}
            widgets={dashboard.widgets}
            layouts={dashboard.layouts}
            view={dashboard.defaults}
            moved={dashboard.moved_devices}
            preview
          />
        ) : (
          <Skeleton className="h-64" />
        )}
      </div>
    </>
  )
}
