import { useState } from "react"
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import { ApiError, type ReportCalculation, type ReportContent, type ReportPreview, type ReportRemark } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Panel } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { Loader2Icon } from "lucide-react"
import { RequestError } from "../../components/forms"
import { api } from "../../lib/api"
import { FigureDetails, type FigureDetail } from "../../reports/FigureDetails"
import { FittedPage, ReportPageView } from "../../reports/pages/ReportPageView"
import { isCalculating } from "../../reports/requests"
import { useAssistant } from "../session"
import type { ReportDraft } from "./reportWords"

/** The pages of the draft with their figures, each with why its readers need it. */
export default function ReportPages({ draft }: { draft: ReportDraft }) {
  const { org } = useAssistant()
  const cache = useQueryClient()
  const { document, starts_on, ends_on } = draft.changes
  const key = ["report-preview", org, document.calculation_uuid]
  const query = useQuery({
    queryKey: key,
    queryFn: async ({ signal }) => {
      try {
        return await api.reportPreview(org, cache.getQueryData<ReportPreview>(key)?.calculation.uuid ?? document.calculation_uuid, signal)
      } catch (reason) {
        // Its figures are kept for a day. The draft waits longer, and they are read again.
        if (!(reason instanceof ApiError) || reason.status !== 404) throw reason
        return api.previewReport(org, { definition: document.definition, texts: document.texts ?? null, starts_on, ends_on })
      }
    },
    refetchInterval: ({ state }) => (isCalculating(state.data) ? 1000 : false),
    refetchOnWindowFocus: false,
    // A changed draft keeps the pages it had until its own are here.
    placeholderData: keepPreviousData,
  })
  const preview = query.data
  if (query.error && !preview)
    return (
      <RequestError error={query.error}>
        <Button size="sm" variant="outline" onClick={() => void query.refetch()}>
          Try again
        </Button>
      </RequestError>
    )
  if (!preview) return <Skeleton className="aspect-video w-full" aria-label="Opening the pages" />
  return <PagesWithWords content={preview.content} calculation={preview.calculation} remarks={[...preview.blocks, ...preview.warnings]} reasons={document.reasons} draft />
}

/** Pages under each other, with what the person has to know of each under it. */
export function PagesWithWords({
  content,
  calculation,
  remarks = [],
  reasons = {},
  draft = false,
  version,
  issuedOn,
  logo,
}: {
  content: ReportContent
  calculation?: ReportCalculation | null
  remarks?: ReportRemark[]
  reasons?: Record<string, string>
  draft?: boolean
  version?: number
  issuedOn?: string | null
  logo?: string
}) {
  const phone = useIsMobile()
  const [detail, setDetail] = useState<FigureDetail | null>(null)
  const reading = isCalculating({ calculation: calculation ?? null })
  const whole = reading ? [] : remarks.filter((one) => one.page_id === null)
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-3">
      <div role="status" className="flex flex-col gap-1 text-body empty:hidden">
        {reading && (
          <p className="inline-flex items-center gap-1.5 text-muted-foreground">
            <Loader2Icon className="size-3.5 animate-spin" aria-hidden />
            Reading the figures, {calculation!.done} of {calculation!.of}
          </p>
        )}
        {calculation?.status === "failed" && !whole.length && <p>The figures could not be read. Ask the assistant to draft it again.</p>}
      </div>
      {whole.length > 0 && <Remarks remarks={whole} />}
      <ol aria-label="Pages" className="flex flex-col gap-4">
        {content.pages.map((page, i) => (
          <li key={page.id} className="flex flex-col gap-1.5">
            <Panel>
              <FittedPage stacked={phone}>
                <ReportPageView content={content} page={page} number={i + 1} total={content.pages.length} draft={draft} version={version} issuedOn={issuedOn} logo={logo} stacked={phone} onOpen={setDetail} />
              </FittedPage>
            </Panel>
            {reasons[page.id] && (
              <p className="px-1 text-meta text-muted-foreground">
                <span className="font-medium text-foreground">Why this page:</span> {reasons[page.id]}
              </p>
            )}
            {!reading && <Remarks remarks={remarks.filter((one) => one.page_id === page.id)} />}
          </li>
        ))}
      </ol>
      <FigureDetails content={content} detail={detail} onClose={() => setDetail(null)} />
    </div>
  )
}

/** What issuing it will ask for, said before it is saved. */
function Remarks({ remarks }: { remarks: ReportRemark[] }) {
  if (!remarks.length) return null
  return (
    <ul aria-label="Before it can be issued" className="flex flex-col gap-0.5 border-l-2 border-warning pl-2.5 text-meta">
      {remarks.map((one) => (
        <li key={`${one.code} ${one.message}`} className="wrap-anywhere">
          {one.message}
        </li>
      ))}
    </ul>
  )
}
