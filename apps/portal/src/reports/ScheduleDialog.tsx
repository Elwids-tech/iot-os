import { useState } from "react"
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { Report, ReportMeeting, ReportPeriodUnit, ReportSchedule, ReportScheduleInput } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { SelectField, TextField } from "@iot-os/ui/components/form-fields"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { CirclePauseIcon } from "lucide-react"
import { RequestError, fieldError } from "../components/forms"
import { api } from "../lib/api"
import { momentIn, periodLabel, scheduleDays } from "./model"
import { recipientsKey, reportKey, useReport } from "./requests"

const WEEKS = ["first", "second", "third", "fourth", "last"] as const
const WEEKDAYS = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"] as const
const capital = (word: string) => word[0].toUpperCase() + word.slice(1)

/** When the drafts of a report are prepared by themselves (FR-040). */
export function ScheduleDialog({ org, report, onClose }: { org: string; report: Pick<Report, "uuid" | "title">; onClose: () => void }) {
  const opened = useReport(org, report.uuid)
  const schedule = useQuery({ queryKey: ["report-schedule", org, report.uuid], queryFn: () => api.reportSchedule(org, report.uuid), staleTime: 0, gcTime: 0 })
  const unit = opened.data?.definition?.period.unit
  const error = opened.error ?? schedule.error
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Schedule {report.title}</DialogTitle>
          <DialogDescription>Drafts are prepared by themselves. You review and issue them, or have them sent without review.</DialogDescription>
        </DialogHeader>
        {error ? (
          <RequestError error={error}>
            <Button variant="outline" size="sm" onClick={() => void Promise.all([opened.refetch(), schedule.refetch()])}>
              Retry
            </Button>
          </RequestError>
        ) : !unit || schedule.data === undefined ? (
          <Skeleton className="h-64 w-full" aria-label="Opening the schedule" />
        ) : (
          <ScheduleForm org={org} report={report.uuid} unit={unit} seen={opened.data!.editions.some((one) => one.state === "issued" && !one.automatic)} saved={schedule.data} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  )
}

function ScheduleForm({ org, report, unit, seen, saved, onClose }: { org: string; report: string; unit: ReportPeriodUnit; /** Whether a person issued an edition. */ seen: boolean; saved: ReportSchedule | null; onClose: () => void }) {
  const cache = useQueryClient()
  const days = scheduleDays(unit)
  const [day, setDay] = useState(saved?.day ?? days[0].value)
  const [time, setTime] = useState(saved?.at_time ?? "08:00")
  const [meeting, setMeeting] = useState<ReportMeeting>(saved?.meeting ?? { week: "second", weekday: "thursday", working_days_before: 2 })
  const meets = day === "before_meeting"
  const [automatic, setAutomatic] = useState(saved?.automatic ?? false)
  const when: ReportScheduleInput = { day, at_time: time, ...(meets ? { meeting } : {}) }
  const input: ReportScheduleInput = { ...when, ...(automatic ? { automatic } : {}) }
  const changed = !saved || Boolean(saved.paused) || JSON.stringify(input) !== JSON.stringify({ day: saved.day, at_time: saved.at_time, ...(saved.meeting ? { meeting: saved.meeting } : {}), ...(saved.automatic ? { automatic: true } : {}) })
  const next = useQuery({
    queryKey: ["report-schedule", org, report, "preview", when],
    queryFn: ({ signal }) => api.previewReportSchedule(org, report, when, signal),
    enabled: Boolean(time),
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  })
  const people = useQuery({ queryKey: recipientsKey(org, report), queryFn: () => api.reportRecipients(org, report), staleTime: 0, enabled: automatic })
  const nobody = automatic && people.data?.recipients.every((one) => one.stopped || !one.reached)
  const done = (schedule: ReportSchedule | null) => {
    cache.setQueryData<Report>(reportKey(org, report), (one) => one && { ...one, schedule: schedule && { at: schedule.upcoming[0]?.at ?? null, timezone: schedule.timezone, paused: Boolean(schedule.paused) } })
    void cache.invalidateQueries({ queryKey: ["reports", org] })
    onClose()
  }
  const save = useMutation({
    mutationFn: () => api.saveReportSchedule(org, report, input),
    onSuccess: (schedule) => {
      toast.success(schedule.upcoming[0] ? `The next ${schedule.automatic ? (nobody ? "edition is issued" : "edition is sent") : "draft is prepared"} on ${momentIn(schedule.upcoming[0].at, schedule.timezone)}` : "Schedule saved")
      done(schedule)
    },
  })
  const stop = useMutation({
    mutationFn: () => api.stopReportSchedule(org, report),
    onSuccess: () => {
      toast.success("No more drafts are prepared")
      done(null)
    },
  })
  const busy = save.isPending || stop.isPending
  const upcoming = time ? (next.data?.upcoming ?? []) : []
  return (
    <>
      <div className="flex min-w-0 flex-col gap-4">
        {saved?.paused && (
          <Alert>
            <CirclePauseIcon />
            <AlertTitle>Paused</AlertTitle>
            <AlertDescription>{saved.paused.message}</AlertDescription>
          </Alert>
        )}
        <SelectField label="Prepare the draft" value={day} options={days} error={fieldError(save.error, "day")} onChange={(value) => setDay(value as typeof day)} />
        {meets && (
          <div role="group" aria-label="The meeting" className="grid grid-cols-2 gap-3 sm:grid-cols-3">
            <SelectField label="It is on the" value={meeting.week} options={WEEKS.map((value) => ({ value, label: capital(value) }))} onChange={(week) => setMeeting({ ...meeting, week: week as ReportMeeting["week"] })} />
            <SelectField label="Day" value={meeting.weekday} options={WEEKDAYS.map((value) => ({ value, label: capital(value) }))} onChange={(weekday) => setMeeting({ ...meeting, weekday: weekday as ReportMeeting["weekday"] })} />
            <SelectField
              label="Working days before"
              value={String(meeting.working_days_before)}
              options={Array.from({ length: 10 }, (_, i) => ({ value: String(i + 1), label: String(i + 1) }))}
              onChange={(before) => setMeeting({ ...meeting, working_days_before: Number(before) })}
            />
          </div>
        )}
        <TextField
          label="At"
          type="time"
          className="w-36"
          value={time}
          error={time ? fieldError(save.error, "at_time") : "Choose a time."}
          help={`On the clock of ${next.data?.timezone ?? saved?.timezone ?? "the report's time zone"}.${day === "first_working_day" || meets ? " Working days are Monday to Friday. Public holidays are not known." : ""}`}
          onChange={(event) => setTime(event.target.value)}
        />
        <section aria-labelledby="schedule-next" className="flex flex-col gap-2 rounded-box bg-muted px-3 py-2 text-body">
          <h3 id="schedule-next" className="font-medium">
            {saved?.paused ? "Next, once you start it again" : "Next"}
          </h3>
          {next.error ? (
            <RequestError error={next.error} />
          ) : upcoming.length ? (
            <ol className="flex flex-col gap-1">
              {upcoming.map((one) => (
                <li key={one.starts_on} className="flex flex-wrap justify-between gap-x-4">
                  <span>{periodLabel(one)}</span>
                  <span className="text-muted-foreground tabular-nums">{momentIn(one.at, next.data!.timezone)}</span>
                </li>
              ))}
            </ol>
          ) : (
            <Skeleton className="h-16 w-full" aria-label="Working out the next dates" />
          )}
          {upcoming.some((one) => one.early) && <p className="text-muted-foreground">Where that day comes before the {unit} is over, the draft is prepared on the first day after it.</p>}
        </section>
        <FieldSet>
          <FieldLegend variant="label">When the figures are there</FieldLegend>
          <RadioGroup value={automatic ? "send" : "review"} onValueChange={(value) => setAutomatic(value === "send")} className="gap-2">
            <ChoiceCard value="review" title="Review it first" description="You are emailed that the draft is ready. Nothing goes to anybody else until you issue it." />
            <ChoiceCard
              value="send"
              disabled={!seen && !automatic}
              title="Send it without review"
              description={
                seen || automatic
                  ? "It is issued in your name and emailed to whoever gets this report, with the platform's figures and words only. If readings are missing or something needs a person, it waits and you are told why."
                  : "Issue an edition yourself first, so that somebody has seen what readers will get."
              }
            />
          </RadioGroup>
          {nobody && <p className="text-body text-warning">Nobody gets this report by email yet. Choose them under Who gets it by email… in the report's menu. Until then it is only issued.</p>}
          <RequestError error={fieldError(save.error, "automatic") ? save.error : null} />
        </FieldSet>
        <p className="text-body text-muted-foreground">
          {saved?.owner && !saved.paused ? `It is prepared as ${saved.owner.name}, who gets the emails. If you save, it is prepared as you.` : "It is prepared as you, from the devices you may see, and the emails come to you."}
        </p>
        <RequestError error={fieldError(save.error, "automatic") ? stop.error : (save.error ?? stop.error)} />
      </div>
      <DialogFooter className={saved ? "sm:justify-between" : undefined}>
        {saved && (
          <Button variant="outline" disabled={busy} onClick={() => stop.mutate()}>
            {stop.isPending ? "Stopping…" : "Stop preparing"}
          </Button>
        )}
        <div className="flex flex-col-reverse gap-2 sm:flex-row">
          <Button variant="outline" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button data-guide="report.schedule.save" disabled={busy || !changed || !time} onClick={() => save.mutate()}>
            {save.isPending ? "Saving…" : saved?.paused ? "Start again" : "Save schedule"}
          </Button>
        </div>
      </DialogFooter>
    </>
  )
}

/** When the next draft comes, for the menus, the list and the editor. */
export const nextRunText = (next: NonNullable<Report["schedule"]>) => (next.paused || !next.at ? "Paused" : momentIn(next.at, next.timezone))
