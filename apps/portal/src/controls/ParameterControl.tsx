import type { DeviceProfileParameter } from "@iot-os/api-client"
import { ColorControl, ColorWords } from "@iot-os/ui/components/color-control"
import { ControlNote, ControlTile, ControlValue as Headline, type ControlState } from "@iot-os/ui/components/control-tile"
import { ChoiceControl, ListControl, NumberControl, SliderControl, SwitchControl, TextControl } from "@iot-os/ui/components/controls"
import { stateLabel } from "../dashboards/profileDisplay"
import { formatValue } from "../devices/shared"
import { booleanValue } from "../history/model"
import { controlSpec, parseControlValue, type ControlValue } from "./model"

/** A value in a sentence, as a person reads it: its state's name, its unit, its colour. */
export function valueWords(parameter: DeviceProfileParameter, value: unknown) {
  const kind = controlSpec(parameter).kind
  if (kind === "color" && typeof value === "string") return <ColorWords hex={value} />
  if (kind === "text") return `“${value}”`
  if (typeof value === "boolean") return stateLabel(parameter, value, (on) => (on ? "On" : "Off"))
  const text = stateLabel(parameter, value, formatValue)
  return typeof value === "number" && text === formatValue(value) && parameter.unit ? `${text} ${parameter.unit}` : text
}

const asNumber = (value: unknown) => {
  const number = typeof value === "number" ? value : typeof value === "string" && value.trim() ? Number(value) : NaN
  return Number.isFinite(number) ? number : null
}
const asText = (value: unknown) => (value === null || value === undefined ? null : String(value))

/**
 * The kit's control for a profile parameter. `onSend` gets a checked value once, when the
 * person sets it. `onEdit` is for a form that saves on its own: it gets every change, as
 * the checked value or, while that is not one yet, as the text typed.
 */
export function ParameterControl({
  parameter,
  name = parameter.label,
  value,
  target,
  onSend,
  onEdit,
  ...tile
}: {
  parameter: DeviceProfileParameter
  /** What the control is called here, when not by the parameter's label. */
  name?: string
  nameHidden?: boolean
  /** The reported value, or the one the form keeps. */
  value: unknown
  /** What was asked for and is not reported yet. */
  target?: ControlValue
  state?: ControlState
  note?: React.ReactNode
  error?: string
  children?: React.ReactNode
  className?: string
  onSend?: (value: ControlValue) => Promise<void>
  onEdit?: (value: ControlValue) => void
  onDirty?: (dirty: boolean) => void
}) {
  const spec = controlSpec(parameter)
  const { unit } = parameter
  const shared = {
    ...tile,
    name,
    live: Boolean(onEdit),
    onSet: async (text: string) => {
      if (onEdit) {
        try {
          onEdit(parseControlValue(parameter, text))
        } catch {
          onEdit(text)
        }
        return
      }
      const parsed = parseControlValue(parameter, text)
      if (parsed !== value) await onSend?.(parsed)
    },
  }
  const numeric = { unit, integer: parameter.data_type === "integer", step: spec.step }

  if (spec.kind === "switch")
    return (
      <SwitchControl
        {...shared}
        value={booleanValue(value)}
        labels={{ on: stateLabel(parameter, true, () => "On"), off: stateLabel(parameter, false, () => "Off") }}
      />
    )
  if (spec.kind === "slider")
    return <SliderControl {...shared} {...numeric} min={spec.min!} max={spec.max!} value={asNumber(value)} target={asNumber(target)} />
  if (spec.kind === "number") return <NumberControl {...shared} {...numeric} min={spec.min} max={spec.max} value={asNumber(value)} />
  if (spec.kind === "color") return <ColorControl {...shared} value={asText(value) || null} />
  if (spec.kind === "options") {
    const choice = {
      ...shared,
      value: asText(value) || null,
      options: spec.options!.map((option) => ({ value: String(option), label: stateLabel(parameter, option) })),
    }
    // A handful stands side by side; more are looked up in a list.
    return spec.optionControl === "toggle_group" || (spec.optionControl === "automatic" && spec.options!.length <= 7) ? (
      <ChoiceControl {...choice} target={asText(target)} />
    ) : (
      <ListControl {...choice} />
    )
  }
  // A form can still take the words; on a device there is nothing to press.
  if (spec.kind === "text" || onEdit) return <TextControl {...shared} value={asText(value)} />
  return (
    <ControlTile
      name={name}
      nameHidden={tile.nameHidden}
      className={tile.className}
      value={<Headline word quiet={tile.state === "off"}>{asText(value) === null ? "–" : `${formatValue(value)}${unit ? ` ${unit}` : ""}`}</Headline>}
      note={tile.note ?? (tile.state === "view" ? null : <ControlNote>The profile lists no values to choose from</ControlNote>)}
    >
      {tile.children}
    </ControlTile>
  )
}
