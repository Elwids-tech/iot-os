import type {
  DeviceProfileParameter,
  ThresholdDefinition,
  ThresholdKind,
  ThresholdLevel,
} from "@iot-os/api-client"
import { displayStates } from "../dashboards/profileDisplay"

/**
 * The thresholds editor's rows and the definition they make (spec 048). The server
 * holds the rules; this checks only what would otherwise be a confusing refusal.
 */

export const LEVELS: { value: ThresholdLevel; label: string }[] = [
  { value: "normal", label: "Normal" },
  { value: "warning", label: "Warning" },
  { value: "critical", label: "Critical" },
]
export const MAX_RANGES = 10

/** The kind of thresholds a reading takes, as the server decides it; null when none. */
export function thresholdKind(parameter: Pick<DeviceProfileParameter, "data_type" | "kind">): ThresholdKind | null {
  if (parameter.data_type === "integer" || parameter.data_type === "number")
    return parameter.kind === "counter" ? "counter" : "numeric"
  return parameter.data_type === "boolean" || parameter.data_type === "enum" ? "values" : null
}

/** One row: a range of a number (`from` empty on the lowest) or a state of a switch or choice. */
export type Row = {
  id: string
  key?: string
  value?: string
  from: string
  label: string
  level: ThresholdLevel
  /** The row's own colour; absent, it has its level's. */
  color?: string
  alert: boolean
}

/** What the editor needs to know of a reading, from a draft or a published profile. */
export type Reading = Pick<DeviceProfileParameter, "uuid" | "label" | "unit" | "data_type" | "kind" | "validation" | "display">

let made = 0
const rowId = () => `row-${++made}`

/** The states a switch or choice reading can report, as its profile names them. */
export function stateOptions(parameter: Reading): { value: string; label: string }[] {
  const named = new Map(displayStates(parameter).map((state) => [String(state.value), state.label]))
  if (parameter.data_type === "boolean")
    return ["true", "false"].map((value) => ({ value, label: named.get(value) ?? (value === "true" ? "On" : "Off") }))
  const rule = (parameter.validation as { rule?: { in?: unknown[] } } | null)?.rule?.in
  const listed = Array.isArray(rule?.[1]) ? (rule[1] as unknown[]).map(String) : [...named.keys()]
  return listed.map((value) => ({ value, label: named.get(value) ?? value }))
}

export function rowsOf(kind: ThresholdKind, definition: ThresholdDefinition | undefined, options: { value: string; label: string }[] = []): Row[] {
  if (kind === "values")
    return options.map((option) => {
      const stored = definition?.values?.find((state) => state.value === option.value)
      return {
        id: rowId(),
        value: option.value,
        from: "",
        label: stored?.label ?? option.label,
        level: stored?.level ?? "normal",
        color: stored?.color,
        alert: stored?.alert ?? false,
      }
    })
  const ranges = [...(definition?.ranges ?? [])].sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
  if (!ranges.length) return [{ id: rowId(), from: "", label: "Normal", level: "normal", alert: false }]
  return ranges.map((range) => ({
    id: rowId(),
    key: range.key,
    from: range.from === null ? "" : String(range.from),
    label: range.label,
    level: range.level,
    color: range.color,
    alert: range.alert,
  }))
}

const presetName = (level: ThresholdLevel) => LEVELS.find((item) => item.value === level)!.label

/** A new range above the others, from a preset. */
export function addedRange(level: ThresholdLevel): Row {
  return { id: rowId(), from: "", label: presetName(level), level, alert: false }
}

/** A row counted as another level: a preset's name follows the level, the user's own stays. */
export function withLevel(row: Row, level: ThresholdLevel): Row {
  const preset = LEVELS.some((item) => item.label === row.label)
  return { ...row, level, label: preset ? presetName(level) : row.label }
}

export function rowsError(kind: ThresholdKind, rows: Row[]): string | null {
  if (rows.some((row) => !row.label.trim())) return "Give every row a label."
  if (kind !== "numeric") return null
  const starts = rows.slice(1).map((row) => row.from.trim())
  if (starts.some((from) => from === "" || !Number.isFinite(Number(from)))) return "Enter where each range starts."
  if (new Set(starts.map(Number)).size !== starts.length) return "Two ranges start at the same value."
  return null
}

/**
 * What to save. The hold time, clearing margin and which rows alert are kept from the
 * set being edited: the editor does not offer them until thresholds alert.
 */
export function definitionOf(kind: ThresholdKind, rows: Row[], stored?: ThresholdDefinition): ThresholdDefinition {
  const alert = (row: Row) => row.level !== "normal" && row.alert
  const hold = stored?.hold_seconds === undefined ? {} : { hold_seconds: stored.hold_seconds }
  const colour = (row: Row) => (row.color ? { color: row.color } : {})
  if (kind === "values")
    return {
      values: rows.map((row) => ({ value: row.value!, label: row.label.trim(), level: row.level, ...colour(row), alert: alert(row) })),
      ...hold,
    }
  const ranges = rows.map((row, index) => ({
    ...(row.key ? { key: row.key } : {}),
    from: index === 0 ? null : Number(row.from),
    label: row.label.trim(),
    level: row.level,
    ...colour(row),
    alert: alert(row),
  }))
  return {
    ranges: [ranges[0], ...ranges.slice(1).sort((a, b) => a.from! - b.from!)],
    ...hold,
    ...(stored?.margin === undefined ? {} : { margin: stored.margin }),
  }
}

/** The range or state a value is in, for a device's page; null when the thresholds cannot say. */
export function levelOf(definition: ThresholdDefinition, value: unknown): { level: ThresholdLevel; label: string; color?: string } | null {
  if (definition.values) return definition.values.find((state) => state.value === String(value)) ?? null
  if (typeof value !== "number") return null
  return (
    [...(definition.ranges ?? [])]
      .sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
      .filter((range) => range.from === null || value >= range.from)
      .at(-1) ?? null
  )
}

/** Everything that is not normal, in a line: "Cold below 0 · Warm from 5 · Too warm from 8 °C". */
export function summaryOf(definition: ThresholdDefinition, unit: string | null): string {
  if (definition.values) {
    const named = definition.values.filter((state) => state.level !== "normal").map((state) => `${state.label} is ${state.level}`)
    return named.length ? named.join(" · ") : "Every state is normal"
  }
  const ranges = [...(definition.ranges ?? [])].sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
  const named = ranges.flatMap((range, index) => {
    if (range.level === "normal") return []
    return range.from === null ? [`${range.label} below ${ranges[index + 1]?.from ?? "any value"}`] : [`${range.label} from ${range.from}`]
  })
  if (!named.length) return "Every value is normal"
  return `${named.join(" · ")}${unit ? ` ${unit}` : ""}`
}
