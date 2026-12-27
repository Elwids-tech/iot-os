import { useState } from "react"
import type { DashboardSource, DashboardWidget, DeviceProfileParameter, StateLayout } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Checkbox } from "@iot-os/ui/components/checkbox"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { PlusIcon } from "lucide-react"
import { Choice } from "../components/forms"
import { PERIOD_LABELS } from "./calendar"
import { displayStates, stateFor } from "./profileDisplay"
import { stateChoices, type StateChoice } from "./StateColorsSection"
import { BOARD_PERIODS, runningValues, sameStates, usualRunning, withStateLayout } from "./stateWords"

type Config = DashboardWidget["config"]
const LAYOUTS = { timeline: "Timelines", board: "Board", wall: "Wall" }
const HELP = {
  timeline: "A chart of the states for each reading.",
  board: "One row for each reading: its state, for how long, and the share of the period.",
  wall: "Large tiles in fixed places that show what is so now, for a TV. Open the dashboard's kiosk to fill the screen.",
}

/** One of two or three, where the usual one is the absent key. */
export function Segments({ label, value, options, help, onChange }: { label: string; value: string; options: Record<string, string>; help?: string; onChange: (value: string) => void }) {
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      <SegmentedControl aria-label={label} className="w-full" value={value} onValueChange={(next) => next && next !== value && onChange(next)}>
        {Object.entries(options).map(([key, text]) => (
          <SegmentedControlItem key={key} value={key} className="flex-1">
            {text}
          </SegmentedControlItem>
        ))}
      </SegmentedControl>
      {help && <FieldDescription>{help}</FieldDescription>}
    </Field>
  )
}

/** How a State history shows its readings: as timelines, as a board or as a wall. */
export function StateLayoutSection({ widget, onChange }: { widget: DashboardWidget; onChange: (widget: DashboardWidget) => void }) {
  const { config } = widget
  const layout = (config.layout ?? "timeline") as keyof typeof LAYOUTS
  const set = (next: Config) => onChange({ ...widget, config: next })
  const { order: _order, text_size: _size, period: _period, ...plain } = config
  const kept = { ...(config.order ? { order: config.order } : {}), ...(config.text_size ? { text_size: config.text_size } : {}), ...(config.period ? { period: config.period } : {}) }
  /** The settings with one of them changed; undefined takes it away. */
  const say = (key: keyof typeof kept, value: string | undefined) => {
    const { [key]: _was, ...others } = kept
    set({ ...plain, ...others, ...(value ? { [key]: value } : {}) } as Config)
  }
  return (
    <FieldGroup>
      <Segments label="Layout" value={layout} options={LAYOUTS} help={HELP[layout]} onChange={(next) => set(withStateLayout(config, next === "timeline" ? undefined : (next as StateLayout)))} />
      {layout === "board" && (
        <>
          <Segments
            label="Order"
            value={config.order ?? "attention"}
            options={{ attention: "Not running first", fixed: "Fixed" }}
            help={config.order ? "The order of the readings under Data." : "Those not running first, the longest at the top, then the running ones. Silent ones are last."}
            onChange={(next) => say("order", next === "fixed" ? next : undefined)}
          />
          <Choice
            label="Period"
            value={config.period ?? "dashboard"}
            options={BOARD_PERIODS.map((value) => ({ value, label: PERIOD_LABELS[value] }))}
            onChange={(next) => say("period", next === "dashboard" ? undefined : next)}
            help="Today, weeks and months start at midnight in the first device's site time zone."
          />
        </>
      )}
      {layout !== "timeline" && (
        <Segments label="Text size" value={config.text_size ?? "normal"} options={{ normal: "Normal", large: "Large" }} onChange={(next) => say("text_size", next === "large" ? next : undefined)} />
      )}
    </FieldGroup>
  )
}

const without = <K extends keyof DashboardSource>(source: DashboardSource, ...keys: K[]) => {
  const next = { ...source }
  for (const key of keys) delete next[key]
  return next
}

/**
 * What the states of one reading are called, and which of them count as running. The device
 * profile's names stand; the panel names the ones it leaves out.
 */
