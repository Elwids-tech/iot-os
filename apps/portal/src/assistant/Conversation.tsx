import type { ReactNode } from "react"
import type { AssistantRun } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Bubble, BubbleContent } from "@iot-os/ui/components/bubble"
import { Button } from "@iot-os/ui/components/button"
import { Marker, MarkerContent } from "@iot-os/ui/components/marker"
import { Message, MessageAvatar, MessageContent, MessageFooter } from "@iot-os/ui/components/message"
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@iot-os/ui/components/message-scroller"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { keepToastsAbove } from "@iot-os/ui/components/sonner"
import { Thinking } from "@iot-os/ui/components/thinking"
import { cn } from "@iot-os/ui/lib/utils"
import { SparklesIcon } from "lucide-react"
import { api } from "../lib/api"
import { useDirtyContext } from "../lib/unsaved"
import { Composer } from "./Composer"
import { Answer } from "./content/Answer"
import { AutomationProposal } from "./content/AutomationProposal"
import { dashboardItems, FeatureRequest } from "./content/DashboardWork"
import { reportItems } from "./content/ReportWork"
import { thresholdItems } from "./content/ThresholdsProposal"
import { Decided, decisions } from "./content/Decided"
import { FirmwareOfferCard } from "./content/FirmwareOffer"
import { OnboardingWork } from "./content/OnboardingWork"
import { ProfileSections } from "./content/ProfileSections"
import { Questions } from "./content/Questions"
import { TourOffer } from "./content/TourOffer"
import { standing } from "./mentions"
import { keptInWords } from "./pageContext"
import { useAssistant } from "./session"
import { WithTags } from "./things"
import { dashboardProposals, reportProposals, thresholdProposals, draftProposals, latestSubject, subjectsInOrder } from "./work"

const time = (value?: string | null) => (value ? Date.parse(value) : Infinity)

function Asked({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <Message align="end">
      <MessageContent>
        <Bubble align="end" variant="tinted">
          <BubbleContent className="whitespace-pre-wrap">{children}</BubbleContent>
        </Bubble>
        {footer}
      </MessageContent>
    </Message>
  )
}

function Reply({ children }: { children: ReactNode }) {
  return (
    <Message>
      <MessageAvatar aria-hidden className="size-6 min-w-6 self-start rounded-md bg-primary/10 text-primary">
        <SparklesIcon className="size-3.5" />
      </MessageAvatar>
      <MessageContent>{children}</MessageContent>
    </Message>
  )
}

function doing(run: AssistantRun, activity: string | null) {
  if (run.status === "queued") return "Waiting for the assistant…"
  if (activity) return `${activity}…`
  if (run.answer) return "Writing…"
  return run.execution ? "Reading the recorded evidence…" : "Thinking…"
}

