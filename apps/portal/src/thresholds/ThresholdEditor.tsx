import type { ThresholdKind } from "@iot-os/api-client"
import { ColorPicker } from "@iot-os/ui/components/color-picker"
import { Input } from "@iot-os/ui/components/input"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { LEVEL_PRESETS, ThresholdList } from "./ThresholdList"
import { MAX_RANGES, addedThreshold, sortRows, withColor, withPreset, type Row } from "./model"

/**
 * The rows of a reading's thresholds: the list of a number, or a name and colour for each
 * state of a switch or choice. It only edits; ThresholdForm saves.
 */
export function ThresholdEditor({
  kind,
  unit,
  rows,
  stateNames = {},
  disabled,
  onChange,
}: {
  kind: Exclude<ThresholdKind, "counter">
  unit: string | null
  rows: Row[]
  /** What the profile calls each state, by value. */
  stateNames?: Record<string, string>
  disabled?: boolean
  onChange: (rows: Row[]) => void
}) {
  const change = (id: string, next: (row: Row) => Row) => onChange(rows.map((row) => (row.id === id ? next(row) : row)))
  const colourOf = (row: Row) => row.color ?? LEVEL_COLORS[row.level]

  if (kind === "numeric")
    return (
      <ThresholdList
        rows={rows.map((row) => ({ id: row.id, name: row.label, from: row.from, color: colourOf(row), preset: row.color ? undefined : row.level }))}
        unit={unit}
        disabled={disabled}
        max={MAX_RANGES}
        onAdd={() => onChange([...rows, addedThreshold()])}
        onName={(id, label) => change(id, (row) => ({ ...row, label }))}
        onFrom={(id, from) => change(id, (row) => ({ ...row, from }))}
        onPreset={(id, level) => change(id, (row) => withPreset(row, level))}
        onColor={(id, color) => change(id, (row) => withColor(row, color))}
        onRemove={(id) => onChange(rows.filter((row) => row.id !== id))}
        onSettle={() => onChange(sortRows(rows))}
      />
    )

  const columns = "grid-cols-[minmax(0,7rem)_2rem_minmax(0,1fr)] sm:grid-cols-[minmax(0,10rem)_2rem_minmax(0,1fr)]"

  return (
    <div className="flex flex-col gap-2">
      <div aria-hidden className={`grid gap-2 text-meta text-muted-foreground ${columns}`}>
        <span>Device sends</span>
        <span />
        <span>Show as</span>
      </div>
      <ul className="flex flex-col gap-2">
        {rows.map((row) => {
          const name = stateNames[row.value!] ?? row.value!
          return (
            <li key={row.id} className={`grid items-center gap-2 ${columns}`}>
              <span className="truncate font-mono text-meta">{row.value}</span>
              <ColorPicker
                label={`${name}: colour`}
                color={bandColor(colourOf(row))}
                value={colourOf(row)}
                presets={LEVEL_PRESETS}
                preset={row.color ? undefined : row.level}
                disabled={disabled}
                onPreset={(level) => change(row.id, (other) => withPreset(other, level as Row["level"]))}
                onColor={(color) => change(row.id, (other) => withColor(other, color))}
              />
              <Input
                aria-label={`${name}: name`}
                value={row.label}
                maxLength={80}
                disabled={disabled}
                onChange={(event) => change(row.id, (other) => ({ ...other, label: event.target.value }))}
              />
            </li>
          )
        })}
      </ul>
    </div>
  )
}
