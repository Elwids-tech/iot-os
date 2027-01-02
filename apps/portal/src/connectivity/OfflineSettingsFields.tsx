import { useId } from "react"
import type { ConnectivitySettings } from "@iot-os/api-client"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { SelectField, ValueField } from "@iot-os/ui/components/form-fields"
import { Input } from "@iot-os/ui/components/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { statusOf } from "@iot-os/ui/lib/status"
import {
  afterUnits,
  connectionStyles,
  graceUnits,
  settingText,
  unitLabels,
  type DurationDraft,
  type DurationUnit,
  type OfflineDraft,
} from "./model"

type Inherited = Omit<ConnectivitySettings, "poll_interval_seconds">

/** Follow what is above, or a length of its own. */
function DurationField({
  label,
  help,
  error,
  inherit,
  value,
  units,
  disabled,
  onChange,
}: {
  label: string
  help: string
  error?: string
  inherit: string
  value: DurationDraft
  units: DurationUnit[]
  disabled?: boolean
  onChange: (value: DurationDraft) => void
}) {
  const id = useId()
  const described = [`${id}-help`, error && `${id}-error`].filter(Boolean).join(" ")
  return (
    <Field data-invalid={Boolean(error)} data-disabled={disabled}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <div className="flex flex-wrap gap-2">
        <Select
          value={value.own ? "own" : "inherit"}
          disabled={disabled}
          onValueChange={(next) => onChange({ ...value, own: next === "own" })}
        >
          <SelectTrigger id={id} className="min-w-48 flex-1" aria-describedby={described}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="inherit">{inherit}</SelectItem>
            <SelectItem value="own">Set a time</SelectItem>
          </SelectContent>
        </Select>
        {value.own && (
          <div className="flex gap-2">
            <Input
              className="w-20"
              inputMode="decimal"
              aria-label={`${label}, how long`}
              aria-invalid={Boolean(error)}
              aria-describedby={described}
              value={value.amount}
              disabled={disabled}
              onChange={(event) => onChange({ ...value, amount: event.target.value })}
            />
            <Select value={value.unit} disabled={disabled} onValueChange={(unit) => onChange({ ...value, unit: unit as DurationUnit })}>
              <SelectTrigger className="w-28" aria-label={`${label}, unit`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {units.map((unit) => (
                  <SelectItem key={unit} value={unit}>
                    {unitLabels[unit]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}
      </div>
      <FieldDescription id={`${id}-help`}>{help}</FieldDescription>
      {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
    </Field>
  )
}

/**
 * The offline alert settings of a profile or of one device. Each says what it follows
 * when nothing is chosen: the default, or for a device its profile.
 */
export function OfflineSettingsFields({
  draft,
  onChange,
  inherited,
  from,
  errors,
  styleLocked,
  disabled,
}: {
  draft: OfflineDraft
  onChange: (draft: OfflineDraft) => void
  /** Unknown while the profile loads. */
  inherited?: Inherited
  /** "Default" or "Same as profile". */
  from: string
  errors: { after?: string; grace?: string }
  /** A data source feeds the device, so it always connects to report. */
  styleLocked?: boolean
  disabled?: boolean
}) {
  const inherit = (value: string | undefined) => (value === undefined ? from : `${from}: ${value}`)
  return (
    <FieldGroup>
      <SelectField
        label="Offline alerts"
        value={draft.enabled}
        disabled={disabled}
        onChange={(value) => onChange({ ...draft, enabled: value as OfflineDraft["enabled"] })}
        options={[
          { value: "", label: inherit(inherited && settingText.enabled(inherited.enabled)) },
          { value: "on", label: "On" },
          { value: "off", label: "Off" },
        ]}
      />
      {styleLocked ? (
        <ValueField
          label="Connection"
          value={connectionStyles.connects_to_report}
          help="A data source feeds this device, so only silence counts."
        />
      ) : (
        <SelectField
          label="Connection"
          value={draft.style}
          disabled={disabled}
          help="Stays connected: a lost connection counts as offline. Connects to report: it may disconnect between readings, so only silence counts."
          onChange={(value) => onChange({ ...draft, style: value as OfflineDraft["style"] })}
          options={[
            { value: "", label: inherit(inherited && settingText.style(inherited.style)) },
            { value: "stays_connected", label: connectionStyles.stays_connected },
            { value: "connects_to_report", label: connectionStyles.connects_to_report },
          ]}
        />
      )}
      <DurationField
        label="Offline after"
        help="How long a device may be silent. Automatic learns how often it reports: three missed reports, and at least 15 minutes."
        error={errors.after}
        inherit={inherit(inherited && settingText.after(inherited.offline_after_seconds))}
        value={draft.after}
        units={afterUnits}
        disabled={disabled}
        onChange={(after) => onChange({ ...draft, after })}
      />
      <DurationField
        label="Grace period"
        help="How long it must stay offline before an alert opens, so a short drop is ignored."
        error={errors.grace}
        inherit={inherit(inherited && settingText.grace(inherited.grace_seconds))}
        value={draft.grace}
        units={graceUnits}
        disabled={disabled}
        onChange={(grace) => onChange({ ...draft, grace })}
      />
      <SelectField
        label="Severity"
        value={draft.severity}
        disabled={disabled}
        onChange={(value) => onChange({ ...draft, severity: value as OfflineDraft["severity"] })}
        options={[
          { value: "", label: inherit(inherited && statusOf(inherited.severity).label) },
          ...(["critical", "warning", "info"] as const).map((value) => ({ value, label: statusOf(value).label })),
        ]}
      />
    </FieldGroup>
  )
}