/** What was asked and answered, and what each piece of work waits for, in one place. */
export function Conversation({
  start,
  wide = false,
}: {
  /** Shown until something is asked. */
  start: ReactNode
  /** On a page of its own: the text keeps a readable width in the middle. */
  wide?: boolean
}) {
  const session = useAssistant()
  const { org, selected, detail, active, activity, busy, sending, queued, availability } = session
  const { dirty } = useDirtyContext()
  const enabled = availability?.enabled ?? false
  const latest = latestSubject(detail)
  // What was worked on last is what comes last.
  const subjects = subjectsInOrder(detail)
    .filter((subject) => subject.allowed && !subject.removed)
    .sort((a, b) => Number(a.id === latest?.id) - Number(b.id === latest?.id))
  const waits =
    draftProposals(detail).some((item) => item.status === "pending") ||
    dashboardProposals(detail).some((item) => item.section === "dashboard_change" && item.status === "pending") ||
    reportProposals(detail).some((item) => item.status === "pending") ||
    detail?.adapter_proposals?.some((item) => item.status === "pending")

  const items: { id: string; at: number; anchor?: boolean; content: ReactNode }[] = []
  for (const run of detail?.runs ?? []) {
    const at = time(run.created_at)
    // What the person's own agent prepared: nobody asked it here, and its cards follow.
    if (run.agent) {
      items.push({
        id: `${run.id}-agent`,
        at,
        anchor: true,
        content: (
          <Marker>
            <MarkerContent>{run.agent} prepared this. Nothing is saved until you approve it.</MarkerContent>
          </Marker>
        ),
      })
      continue
    }
    // What has its tag in the message is not said again under it.
    const named = standing(run.prompt, run.page_context?.mentions ?? [])
    const beside = keptInWords(run.page_context && { ...run.page_context, mentions: run.page_context.mentions?.filter((thing) => !named.some(({ uuid }) => uuid === thing.uuid)) })
    items.push({
      id: `${run.id}-asked`,
      at,
      anchor: true,
      content: (
        <Asked
          footer={
            <>
              {run.source_ids?.map((id) => {
                const source = detail?.sources.find((item) => item.id === id)
                return source ? (
                  <a
                    key={id}
                    href={api.assistantSourceUrl(org, selected!, id)}
                    target="_blank"
                    rel="noreferrer"
                    className="text-meta text-primary hover:underline"
                  >
                    {source.name}
                  </a>
                ) : null
              })}
              {beside && <MessageFooter>{beside}</MessageFooter>}
              {run.subject_kind === "general" && !beside && !named.length && run.help_answer && run.help_context && run.help_context.key !== "assistant" && (
                <MessageFooter>{run.help_context.title}</MessageFooter>
              )}
            </>
          }
        >
          <WithTags org={org} text={run.prompt} things={run.page_context?.mentions ?? []} />
        </Asked>
      ),
    })
    items.push({
      id: `${run.id}-reply`,
      at,
      content: (
        <Reply>
          <Answer run={run} views={detail?.views?.filter((view) => view.run_id === run.id)} />
          {(run.status === "queued" || run.status === "running") && <Thinking>{doing(run, activity)}</Thinking>}
          {run.status === "completed" && !run.answer && (
            <Marker>
              <MarkerContent>No response text.</MarkerContent>
            </Marker>
          )}
          {run.status === "cancelled" && (
            <Marker>
              <MarkerContent>Response stopped. What was saved is kept.</MarkerContent>
            </Marker>
          )}
          {run.status === "completed" && run.feature_request && <FeatureRequest request={run.feature_request} />}
          {run.status === "completed" && run.tour && <TourOffer tour={run.tour} run={run} />}
          {run.error_message && run.status !== "cancelled" && (
            <Alert>
              <AlertTitle>Response interrupted</AlertTitle>
              <AlertDescription>{run.error_message}</AlertDescription>
            </Alert>
          )}
        </Reply>
      ),
    })
  }
  if (detail)
    for (const { id, at, text, applied } of decisions(detail))
      items.push({ id, at: time(at), content: <Decided text={text} applied={applied} /> })
  for (const { id, at, content } of dashboardItems(dashboardProposals(detail))) items.push({ id, at: time(at), content })
  for (const { id, at, content } of reportItems(reportProposals(detail))) items.push({ id, at: time(at), content })
  for (const { id, at, content } of thresholdItems(thresholdProposals(detail))) items.push({ id, at: time(at), content })
  // A firmware starter sits where it was offered; the assistant's own needs it enabled.
  if (enabled || detail?.runs.some((run) => run.agent))
    for (const subject of subjects) {
      const offer = subject.state?.firmware_offer
      if (offer)
        items.push({
          id: `firmware-${offer.at}`,
          at: time(offer.at),
          content: <FirmwareOfferCard org={org} offer={offer} disabled={busy || active} />,
        })
    }
  items.sort((a, b) => a.at - b.at)

  const empty = !detail?.runs.length && !sending && !queued
  const loading = session.loading && !detail && !sending
  // On a page of its own, or over the page on a phone, toasts stack above the message box.
  const covers = wide || !window.matchMedia("(min-width: 1280px)").matches
  return (
    <div role="region" aria-label="Conversation" className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1">
        {loading ? (
          <div className={cn("flex flex-col gap-4 p-4", wide && "mx-auto w-full max-w-3xl")}>
            <Skeleton className="h-16" />
            <Skeleton className="h-32" />
          </div>
        ) : (
          // What to start with reads from the top; a conversation opens at its last question.
          <MessageScrollerProvider key={selected ?? "new"} autoScroll={!empty} defaultScrollPosition={empty ? "start" : "last-anchor"}>
            <MessageScroller>
              <MessageScrollerViewport>
                <MessageScrollerContent className={cn("p-4", wide && "mx-auto w-full max-w-3xl md:py-6")}>
                  {empty && <MessageScrollerItem messageId="start">{start}</MessageScrollerItem>}
                  {items.map((item) => (
                    <MessageScrollerItem key={item.id} messageId={item.id} scrollAnchor={item.anchor}>
                      {item.content}
                    </MessageScrollerItem>
                  ))}
                  {sending && (detail?.runs.length ?? 0) === sending.runs && (
                    <MessageScrollerItem messageId="sending" scrollAnchor>
                      <div className="flex flex-col gap-4">
                        <Asked>
                          <WithTags org={org} text={sending.prompt} things={sending.things} />
                        </Asked>
                        <Reply>
                          <Thinking>Sending…</Thinking>
                        </Reply>
                      </div>
                    </MessageScrollerItem>
                  )}
                  {subjects.map((subject) => {
                    const questions = !active && subject.state?.questions?.length ? subject.state.questions : null
                    return [
                      questions && (
                        <MessageScrollerItem key={`${subject.id}-questions`} messageId={`${subject.id}-questions`}>
                          <Questions
                            key={JSON.stringify(questions)}
                            questions={questions}
                            busy={busy || !enabled}
                            onAnswer={(answers) =>
                              session.send({
                                text: answers
                                  .map((answer) => `${questions.find((question) => question.id === answer.id)?.prompt}\n${answer.answer}`)
                                  .join("\n\n"),
                                answers,
                                subject: subject.id,
                              })
                            }
                          />
                        </MessageScrollerItem>
                      ),
                      subject.kind === "onboarding" && (
                        <OnboardingWork key={subject.id} subject={subject} latest={subject.id === latest?.id} />
                      ),
                      subject.kind === "profile" && <ProfileSections key={subject.id} subject={subject} />,
                      subject.kind === "automation" && <AutomationProposal key={subject.id} subject={subject} />,
                    ]
                  })}
                  {queued && (
                    <MessageScrollerItem messageId="queued" scrollAnchor>
                      <Asked
                        footer={
                          <div className="flex items-center justify-end gap-2 text-meta text-muted-foreground">
                            Sends when the assistant finishes.
                            <Button size="sm" variant="link" className="h-auto px-0" onClick={session.editQueued}>
                              Edit
                            </Button>
                          </div>
                        }
                      >
                        <WithTags org={org} text={queued.text} things={queued.things} />
                      </Asked>
                    </MessageScrollerItem>
                  )}
                </MessageScrollerContent>
              </MessageScrollerViewport>
              {!empty && <MessageScrollerButton />}
            </MessageScroller>
          </MessageScrollerProvider>
        )}
      </div>
      <div ref={covers ? keepToastsAbove : undefined} className={cn("bg-background px-3 py-3", !wide && "border-t")}>
        <div className={cn("flex flex-col gap-2", wide && "mx-auto w-full max-w-3xl px-1")}>
          {dirty && waits && (
            <p className="text-meta text-muted-foreground">
              Save or discard your edits on the page before applying a proposal.
            </p>
          )}
          <Composer />
        </div>
      </div>
    </div>
  )
}
