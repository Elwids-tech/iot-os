import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import type { ReportComponent, ReportPeriodUnit, ReportStarter, ReportSuggestion } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { SelectField } from "@iot-os/ui/components/form-fields"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { Stepper } from "@iot-os/ui/components/stepper"
import { Loader2Icon } from "lucide-react"
import { RequestError } from "../components/forms"
import { useDevices } from "../dashboards/panelData"
import { api } from "../lib/api"
import { DevicePicker } from "./DevicePicker"
import { PeriodField } from "./PeriodFields"
import { LIMITS, PERIODS, datesProblem, dayBefore, forPeriods, periodOf, periodsUntil, today, type Period } from "./model"
import { PageGlyph } from "./pages/PageGlyph"
import { editionKey, reportKey } from "./requests"

/** With the pages each begins with where the devices have something for them, as domain/reports/starters.go makes them. */
const STARTERS: { value: ReportStarter; title: string; about: string; unit: ReportPeriodUnit; pages: ReportComponent["component"][] }[] = [
  { value: "management", title: "Management review", about: "What was used and made against the period before, groups side by side, and what you ask for.", unit: "month", pages: ["figures", "comparison", "trend", "alerts", "actions", "about"] },
  { value: "maintenance", title: "Maintenance review", about: "How long machines ran and stood still, their alerts, and who does what next.", unit: "week", pages: ["alerts", "trend", "times", "actions", "about"] },
  { value: "limits", title: "Time within limits", about: "How long each device was over its limit, and when.", unit: "month", pages: ["times", "figures", "alerts", "about"] },
  { value: "empty", title: "Empty report", about: "Your devices and measures, and pages you add yourself.", unit: "month", pages: ["about"] },
]

/** The last one that is over. */
const lastOver = (unit: ReportPeriodUnit): Period => (unit === "dates" ? periodOf(unit, dayBefore(today())) : periodsUntil(unit, today(), 2)[1])

