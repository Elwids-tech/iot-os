import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import type { DeviceProfileParameter } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Input } from "@iot-os/ui/components/input"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { alerting, keepKeys, rangeText } from "./convert"
import { MAX_RANGES, definitionOf, rowsError, summaryOf, type Row } from "./model"
import { SETS_KEY, useForgetThresholds } from "./ThresholdForm"

type Scope = "profile" | "device"

/**
 * Turns what a panel draws into the reading's thresholds (spec 048, story 7): for every
 * device of the profile or this one, saved at once, alerting nobody.
 */
export function UseForReading({
  org,
  profile,
  parameter,
  device,
  kind,
  drawn,
  replaces,
  onUsed,
}: {
  org: string
  profile: { uuid: string; name: string }
  parameter: DeviceProfileParameter
  device: { uuid: string; name: string }
  kind: "numeric" | "values"
  /** The panel's ranges or states as rows. */
  drawn: () => Row[]
  /** The reading already has thresholds here. */
  replaces: boolean
  /** Saved. `follows` says whether this device now reads what was drawn. */
  onUsed: (follows: boolean) => void
}) {
  const [open, setOpen] = useState(false)

  return (
    <>
      <Button type="button" size="sm" variant="outline" onClick={() => setOpen(true)}>
        {replaces ? "Replace the reading’s thresholds" : "Use for this reading"}
      </Button>
      {open && (
        <UseDialog
          org={org}
          profile={profile}
          parameter={parameter}
          device={device}
          kind={kind}
          initial={drawn()}
          onUsed={onUsed}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  )
}

function UseDialog({
  org,
  profile,
  parameter,
  device,
  kind,
  initial,
  onUsed,
  onClose,
}: {
  org: string
  profile: { uuid: string; name: string }
  parameter: DeviceProfileParameter
  device: { uuid: string; name: string }
  kind: "numeric" | "values"
  initial: Row[]
  onUsed: (follows: boolean) => void
  onClose: () => void
}) {
  const [scope, setScope] = useState<Scope>()
  const [rows, setRows] = useState(initial)
  const [problem, setProblem] = useState<string | null>(null)
  const forget = useForgetThresholds(org)
  const sets = useQuery({
    queryKey: [SETS_KEY, org, "profile", profile.uuid],
    queryFn: () => api.thresholds(org, { profile: profile.uuid }),
  })
  const of = sets.data?.filter((set) => set.parameter_uuid === parameter.uuid)
  const shared = of?.find((set) => !set.device_uuid)
  const own = of?.find((set) => set.device_uuid === device.uuid)
  const stored = scope === "device" ? own : scope === "profile" ? shared : undefined
  const stops = alerting(stored?.definition)
  // A device's own values win over the profile's, so it would not read what was drawn.
  const keepsOwn = scope === "profile" && Boolean(own)
  const named = rows.map((row, index) => ({ row, where: kind === "values" ? row.value! : rangeText(rows, index, parameter.unit) }))
  // A number's ranges read from the highest down, as the table that sets them does.
  const listed = kind === "values" ? named : named.reverse()

  const save = useMutation({
    mutationFn: () => {
      // A new override takes who is told from the profile's set.
      const from = stored ?? (scope === "device" ? shared : undefined)
      return api.saveThresholds(org, {
        profile: profile.uuid,
        parameter: parameter.uuid,
        ...(scope === "device" ? { device: device.uuid } : {}),
        revision: stored?.revision ?? 0,
        definition: definitionOf(kind, keepKeys(kind, rows, stored?.definition), from?.definition),
        recipients: from?.recipients.map((person) => person.user_id) ?? [],
        notify_on_clear: from?.notify_on_clear ?? true,
      })
    },
    onSuccess: async () => {
      await forget()
      toast.success(scope === "device" ? `Saved for ${device.name}.` : `Saved to ${profile.name}.`)
      onUsed(!keepsOwn)
      onClose()
    },
  })

  return (
    <Dialog open onOpenChange={(next) => !next && !save.isPending && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Use these for {parameter.label}</DialogTitle>
          <DialogDescription>Other panels of this reading can then follow them.</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            // The panel editor is in the same React tree as this dialog.
            event.stopPropagation()
            const error = rowsError(kind, rows) ?? (kind === "numeric" && rows.length > MAX_RANGES ? `A reading takes up to ${MAX_RANGES - 1} thresholds.` : null)
            setProblem(error)
            if (!error) save.mutate()
          }}
        >
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-2 font-medium">Which devices?</legend>
            <RadioGroup value={scope ?? ""} onValueChange={(value) => setScope(value as Scope)}>
              <ChoiceCard value="profile" title={`All devices that use ${profile.name}`} description="Set on the device profile" />
              <ChoiceCard value="device" title={`Only ${device.name}`} description="Set on this device" />
            </RadioGroup>
          </fieldset>
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-2 font-medium">Names</legend>
            {listed.map(({ row, where }) => (
              <div key={row.id} className="flex items-center gap-2">
                <ColorMark color={bandColor(row.color ?? LEVEL_COLORS[row.level])} />
                <Input
                  aria-label={`Name of ${where}`}
                  className="min-w-0 flex-1"
                  value={row.label}
                  maxLength={80}
                  onChange={(event) => {
                    setRows(rows.map((other) => (other.id === row.id ? { ...other, label: event.target.value } : other)))
                    setProblem(null)
                  }}
                />
                <span className="w-32 shrink-0 text-right text-meta text-muted-foreground tabular-nums">{where}</span>
              </div>
            ))}
          </fieldset>
          {stored && (
            <Alert>
              <AlertDescription>
                This replaces what is set now: {summaryOf(stored.definition, stored.unit)}.
                {stops.length > 0 && ` Alerting stops for ${stops.join(", ")}.`}
              </AlertDescription>
            </Alert>
          )}
          {keepsOwn && (
            <Alert>
              <AlertDescription>{device.name} keeps its own values, so this panel keeps its own colours.</AlertDescription>
            </Alert>
          )}
          {problem && (
            <p role="alert" className="text-meta text-destructive">
              {problem}
            </p>
          )}
          <RequestError error={sets.error ?? save.error} />
          <p className="text-meta">
            This saves to the reading now, even if you then leave the dashboard unsaved. Nobody is alerted.
          </p>
          <DialogFooter className="sm:items-center">
            {!scope && <span className="mr-auto text-meta text-muted-foreground">Choose which devices to continue</span>}
            <Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={!scope || !sets.data || save.isPending}>
              {save.isPending ? "Saving…" : "Use for this reading"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
