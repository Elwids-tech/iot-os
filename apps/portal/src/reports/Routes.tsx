import { Navigate, Route, Routes, useParams } from "react-router-dom"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Panel } from "@iot-os/ui/components/panel"
import { LoadError } from "../components/forms"
import { useDeviceOrganization } from "../devices/shared"
import { ReportEditor } from "./ReportEditor"
import { ReportReader } from "./ReportReader"
import { ReportsPage } from "./ReportsPage"
import { mayEdit, reportsPath } from "./model"
import { useEdition, useReport } from "./requests"

export default function ReportRoutes() {
  const { org, query } = useDeviceOrganization()
  const may = query.data?.capabilities?.reports
  if (query.error)
    return (
      <CollectionPage title="Reports">
        <LoadError error={query.error} onRetry={query.refetch} busy={query.isFetching} />
      </CollectionPage>
    )
  if (!query.data) return <Opening />
  if (!may?.view)
    return (
      <CollectionPage title="Reports">
        <Panel>
          <EmptyState inset title="You cannot see reports here" description="Someone who manages roles in this organization can let you." />
        </Panel>
      </CollectionPage>
    )
  return (
    <Routes>
      <Route index element={<ReportsPage org={org} canCreate={may.create} />} />
      <Route path=":reportUuid" element={<ReportPage org={org} />} />
      <Route path=":reportUuid/:editionUuid" element={<ReportPage org={org} />} />
      <Route path="*" element={<Navigate replace to={reportsPath(org)} />} />
    </Routes>
  )
}

const Opening = () => (
  <CollectionPage title="Reports">
    <Skeleton className="h-64 w-full" aria-label="Opening the report" />
  </CollectionPage>
)

/** The draft for who may edit it, else the edition as it is read. */
function ReportPage({ org }: { org: string }) {
  const { reportUuid = "", editionUuid } = useParams()
  const report = useReport(org, reportUuid)
  const editions = report.data?.editions ?? []
  const draft = report.data?.abilities.edit ? editions.find((one) => one.state === "draft") : undefined
  const edition = editionUuid ? editions.find((one) => one.uuid === editionUuid) : (draft ?? editions.find((one) => one.state === "issued") ?? editions[0])
  const editing = edition?.state === "draft" && Boolean(report.data?.abilities.edit)
  const open = useEdition(org, reportUuid, editing ? edition?.uuid : undefined)
  const error = report.error ?? (editing ? open.error : null)
  if (error && !report.data)
    return (
      <CollectionPage title="Report">
        <LoadError error={error} what="this report" onRetry={() => Promise.all([report.refetch(), open.refetch()])} busy={report.isFetching} />
      </CollectionPage>
    )
  if (!report.data) return <Opening />
  if (!report.data.editions.length)
    return (
      <CollectionPage title={report.data.title}>
        <Panel>
          <EmptyState inset title="Nothing is issued yet" description={`${report.data.author?.name ?? "Its author"} shared this report with you. You can read it here once an edition is issued.`} />
        </Panel>
      </CollectionPage>
    )
  if (!edition) return <Navigate replace to={reportsPath(org, editionUuid ? reportUuid : undefined)} />
  if (!editing || !mayEdit(report.data)) return <ReportReader key={edition.uuid} org={org} report={report.data} edition={edition} />
  if (error)
    return (
      <CollectionPage title={report.data.title}>
        <LoadError error={error} what="the draft" onRetry={open.refetch} busy={open.isFetching} />
      </CollectionPage>
    )
  return open.data ? <ReportEditor key={edition.uuid} org={org} report={report.data} draft={open.data} /> : <Opening />
}
