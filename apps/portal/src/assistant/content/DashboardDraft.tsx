import { createContext, lazy, Suspense, useContext, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { ApiError } from "@iot-os/api-client"
import type { AssistantDashboardChange } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { cn } from "@iot-os/ui/lib/utils"
import { LayoutDashboardIcon } from "lucide-react"
import { toast } from "sonner"
import { errorMessage } from "../../components/forms"
import { api } from "../../lib/api"
import { useDirtyContext } from "../../lib/unsaved"
import { useAssistant, useOpenDashboard } from "../session"
import { audienceInWords, changeInWords, type DashboardDraft } from "./draftWords"

/*
 * A dashboard as the assistant drafted it (spec 045 US5, ADR-069): the person sees it as it
 * will look, with its readings, and saves or discards it. Nothing is saved before that.
 */

// The dashboard panels come with it, which most conversations do not need.
export const DraftGrid = lazy(() => import("./DraftGrid"))

/** On a page of its own the conversation can show a dashboard, a report, or a draft by its id, beside it. Null where it cannot. */
export const BesideContext = createContext<{ shown: string | null; show: (what: string) => void } | null>(null)

/** The usual words for a conflict are about a form that was kept, and there is none here. */
export const whyNot = (error: unknown) =>
  (error instanceof ApiError && error.status === 409 && (error.payload as { message?: string } | null)?.message) || errorMessage(error)

/** Saves or discards a dashboard or a report the assistant drafted. */
export function useDecide(proposal: { id: string; content_hash: string }) {
  const { org, selected, perform, refresh, requestId } = useAssistant()
  return (decision: "approve" | "reject", done?: () => Promise<void> | void) =>
    perform(async () => {
      try {
        await api.assistantDecision(org, selected!, proposal.id, {
          decision,
          content_hash: proposal.content_hash,
          request_id: requestId(`${proposal.id}:${decision}`),
        })
        await done?.()
      } catch (reason) {
        throw new Error(whyNot(reason))
      } finally {
        // Refused, it may be one that no longer fits: the conversation says so.
        await refresh()
      }
    })
}

/** What a change does, and what of the request it leaves out. */
export function What({ change, created = false, tense = "will" }: { change: AssistantDashboardChange; created?: boolean; tense?: "will" | "did" }) {
  return (
    <div className="flex basis-full flex-col gap-2 text-body">
      <ul aria-label={created ? "Panels" : "What changes"} className="flex flex-col gap-0.5">
        {created
          ? change.panels.map((panel) => <li key={panel.id}>{panel.title}</li>)
          : changeInWords(change, tense).map(({ key, text }) => <li key={key}>{text}</li>)}
      </ul>
      <LeftOut title="Not on the dashboard" parts={change.left_out} />
    </div>
  )
}

export function LeftOut({ title, parts }: { title: string; parts: string[] }) {
  if (!parts.length) return null
  return (
    <div className="flex flex-col gap-0.5 border-l-2 pl-2.5 text-muted-foreground">
      <p className="font-medium text-foreground">{title}</p>
      <ul aria-label={title} className="flex flex-col gap-0.5">
        {parts.map((part) => (
          <li key={part}>{part}</li>
        ))}
      </ul>
    </div>
  )
}

/** Save and Discard, with why saving has to wait. */
export function DraftDecision({ draft, primary = true, className, onDone }: { draft: DashboardDraft; primary?: boolean; className?: string; onDone?: () => void }) {
  const { org, busy, active, availability } = useAssistant()
  const { dirty } = useDirtyContext()
  const open = useOpenDashboard()
  const cache = useQueryClient()
  const decide = useDecide(draft)
  const { name, uuid } = draft.changes.dashboard
  // The dashboard on the page has changes of the person's own, which would then not save.
  const editing = dirty && uuid !== null && open?.uuid === uuid
  const locked = busy || active || !availability?.enabled
  const save = () =>
    void decide("approve", async () => {
      toast.success(`${name} saved`)
      onDone?.()
      await cache.invalidateQueries({ queryKey: ["dashboards", org] })
      if (uuid) await cache.invalidateQueries({ queryKey: ["dashboard", org, uuid] })
    })
  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)}>
      <Button size="sm" variant={primary ? "default" : "outline"} disabled={locked || editing} onClick={save}>
        {uuid === null ? "Save dashboard" : "Save changes"}
      </Button>
      <Button size="sm" variant="outline" disabled={locked} onClick={() => void decide("reject", onDone)}>
        Discard
      </Button>
      {editing && <p className="text-meta text-muted-foreground">Save or discard your own changes to it first.</p>}
    </div>
  )
}

/** The draft in nearly the whole window, as the dashboard will look. */
export function DraftDialog({ draft, onClose }: { draft: DashboardDraft; onClose: () => void }) {
  const { organizationName } = useAssistant()
  const { changes } = draft
  const created = changes.dashboard.uuid === null
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="flex h-[92svh] max-w-none flex-col sm:max-w-[95vw]">
        <DialogHeader className="pr-8">
          <DialogTitle>{changes.dashboard.name}</DialogTitle>
          <DialogDescription>Not saved yet. {audienceInWords(changes, organizationName)}</DialogDescription>
          {!created && (
            <ul aria-label="What changes" className="flex flex-wrap gap-x-4 gap-y-0.5 text-body">
              {changeInWords(changes).map(({ key, text }) => (
                <li key={key}>{text}</li>
              ))}
            </ul>
          )}
        </DialogHeader>
        <div className="-mx-4 min-h-0 flex-1 overflow-y-auto border-t bg-background p-4">
          <Suspense fallback={<Skeleton className="h-64" />}>
            <DraftGrid change={changes} />
          </Suspense>
        </div>
        <DialogFooter className="mt-0 sm:justify-between">
          <DraftDecision draft={draft} onDone={onClose} />
          <Button size="sm" variant="ghost" onClick={onClose}>
            Back to the conversation
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The draft where it belongs in the conversation. */
export function DraftCard({ draft }: { draft: DashboardDraft }) {
  const { organizationName } = useAssistant()
  const beside = useContext(BesideContext)
  const [open, setOpen] = useState(false)
  const { changes } = draft
  const created = changes.dashboard.uuid === null
  // Beside the conversation it has its own buttons, which these would repeat.
  const elsewhere = beside?.shown === draft.id
  return (
    <ActionCard
      role="group"
      aria-label={`Draft of ${changes.dashboard.name}`}
      icon={LayoutDashboardIcon}
      label="Draft, not saved yet"
      title={created ? changes.dashboard.name : `Changes to ${changes.dashboard.name}`}
      description={audienceInWords(changes, organizationName)}
    >
      <What change={changes} created={created} />
      {changes.document && (
        <>
          <Button size="sm" className={cn(elsewhere && "xl:hidden")} onClick={() => setOpen(true)}>
            Preview
          </Button>
          {beside && !elsewhere && (
            <Button size="sm" variant="outline" className="max-xl:hidden" onClick={() => beside.show(draft.id)}>
              Show beside
            </Button>
          )}
        </>
      )}
      <DraftDecision draft={draft} primary={!changes.document} className={cn(elsewhere && "xl:hidden")} />
      {elsewhere && <p className="text-meta text-muted-foreground max-xl:hidden">Look at it beside the conversation, and save or discard it there.</p>}
      {open && <DraftDialog draft={draft} onClose={() => setOpen(false)} />}
    </ActionCard>
  )
}
