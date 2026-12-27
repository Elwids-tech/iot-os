import { useEffect, useState } from "react"

/**
 * A search box's text over a search kept in the address. The box holds what is typed,
 * writes it to the address once typing pauses, and follows the address when something
 * else changes it (Clear filters, Back, a link).
 */
export function useSearchDraft(applied: string, apply: (search: string) => void) {
  const [draft, setDraft] = useState(applied)
  const [written, setWritten] = useState(applied)
  const [seen, setSeen] = useState(applied)
  if (applied !== seen) {
    setSeen(applied)
    if (applied !== written) {
      setDraft(applied)
      setWritten(applied)
    }
  }

  useEffect(() => {
    const search = draft.trim()
    if (search === written) return
    const timer = window.setTimeout(() => {
      setWritten(search)
      apply(search)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [draft])

  return [draft, setDraft] as const
}
