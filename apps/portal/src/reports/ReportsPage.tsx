import { useState } from "react"
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "react-router-dom"
import { toast } from "sonner"
import type { ReportListItem, ReportListQuery } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RefLink, RowLink, ToolbarButton, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { useUrlState } from "@iot-os/ui/hooks/use-url-state"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { CalendarClockIcon, FileTextIcon, GalleryThumbnailsIcon, ListIcon, MailIcon, PlusIcon, Trash2Icon, UsersRoundIcon } from "lucide-react"
import { plural } from "../alerts/shared"
import { Confirm, RequestError } from "../components/forms"
import { api } from "../lib/api"
import { NewReportDialog } from "./NewReportDialog"
import { RecipientsDialog } from "./RecipientsDialog"
import { ReportCover } from "./ReportCover"
import { ScheduleDialog } from "./ScheduleDialog"
import { ShareReport } from "./ShareReport"
import { periodLabel, reportsPath, shortMomentIn } from "./model"

const SORTS = ["title", "-title", "updated_at", "-updated_at"] as const

/** Whether this person looks at the reports by their first pages, on this device. */
const COVERS = "iot-os:reports:covers"
const wantsCovers = () => {
  try {
    return localStorage.getItem(COVERS) === "1"
  } catch {
    return false
  }
}

const columns = (org: string): DataColumn<ReportListItem>[] => [
  { id: "title", header: "Report", mobile: "title", sortable: true, hideable: false, className: "max-w-80 truncate", cell: (report) => <RowLink to={reportsPath(org, report.uuid)}>{report.title}</RowLink> },
  {
    id: "issued",
    header: "Latest issued",
    cell: (report) =>
      !report.latest_issued ? (
        <span className="text-muted-foreground">Not yet</span>
      ) : report.drafts.length && report.abilities.edit ? (
        // The row opens the draft, so what was issued has a way of its own.
        <RefLink to={reportsPath(org, report.uuid, report.latest_issued.uuid)} className="text-foreground">
          {periodLabel(report.latest_issued)}
        </RefLink>
      ) : (
        periodLabel(report.latest_issued)
      ),
  },
  {
    id: "draft",
    header: "Draft",
    mobile: "badge",
    cell: (report) =>
      report.drafts.length ? (
        <span className="flex max-w-80 min-w-0 flex-col">
          <StatusMark tone="warning">{report.drafts.map(periodLabel).join(", ")}</StatusMark>
          {report.held && (
            <span className="truncate text-meta text-muted-foreground" title={report.held.message}>
              Not sent: {report.held.message}
            </span>
          )}
        </span>
      ) : null,
  },
  {
    id: "schedule",
    header: "Next draft",
    // A phone prints no line of it where there is none.
    value: (report) => report.schedule?.at ?? (report.schedule ? "Paused" : null),
    cell: (report) =>
      !report.schedule ? null : report.schedule.paused || !report.schedule.at ? (
        <StatusMark tone="warning">Paused</StatusMark>
      ) : (
        <span className="text-muted-foreground tabular-nums">{shortMomentIn(report.schedule.at, report.schedule.timezone)}</span>
      ),
  },
  {
    id: "shared",
    header: "Shared with",
    cell: ({ open_to: to }) => (
      <span className="text-muted-foreground">{to.everyone ? "Everyone who can see reports" : [to.people && plural(to.people, "person", "people"), to.roles && plural(to.roles, "role")].filter(Boolean).join(", ") || "Nobody"}</span>
    ),
  },
  { id: "author", header: "Author", cell: (report) => <span className="text-muted-foreground">{report.author?.name ?? "A former member"}</span> },
  { id: "updated_at", header: "Changed", sortable: true, cell: (report) => <RelativeTime at={report.updated_at} className="text-muted-foreground" /> },
]

