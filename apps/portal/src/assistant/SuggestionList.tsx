import type { LucideIcon } from "lucide-react"
import {
  BellRingIcon,
  BookOpenIcon,
  BoxesIcon,
  CableIcon,
  FileChartColumnIcon,
  MessageCircleQuestionIcon,
  WorkflowIcon,
} from "lucide-react"
import { useQuery } from "@tanstack/react-query"
import { Button } from "@iot-os/ui/components/button"
import { api } from "../lib/api"
import { useAssistant } from "./session"
import type { Suggestion, SuggestionIcon } from "./suggestions"

export const suggestionIcons: Record<SuggestionIcon, LucideIcon> = {
  profile: BoxesIcon,
  automation: WorkflowIcon,
  alert: BellRingIcon,
  help: BookOpenIcon,
  report: FileChartColumnIcon,
  onboarding: CableIcon,
}

/** Whether the person may make reports here. */
export function useMayReport() {
  const { org } = useAssistant()
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000 })
  return session.data?.organizations?.find((one) => one.uuid === org)?.capabilities?.reports?.create === true
}

/** Starts a suggestion's work, or goes on with it. */
export function useSuggestion() {
  const { start, continueHere } = useAssistant()
  return (item: Suggestion) => (item.resume && item.task.work ? continueHere(item.task.work) : start(item.task))
}

function Choices({ label, items }: { label: string; items: Suggestion[] }) {
  const choose = useSuggestion()
  return (
    <section aria-label={label} className="flex flex-col gap-2.5">
      <h4 className="skin-label text-meta font-medium text-muted-foreground">{label}</h4>
      {items.map((item) => {
        const ItemIcon = suggestionIcons[item.icon]
        return (
          <Button
            key={item.id}
            variant="outline"
            className="h-auto w-full rounded-box items-start justify-start gap-3 whitespace-normal p-3 text-left"
            onClick={() => choose(item)}
          >
            <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-foreground">
              <ItemIcon />
            </span>
            <span className="min-w-0">
              <span className="block text-body font-medium">{item.title}</span>
              <span className="mt-0.5 block text-meta font-normal text-muted-foreground">
                {item.description}
              </span>
            </span>
          </Button>
        )
      })}
    </section>
  )
}

/**
 * The Ask tab before anything is asked: the work the assistant can do on this page, the
 * guides' questions about it, then everything it can do anywhere.
 */
export function Suggestions({
  page,
  here,
  more,
  questions,
}: {
  page?: string
  here: Suggestion[]
  more: Suggestion[]
  questions: string[]
}) {
  const { start } = useAssistant()
  return (
    <div className="flex flex-col gap-7">
      <div className="flex flex-col gap-1.5">
        <h3 className="text-title">What can I help with?</h3>
        <p className="text-body text-muted-foreground">
          {page ? `Suggestions for ${page}. ` : ""}I draft changes for your review; nothing is
          saved, activated or sent without you.
        </p>
      </div>
      {here.length > 0 && <Choices label="Suggested here" items={here} />}
      {questions.length > 0 && (
        <section aria-label="Questions about this page" className="flex flex-col gap-1">
          <h4 className="skin-label mb-1.5 text-meta font-medium text-muted-foreground">Questions about this page</h4>
          {questions.map((question) => (
            <Button
              key={question}
              variant="ghost"
              className="h-auto w-full justify-start whitespace-normal py-2 text-left"
              onClick={() => start({ work: { kind: "general", label: "Using the portal" }, text: question })}
            >
              <MessageCircleQuestionIcon data-icon="inline-start" />
              {question}
            </Button>
          ))}
        </section>
      )}
      {more.length > 0 && (
        <Choices label={here.length ? "More the assistant can do" : "The assistant can"} items={more} />
      )}
    </div>
  )
}
