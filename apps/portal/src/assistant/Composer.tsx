import { useEffect, useRef, type ReactNode } from "react"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import {
  Attachment,
  AttachmentContent,
  AttachmentDescription,
  AttachmentGroup,
  AttachmentMedia,
  AttachmentTitle,
} from "@iot-os/ui/components/attachment"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { InputGroupAddon } from "@iot-os/ui/components/input-group"
import { useKeyboardOpen } from "@iot-os/ui/hooks/use-keyboard"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { cn } from "@iot-os/ui/lib/utils"
import { ArrowUpIcon, AtSignIcon, FileTextIcon, PaperclipIcon, SquareIcon, XIcon } from "lucide-react"
import { RequestError } from "../components/forms"
import { conversationCost, formatCost } from "./cost"
import { mayMention, tagsIn } from "./mentions"
import { MessageBox, type MessageBoxHandle } from "./MessageBox"
import { PageContextBar } from "./PageContextBar"
import { MENTION_LIMIT } from "./pageContext"
import { useAssistant } from "./session"
import { latestSubject, type WorkKind } from "./work"

const placeholders: Record<WorkKind, string> = {
  general: "Ask about the portal, or describe what you want set up…",
  onboarding: "What are you connecting?",
  profile: "Tell me about your device…",
  automation: "Describe a workflow or ask for a change…",
}

/** Something that goes with the next message, which the person can take away. */
function Chip({ children, label, onRemove }: { children: ReactNode; label: string; onRemove?: () => void }) {
  return (
    <Badge variant="secondary" className="h-auto min-h-6 max-w-full gap-1 py-0.5 pr-1">
      <span className="truncate">{children}</span>
      {onRemove && (
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="link-target size-4 rounded-sm"
          aria-label={`Leave out ${label}`}
          title={`Leave out ${label}`}
          onClick={onRemove}
        >
          <XIcon className="size-3" />
        </Button>
      )}
    </Badge>
  )
}

/** Where what a person writes goes. On a phone it stands in the welcome, and the message box has it in fewer words. */
export function PrivacyNote() {
  const { availability, readings } = useAssistant()
  return (
    <>
      Never paste credentials here. What you ask, with its files and drafts{readings && " and what it looks up"}, goes to{" "}
      {availability?.provider.label ?? "the AI provider"}.
    </>
  )
}

