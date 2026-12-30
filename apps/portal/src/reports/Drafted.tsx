import { useState, type ReactNode } from "react"
import type { ReportText } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RequestError } from "../components/forms"
import { questionsIn } from "./model"

/** What an AI set waits for the person: it stays marked until they confirm or change it (FR-027). */
export function FromAi({ children, what, onConfirm }: { children: ReactNode; what: string; onConfirm: () => void }) {
  return (
    <>
      {children}{" "}
      <Button variant="link" size="sm" className="h-auto p-0" aria-label={`Confirm ${what}`} onClick={onConfirm}>
        Confirm
      </Button>
    </>
  )
}

/**
 * Who wrote a text that is not the person's own, and what it waits for before it can be issued:
 * questions to answer, and numbers that match no figure of the report.
 */
export function TextNotes({ text, saved, onConfirm }: { text: ReportText | null; saved: ReportText | null | undefined; onConfirm: (number: string) => Promise<unknown> }) {
  const [sending, setSending] = useState<string | null>(null)
  const [error, setError] = useState<unknown>(null)
  if (!text) return null
  const drafted = text.by === "agent" ? "Drafted by an AI agent." : text.by === "assistant" ? "Drafted by the assistant." : null
  const questions = questionsIn(text.text)
  // The platform looked at the text as it was saved. A changed text is the person's.
  const numbers = drafted && saved?.text === text.text ? saved.unmatched.filter((one) => one.confirmed_by === null) : []
  if (!drafted && !questions.length) return null
  return (
    <div className="-mt-2 flex flex-col gap-2 text-body">
      {drafted && <p className="text-muted-foreground">{drafted}</p>}
      {questions.length > 0 && (
        <Waiting title={questions.length === 1 ? "Answer this in the text, without the brackets" : "Answer these in the text, without the brackets"}>
          {questions.map((question) => (
            <li key={question} className="px-3 py-2 wrap-anywhere">
              {question}
            </li>
          ))}
        </Waiting>
      )}
      {numbers.length > 0 && (
        <Waiting title="Not a figure of this report. Confirm what you know is right, or change the text.">
          {numbers.map((one) => (
            <li key={one.text} className="flex items-center justify-between gap-3 px-3 py-1.5">
              <span className="min-w-0 font-medium wrap-anywhere">{one.text}</span>
              <Button
                variant="outline"
                size="sm"
                aria-label={`Confirm ${one.text}`}
                disabled={sending !== null}
                onClick={() => {
                  setSending(one.text)
                  setError(null)
                  onConfirm(one.text)
                    .catch(setError)
                    .finally(() => setSending(null))
                }}
              >
                {sending === one.text ? "Confirming…" : "Confirm"}
              </Button>
            </li>
          ))}
        </Waiting>
      )}
      <RequestError error={error} />
    </div>
  )
}

const Waiting = ({ title, children }: { title: string; children: ReactNode }) => (
  <div role="group" aria-label={title} className="rounded-box border border-warning/40 bg-warning/5">
    <p className="px-3 pt-2">{title}</p>
    <ul className="flex flex-col divide-y">{children}</ul>
  </div>
)
