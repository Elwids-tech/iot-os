import type { BoardStates, BoardStateSeries, DashboardSource, DashboardView, DashboardWidget, StateLayout } from "@iot-os/api-client"
import type { BoardCount, BoardGroup, BoardItem, BoardRowItem, BoardStripPart } from "@iot-os/ui/components/state-board"
import { shareText, spanParts, spanText } from "@iot-os/ui/lib/state-board"
import { offset } from "./calendar"
import { bandColor, MAX_STATE_COLORS } from "./model"
import { stateFor, type StateLabel } from "./profileDisplay"
import { withPanelNames } from "./stateWords"

/**
 * What a board or a wall says of the server's answer (spec 051). The server decides which
 * state each reading is in and what share of the time it ran; this puts it in words and order.
 */

const DAY = 86_400_000
const NO_DATA = "No data"

type Row = { source: DashboardSource; series: BoardStateSeries; word: string; color?: string; words: Words } & Name
type Words = { of: (value: unknown, state: BoardStateSeries["state"]) => string; running: string | null; stopped: string | null }

const labelsOf = (series: BoardStateSeries): StateLabel[] =>
  series.parameter.states.flatMap(({ value, label }) => (value !== null && label?.trim() ? [{ value, label }] : []))

/** The words of one reading. An on/off reading that nobody named says Running or Idle. */
function wordsOf(source: DashboardSource, series: BoardStateSeries): Words {
  const states = withPanelNames(labelsOf(series), source)
  const boolean = (series.parameter.data_type ?? source.data_type) === "boolean"
  const of: Words["of"] = (value, state) =>
    state === "unknown" ? NO_DATA : (stateFor(states, value)?.label ?? (boolean ? (state === "running" ? "Running" : "Idle") : String(value)))
  if (boolean) {
    const on = source.running_values?.[0] ?? true
    return { of, running: of(on, "running"), stopped: of(!on, "stopped") }
  }
  const running = source.running_values?.length ? source.running_values : series.parameter.states.filter((state) => state.tone === "good").map((state) => state.value)
  return { of, running: running.length === 1 ? of(running[0], "running") : null, stopped: null }
}

/** The word all of them share, or null. */
const shared = (words: (string | null)[]) => (words.length > 0 && words[0] !== null && words.every((word) => word === words[0]) ? words[0] : null)

type Pair = { source: DashboardSource; series: BoardStateSeries }
/** What a row or tile is called, and what it is of when the name does not say. */
type Name = { name: string; about?: string }

/** A label a person wrote: not the profile's own. Where the profile's is not known, nobody can tell. */
function ownLabel({ source, series }: Pair): string | null {
  const [label, usual] = [source.label.trim(), series.parameter.name?.trim()]
  return label && usual && label !== usual ? label : null
}

const same = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase()

/**
 * The name of each reading: the label a person gave it, else its device where each reading is
 * of its own device, else the reading, with its device where there are several. A label that
 * would make two of them alike is not used.
 */
export function namesOf(rows: Pair[]): Name[] {
  const devices = new Set(rows.map((row) => row.source.device_uuid)).size
  const deviceOf = ({ source, series }: Pair) => series.device.name ?? source.device_name ?? "Device"
  const reading = (row: Pair) => {
    const twice = rows.some((other) => other !== row && other.source.device_uuid === row.source.device_uuid && same(other.source.label, row.source.label))
    return (twice && row.series.parameter.name) || row.source.label
  }
  const usual = rows.map((row) => (devices === rows.length ? deviceOf(row) : devices === 1 ? reading(row) : `${deviceOf(row)} · ${reading(row)}`))
  const labels = rows.map(ownLabel)
  const names = rows.map((_, index) => labels[index] ?? usual[index])
  // One that gives way can take the name another has, so this goes on until none does.
  for (let changed = true; changed; ) {
    const alike = names.map((name, index) => names.some((other, at) => at !== index && same(other, name)))
    changed = false
    alike.forEach((is, index) => {
      if (!is || names[index] === usual[index]) return
      names[index] = usual[index]
      changed = true
    })
  }
  return rows.map((row, index) => {
    const named = names[index] === labels[index] && names[index] !== usual[index]
    return { name: names[index], about: named ? `${deviceOf(row)} · ${row.series.parameter.name}` : undefined }
  })
}

export type BoardClock = {
  /** How long ago the answer came, in milliseconds, while it is still being asked again; 0 when it is not. */
  elapsed: number
  timezone: string
}

