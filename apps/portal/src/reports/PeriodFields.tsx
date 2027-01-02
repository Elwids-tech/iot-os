import type { ReportPeriodUnit } from "@iot-os/api-client"
import { SelectField, TextField } from "@iot-os/ui/components/form-fields"
import { PERIODS, datesProblem, periodLabel, periodOf, periodsUntil, today, type Period } from "./model"

/** Which period it is: one of the latest, or two days. */
export function PeriodField({
  label,
  unit,
  value,
  zone,
  help,
  error,
  disabled,
  onChange,
}: {
  label: string
  unit: ReportPeriodUnit
  value: Period
  zone?: string
  help?: string
  error?: string
  disabled?: boolean
  onChange: (period: Period) => void
}) {
  const now = today(zone)
  if (unit === "dates")
    return (
      <div role="group" aria-label={label} className="flex flex-col gap-2">
        <div className="grid grid-cols-2 gap-3">
          <TextField label="First day" type="date" max={now} value={value.starts_on} disabled={disabled} onChange={(event) => onChange({ ...value, starts_on: event.target.value })} />
          <TextField label="Last day" type="date" min={value.starts_on} value={value.ends_on} disabled={disabled} onChange={(event) => onChange({ ...value, ends_on: event.target.value })} />
        </div>
        {(error ?? datesProblem(value, now)) ? (
          <p role="alert" className="text-body text-destructive">
            {error ?? datesProblem(value, now)}
          </p>
        ) : (
          help && <p className="text-body text-muted-foreground">{help}</p>
        )}
      </div>
    )
  if (unit === "day")
    return (
      <TextField
        label={label}
        type="date"
        max={now}
        value={value.starts_on}
        disabled={disabled}
        error={error}
        help={help ?? (value.starts_on >= now ? "This day is not over yet." : undefined)}
        // An emptied field keeps the day it had.
        onChange={(event) => event.target.value && onChange(periodOf(unit, event.target.value))}
      />
    )
  const latest = periodsUntil(unit, now, PERIODS.find((one) => one.value === unit)!.listed)
  // One that is older is listed too.
  const periods = latest.some((one) => one.starts_on === value.starts_on) ? latest : [...latest, value]
  return (
    <SelectField
      label={label}
      value={value.starts_on}
      disabled={disabled}
      help={help}
      error={error}
      options={periods.map((one) => ({ value: one.starts_on, label: `${periodLabel(one)}${one.ends_on >= now ? " (not over yet)" : ""}` }))}
      onChange={(starts_on) => onChange(periodOf(unit, starts_on))}
    />
  )
}
