import { useCallback, useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { ApiError, type EditableReport, type ReportDefinition, type ReportOpenEdition, type ReportSaved, type ReportTexts } from "@iot-os/api-client"
import { api } from "../lib/api"
import { useUnsaved } from "../lib/unsaved"
import { textsToSend, type Period } from "./model"
import { editionKey, reportKey } from "./requests"

export type DraftForm = Period & { definition: ReportDefinition; texts: ReportTexts }

/** How long the person has to stop before a change is saved. */
const PAUSE = 900
const RETRY = 10_000
export const UNSAVED = "Your last changes could not be saved. Look at the message on the page first."

/** Nothing reached the server, or it could not answer: the same save can work a little later. */
const passing = (error: unknown) => error instanceof ApiError && (error.status === 0 || error.status === 429 || error.status >= 500)

/**
 * The draft as it is edited, saved by itself (FR-002). One save runs at a time, each names the
 * revision the last one gave. A refusal keeps what was typed and is not sent again until
 * something changes; a save made elsewhere stops saving until the person loads it.
 */
export function useDraft(org: string, report: EditableReport, draft: ReportOpenEdition) {
  const cache = useQueryClient()
  const [form, setForm] = useState<DraftForm>(() => ({ definition: report.definition, starts_on: draft.starts_on, ends_on: draft.ends_on, texts: draft.texts }))
  const [saved, setSaved] = useState(() => JSON.stringify(form))
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  const state = useRef({ form, saved, revision: report.revision, refused: null as string | null, conflict: false })
  state.current.form = form
  const running = useRef<Promise<unknown> | null>(null)

  /** The next save goes on from the answer, and the page shows it. */
  const took = useCallback(
    async (answer: ReportSaved) => {
      state.current.revision = answer.report.revision
      // An answer that was on its way is older than this one.
      await cache.cancelQueries({ queryKey: editionKey(org, report.uuid, draft.uuid) })
      if (answer.draft) cache.setQueryData(editionKey(org, report.uuid, draft.uuid), answer.draft)
      cache.setQueryData(reportKey(org, report.uuid), answer.report)
      void cache.invalidateQueries({ queryKey: ["reports", org] })
    },
    [org, report.uuid, draft.uuid, cache],
  )

  const save = useCallback(async (): Promise<boolean | "changed"> => {
    while (running.current) await running.current
    const now = state.current
    const sending = now.form
    const sent = JSON.stringify(sending)
    if (sent === now.saved) return true
    if (now.conflict) return false
    const job = (async () => {
      setBusy(true)
      try {
        const answer = await api.saveReport(org, report.uuid, {
          revision: now.revision,
          definition: sending.definition,
          edition_uuid: draft.uuid,
          starts_on: sending.starts_on,
          ends_on: sending.ends_on,
          texts: textsToSend(sending.texts, sending.definition),
        })
        now.saved = sent
        now.refused = null
        setSaved(sent)
        setError(null)
        await took(answer)
        return JSON.stringify(now.form) === sent ? true : ("changed" as const)
      } catch (reason) {
        if (reason instanceof ApiError && reason.status === 409) now.conflict = true
        if (!passing(reason)) now.refused = sent
        setError(reason)
        return false
      } finally {
        setBusy(false)
      }
    })()
    running.current = job
    const result = await job
    running.current = null
    return result
  }, [org, report.uuid, draft.uuid, took])

  /** For what works on the saved draft: its PDF, full screen and issuing. */
  const settle = async () => {
    for (let i = 0; i < 5; i++) {
      const done = await save()
      if (done !== "changed") return done
    }
    return false
  }

  /** A change with a request of its own, such as going back to a version: what is typed is saved first. */
  const apply = async (request: (revision: number) => Promise<ReportSaved>) => {
    if (!(await settle())) throw new Error(UNSAVED)
    const job = request(state.current.revision).then(async (answer) => {
      await took(answer)
      return answer
    })
    running.current = job.catch(() => null)
    try {
      return await job
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 409) {
        state.current.conflict = true
        setError(reason)
      }
      throw reason
    } finally {
      running.current = null
    }
  }

  const text = JSON.stringify(form)
  const dirty = text !== saved
  useEffect(() => {
    if (!dirty || busy || state.current.conflict || state.current.refused === text) return
    const timer = window.setTimeout(() => void save(), error && passing(error) ? RETRY : PAUSE)
    return () => window.clearTimeout(timer)
  }, [text, dirty, busy, error, save])

  // Leaving within the pause saves; only what cannot be saved is asked about.
  const stuck = dirty && Boolean(error)
  useUnsaved(stuck, save)
  useEffect(() => () => void save(), [save])
  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [dirty])

  /** Nothing more is saved: the report is gone. */
  const discard = () => {
    state.current.conflict = true
    setSaved(JSON.stringify(state.current.form))
    state.current.saved = JSON.stringify(state.current.form)
  }

  return { form, setForm, save, settle, apply, discard, dirty, busy, error, conflict: state.current.conflict, revision: () => state.current.revision }
}

export type Draft = ReturnType<typeof useDraft>

/** What the API said of each field, by its path from the definition or the texts. */
export function refusals(error: unknown): Record<string, string> {
  const errors = error instanceof ApiError && error.status === 422 ? (error.payload as { errors?: Record<string, string[]> } | null)?.errors : null
  return Object.fromEntries(Object.entries(errors ?? {}).map(([field, messages]) => [field.replace(/^definition\./, ""), messages.join(" ")]))
}