const day = (at: number, timezone: string) => new Intl.DateTimeFormat("en-CA", { timeZone: timezone }).format(at)
export const clockText = (at: number, timezone: string) => new Intl.DateTimeFormat(undefined, { timeZone: timezone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(at)
const dateText = (at: number, timezone: string) => new Intl.DateTimeFormat(undefined, { timeZone: timezone, day: "numeric", month: "short" }).format(at)
const momentText = (at: number, timezone: string) => `${dateText(at, timezone)}, ${clockText(at, timezone)}`

/** When a silent reading was last heard: the time today, else the day. */
function lastHeard(series: BoardStateSeries, until: number, timezone: string) {
  if (!series.last_reading_at) return "never"
  const at = Date.parse(series.last_reading_at)
  return day(at, timezone) === day(until, timezone) ? clockText(at, timezone) : dateText(at, timezone)
}

const colorIn = (source: DashboardSource, value: unknown) => {
  const chosen = stateFor((source.state_colors ?? []).slice(0, MAX_STATE_COLORS), value)?.color
  return chosen && bandColor(chosen)
}

function item({ source, series, word, color, name, about }: Row, until: number, { elapsed, timezone }: BoardClock): BoardItem {
  const base = { id: `${source.device_uuid}:${source.parameter_uuid}`, name, about, state: series.state, color, word }
  if (!series.available) return { ...base, word: "Not available", span: null, title: "The device no longer has this reading, or is not in this organization." }
  if (series.state === "unknown")
    return {
      ...base,
      span: lastHeard(series, until, timezone),
      title: series.last_reading_at ? `Not reporting. Last reading ${momentText(Date.parse(series.last_reading_at), timezone)}.` : "It has not reported yet.",
    }
  if (!series.since) return { ...base, span: null }
  const since = Date.parse(series.since)
  return {
    ...base,
    span: spanParts(until - since + elapsed),
    over: !series.since_exact,
    title: `${word} ${series.since_exact ? "since" : "since before"} ${momentText(since, timezone)}`,
  }
}

const lasted = (series: BoardStateSeries) => (series.since ? Date.parse(series.since) : -Infinity)

/** Neighbouring parts that look the same are one, so a strip of many short readings stays light. */
export function stripOf(series: BoardStateSeries, source: DashboardSource, words: Words, from: number, to: number, timezone: string): BoardStripPart[] {
  const span = to - from
  const parts: (BoardStripPart & { start: number; end: number; word: string })[] = []
  for (const part of series.timeline) {
    const start = Math.max(from, Date.parse(part.from))
    const end = Math.min(to, Date.parse(part.to))
    if (!(end > start)) continue
    const word = words.of(part.value, part.state)
    const color = part.state === "unknown" ? undefined : colorIn(source, part.value)
    const last = parts.at(-1)
    if (last && last.end === start && last.state === part.state && last.color === color && last.word === word) last.end = end
    else parts.push({ state: part.state, color, word, start, end, from: 0, to: 0 })
  }
  const long = span > DAY
  const at = (moment: number) => (long ? momentText(moment, timezone) : clockText(moment, timezone))
  return parts.map(({ start, end, word, state, color }) => ({
    state,
    color,
    from: ((start - from) / span) * 100,
    to: ((end - from) / span) * 100,
    title: `${word}, ${at(start)} to ${at(end)}, ${spanText(spanParts(end - start))}`,
  }))
}

const STEPS = [5, 10, 15, 30, 60, 120, 180, 360, 720, 1440, 2880, 7200, 10080, 20160, 43200, 86400].map((minutes) => minutes * 60_000)

/** Three to six round times over the period, in its zone. */
export function boardTicks(from: number, to: number, timezone: string) {
  const span = to - from
  const step = STEPS.find((one) => span / one <= 5) ?? STEPS[STEPS.length - 1]
  const shift = offset(from, timezone)
  const ticks: { at: number; label: string }[] = []
  // Steps of days count from the first midnight, so a month has its own first day.
  const first = step > DAY ? Math.ceil((from + shift) / DAY) * DAY : Math.ceil((from + shift) / step) * step
  for (let local = first; local - shift <= to; local += step) {
    const at = local - shift
    ticks.push({ at: ((at - from) / span) * 100, label: step >= DAY ? dateText(at, timezone) : at === to && span >= DAY ? "24:00" : clockText(at, timezone) })
  }
  return ticks
}

export type BoardContent = {
  count: BoardCount
  groups: BoardGroup[]
  items: BoardItem[]
  ticks: { at: number; label: string }[]
  until: number
  shareLabel: string
  explanation?: string
  /** Set when the period is over: what the states are true at. */
  endedAt?: string
}

/** The answer in words and in order. `sources` are the panel's, in the order they were asked. */
export function boardContent(config: Pick<DashboardWidget["config"], "sources" | "order">, answer: BoardStates, clock: BoardClock): BoardContent {
  const [from, to, until] = [answer.from, answer.to, answer.until].map((at) => Date.parse(at))
  const { timezone } = clock
  const pairs = config.sources.flatMap((source, index) => (answer.series[index] ? [{ source, series: answer.series[index] }] : []))
  const names = namesOf(pairs)
  const rows = pairs.map((pair, index): Row => {
    const words = wordsOf(pair.source, pair.series)
    return { ...pair, words, ...names[index], word: words.of(pair.series.value, pair.series.state), color: pair.series.state === "unknown" ? undefined : colorIn(pair.source, pair.series.value) }
  })
  const running = shared(rows.map((row) => row.words.running))
  const stopped = shared(rows.map((row) => row.words.stopped))
  const lower = (word: string) => word.charAt(0).toLowerCase() + word.slice(1)
  const board = (row: Row): BoardRowItem => {
    const { series } = row
    const spent = (time: number) => spanText(spanParts(time))
    return {
      ...item(row, until, clock),
      strip: stripOf(series, row.source, row.words, from, to, timezone),
      share: shareText(series.running_percent),
      shareTitle:
        series.running_percent === null
          ? "No data in this period"
          : [`${running ?? "Running"} ${spent(series.running_ms)}`, `${lower(stopped ?? "not running")} ${spent(series.stopped_ms)}`, ...(series.unknown_ms >= 60_000 ? [`no data ${spent(series.unknown_ms)}`] : [])].join(", "),
    }
  }
  const of = (state: BoardStateSeries["state"]) => rows.filter((row) => row.series.state === state)
  // The longest first; one that never reported stands before one that did.
  const longest = (list: Row[]) => [...list].sort((a, b) => (lasted(a.series) < lasted(b.series) ? -1 : lasted(a.series) > lasted(b.series) ? 1 : 0))
  const several = (list: Row[]) => (list.length > 1 ? ", longest first" : "")
  const groups: BoardGroup[] =
    config.order === "fixed"
      ? [{ items: rows.map(board) }]
      : [
          { label: `${stopped ?? (running ? `Not ${lower(running)}` : "Not running")}${several(of("stopped"))}`, items: longest(of("stopped")).map(board) },
          { label: `${running ?? "Running"}${several(of("running"))}`, items: longest(of("running")).map(board) },
          { label: "Not reporting", items: of("unknown").map(board) },
        ].filter((group) => group.items.length > 0)
  const gaps = rows.some((row) => row.series.running_percent !== null && row.series.unknown_ms >= 60_000)
  return {
    count: { running: answer.running, reporting: answer.reporting, silent: answer.not_reporting, word: running ? lower(running) : "running" },
    groups,
    items: rows.map((row) => item(row, until, clock)),
    ticks: boardTicks(from, to, timezone),
    until: Math.min(100, ((until - from) / (to - from)) * 100),
    shareLabel: running ?? "Running",
    explanation: gaps ? `The percentage is of the time with data. Hatched time has none and is left out.` : undefined,
    endedAt: answer.live ? undefined : momentText(until, timezone),
  }
}

/** The zone a board's times are read in: a calendar period's own, else the dashboard's. */
export const boardZone = (config: Pick<DashboardWidget["config"], "period" | "layout">, answer: BoardStates | undefined, view: Pick<DashboardView, "timezone">) =>
  config.layout === "board" && config.period && answer ? answer.timezone : view.timezone === "utc" ? "UTC" : Intl.DateTimeFormat().resolvedOptions().timeZone

/** Why a layout cannot be drawn from what is known of the readings, or null. */
export function runningError(layout: StateLayout | undefined, readings: { source: DashboardSource; running: unknown[] }[]): string | null {
  const missing = layout ? readings.find((one) => !one.running.length) : undefined
  return missing ? `Choose which values of ${missing.source.label} count as running.` : null
}
