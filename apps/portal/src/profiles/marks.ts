/**
 * What a profile says a parameter is of its device (spec 050, ADR-076): the total of the whole
 * device, or one of a group such as a phase, a zone or a pump. A ready-made card finds its
 * readings by these marks and their units, never by their names.
 */
export type Mark = { group: string } | "total"

/** The mark a compiled parameter carries, or null. */
export function markOf(parameter: { display?: unknown } | undefined): Mark | null {
  const display = parameter?.display as Record<string, unknown> | null | undefined
  if (display?.role === "total") return "total"
  const group = typeof display?.group === "string" ? display.group.trim() : ""
  return group ? { group } : null
}
