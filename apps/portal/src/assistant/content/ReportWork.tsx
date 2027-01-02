import { lazy, Suspense, useContext, useState, type ReactNode } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "react-router-dom"
import type { AssistantReportChange, AssistantReportProposal, AssistantReportSaved, Report } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { cn } from "@iot-os/ui/lib/utils"
import { FileChartColumnIcon } from "lucide-react"
import { toast } from "sonner"
import { api } from "../../lib/api"
import { IssueDialog } from "../../reports/IssueDialog"
import { periodLabel, reportsPath } from "../../reports/model"
import { RecipientsDialog } from "../../reports/RecipientsDialog"
import { editionKey, reportKey, useReport } from "../../reports/requests"
import { SendDialog } from "../../reports/SendDialog"
import { ShareReport } from "../../reports/ShareReport"
import { useAssistant } from "../session"
import { BesideContext, LeftOut, useDecide, whyNot } from "./DashboardDraft"
import { Decided } from "./Decided"
import { pagesInWords, prepares, reportChangeInWords, reportWaits, type ReportDraft } from "./reportWords"
import { WorkLink } from "./WorkLink"

/*
 * Reports the conversation works on (spec 046 US2): the assistant's draft with its figures,
 * which the person saves or discards, and what was saved of it, which they issue themself.
 */

// The report's charts come with them, which most conversations do not need.
export const ReportDraftPages = lazy(() => import("./ReportPages"))

const people = "only you and people who manage reports can open it."

/** Who can open a saved report, or the draft of it. */
export const audience = (report: Pick<Report, "shared"> | undefined) => (report?.shared ? "The people it is shared with to view see it once it is issued." : `O${people.slice(1)}`)

/** What a draft does, and what of the request it leaves out. */
function What({ change, created, tense = "will" }: { change: AssistantReportChange; created: boolean; tense?: "will" | "did" }) {
  const lines = created ? pagesInWords(change) : reportChangeInWords(change, tense)
  const List = created ? "ol" : "ul"
  return (
    <div className="flex basis-full flex-col gap-2 text-body">
      {lines.length > 0 && (
        <List aria-label={created ? "Pages" : "What changes"} className={cn("flex flex-col gap-0.5", created && "list-inside list-decimal marker:text-muted-foreground")}>
          {lines.map(({ key, text }) => (
            <li key={key}>
              {text}
            </li>
          ))}
        </List>
      )}
      <LeftOut title="Not in the report" parts={change.left_out} />
      <LeftOut title="Left out, because nobody gave the number" parts={(change.sentences_left_out ?? []).map((one) => one.sentence)} />
    </div>
  )
}

/** Save and Discard. */
export function ReportDecision({ draft, primary = true, className, onDone }: { draft: ReportDraft; primary?: boolean; className?: string; onDone?: () => void }) {
  const { org, busy, active, availability } = useAssistant()
  const cache = useQueryClient()
  const decide = useDecide(draft)
  const { title, uuid } = draft.changes.report
  const locked = busy || active || !availability?.enabled
  const save = () =>
    void decide("approve", async () => {
      toast.success(`${title} saved`)
      onDone?.()
      await cache.invalidateQueries({ queryKey: ["reports", org] })
      if (uuid) await cache.invalidateQueries({ queryKey: reportKey(org, uuid) })
    })
  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)}>
      <Button size="sm" variant={primary ? "default" : "outline"} disabled={locked} onClick={save}>
        {uuid === null ? "Save report" : prepares(draft.changes) ? "Save draft" : "Save changes"}
      </Button>
      <Button size="sm" variant="outline" disabled={locked} onClick={() => void decide("reject", onDone)}>
        Discard
      </Button>
    </div>
  )
}

