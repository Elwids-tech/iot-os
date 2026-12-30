import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "react-router-dom"
import type { EditableReport, Report, ReportEdition, ReportSaved } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Loader2Icon } from "lucide-react"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { PeriodField } from "./PeriodFields"
import { datesProblem, periodLabel, periodOf, periodsUntil, reportsPath, today, type Period } from "./model"
import { editionKey, reportKey } from "./requests"

/** Makes a draft, of another period or of a new version, and opens it. */
export function useNewDraft<V>(org: string, report: string, make: (value: V) => Promise<ReportSaved>) {
  const cache = useQueryClient()
  const navigate = useNavigate()
  return useMutation({
    mutationFn: make,
    onSuccess: (answer) => {
      cache.setQueryData(reportKey(org, report), answer.report)
      void cache.invalidateQueries({ queryKey: ["reports", org] })
      if (!answer.draft) return
      cache.setQueryData(editionKey(org, report, answer.draft.uuid), answer.draft)
      navigate(reportsPath(org, report, answer.draft.uuid))
    },
  })
}

/** Another period than the next one: an earlier one that was left out, or chosen dates. */
export function PrepareDialog({ org, report, onClose }: { org: string; report: EditableReport; onClose: () => void }) {
  const { unit } = report.definition.period
  const zone = report.editions[0]?.timezone
  const taken = (period: Period) => report.editions.some((one) => one.starts_on === period.starts_on && one.ends_on === period.ends_on)
  const [period, setPeriod] = useState<Period>(() => {
    if (report.next_period) return { starts_on: report.next_period.starts_on, ends_on: report.next_period.ends_on }
    return unit === "dates" ? periodOf(unit, today(zone)) : (periodsUntil(unit, today(zone), 26).find((one) => !taken(one)) ?? periodOf(unit, today(zone)))
  })
  const prepare = useNewDraft(org, report.uuid, (value: Period) => api.prepareReportEdition(org, report.uuid, value))
  const problem = taken(period) ? `This report already has an edition for ${periodLabel(period)}.` : undefined
  return (
    <Dialog open onOpenChange={(open) => !open && !prepare.isPending && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Prepare another period</DialogTitle>
          <DialogDescription>The same pages with new figures, and the actions still open from the edition before it. You write the rest again.</DialogDescription>
        </DialogHeader>
        <PeriodField label="Period" unit={unit} value={period} zone={zone} error={problem} onChange={setPeriod} />
        <RequestError error={prepare.error} />
        <DialogFooter>
          <Button variant="outline" disabled={prepare.isPending} onClick={onClose}>
            Cancel
          </Button>
          <Button disabled={prepare.isPending || Boolean(problem) || (unit === "dates" && datesProblem(period, today(zone)) !== null)} onClick={() => prepare.mutate(period, { onSuccess: onClose })}>
            {prepare.isPending && <Loader2Icon data-icon="inline-start" className="animate-spin" aria-hidden />}
            {prepare.isPending ? "Preparing…" : "Prepare"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Whether a correction of the edition can be started: it is the version that counts, with no draft of the next. */
export const mayCorrect = (report: Report, edition: ReportEdition) =>
  report.abilities.edit && edition.state === "issued" && !edition.replaced && !report.editions.some((one) => one.state === "draft" && one.starts_on === edition.starts_on && one.ends_on === edition.ends_on)
