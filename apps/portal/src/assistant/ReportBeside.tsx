import { Suspense, useState } from "react"
import type { AssistantReportSaved } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Maximize2Icon, XIcon } from "lucide-react"
import { RequestError } from "../components/forms"
import { HiddenFigures } from "../reports/ReportReader"
import { periodLabel } from "../reports/model"
import { useEdition, useEditionLogo, useReport } from "../reports/requests"
import { PagesWithWords } from "./content/ReportPages"
import { audience, ReportDecision, ReportDraftDialog, ReportDraftPages, SavedActions } from "./content/ReportWork"
import type { ReportDraft } from "./content/reportWords"
import { useAssistant } from "./session"

/** The report's draft that waits, beside the conversation that changes it (spec 046 US2). */
export function ReportDraftBeside({ draft, onClose }: { draft: ReportDraft; onClose: () => void }) {
  const [large, setLarge] = useState(false)
  return (
    <>
      <div className="flex flex-col gap-2 border-b px-4 py-2">
        <div className="flex items-start gap-1">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h2 className="truncate text-heading">{draft.changes.report.title}</h2>
            <p className="text-meta text-muted-foreground">{periodLabel(draft.changes)}. Draft, not saved yet.</p>
          </div>
          <Button variant="ghost" size="icon-sm" aria-label="Full-size preview" title="Full-size preview" onClick={() => setLarge(true)}>
            <Maximize2Icon />
          </Button>
          <Button variant="ghost" size="icon-sm" aria-label="Close the draft" title="Close the draft" onClick={onClose}>
            <XIcon />
          </Button>
        </div>
        <ReportDecision draft={draft} />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        <Suspense fallback={<Skeleton className="aspect-video w-full" />}>
          <ReportDraftPages draft={draft} />
        </Suspense>
      </div>
      {large && <ReportDraftDialog draft={draft} onClose={() => setLarge(false)} />}
    </>
  )
}

/** The report as it was saved, beside the conversation. The person changes it in words or opens it. */
export function ReportBeside({ saved, onClose }: { saved: AssistantReportSaved; onClose: () => void }) {
  const { org } = useAssistant()
  const report = useReport(org, saved.report_uuid)
  const edition = useEdition(org, saved.report_uuid, saved.edition_uuid)
  const logo = useEditionLogo(org, saved.report_uuid, saved.edition_uuid, edition.data?.content?.logo)
  const open = edition.data
  const error = report.error ?? edition.error
  const isDraft = open?.state === "draft"
  return (
    <>
      <div className="flex flex-col gap-2 border-b px-4 py-2">
        <div className="flex items-start gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h2 className="truncate text-heading">{report.data?.title ?? saved.name}</h2>
            {open && (
              <p className="text-meta text-muted-foreground">
                {periodLabel(open)}. {isDraft ? `Saved, not issued. ${audience(report.data)}` : "Issued."}
              </p>
            )}
          </div>
          <Button variant="ghost" size="icon-sm" aria-label="Close the report" title="Close the report" onClick={onClose}>
            <XIcon />
          </Button>
        </div>
        {report.data && (
          <div className="flex flex-wrap gap-2">
            <SavedActions report={report.data} saved={saved} />
          </div>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {error && !open ? (
          <RequestError error={error}>
            <Button size="sm" variant="outline" onClick={() => void Promise.all([report.refetch(), edition.refetch()])}>
              Try again
            </Button>
          </RequestError>
        ) : !open ? (
          <Skeleton className="aspect-video w-full" aria-label="Opening the pages" />
        ) : open.content ? (
          <PagesWithWords content={open.content} calculation={open.calculation} remarks={isDraft ? [...open.blocks, ...open.warnings] : []} draft={isDraft} version={open.version} issuedOn={open.issued_at} logo={logo} />
        ) : (
          <HiddenFigures />
        )}
      </div>
    </>
  )
}
