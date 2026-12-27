/** What a numeric control accepts. */
export type ControlRange = { min?: number; max?: number; step?: number }

const decimals = (value: number) => {
  const text = String(value)
  if (text.includes("e-")) return Number(text.split("e-")[1])
  return text.split(".")[1]?.length ?? 0
}
const round = (value: number, places: number) => Number(value.toFixed(Math.min(places, 12)))

/** A number as a control writes it: at most six decimals, and no grouping, so it can be typed over. */
export const controlNumber = (value: number) => String(round(value, 6))

/** The value kept inside its limits. */
export const withinRange = (value: number, { min, max }: ControlRange) =>
  Math.max(min ?? -Infinity, Math.min(max ?? Infinity, value))

/**
 * One press of − or +: the next value on the steps that start at the lowest value, so
 * 21.3 in steps of 0.5 goes to 21.5 and not to 21.8. Without a step it moves by 1 and
 * keeps the decimals it had.
 */
export function stepValue(value: number | null, direction: 1 | -1, range: ControlRange): number {
  if (value === null || !Number.isFinite(value)) return withinRange(range.min ?? 0, range)
  const { step } = range
  if (!step) return withinRange(round(value + direction, decimals(value)), range)
  const from = range.min ?? 0
  const at = round((value - from) / step, 6)
  const next = direction > 0 ? Math.floor(at) + 1 : Math.ceil(at) - 1
  return withinRange(round(from + next * step, Math.max(decimals(step), decimals(from))), range)
}

/** The step of a bar whose range names none: about a hundred steps from end to end. */
export function barStep({ min, max, step }: Required<Pick<ControlRange, "min" | "max">> & ControlRange): number {
  return step ?? 10 ** Math.floor(Math.log10((max - min) / 50))
}

/** Where a value sits on a bar, 0 to 1. */
export const barShare = (value: number, { min, max }: Required<Pick<ControlRange, "min" | "max">>) =>
  Math.max(0, Math.min(1, (value - min) / (max - min)))

/** The value under a finger at `share` of a bar, on its steps. */
export function barValue(share: number, range: Required<Pick<ControlRange, "min" | "max">> & ControlRange): number {
  const step = barStep(range)
  const steps = Math.round((share * (range.max - range.min)) / step)
  return withinRange(round(range.min + steps * step, Math.max(decimals(step), decimals(range.min))), range)
}
