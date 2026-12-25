import type { ThresholdKind } from "@iot-os/api-client"
import { ColorPicker } from "@iot-os/ui/components/color-picker"
import { Input } from "@iot-os/ui/components/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@iot-os/ui/components/table"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { LEVEL_PRESETS, ThresholdList } from "./ThresholdList"
import { MAX_RANGES, addedThreshold, sortRows, withColor, withPreset, type Row } from "./model"

/**
 * The rows of a reading's thresholds: the table of a number, or a name and colour for each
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

  return (
    <Table className="table-fixed">
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead className="w-11 px-1">
            <span className="sr-only">Colour</span>
          </TableHead>
          <TableHead className="w-28 px-1 sm:w-40">Device sends</TableHead>
          <TableHead className="px-1">Show as</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => {
          const name = stateNames[row.value!] ?? row.value!
          return (
            <TableRow key={row.id} className="hover:bg-transparent">
              <TableCell className="px-1">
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
              </TableCell>
              <TableCell className="truncate px-1 font-mono text-meta">{row.value}</TableCell>
              <TableCell className="px-1">
                <Input
                  aria-label={`${name}: name`}
                  value={row.label}
                  maxLength={80}
                  disabled={disabled}
                  onChange={(event) => change(row.id, (other) => ({ ...other, label: event.target.value }))}
                />
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
