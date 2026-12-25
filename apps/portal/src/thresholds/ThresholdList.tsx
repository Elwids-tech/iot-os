import { PlusIcon, Trash2Icon } from "lucide-react"
import type { ThresholdLevel } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ColorPicker } from "@iot-os/ui/components/color-picker"
import { Input } from "@iot-os/ui/components/input"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@iot-os/ui/components/input-group"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { LEVELS } from "./model"

/** The level presets as the colour picker offers them. */
export const LEVEL_PRESETS = LEVELS.map((item) => ({ ...item, color: bandColor(LEVEL_COLORS[item.value]) }))

export type ListRow = {
  id: string
  name: string
  /** Where the range starts; unused on Base. */
  from: string
  /** The six digit colour the row is drawn in. */
  color: string
  /** The preset the colour came from, if it did. */
  preset?: ThresholdLevel
}

/**
 * The thresholds of a number, as one list: the highest first and Base, which everything
 * below the lowest value belongs to, at the bottom. A low limit is simply a row near the
 * bottom. `rows` is Base and then the others from the lowest up; `onSettle` asks for that
 * order again once a row has been left.
 */
export function ThresholdList({
  rows,
  unit,
  disabled,
  max,
  onAdd,
  onName,
  onFrom,
  onPreset,
  onColor,
  onRemove,
  onSettle,
}: {
  rows: ListRow[]
  unit: string | null
  disabled?: boolean
  /** The most rows there may be, Base included. */
  max: number
  onAdd: () => void
  onName: (id: string, name: string) => void
  onFrom: (id: string, from: string) => void
  onPreset: (id: string, level: ThresholdLevel) => void
  onColor: (id: string, hex: string) => void
  onRemove: (id: string) => void
  onSettle: () => void
}) {
  const [base, ...above] = rows
  const shown = [...above.map((row, index) => ({ row, name: `Threshold ${index + 1}` })).reverse(), { row: base, name: "Base" }]

  return (
    <div className="flex flex-col gap-2">
      {!disabled && (
        <Button type="button" size="sm" variant="outline" disabled={rows.length >= max} onClick={onAdd}>
          <PlusIcon data-icon="inline-start" />
          Add threshold
        </Button>
      )}
      <ul className="flex flex-col gap-2">
        {shown.map(({ row, name }) => (
          <li
            key={row.id}
            className="flex items-center gap-2"
            onBlur={(event) => {
              const next = event.relatedTarget as HTMLElement | null
              // The row's colour picker is drawn outside it, but is still the row.
              if (event.currentTarget.contains(next) || next?.closest('[data-slot="popover-content"]')) return
              onSettle()
              // Moving rows can take the focus with them; give it back.
              if (next) requestAnimationFrame(() => next.isConnected && document.activeElement === document.body && next.focus())
            }}
          >
            <ColorPicker
              label={`${name}: colour`}
              color={bandColor(row.color)}
              value={row.color}
              presets={LEVEL_PRESETS}
              preset={row.preset}
              disabled={disabled}
              onPreset={(level) => onPreset(row.id, level as ThresholdLevel)}
              onColor={(hex) => onColor(row.id, hex)}
            />
            <Input
              aria-label={`${name}: name`}
              className="min-w-0 flex-1"
              value={row.name}
              maxLength={80}
              placeholder="Name"
              disabled={disabled}
              onChange={(event) => onName(row.id, event.target.value)}
            />
            {row === base ? (
              <Input aria-label="Base: from" className="w-28 shrink-0 sm:w-36" value="" placeholder="Base" disabled readOnly />
            ) : (
              <InputGroup className="w-28 shrink-0 sm:w-36">
                <InputGroupInput
                  aria-label={`${name}: from`}
                  type="number"
                  step="any"
                  value={row.from}
                  // A row just added waits for its value.
                  autoFocus={row.from === ""}
                  disabled={disabled}
                  onChange={(event) => onFrom(row.id, event.target.value)}
                />
                {unit && <InputGroupAddon align="inline-end">{unit}</InputGroupAddon>}
              </InputGroup>
            )}
            {row !== base && !disabled ? (
              <Button type="button" size="icon-sm" variant="ghost" aria-label={`Remove ${name.toLowerCase()}`} onClick={() => onRemove(row.id)}>
                <Trash2Icon />
              </Button>
            ) : (
              <span className="size-8 shrink-0" />
            )}
          </li>
        ))}
      </ul>
    </div>
  )
}
