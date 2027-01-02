import type { ReportContent, ReportPage, ReportPageTexts, ReportReference, ReportText } from "@iot-os/api-client"
import { TextareaField } from "@iot-os/ui/components/form-fields"
import { cn } from "@iot-os/ui/lib/utils"
import { TextNotes } from "./Drafted"
import { LIMITS, periodLabel } from "./model"

const text = (words: string): ReportText | null => (words ? { text: words, by: "person", based_on: null, unmatched: [] } : null)

/** What stood here for the period before, to read while writing. It is in no document. */
export function LastTime({ from, text }: { from: ReportReference | null; text: string | null | undefined }) {
  if (!from || !text) return null
  return (
    <div className="-mt-2 rounded-box bg-sunken px-3 py-2 text-body">
      <p className="text-meta text-muted-foreground">For {periodLabel(from)} it said</p>
      <p className="whitespace-pre-line wrap-anywhere">{text}</p>
    </div>
  )
}

/** The words of a page, written under it: its message and what explains it. */
export function PageWords({
  page,
  texts,
  saved,
  content,
  before,
  onTexts,
  onNumber,
  error,
  className,
}: {
  page: ReportPage
  texts: ReportPageTexts | undefined
  /** The page's texts as the platform has them, with the numbers it does not know. */
  saved: ReportPageTexts | undefined
  content: ReportContent | null
  /** What was written for the period before. */
  before: ReportReference | null
  onTexts: (texts: ReportPageTexts) => void
  onNumber: (number: string) => Promise<unknown>
  error: (field: string) => string | undefined
  className?: string
}) {
  const said = texts ?? { message: null, body: null }
  const written = content?.pages.find((one) => one.id === page.id)
  const last = before?.texts[page.id]
  const isText = page.component === "text"
  return (
    <section aria-label="Words" className={cn("grid items-start gap-4 @3xl:grid-cols-2", isText && "@3xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]", className)}>
      <div data-words="message" className="flex min-w-0 flex-col gap-4">
        <TextareaField
          label="Message"
          rows={2}
          maxLength={LIMITS.message}
          value={said.message?.text ?? ""}
          placeholder={written?.message?.by === "platform" ? written.message.text : "What the reader should take from this page"}
          help={said.message ? "Empty it to use the platform's own sentence." : "Left empty, the platform writes it from the figures."}
          error={error("message")}
          // One sentence: a new line would not be shown.
          onChange={(event) => onTexts({ ...said, message: text(event.target.value.replace(/\n/g, " ")) })}
        />
        <TextNotes text={said.message} saved={saved?.message} onConfirm={onNumber} />
        <LastTime from={before} text={last?.message} />
      </div>
      <div data-words="body" className="flex min-w-0 flex-col gap-4">
        <TextareaField
          label={isText ? "Text" : "Explanation"}
          optional={!isText}
          rows={isText ? 7 : 3}
          maxLength={LIMITS.body}
          value={said.body?.text ?? ""}
          placeholder={written?.body?.by === "platform" ? written.body.text : "Why it happened, and what was done"}
          error={error("body")}
          onChange={(event) => onTexts({ ...said, body: text(event.target.value) })}
        />
        <TextNotes text={said.body} saved={saved?.body} onConfirm={onNumber} />
        <LastTime from={before} text={last?.body} />
      </div>
    </section>
  )
}
