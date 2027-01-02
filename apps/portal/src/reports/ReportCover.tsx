import type { ReportListItem } from "@iot-os/api-client"
import { RowLink } from "@iot-os/ui/components/data-table"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { periodLabel, reportsPath } from "./model"
import { PageGlyph } from "./pages/PageGlyph"
import { PageThumb, useSeen } from "./pages/PageThumb"
import { useEdition } from "./requests"

/** A report by its first page: the draft for who may change it, as opening it shows, else the latest issued one. */
export function ReportCover({ org, report }: { org: string; report: ReportListItem }) {
  const [ref, seen] = useSeen()
  const draft = report.abilities.edit ? report.drafts[0] : undefined
  const edition = draft ?? report.latest_issued
  const content = useEdition(org, report.uuid, seen ? edition?.uuid : undefined).data?.content ?? null
  const first = content?.pages[0]
  return (
    <>
      <div ref={ref} className="overflow-hidden rounded-t-box border-b bg-sunken p-2.5">
        {first ? <PageThumb content={content} page={first} component={first.component} draft={Boolean(draft)} /> : <PageGlyph component="figures" className="aspect-video w-full opacity-60" />}
      </div>
      <div className="flex min-w-0 flex-col gap-0.5 py-2.5 pr-10 pl-3">
        <RowLink to={reportsPath(org, report.uuid)} className="truncate">
          {report.title}
        </RowLink>
        {draft ? (
          <StatusMark tone="warning" className="text-meta">
            Draft, {periodLabel(draft)}
          </StatusMark>
        ) : (
          <span className="text-meta text-muted-foreground">{report.latest_issued ? `Issued, ${periodLabel(report.latest_issued)}` : "Nothing issued yet"}</span>
        )}
        {draft && report.held && (
          <span className="truncate text-meta text-muted-foreground" title={report.held.message}>
            Not sent: {report.held.message}
          </span>
        )}
      </div>
    </>
  )
}
