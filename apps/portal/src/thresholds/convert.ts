import type { DashboardSource, ThresholdDefinition, ThresholdKind } from "@iot-os/api-client"
import { LEVEL_COLORS } from "../dashboards/model"
import { LEVELS, type Row } from "./model"

/**
 * A panel's own ranges or state colours as the rows of a reading's thresholds (spec 048
 * story 7). Nothing is asked and nothing alerts: a preset's colour keeps its level, any
 * other colour stays the row's own and counts as normal.
 */

function drawn(color: string): Pick<Row, "level" | "color"> {
  const hex = color.toLowerCase()
  const preset = LEVELS.find((item) => LEVEL_COLORS[item.value] === hex)
  return preset ? { level: preset.value, color: undefined } : { level: "normal", color: hex }
}

/** Base and then the panel's thresholds from the lowest up, as the editor keeps them. */
export function panelRows(source: Pick<DashboardSource, "base" | "thresholds">): Row[] {
  return [
    { id: "base", from: "", label: source.base.label, alert: false, ...drawn(source.base.color) },
    ...[...source.thresholds]
      .sort((a, b) => a.value - b.value)
      .map((rule, index) => ({
        id: `rule-${index}`,
        from: Number.isFinite(rule.value) ? String(rule.value) : "",
        label: rule.label,
        alert: false,
        ...drawn(rule.color),
      })),
  ]
}

/** One row for each state of a switch or choice, in the colour the panel draws it. */
export function stateRows(states: { value: string; label: string; color: string }[]): Row[] {
  return states.map((state) => ({ id: state.value, value: state.value, from: "", label: state.label, alert: false, ...drawn(state.color) }))
}

/**
 * Rows that replace a stored set keep the key of the range with the same start, so
 * another panel's own colour for that range stays on it.
 */
export function keepKeys(kind: ThresholdKind, rows: Row[], stored?: ThresholdDefinition): Row[] {
  if (kind !== "numeric") return rows
  return rows.map((row, index) => ({
    ...row,
    key: stored?.ranges?.find((range) => range.from === (index === 0 ? null : Number(row.from)))?.key,
  }))
}

/** Whether the rows draw what the set already does: the same starts, names and colours. */
export function sameAs(kind: ThresholdKind, rows: Row[], definition: ThresholdDefinition): boolean {
  const seen = (row: { label: string; level: Row["level"]; color?: string }) => `${row.label}|${(row.color ?? LEVEL_COLORS[row.level]).toLowerCase()}`
  const mine =
    kind === "values"
      ? rows.map((row) => `${row.value}|${seen(row)}`)
      : rows.map((row, index) => `${index === 0 ? "" : Number(row.from)}|${seen(row)}`)
  const theirs =
    kind === "values"
      ? (definition.values ?? []).map((state) => `${state.value}|${seen(state)}`)
      : [...(definition.ranges ?? [])]
          .sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
          .map((range) => `${range.from ?? ""}|${seen(range)}`)
  return mine.sort().join("\n") === theirs.sort().join("\n")
}

/** The ranges or states of a set that alert, which replacing it would stop. */
export function alerting(definition?: ThresholdDefinition): string[] {
  return [...(definition?.ranges ?? []), ...(definition?.values ?? [])].filter((row) => row.alert).map((row) => row.label)
}

/** Where each row applies, in words: "below 5 °C", "5 to 8 °C", "8 °C and above". */
export function rangeText(rows: Row[], index: number, unit: string | null): string {
  const suffix = unit ? ` ${unit}` : ""
  const next = rows[index + 1]?.from
  if (index === 0) return next ? `below ${next}${suffix}` : "every value"
  return next ? `${rows[index].from} to ${next}${suffix}` : `${rows[index].from}${suffix} and above`
}
