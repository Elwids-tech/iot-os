import { useQueryClient } from "@tanstack/react-query"
import type { Report } from "@iot-os/api-client"
import { SharingDialog } from "../components/SharingDialog"
import { api } from "../lib/api"
import { reportsPath } from "./model"
import { reportKey } from "./requests"

/** Who can read and change one report, and what they then see (FR-036, FR-037). */
export function ShareReport({ org, report, onClose }: { org: string; report: Pick<Report, "uuid" | "title" | "shared">; onClose: () => void }) {
  const cache = useQueryClient()
  return (
    <SharingDialog
      noun="report"
      name={report.title}
      description="The author and people who manage reports can always open and change it."
      everyone={{ title: "Everyone who can see reports", description: "Anyone in this organization with permission to see reports." }}
      hidden="Others don't see it under Reports and can't open its link."
      settingsKey={["report-access", org, report.uuid]}
      targetsKey={["report-share-targets", org]}
      read={() => api.reportAccess(org, report.uuid)}
      write={(values) => api.updateReportAccess(org, report.uuid, values)}
      find={(search) => api.reportShareTargets(org, search)}
      access="restricted"
      link={new URL(reportsPath(org, report.uuid), window.location.origin).href}
      onClose={onClose}
      onSaved={(settings) => {
        cache.setQueryData<Report>(reportKey(org, report.uuid), (one) => one && { ...one, shared: settings.access === "organization" || settings.shares.length > 0 })
        void cache.invalidateQueries({ queryKey: ["reports", org] })
      }}
    >
      <div className="flex flex-col gap-1 rounded-box bg-muted px-3 py-2 text-body">
        <p>Readers see every figure in it, including those of devices they cannot open themselves.</p>
        <p className="text-muted-foreground">People who can view see issued editions only. People who can edit also change drafts, and issue them in their own name.</p>
      </div>
    </SharingDialog>
  )
}
