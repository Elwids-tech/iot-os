import { useEffect, useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { ApiError, type OfflineSettings } from "@iot-os/api-client"
import { draftErrors, draftOf, settingsOf, type OfflineDraft } from "./model"

type Stored = { revision: number; settings: OfflineSettings }

/**
 * An edit of offline settings. A newer revision replaces the form only while nothing is
 * changed in it; a save over one somebody else made is refused, and `reload` takes theirs.
 */
export function useOfflineDraft(stored: Stored, save: (input: Stored) => Promise<Stored>, latest: () => Promise<Stored | undefined>) {
  const [base, setBase] = useState(stored)
  const [draft, change] = useState(() => draftOf(stored.settings))
  const [checked, setChecked] = useState(false)
  const dirty = JSON.stringify(draft) !== JSON.stringify(draftOf(base.settings))
  const take = (next: Stored) => {
    setBase(next)
    change(draftOf(next.settings))
    setChecked(false)
  }
  useEffect(() => {
    if (!dirty && stored.revision > base.revision) take(stored)
  }, [stored.revision, dirty])
  const saving = useMutation({
    mutationFn: (settings: OfflineSettings) => save({ revision: base.revision, settings }),
    onSuccess: take,
  })
  const errors = draftErrors(draft)
  return {
    draft,
    dirty,
    /** Said only once a save was tried. */
    errors: checked ? errors : {},
    error: saving.error,
    busy: saving.isPending,
    stale: saving.error instanceof ApiError && saving.error.status === 409,
    setDraft: (next: OfflineDraft) => change(next),
    submit: async () => {
      setChecked(true)
      if (Object.keys(errors).length) return false
      return saving.mutateAsync(settingsOf(draft)).then(
        () => true,
        () => false,
      )
    },
    reset: () => {
      saving.reset()
      take(base)
    },
    reload: async () => {
      const next = await latest()
      saving.reset()
      if (next) take(next)
    },
  }
}
