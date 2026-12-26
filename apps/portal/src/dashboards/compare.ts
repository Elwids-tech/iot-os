import type { HistorySeries } from "@iot-os/api-client"
import type { CardFinding } from "@iot-os/ui/components/rows-card"
import { formatNumber } from "@iot-os/ui/lib/format"
import type { Comparison } from "./presets"

/*
 * Compares the same reading across a device's groups, such as the current of each phase, and
 * says what stands out (spec 050). It knows no kind of device: a preset gives the limits and
 * the words. Values are magnitudes in the quantity's own unit.
 */

export type GroupState =
  /** `percent` is the group furthest from the average, below it when negative. */
  | { kind: "even" | "uneven"; group: number; percent: number }
  | { kind: "missing"; group: number }
  | { kind: "idle" }
  | { kind: "light" }
  /** One group has nothing to be compared with. */
  | { kind: "alone" }

type Limits = Pick<Comparison, "none" | "load" | "from">

/** What the groups say at one moment. `limit` 0 never calls them uneven. */
export function groupState(values: number[], limit: number, { none, load, from }: Limits): GroupState {
  const nothing = values.map((value) => value < none)
  if (nothing.every(Boolean)) return { kind: "idle" }
  if (values.length === 1) return { kind: "alone" }
  if (nothing.filter(Boolean).length === 1 && values.every((value, index) => nothing[index] || value >= load))
    return { kind: "missing", group: nothing.indexOf(true) }
  const average = values.reduce((sum, value) => sum + value, 0) / values.length
  if (average < from) return { kind: "light" }
  const away = values.map((value) => ((value - average) / average) * 100)
  const group = away.reduce((most, value, index) => (Math.abs(value) > Math.abs(away[most]) ? index : most), 0)
  return { kind: limit > 0 && Math.abs(away[group]) > limit ? "uneven" : "even", group, percent: away[group] }
}

const sameState = (a: GroupState, b: GroupState) =>
  a.kind === b.kind &&
  (!("group" in a) || !("group" in b) || a.group === b.group) &&
  (!("percent" in a) || !("percent" in b) || a.percent < 0 === b.percent < 0)

/** The states whose sentence says since when, so the card asks for the last day's readings. */
export const hasPast = (state: GroupState | null) => state !== null && ["uneven", "missing", "idle"].includes(state.kind)

export type Lasted = {
  since: number
  /** The readings asked for begin with it, so it may have lasted longer. */
  whole: boolean
}

const HELD = 15 * 60_000
const BLIP = 6 * 60_000

/**
 * Since when the groups are in this state, from the history of each, or null when it does not
 * say. A group keeps its last reading until its next, for readings that arrive one by one.
 * Another state for a few minutes does not start the count again; a gap in the readings does.
 */
export function lastedSince(
  state: GroupState,
  history: HistorySeries[][],
  from: number,
  now: number,
  stateOf: (values: number[]) => GroupState,
  toBase: (value: number, unit: string | null) => number,
): Lasted | null {
  const events = history
    .flatMap((series, group) =>
      series.flatMap((one) =>
        one.points.flatMap((point) =>
          typeof point.value === "number" && point.count > 0 ? [{ at: Date.parse(point.at), group, value: toBase(point.value, one.unit) }] : [],
        ),
      ),
    )
    .sort((a, b) => a.at - b.at)
  const steps = [...new Set(events.map((event) => event.at))].map((at, index, all) => (index ? at - all[index - 1] : 0)).filter(Boolean).sort((a, b) => a - b)
  // A device that reports every half hour has no gap after half an hour.
  const gap = Math.max(HELD, 3 * (steps[Math.floor(steps.length / 2)] ?? 0))
  const last: ({ at: number; value: number } | undefined)[] = history.map(() => undefined)
  const samples: { at: number; same: boolean }[] = []
  events.forEach((event, index) => {
    last[event.group] = event
    if (events[index + 1]?.at === event.at) return
    if (last.some((one) => !one || event.at - one.at > gap)) return
    samples.push({ at: event.at, same: sameState(state, stateOf(last.map((one) => one!.value))) })
  })
  let since: number | null = null
  let later = now
  for (let index = samples.length - 1; index >= 0; index--) {
    const { at, same } = samples[index]
    if ((samples[index + 1]?.at ?? now) - at > gap) break
    if (same) since = later = at
    else if (later - at > BLIP) break
  }
  return since === null ? null : { since, whole: since === samples[0].at && since - from < gap }
}

const fill = (text: string, values: Record<string, string>) => text.replace(/\{(\w+)\}/g, (_, key: string) => values[key] ?? "")
const upper = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)
export const listNames = (names: string[]) => (names.length > 1 ? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}` : (names[0] ?? ""))
function span(ms: number) {
  const minutes = Math.floor(ms / 60_000)
  return minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h`
}

/** The state in the preset's words, or null while an uneven group has not been so for long enough. */
export function findingWords(
  state: GroupState,
  { words, limit: usual, after }: Pick<Comparison, "words" | "limit" | "after">,
  { names, lasted, limit, now, moment }: { names: string[]; lasted: Lasted | null; limit: number; now: number; moment: (at: number) => string },
): CardFinding | null {
  const since = lasted && (lasted.whole ? "for more than 24 h" : `since ${moment(lasted.since)}`)
  switch (state.kind) {
    case "alone":
      return null
    case "idle":
      return { head: fill(words.idle, { since: since ? ` ${since}` : "" }) }
    case "light":
      return { head: words.light }
    case "missing": {
      const others = names.filter((_, index) => index !== state.group)
      const start = since ? `${upper(since)}, while` : "While"
      return {
        head: fill(words.missing, { name: names[state.group] }),
        sub: `${start} ${fill(others.length > 1 ? words.whileOthers : words.whileOne, { others: listNames(others) })}`,
        warning: true,
      }
    }
    case "even": {
      if (!limit) return null
      const percent = `${formatNumber(Math.round(Math.abs(state.percent) * 10) / 10)}%`
      return { head: fill(Math.abs(state.percent) > usual ? words.within : words.even, { percent }) }
    }
    case "uneven": {
      if (!lasted || now - lasted.since < after * 60_000) return null
      const name = names[state.group]
      const percent = `${Math.round(Math.abs(state.percent))}%`
      const less = state.percent < 0
      return {
        head: fill(less ? words.less : words.more, { name, percent }),
        sub: lasted.whole ? "For more than 24 h" : `For ${span(now - lasted.since)}`,
        short: `${name} ${percent} ${less ? "below" : "above"} average`,
        warning: true,
      }
    }
  }
}
