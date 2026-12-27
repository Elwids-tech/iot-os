import { useEffect, useRef, useState } from "react"

/**
 * What a person is choosing on a control, apart from what the device reports. Nothing is
 * taken until `commit`; a live control, inside a form that saves on its own, hands over
 * every change. An error `onSet` throws is kept as words, with the draft, to try again.
 */
export function useControlDraft({
  text,
  live = false,
  inert = false,
  error: given = "",
  onSet,
  onDirty,
}: {
  /** The value now, as it is typed; empty when there is none. */
  text: string
  live?: boolean
  /** Nothing can be set at the moment; a draft is kept. */
  inert?: boolean
  /** What a form that keeps the value says is wrong with it. */
  error?: string
  onSet?: (text: string) => void | Promise<void>
  /** A draft that is not sent yet began, or ended. */
  onDirty?: (dirty: boolean) => void
}) {
  const [draft, setDraft] = useState<string | null>(null)
  const [error, setError] = useState("")
  const [sending, setSending] = useState<string | null>(null)
  const lock = useRef(false)
  const dirty = !live && draft !== null
  const report = useRef(onDirty)
  useEffect(() => {
    report.current = onDirty
  })
  useEffect(() => {
    if (!dirty) return
    report.current?.(true)
    return () => report.current?.(false)
  }, [dirty])

  const words = (reason: unknown) => (reason instanceof Error ? reason.message : "Could not send this change.")
  function discard() {
    setDraft(null)
    setError("")
  }
  function handOver(next: string) {
    try {
      void Promise.resolve(onSet?.(next)).catch((reason) => setError(words(reason)))
    } catch (reason) {
      setError(words(reason))
    }
  }
  /** Typing: the text stays as it is typed, "21." included, until the field is left. */
  function edit(next: string) {
    setDraft(next)
    setError("")
    if (live) handOver(next)
  }
  /** A whole value, from a button, a bar or a swatch. */
  function pick(next: string) {
    setDraft(live ? null : next)
    setError("")
    if (live) handOver(next)
  }
  /** Whether it was taken. */
  async function commit(next: string = draft ?? text): Promise<boolean> {
    if (inert || lock.current) return false
    if (live) {
      pick(next)
      return true
    }
    lock.current = true
    setSending(next)
    setError("")
    try {
      await onSet?.(next)
      setDraft(null)
      return true
    } catch (reason) {
      setError(words(reason))
      return false
    } finally {
      lock.current = false
      setSending(null)
    }
  }
  return {
    draft,
    /** The text to show: the choice, and once it is handed over the reported value again, never a change nobody confirmed. */
    shown: sending === null ? (draft ?? text) : text,
    dirty,
    error: error || given,
    /** The choice being handed over, until that is done. */
    sending,
    blocked: inert || sending !== null,
    edit,
    pick,
    commit,
    discard,
  }
}

export type ControlDraft = ReturnType<typeof useControlDraft>