/** The message box: what the message is about, its files, and where it goes. */
export function Composer({ roomy = false }: { roomy?: boolean }) {
  const session = useAssistant()
  const phone = useIsMobile()
  // What is left above a phone's keyboard is for the conversation.
  const writing = useKeyboardOpen() && phone
  const { detail, draft, updateDraft, availability, about, attached, evidence, active, busy, uploading } = session
  const file = useRef<HTMLInputElement>(null)
  const box = useRef<MessageBoxHandle>(null)
  const latest = latestSubject(detail)
  const kind: WorkKind =
    about?.kind ?? (attached || evidence?.value.kind === "execution" ? "automation" : latest && latest.kind !== "dashboard" && latest.kind !== "report" ? latest.kind : "general")
  const enabled = availability?.enabled ?? false
  // With usage help switched off here, a message needs work that is not a question.
  const unavailable = enabled && kind === "general" && !evidence && !availability?.kinds.general
  // An automation's request is its draft and what it names; files are not read for it.
  const files = kind !== "automation"
  const chosen = detail?.sources.filter((source) => draft.sources.includes(source.id)) ?? []
  const mayTag = mayMention(tagsIn(draft.text, draft.mentions))
  const cost = conversationCost(detail?.runs)

  // Chosen work often brings an example to edit, so the message box takes over.
  const task = draft.work ? `${draft.work.kind}:${draft.work.uuid ?? ""}:${draft.text}` : ""
  const started = useRef("")
  useEffect(() => {
    const work = draft.work ? `${draft.work.kind}:${draft.work.uuid ?? ""}` : ""
    if (work && started.current !== work) box.current?.focus()
    started.current = work
  }, [task])

  const provider = availability?.provider.label ?? "the AI provider"
  return (
    <div className="flex flex-col gap-2">
      <RequestError error={session.error || session.connectionError || session.availabilityError} />
      {availability && !enabled && (
        <Alert>
          <AlertTitle>Assistant unavailable</AlertTitle>
          <AlertDescription>
            You can still read your conversations, review saved proposals and do every step yourself. The guides work too.
          </AlertDescription>
        </Alert>
      )}
      {unavailable && (
        <p className="text-meta text-muted-foreground">
          Usage questions are switched off on this server. Choose a task to start, or read the guides.
        </p>
      )}
      {!!detail?.sources.length && files && (
        <details>
          <summary className="cursor-pointer text-meta text-muted-foreground">
            Files · {draft.sources.length} selected for the next message
          </summary>
          <AttachmentGroup className="mt-2 max-h-36 overflow-auto">
            {detail.sources.map((source) => {
              const selected = draft.sources.includes(source.id)
              return (
                <Attachment key={source.id} state="done" size="sm">
                  <AttachmentMedia variant="icon">
                    <FileTextIcon />
                  </AttachmentMedia>
                  <AttachmentContent>
                    <AttachmentTitle>{source.name}</AttachmentTitle>
                    <AttachmentDescription>
                      {source.pages ? `${source.pages} pages · ` : ""}
                      {Math.ceil(source.size / 1024)} KB
                    </AttachmentDescription>
                  </AttachmentContent>
                  <Button
                    size="sm"
                    variant={selected ? "secondary" : "ghost"}
                    aria-pressed={selected}
                    disabled={busy}
                    onClick={() =>
                      updateDraft({
                        sources: selected
                          ? draft.sources.filter((id) => id !== source.id)
                          : [...draft.sources, source.id].slice(0, 5),
                      })
                    }
                  >
                    {selected ? "Selected" : "Select"}
                  </Button>
                </Attachment>
              )
            })}
          </AttachmentGroup>
        </details>
      )}
      <input
        ref={file}
        type="file"
        multiple
        className="sr-only"
        aria-label="Attach documentation"
        tabIndex={-1}
        accept=".pdf,.png,.jpg,.jpeg,.webp,.txt,.md,.json,.csv"
        onChange={(event) => {
          void session.upload([...(event.target.files ?? [])])
          event.target.value = ""
        }}
        disabled={busy || uploading || active || !enabled || !files}
      />
      <form
        onSubmit={(event) => {
          event.preventDefault()
          void session.send()
        }}
        className="flex flex-col gap-1"
      >
        <PageContextBar />
        <MessageBox
          ref={box}
          placeholder={
            evidence
              ? "Ask why a step, action or reading came out this way…"
              : phone && kind === "general"
                ? "Ask, or type @ to name something…"
                : kind === "general" && session.readings
                ? "Ask what is going on, or describe what you want set up. Type @ to name something…"
                : placeholders[kind]
          }
          rows={phone ? 1 : roomy ? 3 : 2}
          onSend={() => {
            if (!unavailable) void session.send()
          }}
        >
          <InputGroupAddon align="block-end" className="items-end">
            <Button
              type="button"
              variant="outline"
              size="icon-sm"
              aria-label="Attach files"
              title={files ? "PDF, images or text, 10 MiB each" : "Automations use the draft and what it names, not files"}
              disabled={busy || uploading || active || !enabled || !files || unavailable}
              onClick={() => file.current?.click()}
            >
              <PaperclipIcon />
            </Button>
            <Button
              type="button"
              variant="outline"
              size="icon-sm"
              aria-label="Name a device, an automation or anything else"
              title={mayTag ? "Name a device, an automation or anything else (@)" : `At most ${MENTION_LIMIT} with one message`}
              disabled={!enabled || !mayTag}
              onClick={() => box.current?.mention()}
            >
              <AtSignIcon />
            </Button>
            <div className={cn("mr-auto flex min-w-0 flex-1 flex-wrap items-center gap-1.5 self-center text-meta font-normal")}>
              {attached && (
                <Chip label="the open draft" onRemove={session.dropAttached}>
                  Draft of {attached.name || "the automation"}
                </Chip>
              )}
              {about && (
                <Chip label={about.label} onRemove={session.dropAbout}>
                  {about.label}
                </Chip>
              )}
              {evidence && (
                <Chip label={evidence.label} onRemove={session.dropEvidence}>
                  {evidence.label}
                </Chip>
              )}
              {chosen.map((source) => (
                <Chip
                  key={source.id}
                  label={source.name}
                  onRemove={() => updateDraft({ sources: draft.sources.filter((id) => id !== source.id) })}
                >
                  {source.name}
                </Chip>
              ))}
              {uploading && <span>Uploading…</span>}
            </div>
            {active && (
              <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void session.stop()}>
                <SquareIcon data-icon="inline-start" />
                Stop
              </Button>
            )}
            {(!active || draft.text.trim()) && (
              <Button
                size="icon-sm"
                aria-label="Send message"
                disabled={!enabled || unavailable || uploading || !draft.text.trim()}
              >
                <ArrowUpIcon />
              </Button>
            )}
          </InputGroupAddon>
        </MessageBox>
      </form>
      {!writing && (
        <p className="text-meta text-muted-foreground">
          {phone ? <>What you send{session.readings && " and it looks up"} goes to {provider}. Never paste credentials here.</> : <PrivacyNote />}
          {cost > 0 && <span className="tabular-nums"> · About {formatCost(cost)} so far</span>}
        </p>
      )}
    </div>
  )
}