/** The draft in nearly the whole window, or on a phone. */
export function ReportDraftDialog({ draft, onClose }: { draft: ReportDraft; onClose: () => void }) {
  const { changes } = draft
  const lines = changes.report.uuid === null ? [] : reportChangeInWords(changes)
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="flex h-[92svh] max-w-none flex-col sm:max-w-[min(95vw,76rem)]">
        <DialogHeader className="pr-8">
          <DialogTitle>{changes.report.title}</DialogTitle>
          <DialogDescription>{periodLabel(changes)}. Not saved yet.</DialogDescription>
          {lines.length > 0 && (
            <ul aria-label="What changes" className="flex flex-wrap gap-x-4 gap-y-0.5 text-body">
              {lines.map(({ key, text }) => (
                <li key={key}>{text}</li>
              ))}
            </ul>
          )}
        </DialogHeader>
        <div className="-mx-4 min-h-0 flex-1 overflow-y-auto border-t bg-background p-4">
          <Suspense fallback={<Skeleton className="aspect-video w-full" />}>
            <ReportDraftPages draft={draft} />
          </Suspense>
        </div>
        <DialogFooter className="mt-0 sm:justify-between">
          <ReportDecision draft={draft} onDone={onClose} />
          <Button size="sm" variant="ghost" onClick={onClose}>
            Back to the conversation
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The draft where it belongs in the conversation. */
function DraftCard({ draft }: { draft: ReportDraft }) {
  const { org } = useAssistant()
  const beside = useContext(BesideContext)
  const [open, setOpen] = useState(false)
  const { changes } = draft
  const created = changes.report.uuid === null
  const saved = useReport(org, changes.report.uuid ?? "")
  // Beside the conversation it has its own buttons, which these would repeat.
  const elsewhere = beside?.shown === draft.id
  return (
    <ActionCard
      role="group"
      aria-label={`Draft of ${changes.report.title}`}
      icon={FileChartColumnIcon}
      label="Draft, not saved yet"
      title={created ? changes.report.title : prepares(changes) ? `${changes.report.title}, ${periodLabel(changes)}` : `Changes to ${changes.report.title}`}
      description={`${prepares(changes) ? "" : `${periodLabel(changes)}. `}${created ? `Once saved, ${people}` : audience(saved.data)}`}
    >
      <What change={changes} created={created} />
      <Button size="sm" className={cn(elsewhere && "xl:hidden")} onClick={() => setOpen(true)}>
        Look at the pages
      </Button>
      {beside && !elsewhere && (
        <Button size="sm" variant="outline" className="max-xl:hidden" onClick={() => beside.show(draft.id)}>
          Show beside
        </Button>
      )}
      <ReportDecision draft={draft} primary={false} className={cn(elsewhere && "xl:hidden")} />
      {elsewhere && <p className="text-meta text-muted-foreground max-xl:hidden">Look at it beside the conversation, and save or discard it there.</p>}
      {open && <ReportDraftDialog draft={draft} onClose={() => setOpen(false)} />}
    </ActionCard>
  )
}

/* --------------------------------------------------------- a saved report */

/** Takes the assistant's change back, while no later version is saved. */
export function UndoReport({ report, saved }: { report: Report; saved: AssistantReportSaved }) {
  const { org } = useAssistant()
  const cache = useQueryClient()
  const undo = useMutation({
    mutationFn: () => api.restoreReport(org, report.uuid, report.revision - 1, report.revision),
    onSuccess: (answer) => {
      cache.setQueryData(reportKey(org, report.uuid), answer.report)
      toast.success(`${answer.report.title} is as it was before the change`)
    },
    onError: (error) => toast.error(whyNot(error)),
    onSettled: async () => {
      await cache.invalidateQueries({ queryKey: ["reports", org] })
      await cache.invalidateQueries({ queryKey: reportKey(org, report.uuid) })
    },
  })
  // A new period is a draft of its own, which can be deleted.
  if (saved.created || saved.prepared || saved.revision !== report.revision || !report.abilities.edit) return null
  return (
    <Button size="sm" variant="outline" disabled={undo.isPending} onClick={() => undo.mutate()}>
      Undo this change
    </Button>
  )
}

/** Opens Issue for the person, who reads what is in the way and decides. The assistant cannot. */
export function IssueReport({ report, edition: uuid }: { report: Report; edition: string }) {
  const { org, leave } = useAssistant()
  const cache = useQueryClient()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const edition = report.editions.find((one) => one.uuid === uuid)
  if (edition?.state !== "draft" || !report.abilities.edit) return null
  return (
    <>
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
        Issue…
      </Button>
      {open && (
        <IssueDialog
          org={org}
          report={report.uuid}
          edition={uuid}
          prepare={async () => true}
          onRefresh={async () => {
            const answer = await api.calculateReportEdition(org, report.uuid, uuid)
            if (answer.draft) cache.setQueryData(editionKey(org, report.uuid, uuid), answer.draft)
          }}
          onPage={() => {
            leave()
            navigate(reportsPath(org, report.uuid, uuid))
          }}
          onIssued={() => {
            setOpen(false)
            toast.success(`Issued ${periodLabel(edition)}`)
            void cache.invalidateQueries({ queryKey: reportKey(org, report.uuid) })
          }}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  )
}

/** Opens Share and, of an issued edition, Send, for the person. The assistant cannot do either. */
function ShareOrSend({ report, edition: uuid }: { report: Report; edition: string }) {
  const { org } = useAssistant()
  const [open, setOpen] = useState<"share" | "send" | "people" | null>(null)
  const edition = report.editions.find((one) => one.uuid === uuid)
  const close = () => setOpen(null)
  if (!edition) return null
  return (
    <>
      {report.abilities.share && (
        <Button size="sm" variant="outline" onClick={() => setOpen("share")}>
          Share…
        </Button>
      )}
      {report.abilities.edit && edition.state === "issued" && (
        <Button size="sm" variant="outline" onClick={() => setOpen("send")}>
          Send…
        </Button>
      )}
      {open === "share" && <ShareReport org={org} report={report} onClose={close} />}
      {open === "send" && <SendDialog org={org} report={report} edition={edition} onPeople={() => setOpen("people")} onClose={close} />}
      {open === "people" && <RecipientsDialog org={org} report={report} onClose={close} />}
    </>
  )
}

/** What the person can do with what was saved: open, issue, share or send it, and take a change back. */
export function SavedActions({ report, saved, primary }: { report: Report; saved: AssistantReportSaved; primary?: boolean }) {
  const { org } = useAssistant()
  const issued = report.editions.find((one) => one.uuid === saved.edition_uuid)?.state === "issued"
  return (
    <>
      <Button size="sm" variant={primary ? "default" : "outline"} asChild>
        <WorkLink to={reportsPath(org, report.uuid, issued || saved.prepared ? saved.edition_uuid : undefined)} aria-label={`Open ${report.title}`}>
          Open
        </WorkLink>
      </Button>
      <IssueReport report={report} edition={saved.edition_uuid} />
      <ShareOrSend report={report} edition={saved.edition_uuid} />
      <UndoReport report={report} saved={saved} />
    </>
  )
}

function SavedReport({ change, saved }: { change: AssistantReportChange; saved: AssistantReportSaved }) {
  const { org } = useAssistant()
  const beside = useContext(BesideContext)
  const query = useReport(org, saved.report_uuid)
  const report = query.data
  const edition = report?.editions.find((one) => one.uuid === saved.edition_uuid)
  return (
    <ActionCard
      role="group"
      aria-label={`${saved.created ? "Saved" : "Changed"} ${saved.name}`}
      icon={FileChartColumnIcon}
      label={saved.created ? "Report saved" : saved.prepared ? "New period saved" : `Report changed · version ${saved.revision}`}
      title={saved.name}
      description={
        query.error
          ? "It was deleted since, or you can’t open it now."
          : !report
            ? undefined
            : !edition
              ? "This edition was deleted since."
              : edition.state === "issued"
                ? `${periodLabel(edition)} is issued.`
                : report.revision !== saved.revision
                  ? "A later version is saved."
                  : `${saved.prepared ? `${periodLabel(edition)}. ` : ""}A draft until you issue it. ${audience(report)}`
      }
    >
      <What change={change} created={saved.created} tense="did" />
      {report && !query.error && (
        <>
          {beside && edition && beside.shown !== report.uuid && (
            <Button size="sm" className="max-xl:hidden" onClick={() => beside.show(report.uuid)}>
              Show beside
            </Button>
          )}
          <SavedActions report={report} saved={saved} primary={!beside} />
        </>
      )}
    </ActionCard>
  )
}

/* ------------------------------------------------------ in the conversation */

/** A report's proposal where it belongs in the conversation: what waits comes last. */
export function reportItems(proposals: AssistantReportProposal[]) {
  const items: { id: string; at: string | undefined; content: ReactNode }[] = []
  for (const [at, proposal] of proposals.entries()) {
    // Emptied by the server when the person may no longer open the report.
    if (Array.isArray(proposal.changes)) continue
    // A draft the next one went on from says nothing more.
    if (proposal.status === "superseded" && proposals.slice(at + 1).some((later) => later.subject_id === proposal.subject_id)) continue
    const { title } = proposal.changes.report
    items.push({
      id: proposal.id,
      at: proposal.status === "pending" ? undefined : proposal.created_at,
      content: reportWaits(proposal) ? (
        <DraftCard key={proposal.subject_id ?? proposal.id} draft={proposal} />
      ) : proposal.status === "applied" && proposal.result ? (
        <SavedReport change={proposal.changes} saved={proposal.result} />
      ) : (
        <Decided applied={false} text={proposal.status === "dismissed" ? `Discarded a draft of ${title}` : `A draft of ${title} was not saved`} />
      ),
    })
  }
  return items
}
