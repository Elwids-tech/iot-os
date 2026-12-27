/**
 * Whether a scenario value field must rewrite its text: only when the value was changed from
 * outside. Text being typed that already reads as the value ("1.0" for 1) is left alone.
 */
export function rewritesText(raw: string, value: unknown): boolean {
  if (value === undefined) return false
  try {
    return !Object.is(JSON.parse(raw), value)
  } catch {
    return true
  }
}