export function StateNamesSection({
  source,
  sources,
  parameterOf,
  running: asks,
  onChange,
}: {
  source: DashboardSource
  sources: DashboardSource[]
  parameterOf: (source: DashboardSource) => DeviceProfileParameter | undefined
  /** On a board or a wall: also ask which states count as running. */
  running: boolean
  onChange: (change: (source: DashboardSource) => DashboardSource) => void
}) {
  const [draft, setDraft] = useState("")
  const parameter = parameterOf(source)
  const named = displayStates(parameter)
  const choices = stateChoices(source, parameter)
  const running = runningValues(source, parameter)
  const own = source.state_labels ?? []
  const boolean = source.data_type === "boolean"
  const isThis = (one: DashboardSource) => one.device_uuid === source.device_uuid && one.parameter_uuid === source.parameter_uuid
  const patch = (next: DashboardSource) => onChange((one) => (isThis(one) ? next : one))
  const setRunning = (values: (string | boolean)[]) => {
    const usual = usualRunning(parameter)
    const same = values.length === usual.length && values.every((value) => usual.includes(value))
    patch(same || !values.length ? without(source, "running_values") : { ...source, running_values: values })
  }
  const setName = (value: string | boolean, label: string) => {
    const rest = own.filter((one) => one.value !== value)
    const next = label ? [...rest, { value, label }] : rest
    patch(next.length ? { ...source, state_labels: next } : without(source, "state_labels"))
  }
  const alike = sources.filter((one) => !isThis(one) && one.data_type === source.data_type && sameStates(stateChoices(one, parameterOf(one)), choices))
  const copy = () => onChange((one) => (alike.includes(one) ? { ...without(one, "running_values", "state_labels"), ...(source.running_values ? { running_values: source.running_values } : {}), ...(source.state_labels ? { state_labels: source.state_labels } : {}) } : one))
  const typed = draft.trim()
  const canAdd = typed !== "" && !choices.some((choice) => String(choice.value) === typed)
  const given = (value: string | boolean) => own.find((one) => one.value === value)?.label ?? ""
  const plain = ({ value }: StateChoice) => (boolean ? (value ? "On" : "Off") : String(value))
  const usualWord = ({ value }: StateChoice) => (!boolean ? String(value) : asks ? (running.includes(value) ? "Running" : "Idle") : String(value))
  return (
    <FieldSet>
      <FieldLegend variant="label">States of {source.label}</FieldLegend>
      <FieldDescription>
        {asks ? "Which states count as running, and what each is called." : "What each state is called on this panel."} Names from the device profile stand.
      </FieldDescription>
      {asks && boolean && (
        <SegmentedControl aria-label="Counts as running" className="w-full" value={String(running[0] ?? true)} onValueChange={(next) => next && setRunning([next === "true"])}>
          <SegmentedControlItem value="true" className="flex-1">On is running</SegmentedControlItem>
          <SegmentedControlItem value="false" className="flex-1">Off is running</SegmentedControlItem>
        </SegmentedControl>
      )}
      <ul aria-label={`States of ${source.label}`} className="flex flex-col border-t">
        {choices.map((choice) => {
          const profile = stateFor(named, choice.value)
          const text = plain(choice)
          return (
            <li key={`${typeof choice.value}:${choice.value}`} className="flex min-h-(--row-h) items-center gap-3 border-b py-1.5">
              {asks && !boolean && (
                <Checkbox
                  aria-label={`${text} counts as running`}
                  checked={running.includes(choice.value)}
                  onCheckedChange={(on) => setRunning(on === true ? [...running, choice.value] : running.filter((value) => value !== choice.value))}
                />
              )}
              <span className="w-24 shrink-0 truncate text-body" title={text}>{text}</span>
              {profile ? (
                <span className="min-w-0 flex-1 truncate text-body text-muted-foreground" title="From the device profile">{profile.label}</span>
              ) : (
                <Input
                  aria-label={`Name of ${text}`}
                  value={given(choice.value)}
                  maxLength={40}
                  placeholder={usualWord(choice)}
                  onChange={(event) => setName(choice.value, event.target.value)}
                />
              )}
            </li>
          )
        })}
      </ul>
      {!boolean && (
        <form
          className="grid grid-cols-[1fr_auto] items-end gap-3"
          onSubmit={(event) => {
            event.preventDefault()
            if (!canAdd) return
            setName(typed, typed.slice(0, 40))
            setDraft("")
          }}
        >
          <Field>
            <FieldLabel htmlFor="state-name-value">Another value</FieldLabel>
            <Input id="state-name-value" value={draft} maxLength={120} placeholder="As the device reports it" onChange={(event) => setDraft(event.target.value)} />
          </Field>
          <Button type="submit" variant="outline" disabled={!canAdd}>
            <PlusIcon data-icon="inline-start" />
            Add value
          </Button>
        </form>
      )}
      {alike.length > 0 && (
        <Button type="button" variant="outline" size="sm" className="self-start" onClick={copy}>
          Use for {alike.length === 1 ? "the other reading" : `all ${alike.length + 1} readings`} with these states
        </Button>
      )}
    </FieldSet>
  )
}