/** The reports the person may open (spec 046, FR-001). */
export function ReportsPage({ org, canCreate }: { org: string; canCreate: boolean }) {
  const { get, set, clear } = useUrlState()
  const cache = useQueryClient()
  const navigate = useNavigate()
  const [sharing, setSharing] = useState<ReportListItem | null>(null)
  const [mailing, setMailing] = useState<ReportListItem | null>(null)
  const [scheduling, setScheduling] = useState<ReportListItem | null>(null)
  const [deleting, setDeleting] = useState<ReportListItem | null>(null)
  const search = get("search")
  const page = Math.max(1, Number(get("page")) || 1)
  const sort: NonNullable<ReportListQuery["sort"]> = SORTS.find((one) => one === get("sort")) ?? "-updated_at"
  const query = useQuery({
    queryKey: ["reports", org, { search, page, sort }],
    queryFn: ({ signal }) => api.reports(org, { search, page, sort, per_page: 25 }, signal),
    placeholderData: keepPreviousData,
  })
  // Drafts are for who may change a report.
  const rows = query.data?.data ?? []
  const shown = columns(org).filter((column) => (column.id === "draft" ? canCreate || rows.some((report) => report.abilities.edit) : column.id !== "schedule" || rows.some((report) => report.schedule)))
  const [covers, setCovers] = useState(wantsCovers)
  const showCovers = (on: boolean) => {
    setCovers(on)
    try {
      localStorage.setItem(COVERS, on ? "1" : "0")
    } catch {
      // It is chosen again next time.
    }
  }
  const making = canCreate && get("new") === "1"
  const create = canCreate && (
    <Button onClick={() => set({ new: "1" })}>
      <PlusIcon data-icon="inline-start" />
      New report
    </Button>
  )
  return (
    <>
      <CollectionPage title="Reports" actions={create} helpContext="reports">
        <DataTable
          id="reports"
          label="Reports"
          noun={["report", "reports"]}
          rows={query.data?.data}
          rowKey={(report) => report.uuid}
          rowLabel={(report) => report.title}
          rowHref={(report) => reportsPath(org, report.uuid)}
          columns={shown}
          gallery={covers ? (report) => <ReportCover org={org} report={report} /> : undefined}
          toolbar={rows.length > 0 && <ToolbarButton icon={covers ? <ListIcon /> : <GalleryThumbnailsIcon />} label={covers ? "Show as a list" : "Show first pages"} onClick={() => showCovers(!covers)} />}
          search={{ label: "Search reports", placeholder: "Search title", value: search, onChange: (value) => set({ search: value || null }) }}
          filtered={Boolean(search)}
          onReset={() => clear(["search"])}
          sort={{
            value: [{ id: sort.replace("-", ""), desc: sort.startsWith("-") }],
            onChange: ([first]) => set({ sort: first ? `${first.desc ? "-" : ""}${first.id}` : null }),
          }}
          pagination={{ page, pageSize: 25, total: query.data?.meta.total ?? 0, onPageChange: (next) => set({ page: next > 1 ? String(next) : null }) }}
          error={
            query.error ? (
              <RequestError error={query.error}>
                <Button variant="outline" onClick={() => query.refetch()}>
                  Retry reports
                </Button>
              </RequestError>
            ) : undefined
          }
          empty={
            <EmptyState
              inset
              icon={<FileTextIcon />}
              title="No reports yet"
              description={canCreate ? "Choose devices and a month, and see the finished pages with their figures at once." : "Reports that people share with you appear here once an edition is issued."}
              action={create || undefined}
            />
          }
          rowActions={(report) =>
            report.abilities.share || report.abilities.schedule || report.abilities.delete ? (
              <>
                {report.abilities.share && (
                  <DropdownMenuItem onSelect={() => setSharing(report)}>
                    <UsersRoundIcon />
                    Share…
                  </DropdownMenuItem>
                )}
                {report.abilities.share && (
                  <DropdownMenuItem onSelect={() => setMailing(report)}>
                    <MailIcon />
                    Who gets it by email…
                  </DropdownMenuItem>
                )}
                {report.abilities.schedule && (
                  <DropdownMenuItem onSelect={() => setScheduling(report)}>
                    <CalendarClockIcon />
                    Schedule…
                  </DropdownMenuItem>
                )}
                {report.abilities.delete && (
                  <DropdownMenuItem variant="destructive" onSelect={() => setDeleting(report)}>
                    <Trash2Icon />
                    Delete…
                  </DropdownMenuItem>
                )}
              </>
            ) : null
          }
        />
      </CollectionPage>
      {sharing && <ShareReport org={org} report={sharing} onClose={() => setSharing(null)} />}
      {mailing && <RecipientsDialog org={org} report={mailing} onClose={() => setMailing(null)} />}
      {scheduling && <ScheduleDialog org={org} report={scheduling} onClose={() => setScheduling(null)} />}
      {making && (
        <NewReportDialog
          org={org}
          onClose={() => set({ new: null })}
          onCreated={(report) => navigate(reportsPath(org, report))}
        />
      )}
      <Confirm
        open={deleting !== null}
        title={`Delete ${deleting?.title ?? "this report"}?`}
        description="It is deleted with all its editions, issued ones and their PDFs too. This cannot be undone."
        action="Delete report"
        onClose={() => setDeleting(null)}
        onConfirm={async () => {
          await api.deleteReport(org, deleting!.uuid)
          toast.success(`Deleted ${deleting!.title}`)
          await cache.invalidateQueries({ queryKey: ["reports", org] })
        }}
      />
    </>
  )
}
