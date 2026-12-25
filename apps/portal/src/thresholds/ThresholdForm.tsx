import { useEffect, useState, type ReactNode } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import type { ThresholdSet } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { THRESHOLDS_KEY } from "../dashboards/thresholds"
import { definitionOf, rowsError, rowsOf, stateOptions, thresholdKind, type Reading } from "./model"
import { ThresholdEditor } from "./ThresholdEditor"

/** The key of the sets a page lists, so a save anywhere refreshes them. */
export const SETS_KEY = "thresholds"

export function useForgetThresholds(org: string) {
  const cache = useQueryClient()
  return () =>
    Promise.all([
      cache.invalidateQueries({ queryKey: [SETS_KEY, org] }),
      cache.invalidateQueries({ queryKey: [THRESHOLDS_KEY, org] }),
    ])
}

/**
 * One reading's thresholds, for a profile or for one device of it. Give it a `key` of
 * the set and its revision, so it starts again when the stored set changes.
 */
export function ThresholdForm({
  org,
  profile,
  parameter,
  device,
  stored,
  inherited,
  canManage,
  actions,
  onDirty,
  onSaved,
  onCancel,
}: {
  org: string
  profile: string
  parameter: Reading
  /** Given to set one device's own values. */
  device?: string
  /** The set being edited; absent when there is none yet. */
  stored?: ThresholdSet
  /** The profile's set a new override starts from. */
  inherited?: ThresholdSet
  canManage: boolean
  /** Shown beside Save: removing the set, for instance. */
  actions?: ReactNode
  onDirty?: (dirty: boolean) => void
  onSaved?: () => void
  onCancel?: () => void
}) {
  const kind = thresholdKind(parameter)
  const from = stored ?? inherited
  const options = kind === "values" ? stateOptions(parameter) : []
  const [initial] = useState(() => (kind && kind !== "counter" ? rowsOf(kind, from?.definition, options) : []))
  const [rows, setRows] = useState(initial)
  const [problem, setProblem] = useState<string | null>(null)
  const forget = useForgetThresholds(org)
  const dirty = JSON.stringify(rows) !== JSON.stringify(initial)
  useEffect(() => {
    onDirty?.(dirty)
    return () => onDirty?.(false)
  }, [dirty, onDirty])
  const save = useMutation({
    mutationFn: () =>
      api.saveThresholds(org, {
        profile,
        parameter: parameter.uuid,
        ...(device ? { device } : {}),
        revision: stored?.revision ?? 0,
        definition: definitionOf(kind!, rows, from?.definition),
        recipients: from?.recipients.map((person) => person.user_id) ?? [],
        notify_on_clear: from?.notify_on_clear ?? true,
      }),
    onSuccess: async () => {
      await forget()
      onSaved?.()
    },
  })
  if (!kind || kind === "counter") return null

  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(event) => {
        event.preventDefault()
        const error = rowsError(kind, rows)
        setProblem(error)
        if (!error) save.mutate()
      }}
    >
      <ThresholdEditor
        kind={kind}
        unit={parameter.unit}
        rows={rows}
        stateNames={Object.fromEntries(options.map((option) => [option.value, option.label]))}
        disabled={!canManage || save.isPending}
        onChange={(next) => {
          setRows(next)
          setProblem(null)
        }}
      />
      {problem && (
        <p role="alert" className="text-meta text-destructive">
          {problem}
        </p>
      )}
      <RequestError error={save.error} />
      {canManage ? (
        <div className="flex flex-wrap items-center gap-2 border-t pt-3">
          {/* A new set, or a new override, can be saved as it stands. */}
          <Button type="submit" size="sm" disabled={save.isPending || (Boolean(stored) && !dirty && !stored?.unit_changed)}>
            {save.isPending ? "Saving…" : "Save thresholds"}
          </Button>
          {(onCancel || dirty) && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={save.isPending}
              onClick={() => {
                setRows(initial)
                setProblem(null)
                save.reset()
                onCancel?.()
              }}
            >
              Cancel
            </Button>
          )}
          {actions}
          <span className="ml-auto text-meta text-muted-foreground">Takes effect when saved. No publish needed.</span>
        </div>
      ) : (
        <p className="border-t pt-3 text-meta text-muted-foreground">You can see these thresholds but not change them.</p>
      )}
    </form>
  )
}
