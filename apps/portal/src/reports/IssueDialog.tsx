import { useEffect, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { ApiError, type ReportIssueRefusal, type ReportOpenEdition, type ReportRemark } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { CheckboxField } from "@iot-os/ui/components/form-fields"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Loader2Icon } from "lucide-react"
import { LoadError, RequestError, errorMessage } from "../components/forms"
import { api } from "../lib/api"
import { periodLabel } from "./model"
import { editionKey, isCalculating, recipientsKey, reportKey, useEdition } from "./requests"

/**
 * Fixes the edition as it was looked at (FR-004). What is in the way comes with a link to its
 * page; what to know is read and accepted first. The draft is saved before this opens.
 */
export function IssueDialog({
  org,
  report,
  edition,
  prepare,
  onPage,
  onRefresh,
  onIssued,
  onClose,
}: {
  org: string
  report: string
  edition: string
  /** Saves what is not saved yet; false when that did not work. */
  prepare: () => Promise<boolean>
  onPage: (page: string) => void
  /** Reads the figures again. */
  onRefresh: () => Promise<unknown>
  onIssued: (edition: ReportOpenEdition | null) => void
  onClose: () => void
}) {
  const cache = useQueryClient()
  const query = useEdition(org, report, edition)
  const [state, setState] = useState<"saving" | "ready" | "unsaved">("saving")
  const [read, setRead] = useState(false)
  const [send, setSend] = useState(true)
  const people = useQuery({ queryKey: recipientsKey(org, report), queryFn: () => api.reportRecipients(org, report), staleTime: 0 })
  const reached = people.data?.recipients.filter((one) => one.reached && !one.stopped).length ?? 0
  // What the API answered last, which can be newer than the draft shown here.
  const [refused, setRefused] = useState<ReportIssueRefusal | null>(null)
  useEffect(() => {
    let gone = false
    void prepare().then(async (saved) => {
      if (saved) await cache.invalidateQueries({ queryKey: editionKey(org, report, edition) })
      if (!gone) setState(saved ? "ready" : "unsaved")
    })
    return () => {
      gone = true
    }
  }, [])
  const draft = query.data
  const blocks = refused?.blocks ?? draft?.blocks ?? []
  const warnings = refused?.warnings ?? draft?.warnings ?? []
  const calculating = isCalculating(draft)
  const stale = blocks.some((block) => ["figures_changed", "figure_problem"].includes(block.code)) || warnings.some((warning) => ["old_figures"].includes(warning.code))
  const refresh = useMutation({
    mutationFn: onRefresh,
    onSuccess: () => setRefused(null),
  })
  const issue = useMutation({
    mutationFn: async () => {
      const answer = await api.issueReportEdition(org, report, edition, { revision: draft!.revision, calculation_uuid: draft!.calculation!.uuid, accept: warnings.map((warning) => warning.code) })
      // It is issued now, whatever becomes of the emails.
      if (send && reached > 0) await api.sendReportEdition(org, report, edition).catch((error) => toast.error(`It is issued, and not sent. ${errorMessage(error)}`))
      return answer
    },
    onSuccess: (answer) => {
      cache.setQueryData(reportKey(org, report), answer.report)
      if (answer.draft) cache.setQueryData(editionKey(org, report, answer.draft.uuid), answer.draft)
      void cache.invalidateQueries({ queryKey: ["reports", org] })
      onIssued(answer.draft)
    },
    onError: (error) => {
      const payload = error instanceof ApiError && error.status === 422 ? (error.payload as ReportIssueRefusal) : null
      setRefused(payload?.blocks || payload?.warnings ? { ...payload, blocks: payload.blocks ?? [], warnings: payload.warnings ?? [] } : null)
      setRead(false)
      void query.refetch()
    },
  })
  const waiting = state === "saving" || query.isPending
  const ready = state === "ready" && draft && !calculating && blocks.length === 0 && draft.calculation !== null
  return (
    <Dialog open onOpenChange={(open) => !open && !issue.isPending && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6">Issue {draft ? periodLabel(draft) : "this edition"}</DialogTitle>
          <DialogDescription>Its figures, charts, words and logo are fixed from then on, on screen and in the PDF. Later readings and changes do not touch it.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4" aria-live="polite">
          {state === "unsaved" ? (
            <p role="alert" className="text-body text-destructive">
              Your last changes could not be saved, so there is nothing to issue yet. Close this and look at the message on the page.
            </p>
          ) : waiting ? (
            <Skeleton className="h-24 w-full" aria-label="Checking the pages" />
          ) : query.error ? (
            <LoadError error={query.error} what="the draft" onRetry={query.refetch} busy={query.isFetching} />
          ) : calculating ? (
            <p className="flex items-center gap-2 text-body">
              <Loader2Icon className="size-4 animate-spin" aria-hidden />
              Reading the figures, {draft!.calculation!.done} of {draft!.calculation!.of}…
            </p>
          ) : (
            <>
              {blocks.length > 0 && <Remarks title="Put this right first" remarks={blocks} onPage={onPage} />}
              {warnings.length > 0 && <Remarks title="Before you issue it" remarks={warnings} onPage={onPage} />}
              {stale && (
                <Button variant="outline" size="sm" className="self-start" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
                  Read the figures again
                </Button>
              )}
              {blocks.length === 0 && warnings.length > 0 && <CheckboxField label="I have read this" checked={read} onCheckedChange={setRead} />}
              {blocks.length === 0 && warnings.length === 0 && <p className="text-body">Nothing is in the way.</p>}
              {blocks.length === 0 && reached > 0 && <CheckboxField label={reached === 1 ? "Email it to the 1 person who gets it" : `Email it to the ${reached} people who get it`} checked={send} onCheckedChange={setSend} />}
              {blocks.length === 0 && people.error && <LoadError error={people.error} what="who gets it by email" onRetry={people.refetch} busy={people.isFetching} />}
            </>
          )}
          <RequestError error={refresh.error ?? (refused ? null : issue.error)} />
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={issue.isPending} onClick={onClose}>
            Cancel
          </Button>
          <Button disabled={!ready || issue.isPending || (warnings.length > 0 && !read)} onClick={() => issue.mutate()}>
            {issue.isPending && <Loader2Icon data-icon="inline-start" className="animate-spin" aria-hidden />}
            {issue.isPending ? "Issuing…" : send && reached > 0 ? "Issue and send" : "Issue"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Remarks({ title, remarks, onPage }: { title: string; remarks: ReportRemark[]; onPage: (page: string) => void }) {
  return (
    <section>
      <h3 className="pb-1 text-body font-semibold">{title}</h3>
      <ul className="flex flex-col divide-y rounded-box border text-body">
        {remarks.map((remark) => (
          <li key={`${remark.code} ${remark.message}`} className="flex items-center justify-between gap-3 px-3 py-2">
            <span className="min-w-0 wrap-anywhere">{remark.message}</span>
            {remark.page_id && (
              <Button variant="link" size="sm" className="shrink-0 px-0" onClick={() => onPage(remark.page_id!)}>
                Go to page
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}
