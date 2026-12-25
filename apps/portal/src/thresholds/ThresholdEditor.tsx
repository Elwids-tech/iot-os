import { Trash2Icon } from "lucide-react"
import type { ThresholdKind, ThresholdLevel } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Input } from "@iot-os/ui/components/input"
import { InputGroup, InputGroupAddon, InputGroupInput } from "@iot-os/ui/components/input-group"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { Status } from "@iot-os/ui/components/status-mark"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { ColorSwatch } from "./ColorSwatch"
import { LEVELS, MAX_RANGES, addedRange, withLevel, type Row } from "./model"

/**
 * The rows of a reading's thresholds: ranges of a number, or a level for each state of
 * a switch or choice. It only edits; ThresholdForm saves.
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
  const patch = (id: string, change: Partial<Row>) => onChange(rows.map((row) => (row.id === id ? { ...row, ...change } : row)))
  const numeric = kind === "numeric"
  const columns = numeric
    ? "sm:grid-cols-[2.75rem_minmax(0,1fr)_9rem_9rem_2rem]"
    : "sm:grid-cols-[minmax(0,8rem)_2.75rem_minmax(0,1fr)_9rem]"

  return (
    <div className="flex flex-col gap-2">
      <div aria-hidden className={`hidden gap-3 text-meta text-muted-foreground sm:grid ${columns}`}>
        {!numeric && <span>State</span>}
        <span>Colour</span>
        <span>Name</span>
        {numeric && <span>From</span>}
        <span>Counts as</span>
      </div>
      <ul className="flex flex-col gap-2">
        {rows.map((row, index) => {
          const name = numeric ? `Range ${index + 1}` : (stateNames[row.value!] ?? row.value!)
          const colour = (
            <ColorSwatch
              label={`${name}: colour`}
              value={row.color ?? LEVEL_COLORS[row.level]}
              disabled={disabled}
              // The level's own colour is the absent one, so it follows the level.
              onChange={(color) => patch(row.id, { color: color === LEVEL_COLORS[row.level] ? undefined : color })}
            />
          )
          const label = (
            <Input
              aria-label={`${name}: name`}
              value={row.label}
              maxLength={80}
              disabled={disabled}
              onChange={(event) => patch(row.id, { label: event.target.value })}
            />
          )
          const level = (
            <Select
              value={row.level}
              disabled={disabled}
              onValueChange={(value) => onChange(rows.map((other) => (other.id === row.id ? withLevel(other, value as ThresholdLevel) : other)))}
            >
              <SelectTrigger className="w-full" aria-label={`${name}: counts as`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {LEVELS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      <Status value={item.value} domain="threshold" />
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          )
          return (
            <li key={row.id} className={`grid grid-cols-1 items-center gap-x-3 gap-y-1.5 ${columns}`}>
              {numeric ? (
                <>
                  {colour}
                  {label}
                  {index === 0 ? (
                    <Input aria-label={`${name}: from`} value="" placeholder="Lowest" disabled readOnly />
                  ) : (
                    <InputGroup>
                      <InputGroupInput
                        aria-label={`${name}: from`}
                        type="number"
                        step="any"
                        value={row.from}
                        disabled={disabled}
                        onChange={(event) => patch(row.id, { from: event.target.value })}
                      />
                      {unit && <InputGroupAddon align="inline-end">{unit}</InputGroupAddon>}
                    </InputGroup>
                  )}
                  {level}
                  {index > 0 && !disabled ? (
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={`Remove ${name.toLowerCase()}`}
                      onClick={() => onChange(rows.filter((other) => other.id !== row.id))}
                    >
                      <Trash2Icon />
                    </Button>
                  ) : (
                    <span />
                  )}
                </>
              ) : (
                <>
                  <span className="truncate text-body font-medium">{name}</span>
                  {colour}
                  {label}
                  {level}
                </>
              )}
            </li>
          )
        })}
      </ul>
      {numeric && !disabled && (
        <div role="group" aria-label="Add range" className="flex flex-wrap items-center gap-2">
          <span aria-hidden className="text-meta text-muted-foreground">
            Add range
          </span>
          {LEVELS.map((item) => (
            <Button
              key={item.value}
              type="button"
              size="sm"
              variant="outline"
              aria-label={`Add ${item.label.toLowerCase()} range`}
              disabled={rows.length >= MAX_RANGES}
              onClick={() => onChange([...rows, addedRange(item.value)])}
            >
              <ColorMark color={bandColor(LEVEL_COLORS[item.value])} />
              {item.label}
            </Button>
          ))}
        </div>
      )}
    </div>
  )
}