/** The purpose and period, the devices, then one question for each make with several readings that fit. */
export function NewReportDialog({ org, onClose, onCreated }: { org: string; onClose: () => void; onCreated: (report: string) => void }) {
  const cache = useQueryClient()
  const [step, setStep] = useState(0)
  const [starter, setStarter] = useState<ReportStarter>("management")
  const [unit, setUnit] = useState<ReportPeriodUnit>("month")
  const [period, setPeriod] = useState<Period>(() => lastOver("month"))
  const covers = (next: ReportPeriodUnit) => {
    setUnit(next)
    setPeriod(lastOver(next))
  }
  const [devices, setDevices] = useState<string[]>([])
  const [suggestion, setSuggestion] = useState<ReportSuggestion | null>(null)
  const [chosen, setChosen] = useState<Record<number, string>>({})
  const create = useMutation({
    mutationFn: (from: ReportSuggestion) => {
      const measures = from.definition.measures.map((measure) => ({
        ...measure,
        readings: measure.readings.map((reading) => {
          const asked = from.choices.findIndex((choice) => choice.measure === measure.id && choice.device_uuids.includes(reading.device_uuid))
          return { ...reading, parameter_uuid: chosen[asked] ?? reading.parameter_uuid }
        }),
      }))
      return api.createReport(org, { definition: { ...forPeriods(from.definition, unit), measures }, ...period })
    },
    onSuccess: ({ report, draft }) => {
      cache.setQueryData(reportKey(org, report.uuid), report)
      if (draft) cache.setQueryData(editionKey(org, report.uuid, draft.uuid), draft)
      void cache.invalidateQueries({ queryKey: ["reports", org] })
      onCreated(report.uuid)
    },
  })
  const suggest = useMutation({
    mutationFn: () => api.suggestReport(org, { starter, device_uuids: devices }),
    onSuccess: (found) => {
      setSuggestion(found)
      setChosen({})
      if (found.choices.length || found.left_out.length) setStep(2)
      else create.mutate(found)
    },
  })
  const busy = suggest.isPending || create.isPending
  const leftOut = useDevices(org, step === 2 ? (suggestion?.left_out ?? []) : [])
  const asks = suggestion?.choices.length ?? 0
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="flex max-h-[92dvh] flex-col sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>New report</DialogTitle>
          <DialogDescription>You can change all of it later.</DialogDescription>
        </DialogHeader>
        <Stepper steps={[{ label: "Purpose" }, { label: "Devices" }, { label: "Readings" }]} current={step + 1} onStep={busy ? undefined : (to) => to <= step && setStep(to - 1)} />
        <div className="-mx-1 flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-1 py-1">
          {step === 0 && (
            <>
              <RadioGroup
                aria-label="Start from"
                value={starter}
                className="grid gap-3 sm:grid-cols-2"
                onValueChange={(value) => {
                  const next = STARTERS.find((one) => one.value === value)!
                  setStarter(next.value)
                  covers(next.unit)
                }}
              >
                {STARTERS.map((one) => (
                  <ChoiceCard key={one.value} value={one.value} checked={starter === one.value} title={one.title} description={one.about}>
                    <span className="mt-1.5 grid grid-cols-6 gap-1.5">
                      {one.pages.map((component) => (
                        <PageGlyph key={component} component={component} className="w-full" />
                      ))}
                    </span>
                  </ChoiceCard>
                ))}
              </RadioGroup>
              <div className="grid gap-4 sm:grid-cols-2">
                <SelectField label="Each edition covers" value={unit} options={PERIODS} onChange={(value) => covers(value as ReportPeriodUnit)} />
                <PeriodField label="First period" unit={unit} value={period} onChange={setPeriod} />
              </div>
            </>
          )}
          {step === 1 && (
            <>
              <p className="text-body text-muted-foreground">
                Choose up to {LIMITS.devices} devices. Devices of one place start as one group. A main meter and the meters behind it count twice in one total: choose one or the other.
              </p>
              <DevicePicker org={org} value={devices} onChange={setDevices} />
            </>
          )}
          {step === 2 && suggestion && (
            <>
              {asks > 0 && <p className="text-body text-muted-foreground">Some devices have several readings that fit. Choose one for each make.</p>}
              {suggestion.choices.map((choice, i) => (
                <SelectField
                  key={i}
                  label={`${suggestion.definition.measures.find((measure) => measure.id === choice.measure)?.name ?? "Reading"} of ${choice.profile.name}`}
                  help={choice.device_uuids.length === 1 ? "1 device" : `${choice.device_uuids.length} devices`}
                  value={chosen[i] ?? choice.parameter_uuid}
                  options={choice.options.map((option) => ({ value: option.parameter_uuid, label: option.label }))}
                  onChange={(value) => setChosen({ ...chosen, [i]: value })}
                />
              ))}
              {suggestion.left_out.length > 0 && (
                <div className="rounded-box bg-sunken p-4 text-body">
                  <p className="font-semibold">{suggestion.left_out.length === 1 ? "One device is" : `${suggestion.left_out.length} devices are`} left out</p>
                  <p className="text-muted-foreground">
                    {suggestion.left_out.map((device) => leftOut(device)?.data?.name ?? "A device").join(", ")}: no number, counter or state that this report has room for. You can add a measure for
                    {suggestion.left_out.length === 1 ? " it" : " them"} later.
                  </p>
                </div>
              )}
            </>
          )}
          <RequestError error={suggest.error ?? create.error} />
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" disabled={busy} onClick={() => (step === 0 ? onClose() : setStep(step - 1))}>
            {step === 0 ? "Cancel" : "Back"}
          </Button>
          <Button
            type="button"
            disabled={busy || (step === 0 && unit === "dates" && datesProblem(period) !== null) || (step === 1 && (devices.length === 0 || devices.length > LIMITS.devices))}
            onClick={() => (step === 0 ? setStep(1) : step === 1 ? suggest.mutate() : create.mutate(suggestion!))}
          >
            {busy && <Loader2Icon data-icon="inline-start" className="animate-spin" aria-hidden />}
            {step === 0 ? "Next" : busy ? "Making it…" : "Make report"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
